import { useEffect, useMemo, useState } from 'react';
import {
  Brain, Check, ChevronDown, ChevronRight, Cpu, Eye, KeyRound, Lock, Pencil, Plug, Wrench,
} from 'lucide-react';
import { hubAPI, isSystemWorkspace } from '../lib/api';
import { getTaskEnv } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type {
  AXTask, AXWorkspace, EnvProfile, GlobalSessionSummary, MCPServerItem, MemoryItem, SkillItem,
} from '../types/api';
import { Badge, Btn, toggleItem } from './ui';

function isSensitiveEnv(key: string, value?: string): boolean {
  if (value && (value === '***' || value.includes('****') || value === '[REDACTED]')) return true;
  return /(KEY|SECRET|TOKEN|PASS|PWD|CRED|AUTH|PRIVATE|CERT)/i.test(key);
}

export function SessionResourcesTab({
  session, activeTask, workspaces, memories, envProfiles, skills, mcpServers, onPreviewMemory, onNotify,
}: {
  session: GlobalSessionSummary;
  activeTask?: AXTask;
  workspaces: AXWorkspace[];
  memories: MemoryItem[];
  envProfiles: EnvProfile[];
  skills: SkillItem[];
  mcpServers: MCPServerItem[];
  onPreviewMemory?: (m: MemoryItem) => void;
  onNotify?: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const [showInstanceEnv, setShowInstanceEnv] = useState(false);
  const [editingMemories, setEditingMemories] = useState(false);
  const [draftMemIDs, setDraftMemIDs] = useState<string[]>(() => session.memory_ids || []);
  const [savingMemories, setSavingMemories] = useState(false);
  const [savedMemIDs, setSavedMemIDs] = useState<string[] | null>(null);

  useEffect(() => {
    setEditingMemories(false);
    setSavedMemIDs(null);
    setDraftMemIDs(session.memory_ids || []);
  }, [session.task_name, session.session_id, session.memory_ids]);

  const agentDefaultMemIDs = useMemo(() => {
    const raw = activeTask ? getTaskEnv(activeTask, 'AX_MEMORY_IDS') : '';
    return raw && raw !== '-' ? raw.split(',').map((s) => s.trim()).filter(Boolean) : [];
  }, [activeTask]);
  const activeSessionMemIDs = savedMemIDs ?? (session.memory_ids || []);
  const mergedMemIDs = useMemo(
    () => [...new Set([...agentDefaultMemIDs, ...activeSessionMemIDs])],
    [agentDefaultMemIDs, activeSessionMemIDs],
  );

  const handleSaveSessionMemories = async () => {
    setSavingMemories(true);
    try {
      const cfg = await hubAPI.getTaskSessionConfig(session.task_name, session.session_id).catch(() => ({}));
      const updated = await hubAPI.updateTaskSessionConfig(session.task_name, session.session_id, {
        ...cfg,
        memory_ids: draftMemIDs,
      });
      setSavedMemIDs(updated.memory_ids || draftMemIDs);
      setEditingMemories(false);
      onNotify?.(t('会话记忆挂载已更新', 'Updated session mounted memories'), 'ok');
    } catch (err) {
      onNotify?.(t('更新记忆挂载失败：{err}', 'Failed to update memories: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingMemories(false);
    }
  };

  const wsMap = useMemo(() => new Map(workspaces.map((w) => [w.metadata.name, w])), [workspaces]);
  const memoryMap = useMemo(() => new Map(memories.map((m) => [m.id, m])), [memories]);
  const skillMap = useMemo(() => new Map(skills.map((s) => [s.id, s])), [skills]);
  const mcpMap = useMemo(() => new Map(mcpServers.map((m) => [m.id, m])), [mcpServers]);
  const envProfileMap = useMemo(() => new Map(envProfiles.map((p) => [p.id, p])), [envProfiles]);

  const effectiveWorkspaceName = session.workspace_name || activeTask?.spec?.workspace?.name || '';
  const workspaceObj = effectiveWorkspaceName ? wsMap.get(effectiveWorkspaceName) : undefined;

  const taskCPU = workspaceObj?.spec?.profile?.resources?.limits?.cpu
    || (activeTask ? getTaskEnv(activeTask, 'AX_CPU_LIMIT') : '')
    || t('默认', 'Default');
  const taskMem = workspaceObj?.spec?.profile?.resources?.limits?.memory
    || (activeTask ? getTaskEnv(activeTask, 'AX_MEMORY_LIMIT') : '')
    || t('默认', 'Default');

  const isolationLabel = session.sandbox_isolation === 'session'
    ? t('会话独立快照环境', 'Isolated per-session snapshot')
    : session.sandbox_isolation === 'persistent'
      ? t('会话专属持久环境', 'Dedicated persistent session')
      : t('复用 Agent 持久环境', 'Reuse Agent persistent env');

  const boundProfiles = useMemo(() => {
    const out: Array<{ id: string; profile?: EnvProfile; source: 'session' | 'workspace' }> = [];
    const seen = new Set<string>();
    for (const id of session.env_profile_ids || []) {
      if (seen.has(id)) continue;
      seen.add(id);
      out.push({ id, profile: envProfileMap.get(id), source: 'session' });
    }
    for (const id of workspaceObj?.env_profile_ids || []) {
      if (seen.has(id)) continue;
      seen.add(id);
      out.push({ id, profile: envProfileMap.get(id), source: 'workspace' });
    }
    return out;
  }, [session.env_profile_ids, workspaceObj?.env_profile_ids, envProfileMap]);

  const extraEnvEntries = useMemo(() => Object.entries(session.extra_env || {}), [session.extra_env]);
  const instanceEnvEntries = useMemo(() => (activeTask?.spec?.env || []).filter((e) => e.name), [activeTask?.spec?.env]);

  return (
    <div className="min-h-0 flex-1 overflow-y-auto bg-[#F7F8FB] px-6 py-5 sm:px-8 dark:bg-[#0D1017]">
      <div className="w-full space-y-5">
        <section className="rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
          <h2 className="mb-4 flex items-center gap-2 text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">
            <Cpu className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
            {t('运行环境与算力资源', 'Runtime Environment & Compute')}
          </h2>
          <dl className="grid grid-cols-1 gap-x-8 gap-y-4 text-xs sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <dt className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('工作环境', 'Environment')}</dt>
              <dd className="mt-1 truncate font-mono text-zinc-800 dark:text-zinc-100" title={effectiveWorkspaceName || t('默认', 'Default')}>
                {!effectiveWorkspaceName || isSystemWorkspace(effectiveWorkspaceName) ? t('默认', 'Default') : effectiveWorkspaceName}
              </dd>
            </div>
            <div>
              <dt className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('环境模式', 'Environment Mode')}</dt>
              <dd className="mt-1 text-zinc-800 dark:text-zinc-100">{isolationLabel}</dd>
            </div>
            <div>
              <dt className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('出网网关', 'Egress Gateway')}</dt>
              <dd className="mt-1 truncate font-mono text-zinc-800 dark:text-zinc-100">
                {activeTask?.spec?.gateway?.name || '-'}
              </dd>
            </div>
            <div>
              <dt className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('算力配额', 'Compute Limits')}</dt>
              <dd className="mt-1 flex flex-wrap items-center gap-1.5">
                <Badge mono>CPU {taskCPU}</Badge>
                <Badge mono>RAM {taskMem}</Badge>
              </dd>
            </div>
          </dl>
        </section>

        <section className="rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
          <h2 className="mb-4 flex items-center gap-2 text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">
            <Wrench className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
            {t('会话挂载能力', 'Session Mounted Capabilities')}
          </h2>

          <div className="grid grid-cols-1 gap-6 md:grid-cols-3 md:divide-x md:divide-zinc-100 dark:md:divide-zinc-800/80">
            <div className="md:pr-5">
              <div className="mb-2.5 flex items-center justify-between text-xs font-medium text-zinc-600 dark:text-zinc-300">
                <span className="inline-flex items-center gap-1.5"><Brain className="h-3.5 w-3.5 text-zinc-400" /> {t('记忆文档', 'Memories')}</span>
                <div className="flex items-center gap-1.5">
                  <Badge tone="slate">{mergedMemIDs.length}</Badge>
                  {memories.length > 0 && !editingMemories && (
                    <button
                      type="button"
                      onClick={() => { setDraftMemIDs(activeSessionMemIDs); setEditingMemories(true); }}
                      className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-indigo-600 hover:bg-indigo-50 dark:text-indigo-400 dark:hover:bg-indigo-500/10"
                    >
                      <Pencil className="h-3 w-3" /> {t('挂载', 'Edit')}
                    </button>
                  )}
                </div>
              </div>
              {editingMemories ? (
                <div className="space-y-2">
                  <div className="max-h-48 space-y-1.5 overflow-y-auto pr-0.5">
                    {memories.map((m) => {
                      const on = draftMemIDs.includes(m.id);
                      const fromAgent = agentDefaultMemIDs.includes(m.id);
                      return (
                        <button
                          key={m.id}
                          type="button"
                          onClick={() => setDraftMemIDs((prev) => toggleItem(prev, m.id).slice(0, 16))}
                          className={`flex w-full items-center justify-between gap-2 rounded-md border px-2.5 py-1.5 text-left text-xs transition ${on ? 'border-indigo-400 bg-indigo-50/60 dark:border-indigo-500/60 dark:bg-indigo-500/10' : 'border-zinc-200 dark:border-zinc-800'}`}
                        >
                          <div className="min-w-0">
                            <div className="truncate font-medium text-zinc-800 dark:text-zinc-100">{m.name}</div>
                            {fromAgent && <div className="text-[10.5px] text-zinc-400">{t('Agent 默认已挂载', 'Mounted via Agent default')}</div>}
                          </div>
                          <span className={`grid h-4 w-4 shrink-0 place-items-center rounded-sm border ${on ? 'border-indigo-600 bg-indigo-600 text-white' : 'border-zinc-300 dark:border-zinc-600'}`}>
                            {on && <Check className="h-2.5 w-2.5" />}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                  <div className="flex justify-end gap-1.5">
                    <Btn size="xs" onClick={() => setEditingMemories(false)}>{t('取消', 'Cancel')}</Btn>
                    <Btn size="xs" variant="primary" disabled={savingMemories} onClick={() => void handleSaveSessionMemories()}>
                      {savingMemories ? t('保存中...', 'Saving...') : t('保存', 'Save')}
                    </Btn>
                  </div>
                </div>
              ) : !mergedMemIDs.length ? (
                <div className="text-xs text-zinc-400 dark:text-zinc-500">{t('未挂载记忆文档', 'No memories mounted')}</div>
              ) : (
                <div className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                  {mergedMemIDs.map((id) => {
                    const m = memoryMap.get(id);
                    const fromAgent = agentDefaultMemIDs.includes(id) && !activeSessionMemIDs.includes(id);
                    return (
                      <div key={id} className="flex items-center justify-between gap-2 py-2 text-xs">
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate font-medium text-zinc-800 dark:text-zinc-100">{m?.name || id}</span>
                            {fromAgent && <Badge tone="indigo">{t('Agent 默认', 'Agent')}</Badge>}
                          </div>
                          {m && <div className="truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{m.slug}.md · v{m.version}</div>}
                        </div>
                        {m && onPreviewMemory && (
                          <button type="button" onClick={() => onPreviewMemory(m)} title={t('预览记忆原文', 'Preview memory')} className="shrink-0 rounded p-1 text-zinc-400 hover:bg-zinc-100 hover:text-zinc-800 dark:hover:bg-zinc-800 dark:hover:text-zinc-200">
                            <Eye className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="md:px-5">
              <div className="mb-2.5 flex items-center justify-between text-xs font-medium text-zinc-600 dark:text-zinc-300">
                <span className="inline-flex items-center gap-1.5"><Wrench className="h-3.5 w-3.5 text-zinc-400" /> {t('技能', 'Skills')}</span>
                <Badge tone="slate">{session.skill_ids?.length || 0}</Badge>
              </div>
              {!(session.skill_ids?.length) ? (
                <div className="text-xs text-zinc-400 dark:text-zinc-500">{t('未挂载技能', 'No skills mounted')}</div>
              ) : (
                <div className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                  {session.skill_ids.map((id) => {
                    const sk = skillMap.get(id);
                    return (
                      <div key={id} className="py-2 text-xs">
                        <div className="truncate font-medium text-zinc-800 dark:text-zinc-100">{sk?.name || id}</div>
                        {sk?.slug && <div className="truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{sk.slug}</div>}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="md:pl-5">
              <div className="mb-2.5 flex items-center justify-between text-xs font-medium text-zinc-600 dark:text-zinc-300">
                <span className="inline-flex items-center gap-1.5"><Plug className="h-3.5 w-3.5 text-zinc-400" /> {t('连接器', 'Connectors')}</span>
                <Badge tone="slate">{session.mcp_bindings?.length || 0}</Badge>
              </div>
              {!(session.mcp_bindings?.length) ? (
                <div className="text-xs text-zinc-400 dark:text-zinc-500">{t('未挂载连接器', 'No connectors mounted')}</div>
              ) : (
                <div className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                  {session.mcp_bindings.map((b) => {
                    const srv = mcpMap.get(b.mcp_id);
                    return (
                      <div key={b.mcp_id} className="flex items-center justify-between gap-2 py-2 text-xs">
                        <div className="min-w-0">
                          <div className="truncate font-medium text-zinc-800 dark:text-zinc-100">{srv?.name || b.mcp_id}</div>
                          {srv?.transport && <div className="truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{srv.transport}</div>}
                        </div>
                        {b.allowed_tools?.length ? (
                          <Badge mono>{t('{n} 工具', '{n} tools', { n: b.allowed_tools.length })}</Badge>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>
        </section>

        <section className="rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
          <h2 className="mb-4 flex items-center gap-2 text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">
            <KeyRound className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
            {t('环境变量与密钥', 'Environment & Secrets')}
          </h2>

          <div className="space-y-5">
            <div>
              <div className="mb-2 text-xs font-medium text-zinc-500 dark:text-zinc-400">
                {t('环境变量配置集 · {n}', 'Env Profiles · {n}', { n: boundProfiles.length })}
              </div>
              {!boundProfiles.length ? (
                <div className="text-xs text-zinc-400 dark:text-zinc-500">
                  {t('未关联环境变量配置集', 'No environment profiles attached')}
                </div>
              ) : (
                <div className="divide-y divide-zinc-100 border-t border-zinc-200/70 dark:divide-zinc-800/60 dark:border-zinc-800/80">
                  {boundProfiles.map(({ id, profile, source }) => (
                    <div key={id} className="py-3">
                      <div className="mb-2 flex items-center justify-between gap-2">
                        <span className="truncate text-xs font-semibold text-zinc-800 dark:text-zinc-100">{profile?.name || id}</span>
                        <Badge tone="slate">
                          {source === 'session' ? t('会话绑定', 'Session') : t('环境继承', 'Workspace')}
                        </Badge>
                      </div>
                      {profile?.entries?.length ? (
                        <div className="divide-y divide-zinc-100 pl-2 dark:divide-zinc-800/60">
                          {profile.entries.map((entry) => {
                            const masked = Boolean(entry.secret || isSensitiveEnv(entry.key, entry.value));
                            return (
                              <div key={entry.key} className="flex items-center justify-between gap-2 py-1.5 font-mono text-[11px]">
                                <span className="truncate font-medium text-zinc-700 dark:text-zinc-200">{entry.key}</span>
                                {masked ? (
                                  <Badge tone="amber">
                                    <Lock className="mr-0.5 inline h-2.5 w-2.5" /> {t('密钥已脱敏', 'Secret Masked')}
                                  </Badge>
                                ) : (
                                  <span className="max-w-[240px] truncate text-zinc-500 dark:text-zinc-400" title={entry.value || ''}>
                                    {entry.value || t('已配置', 'Configured')}
                                  </span>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      ) : (
                        <div className="text-[11px] text-zinc-400 dark:text-zinc-500">{t('无变量项', 'No entries')}</div>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>

            <div>
              <div className="mb-2 text-xs font-medium text-zinc-500 dark:text-zinc-400">
                {t('会话自定义环境变量 · {n}', 'Session Extra Env Vars · {n}', { n: extraEnvEntries.length })}
              </div>
              {!extraEnvEntries.length ? (
                <div className="text-xs text-zinc-400 dark:text-zinc-500">
                  {t('未配置会话自定义环境变量', 'No session-level extra env vars')}
                </div>
              ) : (
                <div className="divide-y divide-zinc-100 border-t border-zinc-200/70 dark:divide-zinc-800/60 dark:border-zinc-800/80">
                  {extraEnvEntries.map(([k, v]) => {
                    const masked = isSensitiveEnv(k, v);
                    return (
                      <div key={k} className="flex items-center justify-between gap-3 py-2 font-mono text-xs">
                        <span className="truncate font-medium text-zinc-700 dark:text-zinc-200">{k}</span>
                        {masked ? (
                          <Badge tone="amber">
                            <Lock className="mr-0.5 inline h-2.5 w-2.5" /> {t('已脱敏', 'Masked')}
                          </Badge>
                        ) : (
                          <span className="max-w-[60%] truncate text-zinc-500 dark:text-zinc-400" title={v}>{v}</span>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {instanceEnvEntries.length > 0 && (
              <div className="border-t border-zinc-100 pt-3 dark:border-zinc-800/80">
                <button
                  type="button"
                  onClick={() => setShowInstanceEnv((v) => !v)}
                  className="flex w-full items-center justify-between py-1.5 text-left text-xs font-medium text-zinc-600 hover:text-zinc-900 dark:text-zinc-300 dark:hover:text-zinc-100"
                >
                  <span>{t('Agent 运行环境变量 · {n} 项', 'Agent Runtime Env Vars · {n}', { n: instanceEnvEntries.length })}</span>
                  {showInstanceEnv ? <ChevronDown className="h-3.5 w-3.5 text-zinc-400" /> : <ChevronRight className="h-3.5 w-3.5 text-zinc-400" />}
                </button>
                {showInstanceEnv && (
                  <div className="mt-2 divide-y divide-zinc-100 border-t border-zinc-100 dark:divide-zinc-800/60 dark:border-zinc-800/80">
                    {instanceEnvEntries.map((item) => {
                      const masked = isSensitiveEnv(item.name, item.value);
                      return (
                        <div key={item.name} className="flex items-center justify-between gap-3 py-2 font-mono text-[11.5px]">
                          <span className="truncate font-medium text-zinc-700 dark:text-zinc-200">{item.name}</span>
                          {masked ? (
                            <Badge tone="amber">
                              <Lock className="mr-0.5 inline h-2.5 w-2.5" /> {t('已脱敏', 'Masked')}
                            </Badge>
                          ) : (
                            <span className="max-w-[60%] truncate text-zinc-500 dark:text-zinc-400" title={item.value}>{item.value}</span>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            )}
          </div>
        </section>
      </div>
    </div>
  );
}
