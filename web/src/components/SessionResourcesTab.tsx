import { useMemo, useState } from 'react';
import {
  Brain, ChevronDown, ChevronRight, Cpu, Eye, KeyRound, Lock, Plug, Wrench,
} from 'lucide-react';
import { isSystemWorkspace } from '../lib/api';
import { getTaskEnv } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type {
  AXTask, AXWorkspace, EnvProfile, GlobalSessionSummary, MCPServerItem, MemoryItem, SkillItem,
} from '../types/api';
import { Badge, CLS } from './ui';

function isSensitiveEnv(key: string, value?: string): boolean {
  if (value && (value === '***' || value.includes('****') || value === '[REDACTED]')) return true;
  return /(KEY|SECRET|TOKEN|PASS|PWD|CRED|AUTH|PRIVATE|CERT)/i.test(key);
}

export function SessionResourcesTab({
  session, activeTask, workspaces, memories, envProfiles, skills, mcpServers, onPreviewMemory,
}: {
  session: GlobalSessionSummary;
  activeTask?: AXTask;
  workspaces: AXWorkspace[];
  memories: MemoryItem[];
  envProfiles: EnvProfile[];
  skills: SkillItem[];
  mcpServers: MCPServerItem[];
  onPreviewMemory?: (m: MemoryItem) => void;
}) {
  const { t } = useI18n();
  const [showInstanceEnv, setShowInstanceEnv] = useState(false);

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
    <div className="min-h-0 flex-1 overflow-y-auto bg-slate-50/60 p-6 dark:bg-zinc-950/50">
      <div className="w-full space-y-5">
        <section className={`${CLS.card} p-5`}>
          <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold text-slate-800 dark:text-zinc-100">
            <Cpu className="h-4 w-4 text-blue-600 dark:text-blue-400" />
            {t('运行环境与算力资源', 'Runtime Environment & Compute')}
          </h2>
          <dl className="grid grid-cols-1 gap-x-6 gap-y-3 text-xs sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('工作环境', 'Environment')}</dt>
              <dd className="mt-0.5 truncate font-mono text-slate-800 dark:text-zinc-100" title={effectiveWorkspaceName || t('默认', 'Default')}>
                {!effectiveWorkspaceName || isSystemWorkspace(effectiveWorkspaceName) ? t('默认', 'Default') : effectiveWorkspaceName}
              </dd>
            </div>
            <div>
              <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('环境模式', 'Environment Mode')}</dt>
              <dd className="mt-0.5 text-slate-800 dark:text-zinc-100">{isolationLabel}</dd>
            </div>
            <div>
              <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('出网网关', 'Egress Gateway')}</dt>
              <dd className="mt-0.5 truncate font-mono text-slate-800 dark:text-zinc-100">
                {activeTask?.spec?.gateway?.name || '-'}
              </dd>
            </div>
            <div>
              <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('算力配额', 'Compute Limits')}</dt>
              <dd className="mt-0.5 flex flex-wrap items-center gap-1.5">
                <Badge mono>CPU {taskCPU}</Badge>
                <Badge mono>RAM {taskMem}</Badge>
              </dd>
            </div>
          </dl>
        </section>

        <section className={`${CLS.card} p-5`}>
          <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold text-slate-800 dark:text-zinc-100">
            <Wrench className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
            {t('会话挂载能力', 'Session Mounted Capabilities')}
          </h2>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <div className="rounded-xl border border-slate-200/80 bg-slate-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/50">
              <div className="mb-2.5 flex items-center justify-between text-xs font-semibold text-slate-700 dark:text-zinc-200">
                <span className="inline-flex items-center gap-1.5"><Brain className="h-3.5 w-3.5 text-violet-500" /> {t('记忆文档', 'Memories')}</span>
                <Badge tone="violet">{session.memory_ids?.length || 0}</Badge>
              </div>
              {!(session.memory_ids?.length) ? (
                <div className="text-xs text-slate-500 dark:text-zinc-400">{t('未挂载记忆文档', 'No memories mounted')}</div>
              ) : (
                <div className="space-y-1.5">
                  {session.memory_ids.map((id) => {
                    const m = memoryMap.get(id);
                    return (
                      <div key={id} className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 text-xs dark:border-zinc-800 dark:bg-zinc-900">
                        <div className="min-w-0">
                          <div className="truncate font-medium text-slate-800 dark:text-zinc-100">{m?.name || id}</div>
                          {m && <div className="truncate font-mono text-[11px] text-slate-500 dark:text-zinc-400">{m.slug}.md · v{m.version}</div>}
                        </div>
                        {m && onPreviewMemory && (
                          <button type="button" onClick={() => onPreviewMemory(m)} title={t('预览记忆原文', 'Preview memory')} className="shrink-0 rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200">
                            <Eye className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="rounded-xl border border-slate-200/80 bg-slate-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/50">
              <div className="mb-2.5 flex items-center justify-between text-xs font-semibold text-slate-700 dark:text-zinc-200">
                <span className="inline-flex items-center gap-1.5"><Wrench className="h-3.5 w-3.5 text-emerald-500" /> {t('技能', 'Skills')}</span>
                <Badge tone="emerald">{session.skill_ids?.length || 0}</Badge>
              </div>
              {!(session.skill_ids?.length) ? (
                <div className="text-xs text-slate-500 dark:text-zinc-400">{t('未挂载技能', 'No skills mounted')}</div>
              ) : (
                <div className="space-y-1.5">
                  {session.skill_ids.map((id) => {
                    const sk = skillMap.get(id);
                    return (
                      <div key={id} className="rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 text-xs dark:border-zinc-800 dark:bg-zinc-900">
                        <div className="truncate font-medium text-slate-800 dark:text-zinc-100">{sk?.name || id}</div>
                        {sk?.slug && <div className="truncate font-mono text-[11px] text-slate-500 dark:text-zinc-400">{sk.slug}</div>}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="rounded-xl border border-slate-200/80 bg-slate-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/50">
              <div className="mb-2.5 flex items-center justify-between text-xs font-semibold text-slate-700 dark:text-zinc-200">
                <span className="inline-flex items-center gap-1.5"><Plug className="h-3.5 w-3.5 text-indigo-500" /> {t('连接器', 'Connectors')}</span>
                <Badge tone="indigo">{session.mcp_bindings?.length || 0}</Badge>
              </div>
              {!(session.mcp_bindings?.length) ? (
                <div className="text-xs text-slate-500 dark:text-zinc-400">{t('未挂载连接器', 'No connectors mounted')}</div>
              ) : (
                <div className="space-y-1.5">
                  {session.mcp_bindings.map((b) => {
                    const srv = mcpMap.get(b.mcp_id);
                    return (
                      <div key={b.mcp_id} className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 text-xs dark:border-zinc-800 dark:bg-zinc-900">
                        <div className="min-w-0">
                          <div className="truncate font-medium text-slate-800 dark:text-zinc-100">{srv?.name || b.mcp_id}</div>
                          {srv?.transport && <div className="truncate font-mono text-[11px] text-slate-500 dark:text-zinc-400">{srv.transport}</div>}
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

        <section className={`${CLS.card} p-5`}>
          <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold text-slate-800 dark:text-zinc-100">
            <KeyRound className="h-4 w-4 text-amber-500" />
            {t('环境变量与密钥', 'Environment & Secrets')}
          </h2>

          <div className="space-y-4">
            <div>
              <div className="mb-2 text-xs font-semibold text-slate-600 dark:text-zinc-300">
                {t('环境变量配置集 · {n}', 'Env Profiles · {n}', { n: boundProfiles.length })}
              </div>
              {!boundProfiles.length ? (
                <div className="rounded-xl border border-dashed border-slate-200 px-3.5 py-3 text-xs text-slate-500 dark:border-zinc-800 dark:text-zinc-400">
                  {t('未关联环境变量配置集', 'No environment profiles attached')}
                </div>
              ) : (
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {boundProfiles.map(({ id, profile, source }) => (
                    <div key={id} className="rounded-xl border border-slate-200 bg-slate-50/60 p-3.5 dark:border-zinc-800 dark:bg-zinc-950/50">
                      <div className="mb-2 flex items-center justify-between gap-2">
                        <span className="truncate text-xs font-semibold text-slate-800 dark:text-zinc-100">{profile?.name || id}</span>
                        <Badge tone={source === 'session' ? 'blue' : 'slate'}>
                          {source === 'session' ? t('会话绑定', 'Session') : t('环境继承', 'Workspace')}
                        </Badge>
                      </div>
                      {profile?.entries?.length ? (
                        <div className="space-y-1">
                          {profile.entries.map((entry) => {
                            const masked = Boolean(entry.secret || isSensitiveEnv(entry.key, entry.value));
                            return (
                              <div key={entry.key} className="flex items-center justify-between gap-2 rounded-md bg-white px-2.5 py-1 font-mono text-[11px] ring-1 ring-slate-200/70 dark:bg-zinc-900 dark:ring-zinc-800">
                                <span className="truncate font-medium text-slate-700 dark:text-zinc-200">{entry.key}</span>
                                {masked ? (
                                  <Badge tone="amber">
                                    <Lock className="mr-0.5 inline h-2.5 w-2.5" /> {t('密钥已脱敏', 'Secret Masked')}
                                  </Badge>
                                ) : (
                                  <span className="max-w-[180px] truncate text-slate-500 dark:text-zinc-400" title={entry.value || ''}>
                                    {entry.value || t('已配置', 'Configured')}
                                  </span>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      ) : (
                        <div className="text-[11px] text-slate-500 dark:text-zinc-400">{t('无变量项', 'No entries')}</div>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>

            <div>
              <div className="mb-2 text-xs font-semibold text-slate-600 dark:text-zinc-300">
                {t('会话自定义环境变量 · {n}', 'Session Extra Env Vars · {n}', { n: extraEnvEntries.length })}
              </div>
              {!extraEnvEntries.length ? (
                <div className="rounded-xl border border-dashed border-slate-200 px-3.5 py-3 text-xs text-slate-500 dark:border-zinc-800 dark:text-zinc-400">
                  {t('未配置会话自定义环境变量', 'No session-level extra env vars')}
                </div>
              ) : (
                <div className="divide-y divide-slate-100 rounded-xl border border-slate-200 bg-white dark:divide-zinc-800 dark:border-zinc-800 dark:bg-zinc-900">
                  {extraEnvEntries.map(([k, v]) => {
                    const masked = isSensitiveEnv(k, v);
                    return (
                      <div key={k} className="flex items-center justify-between gap-3 px-3.5 py-2 font-mono text-xs">
                        <span className="truncate font-medium text-slate-700 dark:text-zinc-200">{k}</span>
                        {masked ? (
                          <Badge tone="amber">
                            <Lock className="mr-0.5 inline h-2.5 w-2.5" /> {t('已脱敏', 'Masked')}
                          </Badge>
                        ) : (
                          <span className="max-w-[60%] truncate text-slate-500 dark:text-zinc-400" title={v}>{v}</span>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {instanceEnvEntries.length > 0 && (
              <div className="rounded-xl border border-slate-200 bg-slate-50/50 dark:border-zinc-800 dark:bg-zinc-950/40">
                <button
                  type="button"
                  onClick={() => setShowInstanceEnv((v) => !v)}
                  className="flex w-full items-center justify-between px-3.5 py-2.5 text-left text-xs font-medium text-slate-600 dark:text-zinc-300"
                >
                  <span>{t('Agent 运行环境变量 · {n} 项', 'Agent Runtime Env Vars · {n}', { n: instanceEnvEntries.length })}</span>
                  {showInstanceEnv ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
                </button>
                {showInstanceEnv && (
                  <div className="divide-y divide-slate-100 border-t border-slate-200 bg-white dark:divide-zinc-800 dark:border-zinc-800 dark:bg-zinc-900">
                    {instanceEnvEntries.map((item) => {
                      const masked = isSensitiveEnv(item.name, item.value);
                      return (
                        <div key={item.name} className="flex items-center justify-between gap-3 px-3.5 py-1.5 font-mono text-[11.5px]">
                          <span className="truncate font-medium text-slate-700 dark:text-zinc-200">{item.name}</span>
                          {masked ? (
                            <Badge tone="amber">
                              <Lock className="mr-0.5 inline h-2.5 w-2.5" /> {t('已脱敏', 'Masked')}
                            </Badge>
                          ) : (
                            <span className="max-w-[60%] truncate text-slate-500 dark:text-zinc-400" title={item.value}>{item.value}</span>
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
