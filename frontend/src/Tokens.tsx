import { t } from './locale';
import { defaultExpiry, EditExpiry, Expiration, ExpiryTime, futureExpiry, upcoming, useExpiryClock } from './Expiration';
import { useState } from 'react';
import { api, useList } from './api';
import type { CollectionGrant, Connection, Dataset, DatasetGrant, Grant, Token } from './api';
import { Button, ActionForm, Alert, Badge, Empty, Icon, Modal, PageHeading } from './ui';
import { InventoryTable } from './InventoryTable';
import { RotateToken } from './RotateToken';

type Reviewed<T> = T & { grantRevision: string };

export function IssueToken({ items, close, issued, mcp = false }: { items: Connection[]; close: () => void; issued: (secret: string) => void; mcp?: boolean }) {
  const [label, setLabel] = useState('');
  const [allowDrafts, setAllowDrafts] = useState(false);
  const [allowPublish, setAllowPublish] = useState(false);
  const [dated, setDated] = useState(mcp);
  const [expires, setExpires] = useState(defaultExpiry);
  const [selected, setSelected] = useState<Reviewed<CollectionGrant>[]>([]);
  const [datasetGrants, setDatasetGrants] = useState<Reviewed<DatasetGrant>[]>([]);
  const datasets = useList<Dataset>('datasets', 0);
  function toggleField(dataset: Dataset, field: string, checked: boolean) {
    const { id: datasetId, grantRevision } = dataset;
    if (!grantRevision) return;
    setDatasetGrants(current => {
      const existing = current.find(item => item.datasetId === datasetId);
      if (!existing) return checked ? [...current, {datasetId, grantRevision, fields: [field]}] : current;
      const fields = checked ? [...existing.fields, field] : existing.fields.filter(name => name !== field);
      return fields.length ? current.map(item => item === existing ? { ...existing, fields } : item) : current.filter(item => item !== existing);
    });
  }
  function toggle(source: Connection, database: string, collection: string, checked: boolean) {
    const { id: connectionId, grantRevision } = source;
    if (!grantRevision) return;
    if (!checked && selected.length === 1) {
      setAllowDrafts(false);
      setAllowPublish(false);
    }
    setSelected(current => checked ? [...current, { connectionId, database, collection, grantRevision }] : current.filter(item =>
      item.connectionId !== connectionId || item.database !== database || item.collection !== collection));
  }
  return <ActionForm title={mcp ? t("Issue MCP key") : t("Issue access token")} close={close} confirm={mcp ? t("Issue MCP key") : t("Issue token")} submit={async () => {
    if (!label.trim()) throw new Error(t('Enter a descriptive token label.'));
    const grants = [...selected, ...datasetGrants];
    if (!grants.length) throw new Error(t('Select a dataset field or a source collection.'));
    const body = { label: label.trim(), grants, ...(dated && { expiresAt: futureExpiry(expires) }), ...(mcp && { allowDrafts, allowPublish }) };
    const response = await api(mcp ? 'mcp/tokens' : 'tokens', 'POST', JSON.stringify(body));
    const { secret }: { secret: string } = await response.json();
    issued(secret);
  }}>
    <label>{mcp ? t("Key label") : t("Token label")}<input autoFocus required value={label} onChange={event => setLabel(event.target.value)} placeholder={mcp ? t("e.g. Sales query assistant") : t("e.g. Finance reporting")} /></label>
    {!mcp && <label className="check"><input type="checkbox" checked={dated} onChange={event => setDated(event.target.checked)} />{t('Set expiration')}</label>}
    {dated && <Expiration value={expires} change={setExpires} />}
    <h3>{t("Dataset field access")}</h3>
    {datasets.error ? <Alert>{datasets.error}</Alert> : !datasets.list ? <p className="field-note" role="status">{t("Loading datasets…")}</p> :
      datasets.list.length === 0 ? <p className="field-note">{t("Published datasets will appear here.")}</p> : <div className="scope-picker">{datasets.list.map(dataset =>
        <fieldset key={dataset.id} className="scope-db" disabled={!dataset.grantRevision}><legend>{dataset.id}{!dataset.grantRevision && <Badge>{t('Stale')}</Badge>}</legend>{dataset.fields.map(field =>
          <label key={field.name}><input type="checkbox" onChange={event => toggleField(dataset, field.name, event.target.checked)} />{field.name}</label>
        )}</fieldset>)}</div>}
    <h3>{t("Source collection access")}</h3><p className="field-note">{t("Selecting a source grants direct access to all its fields, including fields excluded from datasets.")}</p>
    <div className="scope-picker">{items.map(source => <div key={source.id}><div className="scope-source"><Icon name="database" />{source.id}</div>
      {Object.entries(source.databases).map(([db, names]) => <fieldset key={db} className="scope-db" disabled={!source.grantRevision}><legend>{db}</legend>
        {names.map(collection => <label key={collection}><input type="checkbox" onChange={event => toggle(source, db, collection, event.target.checked)} />{collection}</label>)}</fieldset>)}</div>)}</div>
    {mcp && <fieldset className="mcp-permissions" disabled={!selected.length}>
      <legend>{t('Query permissions')}</legend>
      <p className="field-note">{t('Select a source collection to grant additional permissions.')}</p>
      <label><input type="checkbox" checked={allowDrafts} onChange={event => setAllowDrafts(event.target.checked)} />
        {t('Save query drafts for review')}</label>
      <label><input type="checkbox" checked={allowPublish} onChange={event => setAllowPublish(event.target.checked)} />
        {t('Publish managed datasets')}</label>
      <p className="field-note">{t('Published datasets appear immediately in the workspace.')}</p>
    </fieldset>}
  </ActionForm>;
}

export function Secret({ secret, close, mcp = false, original }: { secret: string; close: () => void; mcp?: boolean; original?: Token }) {
  const [status, setStatus] = useState('');
  return <Modal title={mcp ? t("MCP key issued") : t("Token issued")} close={close}><div className="form-fields"><p>{mcp ? t("Copy this key now and store it in your client’s secret store as MLC_MCP_TOKEN. Its value is shown once.") : t("Copy this token now and store it with your reporting client. Its value is shown once.")}</p>
    <label>{t("Token secret")}<textarea autoFocus readOnly autoComplete="off" spellCheck={false} rows={3} className="secret" value={secret} onFocus={event => event.target.select()} /></label>
    {original && <div>
      <h3>{t('Update Looker Studio')}</h3>
      <p>{t('Reauthorize the connector with this token. It replaces the saved key for this gateway. Refresh each affected data source and check its charts before revoking the original token.')}</p>
      <p className="hint">{t('Original token')} · <strong>{original.label}</strong> · <code>{original.id}</code></p>
    </div>}
    {status && <p role="status">{status}</p>}</div>
    <footer className="form-actions"><Button variant="surface" color="gray" onClick={async () => {
      try { await navigator.clipboard.writeText(secret); setStatus(t('Copied to clipboard.')); }
      catch { setStatus(t('Select and copy the value in the token field.')); }
    }}><Icon name="copy" />{t("Copy token")}</Button><Button onClick={close}>{t("Done")}</Button></footer></Modal>;
}

export function GrantList({ grants }: { grants: Grant[] }) {
  return <details><summary>{grants.length} {grants.length === 1 ? t('grant') : t('grants')}</summary><ul className="grant-list">{grants.map(grant => <li key={JSON.stringify(grant)}><code>{'datasetId' in grant ? grant.datasetId + ' · ' + grant.fields.join(', ') : [grant.connectionId, grant.database, grant.collection].join(' / ')}</code></li>)}</ul></details>;
}

function RevokeToken({ token, replacements, close, revoked }: {
  token: Token; replacements: Token[]; close: () => void; revoked: () => void
}) {
  const [verified, setVerified] = useState(false);
  return <ActionForm title={t('Revoke token')} confirm={t('Revoke token')} danger close={close}
    disabled={!!replacements.length && !verified} submit={async () => {
      await api('tokens/' + encodeURIComponent(token.id), 'DELETE', '{}');
      revoked();
    }}>
    <p>{t('Revoke ')}<strong>{token.label}</strong>{t('? Clients using this token will lose their granted access.')}</p>
    <p className="field-note"><code>{token.id}</code></p>
    {!!replacements.length && <>
      <h3>{t('Replacement tokens')}</h3>
      {replacements.map(item => <p key={item.id}>{item.label} · <code>{item.id}</code></p>)}
      <label className="check"><input type="checkbox" checked={verified} onChange={event => setVerified(event.target.checked)} />
        {t('I verified the replacement with every data source.')}</label>
    </>}
  </ActionForm>;
}

function AccessStatus({ token, expired }: { token: Token; expired: boolean }) {
  if (token.revoked || expired) return <Badge>{token.revoked ? t('Revoked') : t('Expired')}</Badge>;
  if (token.staleGrants?.length) return <>
    <Badge>{token.staleGrants.length === token.grants.length ? t('Stale') : t('Partial access')}</Badge>
    <small className="warning">{t('Rotate to review access')}</small>
  </>;
  return <Badge accent>{t('Active')}</Badge>;
}

export function Tokens({ items, refreshKey }: { items: Connection[]; refreshKey: number }) {
  const [updates, setUpdates] = useState(0);
  const refresh = () => setUpdates(count => count + 1);
  const { list, error } = useList<Token>('tokens', refreshKey + updates);
  const [issuing, setIssuing] = useState(false);
  const [revoking, setRevoking] = useState<Token | null>(null);
  const [editing, setEditing] = useState<Token | null>(null);
  const [rotating, setRotating] = useState<Token | null>(null);
  const [issued, setIssued] = useState<{ secret: string; original?: Token } | null>(null);
  const [notice, setNotice] = useState('');
  const now = useExpiryClock(list, upcoming);
  const expiry = (token: Token) => token.expiresAt ? Date.parse(token.expiresAt) : Infinity;
  const replacements = (token: Token) => list?.filter(item => item.replaces === token.id && !item.revoked && expiry(item) > now) ?? [];
  function showSecret(secret: string) {
    setIssued({ secret, original: rotating ?? undefined });
    setIssuing(false); setRotating(null); setNotice(''); refresh();
  }
  return <>
    <PageHeading title={t("Access tokens")} description={t("Grant reporting clients access to dataset fields or source collections.")} action={<Button disabled={!items.length} onClick={() => setIssuing(true)}><Icon name="plus" />{t("Issue token")}</Button>} />
    {notice && <p role="status" className="notice">{notice}</p>}
    {error && <Alert>{error}</Alert>}
    <section className="panel"><div className="panel-header"><h2>{t("Reporting tokens")}</h2>{list && <span className="counter">{list.length}</span>}</div>
      {list?.length ? <InventoryTable label={t('Reporting tokens')} items={list} columns={[
        { label: 'Token', render: token => <>{token.label}<small><code>{token.id}</code></small>
          {token.replaces && <small>{t('Replaces')} <code>{token.replaces}</code></small>}
        </> },
        { label: 'Reporting access', render: token => <GrantList grants={token.grants} /> },
        { label: 'Created', render: token => <time dateTime={token.createdAt}>{new Date(token.createdAt).toLocaleDateString(document.documentElement.lang, { day: 'numeric', month: 'short', year: 'numeric' })}</time> },
        { label: 'Expiration', render: token => <><ExpiryTime token={token} />
          {!token.revoked && expiry(token) > now && expiry(token) <= now + upcoming && <small className="warning">{t('Expires within 7 days')}</small>}</> },
        { label: 'Status', render: token => <AccessStatus token={token} expired={expiry(token) <= now} /> }
      ]} actions={token => !token.revoked && <>
        {expiry(token) > now && <>
          <button className="text-button" aria-label={t('Rotate ') + token.label} onClick={() => setRotating(token)}>{t('Rotate')}</button>
          <button className="text-button" aria-label={t('Edit expiration for ') + token.label} onClick={() => setEditing(token)}>{t('Edit expiration')}</button>
        </>}
        <button className="danger-link" aria-label={t('Revoke ') + token.label} onClick={() => setRevoking(token)}>{t('Revoke')}</button>
      </>} />
        : list ? <Empty icon="key" title={t("No access tokens yet")}>{items.length ? t('Issue a token to connect a reporting client to dataset fields or collections.') : t('Add a connection before issuing a token.')}</Empty> : !error && <p className="loading" role="status">{t("Loading tokens…")}</p>}
    </section>
    {issuing && <IssueToken items={items} close={() => setIssuing(false)} issued={showSecret} />}
    {rotating && <RotateToken token={rotating} items={items} close={() => setRotating(null)} issued={showSecret} />}
    {issued && <Secret {...issued} close={() => setIssued(null)} />}
    {editing && <EditExpiry path="tokens" token={editing} close={() => setEditing(null)} saved={() => {
      setEditing(null); setNotice(t('Expiration updated.')); refresh();
    }} />}
    {revoking && <RevokeToken token={revoking} replacements={replacements(revoking)} close={() => setRevoking(null)} revoked={() => {
      setNotice(t('Revoked access for ') + revoking.label + '.'); setRevoking(null); refresh();
    }} />}
  </>;
}
