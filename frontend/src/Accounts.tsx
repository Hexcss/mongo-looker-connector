import { t } from './locale';
import { useState } from 'react';
import type { FormEvent } from 'react';
import { api, hostedSession, message, useList } from './api';
import { Button, ActionForm, Alert, Badge, Icon, Modal, PageHeading } from './ui';
import { InventoryTable } from './InventoryTable';

export type Role = 'owner' | 'editor' | 'viewer';
export type Account = { id: string; revision: string; temporaryPasswordExpiresAt?: string; email: string; role: Role; operator?: boolean; mustChangePassword?: boolean; primary?: boolean; disabled?: boolean };
const roleDescriptions = {
  owner: 'Manage accounts, connections, datasets, and reporting tokens.',
  editor: 'Build pipelines, preview collections, and publish datasets.',
  viewer: 'Browse published datasets and open them in Looker Studio.'
};
type MemberAction = { mode: 'add' | 'bootstrap' | 'edit' | 'reset'; member?: Account };

export function Profile({ account }: { account: Account }) {
  const [current, setCurrent] = useState('');
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  async function change(event: FormEvent) {
    event.preventDefault(); setError('');
    const bytes = new TextEncoder().encode(password).length;
    if (bytes < 12 || bytes > 72) { setError(t('Choose a password between 12 and 72 bytes.')); return; }
    if (password !== confirm) { setError(t('The two new passwords must match.')); return; }
    setBusy(true);
    try {
      await api('password', 'POST', JSON.stringify({ currentPassword: current, newPassword: password }));
      setCurrent(''); setPassword(''); setConfirm(''); location.replace('/');
    } catch (err) { setError(message(err)); setBusy(false); }
  }
  return <><PageHeading title={t("My account")} description={account.email || t('Google Cloud operator')} />
    <section className="panel"><div className="panel-header"><h2>{t("Workspace access")}</h2><Badge>{t(account.role)}</Badge></div>
      <p className="detail-content">{t(roleDescriptions[account.role])}</p></section>
    {account.operator ? <p className="hint"><Icon name="lock" />{t("Your Google Cloud account manages this sign-in. Create a password account in ")}<a href="#team">{t("Team members")}</a>.</p> :
      <form className="panel password-panel" onSubmit={change}><div className="panel-header"><h2>{t("Change password")}</h2></div>
        <fieldset className="form-fields" disabled={busy}>
          {account.mustChangePassword && <p className="notice">{t("Set a new password before opening your workspace.")}</p>}
          <label>{t("Current password")}<input autoComplete="current-password" type="password" required value={current} onChange={e => setCurrent(e.target.value)} /></label>
          <label>{t("New password")}<input autoComplete="new-password" type="password" required value={password} onChange={e => setPassword(e.target.value)} /></label>
          <p className="field-note">{t("Use 12–72 bytes. You’ll sign in again after saving.")}</p>
          <label>{t("Confirm new password")}<input autoComplete="new-password" type="password" required value={confirm} onChange={e => setConfirm(e.target.value)} /></label>
          {error && <Alert>{error}</Alert>}
        </fieldset><footer className="editor-actions"><Button disabled={busy}>{busy ? t('Saving…') : t('Change password')}</Button></footer>
      </form>}
    {(!account.operator || hostedSession) && <SignOut />}
  </>;
}

function SignOut() {
  const [error, setError] = useState('');
  return <div className="session-actions"><Button variant="surface" color="gray" onClick={async () => {
    setError('');
    try {
      const response = await fetch('/session/logout', { method: 'POST', mode: 'same-origin', credentials: 'same-origin', referrer: location.origin + '/', referrerPolicy: 'same-origin' });
      if (!response.ok) throw new Error(t('Could not sign out. Try again.'));
      location.replace('/');
    } catch (err) { setError(message(err)); }
  }}>{t("Sign out")}</Button>{error && <Alert>{error}</Alert>}</div>;
}

function MemberStatus({ member }: { member: Account }) {
  if (member.disabled) return <Badge>{t('Disabled')}</Badge>;
  if (!member.mustChangePassword) return <Badge accent>{t('Active')}</Badge>;
  const end = Date.parse(member.temporaryPasswordExpiresAt || '');
  return <Badge>{end > Date.now() ? t('Temporary password') : t('Expired')}</Badge>;
}

export function Team({ me, refresh }: { me: Account; refresh: number }) {
  const [changes, setChanges] = useState(0);
  const { list, error } = useList<Account>('users', refresh + changes);
  const [action, setAction] = useState<MemberAction | null>(null);
  const [secret, setSecret] = useState<{ email: string; password: string } | null>(null);
  const [notice, setNotice] = useState('');
  const bootstrap = me.operator && list && !list.some(member => member.primary);
  return <><PageHeading title={t("Team members")} description={t("Control who can administer the gateway and build reporting datasets.")}
    action={list && <Button onClick={() => setAction({ mode: bootstrap ? 'bootstrap' : 'add' })}><Icon name="plus" />{bootstrap ? t('Create primary owner') : t('Add member')}</Button>} />
    {error && <Alert>{error}</Alert>}{notice && <p role="status" className="notice">{notice}</p>}
    <section className="panel"><header className="panel-header"><h2>{t("Members")}</h2>{list && <span className="counter">{list.length}</span>}</header>
      {!list ? <p className="loading">{t("Loading team members…")}</p> : !list.length ? <p className="result-note">{t("Create the first owner to enable password sign-in for your team.")}</p> :
        <InventoryTable label={t('Members')} items={list} columns={[
          { label: 'Email', render: member => <>{member.email}{member.primary && <small>{t('Primary owner')}</small>}</> },
          { label: 'Role', render: member => t(member.role) },
          { label: 'Status', render: member => <MemberStatus member={member} /> }
        ]} actions={member => member.id !== me.id && <>
          {!member.primary && <button className="text-button" aria-label={t('Edit ') + member.email} onClick={() => setAction({ mode: 'edit', member })}>{t('Edit')}</button>}
          {!member.disabled && (!member.primary || me.operator) && <button className="text-button" aria-label={t('Reset password for ') + member.email} onClick={() => setAction({ mode: 'reset', member })}>{t('Reset password')}</button>}
        </>} />}</section>
    {action && <MemberDialog action={action} close={() => setAction(null)} done={async response => {
      const result = await response.json();
      setAction(null); setChanges(n => n + 1);
      if (result.temporaryPassword) setSecret({ email: result.user.email, password: result.temporaryPassword });
      else setNotice(t('Updated ') + result.user.email + '.');
    }} />}
    {secret && <Modal title={t("Temporary password")} close={() => setSecret(null)}><div className="form-fields"><p>{t("Share this password privately with ")}<strong>{secret.email}</strong>{t(". They have 24 hours to sign in and change it.")}</p>
      <label>{t("Temporary password")}<input autoFocus readOnly spellCheck={false} autoComplete="off" value={secret.password} onFocus={e => e.target.select()} /></label></div>
      <footer className="form-actions"><Button onClick={() => setSecret(null)}>{t("Done")}</Button></footer></Modal>}
  </>;
}

function MemberDialog({ action, close, done }: { action: MemberAction; close: () => void; done: (r: Response) => Promise<void> }) {
  const { mode, member } = action;
  const [email, setEmail] = useState(member?.email || '');
  const [role, setRole] = useState<Role>(member?.role || 'viewer');
  const [disabled, setDisabled] = useState(member?.disabled || false);
  const title = { reset: t('Reset password'), edit: t('Edit member'), bootstrap: t('Create primary owner'), add: t('Add member') }[mode];
  return <ActionForm close={close} title={title} confirm={mode === 'edit' ? t('Save changes') : title} danger={mode === 'reset'} submit={async () => {
    const path = member ? 'users/' + encodeURIComponent(member.id) : mode === 'bootstrap' ? 'bootstrap-owner' : 'users';
    const body = mode === 'bootstrap' ? { email } : mode === 'reset' ? { revision: member?.revision } : mode === 'edit' ? { role, disabled, revision: member?.revision } : { email, role };
    await done(await api(mode === 'reset' ? path + '/reset-password' : path, mode === 'edit' ? 'PUT' : 'POST', JSON.stringify(body)));
  }}>
    {mode === 'reset' ? <p>{t("Generate a temporary password for ")}<strong>{email}</strong>{t("? Their current password and sessions will expire.")}</p> : <>
      <label>{t("Email address")}<input type="email" autoComplete="off" autoFocus required disabled={!!member} value={email} onChange={e => setEmail(e.target.value)} /></label>
      {mode === 'bootstrap' ? <p>{t("The primary owner can manage all team members. You’ll receive a generated password to use for the first sign-in.")}</p> :
        <><label>{t("Role")}<select value={role} onChange={e => setRole(e.target.value as Role)}>{Object.keys(roleDescriptions).map(r => <option key={r} value={r}>{t(r)}</option>)}</select></label><p className="field-note">{t(roleDescriptions[role])}</p></>}
      {mode === 'edit' && <label>{t("Status")}<select value={disabled ? 'disabled' : 'enabled'} onChange={e => setDisabled(e.target.value === 'disabled')}><option value="enabled">{t("Enabled")}</option><option value="disabled">{t("Disabled")}</option></select></label>}
    </>}
  </ActionForm>;
}
