import { useEffect, useState } from 'react';
import { api, message, useList } from './api';
import type { Connection, Token } from './api';
import { Expiration, futureExpiry, localMinute } from './Expiration';
import { t } from './locale';
import { GrantList, IssueToken, Secret } from './Tokens';
import { ActionForm, Alert, Badge, Empty, Icon, PageHeading } from './ui';

type McpSettings = { enabled: boolean; endpoint?: string };
type McpKey = Token & { expiresAt: string; allowDrafts?: boolean; allowPublish?: boolean };
const tokenPath = 'mcp/tokens';

function ClientSetup({ endpoint }: { endpoint?: string }) {
  // The random loopback launcher only proxies the console. Its origin is never a remote MCP endpoint.
  const loopbackLauncher = /^mlc-[a-f0-9]+\.localhost$/i.test(location.hostname);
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
    </div> : <p className="detail-content">{t('Open the hosted console or set MLC_LOOKER_GATEWAY_ORIGIN on the gateway to get your public MCP endpoint.')}</p>}
  </details>;
}

function EditExpiry({ token, close, saved }: { token: McpKey; close: () => void; saved: () => void }) {
  const [expires, setExpires] = useState(() => localMinute(new Date(token.expiresAt)));
  return <ActionForm title={t('Edit expiration')} close={close} confirm={t('Save expiration')} submit={async () => {
    await api(tokenPath + '/' + encodeURIComponent(token.id), 'PUT', JSON.stringify({ expiresAt: futureExpiry(expires) }));
    saved();
  }}><p><strong>{token.label}</strong></p><Expiration value={expires} change={setExpires} /></ActionForm>;
}

function KeyInventory({ keys, enabled, edit, revoke }: {
  keys: McpKey[]; enabled: boolean; edit: (token: McpKey) => void; revoke: (token: McpKey) => void
}) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const next = keys.reduce((next, key) => {
      const expires = Date.parse(key.expiresAt);
      return !key.revoked && expires > now ? Math.min(next, expires) : next;
    }, Infinity);
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(() => setNow(Date.now()), Math.min(next - Date.now() + 1, 2147483647));
    return () => window.clearTimeout(timer);
  }, [keys, now]);
  return <div className="table-scroll" tabIndex={0} role="region" aria-label={t('MCP keys')}><table className="token-table">
    <thead><tr>{['Key label', 'Grants', 'Expiration', 'Status'].map(title => <th key={title} scope="col">{t(title)}</th>)}
      <th scope="col"><span className="sr-only">{t('Actions')}</span></th></tr></thead>
    <tbody>{keys.map(key => {
      const expired = Date.parse(key.expiresAt) <= Math.max(now, Date.now());
      const status = key.revoked ? 'Revoked' : expired ? 'Expired' : enabled ? 'Active' : 'Paused';
      return <tr key={key.id}><td><strong>{key.label}</strong><small>{key.id}</small></td>
        <td><GrantList grants={key.grants} />{key.allowDrafts && <small>{t('Can save drafts')}</small>}
          {key.allowPublish && <small>{t('Can publish datasets')}</small>}</td>
        <td><time dateTime={key.expiresAt}>{new Date(key.expiresAt).toLocaleString(document.documentElement.lang, {
          year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short'
        })}</time></td><td><Badge accent={status === 'Active'}>{t(status)}</Badge></td>
        <td><div className="mcp-key-actions">{!expired && !key.revoked && <button className="text-button"
          aria-label={t('Edit expiration for ') + key.label} onClick={() => edit(key)}>{t('Edit expiration')}</button>}
          {!key.revoked && <button className="danger-link" aria-label={t('Revoke ') + key.label}
            onClick={() => revoke(key)}>{t('Revoke')}</button>}</div></td></tr>;
    })}</tbody></table></div>;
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
      <button className="secondary" disabled={!settings || saving} onClick={toggle}>
        {saving ? t('Working…') : settings?.enabled ? t('Disable MCP') : t('Enable MCP')}</button></section>
    <section className="panel"><div className="panel-header"><h2>{t('MCP keys')}</h2>
      <button className="primary" disabled={!settings?.enabled || !connections.list?.length} onClick={() => { setIssuing(true); setNotice(''); }}>
        <Icon name="plus" />{t('Issue MCP key')}</button></div>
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
    {editing && <EditExpiry token={editing} close={() => setEditing(null)} saved={() => {
      setEditing(null); setRevision(r => r + 1); setNotice(t('Expiration updated.'));
    }} />}
    {revoking && <ActionForm title={t('Revoke key')} confirm={t('Revoke key')} danger close={() => setRevoking(null)} submit={async () => {
      await api(tokenPath + '/' + encodeURIComponent(revoking.id), 'DELETE', '{}');
      setNotice(t('Revoked access for ') + revoking.label + '.'); setRevoking(null); setRevision(r => r + 1);
    }}><p>{t('Revoke ')}<strong>{revoking.label}</strong>{t('? Clients using this key will lose access immediately.')}</p></ActionForm>}
  </div>;
}
