import { useCallback, useEffect, useState } from 'react';
import { Globe, Loader2, Lock, Pencil, Plus, RefreshCw, SlidersHorizontal, Sparkles, Trash2 } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { Badge, Btn, CLS, EmptyState, Field, KVEditor, Modal, SearchInput, Spinner, ToggleChip, toggleItem, type KVRow } from '../components/ui';
import { hubAPI } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AgentTemplate, EnvProfile, EnvVarEntry } from '../types/api';

const EMPTY_ROW: KVRow = { key: '', value: '', secret: false, hasValue: false };
const INIT_FORM = { id: '', name: '', description: '', autoInject: false, enabled: true, isShared: false, targetRunners: [] as string[], entries: [EMPTY_ROW] as KVRow[] };

export function EnvProfilesPage({ templates, isAdmin, canManage, embedded = false, onNotify }: {
  templates: AgentTemplate[]; isAdmin: boolean; canManage: boolean; embedded?: boolean; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [profiles, setProfiles] = useState<EnvProfile[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [modalOpen, setModalOpen] = useState(false);
  const [f, setF] = useState(INIT_FORM);
  const [saving, setSaving] = useState(false);
  const patch = (p: Partial<typeof f> | ((prev: typeof f) => Partial<typeof f>)) =>
    setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) }));

  const loadProfiles = useCallback(async () => {
    setLoading(true);
    try { setProfiles((await hubAPI.listEnvProfiles()).env_profiles || []); }
    catch (err) { onNotify(t('加载环境变量配置集失败: {err}', 'Failed to load env profiles: {err}', { err: (err as Error).message }), 'err'); }
    finally { setLoading(false); }
  }, [onNotify, t]);

  useEffect(() => { void loadProfiles(); }, [loadProfiles]);

  const openModal = (p?: EnvProfile) => {
    setF(p ? {
      id: p.id, name: p.name, description: p.description || '', autoInject: Boolean(p.auto_inject),
      enabled: p.enabled !== false, isShared: Boolean(p.is_shared), targetRunners: p.target_runners || [],
      entries: p.entries?.length ? p.entries.map((e) => ({ key: e.key, value: e.secret ? '' : e.value || '', secret: Boolean(e.secret), hasValue: Boolean(e.has_value || e.value) })) : [EMPTY_ROW],
    } : INIT_FORM);
    setModalOpen(true);
  };

  const handleSave = async () => {
    const cleanEntries: EnvVarEntry[] = f.entries.map((e) => ({ key: e.key.trim(), value: e.value, secret: Boolean(e.secret) })).filter((e) => e.key);
    if (!f.name.trim()) return onNotify(t('请填写配置集名称', 'Please enter a profile name'), 'err');
    if (!cleanEntries.length) return onNotify(t('请至少添加一条环境变量', 'Please add at least one environment variable'), 'err');
    setSaving(true);
    try {
      await hubAPI.upsertEnvProfile({
        id: f.id || undefined, name: f.name.trim(), description: f.description.trim(), entries: cleanEntries,
        auto_inject: f.autoInject, target_runners: f.targetRunners, enabled: f.enabled, is_shared: isAdmin ? f.isShared : false,
      });
      setModalOpen(false);
      onNotify(t('环境变量配置集「{name}」已保存', 'Env profile "{name}" saved', { name: f.name.trim() }), 'ok');
      void loadProfiles();
    } catch (err) { onNotify(t('保存失败: {err}', 'Save failed: {err}', { err: (err as Error).message }), 'err'); }
    finally { setSaving(false); }
  };

  const handleDelete = async (p: EnvProfile) => {
    if (!(await confirm({ title: t('删除环境变量配置集', 'Delete Env Profile'), target: p.name, description: t('删除后新建实例将不再注入该配置集中的变量，已运行实例不受影响。', 'New instances will no longer receive these variables. Running instances are unaffected.'), confirmText: t('确认删除', 'Delete') }))) return;
    try { await hubAPI.deleteEnvProfile(p.id); onNotify(t('已删除配置集「{name}」', 'Deleted env profile "{name}"', { name: p.name }), 'ok'); void loadProfiles(); }
    catch (err) { onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  };

  const q = search.trim().toLowerCase();
  const filtered = q ? profiles.filter((p) => `${p.name} ${p.description || ''} ${p.entries.map((e) => e.key).join(' ')}`.toLowerCase().includes(q)) : profiles;
  const autoCount = profiles.filter((p) => p.enabled && p.auto_inject).length;

  return (
    <div className={embedded ? 'space-y-4' : 'flex h-full flex-col overflow-hidden'}>
      {!embedded ? (
        <header className={CLS.header}>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <div className="flex items-center gap-2.5">
                <h1 className="text-[17px] font-semibold tracking-tight">{t('环境变量注入', 'Env Profiles')}</h1>
                <Badge mono>{t('{count} 组', '{count} profiles', { count: profiles.length })}</Badge>
                {autoCount > 0 && <Badge tone="emerald"><Sparkles className="h-3 w-3" /> {t('{count} 组全局自动注入', '{count} auto-injected', { count: autoCount })}</Badge>}
              </div>
              <p className="mt-1 text-xs text-slate-500 dark:text-zinc-400">{t('集中管理租户与全局环境变量，支持敏感值脱敏存储、按运行时自动注入或在部署实例时挂载。', 'Manage tenant and global environment variables with secret masking, runtime-scoped auto-injection, or attach on deploy.')}</p>
            </div>
            <div className="flex items-center gap-2">
              <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称或变量键...', 'Search by name or variable key...')} className="w-52" />
              <Btn onClick={() => void loadProfiles()}><RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}</Btn>
              {canManage && <Btn variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" /> {t('新建配置集', 'New Profile')}</Btn>}
            </div>
          </div>
        </header>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称或变量键...', 'Search by name or variable key...')} className="w-56" />
            <Badge mono>{t('{count} 组', '{count} profiles', { count: profiles.length })}</Badge>
            {autoCount > 0 && <Badge tone="emerald"><Sparkles className="h-3 w-3" /> {t('{count} 组自动注入', '{count} auto-injected', { count: autoCount })}</Badge>}
          </div>
          <div className="flex items-center gap-2">
            <Btn onClick={() => void loadProfiles()}><RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}</Btn>
            {canManage && <Btn variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" /> {t('新建配置集', 'New Profile')}</Btn>}
          </div>
        </div>
      )}

      <div className={embedded ? '' : 'flex-1 overflow-y-auto px-7 py-6'}>
        {loading && !profiles.length ? <Spinner label={t('正在加载环境变量配置集...', 'Loading env profiles...')} className="py-20" /> : !filtered.length ? (
          <EmptyState
            icon={<SlidersHorizontal className="h-5 w-5" />}
            title={q ? t('没有匹配的环境变量配置集', 'No matching env profiles') : t('尚未配置环境变量注入集', 'No env profiles yet')}
            desc={t('将微服务地址、运行开关或敏感令牌沉淀为可复用配置集，支持对敏感字段自动脱敏并在部署 Agent 实例时自动或按需注入沙箱。', 'Bundle service endpoints, feature flags, or secret tokens into reusable profiles with automatic secret masking and auto or on-demand sandbox injection.')}
            action={canManage && !q && <Btn variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" /> {t('新建配置集', 'New Profile')}</Btn>}
          />
        ) : (
          <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
            {filtered.map((p) => {
              const editable = canManage && (!p.is_shared || isAdmin);
              return (
                <div key={p.id} className={`${CLS.card} flex flex-col p-4 ${p.enabled ? '' : 'opacity-65'}`}>
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="truncate text-sm font-semibold">{p.name}</h3>
                        <Badge tone={p.auto_inject ? 'emerald' : 'slate'}>{p.auto_inject ? <><Sparkles className="h-2.5 w-2.5" /> {t('自动注入', 'Auto-inject')}</> : t('按需挂载', 'On-demand')}</Badge>
                        {p.is_shared && <Badge tone="blue"><Globe className="h-2.5 w-2.5" /> {t('全局共享', 'Global')}</Badge>}
                        {!p.enabled && <Badge tone="amber">{t('已停用', 'Disabled')}</Badge>}
                      </div>
                      {p.description && <p className="mt-1 text-xs text-slate-500 dark:text-zinc-400">{p.description}</p>}
                    </div>
                    {editable && (
                      <div className="flex shrink-0 gap-1">
                        <Btn variant="ghost" size="icon" title={t('编辑', 'Edit')} onClick={() => openModal(p)}><Pencil className="h-3.5 w-3.5" /></Btn>
                        <Btn variant="ghost" size="icon" title={t('删除', 'Delete')} className="hover:bg-red-50 hover:text-red-600" onClick={() => void handleDelete(p)}><Trash2 className="h-3.5 w-3.5" /></Btn>
                      </div>
                    )}
                  </div>
                  <div className="mt-3 flex flex-wrap gap-1.5">
                    {p.entries.map((e) => (
                      <span key={e.key} className="inline-flex items-center gap-1.5 rounded-md border border-slate-200 bg-slate-50 px-2 py-1 font-mono text-[11px] dark:border-zinc-800 dark:bg-zinc-950">
                        {e.secret && <Lock className="h-2.5 w-2.5 text-amber-600 dark:text-amber-400" />}
                        <span className="font-semibold text-slate-800 dark:text-zinc-200">{e.key}</span>
                        <span className="text-slate-400">=</span>
                        <span className="max-w-[180px] truncate text-slate-500 dark:text-zinc-400">{e.secret ? '••••••••' : e.value || '""'}</span>
                      </span>
                    ))}
                  </div>
                  <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-2.5 text-[11px] text-slate-400 dark:border-zinc-800/80">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span>{t('适用运行时：', 'Target runtimes:')}</span>
                      {p.target_runners?.length ? p.target_runners.map((r) => <Badge key={r} mono>{r}</Badge>) : <span className="text-slate-500">{t('全部运行时', 'All runtimes')}</span>}
                    </div>
                    <span className="font-mono">{p.id}</span>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      <Modal open={modalOpen} size="2xl" title={f.id ? t('编辑环境变量配置集', 'Edit Env Profile') : t('新建环境变量配置集', 'New Env Profile')} onClose={() => setModalOpen(false)} footer={<><Btn onClick={() => setModalOpen(false)}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={saving} onClick={() => void handleSave()}>{saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t('保存配置集', 'Save Profile')}</Btn></>}>
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('配置集名称', 'Profile Name')}><input value={f.name} onChange={(e) => patch({ name: e.target.value })} placeholder={t('如：生产微服务配置', 'e.g. Prod Microservices')} className={CLS.input} /></Field>
            <Field label={t('说明', 'Description')}><input value={f.description} onChange={(e) => patch({ description: e.target.value })} placeholder={t('用途说明，可选', 'Optional description')} className={CLS.input} /></Field>
          </div>
          <Field label={t('环境变量键值对', 'Environment Variables')} hint={t('禁止覆盖平台保留键如 AX_*、AI_*、AGENT_*、OPENAI_API_KEY、ANTHROPIC_API_KEY。', 'Reserved platform keys (AX_*, AI_*, AGENT_*, OPENAI_API_KEY, ANTHROPIC_API_KEY) cannot be overridden.')}>
            <KVEditor rows={f.entries} onChange={(entries) => patch({ entries })} keyPlaceholder="ENV_KEY" valPlaceholder={t('变量值', 'Value')} secretToggle addLabel={t('添加变量', 'Add Variable')} />
          </Field>
          <div className={`${CLS.subcard} space-y-2.5 p-3.5`}>
            {[
              { key: 'autoInject', label: t('新建实例时自动注入', 'Auto-inject on new instances'), desc: t('开启后，符合运行时范围的新建 Agent 实例无需手动勾选即可自动注入本配置集。', 'When enabled, new Agent instances matching the target runtimes automatically receive this profile.'), val: f.autoInject, set: (v: boolean) => patch({ autoInject: v }), show: true },
              { key: 'enabled', label: t('启用状态', 'Enabled'), desc: '', val: f.enabled, set: (v: boolean) => patch({ enabled: v }), show: true },
              { key: 'isShared', label: t('全局共享给所有租户', 'Share globally across all tenants'), desc: t('仅管理员可设置；未勾选时仅在当前租户内可见。', 'Admin only; otherwise visible only within the current tenant.'), val: f.isShared, set: (v: boolean) => patch({ isShared: v }), show: isAdmin },
            ].filter((x) => x.show).map((row, i) => (
              <label key={row.key} className={`flex cursor-pointer items-center justify-between gap-3 ${i > 0 ? 'border-t border-slate-200/70 pt-2.5 dark:border-zinc-800' : ''}`}>
                <div>
                  <div className="text-xs font-medium text-slate-800 dark:text-zinc-200">{row.label}</div>
                  {row.desc && <div className="text-[11px] text-slate-500 dark:text-zinc-400">{row.desc}</div>}
                </div>
                <input type="checkbox" checked={row.val} onChange={(e) => row.set(e.target.checked)} className={CLS.checkbox} />
              </label>
            ))}
          </div>
          <Field label={t('限定适用运行时，不选表示全部运行时生效', 'Restrict to specific runtimes (leave empty for all)')}>
            <div className="flex flex-wrap gap-1.5">
              {templates.map((tpl) => <ToggleChip key={tpl.id} active={f.targetRunners.includes(tpl.id)} label={tpl.name.split(' (')[0]} onClick={() => patch((p) => ({ targetRunners: toggleItem(p.targetRunners, tpl.id) }))} />)}
            </div>
          </Field>
        </div>
      </Modal>
    </div>
  );
}
