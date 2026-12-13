import { t } from './locale';
import { useRef, useState } from 'react';
import { api, lines, message, useList } from './api';
import type { Connection, Dataset, DatasetField, Result } from './api';
import { Button, ActionForm, Alert, Empty, Icon, PageHeading } from './ui';

import type { Role } from './Accounts';
import { SavedLaunch } from './Workbench';
import { ChangeImpact, DeleteReview, readImpact, type Impact } from './ChangeImpact';

const types = ['TEXT', 'NUMBER', 'BOOLEAN', 'YEAR_MONTH_DAY_SECOND'];

type Validation = { valid: boolean; rowCount: number; empty: boolean; reportFields: string[]; missingFields: string[] };

function filterObject(filters: string) {
  const raw = filters.trim() || '{}';
  try {
    const value = JSON.parse(raw);
    if (value && typeof value === 'object' && !Array.isArray(value)) return raw;
  } catch { /* Report a localized error without echoing filter values. */ }
  throw new Error(t('Enter equality filters as a JSON object.'));
}

function DatasetEditor({ items, original, close, saved }: {
  items: Connection[]; original?: Dataset; close: () => void; saved: (id: string) => void
}) {
  const [id, setID] = useState(original?.id ?? '');
  const [sourceID, setSource] = useState(original?.connectionId ?? items[0]?.id ?? '');
  const source = items.find(item => item.id === sourceID);
  const databases = Object.keys(source?.databases ?? {});
  const [database, setDatabase] = useState(original?.database ?? databases[0] ?? '');
  const collections = source?.databases[database] ?? [];
  const [collection, setCollection] = useState(original?.collection ?? collections[0] ?? '');
  const [pipeline, setPipeline] = useState(original?.pipelineText ?? '[]');
  const [filters, setFilters] = useState('');
  const [reportFields, setReportFields] = useState('');
  const [field, setField] = useState('');
  const [startDate, setStartDate] = useState('');
  const [endDate, setEndDate] = useState('');
  const [review, setReview] = useState<{ validation: Validation; impact: Impact; body: string } | null>(null);
  const [rows, setRows] = useState((original?.fields ?? [{name: '', type: 'TEXT'}]).map((field, key) => ({...field, key})));
  const dateFields = rows.filter(row => row.name && row.type === 'YEAR_MONTH_DAY_SECOND');
  const nextKey = useRef(rows.length);
  function changeField(key: number, update: Partial<DatasetField>) {
    setRows(current => current.map(row => row.key === key ? {...row, ...update} : row));
  }
  if (review) {
    const { validation, impact, body } = review;
    return <ActionForm key="review" title={t('Review publication')} close={close} back={() => setReview(null)}
      confirm={original ? t('Republish dataset') : t('Publish dataset')} submit={async () => {
        await api(original ? 'datasets/' + encodeURIComponent(original.id) : 'datasets', original ? 'PUT' : 'POST', body);
        saved(id);
      }}>
      <p className="notice" role="status"><strong>{id}</strong> · {t('Rows checked')} {validation.rowCount}</p>
      <p className="field-note">{t('Report fields')} · {validation.reportFields.join(', ')}</p>
      {validation.empty && <p className="warning">{t('No rows matched. Check the filters and date range before publishing.')}</p>}
      {!!validation.missingFields?.length && <p className="warning">{t('Missing or null in every row')} · {validation.missingFields.join(', ')}</p>}
      <ChangeImpact impact={impact} />
    </ActionForm>;
  }
  return <ActionForm title={original ? t('Edit dataset') : t('Publish dataset')} close={close} confirm={t('Validate report')} submit={async () => {
    if (!collections.includes(collection)) throw new Error(t('Choose an available source collection.'));
    try { if (!Array.isArray(JSON.parse(pipeline))) throw new Error(); }
    catch { throw new Error(t('Enter the saved pipeline as a JSON array.')); }
    const fields = rows.map(({ name, type }) => ({ name, type }));
    if (new Set(fields.map(field => field.name)).size !== fields.length) throw new Error(t('Use a different name for each published field.'));
    const range = field || startDate || endDate;
    if (range && (!dateFields.some(row => row.name === field) || !startDate || !endDate || startDate > endDate)) throw new Error(t('Choose a published date field and a valid range of dates.'));
    const params = { ...(original ? {revision: original.revision} : {id}), connectionId: sourceID, database, collection, fields };
    // Keep numeric literals and sort order intact in all three requests. Only validation uses the test filters.
    const withPipeline = (values: object) => JSON.stringify(values).slice(0, -1) + ',"pipeline":' + pipeline + '}';
    const candidate = { ...params, id };
    const test = withPipeline({
      ...candidate, reportFields: reportFields.trim() ? lines(reportFields) : undefined,
      dateRange: range ? { field, startDate, endDate } : undefined
    }).slice(0, -1) + ',"filters":' + filterObject(filters) + '}';
    const response = await api('datasets/validate', 'POST', test);
    const validation: Validation = await response.json();
    if (!validation.valid) throw new Error(t('Report validation failed.'));
    const impact = await readImpact('{"dataset":' + withPipeline(candidate) + '}');
    setReview({ validation, impact, body: withPipeline(params) });
  }}>
    <label>{t("Dataset ID")}<input autoFocus required pattern="[a-zA-Z0-9_\-]{1,64}" maxLength={64} disabled={!!original} value={id} onChange={e => setID(e.target.value)} placeholder={t("e.g. daily_sales")} /></label>
    <div className="selectors">
      <label>{t("Connection")}<select required value={sourceID} onChange={e => {
        const selected = items.find(item => item.id === e.target.value)!;
        const db = Object.keys(selected.databases)[0] ?? '';
        setSource(selected.id); setDatabase(db); setCollection(selected.databases[db]?.[0] ?? '');
      }}>{!source && <option disabled value={sourceID}>{sourceID || t('Choose a connection')}</option>}{items.map(item => <option key={item.id}>{item.id}</option>)}</select></label>
      <label>{t("Database")}<select required value={database} onChange={e => {
        const db = e.target.value; setDatabase(db); setCollection(source?.databases[db]?.[0] ?? '');
      }}>{!databases.includes(database) && <option disabled value={database}>{database || t('Choose a database')}</option>}{databases.map(db => <option key={db}>{db}</option>)}</select></label>
      <label>{t("Collection")}<select required value={collection} onChange={e => setCollection(e.target.value)}>{!collections.includes(collection) && <option disabled value={collection}>{collection || t('Choose a collection')}</option>}{collections.map(coll => <option key={coll}>{coll}</option>)}</select></label>
    </div>
    <label>{t("Saved pipeline")}<textarea required rows={5} className="code-editor" value={pipeline} spellCheck={false} onChange={e => setPipeline(e.target.value)} /></label>
    <div className="field-heading"><h3>{t("Published schema")}</h3><button className="text-button" type="button" onClick={() => setRows([...rows, {key: nextKey.current++, name: '', type: 'TEXT'}])}><Icon name="plus" />{t("Add field")}</button></div>
    <p className="field-note">{t("Declare the output fields that reporting tokens can access.")}</p>
    {rows.map(row => <div className="schema-row" key={row.key}>
      <label>{t("Field name")}<input required value={row.name} spellCheck={false} onChange={e => changeField(row.key, {name: e.target.value})} /></label>
      <label>{t("Field type")}<select value={row.type} onChange={e => changeField(row.key, {type: e.target.value})}>{types.map(type => <option key={type}>{type}</option>)}</select></label>
      <button type="button" className="icon-button" aria-label={t('Remove field ') + (row.name || t('row'))} disabled={rows.length < 2} onClick={() => setRows(rows.filter(field => field.key !== row.key))}><Icon name="close" /></button>
    </div>)}
    <details className="test-report" open={!!(filters || field || startDate || endDate || reportFields)}>
      <summary>{t('Test report filters')}</summary>
      <div>
        <p>{t('Optional settings for validation only. Leave blank to check all fields without filters.')}</p>
        <label>{t('Report fields')}<textarea rows={2} placeholder={t('One field per line')} spellCheck={false} value={reportFields} onChange={e => setReportFields(e.target.value)} /></label>
        <label>{t('Equality filters')}<textarea rows={2} placeholder={'{"region":"West"}'} spellCheck={false} value={filters} onChange={e => setFilters(e.target.value)} /></label>
        <label>{t('Published date field')}<select value={field} disabled={!field && !dateFields.length} onChange={e => {
          setField(e.target.value);
          if (!e.target.value) { setStartDate(''); setEndDate(''); }
        }}>
          <option value="">{t('All dates')}</option>
          {field && !dateFields.some(row => row.name === field) && <option disabled value={field}>{field} · {t('Unavailable')}</option>}
          {dateFields.map(row => <option key={row.key} value={row.name}>{row.name}</option>)}
        </select></label>
        {!dateFields.length && <p>{t('Date ranges require a field of type YEAR_MONTH_DAY_SECOND.')}</p>}
        {field && <div className="report-dates">
          <label>{t('Start date')}<input type="date" value={startDate} onChange={e => setStartDate(e.target.value)} /></label>
          <label>{t('End date')}<input type="date" value={endDate} onChange={e => setEndDate(e.target.value)} /></label>
        </div>}
      </div>
    </details>
    {original && <p className="hint"><Icon name="lock" />{t("Republishing invalidates existing grants for this dataset. Review and rotate affected tokens.")}</p>}
  </ActionForm>;
}

function DatasetPreview({ source }: {source: Dataset}) {
  const [filters, setFilters] = useState('');
  const [result, setResult] = useState<Result | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function run() {
    setBusy(true); setError(''); setResult(null);
    try {
      const raw = filterObject(filters);
      const params = { connectionId: '@datasets', database: 'published', collection: source.id, fields: source.fields.map(field => field.name) };
      const body = JSON.stringify(params).slice(0, -1) + ',"filters":' + raw + '}';
      setResult(await (await api('preview', 'POST', body)).json());
    } catch (err) { setError(message(err)); }
    finally { setBusy(false); }
  }
  return <details className="dataset-preview"><summary>{t("Preview rows")}</summary><div className="dataset-preview-controls">
    <label>{t("Equality filters")}<textarea rows={2} spellCheck={false} disabled={busy} placeholder={'{}'} value={filters} onChange={e => { setFilters(e.target.value); setResult(null); setError(''); }} /></label>
    <Button type="button" variant="surface" color="gray" disabled={busy} onClick={run}><Icon name="play" />{busy ? t('Running…') : t('Run dataset preview')}</Button>
    {error && <Alert>{error}</Alert>}
    {result && <><p role="status" className="mode">{result.rows.length} preview {result.rows.length === 1 ? 'row' : 'rows'}</p>
      <div className="table-scroll" tabIndex={0} role="region" aria-label={t("Dataset preview")}><table><thead><tr>{result.fields.map(field => <th scope="col" key={field}>{field}</th>)}</tr></thead>
        <tbody>{result.rows.map((row, index) => <tr key={index}>{row.map((value, i) => <td key={i}>{value === null ? <em>null</em> : String(value)}</td>)}</tr>)}</tbody></table></div></>}
  </div></details>;
}

export function Datasets({ items, refreshKey, role }: { items: Connection[]; refreshKey: number; role: Role }) {
  const [changes, setChanges] = useState(0);
  const { list, error } = useList<Dataset>('datasets', refreshKey + changes);
  const [selected, setSelected] = useState('');
  const [editing, setEditing] = useState<Dataset | 'new' | null>(null);
  const [deleting, setDeleting] = useState<Dataset | null>(null);
  const [notice, setNotice] = useState('');
  const current = list?.find(item => item.id === selected) ?? list?.[0];
  if (role === 'viewer') return <><PageHeading title={t("Published datasets")} description={t("Open a saved dataset with your reporting token.")} />
    {error && <Alert>{error}</Alert>}<section className="panel">{!list ? <p className="loading">{t("Loading datasets…")}</p> : !list.length ?
      <Empty icon="layers" title={t("No datasets yet")}>{t("Published datasets will appear here.")}</Empty> : <ul className="viewer-datasets">{list.map(item =>
        <li key={item.id}><strong>{item.id}</strong><SavedLaunch id={item.id} /></li>)}</ul>}</section></>;
  return <>
    <PageHeading title={t("Managed datasets")} description={t("Publish a saved query and choose the fields available to reports.")}
      action={<Button disabled={!items.length} onClick={() => setEditing('new')}><Icon name="plus" />{t("Publish dataset")}</Button>} />
    {error && <Alert>{error}{t(" Use Refresh to retry.")}</Alert>}
    {notice && <p className="notice" role="status">{notice}</p>}
    {!list ? !error && <p className="loading" role="status">{t("Loading datasets…")}</p> : !current ? <section className="panel"><Empty icon="layers" title={t("No datasets yet")}>
      {items.length ? t('Publish a pipeline and its output schema to make it available for reporting.') : <><a href="#connections">{t("Add a connection")}</a>{t(" to choose a source collection.")}</>}</Empty></section> :
      <div className="inventory"><section className="panel"><div className="panel-header"><h2>{t("Published datasets")}</h2><span className="counter">{list.length}</span></div>
        <ul className="directory">{list.map(item => <li key={item.id}><button aria-pressed={item.id === current.id} onClick={() => setSelected(item.id)}><span className="icon-box"><Icon name="layers" /></span>
          <span className="directory-name"><strong>{item.id}</strong><small>{item.fields.length} {item.fields.length === 1 ? t('published field') : t('published fields')}</small></span><Icon name="right" /></button></li>)}</ul></section>
        <section className="panel detail"><div className="panel-header"><h2>{current.id}</h2></div><div className="detail-content dataset-detail">
          <div><h3>{t("Source collection")}</h3><code>{current.connectionId} / {current.database} / {current.collection}</code></div>
          <div><h3>{t("Published schema")}</h3><div className="table-scroll"><table><thead><tr><th scope="col">{t("Field")}</th><th scope="col">{t("Type")}</th></tr></thead>
            <tbody>{current.fields.map(field => <tr key={field.name}><td>{field.name}</td><td>{field.type}</td></tr>)}</tbody></table></div></div>
          <details key={current.id}><summary>{t("Saved pipeline")}</summary><pre className="pipeline-source">{current.pipelineText}</pre></details>
          <DatasetPreview key={current.id + ':' + current.revision} source={current} />
        </div><footer className="detail-actions">
          <SavedLaunch key={current.id + current.revision} id={current.id} />
          <Button variant="surface" color="gray" aria-label={t('Edit dataset ') + current.id} onClick={() => setEditing(current)}><Icon name="edit" />{t("Edit dataset")}</Button>
          {role === 'owner' && <button className="danger-link" aria-label={t('Delete dataset ') + current.id} onClick={() => setDeleting(current)}>{t("Delete dataset")}</button>}
        </footer></section></div>}
    {editing && <DatasetEditor items={items} original={editing === 'new' ? undefined : editing} close={() => setEditing(null)} saved={id => {
      setSelected(id); setEditing(null); setNotice(t('Published ') + id + '.'); setChanges(n => n + 1);
    }} />}
    {deleting && <DeleteReview kind="dataset" item={deleting} close={() => setDeleting(null)} deleted={() => {
      setNotice(t('Deleted ') + deleting.id + '.'); setDeleting(null); setChanges(n => n + 1);
    }} />}
  </>;
}
