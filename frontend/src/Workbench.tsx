import { Kbd } from '@radix-ui/themes';
import { t } from './locale';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { api, message, useList } from './api';
import type { Connection, DatasetField, Result } from './api';
import { Button, ActionForm, Alert, Empty, Icon } from './ui';

type Sample = { fields: DatasetField[]; rows: Result['rows']; filterableFields?: string[] };
type Source = { connectionId: string; database: string; collection: string };
type Launch = { datasetId: string; url: string };
type Plan = { documentsExamined: number | null; keysExamined: number | null; indexesUsed: string[] | null; rowLimit: number };

function pipelineBody(source: Source, pipeline: string, id?: string) {
  let stages: unknown;
  try { stages = JSON.parse(pipeline); } catch { /* Report the input format below. */ }
  if (!Array.isArray(stages)) throw new Error(t('Enter a JSON array of stages. Start with [] for all documents.'));
  // Leave numeric literals, compound key order and duplicate keys untouched for gateway validation.
  return JSON.stringify({ ...source, id }).slice(0, -1) + ',"pipeline":' + pipeline + '}';
}

async function openLooker(request: () => Promise<Response>, saved: (result: Launch) => void) {
  const tab = window.open('about:blank', '_blank');
  if (tab) tab.opener = null;
  try {
    const launch: Launch = await (await request()).json();
    const url = new URL(launch.url);
    if (!['https://lookerstudio.google.com', 'https://datastudio.google.com'].includes(url.origin) || url.username || url.password) {
      throw new Error(t('The gateway returned an invalid Looker Studio link.'));
    }
    saved(launch);
    if (tab && !tab.closed) tab.location.replace(url.href);
  } catch (reason) { tab?.close(); throw reason; }
}

export function SavedLaunch({ id }: { id: string }) {
  const [launch, setLaunch] = useState<Launch | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  return <>{launch ? <Button asChild variant="surface" color="gray"><a href={launch.url} target="_blank" rel="noopener noreferrer">{t("Open in Looker Studio ")}<Icon name="arrow" /></a></Button> :
    <Button variant="surface" color="gray" disabled={busy} onClick={async () => {
      setBusy(true); setError('');
      try { await openLooker(() => api('workspace/looker/' + encodeURIComponent(id)), setLaunch); }
      catch (err) { setError(message(err)); }
      finally { setBusy(false); }
    }}>{t("Open in Looker Studio ")}<Icon name="arrow" /></Button>}
    {error && <Alert>{error}</Alert>}</>;
}

const operations = [
  { op: '$match', title: 'Filter documents', hint: 'Keep documents where a field equals a value.' },
  { op: '$sort', title: 'Sort documents', hint: 'Order documents by a field.' },
  { op: '$project', title: 'Select a field', hint: 'Keep a field in the output, along with the document ID.' },
  { op: '$group', title: 'Group and count', hint: 'Count the documents for each distinct field value.' },
  { op: '$limit', title: 'Limit rows', hint: 'Keep the first rows at this point in the pipeline.' },
  { op: '$lookup', title: 'Join collections', hint: 'Match equal field values in an authorized collection.' }
];
function JoinFields({ source, databases }: { source: Source; databases: Record<string, string[]> }) {
  const [db, setDB] = useState(source.database);
  const collections = databases[db] ?? [];
  const [selection, setSelection] = useState('');
  const target = collections.includes(selection) ? selection : collections.find(c => db !== source.database || c !== source.collection) ?? collections[0];
  const [suggestions, setSuggestions] = useState<DatasetField[]>([]);
  const [error, setError] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    setSuggestions([]); setError('');
    if (!target) return;
    api('workspace/preview', 'POST', pipelineBody({ ...source, database: db, collection: target }, '[{"$limit":1}]'), controller.signal)
      .then(r => r.json()).then((result: Sample) => { if (!controller.signal.aborted) setSuggestions(result.fields); })
      .catch(reason => { if (!controller.signal.aborted) setError(message(reason)); });
    return () => controller.abort();
  }, [source.connectionId, db, target]);
  return <>
    <label>{t("Join database")}<select name="foreignDatabase" value={db} onChange={e => { setDB(e.target.value); setSelection(''); }}>
      {Object.keys(databases).map(name => <option key={name}>{name}</option>)}
    </select></label>
    <label>{t("Join collection")}<select name="from" value={target} onChange={e => setSelection(e.target.value)}>
      {collections.map(c => <option key={c}>{c}</option>)}
    </select></label>
    <label>{t("Foreign field")}<input name="foreignField" key={target} required list="join-fields" defaultValue="_id" />
      <datalist id="join-fields">{suggestions.map(f => <option key={f.name} value={f.name} />)}</datalist></label>
    {error && <p className="stage-hint" role="status">{t("Field suggestions unavailable. ")}{error}{t(" You can enter a field name.")}</p>}
    <label>{t("Output field")}<input name="as" key={db + ':' + target} required defaultValue={(target || '').replace(/[^a-zA-Z0-9_]/g, '_') + '_match'} /></label>
    <label className="join-unwind"><input name="unwind" type="checkbox" defaultChecked />{t("One row per match")}</label>
    <p className="stage-hint">{t("Adds an ")}<code>$unwind</code>{t(" stage and skips unmatched rows. Clear to keep matches in an array.")}</p>
  </>;
}

function ExecutionPlan({ value }: { value: Plan }) {
  return <section className="execution-plan" aria-label={t("Execution plan")}>
    <h3>{t("Execution plan")}</h3>
    <p>{t("Measured with a ")}{value.rowLimit}{t("-row output limit.")}</p>
    <dl>
      <div><dt>{t("Documents scanned")}</dt><dd>{value.documentsExamined?.toLocaleString(document.documentElement.lang) ?? t('Unavailable')}</dd></div>
      <div><dt>{t("Index entries scanned")}</dt><dd>{value.keysExamined?.toLocaleString(document.documentElement.lang) ?? t('Unavailable')}</dd></div>
      <div><dt>{t("Indexes used")}</dt><dd>{value.indexesUsed === null ? t('Unavailable') : value.indexesUsed.length === 0 ? t('None') :
        <ul>{value.indexesUsed.map(index => <li key={index}><code>{index}</code></li>)}</ul>}</dd></div>
    </dl>
  </section>;
}

function StageBuilder({ source, databases, sample, append }: {
  source: Source; databases: Record<string, string[]>; sample: Sample | null; append: (...stages: string[]) => void;
}) {
  const [operation, choose] = useState('$match');
  const [field, setField] = useState<string | null>(null);
  const [value, setValue] = useState('');
  const [direction, setDirection] = useState('-1');
  const [comparison, setComparison] = useState('$eq');
  const [error, setError] = useState('');
  const names = sample?.fields.map(item => item.name) ?? [];
  const candidates = operation === '$match' ? sample?.filterableFields ?? [] : names;
  const name = field ?? candidates.find(item => item !== '_id') ?? candidates[0] ?? names[0] ?? '';
  const index = names.indexOf(name);
  const example = sample?.rows.find(row => row[index] != null)?.[index];
  const exampleText = example == null ? '' : String(example);
  const kind = sample?.fields[index]?.type;
  // A displayed TEXT value can represent an ObjectId, Decimal128 or mixed data.
  // Only the server can determine whether a JSON comparison preserves its type.
  const blocked = operation === '$match' && !(kind && ['TEXT', 'BOOLEAN', 'NUMBER'].includes(kind) && candidates.includes(name));
  const hint = !sample ? t('Run preview before adding a filter.') :
    t('Choose a field with a consistent text, number or boolean type. BSON dates and ObjectIds cannot be compared as text.');
  const comparisons = kind === 'NUMBER' ? ['$eq', '$ne', '$gt', '$gte', '$lt', '$lte'] : ['$eq', '$ne'];
  const predicate = comparisons.includes(comparison) ? comparison : '$eq';
  const labels: Record<string, string> = { $eq: 'Equals', $ne: 'Does not equal', $gt: 'Greater than', $gte: 'At least', $lt: 'Less than', $lte: 'At most' };
  const active = operations.find(item => item.op === operation)!;
  function insert(event: FormEvent<HTMLFormElement>) {
    event.preventDefault(); setError('');
    if (blocked) return;
    try {
      if (operation === '$lookup') {
        const form = new FormData(event.currentTarget);
        const from = String(form.get('from'));
        const database = String(form.get('foreignDatabase'));
        const foreignField = String(form.get('foreignField')).trim();
        const alias = String(form.get('as')).trim();
        const paths = [name, foreignField, alias];
        if (!databases[database]?.includes(from) || paths.some(path => !path || /[\\\0]/.test(path) ||
          path.split('.').some(part => !part || part.startsWith('$') || part.trim() !== part))) {
          throw new Error(t('Choose an available collection and use dotted field names without empty or dollar-prefixed segments.'));
        }
        const lookup = JSON.stringify({ $lookup: { from: database === source.database ? from : { db: database, coll: from }, localField: name, foreignField, as: alias } }, null, 2);
        const stages = [lookup];
        if (form.has('unwind')) stages.push(JSON.stringify({ $unwind: '$' + alias }));
        append(...stages);
        return;
      }
      const key = JSON.stringify(name);
      let operand: string;
      if (operation === '$limit') operand = value || '10';
      else if (operation === '$sort') operand = '{ ' + key + ': ' + direction + ' }';
      else if (operation === '$project') operand = '{ ' + key + ': 1 }';
      else if (operation === '$group') operand = '{ "_id": ' + JSON.stringify('$' + name) + ', "count": { "$sum": 1 } }';
      else {
        let literal = value || exampleText;
        if (kind === 'NUMBER') {
          if (!/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(literal)) throw new Error(t('Enter a JSON number for this numeric field.'));
        } else if (kind === 'BOOLEAN') {
          if (!['true', 'false'].includes(literal)) throw new Error(t('Enter true or false for this field.'));
        } else literal = JSON.stringify(literal);
        operand = '{ ' + key + ': ' + (predicate === '$eq' ? literal : '{ ' + JSON.stringify(predicate) + ': ' + literal + ' }') + ' }';
      }
      append('{ ' + JSON.stringify(operation) + ': ' + operand + ' }');
    } catch (err) { setError(message(err)); }
  }
  return <form className="stage-builder" onSubmit={insert} id="stage-builder" aria-label={t("Stage builder")}>
    <label>{t("Operation")}<select value={operation} onChange={e => { choose(e.target.value); setValue(''); setError(''); }}>{operations.map(item =>
      <option key={item.op} value={item.op}>{t(item.title)} · {item.op}</option>)}</select></label>
    <p className="stage-hint" role="status">{blocked ? hint : t(active.hint)}</p>
    {operation !== '$limit' && <label>{operation === '$lookup' ? t('Local field') : t('Field')}<input list="workspace-fields" required value={name} placeholder={t("Field name")} onChange={e => { setField(e.target.value); setValue(''); }} />
      <datalist id="workspace-fields">{candidates.map(item => <option key={item} value={item} />)}</datalist></label>}
    {operation === '$lookup' && <JoinFields source={source} databases={databases} />}
    {operation === '$match' && !blocked && <>
      <label className="comparison">{t('Comparison')}<select value={predicate} onChange={e => setComparison(e.target.value)}>
        {comparisons.map(op => <option key={op} value={op}>{t(labels[op])}</option>)}</select></label>
      <label>{t('Value')}<input value={value} placeholder={exampleText || t('Value')} required={example == null} onChange={e => setValue(e.target.value)} /></label>
    </>}
    {operation === '$sort' && <label>{t("Order")}<select value={direction} onChange={e => setDirection(e.target.value)}>
      <option value="-1">{t("Descending")}</option><option value="1">{t("Ascending")}</option></select></label>}
    {operation === '$limit' && <label>{t("Rows")}<input type="number" min="1" step="1" value={value} placeholder="10" onChange={e => setValue(e.target.value)} /></label>}
    <Button variant="surface" color="gray" className="add-stage" disabled={blocked}><Icon name="plus" />{t("Add stage")}</Button>
    {error && <Alert>{error}</Alert>}
  </form>;
}

type Draft = Source & { id: string; name: string; pipelineText?: string; creatorId?: string; expiresAt?: string };
type WorkspaceProps = { items: Connection[]; initialID: string | null; owner: boolean };

function DiscardDraft({ id, discarded }: { id: string; discarded: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function discard() {
    if (!window.confirm(t('Discard this saved draft?'))) return;
    setBusy(true);
    setError('');
    try { await api('workspace/drafts/' + encodeURIComponent(id), 'DELETE', '{}'); discarded(); }
    catch (e) { setError(message(e)); }
    finally { setBusy(false); }
  }
  return <><button className="danger-link" disabled={busy} onClick={discard}>{t('Discard draft')}</button>
    {error && <Alert>{error}</Alert>}</>;
}

function DraftList() {
  const [revision, setRevision] = useState(0);
  const { list, error } = useList<Draft>('workspace/drafts', revision, 'drafts');
  if (error) return <Alert>{error}</Alert>;
  if (!list) return <p role="status">{t('Loading…')}</p>;
  if (!list.length) return <p>{t('No agent drafts to review.')}</p>;
  return <div className="table-scroll"><table className="token-table">
    <thead><tr>{['Draft', 'Created by key', 'Expiration', 'Actions'].map(label => <th scope="col" key={label}>{t(label)}</th>)}</tr></thead>
    <tbody>{list.map(d => <tr key={d.id}>
      <td><a href={'#workspace?draft=' + encodeURIComponent(d.id)}>{d.name}</a><small>{d.database}.{d.collection}</small></td>
      <td>{d.creatorId ?? t('Unavailable')}</td><td>{d.expiresAt
        ? <time dateTime={d.expiresAt}>{new Date(d.expiresAt).toLocaleString(document.documentElement.lang)}</time>
        : t('No expiration')}</td>
      <td><DiscardDraft id={d.id} discarded={() => setRevision(n => n + 1)} /></td>
    </tr>)}</tbody>
  </table></div>;
}

export function Workbench({ draftID, ...props }: WorkspaceProps & { draftID: string | null }) {
  const [draft, setDraft] = useState<Draft | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    if (!draftID) return;
    if (!/^[a-f0-9]{64}$/.test(draftID)) { setError(t('Invalid draft ID.')); return; }
    const controller = new AbortController();
    api('workspace/drafts/' + draftID, 'GET', undefined, controller.signal).then(r => r.json()).then((value: Draft) => {
      if (!controller.signal.aborted) setDraft(value);
    }).catch(e => { if (!controller.signal.aborted) setError(message(e)); });
    return () => controller.abort();
  }, [draftID]);
  if (error) return <Alert>{error} <a href="#workspace">{t('Pipeline workspace')}</a></Alert>;
  if (draftID && !draft) return <p role="status">{t('Loading…')}</p>;
  if (draft && !props.items.some(c => c.id === draft.connectionId && c.databases[draft.database]?.includes(draft.collection))) {
    return <Alert>{t('The source for this draft is no longer available.')}</Alert>;
  }
  return <WorkspaceEditor key={draft?.id ?? ''} {...props} draft={draft} />;
}

function WorkspaceEditor({ items, initialID, owner, draft }: WorkspaceProps & { draft: Draft | null }) {
  const [id, setID] = useState(draft?.connectionId ?? initialID ?? '');
  const [db, setDB] = useState(draft?.database ?? '');
  const [coll, setColl] = useState(draft?.collection ?? '');
  const [showDrafts, setShowDrafts] = useState(false);
  const connection = items.find(item => item.id === id) ?? items[0];
  const databases = Object.keys(connection?.databases ?? {});
  const database = databases.includes(db) ? db : databases[0];
  const collections = connection?.databases[database] ?? [];
  const collection = collections.includes(coll) ? coll : collections[0];
  const [pipeline, setPipeline] = useState(draft?.pipelineText ?? '[\n]');
  return <>
    <div className="work-heading">
      <h1 id="page-title" tabIndex={-1}>{t("Pipeline workspace")}</h1>
      {!draft && <Button color="gray" variant="surface" aria-label={t('Recent agent drafts')} title={t('Recent agent drafts')} aria-expanded={showDrafts} aria-controls="draft-list" onClick={() => setShowDrafts(!showDrafts)}>
        <Icon name="history" /><span>{t('Recent agent drafts')}</span><Icon name="down" />
      </Button>}
    </div>
    {draft && <section className="panel draft-review"><h2>{t('Review agent draft')} · {draft.name}</h2>
      <p>{t('Review the stages and preview the results before publishing this query.')}</p>
      <DiscardDraft id={draft.id} discarded={() => { location.hash = 'workspace'; }} /></section>}
    {!draft && <section id="draft-list" className="panel draft-review" hidden={!showDrafts} aria-label={t('Recent agent drafts')}>
      {showDrafts && <DraftList />}
    </section>}
    {!connection ? <section className="panel"><Empty icon="database" title={t("No connections yet")}>{owner ? <><a href="#connections">{t("Open Connections")}</a>{t(" to add a source.")}</> : t('Ask a workspace owner to add a source.')}</Empty></section> :
    <><section className="source-bar" aria-label={t("Data source")}>
      <label>{t("Connection")}<span><Icon name="cable" />
        <select value={connection.id} onChange={e => { setID(e.target.value); setDB(''); setColl(''); }}>
          {items.map(item => <option key={item.id}>{item.id}</option>)}
        </select><Icon name="down" /></span>
      </label>
      <label>{t("Database")}<span><Icon name="database" />
        <select value={database ?? ''} onChange={e => { setDB(e.target.value); setColl(''); }}>
          {databases.map(name => <option key={name}>{name}</option>)}
        </select><Icon name="down" /></span>
      </label>
      <label>{t("Collection")}<span><Icon name="layers" />
        <select value={collection ?? ''} onChange={e => setColl(e.target.value)}>
          {collections.map(name => <option key={name}>{name}</option>)}
        </select><Icon name="down" /></span>
      </label>
    </section>{collection ? <Pipeline key={JSON.stringify([connection.id, connection.revision, database, collection, collections])} source={{ connectionId: connection.id, database, collection }} databases={connection.databases} pipeline={pipeline} edit={setPipeline} owner={owner} /> :
      <section className="panel"><Empty icon="folder" title={t("No collection selected")}>{t("Choose a connection with an available collection.")}</Empty></section>}</>}
  </>;
}

function Pipeline({ source, databases, pipeline, edit, owner }: { source: Source; databases: Record<string, string[]>; pipeline: string; edit: (value: string) => void; owner: boolean }) {
  const [sample, setSample] = useState<Sample | null>(null);
  const [preview, setPreview] = useState<{ text: string; result: Sample } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [view, setView] = useState<'rows' | 'fields'>('rows');
  const [publish, setPublish] = useState(false);
  const [id, setID] = useState('');
  const [launch, setLaunch] = useState<Launch | null>(null);
  const [plan, setPlan] = useState<Plan | null>(null);
  const [planError, setPlanError] = useState('');
  const [explaining, setExplaining] = useState(false);
  const explainRequest = useRef<AbortController | null>(null);
  const [sampling, setSampling] = useState(true);
  const [sampleError, setSampleError] = useState('');
  const request = useRef<AbortController | null>(null);
  const editor = useRef<HTMLTextAreaElement>(null);
  const syntax = useRef<HTMLPreElement>(null);
  const gutter = useRef<HTMLPreElement>(null);
  const [builder, setBuilder] = useState(() => !matchMedia('(max-width: 1000px)').matches);
  const numbers = useMemo(() => pipeline.split('\n').map((_, i) => i + 1).join('\n'), [pipeline]);
  const highlighted = useMemo(() => pipeline.split(/("(?:\\.|[^"\\])*"|-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b|\b(?:true|false|null)\b)/g).map((token, i) => {
    if (i % 2 === 0) return token;
    const kind = token.startsWith('"$') ? 'operator' : token.startsWith('"') ? 'string' : 'literal';
    return <span className={'syntax-' + kind} key={i}>{token}</span>;
  }), [pipeline]);
  // Parent remounts this editor whenever its namespace changes.
  useEffect(() => {
    const controller = new AbortController();
    api('workspace/preview', 'POST', pipelineBody(source, '[]'), controller.signal).then(r => r.json()).then((data: Sample) => {
      if (!controller.signal.aborted) setSample(data);
    }).catch(err => { if (!controller.signal.aborted) setSampleError(message(err)); })
      .finally(() => { if (!controller.signal.aborted) setSampling(false); });
    return () => { controller.abort(); request.current?.abort(); explainRequest.current?.abort(); };
  }, [source.connectionId, source.database, source.collection]);
  const empty = /^\s*\[\s*\]\s*$/.test(pipeline);
  const result = error ? null : preview?.text === pipeline ? preview.result : empty ? sample : null;
  const stageCount = (() => { try { const stages = JSON.parse(pipeline); return Array.isArray(stages) ? stages.length : null; } catch { return null; } })();
  function change(text: string) {
    request.current?.abort(); setBusy(false); setError(''); setPreview(null); setLaunch(null);
    explainRequest.current?.abort(); setExplaining(false); setPlan(null); setPlanError(''); edit(text);
  }
  async function run() {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller; setError(''); setBusy(true);
    try {
      const response = await api('workspace/preview', 'POST', pipelineBody(source, pipeline), controller.signal);
      const data: Sample = await response.json();
      if (!controller.signal.aborted) { setPreview({ text: pipeline, result: data }); if (empty) { setSample(data); setSampleError(''); } }
    } catch (err) { if (!controller.signal.aborted) setError(message(err)); }
    finally { if (!controller.signal.aborted) setBusy(false); }
  }
  async function explain() {
    explainRequest.current?.abort();
    const controller = new AbortController();
    explainRequest.current = controller; setExplaining(true); setPlanError(''); setPlan(null);
    try {
      const response = await api('workspace/explain', 'POST', pipelineBody(source, pipeline), controller.signal);
      const data: Plan = await response.json();
      if (!controller.signal.aborted) setPlan(data);
    } catch (err) { if (!controller.signal.aborted) setPlanError(message(err)); }
    finally { if (!controller.signal.aborted) setExplaining(false); }
  }
  function add(...stages: string[]) {
    pipelineBody(source, pipeline);
    const prefix = pipeline.trim().slice(0, -1).trimEnd();
    change(prefix + (stageCount ? ',' : '') + '\n  ' + stages.join(',\n').replaceAll('\n', '\n  ') + '\n]');
    editor.current?.focus();
  }
  return <>
    <section className="work-panel panel" data-builder={builder}>
      <header className="work-panel-title">
        <h2><Icon name="braces" />{t("Aggregation pipeline")}</h2>
        <span className="mode"><Icon name="lock" />{t("Read-only access")}</span>
        <button className="toggle-builder" aria-expanded={builder} aria-controls="stage-builder" onClick={() => setBuilder(!builder)}>
          <Icon name="sliders" />{t('Stage builder')}<Icon name="down" />
        </button>
      </header>
      <div className="editor-column">
        <div className="code-surface">
          <pre className="line-numbers" ref={gutter} aria-hidden="true">{numbers}</pre>
          <div className="code-layer">
            <pre className="syntax-view" aria-hidden="true" ref={syntax}>{highlighted}{'\n'}</pre>
            <textarea ref={editor} aria-label={t("Aggregation pipeline")} className="pipeline-input" value={pipeline} spellCheck={false} autoCapitalize="off" autoComplete="off" onChange={e => change(e.target.value)}
              onScroll={e => {
                if (syntax.current) { syntax.current.scrollTop = e.currentTarget.scrollTop; syntax.current.scrollLeft = e.currentTarget.scrollLeft; }
                if (gutter.current) gutter.current.scrollTop = e.currentTarget.scrollTop;
              }}
              onKeyDown={e => { if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') { e.preventDefault(); void run(); } }} />
          </div>
        </div>
        <div className="run-toolbar">
          <Button disabled={busy} onClick={run}><Icon name="play" />{busy ? t('Running…') : t('Run preview')}</Button>
          <Button variant="surface" color="gray" disabled={explaining} onClick={explain}><Icon name="tree" />{explaining ? t('Explaining…') : t('Explain')}</Button>
          <Kbd size="1">{/Mac/.test(navigator.platform) ? '⌘' : 'Ctrl'} + Enter</Kbd>
          <span className="editor-status">{stageCount === null ? t('Editing JSON') : stageCount + (stageCount === 1 ? t(' stage') : t(' stages'))}</span>
        </div>
        <span role="status" className="sr-only">{explaining ? t('Running Explain.') : plan ? t('Execution plan ready.') : ''}</span>
        {planError && <Alert>{planError}</Alert>}
        {plan && <ExecutionPlan value={plan} />}
        {error && <Alert>{error}</Alert>}
      </div>
      <StageBuilder source={source} databases={databases} sample={result} append={add} />
    </section>
    <section className="panel output" aria-busy={busy || sampling}>
      <div className="output-toolbar">
        <h2 className="sr-only">{t("Output preview")}</h2>
        <div className="view-switch" role="group" aria-label={t("Preview view")}>{(['rows', 'fields'] as const).map(tab =>
          <button key={tab} aria-pressed={tab === view} onClick={() => setView(tab)}>
            <Icon name={tab === 'rows' ? 'grid' : 'rows'} />{tab === 'rows' ? t('Rows') : t('Fields')}
          </button>)}
        </div>
        {result && <span className="sample-count" role="status">{result.rows.length} {result.rows.length === 1 ? t('row') : t('rows')} · {result.fields.length} {result.fields.length === 1 ? t('field') : t('fields')}</span>}
        {launch ? <Button asChild variant="surface" color="gray"><a target="_blank" rel="noopener noreferrer" href={launch.url}>{t("Open in Looker Studio ")}<Icon name="arrow" /></a></Button> :
          <Button variant="surface" color="gray" className="launch-button" disabled={!result?.fields.length || busy} onClick={() => setPublish(true)}>{t("Open in Looker Studio ")}<Icon name="arrow" /></Button>}</div>
      {launch && <div role="status" className="saved-notice"><p>{t("Saved as ")}<strong>{launch.datasetId}</strong>.</p><p>{owner ? <>{t("In ")}<a href="#tokens">{t("Access tokens")}</a>{t(", issue a key that covers this dataset’s fields and any others you report on through this gateway.")}</> : t('Ask an owner for a key that covers this dataset’s fields and your other datasets on this gateway.')}{t(" Reauthorizing replaces the gateway’s saved key. Reopen the Looker Studio link afterward.")}</p></div>}
      {!result ? <div className="result-note" role="status">{busy || sampling && empty ? t('Loading preview…') : empty && sampleError ? sampleError + t(' Use Run preview to retry.') : t('Run preview to see the rows and fields for this pipeline.')}</div> :
        view === 'fields' ? <div className="table-scroll" role="region" aria-label={t("Preview fields")} tabIndex={0}><table><thead><tr><th>{t("Field")}</th><th>{t("Looker Studio type")}</th></tr></thead>
          <tbody>{result.fields.map(field => <tr key={field.name}><td>{field.name}</td><td>{field.type}</td></tr>)}</tbody></table>{!result.fields.length && <p className="result-note">{t("No fields returned.")}</p>}</div> :
        result.rows.length ? <div className="table-scroll" role="region" aria-label={t("Preview results")} tabIndex={0}><table><thead><tr>{result.fields.map(field =>
          <th scope="col" key={field.name} data-type={field.type}>{field.name}<span className="col-type">{field.type}</span></th>)}</tr></thead><tbody>{result.rows.map((row, i) => <tr key={i}>
            {row.map((cell, j) => <td key={j} data-type={result.fields[j]?.type}>{cell === null ? <em>null</em> : String(cell)}</td>)}</tr>)}</tbody></table></div> : <p className="result-note">{t("No rows returned. Try adjusting the filter.")}</p>}
    </section>
    {publish && <ActionForm title={t("Open in Looker Studio")} confirm={t("Save and open")} close={() => setPublish(false)} submit={async () => {
      await openLooker(() => api('workspace/open', 'POST', pipelineBody(source, pipeline, id)), published => { setLaunch(published); setPublish(false); });
    }}><p>{t("Save this pipeline and its output fields as a reusable dataset.")}</p>
      <label>{t("Dataset ID")}<input autoFocus required pattern="[a-zA-Z0-9_\-]{1,64}" maxLength={64} value={id} placeholder={t("e.g. orders_by_region")} onChange={e => setID(e.target.value)} /></label>
      <p className="hint"><Icon name="key" />{t("Looker Studio needs a reporting token with a grant for this dataset. ")}{owner ? t('Create one in Access tokens after saving.') : t('Ask a workspace owner for access after saving.')}</p>
    </ActionForm>}
  </>;
}
