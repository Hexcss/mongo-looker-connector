import { useEffect, useState } from 'react';
import { api, message } from './api';
import { t } from './locale';
import { ActionForm, Alert, Icon } from './ui';

const datasetStatus = {
  republish: 'Will be republished', delete: 'Will be deleted', unavailable: 'Will become unavailable',
  restored: 'Will be restored', stale: 'Needs review', new: 'New'
};
const accessStatus = {
  invalidated: 'Will lose access', stale: 'Already stale', restored: 'Will regain access', raw: 'Direct access'
};

export type Impact = {
  datasets: { id: string; status: keyof typeof datasetStatus; sources: string[] }[];
  fields: { name: string; before?: string; after?: string }[];
  grants: { kind: 'reporting' | 'mcp'; tokenId?: string; label: string; target: string; status: keyof typeof accessStatus; partial: boolean; rawAccess?: boolean }[];
  redacted: boolean;
};

export async function readImpact(body: string, signal?: AbortSignal): Promise<Impact> {
  const response = await api('impact', 'POST', body, signal);
  const impact: Impact = await response.json();
  if (!Array.isArray(impact.datasets) || !Array.isArray(impact.fields) || !Array.isArray(impact.grants)) {
    throw new Error(t('Could not load the change preview. Try again.'));
  }
  return impact;
}

export function ChangeImpact({ impact }: { impact: Impact }) {
  const { datasets, fields, grants, redacted } = impact;
  return <section className="change-impact">
    <h3>{t('Change impact')}</h3>
    <p>{t('This preview covers dependencies known to the gateway. Looker Studio reports are not listed individually.')}</p>
    {datasets.length > 0 && <ul>{datasets.map(item =>
      <li key={item.id}><strong>{item.id}</strong><span>{t(datasetStatus[item.status])}</span>
        <small>{item.sources.join(' · ')}</small></li>)}</ul>}
    {fields.length > 0 && <>
      <h3>{t('Schema changes')}</h3>
      <ul>{fields.map(field => <li key={field.name}><code>{field.name}</code>
        <span>{field.before || t('New')} → {field.after || t('Removed')}</span></li>)}</ul>
    </>}
    <h3>{t('Access changes')}</h3>
    {redacted ? <p>{t('Only owners can see affected grants. Ask an owner to review access before publishing.')}</p> :
      !grants.length ? <p>{t('No affected grants found.')}</p> : <>
        {grants.some(grant => grant.status === 'invalidated') && <p className="warning">{t('Reports and agents using these grants may stop working. Coordinate the change with their owners.')}</p>}
        <ul>{grants.map((grant, index) => <li key={index}>
          <strong>{grant.label}</strong>{grant.tokenId && <code title={grant.tokenId}>{grant.tokenId.slice(0, 8)}</code>}
          <span>{t(accessStatus[grant.status])}</span>
          <small>{grant.kind === 'mcp' ? 'MCP' : t('Reporting')} · {grant.target}{grant.partial && ' · ' + t('Partial access')}</small>
        </li>)}</ul>
        {grants.some(grant => grant.rawAccess || grant.status === 'raw') && <p>{t('Direct collection access includes fields excluded from datasets.')}</p>}
      </>}
  </section>;
}

export function DeleteReview({ kind, item: { id, revision }, close, deleted }: {
  kind: 'dataset' | 'connection'; item: { id: string; revision: string }; close: () => void; deleted: () => void;
}) {
  const title = kind === 'dataset' ? t('Delete dataset') : t('Delete connection');
  const [impact, setImpact] = useState<Impact | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    const body = JSON.stringify({ [kind]: { id, revision }, delete: true });
    readImpact(body, controller.signal).then(result => {
      if (!controller.signal.aborted) setImpact(result);
    }).catch(err => {
      if (!controller.signal.aborted) setError(message(err));
    });
    return () => controller.abort();
  }, [kind, id, revision]);
  return <ActionForm title={title} confirm={title} close={close} danger disabled={!impact} submit={async () => {
    await api(kind + 's/' + encodeURIComponent(id), 'DELETE', JSON.stringify({ revision }));
    deleted();
  }}>
    <p>{t('Delete ')}<strong>{id}</strong>{kind === 'dataset' ? t('? Reports using this dataset will lose access.') :
      t('? Reports using this connection will lose access to its collections.')}</p>
    {error ? <Alert>{error}</Alert> : impact ? <ChangeImpact impact={impact} /> :
      <p className="hint" role="status"><Icon name="refresh" />{t('Checking dependencies…')}</p>}
  </ActionForm>;
}
