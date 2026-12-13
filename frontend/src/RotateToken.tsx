import { useState } from 'react';
import { api, useList, type Connection, type Dataset, type Grant, type Token } from './api';
import { defaultExpiry, Expiration, ExpiryTime, futureExpiry } from './Expiration';
import { t } from './locale';
import { ActionForm, Alert, Modal } from './ui';

type RotationProps = { token: Token; items: Connection[]; issued: (secret: string) => void; close: () => void };
function target(grant: Grant) {
  return 'datasetId' in grant ? grant.datasetId : [grant.connectionId, grant.database, grant.collection].join(' / ');
}
function sameTarget(a: Grant, b: Grant) {
  return 'datasetId' in a ? 'datasetId' in b && a.datasetId === b.datasetId :
    'connectionId' in b && a.connectionId === b.connectionId && a.database === b.database && a.collection === b.collection;
}

export function RotateToken(props: RotationProps) {
  return props.token.staleGrants?.length ? <ReviewGrants {...props} /> : <RotationForm {...props} />;
}

function ReviewGrants(props: RotationProps) {
  const { list, error } = useList<Dataset>('datasets', 0);
  if (!list) return <Modal title={t('Review access')} close={props.close}>
    <div className="form-fields">{error ? <Alert>{error}</Alert> : <p role="status">{t('Loading datasets…')}</p>}</div>
  </Modal>;
  return <RotationForm {...props} datasets={list} />;
}

function RotationForm({ token, items, datasets, issued, close }: RotationProps & { datasets?: Dataset[] }) {
  const [label, setLabel] = useState(() => {
    const name = token.label + ' · ' + t('Replacement');
    return new TextEncoder().encode(name).length <= 120 ? name : token.label;
  });
  const [changeExpiry, setChangeExpiry] = useState(false);
  const [expires, setExpires] = useState(defaultExpiry);
  const [approved, setApproved] = useState(false);
  const stale = (grant: Grant) => token.staleGrants?.some(item => sameTarget(grant, item));
  // Changed grants start unchecked. Never present fields added since the original approval.
  const [selected, setSelected] = useState(() => token.grants.filter(grant => !stale(grant)));
  function toggle(grant: Grant, checked: boolean, field?: string) {
    setApproved(false);
    setSelected(current => {
      const remaining = current.filter(item => !sameTarget(grant, item));
      if (!('datasetId' in grant) || !field) return checked ? [...remaining, grant] : remaining;
      const previous = current.find(item => sameTarget(grant, item));
      const fields = previous && 'fields' in previous ? previous.fields : [];
      const next = checked ? [...fields, field] : fields.filter(name => name !== field);
      return next.length ? [...remaining, { datasetId: grant.datasetId, fields: next }] : remaining;
    });
  }
  return <ActionForm title={t('Rotate token')} close={close} confirm={t('Create replacement')}
    disabled={!!datasets && (!approved || !selected.length || !token.approval)} submit={async () => {
      if (!label.trim()) throw new Error(t('Enter a descriptive token label.'));
      const body = {
        label: label.trim(),
        ...(changeExpiry && { expiresAt: futureExpiry(expires) }),
        ...(datasets && { grants: selected, approval: token.approval })
      };
      const response = await api('tokens/' + encodeURIComponent(token.id) + '/rotate', 'POST', JSON.stringify(body));
      issued((await response.json()).secret);
    }}>
    <p><strong>{token.label}</strong> · <code>{token.id}</code></p>
    <p className="field-note">{t('The original token stays valid for its current grants until it expires or you revoke it.')}</p>
    <label>{t('Token label')}<input required value={label} onChange={event => setLabel(event.target.value)} /></label>
    <label className="check"><input type="checkbox" checked={changeExpiry} onChange={event => setChangeExpiry(event.target.checked)} />{t('Set new expiration')}</label>
    {changeExpiry ? <Expiration value={expires} change={setExpires} /> :
      <p className="field-note">{t('Same as original')} · <ExpiryTime token={token} /></p>}
    <h3>{t('Reporting access')}</h3>
    {datasets && <p className="warning">{t('Some grants are stale. Review the current sources and select which access to restore. Reconnect any unavailable sources or joins and republish affected datasets first.')}</p>}
    <div className="scope-picker">{token.grants.map((grant, index) => {
      const dataset = 'datasetId' in grant && datasets?.find(item => item.id === grant.datasetId);
      const available = 'connectionId' in grant && items.some(item => item.id === grant.connectionId &&
        Object.hasOwn(item.databases, grant.database) && item.databases[grant.database].includes(grant.collection));
      return <fieldset key={index} className="scope-db">
        <legend>{target(grant)}{stale(grant) && ' · ' + t('Needs review')}</legend>
        {!datasets ? <code>{'datasetId' in grant ? grant.fields.join(', ') : t('All fields')}</code> :
          'datasetId' in grant ? <>
            {dataset && <details>
              <summary>{t('Saved pipeline')}</summary>
              <p>{target(dataset)}</p>
              <pre className="pipeline-source">{dataset.pipelineText}</pre>
            </details>}
            {grant.fields.map(name => {
              const field = dataset && dataset.fields.find(item => item.name === name);
              return field ? <label key={name}>
                <input type="checkbox" aria-label={name} aria-description={field.type} defaultChecked={!stale(grant)} onChange={e => toggle(grant, e.target.checked, name)} />
                {name}<small>{field.type}</small>
              </label> : <p key={name}>{name} · {t('Unavailable')}</p>;
            })}
          </> : available ? <label>
            <input type="checkbox" defaultChecked={!stale(grant)} onChange={e => toggle(grant, e.target.checked)} />{t('All fields')}
          </label> : <p>{t('Unavailable')}</p>}
      </fieldset>;
    })}</div>
    {datasets && (!token.approval ? <Alert>{t('Refresh the token list to review the current grants.')}</Alert> : <>
      {!selected.length && <p>{t('Select a dataset field or a source collection.')}</p>}
      <label className="check"><input type="checkbox" checked={approved} disabled={!selected.length}
        onChange={event => setApproved(event.target.checked)} />{t('I approve the selected access to the current definitions.')}</label>
    </>)}
  </ActionForm>;
}
