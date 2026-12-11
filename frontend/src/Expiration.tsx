import { t } from './locale';

export function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

export function futureExpiry(value: string) {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime()) || date.getTime() <= Date.now() || localMinute(date) !== value) {
    throw new Error(t('Choose a future expiration in your local time zone.'));
  }
  return date.toISOString();
}

export function Expiration({ value, change }: { value: string; change: (value: string) => void }) {
  return <label>{t('Expiration')}
    <input required type="datetime-local" value={value} min={localMinute(new Date())}
      onChange={event => change(event.target.value)} aria-describedby="expiry-zone" />
    <small id="expiry-zone" className="field-note">{t('Time zone')} · {Intl.DateTimeFormat().resolvedOptions().timeZone}</small>
  </label>;
}
