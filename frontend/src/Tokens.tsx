import { t } from './locale';
import { Expiration, futureExpiry, localMinute } from './Expiration';
import { useState } from 'react';
import { api, useList } from './api';
import type { CollectionGrant, Connection, Dataset, DatasetGrant, Grant, Token } from './api';
import { ActionForm, Alert, Badge, Empty, Icon, Modal, PageHeading } from './ui';

export function IssueToken({ items, close, issued, mcp = false }: { items: Connection[]; close: () => void; issued: (secret: string) => void; mcp?: boolean }) {
  const [label, setLabel] = useState('');
  const [allowDrafts, setAllowDrafts] = useState(false);
  const [allowPublish, setAllowPublish] = useState(false);
  const [expires, setExpires] = useState(() => localMinute(new Date(Date.now() + 30 * 86400000)));
  const [selected, setSelected] = useState<CollectionGrant[]>([]);
  const [datasetGrants, setDatasetGrants] = useState<DatasetGrant[]>([]);
  const datasets = useList<Dataset>('datasets', 0);
  function toggleField(datasetId: string, field: string, checked: boolean) {
    setDatasetGrants(current => {
      const existing = current.find(item => item.datasetId === datasetId);
      if (!existing) return checked ? [...current, {datasetId, fields: [field]}] : current;
      const fields = checked ? [...existing.fields, field] : existing.fields.filter(name => name !== field);
      return fields.length ? current.map(item => item === existing ? { datasetId, fields } : item) : current.filter(item => item !== existing);
    });
  }
  function toggle(grant: CollectionGrant, checked: boolean) {
    if (!checked && selected.length === 1) {
      setAllowDrafts(false);
      setAllowPublish(false);
    }
    setSelected(current => checked ? [...current, grant] : current.filter(item =>
      item.connectionId !== grant.connectionId || item.database !== grant.database || item.collection !== grant.collection));
  }
  return <ActionForm title={mcp ? t("Issue MCP key") : t("Issue access token")} close={close} confirm={mcp ? t("Issue MCP key") : t("Issue token")} submit={async () => {
    if (!label.trim()) throw new Error(t('Enter a descriptive token label.'));
    const grants = [...selected, ...datasetGrants];
    if (!grants.length) throw new Error(t('Select a dataset field or a source collection.'));
    const body = { label: label.trim(), grants, ...(mcp ? { expiresAt: futureExpiry(expires), allowDrafts, allowPublish } : {}) };
    const response = await api(mcp ? 'mcp/tokens' : 'tokens', 'POST', JSON.stringify(body));
    const { secret }: { secret: string } = await response.json();
    issued(secret);
  }}>
    <label>{mcp ? t("Key label") : t("Token label")}<input autoFocus required value={label} onChange={event => setLabel(event.target.value)} placeholder={mcp ? t("e.g. Sales query assistant") : t("e.g. Finance reporting")} /></label>
    {mcp && <Expiration value={expires} change={setExpires} />}
    <h3>{t("Dataset field access")}</h3>
    {datasets.error ? <Alert>{datasets.error}</Alert> : !datasets.list ? <p className="field-note" role="status">{t("Loading datasets…")}</p> :
      datasets.list.length === 0 ? <p className="field-note">{t("Published datasets will appear here.")}</p> : <div className="scope-picker">{datasets.list.map(dataset =>
        <fieldset key={dataset.id} className="scope-db"><legend>{dataset.id}</legend>{dataset.fields.map(field =>
          <label key={field.name}><input type="checkbox" onChange={event => toggleField(dataset.id, field.name, event.target.checked)} />{field.name}</label>
        )}</fieldset>)}</div>}
    <h3>{t("Source collection access")}</h3><p className="field-note">{t("Selecting a source grants direct access to all its fields, including fields excluded from datasets.")}</p>
    <div className="scope-picker">{items.map(source => <div key={source.id}><div className="scope-source"><Icon name="database" />{source.id}</div>
      {Object.entries(source.databases).map(([db, names]) => <fieldset key={db} className="scope-db"><legend>{db}</legend>
        {names.map(collection => <label key={collection}><input type="checkbox" onChange={event => toggle({ connectionId: source.id, database: db, collection }, event.target.checked)} />{collection}</label>)}</fieldset>)}</div>)}</div>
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

export function Secret({ secret, close, mcp = false }: { secret: string; close: () => void; mcp?: boolean }) {
  const [status, setStatus] = useState('');
  return <Modal title={mcp ? t("MCP key issued") : t("Token issued")} close={close}><div className="form-fields"><p>{mcp ? t("Copy this key now and store it in your client’s secret store as MLC_MCP_TOKEN. Its value is shown once.") : t("Copy this token now and store it with your reporting client. Its value is shown once.")}</p>
    <label>{t("Token secret")}<textarea autoFocus readOnly autoComplete="off" spellCheck={false} rows={3} className="secret" value={secret} onFocus={event => event.target.select()} /></label>
    {status && <p role="status">{status}</p>}</div>
    <footer className="form-actions"><button className="secondary" onClick={async () => {
      try { await navigator.clipboard.writeText(secret); setStatus(t('Copied to clipboard.')); }
      catch { setStatus(t('Select and copy the value in the token field.')); }
    }}><Icon name="copy" />{t("Copy token")}</button><button className="primary" onClick={close}>{t("Done")}</button></footer></Modal>;
}

export function GrantList({ grants }: { grants: Grant[] }) {
  return <details><summary>{grants.length} {grants.length === 1 ? t('grant') : t('grants')}</summary><ul className="grant-list">{grants.map(grant => <li key={JSON.stringify(grant)}><code>{'datasetId' in grant ? grant.datasetId + ' · ' + grant.fields.join(', ') : [grant.connectionId, grant.database, grant.collection].join(' / ')}</code></li>)}</ul></details>;
}

export function Tokens({ items, refreshKey }: { items: Connection[]; refreshKey: number }) {
  const [updates, setUpdates] = useState(0);
  const refresh = () => setUpdates(count => count + 1);
  const { list, error } = useList<Token>('tokens', refreshKey + updates);
  const [issuing, setIssuing] = useState(false);
  const [revoking, setRevoking] = useState<Token | null>(null);
  const [secret, setSecret] = useState('');
  const [notice, setNotice] = useState('');
  return <>
    <PageHeading title={t("Access tokens")} description={t("Grant reporting clients access to dataset fields or source collections.")} action={<button className="primary" disabled={!items.length} onClick={() => setIssuing(true)}><Icon name="plus" />{t("Issue token")}</button>} />
    {notice && <p role="status" className="notice">{notice}</p>}
    {error && <Alert>{error}</Alert>}
    <section className="panel"><div className="panel-header"><h2>{t("Reporting tokens")}</h2>{list && <span className="counter">{list.length}</span>}</div>
      {list?.length ? <div className="table-scroll" tabIndex={0} role="region" aria-label={t("Reporting tokens")}><table className="token-table"><thead><tr><th scope="col">Token</th><th scope="col">{t("Reporting access")}</th><th scope="col">{t("Created")}</th><th scope="col">{t("Status")}</th><th scope="col"><span className="sr-only">{t("Actions")}</span></th></tr></thead>
        <tbody>{list.map(token => <tr key={token.id}><td><strong>{token.label}</strong><small>{token.id}</small></td>
          <td><GrantList grants={token.grants} /></td>
          <td><time dateTime={token.createdAt}>{new Date(token.createdAt).toLocaleDateString(document.documentElement.lang, { day: 'numeric', month: 'short', year: 'numeric' })}</time></td>
          <td><Badge accent={!token.revoked}>{token.revoked ? t('Revoked') : t('Active')}</Badge></td><td>{!token.revoked && <button className="danger-link" aria-label={t('Revoke ') + token.label} onClick={() => setRevoking(token)}>{t("Revoke")}</button>}</td></tr>)}</tbody></table></div>
        : list ? <Empty icon="key" title={t("No access tokens yet")}>{items.length ? t('Issue a token to connect a reporting client to dataset fields or collections.') : t('Add a connection before issuing a token.')}</Empty> : !error && <p className="loading" role="status">{t("Loading tokens…")}</p>}
    </section>
    {issuing && <IssueToken items={items} close={() => setIssuing(false)} issued={value => { setSecret(value); setIssuing(false); setNotice(''); refresh(); }} />}
    {secret && <Secret secret={secret} close={() => setSecret('')} />}
    {revoking && <ActionForm title={t("Revoke token")} confirm={t("Revoke token")} danger close={() => setRevoking(null)} submit={async () => {
      await api('tokens/' + encodeURIComponent(revoking.id), 'DELETE', '{}');
      setNotice(t('Revoked access for ') + revoking.label + '.'); setRevoking(null); refresh();
    }}><p>{t("Revoke ")}<strong>{revoking.label}</strong>{t("? Clients using this token will lose their granted access.")}</p></ActionForm>}
  </>;
}
