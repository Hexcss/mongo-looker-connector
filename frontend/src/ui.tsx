import { t } from './locale';
import { useEffect, useId, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { message } from './api';

import { Badge as StatusBadge, Button, Callout, IconButton } from '@radix-ui/themes';
import {
  ArrowUpRight, Braces, Cable, ChevronDown, ChevronRight, CircleAlert, Copy, Database,
  Folder, Globe, History, KeyRound, Layers, ListTree, LockKeyhole, Menu, Network,
  PanelLeft, Pencil, Play, Plus, RefreshCw, Rows3, Search, Settings2, SlidersHorizontal, SquareTerminal,
  Table2, UserRound, UsersRound, X
} from 'lucide-react';

const icons = {
  arrow: ArrowUpRight, braces: Braces, cable: Cable, close: X, copy: Copy,
  database: Database, down: ChevronDown, edit: Pencil, folder: Folder,
  globe: Globe, grid: Table2, history: History, key: KeyRound, layers: Layers, lock: LockKeyhole,
  mcp: Network, menu: Menu, panel: PanelLeft, play: Play, plus: Plus, refresh: RefreshCw,
  right: ChevronRight, rows: Rows3, search: Search, settings: Settings2, sliders: SlidersHorizontal,
  terminal: SquareTerminal, tree: ListTree, user: UserRound, users: UsersRound
};
export function Icon({ name }: { name: keyof typeof icons }) {
  const Glyph = icons[name];
  return <Glyph aria-hidden="true" className="icon" strokeWidth={1.75} />;
}

export { Button };

export function PageHeading({ title, description, action }: { title: string; description: string; action?: ReactNode }) {
  return <header className="page-heading"><div><h1 id="page-title" tabIndex={-1}>{title}</h1><p>{description}</p></div>{action}</header>;
}

export function Alert({ children }: { children: ReactNode }) {
  return <Callout.Root role="alert" color="red" size="1" className="alert">
    <Callout.Icon><CircleAlert aria-hidden="true" size={16} /></Callout.Icon>
    <Callout.Text>{children}</Callout.Text>
  </Callout.Root>;
}

export function Empty({ icon, title, children }: { icon: keyof typeof icons; title: string; children: ReactNode }) {
  return <div className="empty"><span className="icon-box"><Icon name={icon} /></span><h3>{title}</h3><p>{children}</p></div>;
}

export function Modal({ title, children, close, busy = false }: { title: string; children: ReactNode; close: () => void; busy?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleID = useId();
  useEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);
  return <dialog ref={ref} aria-labelledby={titleID} onCancel={event => { event.preventDefault(); if (!busy) close(); }}>
    <header className="modal-title"><h2 id={titleID}>{title}</h2><IconButton type="button" aria-label={t("Close dialog")} color="gray" variant="ghost" disabled={busy} onClick={close}><Icon name="close" /></IconButton></header>
    {children}
  </dialog>;
}

export function ActionForm({ title, children, submit, close, confirm, danger = false, disabled = false, back }: {
  title: string; children: ReactNode; submit: () => Promise<void>; close: () => void; confirm: string; danger?: boolean;
  disabled?: boolean; back?: () => void
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function send(event: FormEvent) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true); setError('');
    try { await submit(); }
    catch (err) { setError(message(err)); }
    finally { setBusy(false); }
  }
  return <Modal title={title} close={close} busy={busy}>
    <form onSubmit={send} autoComplete="off">
      <fieldset disabled={busy} className="form-fields">{children}{error && <Alert>{error}</Alert>}</fieldset>
      <footer className="form-actions">
        {back && <Button className="back" type="button" variant="ghost" color="gray" disabled={busy} onClick={back}>{t('Back')}</Button>}
        <Button type="button" variant="surface" color="gray" disabled={busy} onClick={close}>{t("Cancel")}</Button>
        <Button color={danger ? 'red' : undefined} disabled={busy || disabled}>{busy ? t('Working…') : confirm}</Button></footer>
    </form>
  </Modal>;
}

export function Badge({ children, accent = false }: { children: ReactNode; accent?: boolean }) {
  return <StatusBadge variant="soft" color={accent ? 'jade' : 'gray'}>{children}</StatusBadge>;
}
