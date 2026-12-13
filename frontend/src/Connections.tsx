import { t } from './locale';
import { useEffect, useRef, useState } from 'react';
import { api, lines, message } from './api';
import type { Connection } from './api';
import { Button, ActionForm, Alert, Badge, Empty, Icon, PageHeading } from './ui';
import { ChangeImpact, DeleteReview, readImpact, type Impact } from './ChangeImpact';

function ConnectionForm({ source, close, saved }: { source?: Connection; close: () => void; saved: (id: string) => void }) {
  const [id, setID] = useState(source?.id ?? '');
  const [uri, setURI] = useState('');
  const [impact, setImpact] = useState<Impact | null>(null);
  const [rows, setRows] = useState(() => Object.entries(source?.databases ?? { '': [] }).map(([database, collections], key) => ({ key, database, collections: collections.join('\n') })));
  const nextKey = useRef(rows.length);
  function change(key: number, field: 'database' | 'collections', value: string) {
    setRows(rows.map(row => row.key === key ? { ...row, [field]: value } : row));
  }
  async function save() {
    const databases = Object.create(null) as Record<string, string[]>;
    for (const row of rows) {
      const name = row.database.trim();
      const collections = lines(row.collections);
      if (!name || !collections.length) throw new Error(t('Enter a database name and at least one collection for each database.'));
      if (Object.hasOwn(databases, name)) throw new Error(t('Each database name must appear only once.'));
      if (new Set(collections).size !== collections.length) throw new Error(t('Each collection must appear only once within its database.'));
      databases[name] = collections;
    }
    if (source && !impact) {
      // The preview only needs to know whether the credential changes.
      setImpact(await readImpact(JSON.stringify({ connection: { id, revision: source.revision, databases, rotateCredential: !!uri } })));
      return;
    }
    const body = source ? { revision: source.revision, databases, ...(uri && { uri }) } : { id, uri, databases };
    const path = source ? 'connections/' + encodeURIComponent(source.id) : 'connections';
    await api(path, source ? 'PUT' : 'POST', JSON.stringify(body));
    setURI('');
    saved(id);
  }
  if (impact) return <ActionForm key="review" title={t('Review changes')} confirm={t('Save connection')} close={close} back={() => setImpact(null)} submit={save}>
    <p>{t('Connection')} · <strong>{id}</strong></p>
    {uri && <p className="warning">{t('Saving replaces the stored database credential.')}</p>}
    <ChangeImpact impact={impact} />
  </ActionForm>;
  return <ActionForm title={source ? t('Edit connection') : t('Add connection')} confirm={source ? t('Review changes') : t("Save connection")} close={close} submit={save}>
    <label>{t("Connection ID")}<input autoFocus value={id} onChange={event => setID(event.target.value)} disabled={!!source} required maxLength={64} pattern="[A-Za-z0-9_\-]{1,64}" placeholder={t("e.g. reporting")} spellCheck={false} /></label>
    <label>{t("Connection URI")}<input type="password" autoComplete="new-password" value={uri} onChange={event => setURI(event.target.value)} required={!source} placeholder={source ? t('Enter a new URI to rotate credentials') : t('mongodb://… or mongodb+srv://…')} spellCheck={false} /></label>
    <p className="field-note">{source ? t('Leave blank to keep the stored credential. Replacing it invalidates existing reporting grants for this connection.') : t('Use a read-only identity. SRV URIs use TLS by default. For mongodb:// URIs, include tls=true.')}</p>
    <div className="field-heading"><h3>{t("Allowed namespaces")}</h3><button type="button" className="text-button" onClick={() => setRows([...rows, { key: nextKey.current++, database: '', collections: '' }])}><Icon name="plus" />{t("Add database")}</button></div>
    {rows.map(row => <div className="namespace-fields" key={row.key}>
      <label>{t("Database name")}<input required value={row.database} onChange={event => change(row.key, 'database', event.target.value)} placeholder={t("e.g. analytics")} spellCheck={false} /></label>
      <label>{t("Collections")}<textarea required rows={2} value={row.collections} onChange={event => change(row.key, 'collections', event.target.value)} placeholder={t("One collection per line")} spellCheck={false} /></label>
      {rows.length > 1 && <button className="text-button" type="button" onClick={() => setRows(rows.filter(item => item.key !== row.key))}>{t("Remove database")}</button>}
    </div>)}
  </ActionForm>;
}

function ConnectionTest({ id }: { id: string }) {
  const request = useRef<AbortController | null>(null);
  const [testing, setTesting] = useState(false);
  const [passed, setPassed] = useState<Date | null>(null);
  const [error, setError] = useState('');
  useEffect(() => () => request.current?.abort(), []);
  async function test() {
    const controller = new AbortController();
    request.current = controller;
    setTesting(true); setError(''); setPassed(null);
    try {
      const result = await api('connections/' + encodeURIComponent(id) + '/test', 'POST', '{}', controller.signal);
      if ((await result.json()).status !== 'ready') throw new Error(t('Connection test failed.'));
      if (!controller.signal.aborted) setPassed(new Date());
    } catch (reason) {
      if (!controller.signal.aborted) setError(message(reason));
    } finally {
      if (!controller.signal.aborted) setTesting(false);
    }
  }
  return <div className="connection-test">
    <div><Button variant="surface" color="gray" disabled={testing} onClick={test}><Icon name="cable" />
      {testing ? t('Testing…') : t('Test connection')}</Button>
      <span role="status">{passed && <><Badge accent>{t('Connection test passed')}</Badge> · <time dateTime={passed.toISOString()}>{passed.toLocaleTimeString(document.documentElement.lang)}</time></>}</span>
    </div>
    {error ? <Alert>{error}</Alert> : <p>{t('Checks read access to one allowed collection in each database.')}</p>}
  </div>;
}

function ScopeStats({ items }: { items: Connection[] }) {
  const dbs = items.flatMap(item => Object.values(item.databases));
  const stats = [
    { icon: 'database', label: 'Connections', value: items.length },
    { icon: 'layers', label: 'Allowed databases', value: dbs.length },
    { icon: 'grid', label: 'Allowed collections', value: dbs.reduce((count, list) => count + list.length, 0) }
  ] as const;
  return <dl className="stats">{stats.map(stat => <div key={t(stat.label)}><dt><span className="stat-icon"><Icon name={stat.icon} /></span>{t(stat.label)}</dt><dd>{stat.value}</dd></div>)}</dl>;
}

export function Connections({ items, refresh }: { items: Connection[]; refresh: () => void }) {
  const [selected, setSelected] = useState('');
  const [search, setSearch] = useState('');
  const [modal, setModal] = useState<{ action: 'add' } | { action: 'edit' | 'delete'; source: Connection } | null>(null);
  const [notice, setNotice] = useState('');
  const visible = items.filter(item => item.id.toLowerCase().includes(search.trim().toLowerCase()));
  const active = visible.find(item => item.id === selected) ?? visible[0];
  function saved(id: string) {
    setNotice(t('Saved connection ') + id + '.'); setSelected(id); setSearch(''); setModal(null); refresh();
  }
  return <>
    <PageHeading title={t("Connections")} description={t("Manage database connections and the collections available for reporting.")} action={<Button onClick={() => setModal({ action: 'add' })}><Icon name="plus" />{t("Add connection")}</Button>} />
    <ScopeStats items={items} />
    {notice && <p role="status" className="notice">{notice}</p>}
    <div className="inventory">
      <section className="panel"><div className="panel-header"><h2>{t("Connection directory")}</h2><span className="counter">{items.length}</span></div>
        <div className="search"><Icon name="search" /><input aria-label={t("Find a connection")} type="search" placeholder={t("Find a connection…")} value={search} onChange={event => setSearch(event.target.value)} /></div>
        {visible.length ? <ul className="directory">{visible.map(item => <li key={item.id}><button aria-pressed={item.id === active?.id} onClick={() => setSelected(item.id)}>
          <span className="icon-box"><Icon name="database" /></span><span className="directory-name"><strong>{item.id}</strong><small>{item.managed ? t('Console managed') : t('Deployment managed')}</small></span><Icon name="right" />
        </button></li>)}</ul> : <Empty icon="database" title={search ? t('No matching connections') : t('No connections yet')}>{search ? t('Try another connection ID.') : t('Add a connection to make a collection available for reporting.')}</Empty>}
      </section>
      <section className="panel detail"><div className="panel-header"><h2>{t("Connection details")}</h2></div>{active ? <>
        <div className="detail-summary"><div className="detail-id"><span className="icon-box big"><Icon name="database" /></span><div><small className="meta-label">{t("Connection ID")}</small><h3>{active.id}</h3></div></div>
          <Badge accent={active.managed}>{active.managed ? t('Console managed') : t('Deployment managed')}</Badge></div>
        <div className="detail-content"><h3>{t("Allowed namespaces")}</h3>
          <ul className="dbs">{Object.entries(active.databases).map(([db, collections]) => <li key={db}><div className="db-name"><Icon name="folder" /><strong>{db}</strong></div>
            <div className="chips">{collections.map(name => <code key={name}>{name}</code>)}</div></li>)}</ul>
          {!active.managed && <p className="hint"><Icon name="lock" />{t("Edit this connection in the gateway deployment configuration.")}</p>}
          <ConnectionTest key={active.id + ':' + active.revision} id={active.id} />
        </div>
        <footer className="detail-actions"><Button asChild variant="surface" color="gray"><a href={'#workspace?connection=' + encodeURIComponent(active.id)}><Icon name="terminal" />{t("Open pipeline workspace")}</a></Button>
          {active.managed && <><Button variant="surface" color="gray" onClick={() => setModal({ action: 'edit', source: active })}><Icon name="edit" />{t("Edit connection")}</Button>
            <button className="danger-link" onClick={() => setModal({ action: 'delete', source: active })}>{t("Delete connection")}</button></>}</footer>
      </> : <Empty icon="layers" title={t("No connection selected")}>{t("Choose a connection from the directory to inspect its namespaces.")}</Empty>}</section>
    </div>
    {(modal?.action === 'add' || modal?.action === 'edit') && <ConnectionForm source={modal.action === 'edit' ? modal.source : undefined} close={() => setModal(null)} saved={saved} />}
    {modal?.action === 'delete' && <DeleteReview kind="connection" item={modal.source} close={() => setModal(null)} deleted={() => {
      setNotice(t('Deleted connection ') + modal.source.id + '.'); setModal(null); refresh();
    }} />}
  </>;
}
