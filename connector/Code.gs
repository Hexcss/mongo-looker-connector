// Installation.gs describes the HTTPS gateways registered for this deployment.
const cc = DataStudioApp.createCommunityConnector();
const keyProperty = 'mlc.reportingKey';
const noSourceDate = '$none'; // MongoDB date paths cannot start with '$'.
let invocationIdToken;
// Apps Script can evaluate Code.gs before Installation.gs.
function usesGatewayURL_() {
  return typeof MLC_GATEWAY_ORIGINS !== 'undefined';
}
const activeGateway = 'mlc.activeGateway';
let selectedGateway;

function registeredOrigin_(path) {
  if (typeof path !== 'string') return undefined;
  const origin = path.trim().replace(/\/$/, '').toLowerCase();
  return MLC_GATEWAY_ORIGINS.includes(origin) ? origin : undefined;
}

function originKey_(origin) {
  const approval = typeof MLC_REGISTRATIONS === 'undefined' ? '' : MLC_REGISTRATIONS[origin] + ':';
  return 'mlc.reportingKey:' + approval + origin;
}

const english_ = (en, es) => en;
const spanish_ = (en, es) => es;

function fail_(message) {
  cc.newUserError().setText(message).throwException();
}

// Only fixed stage labels, numeric HTTP statuses, and reviewed reason codes reach the log.
function authWarning_(stage, status, reason) {
  console.warn('reporting_auth stage=' + stage + ' status=' + status + ' reason=' + reason);
}

// BEGIN PRIVATE IAM
function iamReason_(response) {
  const known = ['SERVICE_DISABLED', 'USER_PROJECT_DENIED', 'IAM_PERMISSION_DENIED',
    'ACCESS_TOKEN_SCOPE_INSUFFICIENT', 'BILLING_DISABLED', 'CONSUMER_INVALID', 'RATE_LIMIT_EXCEEDED'];
  try {
    const details = JSON.parse(response.getContentText()).error.details;
    const info = Array.isArray(details) && details.find(detail =>
      detail && detail['@type'] === 'type.googleapis.com/google.rpc.ErrorInfo' && known.includes(detail.reason));
    if (info) return info.reason;
  } catch (_) {
    // The response may be HTML, empty, or a different Google error envelope.
  }
  return 'HTTP_ERROR';
}
// END PRIVATE IAM

function request_(stage, url, headers, data, text) {
  const options = {headers, escaping: false, followRedirects: false, muteHttpExceptions: true};
  if (data !== undefined) {
    options.method = 'post';
    options.contentType = 'application/json';
    options.payload = typeof data === 'string' ? data : JSON.stringify(data);
  }
  try {
    return UrlFetchApp.fetch(url, options);
  } catch (_) {
    authWarning_(stage, 0, 'FETCH_FAILED');
    fail_(text('Apps Script could not contact ' + stage + '. Check the deployed URL allowlist and HTTPS fetch permission.',
      'Apps Script no pudo contactar con ' + stage + '. Comprueba las URL permitidas y el permiso para hacer solicitudes HTTPS.'));
  }
}

function gateway_(path, data, key, text = english_, origin = selectedGateway) {
  if (usesGatewayURL_()) {
    if (!origin || !MLC_GATEWAY_ORIGINS.includes(origin)) fail_(text('Select a registered gateway.', 'Selecciona una pasarela registrada.'));
    return request_('gateway', origin + '/api/v1/' + path, {'X-MLC-Token': key}, data, text);
  }
  // BEGIN PRIVATE IAM
  if (!invocationIdToken) {
    const url = 'https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/' + MLC_INVOKER + ':generateIdToken';
    // package.py validates and pins the complete service-account email in Installation.gs.
    const project = MLC_INVOKER.split('@')[1].split('.')[0];
    const response = request_('iam', url, {
      Authorization: 'Bearer ' + ScriptApp.getOAuthToken(),
      'x-goog-user-project': project
    }, {audience: MLC_GATEWAY_URL, includeEmail: true}, text);
    if (response.getResponseCode() !== 200) {
      const status = response.getResponseCode();
      const reason = iamReason_(response);
      authWarning_('iam', status, reason);
      const details = ' (HTTP ' + status + ', ' + reason + '). ';
      fail_(text('Google could not authorize the reporting identity' + details + 'Ask the operator to check the reporting allowlist and IAM Credentials API.',
        'Google no pudo autorizar la identidad de los informes' + details + 'Pide al administrador que revise los permisos de acceso y la API IAM Credentials.'));
    }
    invocationIdToken = JSON.parse(response.getContentText()).token;
  }
  return request_('gateway', MLC_GATEWAY_URL + '/api/v1/' + path, {
    'X-Serverless-Authorization': 'Bearer ' + invocationIdToken,
    Authorization: 'Bearer ' + key
  }, data, text);
  // END PRIVATE IAM
}

function requestText_(request) {
  const language = request.languageCode || (typeof Session !== 'undefined' && Session.getActiveUserLocale()) || '';
  return /^es(?:[-_]|$)/i.test(language) ? spanish_ : english_;
}

function gatewayDiagnostic_(response, status, text, fields) {
  const validId = id => typeof id === 'string' && id.length === 32 && /^[0-9a-f]{32}$/.test(id);
  const headers = response.getHeaders ? response.getHeaders() : {};
  const name = Object.keys(headers).find(k => k.toLowerCase() === 'x-request-id');
  let error;
  try {
    const body = response.getContentText();
    if (body.length <= 8192) error = JSON.parse(body)?.error;
  } catch (_) {
    // Infrastructure responses can be HTML.
  }
  const id = validId(headers[name]) ? headers[name] : error?.requestId;
  let extra = '';
  if (((status === 400 && error?.code === 'invalid_request') ||
       (status === 413 && error?.code === 'limit_exceeded')) &&
      ['invalid_stage', 'stage_depth', 'stage_value', 'reference_limit'].includes(error?.reason) &&
      Number.isInteger(error.stage) && error.stage >= 1 && error.stage <= 32) {
    extra += text(' Stage ', ' Etapa ') + error.stage + '.';
  }
  if (status === 400 && error?.code === 'invalid_request' && error.reason === 'field_type' && typeof error.message === 'string') {
    const field = fields.find(f => error.message.startsWith('Field ' + JSON.stringify(f) + ' has incompatible values.'));
    extra += text(' Normalize the field', ' Normaliza el campo') + (field ? ' ' + JSON.stringify(field) : '') +
      text(' to one scalar type in a projection.', ' a un solo tipo escalar mediante una proyección.');
  }
  if (validId(id)) extra += text(' Request ID ', ' ID de solicitud ') + id + '.';
  return extra;
}

function read_(path, data, pipeline, {optionalSourceSchema = false, text = english_} = {}) {
  const key = PropertiesService.getUserProperties().getProperty(usesGatewayURL_() ? originKey_(selectedGateway) : keyProperty);
  if (!key) fail_(text('Authorize this connector with a reporting token.',
    'Autoriza este conector con un token de acceso a los informes.'));
  const fields = data?.fields || [];
  // pipeline is a validated JSON array. Preserve BSON int64 literals and compound sort key order.
  if (pipeline !== undefined) data = JSON.stringify(data).slice(0, -1) + ',"pipeline":' + pipeline + '}';
  const response = gateway_(path, data, key, text);
  const status = response.getResponseCode();
  const reject = message => fail_(message + gatewayDiagnostic_(response, status, text, fields));
  if (usesGatewayURL_() && (status === 401 || status === 403)) reject(text('Access denied. Check the reporting token for this gateway.',
    'Acceso denegado. Comprueba el token de acceso para esta pasarela.'));
  if (status === 401 || status === 403) reject(text('Access denied. Check the reporting token and Cloud Run invoker permissions.',
    'Acceso denegado. Comprueba el token de acceso y los permisos para invocar el servicio de Cloud Run.'));
  if (status === 404) reject(text('The selected connection or namespace is unavailable. Reconfigure the data source.',
    'El origen seleccionado ya no está disponible. Vuelve a configurar la fuente de datos.'));
  // A narrow custom projection can fit even when the unprojected sample exceeds schema limits.
  if (status === 413 && optionalSourceSchema) return {fields: []};
  if (pipeline !== undefined && status === 400) reject(text('The gateway rejected the aggregation pipeline. Check the read-only stages, operators and field names.',
    'La pasarela rechazó el pipeline de agregación. Revisa las etapas de solo lectura, los operadores y los nombres de los campos.'));
  if (pipeline !== undefined && status === 413) reject(text('The aggregation exceeds a gateway limit. Shorten the pipeline or reduce its output.',
    'La agregación supera un límite de la pasarela. Acorta el pipeline o reduce el resultado.'));
  if (pipeline !== undefined && status === 502) reject(text('MongoDB could not run the aggregation. Check the stage arguments and source field types.',
    'MongoDB no pudo ejecutar la agregación. Revisa los argumentos de las etapas y los tipos de los campos de origen.'));
  if (status === 413) reject(text('This report exceeds a gateway limit. Select fewer fields or a shorter date range.',
    'El informe supera un límite de la pasarela. Selecciona menos campos o un intervalo de fechas más corto.'));
  if (status !== 200) reject(text('The reporting gateway returned HTTP ', 'La pasarela de informes devolvió HTTP ') + status + '.');
  const result = JSON.parse(response.getContentText());
  if (path === 'schema') {
    const headers = response.getHeaders ? response.getHeaders() : {};
    result.dimensionFiltersSupported = Object.keys(headers).some(name =>
      name.toLowerCase() === 'x-mlc-dimension-filters' && String(headers[name]) === '1');
  }
  return result;
}

function getAuthType() {
  if (usesGatewayURL_()) {
    const auth = cc.newAuthTypeResponse().setAuthType(cc.AuthType.PATH_KEY);
    if (typeof MLC_HELP_URL !== 'undefined') auth.setHelpUrl(MLC_HELP_URL);
    return auth.build();
  }
  return cc.newAuthTypeResponse().setAuthType(cc.AuthType.KEY)
    .setHelpUrl('https://github.com/Hexcss/mongo-looker-connector/blob/167f44fa033a023a149e401f98d9b25bf2ce1f94/docs/looker-studio.md#sign-in-with-a-reporting-token')
    .build();
}

function validKey_(key, origin) {
  if (typeof key !== 'string' || !/^mlc_[0-9a-f]{32}\.[A-Za-z0-9_-]{43}$/.test(key)) return false;
  const response = gateway_('connections', undefined, key, english_, origin);
  const status = response.getResponseCode();
  if (status !== 200) authWarning_('gateway', status, 'HTTP_ERROR');
  if (status === 401 || status === 403) return false;
  if (status !== 200) fail_('Could not verify access. The reporting gateway returned HTTP ' + status + '.');
  return Array.isArray(JSON.parse(response.getContentText()).connections);
}

function setCredentials(request) {
  if (usesGatewayURL_()) {
    const creds = request.pathKey || {};
    const origin = registeredOrigin_(creds.path);
    if (!origin || !validKey_(creds.key, origin)) return {errorCode: 'INVALID_CREDENTIALS'};
    const properties = PropertiesService.getUserProperties();
    properties.setProperty(originKey_(origin), creds.key);
    properties.setProperty(activeGateway, origin);
    return {errorCode: 'NONE'};
  }
  if (!validKey_(request.key)) return {errorCode: 'INVALID_CREDENTIALS'};
  PropertiesService.getUserProperties().setProperty(keyProperty, request.key);
  return {errorCode: 'NONE'};
}

function isAuthValid() {
  if (usesGatewayURL_()) {
    const props = PropertiesService.getUserProperties();
    const recent = registeredOrigin_(props.getProperty(activeGateway));
    // Google supplies no data source configuration here. One expired credential
    // must not lock out data sources bound to another usable gateway.
    const candidates = [recent, ...MLC_GATEWAY_ORIGINS.filter(origin => origin !== recent)];
    let unavailable;
    for (const origin of candidates) {
      if (!origin) continue;
      const key = props.getProperty(originKey_(origin));
      if (!key) continue;
      try {
        if (validKey_(key, origin)) return true;
      } catch (err) {
        unavailable = err;
      }
    }
    if (unavailable) throw unavailable;
    return false;
  }
  return validKey_(PropertiesService.getUserProperties().getProperty(keyProperty));
}

function resetAuth() {
  if (usesGatewayURL_()) {
    const props = PropertiesService.getUserProperties();
    for (const name of props.getKeys()) if (name.startsWith('mlc.reportingKey:')) props.deleteProperty(name);
    props.deleteProperty(activeGateway);
    return;
  }
  PropertiesService.getUserProperties().deleteProperty(keyProperty);
}

function configValues_(saved, text = english_) {
  const params = {};
  for (const id of ['gatewayOrigin', 'connectionId', 'database', 'collection', 'dateField', 'sourceDateField', 'queryMode']) {
    if (saved && saved[id]) {
      try {
        params[id] = decodeURIComponent(saved[id]);
      } catch (_) {
        fail_(text('A saved selection is invalid. Reconfigure the data source.', 'Una opción guardada no es válida. Vuelve a configurar la fuente de datos.'));
      }
    }
  }
  if (params.connectionId === '@datasets') {
    if (params.database && params.database !== 'published') {
      fail_(text('The selected database is unavailable for published datasets.', 'La base de datos seleccionada no está disponible para conjuntos de datos publicados.'));
    }
    params.database = 'published';
  }
  if (params.queryMode && !['collection', 'custom'].includes(params.queryMode)) fail_(text('Choose an available query mode.',
    'Selecciona un modo de consulta disponible.'));
  if (params.queryMode === 'custom') {
    if (params.connectionId === '@datasets') fail_(text('Published datasets use the pipeline configured by their administrator.',
      'Los conjuntos de datos publicados utilizan el pipeline configurado por su administrador.'));
    params.pipeline = saved.pipeline;
  }
  return params;
}

function pipeline_(params, text = english_) {
  if (params.queryMode !== 'custom') return undefined;
  let valid = false;
  try {
    valid = typeof params.pipeline === 'string' && Array.isArray(JSON.parse(params.pipeline));
  } catch (_) {
    // Keep query text out of error messages.
  }
  if (!valid) fail_(text('Enter the MongoDB aggregation pipeline as a JSON array of stages.',
    'Introduce el pipeline de agregación de MongoDB como un array JSON de etapas.'));
  return params.pipeline;
}

function namespace_(params) {
  return {connectionId: params.connectionId, database: params.database, collection: params.collection};
}

function selectableDate_(field) {
  return field.type === 'YEAR_MONTH_DAY_SECOND' && !field.name.includes('\\') &&
    field.name.split('.').every(part => part && !part.startsWith('$'));
}

function sourceDates_(params, optional = false, text = english_) {
  return read_('schema', namespace_(params), undefined, {optionalSourceSchema: optional, text}).fields.filter(selectableDate_).map(field => field.name);
}

function getConfig(request) {
  const text = requestText_(request);
  const params = configValues_(request.configParams, text);
  const published = params.connectionId === '@datasets';
  const config = cc.getConfig();
  config.setIsSteppedConfig(true);

  function read(path, data, pipeline) {
    return read_(path, data, pipeline, {text});
  }
  function choose(id, label, values, dynamic, help, display = value => value) {
    if (!values.length) fail_(text('No options available for ' + label + '. Check the token grants and source data.',
      'No hay opciones disponibles para «' + label + '». Comprueba los permisos del token y los datos de origen.'));
    const select = config.newSelectSingle().setId(id).setName(label).setIsDynamic(dynamic);
    if (help) select.setHelpText(help);
    values.forEach(value => select.addOption(config.newOptionBuilder().setLabel(display(value)).setValue(encodeURIComponent(value))));
    if (params[id] && !values.includes(params[id])) fail_(text('The saved selection for ' + label + ' is unavailable. Reconfigure the data source.',
      'La opción guardada para «' + label + '» ya no está disponible. Vuelve a configurar la fuente de datos.'));
    return Boolean(params[id]);
  }
  function finish(fields, dateRequired) {
    const count = fields.length;
    const kind = published
      ? text(count === 1 ? 'published field' : 'published fields', count === 1 ? 'campo publicado' : 'campos publicados')
      : text(count === 1 ? 'sampled field' : 'sampled fields', count === 1 ? 'campo de la muestra' : 'campos de la muestra');
    const names = fields.slice(0, 5).map(field => {
      const chars = Array.from(field.name.replace(/\s+/g, ' '));
      return chars.length <= 48 ? chars.join('') : chars.slice(0, 47).join('') + '…';
    });
    if (count > names.length) names.push('…');
    config.newInfo().setId('fieldSummary').setText(count + ' ' + kind + ' · ' + names.join(', '));
    config.setDateRangeRequired(dateRequired);
    config.setIsSteppedConfig(false);
    return config.build();
  }

  if (usesGatewayURL_()) {
    const props = PropertiesService.getUserProperties();
    const origins = MLC_GATEWAY_ORIGINS.filter(origin => props.getProperty(originKey_(origin)));
    if (!choose('gatewayOrigin', text('Reporting gateway', 'Pasarela de informes'), origins, true)) return config.build();
    selectedGateway = params.gatewayOrigin;
  }
  const connections = read('connections').connections;
  if (!choose('connectionId', text('Data source', 'Origen de datos'), connections, true,
    text('Your reporting token determines which connections and published datasets you can use.',
      'Tu token de acceso determina qué conexiones y conjuntos de datos publicados puedes utilizar.'),
    id => id === '@datasets' ? text('Published datasets', 'Conjuntos de datos publicados') : id)) return config.build();
  if (!published) {
    const databases = read('connections/' + encodeURIComponent(params.connectionId) + '/databases').databases;
    if (!choose('database', text('Database', 'Base de datos'), databases, true)) return config.build();
  }
  const collections = read('collections?connectionId=' + encodeURIComponent(params.connectionId) +
    '&database=' + encodeURIComponent(params.database)).collections;
  const collectionLabel = published ? text('Published dataset', 'Conjunto de datos publicado') : text('Collection', 'Colección');
  if (!choose('collection', collectionLabel, collections, true, published && text(
    'Your administrator maintains the pipeline and grants access to its fields.',
    'El administrador mantiene el pipeline y concede acceso a sus campos.'))) return config.build();
  if (!published && !choose('queryMode', text('Query mode', 'Modo de consulta'), ['collection', 'custom'], true,
    text('Use the fields in your collection documents, or shape the results with a read-only pipeline.',
      'Utiliza los campos de los documentos de la colección o define el resultado con un pipeline de solo lectura.'),
    mode => mode === 'collection' ? text('Collection documents', 'Documentos de la colección') :
      text('Custom aggregation', 'Agregación personalizada'))) return config.build();
  if (params.queryMode === 'custom') {
    config.newTextArea().setId('pipeline')
      .setName(text('MongoDB aggregation pipeline (JSON)', 'Pipeline de agregación de MongoDB (JSON)'))
      .setIsDynamic(true).setAllowOverride(false)
      .setHelpText(text('Enter a JSON array of stages. The example returns the ten highest amounts and uses _id to order ties.',
        'Introduce un array JSON de etapas. El ejemplo devuelve los diez importes más altos y usa _id para ordenar los empates.'))
      .setPlaceholder('[\n  {"$sort": {"amount": -1, "_id": 1}},\n  {"$limit": 10}\n]');
    if (params.pipeline === undefined || (typeof params.pipeline === 'string' && !params.pipeline.trim())) return config.build();
    const output = read('schema', namespace_(params), pipeline_(params, text)).fields;
    if (!output.length) fail_(text('The pipeline returned no sampled fields. Edit it to return at least one row with fields.',
      'La muestra del pipeline no contiene campos. Modifica las etapas para que devuelvan al menos un documento con campos.'));
    const filterByDate = Boolean(params.sourceDateField && params.sourceDateField !== noSourceDate);
    const dates = sourceDates_(params, !filterByDate, text);
    if (dates.length || filterByDate) {
      if (!choose('sourceDateField', text('Filter source rows by date (UTC)', 'Filtrar documentos de origen por fecha (UTC)'), [noSourceDate, ...dates], true,
        text('The report date range filters this source field before the pipeline runs.',
          'El intervalo de fechas del informe se aplica a este campo de origen antes de ejecutar el pipeline.'),
        name => name === noSourceDate ? text('No date filter', 'Sin filtro de fecha') : name)) return config.build();
    }
    return finish(output, filterByDate);
  }
  const fields = read('schema', namespace_(params)).fields;
  if (!fields.length) {
    if (published) fail_(text('No fields are available for this dataset. Ask the administrator to check your field grants.',
      'Este conjunto de datos no tiene campos disponibles. Pide al administrador que revise tus permisos de acceso a los campos.'));
    fail_(text('The collection has no sampled fields. Choose a collection containing documents.',
      'La muestra de la colección no contiene campos. Selecciona una colección que contenga documentos.'));
  }
  const dates = fields.filter(selectableDate_).map(field => field.name);
  if (published && usesGatewayURL_()) {
    if (dates.length) {
      choose('dateField', text('Report date field (UTC)', 'Campo de fecha del informe (UTC)'), [noSourceDate, ...dates], true,
        text('Optionally filter the saved results by a report date range.', 'Puedes filtrar los resultados guardados por un intervalo de fechas.'),
        name => name === noSourceDate ? text('No date filter', 'Sin filtro de fecha') : name);
    }
    return finish(fields, Boolean(params.dateField && params.dateField !== noSourceDate && dates.includes(params.dateField)));
  }
  if (dates.length) {
    const help = published
      ? text('The report date range filters the published results after the saved pipeline runs.',
        'El intervalo de fechas del informe filtra los resultados publicados después de ejecutar el pipeline guardado.')
      : text('The report date range filters documents by this BSON date field.',
        'El intervalo de fechas del informe filtra los documentos según este campo de fecha BSON.');
    const selected = choose('dateField', text('Report date field (UTC)', 'Campo de fecha del informe (UTC)'), dates, dates.length > 1, help);
    if (dates.length > 1 && !selected) return config.build();
  }
  return finish(fields, dates.length > 0);
}

// Looker field IDs permit ASCII letters, digits and underscores. Keep original labels.
function schemaField_(field) {
  let name = field.name;
  if (!/^[A-Za-z0-9_]+$/.test(name) || name.startsWith('mlc_hash_')) {
    const digest = Utilities.computeDigest(Utilities.DigestAlgorithm.SHA_256, name, Utilities.Charset.UTF_8);
    name = 'mlc_hash_' + digest.map(b => ('0' + (b & 255).toString(16)).slice(-2)).join('');
  }
  const dataType = {TEXT: 'STRING', YEAR_MONTH_DAY_SECOND: 'STRING', NUMBER: 'NUMBER', BOOLEAN: 'BOOLEAN'}[field.type];
  if (!dataType) fail_('Unsupported field type. Refresh the data source schema.');
  return {name, label: field.name, dataType, semantics: {
    conceptType: field.type === 'NUMBER' ? 'METRIC' : 'DIMENSION', semanticType: field.type
  }};
}

function getSchema(request) {
  const text = requestText_(request);
  const params = configValues_(request.configParams, text);
  if (usesGatewayURL_()) selectedGateway = registeredOrigin_(params.gatewayOrigin);
  const fields = read_('schema', namespace_(params), pipeline_(params), {text}).fields;
  return {schema: fields.map(schemaField_)};
}

// Google permits pushdown only when every filter in every group is applied.
function dimensionGroups_(groups, schemaById) {
  if (!Array.isArray(groups) || !groups.length || groups.length > 32) return null;
  let count = 0;
  const output = [];
  for (const group of groups) {
    if (!Array.isArray(group) || !group.length) return null;
    const terms = [];
    for (const filter of group) {
      if (!filter || filter.type !== 'INCLUDE' || !['EQUALS', 'IN_LIST'].includes(filter.operator) ||
          !Array.isArray(filter.values) || !filter.values.length ||
          (filter.operator === 'EQUALS' && filter.values.length !== 1)) return null;
      const field = schemaById.get(filter.fieldName);
      if (!field || field.label.includes('\\') || field.label.split('.').some(p => !p || p.trim() !== p || p.startsWith('$'))) return null;
      const type = field.semantics.semanticType;
      if (!['TEXT', 'NUMBER', 'BOOLEAN'].includes(type)) return null;
      const values = [];
      for (const raw of filter.values) {
        if (typeof raw !== 'string' || ++count > 128) return null;
        if (type === 'TEXT') values.push(raw);
        if (type === 'NUMBER') {
          const value = Number(raw);
          if (!Number.isFinite(value) || Math.abs(value) > Number.MAX_SAFE_INTEGER || String(value) !== raw) return null;
          values.push(value);
        }
        if (type === 'BOOLEAN') {
          if (raw !== 'true' && raw !== 'false') return null;
          values.push(raw === 'true');
        }
      }
      terms.push({field: field.label, type, values});
    }
    output.push(terms);
  }
  return output;
}

function getData(request) {
  const text = requestText_(request);
  const params = configValues_(request.configParams, text);
  if (usesGatewayURL_()) selectedGateway = registeredOrigin_(params.gatewayOrigin);
  const body = namespace_(params);
  const pipeline = pipeline_(params);
  const sourceSchema = read_('schema', body, pipeline, {text});
  const fields = sourceSchema.fields;
  const schemaById = new Map(fields.map(field => {
    const schema = schemaField_(field);
    return [schema.name, schema];
  }));
  const groups = sourceSchema.dimensionFiltersSupported && dimensionGroups_(request.dimensionsFilters, schemaById);
  const outputFields = request.fields.filter(f => !f.forFilterOnly);
  const applyFilters = !!groups && outputFields.length > 0;
  const selectedFields = applyFilters ? outputFields : request.fields;
  if (applyFilters) body.dimensionFilters = groups;
  const schema = selectedFields.map(selected => {
    const field = schemaById.get(selected.name);
    if (!field) fail_('A requested field is unavailable. Refresh the data source schema.');
    return field;
  });
  // Published gateways advertise when they preserve the publisher's ranking across field batches.
  const workspaceDataset = usesGatewayURL_() && params.connectionId === '@datasets';
  const orderedDataset = params.connectionId === '@datasets' && sourceSchema.stableChartOrder === true;
  if (orderedDataset) body.chartOrder = true;
  if (pipeline === undefined && !orderedDataset && !workspaceDataset) body.pipeline = [{$sort: {_id: 1}}];
  body.fields = schema.map(field => field.label);
  let dateField;
  if (pipeline !== undefined) {
    if (params.sourceDateField && params.sourceDateField !== noSourceDate) {
      dateField = params.sourceDateField;
      if (!request.dateRange || !sourceDates_(params, false, text).includes(dateField)) {
        fail_('Refresh the data source and select an available source date field and report date range.');
      }
    }
  } else if (!workspaceDataset || (params.dateField && params.dateField !== noSourceDate)) {
    const dates = fields.filter(selectableDate_).map(field => field.name);
    dateField = params.dateField || (request.dateRange && dates.length === 1 && dates[0]);
    if (dateField && (!dates.includes(dateField) || !request.dateRange)) {
      fail_('Refresh the data source and select an available date field and report date range.');
    }
    if (!dateField && request.dateRange && dates.length) fail_('Choose a report date field in the data source configuration.');
  }
  if (dateField) {
    body.dateRange = {field: dateField, startDate: request.dateRange.startDate, endDate: request.dateRange.endDate};
  }
  const result = read_('query', body, pipeline, {text});
  if (!Array.isArray(result?.fields) || result.fields.length !== body.fields.length ||
      result.fields.some((name, i) => name !== body.fields[i]) ||
      !Array.isArray(result.rows) || result.rows.some(row => !Array.isArray(row) || row.length !== body.fields.length)) {
    fail_(text('The gateway returned different columns than requested. Refresh the schema and check gateway compatibility.',
      'Las columnas recibidas no coinciden con las solicitadas. Actualiza el esquema y comprueba la compatibilidad de la pasarela.'));
  }
  const rows = result.rows.map(row => ({values: row.map((value, i) => {
    if (value === null) return null;
    const type = schema[i].dataType;
    if (type === 'STRING') return String(value);
    if (typeof value !== type.toLowerCase()) fail_('A field changed type. Refresh the data source schema.');
    return value;
  })}));
  return {schema, rows, filtersApplied: applyFilters};
}

// Data Studio probes this hook before showing debug details. Reporting keys never grant them.
function isAdminUser() {
  return false;
}
