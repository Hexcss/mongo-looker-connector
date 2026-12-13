import assert from 'node:assert/strict';
import { after, before, test } from 'node:test';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { chromium } from 'playwright';
import { verifyOperations } from './hosted-operations.js';
import { fileURLToPath } from 'node:url';

let server, browser, origin;
before(async () => {
  server = createServer(async (request, response) => {
    const loginAsset = { '/': 'login.html', '/login.js': 'login.js', '/login.css': 'login.css' }[request.url];
    const name = { '/admin/': 'index.html', '/admin/console.js': 'console.js',
      '/admin/console.css': 'console.css', '/admin/mark.svg': 'mark.svg', '/admin/inter.woff2': 'inter.woff2' }[request.url] || loginAsset;
    try {
      const directory = loginAsset ? '../../internal/hosted/' : '../../internal/console/static/';
      const asset = await readFile(new URL(directory + name, import.meta.url));
      const type = { html: 'text/html', js: 'text/javascript', css: 'text/css', svg: 'image/svg+xml', woff2: 'font/woff2' }[name.split('.').pop()];
      response.writeHead(200, { 'Content-Type': type, 'Content-Security-Policy': "default-src 'self'; script-src 'self'; style-src 'self'" }).end(asset);
    } catch { response.writeHead(404).end(); }
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  origin = 'http://127.0.0.1:' + server.address().port;
  browser = await chromium.launch();
});
after(async () => {
  await browser?.close();
  if (server?.listening) await new Promise(resolve => server.close(resolve));
});

async function fixture(t, viewport, {
  role = 'owner', rotate = false, start = 'connections', users = [], drafts = [], tokens = [], datasets = [],
  events = [], retentionDays = 90, source = 'warehouse',
  impact = { datasets: [], fields: [], grants: [], redacted: false },
  validation = { valid: true, rowCount: 3, empty: false, reportFields: ['amount'], missingFields: [] }
} = {}) {
  const page = await browser.newPage({ viewport });
  t.after(() => page.close());
  page.setDefaultTimeout(4500);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  t.after(() => assert.deepEqual(errors, []));
  const connections = [{ id: source, grantRevision: 'warehouse-v1', managed: false, revision: '', databases: { reporting: ['orders', 'regions'] } }];
  const mcpTokens = [];
  let mcpEnabled = false;
  const requests = [];
  const reads = [];
  const fields = [{ name: 'order_id', type: 'TEXT' }, { name: 'region', type: 'TEXT' }, { name: 'amount', type: 'NUMBER' }];
  const sample = { fields, filterableFields: fields.map(f => f.name), rows: [['SO-1048', 'West', 127], ['SO-1052', 'South', 86], ['SO-1045', 'North', 42]] };
  const launch = id => ({ datasetId: id, url: 'https://lookerstudio.google.com/datasources/create?connectorId=example&connectorConfig=' + encodeURIComponent(JSON.stringify({ collection: id })) });
  await page.route('**/api/v1/admin/**', async route => {
    const request = route.request();
    const [resource, id, action] = new URL(request.url()).pathname.split('/').slice(4);
    const method = request.method();
    const body = request.postDataJSON();
    const result = data => route.fulfill({ json: data });
    if (method !== 'GET') {
      assert.equal(request.headers()['content-type'], 'application/json');
      assert.equal(request.headers()['x-mlc-request'], 'console');
      requests.push({ resource, id, action, method, body, raw: request.postData() });
    }
    if (method === 'GET') reads.push({ resource, id, action });
    if (resource === 'me') return result({ id: 'self', email: 'analyst@example.invalid', role, operator: role === 'owner' && !rotate, mustChangePassword: rotate });
    if (resource === 'workspace') {
      if (id === 'drafts') {
        if (!action) return result({ drafts });
        const index = drafts.findIndex(d => d.id === action);
        if (index < 0) return route.fulfill({ status: 404 });
        if (method === 'GET') return result(drafts[index]);
        if (method === 'DELETE') {
          drafts.splice(index, 1);
          return route.fulfill({ status: 204 });
        }
      }
      if (id === 'preview') return result(sample);
      if (id === 'looker') return result(launch(action));
      if (datasets.some(d => d.id === body.id)) return route.fulfill({ status: 409, json: { error: { message: 'Dataset already exists.' } } });
      datasets.push({ ...body, fields, pipelineText: JSON.stringify(body.pipeline), revision: 'w1' });
      return result(launch(body.id));
    }
    if (resource === 'password') return route.fulfill({ status: 204 });
    if (resource === 'users' || resource === 'bootstrap-owner') {
      if (method === 'GET') return result({ users });
      const user = id ? users.find(u => u.id === id) : { id: String(users.length), email: body.email, role: body.role || 'owner', primary: resource === 'bootstrap-owner', mustChangePassword: true };
      if (!id) users.push(user);
      user.revision = id ? 'updated' : 'created';
      if (method === 'PUT') { Object.assign(user, body); return result({ user }); }
      return result({ user, temporaryPassword: 'fixture-temporary-password' });
    }
    if (resource === 'readiness') return result({ status: 'ready' });
    if (resource === 'audit') {
      if (method === 'GET') return result({ events, retentionDays });
      retentionDays = body.retentionDays;
      return route.fulfill({ status: 204 });
    }
    if (resource === 'connections') {
      if (action === 'test' && method === 'POST') return result({ status: 'ready', databases: 1 });
      if (method === 'GET') return result({ connections });
      if (method === 'POST') connections.push({ id: body.id, databases: body.databases, managed: true, revision: 'r1' });
      if (method === 'PUT') Object.assign(connections.find(c => c.id === id), { databases: body.databases, revision: 'r2' });
      if (method === 'DELETE') connections.splice(connections.findIndex(c => c.id === id), 1);
      return result({});
    }
    if (resource === 'impact') return result(impact);
    if (resource === 'datasets') {
      if (method === 'GET') return result({ datasets: datasets.map(d => ({ grantRevision: 'dataset-v1', ...d })) });
      if (id === 'validate') return result(validation);
      if (method === 'POST') datasets.push({ ...body, pipelineText: body.pipeline.length ? '[{"$match":{"serial":9007199254740993}}]' : '[]', revision: 'ds1' });
      if (method === 'PUT') Object.assign(datasets.find(d => d.id === id), body, { revision: 'ds2' });
      if (method === 'DELETE') datasets.splice(datasets.findIndex(d => d.id === id), 1);
      return result({});
    }
    if (resource === 'preview') return body.connectionId === '@datasets'
      ? result({ fields: ['_id', 'amount'], rows: [['order-001', 42]] })
      : result({ fields: ['item', 'amount'], rows: [['Lathe', 42]] });
    if (resource === 'mcp') {
      if (!id) {
        if (method === 'PUT') mcpEnabled = body.enabled;
        return result({ enabled: mcpEnabled, endpoint: 'https://gateway.example/mcp' });
      }
      if (id !== 'tokens') return route.abort();
      if (method === 'GET') return result({ tokens: mcpTokens });
      if (method === 'POST') {
        const token = { id: 'mcp-1', ...body, revoked: false, createdAt: new Date().toISOString() };
        mcpTokens.push(token);
        return result({ token, secret: 'fixture-mcp-once' });
      }
      const token = mcpTokens.find(item => item.id === action);
      if (method === 'PUT') token.expiresAt = body.expiresAt;
      if (method === 'DELETE') token.revoked = true;
      return route.fulfill({ status: 204 });
    }
    if (resource === 'tokens') {
      if (method === 'GET') return result({ tokens });
      if (method === 'POST') {
        const old = tokens.find(token => token.id === id);
        const token = { id: 'fixture-token', label: body.label, grants: body.grants || old?.grants, createdAt: '2026-05-02T10:00:00Z',
          revoked: false, expiresAt: body.expiresAt || old?.expiresAt, replaces: old?.id };
        tokens.push(token);
        return result({ token, secret: 'mlc_browser_test_value' });
      }
      const token = tokens.find(token => token.id === id);
      if (method === 'PUT') token.expiresAt = body.expiresAt;
      if (method === 'DELETE') token.revoked = true;
      return result({});
    }
    return route.abort();
  });
  await page.goto(origin + '/admin/#' + start);
  await page.getByRole('main').getByRole('heading', { level: 1 }).waitFor();
  return { page, requests, reads };
}

test('create, rotate, update and delete a multi-database connection with revision checks', async t => {
  const { page, requests } = await fixture(t);
  assert.equal(await page.getByRole('button', { name: 'Edit connection' }).count(), 0);
  await page.getByRole('button', { name: 'Add connection' }).click();
  let dialog = page.getByRole('dialog');
  await dialog.getByLabel('Connection ID').fill('sales');
  await dialog.getByLabel('Connection URI').fill('mongodb+srv://fixture.invalid');
  await dialog.getByLabel('Database name').fill('crm');
  await dialog.getByLabel('Collections').fill('accounts\nleads');
  await dialog.getByRole('button', { name: 'Add database' }).click();
  await dialog.getByLabel('Database name').nth(1).fill('reports');
  await dialog.getByLabel('Collections').nth(1).fill('daily');
  await dialog.getByRole('button', { name: 'Save connection' }).click();
  await page.getByRole('button', { name: 'sales Console managed', exact: true }).click();
  assert.deepEqual(requests.at(-1).body, { id: 'sales', uri: 'mongodb+srv://fixture.invalid', databases: { crm: ['accounts', 'leads'], reports: ['daily'] } });
  await page.getByRole('button', { name: 'Edit connection' }).click();
  assert.equal(await dialog.getByLabel('Connection URI').inputValue(), '');
  await dialog.getByLabel('Collections').first().fill('accounts');
  await dialog.getByRole('button', { name: 'Review changes' }).click();
  await dialog.getByRole('heading', { name: 'Change impact' }).waitFor();
  assert.deepEqual(requests.at(-1).body.connection.databases, { crm: ['accounts'], reports: ['daily'] });
  await dialog.getByRole('button', { name: 'Save connection' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.deepEqual(requests.at(-1).body, { revision: 'r1', databases: { crm: ['accounts'], reports: ['daily'] } });
  await page.getByRole('button', { name: 'Edit connection' }).click();
  await dialog.getByLabel('Connection URI').fill('mongodb+srv://rotated.invalid');
  await dialog.getByRole('button', { name: 'Review changes' }).click();
  await dialog.getByRole('heading', { name: 'Change impact' }).waitFor();
  assert.equal(requests.at(-1).body.connection.rotateCredential, true);
  assert.ok(!requests.at(-1).raw.includes('rotated.invalid'));
  await dialog.getByRole('button', { name: 'Save connection' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(requests.at(-1).body.uri, 'mongodb+srv://rotated.invalid');
  await page.getByRole('button', { name: 'Delete connection' }).click();
  await dialog.getByRole('button', { name: 'Delete connection' }).click();
  await page.getByRole('button', { name: 'sales Console managed', exact: true }).waitFor({ state: 'hidden' });
  assert.deepEqual(requests.at(-2).body, { connection: { id: 'sales', revision: 'r2' }, delete: true });
  assert.deepEqual(requests.at(-1).body, { revision: 'r2' });
});

test('preview preserves exact input and field order and handles invalid JSON', async t => {
  const { page, requests } = await fixture(t);
  await page.goto(origin + '/admin/#preview');
  await page.getByLabel('Aggregation pipeline').fill('[{');
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('alert').waitFor();
  assert.equal(requests.length, 0);
  await page.getByLabel('Aggregation pipeline').fill('[{"$match":{"id":9007199254740993}}]');
  await page.getByLabel('Output fields').fill('item\namount');
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('cell', { name: 'Lathe' }).waitFor();
  assert.deepEqual(requests[0].body.fields, ['item', 'amount']);
  assert.equal(requests[0].body.database, 'reporting');
  assert.ok(requests[0].raw.includes('9007199254740993'));
  await page.getByLabel('Output fields').fill('');
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('cell', { name: 'Lathe' }).waitFor();
  assert.ok(!('fields' in requests[1].body));
});

async function navigateOnPhone(page, name) {
  await page.getByRole('button', { name: 'Open menu' }).click();
  const menu = page.getByRole('dialog', { name: 'Navigation' });
  await menu.getByRole('link', { name, exact: true }).click();
  await menu.waitFor({ state: 'hidden' });
}

test('issue and revoke a narrowly scoped token at mobile width', async t => {
  const { page, requests } = await fixture(t, { width: 390, height: 844 });
  await navigateOnPhone(page, 'Access tokens');
  await page.getByRole('button', { name: 'Issue token' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Token label').fill('Finance');
  await dialog.getByLabel('orders', { exact: true }).check();
  await dialog.getByLabel('regions', { exact: true }).check();
  await dialog.getByRole('button', { name: 'Issue token' }).click();
  await dialog.getByLabel('Token secret').waitFor();
  assert.equal(await dialog.getByLabel('Token secret').inputValue(), 'mlc_browser_test_value');
  assert.deepEqual(requests[0].body.grants, [
    { connectionId: 'warehouse', database: 'reporting', collection: 'orders', grantRevision: 'warehouse-v1' },
    { connectionId: 'warehouse', database: 'reporting', collection: 'regions', grantRevision: 'warehouse-v1' }
  ]);
  await dialog.getByRole('button', { name: 'Done' }).click();
  assert.equal(await page.getByLabel('Token secret').count(), 0);
  await page.getByRole('button', { name: 'Revoke Finance' }).click();
  await dialog.getByRole('button', { name: 'Revoke token' }).click();
  await page.getByText('Revoked', { exact: true }).waitFor();
  assert.equal(requests.at(-1).method, 'DELETE');
  assert.equal(requests.at(-1).id, 'fixture-token');
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

test('an access denial outside the JSON API tells the operator how to recover', async t => {
  const { page } = await fixture(t);
  await page.route('**/api/v1/admin/connections', route => route.fulfill({
    status: 403, contentType: 'text/html', body: '<h1>Forbidden</h1>'
  }));
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByText(/ask a workspace owner to check your role/i).waitFor();
});

test('a failed catalog fetch can be retried and a new empty installation stays usable', async t => {
  const { page } = await fixture(t);
  let fails = true;
  await page.route('**/api/v1/admin/connections', route => fails
    ? route.fulfill({ status: 503, json: { error: { message: 'Catalog unavailable.' } } })
    : route.fulfill({ json: { connections: [] } }));
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByRole('alert').waitFor();
  fails = false;
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByRole('heading', { name: 'No connections yet' }).waitFor();
  await page.getByRole('button', { name: 'Add connection' }).click();
  await page.keyboard.press('Escape');
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await page.goto(origin + '/admin/#preview');
  await page.getByRole('link', { name: 'Open Connections' }).waitFor();
  await page.getByRole('link', { name: 'Access tokens' }).click();
  assert.ok(await page.getByRole('button', { name: 'Issue token' }).isDisabled());
});

test('an open editor retains the revision it actually displayed during a background refresh', async t => {
  const { page, requests } = await fixture(t);
  const record = { id: 'warehouse', managed: true, revision: 'old', databases: { reporting: ['orders'] } };
  let reply;
  await page.route('**/api/v1/admin/connections', async route => {
    if (record.revision === 'new' && !reply) await new Promise(resolve => { reply = resolve; });
    return route.fulfill({ json: { connections: [record] } });
  });
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByRole('button', { name: 'Edit connection' }).waitFor();
  record.revision = 'new';
  const response = page.waitForResponse(res => new URL(res.url()).pathname === '/api/v1/admin/connections');
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByRole('button', { name: 'Edit connection' }).click();
  await page.getByLabel('Connection ID').waitFor();
  reply();
  await response;
  await page.getByRole('button', { name: 'Review changes' }).click();
  await page.getByRole('button', { name: 'Save connection' }).click();
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  assert.equal(requests.at(-1).body.revision, 'old');
});

test('publish a stable schema, issue a field-scoped grant, republish and delete a dataset', async t => {
  const { page, requests } = await fixture(t, { width: 390, height: 844 });
  await navigateOnPhone(page, 'Datasets');
  await page.getByRole('button', { name: 'Publish dataset' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Dataset ID').fill('sales');
  const pipeline = '[{"$match":{"serial":9007199254740993}}]';
  await dialog.getByLabel('Saved pipeline').fill(pipeline);
  await dialog.getByLabel('Field name').fill('_id');
  await dialog.getByRole('button', { name: 'Add field' }).click();
  await dialog.getByLabel('Field name').nth(1).fill('amount');
  await dialog.getByLabel('Field type').nth(1).selectOption('NUMBER');
  await dialog.getByRole('button', { name: 'Validate report' }).click();
  await dialog.getByRole('button', { name: 'Publish dataset' }).click();
  await page.getByRole('button', { name: 'Edit dataset sales' }).waitFor();
  const publish = requests.at(-1);
  assert.equal(publish.body.collection, 'orders');
  assert.deepEqual(publish.body.fields, [{ name: '_id', type: 'TEXT' }, { name: 'amount', type: 'NUMBER' }]);
  assert.ok(publish.raw.includes(pipeline));
  await page.getByText('Preview rows', { exact: true }).click();
  await page.getByLabel('Equality filters').fill('{"amount":42}');
  await page.getByRole('button', { name: 'Run dataset preview' }).click();
  await page.getByRole('region', { name: 'Dataset preview' }).getByRole('cell', { name: 'order-001' }).waitFor();
  assert.deepEqual(requests.at(-1).body, {
    connectionId: '@datasets', database: 'published', collection: 'sales', fields: ['_id', 'amount'], filters: { amount: 42 }
  });
  await navigateOnPhone(page, 'Access tokens');
  await page.getByRole('button', { name: 'Issue token' }).click();
  await dialog.getByLabel('Token label').fill('Amounts only');
  await dialog.getByRole('group', { name: 'sales', exact: true }).getByLabel('amount', { exact: true }).check();
  await dialog.getByRole('button', { name: 'Issue token' }).click();
  await dialog.getByRole('button', { name: 'Done' }).click();
  assert.deepEqual(requests.at(-1).body.grants, [{ datasetId: 'sales', fields: ['amount'], grantRevision: 'dataset-v1' }]);
  await navigateOnPhone(page, 'Datasets');
  await page.getByRole('button', { name: 'Edit dataset sales' }).click();
  assert.equal(await dialog.getByLabel('Saved pipeline').inputValue(), pipeline);
  await dialog.getByRole('button', { name: 'Validate report' }).click();
  await dialog.getByRole('button', { name: 'Republish dataset' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(requests.at(-1).body.revision, 'ds1');
  assert.ok(requests.at(-1).raw.includes(pipeline));
  await page.getByRole('button', { name: 'Delete dataset sales' }).click();
  await dialog.getByRole('button', { name: 'Delete dataset' }).click();
  await page.getByRole('heading', { name: 'No datasets yet' }).waitFor();
  assert.deepEqual(requests.at(-2).body, { dataset: { id: 'sales', revision: 'ds2' }, delete: true });
  assert.deepEqual(requests.at(-1).body, { revision: 'ds2' });
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

test('a bookmarked sales dashboard opens the pipeline workspace', async t => {
  const { page } = await fixture(t, undefined, { start: 'benchmark' });
  assert.equal(await page.getByRole('link', { name: 'Sales dashboard', exact: true }).count(), 0);
  await page.getByRole('heading', { name: 'Pipeline workspace', exact: true }).waitFor();
});

test('build and reopen a pipeline without rewriting its JSON or sharing the reporting key', async t => {
  const { page, requests } = await fixture(t, { width: 1400, height: 970 }, { start: 'workspace' });
  await page.context().route('https://lookerstudio.google.com/**', route => route.fulfill({ body: 'Looker Studio fixture' }));
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  await page.getByLabel('Aggregation pipeline').fill('[\n  { "$match": { "amount": { "$lte": 9007199254740993 } } }\n]');
  assert.ok(await page.getByRole('button', { name: 'Open in Looker Studio' }).isDisabled());
  await page.getByRole('combobox', { name: 'Operation', exact: true }).selectOption('$sort');
  await page.getByLabel('Field', { exact: true }).fill('amount');
  await page.getByRole('button', { name: 'Add stage' }).click();
  const pipeline = await page.getByLabel('Aggregation pipeline').inputValue();
  assert.ok(pipeline.includes('9007199254740993'));
  assert.deepEqual(JSON.parse(pipeline)[1], { $sort: { amount: -1 } });
  await page.getByLabel('Aggregation pipeline').press('Control+Enter');
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  assert.ok(requests.at(-1).raw.includes('9007199254740993'));
  await page.getByRole('button', { name: 'Fields', exact: true }).click();
  await page.getByRole('region', { name: 'Preview fields' }).getByRole('cell', { name: 'NUMBER' }).waitFor();
  await page.getByRole('button', { name: 'Rows', exact: true }).click();
  if (process.env.MLC_UI_SCREENSHOT_DIR) {
    const desktop = process.env.MLC_UI_SCREENSHOT_DIR + '/pipeline-workspace-desktop.png';
    await page.screenshot({ path: desktop, fullPage: true });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.screenshot({ path: process.env.MLC_UI_SCREENSHOT_DIR + '/pipeline-workspace-mobile.png', fullPage: true });
  }
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await page.getByRole('button', { name: 'Open in Looker Studio' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Dataset ID').fill('regional_orders');
  const popup = page.waitForEvent('popup');
  await dialog.getByRole('button', { name: 'Save and open' }).click();
  const tab = await popup;
  await tab.waitForURL('https://lookerstudio.google.com/**');
  assert.deepEqual(JSON.parse(new URL(tab.url()).searchParams.get('connectorConfig')), { collection: 'regional_orders' });
  await tab.close();
  assert.equal(requests.at(-1).body.id, 'regional_orders');
  assert.ok(requests.at(-1).raw.includes(pipeline));
  await page.getByRole('link', { name: 'Datasets', exact: true }).click();
  await page.getByRole('heading', { name: 'regional_orders' }).waitFor();
  const nextPopup = page.waitForEvent('popup');
  await page.getByRole('button', { name: 'Open in Looker Studio' }).click();
  const nextTab = await nextPopup;
  await nextTab.waitForURL('https://lookerstudio.google.com/**');
  await nextTab.close();
});

test('workspace discards stale previews and lets an empty dataset or rejected edit recover', async t => {
  const { page } = await fixture(t, { width: 390, height: 844 }, { start: 'workspace' });
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  const input = page.getByLabel('Aggregation pipeline');
  await input.fill('[{');
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('alert').getByText(/Enter a JSON array/).waitFor();
  await page.route('**/workspace/preview', route => route.fulfill({ json: { fields: [], rows: [] } }));
  await input.fill('[{"$limit":1}]');
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByText(/No rows returned/).waitFor();
  assert.ok(await page.getByRole('button', { name: 'Open in Looker Studio' }).isDisabled());
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

test('bootstrap a primary owner, manage a member, and dismiss each one-time credential', async t => {
  const { page, requests } = await fixture(t, undefined, { start: 'team' });
  const dialog = page.getByRole('dialog');
  const button = name => dialog.getByRole('button', { name, exact: true });
  await page.getByRole('button', { name: 'Create primary owner' }).click();
  await dialog.getByLabel('Email address').fill('owner@example.invalid');
  await button('Create primary owner').click();
  await dialog.getByLabel('Temporary password').waitFor();
  assert.equal(requests.at(-1).resource, 'bootstrap-owner');
  await button('Done').click();
  await page.getByRole('button', { name: 'Add member' }).click();
  await dialog.getByLabel('Email address').fill('editor@example.invalid');
  await dialog.getByRole('combobox', { name: 'Role', exact: true }).selectOption('editor');
  await button('Add member').click();
  await button('Done').click();
  assert.deepEqual(requests.at(-1).body, { email: 'editor@example.invalid', role: 'editor' });
  await page.getByRole('button', { name: 'Reset password for editor@example.invalid' }).click();
  await button('Reset password').click();
  assert.deepEqual(requests.at(-1).body, { revision: 'created' });
  await button('Done').click();
  assert.equal(await page.getByLabel('Temporary password').count(), 0);
  await page.getByRole('button', { name: 'Edit editor@example.invalid' }).click();
  await dialog.getByRole('combobox', { name: 'Role', exact: true }).selectOption('viewer');
  await dialog.getByLabel('Status').selectOption('disabled');
  await button('Save changes').click();
  await page.getByText('Disabled', { exact: true }).waitFor();
  assert.deepEqual(requests.at(-1).body, { role: 'viewer', disabled: true, revision: 'updated' });
});

test('viewers browse dataset references without reading raw connections; password rotation restricts navigation', async t => {
  const { page, reads } = await fixture(t, undefined, { role: 'viewer', start: 'team' });
  await page.getByRole('heading', { name: 'Published datasets' }).waitFor();
  assert.ok(!reads.some(read => ['connections', 'users'].includes(read.resource)));
  assert.equal(await page.getByRole('link', { name: 'Access tokens' }).count(), 0);
  const pending = await fixture(t, undefined, { role: 'editor', rotate: true, start: 'workspace' });
  const account = pending.page;
  await account.getByText('Set a new password before opening your workspace.').waitFor();
  await account.getByRole('button', { name: 'Sign out' }).waitFor();
  assert.ok(!pending.reads.some(read => read.resource === 'connections'));
  await account.getByLabel('Current password').fill('fixture-temporary');
  await account.getByLabel('New password', { exact: true }).fill('fixture-rotated');
  await account.getByLabel('Confirm new password').fill('mismatch');
  await account.getByRole('button', { name: 'Change password' }).click();
  await account.getByRole('alert').getByText('The two new passwords must match.').waitFor();
  await account.getByLabel('Confirm new password').fill('fixture-rotated');
  await account.getByRole('button', { name: 'Change password' }).click();
  await account.waitForURL(origin + '/');
  assert.deepEqual(pending.requests.at(-1).body, { currentPassword: 'fixture-temporary', newPassword: 'fixture-rotated' });
});

test('build an authorized join, inspect measured execution stats and discard a stale plan', async t => {
  const { page, requests } = await fixture(t, { width: 1380, height: 1000 }, { role: 'editor', start: 'workspace' });
  await page.route('**/workspace/preview', route => {
    const input = route.request().postDataJSON();
    const fields = input.collection === 'regions' ? [{ name: 'code', type: 'TEXT' }] :
      [{ name: 'order_id', type: 'TEXT' }, { name: 'region', type: 'TEXT' }];
    return route.fulfill({ json: { fields, rows: [fields.map(f => f.name === 'order_id' ? '001' : 'West')] } });
  });
  const editor = page.getByLabel('Aggregation pipeline');
  await editor.fill('[{"$limit":9007199254740993}]');
  await page.getByRole('combobox', { name: 'Operation', exact: true }).selectOption('$lookup');
  const target = page.getByRole('combobox', { name: 'Join collection', exact: true });
  assert.deepEqual(await target.locator('option').allTextContents(), ['orders', 'regions']);
  await target.selectOption('regions');
  await page.getByLabel('Local field').fill('region');
  await page.locator('#join-fields option[value="code"]').waitFor({ state: 'attached' });
  await page.getByLabel('Foreign field').fill('code');
  await page.getByLabel('Output field').fill('place');
  const unwind = page.getByLabel('One row per match');
  await unwind.check();
  await page.getByRole('button', { name: 'Add stage' }).click();
  const text = await editor.inputValue();
  assert.ok(text.includes('9007199254740993'));
  assert.deepEqual(JSON.parse(text).slice(1), [
    { $lookup: { from: 'regions', localField: 'region', foreignField: 'code', as: 'place' } }, { $unwind: '$place' }
  ]);
  let metrics = { documentsExamined: 17, keysExamined: 0, indexesUsed: ['region_code'], rowLimit: 50 };
  let payload, status = 200;
  await page.route('**/workspace/explain', route => {
    payload = route.request().postData();
    return route.fulfill({ status, json: status === 200 ? metrics : { error: { message: 'Explain is unavailable for this source.' } } });
  });
  const explain = page.getByRole('button', { name: 'Explain', exact: true });
  const plan = page.getByRole('region', { name: 'Execution plan' });
  await explain.click();
  await plan.getByText('17', { exact: true }).waitFor();
  await plan.getByText('0', { exact: true }).waitFor();
  await plan.getByText('region_code', { exact: true }).waitFor();
  assert.ok(payload.includes(text));
  assert.equal(JSON.parse(payload).database, 'reporting');
  assert.equal(JSON.parse(payload).collection, 'orders');
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  if (process.env.MLC_UI_SCREENSHOT_DIR) {
    await page.screenshot({ path: process.env.MLC_UI_SCREENSHOT_DIR + '/workspace-explain-desktop.png', fullPage: true });
  }
  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  if (process.env.MLC_UI_SCREENSHOT_DIR) {
    await page.screenshot({ path: process.env.MLC_UI_SCREENSHOT_DIR + '/workspace-explain-mobile.png', fullPage: true });
  }
  await editor.fill('[]');
  await plan.waitFor({ state: 'hidden' });
  metrics = { documentsExamined: null, keysExamined: 0, indexesUsed: [], rowLimit: 50 };
  await explain.click();
  await plan.getByText('Unavailable', { exact: true }).waitFor();
  await plan.getByText('None', { exact: true }).waitFor();
  status = 403;
  await explain.click();
  await page.getByRole('alert').getByText('Explain is unavailable for this source.').waitFor();
  await plan.waitFor({ state: 'hidden' });
  assert.ok(!requests.some(request => request.resource === 'datasets'));
});

test('hosted sign-in preserves credentials and localizes validation, failed login and request reference', async t => {
  const page = await browser.newPage({ locale: 'es-ES' });
  t.after(() => page.close());
  const id = 'c0ffee0011223344556677889900abcd';
  await page.route('**/session/login', route => route.fulfill({ status: 401, headers: { 'X-Request-ID': id } }));
  await page.goto(origin + '/');
  await page.getByRole('heading', { name: 'Inicia sesión en tu espacio de trabajo' }).waitFor();
  await page.getByRole('button', {name:'Iniciar sesión'}).click();
  assert.equal(await page.getByLabel('Correo electrónico').evaluate(el => el.validationMessage), 'Introduce tu correo electrónico.');
  await page.getByLabel('Correo electrónico').fill('reader@example.invalid');
  const password = page.getByLabel('Contraseña', { exact: true });
  await password.fill('sample-password');
  assert.equal(await password.getAttribute('type'), 'password');
  await page.getByRole('button', { name: 'Mostrar contraseña' }).click();
  assert.equal(await password.getAttribute('type'), 'text');
  await page.getByRole('button', {name:'Iniciar sesión'}).click();
  await page.getByText('El correo electrónico o la contraseña son incorrectos. (ID de solicitud ' + id + ')').waitFor();
  assert.equal(await password.getAttribute('type'), 'password');
  await page.getByLabel('Idioma').selectOption('en');
  await page.getByText('The email or password is incorrect. (Request ID ' + id + ')').waitFor();
  assert.equal(await page.getByLabel('Email address').inputValue(), 'reader@example.invalid');
  assert.equal(await page.getByLabel('Password', { exact: true }).inputValue(), 'sample-password');
  await page.reload();
  await page.getByRole('heading', { name: 'Sign in to your workspace' }).waitFor();
  assert.equal(await page.locator('html').getAttribute('lang'), 'en');
});

test('workspace displays the failing stage and gateway request ID', async t => {
  const { page } = await fixture(t, undefined, { start:'workspace' });
  await page.getByRole('region', { name:'Preview results' }).waitFor();
  const id = '0123456789abcdef0123456789abcdef';
  await page.route('**/workspace/preview', route => route.fulfill({
    status:400, headers:{'X-Request-ID': id},
    json:{error:{code:'invalid_request', reason:'invalid_stage', stage:2, message:'Stage 2. Use one supported read-only stage and check its arguments.', requestId:id}}
  }));
  await page.getByLabel('Aggregation pipeline').fill('[{"$limit":1},{"$sort":{"amount":0}}]');
  await page.getByRole('button', {name:'Run preview'}).click();
  await page.getByRole('alert').getByText('Stage 2. Use one supported read-only stage and check its arguments. (Request ID ' + id + ')').waitFor();
});

test('Spanish workspace preserves edited MongoDB syntax and remembers the selection', async t => {
  const { page } = await fixture(t, { width: 1280, height: 900 }, { start: 'workspace' });
  const pipeline = '[{"$match":{"region":"North"}}]';
  await page.getByLabel('Aggregation pipeline', { exact: true }).fill(pipeline);
  await page.getByLabel('Language', { exact: true }).selectOption('es');
  await page.getByRole('heading', { name: 'Editor de pipelines' }).waitFor();
  assert.equal(await page.getByLabel('Pipeline de agregación', { exact: true }).inputValue(), pipeline);
  await page.getByRole('combobox', { name: 'Operación', exact: true }).selectOption('$lookup');
  assert.ok(await page.getByRole('combobox', { name: 'Base de datos de destino', exact: true }).isVisible());
  await page.reload();
  await page.getByRole('heading', { name: 'Editor de pipelines' }).waitFor();
  assert.equal(await page.locator('html').getAttribute('lang'), 'es');
});

test('stage builder requires a current BSON-compatible sample for comparisons', async t => {
  const { page } = await fixture(t, { width: 1280, height: 900 }, { start: 'workspace' });
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  const hex = '1234567890abcdef12345678';
  await page.route('**/workspace/preview', route => route.fulfill({ json: {
    fields: [{ name: 'when', type: 'YEAR_MONTH_DAY_SECOND' }, { name: 'oid', type: 'TEXT' },
      { name: 'mixed', type: 'TEXT' }, { name: 'identifier', type: 'TEXT' }],
    rows: [['20261112163000', hex, hex, hex]], filterableFields: ['identifier']
  } }));
  const editor = page.getByLabel('Aggregation pipeline', { exact: true });
  const add = page.getByRole('button', { name: 'Add stage' });
  const field = page.getByPlaceholder('Field name', { exact: true });
  await editor.fill('[{"$limit":51}]');
  await field.fill('amount');
  assert.ok(await add.isDisabled());
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  for (const name of ['when', 'oid', 'mixed', 'unknown']) {
    await field.fill(name);
    assert.ok(await add.isDisabled());
    assert.equal(await page.getByLabel('Comparison').count(), 0);
  }
  await field.fill('identifier');
  await page.getByLabel('Comparison').selectOption('$ne');
  await add.click();
  assert.deepEqual(JSON.parse(await editor.inputValue())[1], { $match: { identifier: { $ne: hex } } });
});

test('stage builder stores a typed MongoDB range predicate', async t => {
  const { page } = await fixture(t, { width: 1280, height: 900 }, { start: 'workspace' });
  await page.getByRole('combobox', { name: 'Operation', exact: true }).selectOption('$match');
  await page.getByPlaceholder('Field name', {exact:true}).fill('amount');
  await page.getByLabel('Comparison').selectOption('$gte');
  await page.getByRole('textbox', { name: 'Value', exact:true }).fill('125.5');
  await page.getByRole('button', { name:'Add stage' }).click();
  assert.deepEqual(JSON.parse(await page.getByLabel('Aggregation pipeline', {exact:true}).inputValue()), [
    {$match:{amount:{$gte:125.5}}}
  ]);
});

test('owners control MCP independently, issue a scoped expiring key and revoke it', async t => {
  const { page, requests } = await fixture(t, { width: 390, height: 844 }, { start: 'mcp' });
  await page.getByRole('heading', { name: 'MCP access' }).waitFor();
  assert.ok(await page.getByRole('button', { name: 'Issue MCP key' }).isDisabled());
  await page.getByRole('button', { name: 'Enable MCP' }).click();
  await page.getByRole('button', { name: 'Disable MCP' }).waitFor();
  await page.getByRole('button', { name: 'Issue MCP key' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Key label').fill('Agent workflow');
  await dialog.getByLabel('Expiration').fill('2099-01-15T12:30');
  const drafts = dialog.getByLabel('Save query drafts for review');
  const publish = dialog.getByLabel('Publish managed datasets');
  assert.ok(await drafts.isDisabled());
  assert.ok(await publish.isDisabled());
  await dialog.getByLabel('orders', { exact: true }).check();
  await drafts.check();
  await publish.check();
  await dialog.getByLabel('orders', { exact: true }).uncheck();
  assert.ok(!(await drafts.isChecked()));
  assert.ok(!(await publish.isChecked()));
  await dialog.getByLabel('orders', { exact: true }).check();
  await publish.check();
  await dialog.getByRole('button', { name: 'Issue MCP key' }).click();
  await dialog.getByLabel('Token secret').waitFor();
  assert.equal(await dialog.getByLabel('Token secret').inputValue(), 'fixture-mcp-once');
  const expectedExpiry = await page.evaluate(() => new Date('2099-01-15T12:30').toISOString());
  const issued = requests.find(r => r.resource === 'mcp' && r.method === 'POST');
  assert.equal(issued.body.expiresAt, expectedExpiry);
  assert.equal(issued.body.allowDrafts, false);
  assert.equal(issued.body.allowPublish, true);
  assert.deepEqual(issued.body.grants, [{ connectionId: 'warehouse', database: 'reporting', collection: 'orders', grantRevision: 'warehouse-v1' }]);
  await dialog.getByRole('button', { name: 'Done' }).click();
  await page.getByText('Can publish datasets', { exact: true }).waitFor();
  await page.getByRole('button', { name: 'Edit expiration for Agent workflow' }).click();
  await dialog.getByLabel('Expiration').fill('2099-02-05T13:45');
  await dialog.getByRole('button', { name: 'Save expiration' }).click();
  await dialog.waitFor({ state: 'hidden' });
  const expectedChange = await page.evaluate(() => new Date('2099-02-05T13:45').toISOString());
  assert.equal(requests.at(-1).body.expiresAt, expectedChange);
  await page.getByText('Connect a client', { exact: true }).click();
  assert.match(await page.locator('main').innerText(), /bearer_token_env_var = "MLC_MCP_TOKEN"/);
  assert.match(await page.locator('main').innerText(), /Bearer \$\{MLC_MCP_TOKEN\}/);
  assert.match(await page.locator('main').innerText(), /https:\/\/gateway\.example\/mcp/);
  assert.ok(!(await page.content()).includes('fixture-mcp-once'));
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await page.getByRole('button', { name: 'Disable MCP' }).click();
  await page.getByRole('button', { name: 'Enable MCP' }).waitFor();
  await page.getByRole('button', { name: 'Revoke Agent workflow' }).click();
  await dialog.getByRole('button', { name: 'Revoke key' }).click();
  await page.getByText('Revoked', { exact: true }).waitFor();
  assert.equal(requests.at(-1).method, 'DELETE');
  await page.getByRole('combobox', { name: 'Language' }).selectOption('es');
  await page.getByRole('heading', { name: 'Acceso MCP' }).waitFor();
  await page.getByRole('button', { name: 'Activar MCP' }).waitFor();
});

test('editors and viewers cannot open MCP settings by URL', async t => {
  for (const role of ['editor', 'viewer']) {
    const { page, reads } = await fixture(t, undefined, { role, start: 'mcp' });
    assert.equal(await page.getByRole('link', { name: 'MCP access' }).count(), 0);
    assert.ok(!reads.some(r => r.resource === 'mcp'));
  }
});

test('MCP inventory distinguishes paused keys from partial or stale access', async t => {
  const { page } = await fixture(t, undefined, { start: 'mcp' });
  const sales = { datasetId: 'sales', fields: ['amount'] };
  const key = { grants: [sales], staleGrants: [sales], createdAt: '2026-01-01T10:00:00Z', expiresAt: '2099-01-01T10:00:00Z' };
  await page.route('**/api/v1/admin/mcp/tokens', route => route.fulfill({ json: { tokens: [
    { ...key, id: 'one', label: 'Superseded' },
    { ...key, id: 'two', label: 'Mixed', grants: [sales, { datasetId: 'orders', fields: ['count'] }] },
    { ...key, id: 'three', label: 'Retired', revoked: true }
  ] } }));
  await page.getByRole('button', { name: 'Refresh' }).click();
  const row = label => page.getByRole('row').filter({ hasText: label });
  await row('Superseded').getByText('Paused', { exact: true }).waitFor();
  await row('Superseded').getByText('Stale', { exact: true }).waitFor();
  await row('Mixed').getByText('Partial access', { exact: true }).waitFor();
  await row('Retired').getByText('Revoked', { exact: true }).waitFor();
  assert.equal(await row('Retired').getByText('Stale', { exact: true }).count(), 0);
});

test('an MCP key becomes expired while the page is open and cannot be extended', async t => {
  const { page } = await fixture(t, undefined, { start: 'mcp' });
  await page.clock.install({ time: new Date('2027-01-02T09:00:00Z') });
  await page.route('**/api/v1/admin/mcp/tokens', route => route.fulfill({ json: { tokens: [{
    id: 'key-expiring', label: 'Temporary client', grants: [{ datasetId: 'sales', fields: ['amount'] }],
    createdAt: '2027-01-01T10:00:00Z', expiresAt: '2027-01-02T09:02:00Z', revoked: false
  }] } }));
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByRole('button', { name: 'Edit expiration for Temporary client' }).waitFor();
  await page.clock.fastForward(121000);
  await page.getByText('Expired', { exact: true }).waitFor();
  assert.equal(await page.getByRole('button', { name: 'Edit expiration for Temporary client' }).count(), 0);
});

test('an editor reviews, previews and discards a saved agent pipeline', async t => {
  const draft = { id: 'a'.repeat(64), name: 'Top regions', connectionId: 'warehouse', database: 'reporting',
    collection: 'regions', pipelineText: '[{"$sort":{"amount":-1}},{"$limit":5}]' };
  const { page, requests } = await fixture(t, undefined, { start: 'workspace', role: 'editor', drafts: [draft] });
  await page.getByText('Recent agent drafts', { exact: true }).click();
  await page.getByRole('link', { name: draft.name }).click();
  await page.getByRole('heading', { name: 'Review agent draft · Top regions' }).waitFor();
  assert.equal(await page.getByLabel('Aggregation pipeline').inputValue(), draft.pipelineText);
  assert.equal(await page.getByRole('combobox', { name: 'Collection', exact: true }).inputValue(), draft.collection);
  await page.getByRole('button', { name: 'Run preview' }).click();
  await page.getByRole('region', { name: 'Preview results' }).getByText('SO-1048').waitFor();
  assert.deepEqual(requests.at(-1).body.pipeline, JSON.parse(draft.pipelineText));
  assert.ok(!requests.some(r => r.resource === 'workspace' && r.id === 'open'));
  page.once('dialog', dialog => dialog.accept());
  await page.getByRole('button', { name: 'Discard draft' }).click();
  await page.getByText('Recent agent drafts', { exact: true }).click();
  await page.getByText('No agent drafts to review.').waitFor();
});

test('editors can attribute and discard a stale draft directly from the list', async t => {
  const draft = { id: 'b'.repeat(64), name: 'Retired source', database: 'old', collection: 'records',
    creatorId: 'fixture-key-id', expiresAt: '2027-01-01T10:00:00Z' };
  const { page, reads } = await fixture(t, undefined, { start: 'workspace', role: 'editor', drafts: [draft] });
  await page.getByText('Recent agent drafts', { exact: true }).click();
  const row = page.getByRole('row').filter({ hasText: draft.name });
  await row.getByText(draft.creatorId).waitFor();
  assert.equal(await row.locator('time').getAttribute('datetime'), draft.expiresAt);
  page.once('dialog', dialog => dialog.accept());
  await row.getByRole('button', { name: 'Discard draft' }).click();
  await page.getByText('No agent drafts to review.').waitFor();
  assert.ok(!reads.some(r => r.resource === 'workspace' && r.action === draft.id));
});

test('named sign-in returns the reviewer to the exact draft', async t => {
  const page = await browser.newPage();
  t.after(() => page.close());
  const draftHash = '#workspace?draft=' + 'a'.repeat(64);
  let signed = false;
  await page.route('**/admin/', route => signed ? route.continue() : route.fulfill({ status: 303, headers: { Location: '/' } }));
  await page.route('**/session/login', route => {
    signed = true;
    return route.fulfill({ status: 204 });
  });
  await page.goto(origin + '/admin/' + draftHash);
  await page.getByLabel('Email address').fill('editor@example.invalid');
  await page.getByLabel('Password', { exact: true }).fill('fixture-password');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.waitForURL(origin + '/admin/' + draftHash);
});

test('workspace keeps edits across keyboard navigation, the phone menu and builder toggles', async t => {
  const { page } = await fixture(t, { width: 1440, height: 900 }, { start: 'workspace' });
  const result = page.getByRole('region', { name: 'Preview results' });
  const first = result.getByRole('cell', { name: 'SO-1048' });
  await first.waitFor();
  const bounds = await first.boundingBox();
  assert.ok(bounds.y + bounds.height <= page.viewportSize().height, 'first row should be visible without scrolling');
  const input = page.getByLabel('Aggregation pipeline', { exact: true });
  const pipeline = '[{"$match":{"serial":9007199254740993}}]';
  await input.fill(pipeline);
  const builder = page.getByRole('button', { name: 'Stage builder' });
  const operation = page.getByRole('combobox', { name: 'Operation', exact: true });
  await operation.selectOption('$sort');
  await builder.press('Space');
  assert.equal(await builder.getAttribute('aria-expanded'), 'false');
  assert.ok(await operation.isHidden());
  await page.getByRole('button', { name: 'Collapse sidebar' }).press('Enter');
  await page.getByRole('link', { name: 'Connections', exact: true }).waitFor();
  await page.getByRole('button', { name: 'Expand sidebar' }).press('Enter');
  await page.setViewportSize({ width: 390, height: 844 });
  const toggle = page.getByRole('button', { name: 'Open menu' });
  await toggle.press('Enter');
  const menu = page.getByRole('dialog', { name: 'Navigation' });
  await menu.getByRole('link', { name: 'My account' }).waitFor();
  await page.keyboard.press('Escape');
  assert.ok(await toggle.evaluate(el => document.activeElement === el));
  await builder.click();
  assert.equal(await operation.inputValue(), '$sort');
  assert.equal(await input.inputValue(), pipeline);
  await toggle.click();
  await page.setViewportSize({ width: 1280, height: 800 });
  await menu.waitFor({ state: 'hidden' });
  assert.equal(await input.inputValue(), pipeline);
});

test('the login, editor, navigation and admin screens pass automated accessibility checks', async t => {
  const { page } = await fixture(t, { width: 1280, height: 900 }, { start: 'workspace', events: auditRecords });
  await page.addInitScript({ path: fileURLToPath(import.meta.resolve('axe-core/axe.min.js')) });
  const findings = [];
  async function check(screen) {
    const issues = await page.evaluate(async () => {
      await document.fonts.ready;
      const result = await window.axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] } });
      return result.violations.flatMap(rule => rule.nodes.map(node => [rule.id, node.target, node.failureSummary]));
    });
    if (issues.length) findings.push({ screen, issues });
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), screen);
  }
  await page.reload();
  await page.getByRole('region', { name: 'Preview results' }).waitFor();
  await check('workspace');
  for (const route of ['datasets', 'tokens', 'team', 'mcp', 'operations', 'account', 'connections']) {
    await page.goto(origin + '/admin/#' + route);
    await page.locator('main .panel').first().waitFor();
    await check(route);
  }
  await page.getByRole('button', { name: 'Add connection' }).click();
  await check('connection form');
  await page.keyboard.press('Escape');
  await page.setViewportSize({ width: 360, height: 800 });
  await page.getByRole('button', { name: 'Open menu' }).click();
  await check('navigation');
  await page.goto(origin + '/');
  await check('sign-in');
  assert.deepEqual(findings, []);
});

const salesDataset = {
  id: 'sales', revision: 'ds1', connectionId: 'warehouse', database: 'reporting', collection: 'orders',
  pipelineText: '[{"$match":{"serial":9007199254740993}}]',
  fields: [{ name: 'region', type: 'TEXT' }, { name: 'amount', type: 'NUMBER' }]
};

test('validation runs filter-only report fields and dates without persisting them, and reviews impact before writing', async t => {
  const { page, requests } = await fixture(t, { width: 390, height: 844 }, {
    start: 'datasets', datasets: [{ ...salesDataset, fields: [...salesDataset.fields, { name: 'orderedAt', type: 'YEAR_MONTH_DAY_SECOND' }] }],
    impact: {
      datasets: [{ id: 'sales', status: 'republish', sources: ['warehouse/reporting/orders', 'warehouse/reporting/regions'] }],
      fields: [{ name: 'amount', before: 'NUMBER', after: 'TEXT' }],
      grants: [
        { kind: 'reporting', label: 'Finance', target: 'sales', status: 'invalidated', partial: true },
        { kind: 'mcp', label: 'Forecast', target: 'warehouse/reporting/orders', status: 'restored', partial: false, tokenId: 'aa55cc228811', rawAccess: true }
      ], redacted: false
    },
    validation: { valid: true, rowCount: 0, empty: true, reportFields: ['amount'], missingFields: [] }
  });
  const dialog = page.getByRole('dialog');
  await page.getByRole('button', { name: 'Edit dataset sales' }).click();
  await dialog.getByLabel('Field type').nth(1).selectOption('TEXT');
  await dialog.getByText('Test report filters').click();
  await dialog.getByLabel('Report fields').fill('amount');
  await dialog.getByLabel('Published date field').selectOption('orderedAt');
  await dialog.getByLabel('Start date').fill('2026-03-01');
  await dialog.getByLabel('End date').fill('2026-03-31');
  await dialog.getByLabel('Equality filters').fill('{"region":"West"}');
  await dialog.getByRole('button', { name: 'Validate report' }).click();
  await dialog.getByText(/No rows matched/).waitFor();
  assert.match(await dialog.innerText(), /warehouse\/reporting\/regions/);
  assert.match(await dialog.innerText(), /NUMBER → TEXT/);
  assert.match(await dialog.innerText(), /Finance/);
  assert.match(await dialog.innerText(), /Forecast/);
  assert.match(await dialog.innerText(), /aa55cc22/);
  assert.match(await dialog.innerText(), /Direct collection access/);
  assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth));
  const validation = requests.find(r => r.id === 'validate');
  assert.deepEqual(validation.body.reportFields, ['amount']);
  assert.deepEqual(validation.body.dateRange, { field: 'orderedAt', startDate: '2026-03-01', endDate: '2026-03-31' });
  assert.deepEqual(validation.body.filters, { region: 'West' });
  assert.ok(validation.raw.includes(salesDataset.pipelineText));
  const changed = requests.find(r => r.resource === 'impact');
  assert.ok(changed.raw.includes(salesDataset.pipelineText));
  assert.equal(changed.body.dataset.revision, 'ds1');
  assert.equal(changed.body.dataset.filters, undefined);
  await dialog.getByRole('button', { name: 'Back' }).click();
  assert.equal(await dialog.getByLabel('Saved pipeline').inputValue(), salesDataset.pipelineText);
  await dialog.getByLabel('Saved pipeline').fill('[]');
  assert.equal(await dialog.getByRole('button', { name: 'Republish dataset' }).count(), 0);
  await dialog.getByRole('button', { name: 'Validate report' }).click();
  await dialog.getByRole('button', { name: 'Republish dataset' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(requests.filter(r => r.id === 'validate').length, 2);
  assert.deepEqual(requests.at(-1).body, {
    connectionId: 'warehouse', database: 'reporting', collection: 'orders', pipeline: [], revision: 'ds1',
    fields: [{ name: 'region', type: 'TEXT' }, { name: 'amount', type: 'TEXT' }, { name: 'orderedAt', type: 'YEAR_MONTH_DAY_SECOND' }]
  });
  await page.getByRole('button', { name: 'Delete dataset sales' }).click();
  await dialog.getByText(/Finance/).waitFor();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  assert.equal(requests.some(r => r.method === 'DELETE'), false);
});

test('failed validation prevents writes and redacted impact never claims access is unaffected', async t => {
  const { page, requests } = await fixture(t, undefined, {
    role: 'editor', start: 'datasets', datasets: [{ ...salesDataset }],
    impact: { datasets: [], fields: [], grants: [], redacted: true },
    validation: { valid: true, rowCount: 2, empty: false, reportFields: ['amount'], missingFields: ['amount'] }
  });
  await page.route('**/datasets/validate', route => route.fulfill({ status: 422, json: { error: { message: 'Incompatible schema' } } }), { times: 1 });
  await page.getByRole('button', { name: 'Edit dataset sales' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Validate report' }).click();
  await dialog.getByRole('alert').getByText('Incompatible schema').waitFor();
  assert.equal(await dialog.getByRole('button', { name: 'Republish dataset' }).count(), 0);
  await dialog.getByRole('button', { name: 'Validate report' }).click();
  await dialog.getByText(/Only owners/).waitFor();
  assert.match(await dialog.innerText(), /Missing or null.*amount/);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  assert.ok(!requests.some(r => r.method === 'PUT'));
});

test('stale reporting access requires a narrower approval and a separate verified cutover', async t => {
  const stale = { datasetId: 'sales', fields: ['region', 'removed'] };
  const raw = { connectionId: 'warehouse', database: 'reporting', collection: 'orders' };
  const tokens = [{ id: 'old', label: 'Finance', grants: [raw, stale], staleGrants: [stale], approval: 'snapshot', createdAt: '2026-01-01T10:00:00Z' }];
  const { page, requests } = await fixture(t, { width: 390, height: 844 }, {
    start: 'tokens', tokens, datasets: [salesDataset]
  });
  const dialog = page.getByRole('dialog');
  await page.getByRole('button', { name: 'Rotate Finance' }).click();
  await dialog.getByLabel('Token label').fill('Finance 2');
  await dialog.getByLabel('region', { exact: true }).check();
  assert.equal(await dialog.getByLabel('amount', { exact: true }).count(), 0);
  assert.equal(await dialog.getByLabel('removed', { exact: true }).count(), 0);
  const rotate = dialog.getByRole('button', { name: 'Create replacement' });
  assert.ok(await rotate.isDisabled());
  await dialog.getByLabel(/I approve/).check();
  await rotate.click();
  await dialog.getByLabel('Token secret').waitFor();
  assert.match(await dialog.innerText(), /Looker Studio/);
  assert.equal(requests.at(-1).action, 'rotate');
  assert.equal(requests.at(-1).id, 'old');
  assert.equal(requests.at(-1).body.approval, 'snapshot');
  assert.deepEqual(requests.at(-1).body.grants, [raw, { datasetId: 'sales', fields: ['region'] }]);
  assert.ok(!tokens[0].revoked);
  await dialog.getByRole('button', { name: 'Done' }).click();
  await page.getByRole('button', { name: 'Revoke Finance', exact: true }).click();
  const revoke = dialog.getByRole('button', { name: 'Revoke token' });
  assert.ok(await revoke.isDisabled());
  await dialog.getByLabel('I verified the replacement with every data source.').check();
  await revoke.click();
  await page.getByText('Revoked', { exact: true }).waitFor();
  assert.equal(requests.at(-1).id, 'old');
  assert.equal(requests.at(-1).method, 'DELETE');
  assert.ok(!tokens[1].revoked);
  assert.ok(!(await page.content()).includes('mlc_browser_test_value'));
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

test('reporting expiry migration, upcoming warning, automatic expiry and access-preserving rotation', async t => {
  const base = { label: 'Sales', grants: [{ datasetId: 'sales', fields: ['region'] }], createdAt: '2026-01-01T10:00:00Z' };
  const tokens = [{ ...base, id: 'old' }];
  const { page, requests } = await fixture(t, undefined, { start: 'tokens', tokens });
  await page.getByText('No expiration').waitFor();
  await page.clock.install();
  tokens.push({ ...base, id: 'ending', label: 'Test', expiresAt: new Date(Date.now() + 86400000).toISOString() });
  await page.getByRole('button', { name: 'Refresh' }).click();
  await page.getByText('Expires within 7 days').waitFor();
  await page.clock.fastForward(2 * 86400000);
  await page.getByText('Expired', { exact: true }).waitFor();
  assert.equal(await page.getByRole('button', { name: 'Rotate Test' }).count(), 0);
  const dialog = page.getByRole('dialog');
  await page.getByRole('button', { name: 'Edit expiration for Sales' }).click();
  await dialog.getByLabel('Expiration').fill('2099-01-15T12:30');
  await dialog.getByRole('button', { name: 'Save expiration' }).click();
  await dialog.waitFor({ state: 'hidden' });
  const expected = await page.evaluate(() => new Date('2099-01-15T12:30').toISOString());
  assert.deepEqual(requests.at(-1).body, { expiresAt: expected });
  await page.getByRole('button', { name: 'Rotate Sales' }).click();
  await dialog.getByRole('button', { name: 'Create replacement' }).click();
  await dialog.getByLabel('Token secret').waitFor();
  assert.equal(requests.at(-1).body.grants, undefined);
  assert.equal(requests.at(-1).body.approval, undefined);
  assert.equal(requests.at(-1).body.expiresAt, undefined);
});

test('reporting tokens can be issued with a local expiration in Spanish', async t => {
  const { page, requests } = await fixture(t, undefined, { start: 'tokens' });
  await page.getByRole('combobox', { name: 'Language' }).selectOption('es');
  await page.getByRole('button', { name: 'Emitir token' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Etiqueta del token').fill('Ventas');
  await dialog.getByLabel('Definir vencimiento').check();
  await dialog.getByLabel(/^Vencimiento/).fill('2099-01-15T12:30');
  await dialog.getByLabel('orders', { exact: true }).check();
  await dialog.getByRole('button', { name: 'Emitir token' }).click();
  await dialog.getByLabel('Valor secreto del token').waitFor();
  assert.equal(requests.at(-1).body.expiresAt, await page.evaluate(() => new Date('2099-01-15T12:30').toISOString()));
});

test('Spanish validation identifies a late field type mismatch and keeps the request ID', async t => {
  const { page } = await fixture(t, undefined, { start: 'datasets', datasets: [salesDataset] });
  await page.route('**/datasets/validate', route => route.fulfill({ status: 400, json: { error: {
    reason: 'field_type', requestId: 'a'.repeat(32),
    message: 'Field "amount" has incompatible values. Normalize it to one scalar type in a projection.'
  } } }));
  await page.getByRole('combobox', { name: 'Language' }).selectOption('es');
  await page.getByRole('button', { name: 'Editar conjunto de datos sales' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Validar informe' }).click();
  assert.match(await dialog.getByRole('alert').innerText(), /El campo "amount".*incompatibles.*a{32}/);
});

test('owners can test a saved connection without sending credentials and retry a failed probe', async t => {
  const { page, requests } = await fixture(t);
  const probe = page.getByRole('button', { name: 'Test connection' });
  assert.equal(requests.length, 0);
  await probe.click();
  await page.getByText('Connection test passed', { exact: true }).waitFor();
  assert.deepEqual(requests.at(-1), { resource: 'connections', id: 'warehouse', action: 'test', method: 'POST', body: {}, raw: '{}' });
  const requestId = 'c'.repeat(32);
  await page.route('**/connections/warehouse/test', route => route.fulfill({ status: 503,
    json: { error: { message: 'Could not read the source. Check network access, credentials and read permissions.', requestId } }
  }), { times: 1 });
  await page.getByRole('combobox', { name: 'Language' }).selectOption('es');
  const retry = page.getByRole('button', { name: 'Probar conexión' });
  await retry.click();
  const error = await page.getByRole('alert').innerText();
  assert.match(error, /No se pudo leer/);
  assert.ok(error.includes(requestId));
  assert.equal(await page.getByText('Prueba de conexión correcta').count(), 0);
  await retry.click();
  await page.getByText('Prueba de conexión correcta').waitFor();
  assert.equal(await page.getByRole('alert').count(), 0);
});

const auditRecords = [
  { time: '2026-12-13T10:52:41Z', actorId: 'operator', action: 'connection.update', outcome: 'failure', resourceId: '', revision: '', requestId: 'd'.repeat(32) },
  { time: '2026-12-13T10:50:21Z', actorId: 'a'.repeat(32), action: 'mcp.publish', outcome: 'success', resourceId: 'r'.repeat(64), revision: 'v'.repeat(64), requestId: 'e'.repeat(32) }
];

test('owners review operations, search by request ID and edit retention in whole days', async t => {
  const { page, requests, reads } = await fixture(t, undefined, { start: 'operations', events: auditRecords });
  await page.getByText('Catalog ready', { exact: true }).waitFor();
  assert.equal(reads.filter(r => r.resource === 'connections').length, 0);
  const table = page.getByRole('table', { name: 'Audit history' });
  await table.getByText('Failed', { exact: true }).waitFor();
  const search = page.getByRole('searchbox', { name: 'Search audit history' });
  await search.fill(auditRecords[1].requestId);
  assert.equal(await table.getByRole('row').count(), 2);
  await table.getByRole('button', { name: 'Details' }).click();
  const dialog = page.getByRole('dialog');
  for (const id of ['actorId', 'revision', 'resourceId', 'requestId']) await dialog.getByText(auditRecords[1][id], { exact: true }).waitFor();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Edit retention' }).click();
  const days = dialog.getByRole('spinbutton', { name: 'Retention in days' });
  assert.equal(await days.inputValue(), '90');
  for (const wrong of ['0', '366', '1.5']) {
    await days.fill(wrong);
    await dialog.getByRole('button', { name: 'Save retention' }).click();
    assert.equal(requests.length, 0);
  }
  await days.fill('30');
  await dialog.getByRole('button', { name: 'Save retention' }).click();
  await page.getByText('30 days', { exact: true }).waitFor();
  assert.equal(requests.at(-1).resource, 'audit');
  assert.equal(requests.at(-1).method, 'PUT');
  assert.deepEqual(requests.at(-1).body, { retentionDays: 30 });
  await page.route('**/admin/readiness', route => route.fulfill({ status: 503,
    json: { error: { message: 'The configuration catalog is unavailable.' } }
  }), { times: 1 });
  await page.getByRole('button', { name: 'Check again' }).click();
  await page.getByRole('alert').getByText('The configuration catalog is unavailable.').waitFor();
  assert.equal(await page.getByText('Catalog ready', { exact: true }).count(), 0);
  await table.waitFor();
  await page.getByRole('button', { name: 'Check again' }).click();
  await page.getByText('Catalog ready', { exact: true }).waitFor();
});

test('operations localizes the audit trail and wraps long IDs on a narrow screen', async t => {
  const { page } = await fixture(t, { width: 360, height: 800 }, { start: 'operations', events: auditRecords });
  await page.getByRole('combobox', { name: 'Language' }).selectOption('es');
  await page.getByRole('heading', { name: 'Operaciones', exact: true }).waitFor();
  await page.getByText('Catálogo disponible', { exact: true }).waitFor();
  const table = page.getByRole('table', { name: 'Historial de auditoría' });
  await table.getByText('Publicación por MCP').waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await table.getByRole('button', { name: 'Detalles' }).last().click();
  assert.ok(await page.getByRole('dialog').evaluate(el => el.scrollWidth <= el.clientWidth));
});

test('operations bypass attempts by editors and viewers never read audit or readiness data', async t => {
  for (const role of ['editor', 'viewer']) {
    const { page, reads } = await fixture(t, undefined, { role, start: 'operations' });
    assert.equal(await page.getByRole('link', { name: 'Operations' }).count(), 0);
    assert.ok(!reads.some(r => r.resource === 'audit' || r.resource === 'readiness'));
  }
});

test('the hosted operations check leaves retention intact and returns to the demo source', async t => {
  const { page, requests } = await fixture(t, undefined, { source: 'demo', events: auditRecords });
  await verifyOperations(page);
  assert.equal(requests.length, 1);
  assert.equal(requests[0].action, 'test');
  assert.equal(new URL(page.url()).hash, '#connections');
});

test('private hosted launcher supports session logout and return from an expired session', async t => {
  const { page } = await fixture(t);
  const local = origin.replace('127.0.0.1', 'mlc-hosted-' + 'a'.repeat(32) + '.localhost');
  const login = page.getByRole('heading', { name: 'Sign in to your workspace' });
  await page.route('**/session/logout', route => {
    assert.equal(route.request().method(), 'POST');
    assert.equal(route.request().headers().origin, local);
    return route.fulfill({ status: 204 });
  });
  await page.goto(local + '/admin/#account');
  await page.getByRole('button', { name: 'Sign out' }).click();
  await login.waitFor();
  await page.route('**/api/v1/admin/me', route => route.fulfill({ status: 401 }));
  await page.goto(local + '/admin/#mcp');
  await login.waitFor();
  assert.equal(page.url(), local + '/#mcp');
});

test('standalone administration never advertises an unconfigured reporting URL', async t => {
  const { page } = await fixture(t);
  await page.route('**/api/v1/admin/mcp', route => route.fulfill({ json: { enabled: false } }));
  await page.goto(origin + '/admin/#mcp');
  await page.getByText('Connect a client', { exact: true }).click();
  assert.equal(await page.locator('.mcp-examples pre').count(), 0);
  assert.match(await page.getByRole('main').innerText(), /MLC_MCP_ORIGIN/);
  await page.getByRole('combobox', { name: 'Language' }).selectOption('es');
  await page.getByText(/MLC_MCP_ORIGIN/).waitFor();
  assert.match(await page.getByRole('main').innerText(), /configura MLC_MCP_ORIGIN/i);
});

test('both local launchers hide localhost MCP URLs and only the hosted launcher uses operator sessions', async t => {
  const { page } = await fixture(t);
  await page.route('**/api/v1/admin/mcp', route => route.fulfill({ json: { enabled: false } }));
  for (const prefix of ['mlc-', 'mlc-hosted-']) {
    const local = origin.replace('127.0.0.1', prefix + 'b'.repeat(32) + '.localhost');
    await page.goto(local + '/admin/#mcp');
    await page.getByText('Connect a client', { exact: true }).click();
    await page.getByText(/set MLC_MCP_ORIGIN/).waitFor();
    assert.equal(await page.locator('.mcp-examples pre').count(), 0);
    await page.getByRole('link', { name: 'My account' }).click();
    await page.getByRole('heading', { name: 'Workspace access' }).waitFor();
    assert.equal(await page.getByRole('button', { name: 'Sign out' }).count(), Number(prefix === 'mlc-hosted-'));
  }
});
