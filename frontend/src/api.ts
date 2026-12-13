import { useEffect, useState } from 'react';
import { t } from './locale';

export type Connection = { id: string; grantRevision?: string; databases: Record<string, string[]>; managed: boolean; revision: string };
export type CollectionGrant = { connectionId: string; database: string; collection: string };
export type DatasetField = { name: string; type: string };
export type Dataset = { id: string; grantRevision?: string; connectionId: string; database: string; collection: string; pipelineText: string; fields: DatasetField[]; revision: string };
export type DatasetGrant = { datasetId: string; fields: string[] };
export type Grant = CollectionGrant | DatasetGrant;
export type Token = {
  id: string; label: string; grants: Grant[]; createdAt: string; revoked: boolean; expiresAt?: string;
  replaces?: string; staleGrants?: Grant[]; approval?: string
};
export type Result = { fields: string[]; rows: (string | number | boolean | null)[][] };

// Only the hosted launcher proxies the session endpoints. The legacy gcloud
// launcher has no session cookie or logout page.
export const hostedLoopback = /^mlc-hosted-[a-f0-9]{32}\.localhost$/.test(location.hostname);
export const hostedSession = location.protocol === 'https:' || hostedLoopback;

export function signInPath() {
  const hash = /^#(?:workspace\?draft=[a-f0-9]{64}|mcp)$/.test(location.hash) ? location.hash : '';
  return '/' + hash;
}

export async function api(path: string, method = 'GET', body?: string, signal?: AbortSignal): Promise<Response> {
  const response = await fetch('/api/v1/admin/' + path, {
    method, body, signal, mode: 'same-origin', credentials: 'same-origin', cache: 'no-store',
    referrerPolicy: 'same-origin', referrer: location.origin + '/',
    headers: method === 'GET' ? {} : { 'Content-Type': 'application/json', 'X-MLC-Request': 'console' }
  });
  if (!response.ok) {
    if (response.status === 401 && hostedSession) location.replace(signInPath());
    const failure = await response.json().catch(() => null);
    const error = failure?.error;
    const id = response.headers.get('X-Request-ID') || error?.requestId;
    const reference = typeof id === 'string' && /^[a-f0-9]{32}$/.test(id) ? ` (${t('Request ID')} ${id})` : '';
    if (typeof error?.message === 'string') {
      const prefix = Number.isSafeInteger(error.stage) && error.stage > 0 ? `Stage ${error.stage}. ` : '';
      if (prefix && error.message.startsWith(prefix)) {
        throw new Error(`${t('Stage')} ${error.stage}. ${t(error.message.slice(prefix.length))}${reference}`);
      }
      if (error.reason === 'field_type') {
        const field = /^Field (".*") has incompatible values\./.exec(error.message);
        if (field) {
          const template = t('Field {name} has incompatible values. Normalize it to one scalar type in a projection.');
          throw new Error(template.replace('{name}', () => field[1]) + reference);
        }
      }
      throw new Error(t(error.message) + reference);
    }
    if (response.status === 401 || response.status === 403) {
      throw new Error(t('Console access was denied. Sign in again or ask a workspace owner to check your role.') + ` (HTTP ${response.status})` + reference);
    }
    throw new Error(t('The gateway returned HTTP') + ' ' + response.status + '.' + reference);
  }
  return response;
}

export function useList<T>(name: string, refresh: number, listKey = name) {
  const [list, setList] = useState<T[] | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    api(name, 'GET', undefined, controller.signal).then(response => response.json()).then((result: Record<string, T[]>) => {
      if (!controller.signal.aborted) setList(result[listKey] ?? []);
    }).catch(reason => {
      if (!controller.signal.aborted) { setList(null); setError(message(reason)); }
    });
    return () => controller.abort();
  }, [name, refresh, listKey]);
  return { list, error };
}

export function message(error: unknown) {
  return error instanceof Error ? t(error.message) : t('The request failed. Try again.');
}

export function lines(input: string) {
  return input.split('\n').map(value => value.trim()).filter(Boolean);
}
