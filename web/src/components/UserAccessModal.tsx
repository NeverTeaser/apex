import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { Building2, Check, Eye, EyeOff, ShieldCheck, UserPlus, Users } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { Tenant, TenantRole, User } from '../types/api';
import { Btn, CLS, Field, Modal, Select } from './ui';

export interface AccessTarget {
  tenant: string;
  mode: 'new' | 'existing';
  user?: User;
}

interface Props {
  target: AccessTarget;
  tenants: Tenant[];
  users: User[];
  isAdmin: boolean;
  onClose: () => void;
  onSaved: (message: string, tenant?: string) => void;
}

export function UserAccessModal({ target, tenants, users, isAdmin, onClose, onSaved }: Props) {
  const { t } = useI18n();
  const [mode, setMode] = useState(target.mode);
  const [account, setAccount] = useState({ username: '', display: '', password: '', admin: false });
  const [existing, setExisting] = useState(target.user?.username ?? '');
  const [tenant, setTenant] = useState(target.tenant);
  const [role, setRole] = useState<TenantRole>('developer');
  const [showPassword, setShowPassword] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const creating = isAdmin && mode === 'new';
  const platformAdmin = creating && account.admin;
  const username = (creating ? account.username : existing).trim();
  const tenantOptions = useMemo(() => tenants.filter((tn) => isAdmin || tn.member_role === 'admin')
    .map((tn) => ({ value: tn.slug, label: tn.name || tn.slug, description: tn.slug, searchText: `${tn.name} ${tn.slug}` })), [tenants, isAdmin]);
  const selected = tenantOptions.find((opt) => opt.value === tenant);
  const userOptions = useMemo(() => users.filter((user) => user.role !== 'admin')
    .map((user) => ({ value: user.username, label: user.display_name || user.username, description: user.username, searchText: `${user.display_name} ${user.username}` })), [users]);

  const [memberNames, setMemberNames] = useState<Set<string> | null>(null);
  useEffect(() => {
    if (creating || !tenant) return;
    let active = true;
    setMemberNames(null);
    hubAPI.listTenantMembers(tenant).then((res) => {
      if (active) setMemberNames(new Set((res.members ?? []).map((m) => m.username.toLowerCase())));
    }).catch((err: Error) => {
      if (active) setError(t('无法确认成员状态，请重新打开弹窗。{err}', 'Could not check membership. Reopen this dialog. {err}', { err: err.message }));
    });
    return () => { active = false; };
  }, [creating, tenant, t]);
  const alreadyMember = !creating && memberNames?.has(username.toLowerCase());
  const canSave = username && !saving && (platformAdmin || selected)
    && (creating ? account.password.length >= 6 : memberNames && !alreadyMember);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!canSave) return;
    setSaving(true);
    setError('');
    try {
      if (creating) {
        await hubAPI.createUser({
          username, display_name: account.display.trim() || username, password: account.password,
          role: platformAdmin ? 'admin' : 'member',
          ...(!platformAdmin && { tenant_id: tenant, tenant_role: role }),
        });
      } else {
        await hubAPI.upsertTenantMember(tenant, { username, role });
      }
      if (platformAdmin) onSaved(t('已创建平台管理员 {username}', 'Created platform admin {username}', { username }));
      else onSaved(t('已将 {username} 加入「{name}」', 'Added {username} to {name}', { username, name: selected?.label || tenant }), tenant);
    } catch (err) {
      setSaving(false);
      setError((err as Error).message);
    }
  };

  const roles = [
    { id: 'caller', label: t('调用者', 'Caller'), detail: t('对话与调用 Agent', 'Chat with and invoke agents') },
    { id: 'developer', label: t('开发者', 'Developer'), detail: t('管理 Agent 与工作环境', 'Manage agents and environments') },
    { id: 'admin', label: t('空间管理员', 'Tenant admin'), detail: t('管理空间成员和密钥', 'Manage members and keys') },
  ] as const;

  return (
    <Modal open size="xl" title={target.user ? t('绑定租户', 'Assign tenant') : t('添加用户', 'Add user')}
      onClose={() => { if (!saving) onClose(); }}
      footer={<>
        <Btn disabled={saving} onClick={onClose}>{t('取消', 'Cancel')}</Btn>
        <Btn variant="primary" form="user-access" type="submit" disabled={!canSave}>
          <Check className="h-3.5 w-3.5" />
          {saving ? t('保存中…', 'Saving…') : platformAdmin ? t('创建管理员', 'Create admin') : creating ? t('创建并绑定', 'Create and assign') : t('绑定租户', 'Assign tenant')}
        </Btn>
      </>}>
      <form id="user-access" onSubmit={submit} autoComplete="off">
        <fieldset disabled={saving} className="min-w-0 space-y-4">
          {isAdmin && !target.user && (
            <div className="grid grid-cols-2 gap-1 rounded-lg bg-zinc-100 p-1 dark:bg-zinc-800/80">
              {(['new', 'existing'] as const).map((id) => (
                <button key={id} type="button" aria-pressed={mode === id}
                  className={`flex items-center justify-center gap-2 rounded-md py-2 text-xs font-medium transition ${mode === id ? 'bg-white text-indigo-700 dark:bg-[#151822] dark:text-indigo-400' : 'text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200'}`}
                  onClick={() => { setMode(id); setError(''); setShowPassword(false); }}>
                  {id === 'new' ? <UserPlus className="h-4 w-4" /> : <Users className="h-4 w-4" />}
                  {id === 'new' ? t('新建用户', 'New user') : t('已有用户', 'Existing user')}
                </button>
              ))}
            </div>
          )}
          {creating ? (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('用户名', 'Username')}>
                <input autoFocus required name="new-user-account" autoComplete="off" aria-label={t('用户名', 'Username')} placeholder="alice" className={CLS.input}
                  value={account.username} onChange={(e) => setAccount({ ...account, username: e.target.value })} />
              </Field>
              <Field label={t('显示名', 'Display name')}>
                <input name="new-user-display" aria-label={t('显示名', 'Display name')} placeholder={t('默认使用用户名', 'Defaults to username')} className={CLS.input}
                  value={account.display} onChange={(e) => setAccount({ ...account, display: e.target.value })} />
              </Field>
              <Field label={t('初始密码', 'Initial password')}>
                <div className="relative">
                  <input required minLength={6} name="new-user-initial-password" autoComplete="new-password" aria-label={t('初始密码', 'Initial password')}
                    type={showPassword ? 'text' : 'password'} placeholder={t('至少 6 位', 'At least 6 characters')} className={`${CLS.input} pr-9`}
                    value={account.password} onChange={(e) => setAccount({ ...account, password: e.target.value })} />
                  <button type="button" onClick={() => setShowPassword(!showPassword)} aria-label={showPassword ? t('隐藏密码', 'Hide password') : t('显示密码', 'Show password')}
                    className="absolute inset-y-0 right-2 text-zinc-500 dark:text-zinc-400">{showPassword ? <EyeOff size={15} /> : <Eye size={15} />}</button>
                </div>
              </Field>
              <Field label={t('平台角色', 'Platform role')}>
                <Select ariaLabel={t('平台角色', 'Platform role')} value={account.admin ? 'admin' : 'member'} searchable={false}
                  onChange={(value) => setAccount({ ...account, admin: value === 'admin' })}
                  options={[{ value: 'member', label: t('普通用户', 'Member') }, { value: 'admin', label: t('平台管理员', 'Platform admin') }]} />
              </Field>
            </div>
          ) : target.user ? (
            <div className="flex items-center gap-2 text-sm font-semibold"><Users size={16} />{target.user.display_name || existing}<span className="text-xs font-normal text-zinc-500 dark:text-zinc-400">@{existing}</span></div>
          ) : (
            <Field label={t('平台用户', 'Platform user')}>
              {isAdmin ? <Select searchable ariaLabel={t('平台用户', 'Platform user')} value={existing} onChange={setExisting} options={userOptions}
                placeholder={t('搜索用户名或显示名', 'Search by username or display name')} />
                : <input autoFocus aria-label={t('用户名', 'Username')} value={existing} onChange={(e) => setExisting(e.target.value)} placeholder={t('输入用户名', 'Enter username')} className={CLS.input} />}
            </Field>
          )}
          {platformAdmin ? (
            <div className="flex items-center gap-2 rounded-lg bg-amber-50 p-3 text-xs text-amber-800 dark:bg-amber-500/10 dark:text-amber-300">
              <ShieldCheck size={16} />{t('平台管理员拥有所有租户的管理权限。', 'Platform admins can manage every tenant.')}
            </div>
          ) : (
            <div className="space-y-3 border-t border-zinc-200 pt-4 dark:border-zinc-800">
              <Field label={<span className="flex items-center gap-1.5"><Building2 size={14} />{t('绑定租户', 'Tenant')}</span>}>
                <Select searchable ariaLabel={t('租户空间', 'Tenant')} value={tenant} options={tenantOptions}
                  placeholder={t('选择租户空间', 'Select a tenant')} onChange={(slug) => { setTenant(slug); setError(''); }} />
              </Field>
              {alreadyMember ? <p role="status" className="text-xs text-amber-600">{t('已加入该租户，可在空间成员列表修改角色。', 'Already a member. Edit the role in the tenant member list.')}</p> : (
                <fieldset>
                  <legend className={CLS.label}>{t('空间角色', 'Tenant role')}</legend>
                  <div className="grid gap-2 sm:grid-cols-3">
                    {roles.map(({ id, label, detail }) => (
                      <label key={id} className={`cursor-pointer rounded-lg border px-3 py-2.5 text-xs transition ${role === id ? 'border-indigo-500 bg-indigo-50/70 dark:border-indigo-400 dark:bg-indigo-500/12' : 'border-zinc-200 hover:border-zinc-400 dark:border-zinc-700'}`}>
                        <span className="flex items-center gap-2 font-semibold"><input type="radio" name="tenant-role" value={id} checked={role === id} onChange={() => setRole(id)} className="accent-indigo-600 dark:accent-indigo-400" />{label}</span>
                        <span className="mt-1.5 block text-[11px] leading-4 text-zinc-500 dark:text-zinc-400">{detail}</span>
                      </label>
                    ))}
                  </div>
                </fieldset>
              )}
            </div>
          )}
          {error && <p role="alert" className="text-xs text-red-600 dark:text-red-400">{error}</p>}
        </fieldset>
      </form>
    </Modal>
  );
}
