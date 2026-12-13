import assert from 'node:assert/strict';

// Check the live owner surface without mutating retention or printing event data.
export async function verifyOperations(page) {
  const navigation = page.getByRole('navigation');
  const response = path => page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/admin/' + path);
  const audit = response('audit');
  const readiness = response('readiness');
  await navigation.getByRole('link', { name: 'Operations', exact: true }).click();
  assert.equal((await readiness).status(), 200, 'Catalog probe failed');
  await page.getByText('Catalog ready', { exact: true }).waitFor();
  const result = await audit;
  assert.equal(result.status(), 200, 'Owner cannot load audit history');
  const { events, retentionDays } = await result.json();
  assert.ok(Array.isArray(events) && events.length <= 100, 'Invalid audit page');
  assert.ok(Number.isInteger(retentionDays) && retentionDays >= 1 && retentionDays <= 365, 'Invalid retention');
  await page.getByRole('heading', { name: 'Audit history' }).waitFor();
  if (events.length) await page.getByRole('table', { name: 'Audit history' }).waitFor();
  await page.getByRole('button', { name: 'Edit retention' }).click();
  const dialog = page.getByRole('dialog');
  assert.equal(await dialog.getByRole('spinbutton').inputValue(), String(retentionDays));
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await navigation.getByRole('link', { name: 'Connections', exact: true }).click();
  await page.getByRole('button', { name: /^demo (Deployment|Console) managed$/ }).click();
  const check = response('connections/demo/test');
  await page.getByRole('button', { name: 'Test connection' }).click();
  const probe = await check;
  assert.equal(probe.request().method(), 'POST');
  assert.equal(probe.status(), 200, 'Demo source test failed');
  const body = await probe.json();
  assert.ok(body.status === 'ready' && body.databases >= 1, 'No database checked');
  await page.getByText('Connection test passed', { exact: true }).waitFor();
}
