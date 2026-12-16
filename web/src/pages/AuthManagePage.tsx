import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowRightLeft, Ban, Bell, Building2, Check, CheckCircle2, Copy, Eye, EyeOff, KeyRound, Lock, Plus, RefreshCw, Shield, Trash2, UserPlus, Users, X } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, Checkbox, CLS, Field, Modal, Select, Spinner, Tabs, ToggleChip, toggleItem } from '../components/ui';
import { WebhooksTab } from '../components/WebhooksTab';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { APIKey, AXTask, Tenant, TenantMember, User } from '../types/api';

export function AuthManagePage({
  currentUser, tenants, activeTenant, tenantRole = 'developer', tasks, onSelectTenant, onRefreshTenants, onCopy, onNotify,
}: {
  currentUser: User; tenants: Tenant[]; activeTenant: string; tenantRole?: string; tasks: AXTask[];
  onSelectTenant: (slug: string) => void; onRefreshTenants: () => void;
  onCopy: (text: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const isAdmin = currentUser.role === 'admin';
  const canManageWebhooks = isAdmin || tenantRole === 'admin' || tenantRole === 'developer';
  const roleLabel = useCallback((role?: string) => (
    role === 'admin' ? t('空间管理员', 'Tenant Admin')
      : role === 'caller' ? t('调用者', 'Caller')
        : role === 'developer' ? t('开发者', 'Developer')
          : role || ''
  ), [t]);
  const [tab, setTab] = useState<'tenants' | 'keys' | 'webhooks' | 'users' | 'password'>(() => {
    const s = localStorage.getItem('apex_auth_tab');
    return s === 'keys' || s === 'webhooks' || s === 'password' || s === 'tenants' || (s === 'users' && isAdmin) ? s : 'tenants';
  });
  const [webhookCount, setWebhookCount] = useState(0);
  useEffect(() => { localStorage.setItem('apex_auth_tab', tab); }, [tab]);
  useEffect(() => {
    void hubAPI.listWebhooks().then((r) => setWebhookCount(r.webhooks?.length ?? 0)).catch(() => {});
  }, [activeTenant]);

  const [selectedSlug, setSelectedSlug] = useState(activeTenant || 'default');
  const [members, setMembers] = useState<TenantMember[]>([]), [loadingMembers, setLoadingMembers] = useState(false);
  const [tf, setTF] = useState({ slug: '', name: '', desc: '', saving: false });
  const [mf, setMF] = useState({ username: '', role: 'developer' as 'admin' | 'developer' | 'caller', saving: false });
  const [keys, setKeys] = useState<APIKey[]>([]), [showAllKeys, setShowAllKeys] = useState(isAdmin);
  const [kf, setKF] = useState({ name: '', tenant: activeTenant || 'default', scope: 'invoke' as '*' | 'manage' | 'invoke', allAgents: true, agents: [] as string[], customAgents: '', days: 90, saving: false });
  const [freshKey, setFreshKey] = useState<{ name: string; plaintext: string } | null>(null);
  const [freshKeyCopied, setFreshKeyCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);
  useEffect(() => () => { if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current); }, []);
  const handleCopyFreshKey = useCallback((plaintext: string) => {
    onCopy(plaintext);
    setFreshKeyCopied(true);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => setFreshKeyCopied(false), 2000);
  }, [onCopy]);
  const [users, setUsers] = useState<User[]>([]), [resetTarget, setResetTarget] = useState<User | null>(null), [resetPwd, setResetPwd] = useState('');
  const [showCreatePwd, setShowCreatePwd] = useState(false);
  const [showResetPwd, setShowResetPwd] = useState(false);
  const [uf, setUF] = useState({ username: '', display: '', password: '', role: 'member' as 'member' | 'admin', saving: false });
  const [pf, setPF] = useState({ old: '', next: '', confirm: '', saving: false });

  useEffect(() => { setSelectedSlug((p) => (tenants.some((tn) => tn.slug === p) ? p : activeTenant || 'default')); }, [activeTenant, tenants]);
  useEffect(() => { setKF((p) => ({ ...p, tenant: activeTenant || 'default' })); }, [activeTenant]);

  const selectedTenantObj = useMemo(() => tenants.find((tn) => tn.slug === selectedSlug) || tenants.find((tn) => tn.slug === activeTenant) || tenants[0] || null, [tenants, selectedSlug, activeTenant]);
  const canManageTenant = isAdmin || selectedTenantObj?.member_role === 'admin';
  const keyTargetRole = isAdmin ? 'admin' : tenants.find((tn) => tn.slug === kf.tenant)?.member_role || 'caller';
  const assignableUsers = useMemo(() => users.filter((u) => u.role !== 'admin'), [users]);

  useEffect(() => {
    if (keyTargetRole === 'caller' && kf.scope !== 'invoke') setKF((p) => ({ ...p, scope: 'invoke' }));
    else if (keyTargetRole === 'developer' && kf.scope === '*') setKF((p) => ({ ...p, scope: 'manage' }));
  }, [keyTargetRole, kf.scope]);

  const loadMembers = useCallback(async () => {
    if (!selectedSlug) return;
    setLoadingMembers(true);
    try { setMembers((await hubAPI.listTenantMembers(selectedSlug)).members ?? []); }
    catch (err) { onNotify(t('加载租户成员失败: {err}', 'Failed to load tenant members: {err}', { err: (err as Error).message }), 'err'); } finally { setLoadingMembers(false); }
  }, [selectedSlug, onNotify, t]);

  const loadKeys = useCallback(async () => {
    try { setKeys((await hubAPI.listAPIKeys(isAdmin && showAllKeys, isAdmin && showAllKeys ? undefined : activeTenant)).api_keys ?? []); }
    catch (err) { onNotify(t('加载 API Key 失败: {err}', 'Failed to load API keys: {err}', { err: (err as Error).message }), 'err'); }
  }, [isAdmin, showAllKeys, activeTenant, onNotify, t]);

  const loadUsers = useCallback(async () => {
    if (!isAdmin) return;
    try { setUsers((await hubAPI.listUsers()).users ?? []); } catch (err) { onNotify(t('加载用户列表失败: {err}', 'Failed to load users: {err}', { err: (err as Error).message }), 'err'); }
  }, [isAdmin, onNotify, t]);

  useEffect(() => { void loadKeys(); }, [loadKeys]);
  useEffect(() => { if (tab === 'tenants') { void loadMembers(); if (isAdmin) void loadUsers(); } else if (tab === 'users' && isAdmin) void loadUsers(); }, [tab, isAdmin, loadMembers, loadUsers]);

  const runConfirm = useCallback(async (opts: Parameters<typeof confirm>[0], fn: () => Promise<unknown>, okMsg: string, after?: () => void) => {
    if (!(await confirm(opts))) return;
    try { await fn(); onNotify(okMsg, 'ok'); after?.(); } catch (err) { onNotify(t('操作失败: {err}', 'Operation failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [confirm, onNotify, t]);

  const handleCreateTenant = async () => {
    const slug = tf.slug.trim().toLowerCase();
    if (!slug) return onNotify(t('请填写租户空间标识', 'Please enter a tenant slug'), 'err');
    setTF((p) => ({ ...p, saving: true }));
    try {
      const c = await hubAPI.createTenant({ slug, name: tf.name.trim() || slug, description: tf.desc.trim() });
      setTF({ slug: '', name: '', desc: '', saving: false }); onNotify(t('已创建租户空间「{name}」({slug})', 'Created tenant "{name}" ({slug})', { name: c.name, slug: c.slug }), 'ok'); onRefreshTenants(); setSelectedSlug(c.slug);
    } catch (err) { onNotify(t('创建租户失败: {err}', 'Failed to create tenant: {err}', { err: (err as Error).message }), 'err'); setTF((p) => ({ ...p, saving: false })); }
  };
  const handleAddMember = async () => {
    if (!selectedSlug || !mf.username.trim()) return onNotify(t('请选择或输入用户名', 'Please select or enter a username'), 'err');
    setMF((p) => ({ ...p, saving: true }));
    try {
      await hubAPI.upsertTenantMember(selectedSlug, { username: mf.username.trim(), role: mf.role });
      setMF((p) => ({ ...p, username: '', saving: false })); onNotify(t('租户成员已更新', 'Tenant member updated'), 'ok'); void loadMembers(); onRefreshTenants();
    } catch (err) { onNotify(t('添加成员失败: {err}', 'Failed to add member: {err}', { err: (err as Error).message }), 'err'); setMF((p) => ({ ...p, saving: false })); }
  };
  const handleCreateKey = async () => {
    if (!kf.name.trim()) return onNotify(t('请填写 API Key 名称', 'Please enter an API Key name'), 'err');
    let allowed = ['*'];
    if (!kf.allAgents) {
      const merged = [...new Set([...kf.agents, ...kf.customAgents.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean)])];
      if (!merged.length) return onNotify(t('请至少选择或填写一个允许调用的 Agent，或勾选「全部 Agent」', 'Select or enter at least one allowed Agent, or check "Allow access to all Agents"'), 'err');
      allowed = merged;
    }
    setKF((p) => ({ ...p, saving: true }));
    try {
      const res = await hubAPI.createAPIKey({ name: kf.name.trim(), tenant_id: kf.tenant, scopes: [kf.scope], allowed_agents: allowed, expires_in_days: kf.days });
      setFreshKey({ name: res.key.name, plaintext: res.plaintext });
      setFreshKeyCopied(false);
      setKF((p) => ({ ...p, name: '', agents: [], customAgents: '', allAgents: true, saving: false }));
      onNotify(t('API Key「{name}」已签发，请立即复制保存', 'API Key "{name}" created — copy and save it now', { name: res.key.name }), 'ok'); void loadKeys();
    } catch (err) { onNotify(t('签发失败: {err}', 'Failed to issue key: {err}', { err: (err as Error).message }), 'err'); setKF((p) => ({ ...p, saving: false })); }
  };
  const handleCreateUser = async () => {
    if (!uf.username.trim() || !uf.password) return onNotify(t('请填写用户名和初始密码', 'Please enter username and initial password'), 'err');
    setUF((p) => ({ ...p, saving: true }));
    try {
      const c = await hubAPI.createUser({ username: uf.username.trim(), display_name: uf.display.trim() || uf.username.trim(), password: uf.password, role: uf.role });
      setUF({ username: '', display: '', password: '', role: 'member', saving: false }); setShowCreatePwd(false); onNotify(t('已创建用户 {username}，并自动加入默认空间', 'Created user {username} and added to default tenant', { username: c.username }), 'ok'); void loadUsers(); onRefreshTenants();
    } catch (err) { onNotify(t('创建用户失败: {err}', 'Failed to create user: {err}', { err: (err as Error).message }), 'err'); setUF((p) => ({ ...p, saving: false })); }
  };
  const handleResetPwd = async () => {
    if (!resetTarget || resetPwd.length < 6) return onNotify(t('新密码长度至少 6 位', 'New password must be at least 6 characters'), 'err');
    try { await hubAPI.updateUser(resetTarget.id, { password: resetPwd }); onNotify(t('已重置 {username} 的密码', 'Reset password for {username}', { username: resetTarget.username }), 'ok'); setResetTarget(null); setResetPwd(''); }
    catch (err) { onNotify(t('重置失败: {err}', 'Failed to reset password: {err}', { err: (err as Error).message }), 'err'); }
  };
  const handleChangeOwnPwd = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pf.old || pf.next.length < 6) return onNotify(t('请输入当前密码与至少 6 位新密码', 'Enter current password and a new password (min 6 characters)'), 'err');
    if (pf.next !== pf.confirm) return onNotify(t('两次输入的新密码不一致', 'New passwords do not match'), 'err');
    setPF((p) => ({ ...p, saving: true }));
    try { await hubAPI.changePassword(pf.old, pf.next); setPF({ old: '', next: '', confirm: '', saving: false }); onNotify(t('密码已修改', 'Password updated'), 'ok'); }
    catch (err) { onNotify(t('修改失败: {err}', 'Failed to update password: {err}', { err: (err as Error).message }), 'err'); setPF((p) => ({ ...p, saving: false })); }
  };

  const keyCols = useMemo<ColumnDef<APIKey, unknown>[]>(() => [
    { id: 'name', header: t('密钥名称', 'Key Name'), accessorFn: (r) => `${r.name} ${r.key_prefix} ${r.username || ''} ${r.tenant_id || ''}`, cell: ({ row: { original: k } }) => <div><div className="font-semibold">{k.name}</div><div className="mt-0.5 font-mono text-[11px] text-slate-500">{k.key_prefix}••••••••{k.username ? ` · ${k.username}` : ''}</div></div> },
    { id: 'tenant', header: t('租户与 Agent 范围', 'Tenant & Agent Scope'), accessorFn: (r) => `${r.tenant_id || 'global'} ${(r.allowed_agents || ['*']).join(',')}`, cell: ({ row: { original: k } }) => { const ag = k.allowed_agents?.length ? k.allowed_agents : ['*']; return <div className="space-y-1"><Badge mono><Building2 className="h-3 w-3 text-blue-500" />{k.tenant_id || t('全局跨租户', 'Global (All Tenants)')}</Badge><div className="text-[11px] text-slate-500">{ag.includes('*') ? t('全部 Agent', 'All Agents') : t('仅限: {agents}', 'Only: {agents}', { agents: ag.join(', ') })}</div></div>; } },
    { id: 'scopes', header: t('权限级别', 'Permission'), accessorFn: (r) => (r.scopes || []).join(','), cell: ({ row: { original: k } }) => { const s = k.scopes || [], full = s.includes('*'), mg = !full && s.includes('manage'); return <Badge tone={full ? 'blue' : mg ? 'emerald' : 'violet'}>{full ? t('全部权限', 'Full Access') : mg ? t('开发管理', 'Manage') : t('仅调用', 'Invoke Only')}</Badge>; } },
    { id: 'status', header: t('状态', 'Status'), accessorFn: (r) => (r.revoked ? 'revoked' : 'active'), cell: ({ row: { original: k } }) => { const exp = k.expires_at ? new Date(k.expires_at).getTime() < Date.now() : false; return <Badge tone={k.revoked ? 'red' : exp ? 'amber' : 'emerald'}>{k.revoked ? t('已吊销', 'Revoked') : exp ? t('已过期', 'Expired') : t('生效中', 'Active')}</Badge>; } },
    { id: 'usage', header: t('最近使用 / 过期', 'Last Used / Expires'), enableSorting: false, cell: ({ row: { original: k } }) => <div className="font-mono text-[11px] text-slate-500"><div>{t('最近: {val}', 'Last used: {val}', { val: k.last_used_at ? formatTime(k.last_used_at, lang) : t('未使用', 'Never') })}</div><div>{t('过期: {val}', 'Expires: {val}', { val: k.expires_at ? formatTime(k.expires_at, lang) : t('永不过期', 'Never') })}</div></div> },
    {
      id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
      cell: ({ row: { original: k } }) => (
        <div className="flex items-center gap-1.5">
          {!k.revoked && <Btn variant="amberSoft" size="xs" onClick={() => void runConfirm({ title: t('吊销 API Key', 'Revoke API Key'), target: `${k.name} (${k.key_prefix}...)`, description: t('吊销后立即失效，不可恢复。', 'Takes effect immediately and cannot be undone.'), confirmText: t('确认吊销', 'Confirm Revoke') }, () => hubAPI.revokeAPIKey(k.id), t('已吊销 {name}', 'Revoked {name}', { name: k.name }), () => void loadKeys())}><Ban className="h-3 w-3" /> {t('吊销', 'Revoke')}</Btn>}
          <Btn variant="danger" size="icon" title={t('删除', 'Delete')} onClick={() => void runConfirm({ title: t('删除 API Key 记录', 'Delete API Key'), target: `${k.name} (${k.key_prefix}...)`, description: t('删除后立即失效。', 'Takes effect immediately.'), confirmText: t('确认删除', 'Confirm Delete') }, () => hubAPI.deleteAPIKey(k.id), t('已删除 {name}', 'Deleted {name}', { name: k.name }), () => void loadKeys())}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [loadKeys, runConfirm, lang, t]);

  const userCols = useMemo<ColumnDef<User, unknown>[]>(() => [
    { id: 'username', header: t('用户', 'User'), accessorFn: (r) => `${r.display_name} ${r.username}`, cell: ({ row: { original: u } }) => <div><div className="flex items-center gap-1.5 font-semibold"><span>{u.display_name || u.username}</span>{u.id === currentUser.id && <Badge>{t('当前', 'You')}</Badge>}</div><div className="mt-0.5 font-mono text-[11px] text-slate-500">{u.username}</div></div> },
    { id: 'role', header: t('平台角色', 'Platform Role'), accessorFn: (r) => r.role, cell: ({ row: { original: u } }) => <Badge tone={u.role === 'admin' ? 'blue' : 'slate'}>{u.role === 'admin' ? t('平台管理员', 'Platform Admin') : t('普通用户', 'Member')}</Badge> },
    { id: 'status', header: t('状态', 'Status'), accessorFn: (r) => (r.disabled ? 'disabled' : 'active'), cell: ({ row: { original: u } }) => <Badge tone={u.disabled ? 'red' : 'emerald'}>{u.disabled ? t('已停用', 'Disabled') : t('正常', 'Active')}</Badge> },
    { id: 'created_at', header: t('创建时间', 'Created At'), accessorFn: (r) => r.created_at || '', cell: ({ row }) => <span className="font-mono text-xs text-slate-500">{formatTime(row.original.created_at, lang)}</span> },
    {
      id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
      cell: ({ row: { original: u } }) => (
        <div className="flex items-center gap-1.5">
          <Btn size="xs" onClick={() => { setResetTarget(u); setResetPwd(''); }}>{t('重置密码', 'Reset Password')}</Btn>
          {u.id !== currentUser.id && <>
            <Btn size="xs" onClick={async () => { try { await hubAPI.updateUser(u.id, { disabled: !u.disabled }); onNotify(u.disabled ? t('已启用 {name}', 'Enabled {name}', { name: u.username }) : t('已停用 {name}', 'Disabled {name}', { name: u.username }), 'ok'); void loadUsers(); } catch (e) { onNotify(t('操作失败: {err}', 'Operation failed: {err}', { err: (e as Error).message }), 'err'); } }}>{u.disabled ? t('启用', 'Enable') : t('停用', 'Disable')}</Btn>
            <Btn variant="danger" size="icon" title={t('删除用户', 'Delete User')} onClick={() => void runConfirm({ title: t('删除用户账号', 'Delete User Account'), target: `${u.display_name} (${u.username})`, description: t('将同时清除其会话和 API Key。', 'All sessions and API keys for this user will also be removed.'), confirmText: t('确认删除', 'Confirm Delete') }, () => hubAPI.deleteUser(u.id), t('已删除用户 {name}', 'Deleted user {name}', { name: u.username }), () => void loadUsers())}><Trash2 className="h-3.5 w-3.5" /></Btn>
          </>}
        </div>
      ),
    },
  ], [currentUser.id, loadUsers, onNotify, runConfirm, lang, t]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className="shrink-0 border-b border-slate-200 bg-white px-7 pt-4 dark:border-zinc-800 dark:bg-zinc-950">
        <div className="flex items-center justify-between gap-4">
          <div className="flex items-center gap-2.5"><h1 className="text-[17px] font-semibold tracking-tight">{t('租户与密钥', 'Tenants & Keys')}</h1><Badge><Shield className="h-3 w-3 text-blue-600" />{currentUser.display_name || currentUser.username} · {isAdmin ? t('平台管理员', 'Platform Admin') : t('成员', 'Member')}</Badge></div>
          <Btn onClick={() => { onRefreshTenants(); void loadKeys(); if (tab === 'tenants') void loadMembers(); if (isAdmin) void loadUsers(); }}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
        </div>
        <Tabs variant="underline" value={tab} onChange={setTab} items={[
          { id: 'tenants', label: t('租户空间', 'Tenants'), badge: tenants.length, icon: Building2 },
          { id: 'keys', label: 'API Key', badge: keys.length, icon: KeyRound },
          { id: 'webhooks', label: t('回调通知', 'Webhooks'), badge: webhookCount, icon: Bell },
          ...(isAdmin ? [{ id: 'users' as const, label: t('用户管理', 'Users'), badge: users.length || undefined, icon: Users }] : []),
          { id: 'password', label: t('修改密码', 'Password'), icon: Lock },
        ]} />
      </header>

      <div className="flex-1 overflow-y-auto px-7 py-6">
        {tab === 'tenants' && (
          <div className="space-y-6">
            {isAdmin && (
              <div className={`${CLS.card} p-5`}>
                <h3 className="mb-3 text-sm font-semibold">{t('创建租户空间', 'Create Tenant')}</h3>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-[1fr_1.2fr_1.5fr_auto] md:items-end">
                  <Field label={t('空间标识', 'Tenant Slug')}><input value={tf.slug} onChange={(e) => setTF((p) => ({ ...p, slug: e.target.value }))} placeholder="team-infra" className={`${CLS.input} font-mono`} /></Field>
                  <Field label={t('显示名称', 'Display Name')}><input value={tf.name} onChange={(e) => setTF((p) => ({ ...p, name: e.target.value }))} placeholder={t('基础架构组', 'Infrastructure Team')} className={CLS.input} /></Field>
                  <Field label={t('说明（可选）', 'Description (optional)')}><input value={tf.desc} onChange={(e) => setTF((p) => ({ ...p, desc: e.target.value }))} placeholder={t('独立网关、工作区与实例隔离空间', 'Isolated gateways, workspaces, and instances')} className={CLS.input} /></Field>
                  <Btn variant="primary" disabled={tf.saving} onClick={() => void handleCreateTenant()}><Plus className="h-3.5 w-3.5" /> {tf.saving ? t('创建中...', 'Creating...') : t('新建空间', 'Create Tenant')}</Btn>
                </div>
              </div>
            )}
            <div className="grid grid-cols-1 gap-5 lg:grid-cols-[340px_1fr]">
              <div className="space-y-2.5">
                {tenants.map((tn) => {
                  const selected = tn.slug === selectedSlug, cur = tn.slug === activeTenant, cnt = tn.member_count ?? 0;
                  return (
                    <div key={tn.id} onClick={() => setSelectedSlug(tn.slug)} className={`cursor-pointer rounded-xl border p-4 transition ${selected ? 'border-blue-400 bg-blue-50/40 shadow-xs dark:border-blue-500/50 dark:bg-blue-500/10' : 'border-slate-200 bg-white hover:border-slate-300 dark:border-zinc-800 dark:bg-zinc-900'}`}>
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0"><div className="flex items-center gap-1.5"><span className="truncate text-sm font-semibold">{tn.name}</span>{cur && <Badge tone="blue">{t('当前', 'Active')}</Badge>}</div><div className="mt-0.5 font-mono text-[11px] text-slate-500">atespace: {tn.slug}</div></div>
                        <Badge>{roleLabel(tn.member_role || 'developer')}</Badge>
                      </div>
                      {tn.description && <p className="mt-2 text-xs text-slate-500 dark:text-zinc-400">{tn.description}</p>}
                      <div className="mt-3 flex items-center justify-between border-t border-slate-100 pt-2.5 text-[11px] text-slate-500 dark:border-zinc-800">
                        <span>{cnt === 1 ? t('{n} 名成员', '{n} member', { n: cnt }) : t('{n} 名成员', '{n} members', { n: cnt })}</span>
                        <div className="flex items-center gap-1.5">
                          {!cur && <Btn size="xs" onClick={(e) => { e.stopPropagation(); onSelectTenant(tn.slug); }}><ArrowRightLeft className="h-3 w-3" /> {t('切换', 'Switch')}</Btn>}
                          {isAdmin && !tn.is_default && <Btn variant="danger" size="icon" title={t('删除租户', 'Delete Tenant')} onClick={(e) => { e.stopPropagation(); void runConfirm({ title: t('删除租户空间', 'Delete Tenant'), target: `${tn.name} (${tn.slug})`, description: t('将删除该租户及其成员配置，操作不可撤销。', 'This will permanently delete the tenant and its member bindings.'), confirmText: t('确认删除', 'Confirm Delete') }, () => hubAPI.deleteTenant(tn.slug), t('已删除租户空间 {slug}', 'Deleted tenant {slug}', { slug: tn.slug }), () => { if (activeTenant === tn.slug) onSelectTenant('default'); onRefreshTenants(); }); }}><Trash2 className="h-3 w-3" /></Btn>}
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>

              <div className={`${CLS.card} p-5`}>
                <div className="mb-4"><h3 className="text-sm font-semibold">{t('空间成员 · {name}', 'Members · {name}', { name: selectedTenantObj?.name || selectedSlug })}</h3><div className="mt-0.5 text-[11px] text-slate-500">{t('空间管理员可管理成员和密钥；开发者可创建/修改 Agent、工作区与网关；调用者仅可调试与调用。', 'Tenant Admins manage members and keys; Developers manage Agents, workspaces, and gateways; Callers can only debug and invoke.')}</div></div>
                {canManageTenant && (
                  <div className={`${CLS.subcard} mb-4 grid grid-cols-1 gap-2.5 p-3 md:grid-cols-[1.5fr_1fr_auto] md:items-end`}>
                    <Field label={t('添加 / 更新成员', 'Add / Update Member')}>
                      {isAdmin && users.length > 0 ? (
                        <Select
                          value={mf.username}
                          onChange={(username) => setMF((p) => ({ ...p, username }))}
                          searchable
                          placeholder={assignableUsers.length > 0 ? t('选择平台用户...', 'Select a user...') : t('暂无普通用户可添加', 'No member users available')}
                          emptyText={t('暂无可添加的普通用户', 'No regular users available')}
                          options={assignableUsers.map((u) => ({
                            value: u.username,
                            label: `${u.display_name || u.username} (${u.username})`,
                            searchText: `${u.display_name || ''} ${u.username}`,
                          }))}
                        />
                      ) : (
                        <input value={mf.username} onChange={(e) => setMF((p) => ({ ...p, username: e.target.value }))} placeholder={t('输入用户名', 'Enter username')} className={`${CLS.input} font-mono`} />
                      )}
                    </Field>
                    <Field label={t('空间角色', 'Tenant Role')}>
                      <Select
                        value={mf.role}
                        onChange={(role) => setMF((p) => ({ ...p, role }))}
                        searchable={false}
                        options={[
                          { value: 'developer', label: t('开发者', 'Developer') },
                          { value: 'caller', label: t('仅调用者', 'Caller Only') },
                          { value: 'admin', label: t('空间管理员', 'Tenant Admin') },
                        ]}
                      />
                    </Field>
                    <Btn variant="primary" disabled={mf.saving} onClick={() => void handleAddMember()}><UserPlus className="h-3.5 w-3.5" /> {mf.saving ? t('保存中...', 'Saving...') : t('添加成员', 'Add Member')}</Btn>
                  </div>
                )}
                {loadingMembers ? <Spinner label={t('加载成员中...', 'Loading members...')} className="py-10" /> : !members.length ? <div className="py-10 text-center text-xs text-slate-400">{t('暂无成员', 'No members yet')}</div> : (
                  <div className="divide-y divide-slate-100 dark:divide-zinc-800">
                    {members.map((m) => {
                      const isPlatformAdminMember = m.user_role === 'admin';
                      return (
                        <div key={m.user_id} className="flex items-center justify-between gap-3 py-2.5 text-xs">
                          <div><div className="font-semibold">{m.display_name || m.username}<span className="ml-1.5 font-mono text-[11px] font-normal text-slate-500">{m.username}</span></div><div className="text-[11px] text-slate-400">{t('加入时间：{time}', 'Joined: {time}', { time: formatTime(m.created_at, lang) })}</div></div>
                          <div className="flex items-center gap-2">
                            {isPlatformAdminMember ? (
                              <Badge tone="blue">{t('平台管理员', 'Platform Admin')}</Badge>
                            ) : canManageTenant ? (
                              <>
                                <Select
                                  size="xs"
                                  searchable={false}
                                  align="right"
                                  menuMinWidth={128}
                                  className="w-28"
                                  value={m.role}
                                  onChange={async (nextRole) => {
                                    try {
                                      await hubAPI.upsertTenantMember(m.tenant_id, { user_id: m.user_id, role: nextRole });
                                      onNotify(t('已更新 {user} 角色为 {role}', 'Updated {user} role to {role}', { user: m.username, role: roleLabel(nextRole) }), 'ok');
                                      void loadMembers();
                                    } catch (err) {
                                      onNotify(t('更新失败: {err}', 'Update failed: {err}', { err: (err as Error).message }), 'err');
                                    }
                                  }}
                                  options={[
                                    { value: 'admin', label: t('空间管理员', 'Tenant Admin') },
                                    { value: 'developer', label: t('开发者', 'Developer') },
                                    { value: 'caller', label: t('调用者', 'Caller') },
                                  ]}
                                />
                                <Btn variant="danger" size="icon" title={t('移除成员', 'Remove Member')} onClick={() => void runConfirm({ title: t('移除租户成员', 'Remove Tenant Member'), target: `${m.display_name || m.username} (${m.username})`, description: t('移除后该用户将无法访问租户「{slug}」内资源。', 'This user will lose access to resources in tenant "{slug}".', { slug: selectedSlug }), confirmText: t('确认移除', 'Confirm Remove') }, () => hubAPI.deleteTenantMember(m.tenant_id, m.user_id), t('已移除 {user}', 'Removed {user}', { user: m.username }), () => { void loadMembers(); onRefreshTenants(); })}><Trash2 className="h-3.5 w-3.5" /></Btn>
                              </>
                            ) : (
                              <Badge>{roleLabel(m.role)}</Badge>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>
          </div>
        )}

        {tab === 'keys' && (
          <div className="space-y-6">
            {freshKey && (
              <div className="rounded-xl border border-emerald-200 bg-emerald-50/80 p-4 text-xs dark:border-emerald-500/30 dark:bg-emerald-950/30">
                <div className="flex items-center justify-between gap-2"><span className="flex items-center gap-2 font-semibold text-emerald-800 dark:text-emerald-200"><CheckCircle2 className="h-4 w-4" />{t('已创建「{name}」，明文仅显示一次', 'Created "{name}" — plaintext is shown only once', { name: freshKey.name })}</span><button type="button" onClick={() => setFreshKey(null)} className="text-emerald-700"><X className="h-4 w-4" /></button></div>
                <div className="mt-2.5 flex items-center gap-2 rounded-lg border border-emerald-200 bg-white px-3 py-2 font-mono text-xs dark:border-emerald-500/30 dark:bg-zinc-950"><span className="min-w-0 flex-1 select-all break-all">{freshKey.plaintext}</span><Btn variant="emerald" size="xs" onClick={() => handleCopyFreshKey(freshKey.plaintext)}>{freshKeyCopied ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />} {freshKeyCopied ? t('已复制', 'Copied') : t('复制密钥', 'Copy Key')}</Btn></div>
              </div>
            )}
            <div className={`${CLS.card} p-5`}>
              <div className="mb-3 flex items-center justify-between">
                <h3 className="text-sm font-semibold">{t('签发细粒度 API Key', 'Issue Scoped API Key')}</h3>
                {isAdmin && <Checkbox checked={showAllKeys} onChange={setShowAllKeys} label={t('显示所有租户与用户的密钥', 'Show keys across all tenants and users')} className="text-slate-600 dark:text-zinc-400" />}
              </div>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
                <Field label={t('密钥名称', 'Key Name')}><input value={kf.name} onChange={(e) => setKF((p) => ({ ...p, name: e.target.value }))} placeholder={t('如：ci-code-review-key', 'e.g. ci-code-review-key')} className={CLS.input} /></Field>
                <Field label={t('绑定租户空间', 'Tenant Scope')}>
                  <Select
                    value={kf.tenant}
                    onChange={(tenant) => setKF((p) => ({ ...p, tenant }))}
                    options={[
                      ...(isAdmin ? [{ value: '', label: t('全局跨租户（仅平台管理员）', 'Global / All Tenants (Platform Admin only)') }] : []),
                      ...tenants.map((tn) => ({ value: tn.slug, label: `${tn.name} (${tn.slug})`, searchText: `${tn.name} ${tn.slug}` })),
                    ]}
                  />
                </Field>
                <Field label={t('权限级别', 'Permission Scope')}>
                  <Select
                    value={kf.scope}
                    onChange={(scope) => setKF((p) => ({ ...p, scope }))}
                    searchable={false}
                    options={[
                      { value: 'invoke' as const, label: t('仅调用', 'Invoke Only') },
                      ...((keyTargetRole === 'developer' || keyTargetRole === 'admin') ? [{ value: 'manage' as const, label: t('开发管理', 'Manage') }] : []),
                      ...(keyTargetRole === 'admin' ? [{ value: '*' as const, label: t('全部权限', 'Full Access') }] : []),
                    ]}
                  />
                </Field>
                <Field label={t('有效期', 'Expiration')}>
                  <Select
                    value={String(kf.days)}
                    onChange={(days) => setKF((p) => ({ ...p, days: Number(days) }))}
                    searchable={false}
                    options={[
                      { value: '30', label: t('30 天', '30 days') },
                      { value: '90', label: t('90 天', '90 days') },
                      { value: '365', label: t('365 天', '365 days') },
                      { value: '0', label: t('永不过期', 'Never') },
                    ]}
                  />
                </Field>
              </div>
              <div className="mt-3 flex flex-wrap items-center justify-between gap-3 border-t border-slate-100 pt-3 dark:border-zinc-800">
                <div className="flex flex-wrap items-center gap-3 text-xs">
                  <Checkbox checked={kf.allAgents} onChange={(allAgents) => setKF((p) => ({ ...p, allAgents }))} label={t('允许访问该空间下全部 Agent', 'Allow access to all Agents in this tenant')} className="font-medium" />
                  {!kf.allAgents && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {kf.tenant === activeTenant && tasks.map((task) => <ToggleChip key={task.metadata.name} active={kf.agents.includes(task.metadata.name)} label={task.metadata.name} className="font-mono" onClick={() => setKF((p) => ({ ...p, agents: toggleItem(p.agents, task.metadata.name) }))} />)}
                      <input value={kf.customAgents} onChange={(e) => setKF((p) => ({ ...p, customAgents: e.target.value }))} placeholder={t('或手动输入 Agent 名（逗号分隔）', 'Or enter Agent names (comma-separated)')} className={`${CLS.input} w-56 font-mono`} />
                    </div>
                  )}
                </div>
                <Btn variant="primary" disabled={kf.saving} onClick={() => void handleCreateKey()}><Plus className="h-3.5 w-3.5" /> {kf.saving ? t('签发中...', 'Creating...') : t('创建 Key', 'Create Key')}</Btn>
              </div>
            </div>
            <DataTable data={keys} columns={keyCols} emptyText={t('暂无 API Key', 'No API keys yet')} />
          </div>
        )}

        {tab === 'users' && isAdmin && (
          <div className="space-y-6">
            <form autoComplete="off" onSubmit={(e) => { e.preventDefault(); void handleCreateUser(); }} className={`${CLS.card} p-5`}>
              <h3 className="mb-3 text-sm font-semibold">{t('创建新用户', 'Create User')}</h3>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-5 md:items-end">
                <Field label={t('用户名', 'Username')}><input name="new-user-account" autoComplete="off" value={uf.username} onChange={(e) => setUF((p) => ({ ...p, username: e.target.value }))} placeholder={t('zhangsan', 'alice')} className={`${CLS.input} font-mono`} /></Field>
                <Field label={t('显示名', 'Display Name')}><input name="new-user-display" autoComplete="off" value={uf.display} onChange={(e) => setUF((p) => ({ ...p, display: e.target.value }))} placeholder={t('张三', 'Alice')} className={CLS.input} /></Field>
                <Field label={t('初始密码', 'Initial Password')}>
                  <div className="relative">
                    <input name="new-user-initial-password" type={showCreatePwd ? 'text' : 'password'} autoComplete="new-password" value={uf.password} onChange={(e) => setUF((p) => ({ ...p, password: e.target.value }))} placeholder={t('至少 6 位', 'Min 6 characters')} className={`${CLS.input} pr-8`} />
                    <button type="button" tabIndex={-1} onClick={() => setShowCreatePwd((v) => !v)} aria-label={showCreatePwd ? t('隐藏密码', 'Hide password') : t('显示密码', 'Show password')} className="absolute top-1/2 right-1.5 grid h-6 w-6 -translate-y-1/2 place-items-center rounded text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">
                      {showCreatePwd ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                    </button>
                  </div>
                </Field>
                <Field label={t('平台角色', 'Platform Role')}>
                  <Select
                    value={uf.role}
                    onChange={(role) => setUF((p) => ({ ...p, role }))}
                    searchable={false}
                    options={[
                      { value: 'member', label: t('普通用户', 'Member') },
                      { value: 'admin', label: t('平台管理员', 'Platform Admin') },
                    ]}
                  />
                </Field>
                <Btn type="submit" variant="primary" disabled={uf.saving}><Plus className="h-3.5 w-3.5" /> {uf.saving ? t('创建中...', 'Creating...') : t('创建用户', 'Create User')}</Btn>
              </div>
            </form>
            <DataTable data={users} columns={userCols} emptyText={t('暂无用户', 'No users yet')} />
            <Modal open={Boolean(resetTarget)} size="md" title={t('重置密码 · {user}', 'Reset Password · {user}', { user: resetTarget?.username || '' })} onClose={() => { setResetTarget(null); setResetPwd(''); setShowResetPwd(false); }} footer={<><Btn onClick={() => { setResetTarget(null); setResetPwd(''); setShowResetPwd(false); }}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" onClick={() => void handleResetPwd()}>{t('确认重置', 'Reset Password')}</Btn></>}>
              <Field label={t('新密码', 'New Password')}>
                <div className="relative">
                  <input name="reset-user-password" type={showResetPwd ? 'text' : 'password'} autoComplete="new-password" autoFocus value={resetPwd} onChange={(e) => setResetPwd(e.target.value)} placeholder={t('至少 6 位', 'Min 6 characters')} className={`${CLS.input} pr-8`} />
                  <button type="button" tabIndex={-1} onClick={() => setShowResetPwd((v) => !v)} aria-label={showResetPwd ? t('隐藏密码', 'Hide password') : t('显示密码', 'Show password')} className="absolute top-1/2 right-1.5 grid h-6 w-6 -translate-y-1/2 place-items-center rounded text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">
                    {showResetPwd ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  </button>
                </div>
              </Field>
            </Modal>
          </div>
        )}

        {tab === 'webhooks' && (
          <WebhooksTab key={activeTenant} tasks={tasks} canManage={canManageWebhooks} onNotify={onNotify} onCountChange={setWebhookCount} />
        )}

        {tab === 'password' && (
          <form onSubmit={(e) => void handleChangeOwnPwd(e)} className={`${CLS.card} max-w-md space-y-4 p-5`}>
            <h3 className="text-sm font-semibold">{t('修改登录密码', 'Change Password')}</h3>
            <Field label={t('当前密码', 'Current Password')}><input type="password" autoComplete="current-password" value={pf.old} onChange={(e) => setPF((p) => ({ ...p, old: e.target.value }))} className={CLS.input} /></Field>
            <Field label={t('新密码', 'New Password')}><input type="password" autoComplete="new-password" value={pf.next} onChange={(e) => setPF((p) => ({ ...p, next: e.target.value }))} placeholder={t('至少 6 位', 'Min 6 characters')} className={CLS.input} /></Field>
            <Field label={t('确认新密码', 'Confirm New Password')}><input type="password" autoComplete="new-password" value={pf.confirm} onChange={(e) => setPF((p) => ({ ...p, confirm: e.target.value }))} className={CLS.input} /></Field>
            <div className="flex justify-end pt-1"><Btn type="submit" variant="primary" disabled={pf.saving}>{pf.saving ? t('保存中...', 'Saving...') : t('更新密码', 'Update Password')}</Btn></div>
          </form>
        )}
      </div>
    </div>
  );
}
