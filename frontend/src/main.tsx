import { useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { api, message, signInPath, useList } from './api';
import type { Connection } from './api';
import { Datasets } from './Datasets';
import { Connections } from './Connections';
import { Preview } from './Preview';
import { Tokens } from './Tokens';
import { McpAccess } from './McpAccess';
import { Operations } from './Operations';
import { Alert, Icon } from './ui';
import { Workbench } from './Workbench';
import { Profile, Team } from './Accounts';
import type { Account } from './Accounts';
import { getLocale, setLocale, t } from './locale';
import { Theme, IconButton } from '@radix-ui/themes';
import '@radix-ui/themes/tokens.css';
import '@radix-ui/themes/components.css';
import './style.css';
import './workbench.css';
import './inventories.css';

const mark = new URL('../../connector/icon.svg', import.meta.url).href;
const destinations = [
  { href: 'workspace', label: 'Pipeline workspace', icon: 'terminal', group: 'Data workspace' },
  { href: 'datasets', label: 'Datasets', icon: 'layers', group: 'Data workspace' },
  { href: 'connections', label: 'Connections', icon: 'database', group: 'Administration' },
  { href: 'tokens', label: 'Access tokens', icon: 'key', group: 'Administration' },
  { href: 'mcp', label: 'MCP access', icon: 'mcp', group: 'Administration' },
  { href: 'team', label: 'Team members', icon: 'users', group: 'Administration' },
  { href: 'operations', label: 'Operations', icon: 'history', group: 'Administration' },
  { href: 'account', label: 'My account', icon: 'user', group: 'Account' }
] as const;

function CatalogPage({ route, params, me, refreshKey, refresh }: { route: string; params?: string; me: Account; refreshKey: number; refresh: () => void }) {
  const { list, error } = useList<Connection>('connections', refreshKey);
  if (error) return <Alert>{error}{t(" Use Refresh to retry.")}</Alert>;
  if (!list) return <p className="loading" role="status">{t("Loading connections…")}</p>;
  switch (route) {
    case 'connections': return <Connections items={list} refresh={refresh} />;
    case 'datasets': return <Datasets items={list} refreshKey={refreshKey} role={me.role} />;
    case 'tokens': return <Tokens items={list} refreshKey={refreshKey} />;
    case 'preview': return <Preview items={list} initialID={new URLSearchParams(params).get('connection')} />;
    default: return <Workbench items={list} draftID={new URLSearchParams(params).get('draft')} initialID={new URLSearchParams(params).get('connection')} owner={me.role === 'owner'} />;
  }
}

function App() {
  const [compact, setCompact] = useState(false);
  const drawer = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const wide = matchMedia('(min-width: 861px)');
    const onResize = () => { if (wide.matches) drawer.current?.close(); };
    wide.addEventListener('change', onResize);
    return () => wide.removeEventListener('change', onResize);
  }, []);
  const [locale, changeLocale] = useState(getLocale);
  const [hash, setHash] = useState(location.hash.slice(1));
  const [refreshKey, setRefresh] = useState(0);
  const [me, setMe] = useState<Account | null>(null);
  const [error, setError] = useState('');
  const refresh = () => setRefresh(key => key + 1);
  useEffect(() => {
    const controller = new AbortController();
    api('me', 'GET', undefined, controller.signal).then(r => r.json()).then((account: Account) => {
      if (!controller.signal.aborted) { setMe(account); setError(''); }
    }).catch(err => { if (!controller.signal.aborted) { setMe(null); setError(message(err)); } });
    return () => controller.abort();
  }, [refreshKey]);
  const [route, params] = hash.split('?');
  const allowed = destinations.filter(item => {
    if (item.href === 'account') return true;
    if (!me || me.mustChangePassword) return false;
    if (item.href === 'datasets') return true;
    if (item.href === 'workspace') return me.role !== 'viewer';
    return me.role === 'owner';
  });
  const page = allowed.find(item => item.href === route) ?? allowed[0];
  const legacy = route === 'preview' && me && me.role !== 'viewer' && !me.mustChangePassword;
  const title = legacy ? t('Query preview') : t(page.label);
  useEffect(() => {
    const navigate = () => { drawer.current?.close(); setHash(location.hash.slice(1)); };
    window.addEventListener('hashchange', navigate);
    return () => window.removeEventListener('hashchange', navigate);
  }, []);
  useEffect(() => {
    document.title = title + ' · Mongo Looker Connector';
    if (hash) document.getElementById('page-title')?.focus({ preventScroll: true });
    window.scrollTo(0, 0);
  }, [hash, title]);
  const user = me?.email || t('Operator');
  const navigation = <>
    <a className="product" href="#" aria-label="MongoDB Reporting">
      <img src={mark} width="32" height="32" alt="" />
      <strong>MongoDB Reporting</strong>
    </a>
    <nav aria-label={t('Administration')}>
      {['Data workspace', 'Administration'].map(group => {
        const links = allowed.filter(item => item.group === group);
        return links.length > 0 && <div className="nav-section" key={group}>
          <div className="nav-group">{t(group)}</div>
          {links.map(item => <a key={item.href} href={'#' + item.href} title={t(item.label)}
            aria-label={t(item.label)} aria-current={page.href === item.href ? 'page' : undefined}>
            <Icon name={item.icon} /><span>{t(item.label)}</span>
          </a>)}
        </div>;
      })}
    </nav>
    {me && <a className="identity" href="#account" title={t('My account')}
      aria-current={page.href === 'account' ? 'page' : undefined}>
      <span className="avatar" aria-hidden="true">{user[0].toUpperCase()}</span>
      <span className="sr-only">{t('My account')}</span>
      <span className="identity-detail"><strong>{user}</strong><small>{t(me.role)}</small></span>
      <Icon name="settings" />
    </a>}
  </>;
  const toggleLabel = compact ? t('Expand sidebar') : t('Collapse sidebar');
  return <Theme appearance="light" accentColor="jade" grayColor="slate" radius="medium">
    <a className="skip" href="#main" onClick={event => { event.preventDefault(); document.getElementById('main')?.focus(); }}>{t("Skip to content")}</a>
    <div className={compact ? 'layout compact' : 'layout'}>
      <aside className="sidebar">{navigation}</aside>
      <dialog className="drawer" ref={drawer} aria-label={t('Navigation')} onClick={event => {
        if (event.target === event.currentTarget || (event.target as Element).closest('a')) drawer.current?.close();
      }}>
        <div className="sidebar">
          <button type="button" className="dismiss" onClick={() => drawer.current?.close()} aria-label={t('Close menu')}><Icon name="close" /></button>
          {navigation}
        </div>
      </dialog>
      <div className="workspace">
        <header className="topbar">
          <IconButton color="gray" variant="ghost" className="desktop-toggle" aria-label={toggleLabel} title={toggleLabel} onClick={() => setCompact(!compact)}><Icon name="panel" /></IconButton>
          <IconButton color="gray" variant="ghost" className="phone-toggle" aria-label={t('Open menu')} aria-haspopup="dialog" onClick={() => drawer.current?.showModal()}><Icon name="menu" /></IconButton>
          <img className="phone-brand" src={mark} width="26" height="26" alt="MongoDB Reporting" />
          <div className="location"><span>{t(page.group)}</span><Icon name="right" /><strong>{title}</strong></div>
          <button className="refresh" title={t('Refresh')} aria-label={t('Refresh')} onClick={refresh}><Icon name="refresh" /><span>{t('Refresh')}</span></button>
          <label className="language-picker"><Icon name="globe" />
            <select aria-label={t('Language')} value={locale} onChange={e => {
              const selected = e.target.value === 'es' ? 'es' : 'en';
              setLocale(selected); changeLocale(selected);
            }}>
              <option value="en" lang="en">English</option><option value="es" lang="es">Español</option>
            </select><Icon name="down" />
          </label>
        </header>
      <main id="main" tabIndex={-1}>{error ? <Alert>{error} <a href={signInPath()}>{t("Sign in again")}</a>{t(" or use Refresh to retry.")}</Alert> : !me ? <p className="loading" role="status">{t("Opening workspace…")}</p> :
        page.href === 'account' ? <Profile account={me} /> : page.href === 'team' ? <Team me={me} refresh={refreshKey} /> :
        page.href === 'operations' ? <Operations refreshKey={refreshKey} /> :
        page.href === 'mcp' ? <McpAccess refreshKey={refreshKey} /> : me.role === 'viewer' ? <Datasets items={[]} refreshKey={refreshKey} role={me.role} /> :
          <CatalogPage key={page.href + ':' + (params ?? '') + (legacy ? ':legacy' : '')} route={legacy ? 'preview' : page.href} params={params} me={me} refreshKey={refreshKey} refresh={refresh} />}
      </main>
    </div></div></Theme>;
}

const container = document.getElementById('root')!;
let root = createRoot(container);
root.render(<App />);
window.addEventListener('pagehide', () => root.unmount());
window.addEventListener('pageshow', event => {
  if (event.persisted) { root = createRoot(container); root.render(<App />); }
});
