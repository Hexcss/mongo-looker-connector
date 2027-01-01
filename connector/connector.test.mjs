import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { createContext, runInContext } from 'node:vm';
import test from 'node:test';
import { Config } from './config-fixture.mjs';

const source = readFileSync(new URL('./Code.gs', import.meta.url), 'utf8');
const key = 'mlc_' + '1'.repeat(32) + '.' + 'x'.repeat(43);
const origin = 'https://demo.a.run.app';
const invoker = 'reports@example-project.iam.gserviceaccount.com';
const params = {connectionId: 'demo', database: 'sales', collection: 'daily%20orders', dateField: 'order.date'};
const range = {startDate: '2026-01-01', endDate: '2026-01-02'};
const fields = [{name: '_id', type: 'TEXT'}, {name: 'amount', type: 'NUMBER'},
  {name: 'order.date', type: 'YEAR_MONTH_DAY_SECOND'}];

function connector(origins) {
  const properties = new Map();
  const calls = [];
  const warnings = [];
  const settings = {fields, status: 200, iamStatus: 200};
  const getUserProperties = () => ({
    getKeys: () => [...properties.keys()],
    setProperty: (name, value) => properties.set(name, value),
    deleteProperty: name => properties.delete(name),
    getProperty: name => properties.get(name)
  });
  const cc = {
    AuthType: {KEY: 'KEY', PATH_KEY: 'PATH_KEY'},
    newAuthTypeResponse: () => ({
      setAuthType(type) { this.type = type; return this; },
      setHelpUrl(helpUrl) { this.helpUrl = helpUrl; return this; },
      build() { return {type: this.type, helpUrl: this.helpUrl}; }
    }),
    newUserError: () => ({setText: text => ({throwException: () => { throw new Error(text); }})}),
    getConfig: () => new Config()
  };
  const context = createContext({
    console: {warn: event => warnings.push(event)},
    DataStudioApp: {createCommunityConnector: () => cc},
    PropertiesService: {getUserProperties},
    ScriptApp: {getOAuthToken: () => 'test-user-access'},
    Utilities: {DigestAlgorithm: {}, Charset: {}, computeDigest: (_, name) => [...createHash('sha256').update(name).digest()]},
    MLC_GATEWAY_URL: origin, MLC_INVOKER: invoker,
    UrlFetchApp: {fetch(url, opts) {
      const data = opts.payload && JSON.parse(opts.payload);
      calls.push({url, data, payload: opts.payload});
      assert.equal(opts.followRedirects, false);
      let body, status = settings.status;
      if (url.startsWith('https://iamcredentials.googleapis.com/')) {
        assert.equal(url, 'https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/' + invoker + ':generateIdToken');
        assert.deepEqual({...opts.headers}, {Authorization: 'Bearer test-user-access', 'x-goog-user-project': 'example-project'});
        assert.deepEqual(data, {audience: origin, includeEmail: true});
        if (settings.iamThrows) throw new Error('upstream-private-detail');
        body = settings.iamError || {token: 'test-invoker'};
        status = settings.iamStatus;
      } else {
        const host = new URL(url).origin;
        if (origins) {
          assert.ok(origins.includes(host));
          assert.deepEqual({...opts.headers}, {'X-MLC-Token': settings.keys[host]});
          status = settings.statusByHost?.[host] ?? status;
        } else {
          assert.equal(host, origin);
          assert.deepEqual({...opts.headers}, {Authorization: 'Bearer ' + key, 'X-Serverless-Authorization': 'Bearer test-invoker'});
        }
        const routes = {
          connections: {connections: settings.connections || ['demo']},
          'connections/%40datasets/databases': {databases: ['published']},
          'collections?connectionId=%40datasets&database=published': {collections: ['weekly']},
          'connections/demo/databases': {databases: ['sales']},
          'collections?connectionId=demo&database=sales': {collections: ['daily orders']},
          schema: {stableChartOrder: settings.stableChartOrder, fields: data?.pipeline ? (settings.outputFields ?? settings.fields) : settings.fields},
          query: settings.queryReply ?? {fields: data?.fields, rows: settings.rows || [[42, 'order-001']]}
        };
        body = routes[url.slice((host + '/api/v1/').length)];
        if (url.endsWith('/schema') && !data?.pipeline && settings.sourceSchemaStatus) status = settings.sourceSchemaStatus;
        assert.ok(body);
      }
      return {getResponseCode: () => status, getContentText: () => settings.errorText ?? JSON.stringify(body),
        getHeaders: () => settings.responseHeaders ?? (settings.legacyGateway ? {} : {'X-Mlc-Dimension-Filters': '1'})};
    }}
  });
  runInContext(source, context);
  if (origins) runInContext('const MLC_GATEWAY_ORIGINS = Object.freeze(' + JSON.stringify(origins) + ');', context);
  return {api: context, calls, settings, properties, warnings};
}

test('Data Studio debug checks never grant admin access or contact a gateway', () => {
  for (const origins of [undefined, [origin]]) {
    const {api, calls, properties} = connector(origins);
    assert.equal(api.isAdminUser(), false);
    assert.equal(calls.length, 0);
    assert.equal(properties.size, 0);
  }
});

test('per-user KEY auth validates, stores, rechecks revocation and resets', () => {
  const {api, calls, settings, properties} = connector();
  const auth = api.getAuthType();
  assert.equal(auth.type, 'KEY');
  assert.equal(auth.helpUrl, 'https://github.com/Hexcss/mongo-looker-connector/blob/167f44fa033a023a149e401f98d9b25bf2ce1f94/docs/looker-studio.md#sign-in-with-a-reporting-token');
  assert.equal(api.setCredentials({key: 'bad'}).errorCode, 'INVALID_CREDENTIALS');
  assert.equal(calls.length, 0);
  assert.equal(api.setCredentials({key}).errorCode, 'NONE');
  assert.equal(api.isAuthValid(), true);
  settings.status = 401;
  assert.equal(api.isAuthValid(), false);
  settings.status = 503;
  assert.throws(() => api.isAuthValid(), /HTTP 503/);
  api.resetAuth();
  assert.equal(properties.size, 0);
});

test('reports missing IAM grant separately from malformed reporting token', () => {
  const {api, settings, properties} = connector();
  settings.iamStatus = 403;
  assert.throws(() => api.setCredentials({key}), /reporting allowlist/);
  assert.equal(properties.size, 0);
});

test('stepped discovery preserves real names and only selects BSON dates', () => {
  const {api, settings} = connector();
  api.setCredentials({key});
  let config = api.getConfig({});
  assert.equal(config.stepped, true);
  assert.deepEqual(config.questions.map(q => q.id), ['connectionId']);
  config = api.getConfig({configParams: {...params, queryMode: 'collection'}});
  assert.equal(config.stepped, false);
  assert.equal(config.dateRequired, true);
  assert.deepEqual(config.questions.filter(q => q.type === 'select').map(q => q.choices), [['demo'], ['sales'], ['daily%20orders'], ['collection', 'custom'], ['order.date']]);
  settings.fields = fields.slice(0, 2);
  config = api.getConfig({configParams: {...params, queryMode: 'collection'}});
  assert.equal(config.dateRequired, false);
  assert.equal(config.questions.filter(q => q.type === 'select').length, 4);
  assert.throws(() => api.getConfig({configParams: {connectionId: 'other'}}), /unavailable/);
});

test('typed schema, field subsets and date intervals compose with Looker filtering', () => {
  const {api, calls} = connector();
  api.setCredentials({key});
  const {schema} = api.getSchema({configParams: params});
  assert.equal(schema[1].semantics.conceptType, 'METRIC');
  assert.match(schema[2].name, /^mlc_hash_[0-9a-f]{64}$/);
  assert.equal(schema[2].label, 'order.date');
  assert.equal(schema[2].semantics.semanticType, 'YEAR_MONTH_DAY_SECOND');
  const data = api.getData({configParams: params, dateRange: range,
    fields: [{name: 'amount'}, {name: '_id', forFilterOnly: true}]});
  assert.deepEqual(JSON.parse(JSON.stringify(data.rows)), [{values: [42, 'order-001']}]);
  assert.deepEqual(Array.from(data.schema, f => f.name), ['amount', '_id']);
  assert.equal(data.filtersApplied, false);
  assert.deepEqual(calls.at(-1).data, {connectionId: 'demo', database: 'sales', collection: 'daily orders',
    pipeline: [{$sort: {_id: 1}}], fields: ['amount', '_id'], dateRange: {field: 'order.date', ...range}});
  assert.throws(() => api.getData({configParams: params, fields: [{name: 'amount'}]}), /date range/);
});

test('gateway field order and every row width must match the requested report columns', () => {
  const {api, settings} = connector();
  api.setCredentials({key});
  const columns = ['amount', 'count'];
  settings.fields = columns.map(name => ({name, type: 'NUMBER'}));
  const read = () => api.getData({configParams: {...params, dateField: undefined}, fields: columns.map(name => ({name}))});
  const valid = {fields: columns, rows: [[12, 3]]};
  for (const reply of [
    {fields: undefined}, {fields: 'amount,count'}, {fields: ['count', 'amount']}, {fields: ['amount']},
    {fields: [...columns, 'extra']}, {rows: null}, {rows: [null]}, {rows: ['12']},
    {rows: [[12, 3], [4]]}, {rows: [[12, 3, 5]]}
  ]) {
    settings.queryReply = {...valid, ...reply};
    assert.throws(read, /columns/i);
  }
  settings.queryReply = {fields: columns, rows: []};
  assert.equal(read().rows.length, 0);
  settings.queryReply = valid;
  assert.deepEqual(Array.from(read().rows[0].values), [12, 3]);
});

test('date-free collections connect directly and one eligible date defaults without selection', () => {
  const {api, settings, calls} = connector();
  api.setCredentials({key});
  const {dateField, ...namespace} = params;
  const request = {configParams: namespace, dateRange: range, fields: [{name: 'amount'}, {name: '_id'}]};
  assert.equal(api.getConfig({configParams: {...namespace, queryMode: 'collection'}}).stepped, false);
  api.getData(request);
  assert.equal(calls.at(-1).data.dateRange.field, 'order.date');
  settings.fields = fields.concat({name: 'shipped', type: 'YEAR_MONTH_DAY_SECOND'});
  assert.equal(api.getConfig({configParams: {...namespace, queryMode: 'collection'}}).stepped, true);
  assert.throws(() => api.getData(request), /Choose a report date field/);
  settings.fields = fields.slice(0, 2);
  assert.equal(api.getConfig({configParams: {...namespace, queryMode: 'collection'}}).dateRequired, false);
  api.getData({...request, dateRange: undefined});
  assert.equal(calls.at(-1).data.dateRange, undefined);
});

test('IAM diagnostics allowlist reason codes and never echo response or transport details', () => {
  const {api, settings, warnings} = connector();
  settings.iamStatus = 403;
  const info = {'@type': 'type.googleapis.com/google.rpc.ErrorInfo', reason: 'USER_PROJECT_DENIED'};
  settings.iamError = {error: {message: 'upstream-private-detail', details: [info]}};
  assert.throws(() => api.setCredentials({key}), /HTTP 403, USER_PROJECT_DENIED/);
  assert.equal(warnings.pop(), 'reporting_auth stage=iam status=403 reason=USER_PROJECT_DENIED');
  info.reason = 'upstream-private-detail';
  assert.throws(() => api.setCredentials({key}), /HTTP 403, HTTP_ERROR/);
  assert.equal(warnings.pop(), 'reporting_auth stage=iam status=403 reason=HTTP_ERROR');
  settings.iamThrows = true;
  assert.throws(() => api.setCredentials({key}), /could not contact iam/);
  assert.equal(warnings.pop(), 'reporting_auth stage=iam status=0 reason=FETCH_FAILED');
});

const customFields = [{name: 'revenue', type: 'NUMBER'}, {name: 'lastOrder', type: 'YEAR_MONTH_DAY_SECOND'}];
const pipeline = '[\n  {"$match":{"comment":"100% / %2F","serial":9007199254740993}},\n' +
  '  {"$project":{"revenue":"$amount","lastOrder":"$order.date"}},{"$sort":{"2":-1,"1":1}}\n]';
const custom = {...params, queryMode: 'custom', pipeline};

test('stepped raw source setup offers a private pipeline editor and optional source date', () => {
  const {api, calls, settings} = connector();
  settings.outputFields = customFields;
  settings.fields = fields.concat({name: 'none', type: 'YEAR_MONTH_DAY_SECOND'});
  api.setCredentials({key});
  const mode = api.getConfig({configParams: params});
  assert.deepEqual(mode.questions.at(-1).labels, ['Collection documents', 'Custom aggregation']);
  assert.equal(mode.stepped, true);
  const editor = api.getConfig({configParams: {...custom, pipeline: ''}});
  assert.equal(editor.stepped, true);
  const question = editor.questions.at(-1);
  assert.deepEqual([question.id, question.type, question.dynamic, question.override], ['pipeline', 'textarea', true, false]);
  assert.ok(Array.isArray(JSON.parse(question.example)));
  assert.ok(question.example.includes('\n'));
  assert.equal(calls.filter(call => call.url.endsWith('/schema')).length, 0);
  const dates = api.getConfig({configParams: custom}).questions.at(-1);
  assert.equal(dates.id, 'sourceDateField');
  assert.deepEqual(dates.labels, ['No date filter', 'order.date', 'none']);
  for (const [index, required] of [[0, false], [1, true], [2, true]]) {
    const final = api.getConfig({configParams: {...custom, sourceDateField: dates.choices[index]}});
    assert.equal(final.stepped, false);
    assert.equal(final.dateRequired, required);
  }
  settings.fields = [];
  assert.equal(api.getConfig({configParams: custom}).dateRequired, false);
  settings.sourceSchemaStatus = 413;
  assert.equal(api.getConfig({configParams: custom}).dateRequired, false);
  assert.throws(() => api.getConfig({configParams: {...custom, sourceDateField: 'order.date'}}), /gateway limit/i);
  settings.sourceSchemaStatus = 403;
  assert.throws(() => api.getConfig({configParams: custom}), /access denied/i);
  settings.sourceSchemaStatus = 200;
  settings.outputFields = [];
  assert.throws(() => api.getConfig({configParams: custom}), /no .*fields/i);
});

test('uses exact JSON in output schema and data queries and filters only selected source dates', () => {
  const {api, calls, settings} = connector();
  settings.outputFields = customFields;
  settings.rows = [[42]];
  api.setCredentials({key});
  assert.deepEqual(Array.from(api.getSchema({configParams: custom}).schema, f => f.name), ['revenue', 'lastOrder']);
  const report = {configParams: custom, fields: [{name: 'revenue'}], dateRange: range};
  assert.equal(api.getData(report).rows[0].values[0], 42);
  assert.equal(calls.at(-1).data.dateRange, undefined);
  assert.equal(calls.filter(call => call.url.endsWith('/schema') && !call.data.pipeline).length, 0);
  for (const call of calls.filter(call => call.data?.pipeline)) {
    assert.ok(call.payload.includes(pipeline), 'changed numeric literals, key order or percent sequences');
    assert.equal(call.data.pipeline.length, 3);
    assert.equal(call.data.collection, 'daily orders');
  }
  api.getData({...report, configParams: {...custom, sourceDateField: 'order.date'}});
  assert.deepEqual(calls.at(-1).data.dateRange, {field: 'order.date', ...range});
  for (const sourceDateField of ['lastOrder', 'amount']) {
    assert.throws(() => api.getData({...report, configParams: {...custom, sourceDateField}}), /date field/i);
  }
  assert.throws(() => api.getData({...report, configParams: {...custom, sourceDateField: 'order.date'}, dateRange: undefined}), /date range/i);
  assert.throws(() => api.getData({...report, fields: [{name: 'amount'}]}), /unavailable/);
});

test('rejects invalid JSON and stale custom configurations without falling back to a raw collection', () => {
  const {api, calls, settings} = connector();
  api.setCredentials({key});
  assert.throws(() => api.getConfig({configParams: {...custom, pipeline: {}}}), /JSON array/i);
  for (const value of ['', '  ', '[', 'null', '{}', '[],"fields":["other"]']) {
    assert.throws(() => api.getSchema({configParams: {...custom, pipeline: value}}), /JSON array/i);
  }
  assert.throws(() => api.getSchema({configParams: {...params, queryMode: 'typo'}}), /query mode/i);
  assert.equal(calls.filter(call => call.url.endsWith('/schema')).length, 0);
  settings.status = 400;
  assert.throws(() => api.getSchema({configParams: custom}), /aggregation pipeline/i);
});

test('published datasets have no custom mode and keep their configured pipeline and restrictions', () => {
  const {api, calls, settings} = connector();
  settings.connections = ['@datasets'];
  api.setCredentials({key});
  const published = {connectionId: '%40datasets', database: 'published', collection: 'weekly'};
  const config = api.getConfig({configParams: published});
  assert.deepEqual(config.questions.map(q => q.id), ['connectionId', 'collection', 'dateField', 'fieldSummary']);
  assert.equal(config.stepped, false);
  api.getData({configParams: published, fields: [{name: 'amount'}, {name: '_id'}], dateRange: range});
  assert.deepEqual(calls.at(-1).data.pipeline, [{$sort: {_id: 1}}]);
  settings.rows = [[42]];
  settings.stableChartOrder = true;
  api.getData({configParams: published, fields: [{name: 'amount'}], dateRange: range});
  assert.equal(calls.at(-1).data.pipeline, undefined);
  assert.equal(calls.at(-1).data.chartOrder, true);
  const before = calls.length;
  const forged = {configParams: {...published, queryMode: 'custom', pipeline: '[]'}};
  assert.throws(() => api.getSchema(forged), /published dataset/i);
  assert.throws(() => api.getData({...forged, fields: [{name: 'amount'}]}), /published dataset/i);
  assert.equal(calls.length, before);
});

test('published source uses its fixed namespace in setup, schema and data for both saved forms', () => {
  const {api, calls, settings} = connector();
  settings.connections = ['@datasets', 'demo'];
  settings.fields = [{name: 'revenue', type: 'NUMBER'}];
  settings.rows = [[42]];
  api.setCredentials({key});
  for (const languageCode of ['en', 'es-ES']) {
    const next = api.getConfig({languageCode, configParams: {connectionId: '%40datasets'}});
    assert.deepEqual(next.questions.map(q => q.name), languageCode === 'en'
      ? ['Data source', 'Published dataset'] : ['Origen de datos', 'Conjunto de datos publicado']);
    assert.deepEqual(next.questions[0].choices, ['%40datasets', 'demo']);
    assert.deepEqual(next.questions[0].labels, [languageCode === 'en' ? 'Published datasets' : 'Conjuntos de datos publicados', 'demo']);
    for (const extra of [{}, {database: 'published'}]) {
      const configParams = {connectionId: '%40datasets', collection: 'weekly', ...extra};
      const done = api.getConfig({configParams, languageCode});
      assert.equal(done.questions.at(-1).text, languageCode === 'en' ? '1 published field · revenue' : '1 campo publicado · revenue');
      assert.equal(api.getSchema({configParams}).schema[0].name, 'revenue');
      assert.equal(api.getData({configParams, fields: [{name:'revenue'}]}).rows[0].values[0], 42);
    }
  }
  assert.ok(calls.filter(c => c.url.endsWith('/schema') || c.url.endsWith('/query'))
    .every(c => c.data.connectionId === '@datasets' && c.data.database === 'published'));
  assert.ok(!calls.some(c => c.url.endsWith('/databases')));
  const forged = {configParams: {connectionId: '%40datasets', database: 'private', collection: 'weekly'}};
  const before = calls.length;
  assert.throws(() => api.getConfig({...forged, languageCode:'es'}), /publicad/i);
  assert.throws(() => api.getSchema(forged), /published/i);
  assert.throws(() => api.getData({...forged, fields: [{name:'revenue'}]}), /published/i);
  assert.equal(calls.length, before);
});

test('sample summary lists up to five permitted output names and never fetches rows or leaks source fields', () => {
  const {api, calls, settings} = connector();
  settings.fields = [{name:'unprojected_source', type:'TEXT'}];
  settings.outputFields = Array.from({length: 7}, (_, i) => ({name:'result' + i, type:'TEXT'}));
  settings.rows = [['private-row-content']];
  api.setCredentials({key});
  for (const languageCode of ['en', 'es-419', 'fr']) {
    const start = calls.length;
    const {questions} = api.getConfig({configParams:custom, languageCode});
    const summary = questions.at(-1);
    assert.equal(summary.type, 'info');
    assert.equal(summary.text, (languageCode === 'es-419' ? '7 campos de la muestra' : '7 sampled fields') +
      ' · result0, result1, result2, result3, result4, …');
    assert.doesNotMatch(summary.text, /private-row|unprojected_source|result[56]/);
    assert.equal(calls.slice(start).filter(c => c.url.endsWith('/schema')).length, 2);
    assert.ok(!calls.slice(start).some(c => c.url.endsWith('/query')));
  }
  const longName = '📈'.repeat(60);
  settings.outputFields = [{name: longName, type: 'NUMBER'}];
  assert.equal(api.getConfig({configParams: custom}).questions.at(-1).text,
    '1 sampled field · ' + '📈'.repeat(47) + '…');
  assert.equal(api.getSchema({configParams: custom}).schema[0].label, longName);
});

test('Spanish setup retains identifiers and localizes help, validation and gateway errors', () => {
  const {api, settings} = connector();
  api.setCredentials({key});
  const config = configParams => api.getConfig({languageCode:'ES-mx', configParams});
  const mode = config(params).questions.at(-1);
  assert.deepEqual(mode.labels, ['Documentos de la colección','Agregación personalizada']);
  assert.deepEqual(mode.choices, ['collection','custom']);
  assert.match(mode.help, /colección/);
  const editor = config({...custom, pipeline:''}).questions.at(-1);
  assert.equal(editor.name, 'Pipeline de agregación de MongoDB (JSON)');
  assert.match(editor.help, /etapas/);
  const dates = config(custom).questions.at(-1);
  assert.equal(dates.name, 'Filtrar documentos de origen por fecha (UTC)');
  assert.match(dates.help, /antes/);
  assert.equal(dates.choices[0], '%24none');
  assert.equal(dates.labels[0], 'Sin filtro de fecha');
  assert.throws(() => config({...custom, pipeline:'{' }), /array JSON/i);
  assert.throws(() => config({connectionId:'missing'}), /disponible/i);
  settings.status = 403;
  assert.throws(() => config(params), /acceso denegado/i);
  assert.throws(() => api.getConfig({languageCode:'fr', configParams:params}), /Access denied/);
});


test('PATH_KEY keeps each reporting token on its registered HTTPS gateway', () => {
  const second = 'https://second.example.org';
  const {api, calls, settings, properties} = connector([origin, second]);
  settings.keys = {[origin]: key, [second]: key.replace('1111', '2222')};
  assert.equal(api.getAuthType().type, 'PATH_KEY');
  assert.equal(api.setCredentials({pathKey: {path: 'https://unregistered.example', key}}).errorCode, 'INVALID_CREDENTIALS');
  assert.equal(calls.length, 0);
  for (const path of [origin, second]) {
    assert.equal(api.setCredentials({pathKey: {path: path + '/', key: settings.keys[path]}}).errorCode, 'NONE');
  }
  assert.equal(api.isAuthValid(), true);
  settings.statusByHost = {[second]: 401};
  assert.equal(api.isAuthValid(), true);
  settings.statusByHost = {[second]: 503};
  assert.equal(api.isAuthValid(), true);
  const config = api.getConfig({});
  assert.deepEqual(config.questions[0].choices, [origin, second].map(encodeURIComponent));
  settings.connections = ['@datasets'];
  const saved = {gatewayOrigin: encodeURIComponent(origin), connectionId: '%40datasets', collection: 'weekly'};
  const ready = api.getConfig({configParams: saved});
  assert.equal(ready.stepped, false);
  assert.equal(ready.dateRequired, false);
  settings.stableChartOrder = true;
  const dated = {...saved, dateField: 'order.date'};
  assert.equal(api.getConfig({configParams: dated}).dateRequired, true);
  settings.rows = [[42]];
  api.getData({configParams: saved, fields: [{name: 'amount'}], dateRange: range});
  assert.deepEqual(calls.at(-1).data, {connectionId: '@datasets', database: 'published', collection: 'weekly', chartOrder: true, fields: ['amount']});
  api.getData({configParams: dated, fields: [{name: 'amount'}], dateRange: range});
  assert.deepEqual(calls.at(-1).data.dateRange, {field: 'order.date', ...range});
  api.getSchema({configParams: saved});
  assert.ok(calls.at(-1).url.startsWith(origin + '/'));
  const count = calls.length;
  assert.throws(() => api.getSchema({configParams: {...saved, gatewayOrigin: 'https://other.example'}}), /Authorize|registered/);
  assert.equal(calls.length, count);
  assert.ok(calls.every(call => !call.url.includes('iamcredentials.googleapis.com')));
  api.resetAuth();
  assert.equal(properties.size, 0);
});

test('pushes all include equality and list filters on output fields for raw, custom and published data', () => {
  const {api, calls, settings} = connector();
  api.setCredentials({key});
  settings.fields = [{name:'order', type:'TEXT'}, {name:'zone.region', type:'TEXT'}, {name:'paid', type:'BOOLEAN'}, {name:'amount', type:'NUMBER'}];
  settings.rows = [['order-001']];
  const regionId = api.getSchema({configParams:{...params, dateField:''}}).schema[1].name;
  const eq = (fieldName, values, operator = 'EQUALS') => ({fieldName, values, operator, type:'INCLUDE'});
  const request = {fields:[{name:'order'}, {name:regionId,forFilterOnly:true}, {name:'paid',forFilterOnly:true}],
    dimensionsFilters:[[eq(regionId,['$north','south'],'IN_LIST'),eq('paid',['true'])], [eq('amount',['42'])]]};
  for (const configParams of [
    {...params,dateField:''}, {...custom,dateField:'',sourceDateField:'%24none'}, {connectionId:'%40datasets',collection:'weekly'}
  ]) {
    const data = api.getData({...request,configParams});
    assert.equal(data.filtersApplied,true);
    assert.deepEqual(Array.from(data.schema,f=>f.name),['order']);
    assert.deepEqual(calls.at(-1).data.fields,['order']);
    assert.deepEqual(calls.at(-1).data.dimensionFilters,[
      [{field:'zone.region',type:'TEXT',values:['$north','south']},{field:'paid',type:'BOOLEAN',values:[true]}],
      [{field:'amount',type:'NUMBER',values:[42]}]
    ]);
  }
});

test('unsupported filters or a legacy gateway return the complete unfiltered field set', () => {
  const {api, calls, settings} = connector();
  api.setCredentials({key});
  settings.fields = [{name:'region',type:'TEXT'}, {name:'amount',type:'NUMBER'}];
  settings.rows = [['north',42]];
  const clause = {fieldName:'amount', type:'INCLUDE',operator:'EQUALS', values:['42']};
  const base = {configParams:{...params,dateField:''},fields:[{name:'region'},{name:'amount',forFilterOnly:true}]};
  for (const bad of [{type:'EXCLUDE'}, {operator:'REGEXP_PARTIAL_MATCH'}, {fieldName:'unknown'},
    {values:['9007199254740993']}, {values:['42','43']}, {values:[]}, {values:['abc']}]) {
    const data = api.getData({...base,dimensionsFilters:[[clause],[{...clause,...bad}]]});
    assert.equal(data.filtersApplied,false);
    assert.deepEqual(calls.at(-1).data.fields,['region','amount']);
    assert.equal(calls.at(-1).data.dimensionFilters,undefined);
  }
  settings.legacyGateway=true;
  const data = api.getData({...base, dimensionsFilters:[[clause]]});
  assert.equal(data.filtersApplied,false);
  assert.deepEqual(Array.from(data.schema,f=>f.name),['region','amount']);
  assert.equal(calls.at(-1).data.dimensionFilters,undefined);
});

test('query errors localize safe request and stage references while preserving authorization messages', () => {
  const {api,settings}=connector();
  api.setCredentials({key});
  const headerId='0123456789abcdef'.repeat(2);
  const bodyId='fedcba9876543210'.repeat(2);
  settings.errorText=JSON.stringify({error:{code:'invalid_request',reason:'invalid_stage',
    stage:2,requestId:bodyId,message:'unauthorized row content'}});
  settings.responseHeaders={'X-ReQuEsT-Id':headerId};
  settings.status=400;
  for (const [languageCode,expected] of [['es-MX','Etapa 2. ID de solicitud '],['en','Stage 2. Request ID ']]) {
    assert.throws(()=>api.getData({languageCode,configParams:custom,fields:[{name:'amount'}]}),
      e=>e.message.includes(expected+headerId) && !e.message.includes(bodyId) && !e.message.includes('unauthorized row content'));
  }
  settings.responseHeaders={};
  assert.throws(()=>api.getSchema({languageCode:'es',configParams:custom}), new RegExp('ID de solicitud '+bodyId));
  settings.status=403;
  assert.throws(()=>api.getSchema({languageCode:'es',configParams:custom}),e=>
    e.message.includes('Acceso denegado') && e.message.includes(bodyId) && !e.message.includes('Etapa') && !e.message.includes('unauthorized'));
});

test('rejects malformed or forged diagnostic fields and preserves legacy gateway errors', () => {
  const {api,settings}=connector();
  api.setCredentials({key});
  settings.status=400;
  const id='a'.repeat(32);
  for (const bad of [id+'\n', id+'X', ['private response text'], '<b>private response text</b>']) {
    settings.responseHeaders={'X-Request-ID':bad};
    for (const details of [
      {requestId:bad,code:'invalid_request',reason:'stage_value',stage:33},
      {requestId:bad,code:'invalid_request',reason:'stage_value',stage:'2'},
      {requestId:bad,code:'invalid_request',reason:'unknown_reason',stage:1},
      {requestId:bad,code:'unauthorized',reason:'stage_value',stage:1}]) {
      settings.errorText=JSON.stringify({error:{...details,message:'private response text'}});
      assert.throws(()=>api.getSchema({configParams:custom}),e=>e.message.includes('gateway rejected the aggregation') &&
        !/Request ID|Stage [0-9]|private response text|aaaaaaa/.test(e.message));
    }
  }
  settings.responseHeaders={'X-Request-ID':id};
  settings.errorText='<html>private response text</html>';
  assert.throws(()=>api.getSchema({configParams:custom}),e=>e.message.includes('Request ID '+id) &&
    !e.message.includes('private response text'));
});

test('gallery approval binds a key to one registration and links to the publisher instructions', () => {
  const {api, calls, settings, properties} = connector([origin]);
  settings.keys = {[origin]: key};
  runInContext("const MLC_HELP_URL = 'https://product.example.org/setup'; const MLC_REGISTRATIONS = Object.freeze({" +
    JSON.stringify(origin) + ":'new-approval'});", api);
  properties.set('mlc.reportingKey:' + origin, key);
  properties.set('mlc.reportingKey:previous:' + origin, key);
  assert.equal(api.isAuthValid(), false);
  assert.equal(calls.length, 0);
  assert.equal(api.getAuthType().helpUrl, 'https://product.example.org/setup');
  assert.equal(api.setCredentials({pathKey:{path:origin,key}}).errorCode, 'NONE');
  assert.equal(api.isAuthValid(), true);
  assert.equal(properties.get('mlc.reportingKey:new-approval:' + origin), key);
  api.resetAuth();
  assert.equal(properties.size, 0);
});
