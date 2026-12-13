import { useEffect, useState } from 'react';
import { api, hostedLoopback, message, useList } from './api';
import type { Connection, Token } from './api';
import { EditExpiry, ExpiryTime, useExpiryClock } from './Expiration';
import { t } from './locale';
import { GrantList, IssueToken, Secret } from './Tokens';
import { Button, ActionForm, Alert, Badge, Empty, Icon, PageHeading } from './ui';
import { InventoryTable } from './InventoryTable';

type McpSettings = { enabled: boolean; endpoint?: string };
type McpKey = Token & { expiresAt: string; allowDrafts?: boolean; allowPublish?: boolean };
const tokenPath = 'mcp/tokens';

function ClientSetup({ endpoint }: { endpoint?: string }) {
  // The random loopback launcher only proxies the console. Its origin is never a remote MCP endpoint.
  const loopbackLauncher = hostedLoopback || /^mlc-[a-f0-9]+\.localhost$/i.test(location.hostname);
  const url = endpoint || (loopbackLauncher ? '' : location.origin + '/mcp');
  return <details className="panel mcp-setup"><summary>{t('Connect a client')}</summary>
    {url ? <div className="mcp-examples">
      <p>{t('Set MLC_MCP_TOKEN in your client environment, then add the matching configuration and start a new session.')}</p>
      <div><h3>Codex <code>config.toml</code></h3>
        <pre><code>{'[mcp_servers.mongo_gateway]\nurl = ' + JSON.stringify(url) + '\nbearer_token_env_var = "MLC_MCP_TOKEN"'}</code></pre></div>
      <div><h3>Claude Code <code>.mcp.json</code></h3>
        <pre><code>{JSON.stringify({ mcpServers: { mongo_gateway: {
          type: 'http', url, headers: { Authorization: 'Bearer ${MLC_MCP_TOKEN}' }
        } } }, null, 2)}</code></pre></div>
    </div> : <p className="detail-content">{t('Open the hosted console or set MLC_MCP_ORIGIN on the gateway to get your public MCP endpoint.')}</p>}
  </details>;
}

function KeyInventory({ keys, enabled, edit, revoke }: {
  keys: McpKey[]; enabled: boolean; edit: (token: McpKey) => void; revoke: (token: McpKey) => void
}) {
  const current = useExpiryClock(keys);
  const expired = (key: McpKey) => Date.parse(key.expiresAt) <= current;
  return <InventoryTable label={t('MCP keys')} items={keys} columns={[
    { label: 'Key label', render: key => <>{key.label}<small><code>{key.id}</code></small></> },
    { label: 'Grants', render: key => <>
      {!key.revoked && !expired(key) && !!key.staleGrants?.length &&
        <small className="warning">{key.staleGrants.length === key.grants.length ? t('Stale') : t('Partial access')}</small>}
      <GrantList grants={key.grants} />{key.allowDrafts && <small>{t('Can save drafts')}</small>}
      {key.allowPublish && <small>{t('Can publish datasets')}</small>}</> },
    { label: 'Expiration', render: key => <ExpiryTime token={key} /> },
    { label: 'Status', render: key => {
      const status = key.revoked ? 'Revoked' : expired(key) ? 'Expired' : enabled ? 'Active' : 'Paused';
      return <Badge accent={status === 'Active'}>{t(status)}</Badge>;
    } }
  ]} actions={key => !key.revoked && <>
    {!expired(key) && <button className="text-button" aria-label={t('Edit expiration for ') + key.label} onClick={() => edit(key)}>{t('Edit expiration')}</button>}
    <button className="danger-link" aria-label={t('Revoke ') + key.label} onClick={() => revoke(key)}>{t('Revoke')}</button>
  </>} />;
}

export function McpAccess({ refreshKey }: { refreshKey: number }) {
  const [revision, setRevision] = useState(0);
  const keys = useList<McpKey>(tokenPath, refreshKey + revision, 'tokens');
  const connections = useList<Connection>('connections', refreshKey);
  const [settings, setSettings] = useState<McpSettings | null>(null);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [issuing, setIssuing] = useState(false);
  const [editing, setEditing] = useState<McpKey | null>(null);
  const [revoking, setRevoking] = useState<McpKey | null>(null);
  const [secret, setSecret] = useState('');
  const [notice, setNotice] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    setError(''); setSettings(null);
    api('mcp', 'GET', undefined, controller.signal).then(r => r.json()).then((value: McpSettings) => {
      if (!controller.signal.aborted) setSettings(value);
    }).catch(err => { if (!controller.signal.aborted) setError(message(err)); });
    return () => controller.abort();
  }, [refreshKey]);
  async function toggle() {
    if (!settings || saving) return;
    setSaving(true); setError(''); setNotice('');
    try {
      const response = await api('mcp', 'PUT', JSON.stringify({ enabled: !settings.enabled }));
      setSettings(await response.json());
    } catch (err) { setError(message(err)); }
    finally { setSaving(false); }
  }
  return <div className="mcp-access">
    <PageHeading title={t('MCP access')} description={t('Connect agents to your gateway to explore data and test read-only aggregation pipelines.')} />
    {error && <Alert>{error}</Alert>}
    <section className="panel mcp-service"><div><h2>{t('MCP server')} {settings && <Badge accent={settings.enabled}>{settings.enabled ? t('Enabled') : t('Disabled')}</Badge>}</h2>
      <p>{t('Disabling the server pauses all MCP clients. Unexpired keys resume when you enable it again.')}</p></div>
      <Button variant="surface" color="gray" disabled={!settings || saving} onClick={toggle}>
        {saving ? t('Working…') : settings?.enabled ? t('Disable MCP') : t('Enable MCP')}</Button></section>
    <section className="panel"><div className="panel-header"><h2>{t('MCP keys')}</h2>
      <Button disabled={!settings?.enabled || !connections.list?.length} onClick={() => { setIssuing(true); setNotice(''); }}>
        <Icon name="plus" />{t('Issue MCP key')}</Button></div>
      {notice && <p className="notice" role="status">{notice}</p>}
      {connections.error && <Alert>{connections.error}</Alert>}
      {keys.error ? <Alert>{keys.error}</Alert> : !keys.list ? <p role="status" className="loading">{t('Loading keys…')}</p> :
        keys.list.length ? <KeyInventory keys={keys.list} enabled={settings?.enabled === true} edit={setEditing} revoke={setRevoking} /> :
          <Empty icon="key" title={t('No MCP keys yet')}>{!settings?.enabled ? t('Enable MCP to issue a key.') :
            connections.list && !connections.list.length ? t('Add a connection before issuing a key.') : t('Issue a key for each agent or automation that connects.')}</Empty>}
    </section>
    {settings && <ClientSetup endpoint={settings.endpoint} />}
    {issuing && settings?.enabled && connections.list && <IssueToken items={connections.list} mcp close={() => setIssuing(false)} issued={value => {
      setIssuing(false); setSecret(value); setRevision(r => r + 1);
    }} />}
    {secret && <Secret mcp secret={secret} close={() => setSecret('')} />}
    {editing && <EditExpiry path={tokenPath} token={editing} close={() => setEditing(null)} saved={() => {
      setEditing(null); setRevision(r => r + 1); setNotice(t('Expiration updated.'));
    }} />}
    {revoking && <ActionForm title={t('Revoke key')} confirm={t('Revoke key')} danger close={() => setRevoking(null)} submit={async () => {
      await api(tokenPath + '/' + encodeURIComponent(revoking.id), 'DELETE', '{}');
      setNotice(t('Revoked access for ') + revoking.label + '.'); setRevoking(null); setRevision(r => r + 1);
    }}><p>{t('Revoke ')}<strong>{revoking.label}</strong>{t('? Clients using this key will lose access immediately.')}</p></ActionForm>}
  </div>;
}
