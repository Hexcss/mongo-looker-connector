import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';

export async function verifyMCP(page, origin) {
  const admin = origin + '/api/v1/admin/mcp';
  const headers = { Origin: origin, 'X-MLC-Request': 'console' };
  const label = 'browser-' + randomUUID();
  const dialog = page.getByRole('dialog');
  async function tokens() {
    const response = await page.request.get(admin + '/tokens');
    assert.equal(response.status(), 200);
    return (await response.json()).tokens;
  }
  const settings = await page.request.get(admin);
  assert.equal(settings.status(), 200, 'Could not read MCP settings');
  const initial = await settings.json();
  assert.equal(typeof initial.enabled, 'boolean');

  await page.getByRole('link', { name: 'MCP access' }).click();
  await page.getByText('Connect a client', { exact: true }).click();
  const snippets = page.locator('.mcp-examples pre');
  assert.ok(initial.endpoint, 'Configure a reporting origin on the hosted gateway');
  assert.ok((await snippets.first().innerText()).includes(initial.endpoint));
  assert.match(await snippets.nth(1).innerText(), /MLC_MCP_TOKEN/);
  // A disabled workspace may contain paused clients. Never activate them in a smoke run.
  if (!initial.enabled) {
    const paused = (await tokens()).some(key => !key.revoked && Date.parse(key.expiresAt) > Date.now());
    assert.equal(paused, false, 'Run the lifecycle smoke in an enabled workspace or one without paused clients.');
  }
  let enabledForRun = false;
  try {
    if (!initial.enabled) {
      await page.getByRole('button', { name: 'Enable MCP' }).click();
      enabledForRun = true;
      await page.getByRole('button', { name: 'Disable MCP' }).waitFor();
    }
    await page.getByRole('button', { name: 'Issue MCP key' }).click();
    await dialog.getByLabel('Key label').fill(label);
    const grants = dialog.locator('.scope-picker').getByText('demo', { exact: true }).locator('..');
    await grants.getByRole('group', { name: 'mlc-sandbox', exact: true }).getByLabel('orders', { exact: true }).check();
    await dialog.getByLabel('Save query drafts for review').check();
    assert.ok(!(await dialog.getByLabel('Publish managed datasets').isChecked()));
    const expires = await page.evaluate(() => {
      const localTime = minutes => {
        const d = new Date(Date.now() + minutes * 60000);
        return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
      };
      return [localTime(10), localTime(20)];
    });
    await dialog.getByLabel('Expiration').fill(expires[0]);
    await dialog.getByRole('button', { name: 'Issue MCP key' }).click();
    const secret = dialog.getByLabel('Token secret');
    await secret.waitFor();
    assert.ok(await secret.evaluate(el => el.value.startsWith('mlcmcp_')), 'Missing one-time MCP key');
    await dialog.getByRole('button', { name: 'Done' }).click();
    const key = (await tokens()).find(key => key.label === label);
    assert.ok(key && key.allowDrafts && !key.allowPublish && !key.secret);
    assert.deepEqual(key.grants, [{ connectionId: 'demo', database: 'mlc-sandbox', collection: 'orders' }]);
    const utc = value => page.evaluate(v => new Date(v).toISOString(), value);
    assert.equal(Date.parse(key.expiresAt), Date.parse(await utc(expires[0])));
    await page.getByRole('button', { name: 'Edit expiration for ' + label }).click();
    await dialog.getByLabel('Expiration').fill(expires[1]);
    await dialog.getByRole('button', { name: 'Save expiration' }).click();
    await page.getByText('Expiration updated.', { exact: true }).waitFor();
    const changed = (await tokens()).find(item => item.id === key.id);
    assert.equal(Date.parse(changed.expiresAt), Date.parse(await utc(expires[1])));
    await page.getByRole('button', { name: 'Revoke ' + label }).click();
    await dialog.getByRole('button', { name: 'Revoke key' }).click();
    await page.getByText('Revoked access for ' + label + '.', { exact: true }).waitFor();
    assert.equal((await tokens()).find(item => item.id === key.id).revoked, true);
  } finally {
    try {
      for (const key of await tokens()) {
        if (key.label === label && !key.revoked) {
          const revoked = await page.request.delete(admin + '/tokens/' + encodeURIComponent(key.id), { headers, data: {} });
          assert.equal(revoked.status(), 204, 'Could not revoke the browser fixture key');
        }
      }
    } finally {
      if (enabledForRun) {
        const disabled = await page.request.put(admin, { headers, data: { enabled: false } });
        assert.equal(disabled.status(), 200, 'Could not restore MCP settings');
        assert.equal((await disabled.json()).enabled, false);
      }
    }
  }
  console.log('Verified MCP client setup, collection scope, query permissions, one-time key display, expiration editing and revocation in the hosted console.');
}
