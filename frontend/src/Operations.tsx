import { useEffect, useState } from 'react';
import { Badge as Status } from '@radix-ui/themes';
import { api, message } from './api';
import { InventoryTable } from './InventoryTable';
import { getLocale, t } from './locale';
import { ActionForm, Alert, Badge, Button, Empty, Icon, Modal, PageHeading } from './ui';

type AuditEvent = {
  time: string; actorId: string; action: string; resourceId: string; revision: string;
  outcome: 'success' | 'failure' | 'pending'; requestId: string;
};
type History = { events: AuditEvent[]; retentionDays: number };

const actions: Record<string, string> = {
  'user.create': 'Create member', 'user.bootstrap': 'Create primary owner', 'user.update': 'Update member',
  'user.reset_password': 'Reset password', 'user.password': 'Change password',
  'reporting.issue': 'Issue reporting token', 'reporting.rotate': 'Rotate reporting token',
  'reporting.expiry': 'Change token expiration', 'reporting.revoke': 'Revoke reporting token',
  'mcp.update': 'Change MCP access', 'mcp.issue': 'Issue MCP key', 'mcp.expiry': 'Change MCP key expiration',
  'mcp.revoke': 'Revoke MCP key', 'mcp.publish': 'Publish via MCP', 'mcp.draft': 'Save MCP draft',
  'draft.delete': 'Delete draft', 'dataset.create': 'Create dataset', 'dataset.update': 'Update dataset',
  'dataset.delete': 'Delete dataset', 'workspace.publish': 'Publish from workspace',
  'connection.create': 'Add connection', 'connection.update': 'Edit connection', 'connection.delete': 'Delete connection',
  'audit.retention': 'Change audit retention'
};
const actionName = (event: AuditEvent) => Object.hasOwn(actions, event.action) ? t(actions[event.action]) : event.action;
const outcomeName = (event: AuditEvent) => event.outcome === 'success' ? t('Completed') : event.outcome === 'failure' ? t('Failed') : t('Pending');
const actor = (event: AuditEvent) => event.actorId === 'operator' ? t('Operator') : event.actorId;
const localTime = (iso: string) => new Date(iso).toLocaleString(getLocale(), { dateStyle: 'medium', timeStyle: 'medium' });

// Readiness and audit history fail independently. Cancel superseded probes on refresh.
function useSnapshot<T>(path: string, refresh: number) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    setData(null); setError('');
    api(path, 'GET', undefined, controller.signal).then(result => result.json()).then(value => {
      if (!controller.signal.aborted) setData(value);
    }).catch(reason => {
      if (!controller.signal.aborted) setError(message(reason));
    });
    return () => controller.abort();
  }, [path, refresh]);
  return { data, error };
}

function CatalogStatus({ refreshKey }: { refreshKey: number }) {
  const [checks, setChecks] = useState(0);
  const { data, error } = useSnapshot<{ status: string }>('readiness', refreshKey + checks);
  const busy = !error && !data;
  const ready = data?.status === 'ready';
  return <section className="panel">
    <div className="operation-row">
      <div><h2>{t('Configuration catalog')} <span role="status"><Badge accent={ready}>
        {busy ? t('Checking…') : ready ? t('Catalog ready') : t('Unavailable')}
      </Badge></span></h2>
      <p>{t('Checks access to saved settings. To test a MongoDB source, open ')}<a href="#connections">{t('Connections')}</a>.</p></div>
      <Button variant="surface" color="gray" disabled={busy} onClick={() => setChecks(n => n + 1)}><Icon name="refresh" />{t('Check again')}</Button>
    </div>
    {error && <Alert>{error}</Alert>}
  </section>;
}

function EditRetention({ value, close, saved }: { value: number; close: () => void; saved: () => void }) {
  const [days, setDays] = useState(String(value));
  return <ActionForm title={t('Edit retention')} confirm={t('Save retention')} close={close} submit={async () => {
    await api('audit', 'PUT', JSON.stringify({ retentionDays: Number(days) }));
    saved();
  }}>
    <label>{t('Retention in days')}<input type="number" autoFocus min={1} max={365} step={1} required value={days} onChange={event => setDays(event.target.value)} /></label>
    <p className="field-note">{t('Choose 1 to 365 days for new events. Existing events keep their original expiration dates.')}</p>
  </ActionForm>;
}

function EventDetails({ event, close }: { event: AuditEvent; close: () => void }) {
  const revision = event.action === 'reporting.rotate' ? 'Replacement token ID' : 'Revision';
  return <Modal title={t('Event details')} close={close}>
    <dl className="form-fields event-details">
      <div><dt>{t('Action')}</dt><dd>{actionName(event)} · <code>{event.action}</code></dd></div>
      <div><dt>{t('Outcome')}</dt><dd>{outcomeName(event)}</dd></div>
      <div><dt>{t('Local time')}</dt><dd><time dateTime={event.time}>{localTime(event.time)}</time></dd></div>
      <div><dt>{t('Actor ID')}</dt><dd><code>{event.actorId}</code></dd></div>
      {event.resourceId && <div><dt>{t('Resource ID')}</dt><dd><code>{event.resourceId}</code></dd></div>}
      {event.revision && <div><dt>{t(revision)}</dt><dd><code>{event.revision}</code></dd></div>}
      <div><dt>{t('Request ID')}</dt><dd><code>{event.requestId}</code></dd></div>
    </dl>
  </Modal>;
}

function AuditLog({ events }: { events: AuditEvent[] }) {
  const [search, setSearch] = useState('');
  const [selected, setSelected] = useState<AuditEvent | null>(null);
  const query = search.trim().toLowerCase();
  const items = events.filter(event => [event.action, actionName(event), actor(event), event.actorId, event.resourceId,
    event.revision, event.requestId, outcomeName(event)].some(value => value.toLowerCase().includes(query)))
    .map(event => ({ ...event, id: event.requestId }));
  return <>
    <div className="operation-row">
      <div><h2>{t('Audit history')}</h2><p>{t('Up to 100 recent events, newest first.')}</p></div>
      {!!events.length && <div className="search"><Icon name="search" /><input type="search" aria-label={t('Search audit history')}
        placeholder={t('Search by action, status or ID…')} value={search} onChange={event => setSearch(event.target.value)} /></div>}
    </div>
    {items.length ? <InventoryTable label={t('Audit history')} items={items} columns={[
      { label: 'Action', render: event => <>{actionName(event)}{event.resourceId && <small><code>{event.resourceId}</code></small>}</> },
      { label: 'Actor ID', render: event => <code>{actor(event)}</code> },
      { label: 'Local time', render: event => <time dateTime={event.time}>{localTime(event.time)}</time> },
      { label: 'Outcome', render: event => <Status color={event.outcome === 'failure' ? 'red' : event.outcome === 'success' ? 'jade' : 'gray'}>{outcomeName(event)}</Status> }
    ]} actions={event => <button className="text-button" onClick={() => setSelected(event)}>{t('Details')}</button>} /> :
      <Empty icon="history" title={events.length ? t('No matching events') : t('No audit events yet')}>
        {events.length ? t('Try another action, status or ID.') : t('Changes to access, connections and datasets will appear here.')}
      </Empty>}
    {selected && <EventDetails event={selected} close={() => setSelected(null)} />}
  </>;
}

export function Operations({ refreshKey }: { refreshKey: number }) {
  const [revision, setRevision] = useState(0);
  const [editing, setEditing] = useState(false);
  const { data, error } = useSnapshot<History>('audit', refreshKey + revision);
  return <div className="operations">
    <PageHeading title={t('Operations')} description={t('Check the gateway and review changes to your workspace.')} />
    <CatalogStatus refreshKey={refreshKey} />
    {error ? <Alert>{error}{t(' Use Refresh to retry.')}</Alert> : !data ? <p className="loading" role="status">{t('Loading audit history…')}</p> : <>
      <section className="panel operation-row">
        <div><h2>{t('Audit retention')} <Badge>{data.retentionDays} {data.retentionDays === 1 ? t('day') : t('days')}</Badge></h2>
          <p>{t('Each new event expires after this period.')}</p></div>
        <Button variant="surface" color="gray" onClick={() => setEditing(true)}><Icon name="edit" />{t('Edit retention')}</Button>
      </section>
      <section className="panel audit-log"><AuditLog events={data.events} /></section>
      {editing && <EditRetention value={data.retentionDays} close={() => setEditing(false)} saved={() => {
        setEditing(false); setRevision(n => n + 1);
      }} />}
    </>}
  </div>;
}
