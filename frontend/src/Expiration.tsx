import { useEffect, useState } from 'react';
import { api, type Token } from './api';
import { t } from './locale';
import { ActionForm } from './ui';

export const upcoming = 7 * 86400000;
export const defaultExpiry = () => localMinute(new Date(Date.now() + 30 * 86400000));

// Wake the table at the next warning or expiry, including after a long-idle tab resumes.
export function useExpiryClock(tokens: Token[] | null, warning = 0) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    let next = Infinity;
    for (const token of tokens ?? []) {
      if (token.revoked || !token.expiresAt) continue;
      const end = Date.parse(token.expiresAt);
      if (end > now) next = Math.min(next, end - warning > now ? end - warning : end);
    }
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(() => setNow(Date.now()), Math.min(next - Date.now() + 1, 2147483647));
    return () => window.clearTimeout(timer);
  }, [tokens, now, warning]);
  return Math.max(now, Date.now());
}

export function ExpiryTime({ token }: { token: Token }) {
  return token.expiresAt ? <time dateTime={token.expiresAt}>{new Date(token.expiresAt).toLocaleString(document.documentElement.lang, {
    year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short'
  })}</time> : <>{t('No expiration')}</>;
}

export function EditExpiry({ path, token, close, saved }: { path: string; token: Token; close: () => void; saved: () => void }) {
  const [expires, setExpires] = useState(() => token.expiresAt ? localMinute(new Date(token.expiresAt)) : defaultExpiry());
  return <ActionForm title={t('Edit expiration')} close={close} confirm={t('Save expiration')} submit={async () => {
    await api(path + '/' + encodeURIComponent(token.id), 'PUT', JSON.stringify({ expiresAt: futureExpiry(expires) }));
    saved();
  }}><p><strong>{token.label}</strong></p><Expiration value={expires} change={setExpires} />
    {!token.expiresAt && <p>{t('Existing reports keep their current token until this time. Once set, expiration can be moved but cannot be removed.')}</p>}
  </ActionForm>;
}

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
