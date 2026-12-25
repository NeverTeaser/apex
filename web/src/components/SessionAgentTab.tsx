import { useMemo } from 'react';
import {
  ArrowRight, Bot, Code2, Copy, Pause, Play, Plug, ShieldCheck, Sparkles, Users, Wrench,
} from 'lucide-react';
import { formatTime, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type {
  AXTask, GlobalSessionSummary, MCPBinding, MCPServerItem, ModelConfig, SkillItem,
} from '../types/api';
import { Badge, Btn, CLS } from './ui';

function effortLabel(effort: string | undefined, t: (zh: string, en: string) => string): string {
  switch (effort) {
    case 'none': return t('关闭', 'None');
    case 'minimal': return t('极低', 'Minimal');
    case 'low': return t('低', 'Low');
    case 'medium': return t('中', 'Medium');
    case 'high': return t('高', 'High');
    case 'xhigh': return t('极高', 'XHigh');
    default: return t('跟随配置', 'Inherit');
  }
}

function parseJSONSafe<T>(raw: string, fallback: T): T {
  if (!raw || raw === '-') return fallback;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

export function SessionAgentTab({
  session, activeTask, available, readOnly, models, skills, mcpServers,
  onOpenAgent, onOpenIntegrate, onTaskAction, onCopy,
}: {
  session: GlobalSessionSummary;
  activeTask?: AXTask;
  available: boolean;
  readOnly: boolean;
  models: ModelConfig[];
  skills: SkillItem[];
  mcpServers: MCPServerItem[];
  onOpenAgent?: (taskName: string) => void;
  onOpenIntegrate?: (taskName: string) => void;
  onTaskAction?: (name: string, action: 'suspend' | 'resume') => void;
  onCopy: (text: string) => void;
}) {
  const { lang, t } = useI18n();

  const envVal = (key: string) => {
    if (!activeTask) return '';
    const v = getTaskEnv(activeTask, key);
    return v === '-' ? '' : v;
  };

  const modelMap = useMemo(() => new Map(models.map((m) => [m.id, m])), [models]);
  const skillMap = useMemo(() => new Map(skills.map((s) => [s.id, s])), [skills]);
  const mcpMap = useMemo(() => new Map(mcpServers.map((m) => [m.id, m])), [mcpServers]);

  const taskStatus = activeTask ? getTaskStatusInfo(activeTask, lang) : null;
  const taskDescription = activeTask?.spec?.goal?.text?.trim() || '';
  const taskSystemPrompt = envVal('AGENT_SYSTEM_PROMPT').trim();
  const taskAIModel = envVal('AI_MODEL');
  const taskModelConfigID = envVal('AI_MODEL_CONFIG_ID');
  const taskProtocol = envVal('AI_API_PROTOCOL');
  const taskEffort = envVal('AI_REASONING_EFFORT');

  const resolvedModel = useMemo(() => {
    if (session.model_config_id) return modelMap.get(session.model_config_id) || null;
    if (taskModelConfigID) return modelMap.get(taskModelConfigID) || null;
    if (taskAIModel) return models.find((m) => m.model_id === taskAIModel) || null;
    return null;
  }, [session.model_config_id, taskModelConfigID, taskAIModel, modelMap, models]);

  const toolPreset = envVal('AX_TOOL_PRESET') || envVal('AX_TOOL_MODE') || 'full';
  const enabledTools = envVal('AX_ENABLED_TOOLS').split(',').map((s) => s.trim()).filter(Boolean);
  const approvalTools = envVal('AX_APPROVAL_TOOLS').split(',').map((s) => s.trim()).filter(Boolean);
  const collabEnabled = envVal('AX_ENABLE_COLLAB') === '1' || activeTask?.metadata?.labels?.collab === 'enabled';
  const collabTargets = (envVal('AX_COLLAB_ALLOWED_AGENTS') || envVal('AX_ALLOWED_COLLAB_AGENTS'))
    .split(',').map((s) => s.trim()).filter((s) => s && s !== '*');
  const sessionCollabDisabled = session.collab_enabled === false;
  const effectiveCollabEnabled = collabEnabled && !sessionCollabDisabled;
  const sessionCollabTargets = (session.collab_allowed_agents || []).filter((s) => s.trim() && s.trim() !== '*');
  const effectiveCollabTargets = useMemo(() => {
    if (!effectiveCollabEnabled) return [];
    if (!sessionCollabTargets.length) return collabTargets;
    if (!collabTargets.length) return sessionCollabTargets;
    const allowedSet = new Set(collabTargets.map((s) => s.toLowerCase()));
    return sessionCollabTargets.filter((s) => allowedSet.has(s.toLowerCase()));
  }, [effectiveCollabEnabled, sessionCollabTargets, collabTargets]);

  const agentSkillIDs = useMemo(
    () => envVal('AX_SKILL_IDS').split(',').map((s) => s.trim()).filter(Boolean),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [activeTask],
  );
  const agentMCPBindings = useMemo(
    () => parseJSONSafe<MCPBinding[]>(envVal('AX_MCP_BINDINGS_JSON'), []),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [activeTask],
  );

  const isHarness = activeTask?.execution_mode === 'harness';
  const canResume = Boolean(activeTask && !isHarness && !activeTask.bridge?.online);
  const canSuspend = Boolean(
    activeTask
    && (!String(activeTask.status?.state ?? '').includes('SUSPENDED') || activeTask.bridge?.online)
    && (!isHarness || String(activeTask.sandbox_state ?? activeTask.status?.sandbox_state ?? '').toLowerCase() === 'running'),
  );

  const toolPolicyLabel = () => {
    switch (toolPreset) {
      case 'none': return t('禁用工具', 'No Tools');
      case 'readonly': return t('仅只读工具', 'Read-only');
      case 'files': return t('文件读写工具', 'File Tools');
      case 'custom':
      case 'allowlist': return t('自定义白名单', 'Custom Allowlist');
      default: return t('全部工具', 'Full Access');
    }
  };

  return (
    <div className="min-h-0 flex-1 overflow-y-auto bg-slate-50/60 p-6 dark:bg-zinc-950/50">
      <div className="w-full space-y-5">
        <section className={`${CLS.card} p-5`}>
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-2.5">
              <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-400">
                <Bot className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="truncate text-sm font-semibold text-slate-900 dark:text-zinc-100">
                    {activeTask?.metadata.name || session.task_name}
                  </h2>
                  <button
                    type="button"
                    onClick={() => onCopy(session.task_name)}
                    className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-slate-50 px-2 py-0.5 font-mono text-[11px] text-slate-600 hover:border-blue-300 hover:text-blue-600 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-300"
                  >
                    <span>{session.task_name}</span>
                    <Copy className="h-3 w-3" />
                  </button>
                  {taskStatus ? (
                    <Badge tone={taskStatus.tone === 'ok' ? 'emerald' : taskStatus.tone === 'warn' ? 'amber' : 'slate'}>
                      {taskStatus.label}
                    </Badge>
                  ) : (
                    <Badge tone="red">{t('已删除', 'Deleted')}</Badge>
                  )}
                </div>
                {taskDescription && (
                  <p className="mt-1 text-xs text-slate-500 dark:text-zinc-400">{taskDescription}</p>
                )}
              </div>
            </div>

            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {!readOnly && onOpenIntegrate && (
                <Btn variant="soft" size="xs" onClick={() => onOpenIntegrate(session.task_name)}>
                  <Code2 className="h-3.5 w-3.5" /> API
                </Btn>
              )}
              {!readOnly && canResume && onTaskAction && (
                <Btn size="xs" onClick={() => onTaskAction(session.task_name, 'resume')}>
                  <Play className="h-3 w-3 text-emerald-600" /> {t('唤醒', 'Resume')}
                </Btn>
              )}
              {!readOnly && canSuspend && onTaskAction && (
                <Btn size="xs" onClick={() => onTaskAction(session.task_name, 'suspend')}>
                  <Pause className="h-3 w-3 text-amber-600" /> {isHarness ? t('释放环境', 'Release Env') : t('休眠', 'Suspend')}
                </Btn>
              )}
              {available && onOpenAgent && (
                <Btn size="xs" onClick={() => onOpenAgent(session.task_name)}>
                  {t('Agent 详情', 'Agent Details')} <ArrowRight className="h-3 w-3" />
                </Btn>
              )}
            </div>
          </div>

          {activeTask ? (
            <dl className="grid grid-cols-1 gap-x-6 gap-y-3 border-t border-slate-100 pt-4 text-xs sm:grid-cols-3 dark:border-zinc-800">
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('运行时', 'Runtime')}</dt>
                <dd className="mt-0.5 font-medium text-slate-800 dark:text-zinc-100">
                  {runnerDisplayName(getTaskRunner(activeTask), lang)}
                </dd>
              </div>
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('归属人', 'Owner')}</dt>
                <dd className="mt-0.5 font-medium text-slate-800 dark:text-zinc-100">
                  {activeTask.owner_username || '-'}
                </dd>
              </div>
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('创建时间', 'Created At')}</dt>
                <dd className="mt-0.5 font-mono text-slate-800 dark:text-zinc-100">
                  {activeTask.metadata.createTime ? formatTime(activeTask.metadata.createTime, lang) : '-'}
                </dd>
              </div>
            </dl>
          ) : (
            <div className="rounded-lg border border-rose-200 bg-rose-50/70 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-500/30 dark:bg-rose-950/30 dark:text-rose-300">
              {t('该智能体已删除，当前会话仅保留历史记录与调用链路。', 'This agent has been deleted. Historical messages and traces remain available.')}
            </div>
          )}
        </section>

        {activeTask && (
          <>
            <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
          <section className={`${CLS.card} p-5`}>
            <div className="mb-4 flex items-center justify-between gap-2">
              <h3 className="flex items-center gap-2 text-sm font-semibold text-slate-800 dark:text-zinc-100">
                <Sparkles className="h-4 w-4 text-violet-500" />
                {t('模型与推理', 'Model & Inference')}
              </h3>
              {session.model_config_id ? (
                <Badge tone="blue">{t('会话覆盖', 'Session Override')}</Badge>
              ) : (
                <Badge>{t('实例默认', 'Instance Default')}</Badge>
              )}
            </div>
            <dl className="grid grid-cols-1 gap-x-6 gap-y-3 text-xs sm:grid-cols-2">
              <div className="sm:col-span-2">
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('生效模型', 'Active Model')}</dt>
                <dd className="mt-0.5 flex flex-wrap items-center gap-2">
                  <span className="font-semibold text-slate-800 dark:text-zinc-100">
                    {resolvedModel ? resolvedModel.name : (taskAIModel || '-')}
                  </span>
                  {(resolvedModel?.model_id || taskAIModel) && (
                    <Badge mono>{resolvedModel?.model_id || taskAIModel}</Badge>
                  )}
                </dd>
              </div>
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('接口协议', 'API Protocol')}</dt>
                <dd className="mt-0.5 font-mono text-slate-800 dark:text-zinc-100">
                  {resolvedModel?.api_protocol || taskProtocol || '-'}
                </dd>
              </div>
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('思考强度', 'Reasoning Effort')}</dt>
                <dd className="mt-0.5 text-slate-800 dark:text-zinc-100">
                  {effortLabel(session.reasoning_effort || taskEffort || resolvedModel?.reasoning_effort, t)}
                </dd>
              </div>
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('步数上限', 'Max Steps')}</dt>
                <dd className="mt-0.5 font-mono text-slate-800 dark:text-zinc-100">
                  {session.max_steps ? String(session.max_steps) : t('不限', 'Unlimited')}
                </dd>
              </div>
              <div>
                <dt className="text-[11px] text-slate-500 dark:text-zinc-400">{t('联网搜索', 'Web Search')}</dt>
                <dd className="mt-0.5 text-slate-800 dark:text-zinc-100">
                  {envVal('AI_WEB_SEARCH') === 'true' || resolvedModel?.web_search ? t('已启用', 'Enabled') : t('未启用', 'Disabled')}
                </dd>
              </div>
            </dl>
          </section>

          <section className={`${CLS.card} p-5`}>
            <div className="mb-4 flex items-center justify-between gap-2">
              <h3 className="flex items-center gap-2 text-sm font-semibold text-slate-800 dark:text-zinc-100">
                <ShieldCheck className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                {t('工具策略与协作', 'Tools & Collaboration')}
              </h3>
              <div className="flex items-center gap-1.5">
                {collabEnabled && sessionCollabDisabled && <Badge tone="amber">{t('会话关闭', 'Disabled in Session')}</Badge>}
                {effectiveCollabEnabled && sessionCollabTargets.length > 0 && <Badge tone="blue">{t('会话限定', 'Session Restricted')}</Badge>}
                <Badge tone={effectiveCollabEnabled ? 'violet' : 'slate'}>
                  {effectiveCollabEnabled ? t('团队协作', 'Team Collab') : t('独立运行', 'Standalone')}
                </Badge>
              </div>
            </div>
            <div className="space-y-3 text-xs">
              <div className="flex items-center justify-between gap-2">
                <span className="text-slate-500 dark:text-zinc-400">{t('工具策略', 'Tool Policy')}</span>
                <span className="font-medium text-slate-800 dark:text-zinc-100">{toolPolicyLabel()}</span>
              </div>
              {enabledTools.length > 0 && (
                <div>
                  <div className="mb-1 text-[11px] text-slate-500 dark:text-zinc-400">{t('已启用工具', 'Enabled Tools')}</div>
                  <div className="flex flex-wrap gap-1.5">
                    {enabledTools.map((tool) => <Badge key={tool} mono>{tool}</Badge>)}
                  </div>
                </div>
              )}
              {approvalTools.length > 0 && (
                <div>
                  <div className="mb-1 text-[11px] text-slate-500 dark:text-zinc-400">{t('需人工审批工具', 'Approval Required')}</div>
                  <div className="flex flex-wrap gap-1.5">
                    {approvalTools.map((tool) => <Badge key={tool} tone="amber" mono>{tool}</Badge>)}
                  </div>
                </div>
              )}
              {effectiveCollabEnabled && (
                <div>
                  <div className="mb-1 flex items-center gap-1 text-[11px] text-slate-500 dark:text-zinc-400">
                    <Users className="h-3 w-3" /> {t('允许委派的智能体', 'Allowed Collaborators')}
                  </div>
                  {effectiveCollabTargets.length > 0 ? (
                    <div className="flex flex-wrap gap-1.5">
                      {effectiveCollabTargets.map((target) => <Badge key={target} tone="violet" mono>{target}</Badge>)}
                    </div>
                  ) : sessionCollabTargets.length > 0 ? (
                    <span className="text-amber-600 dark:text-amber-400">{t('与 Agent 白名单无交集，无可调用目标', 'No overlap with Agent allowlist')}</span>
                  ) : (
                    <span className="text-slate-600 dark:text-zinc-300">{t('当前租户全部 Agent', 'All agents in tenant')}</span>
                  )}
                </div>
              )}
              {(agentSkillIDs.length > 0 || agentMCPBindings.length > 0) && (
                <div className="space-y-2 border-t border-slate-100 pt-2.5 dark:border-zinc-800">
                  {agentSkillIDs.length > 0 && (
                    <div>
                      <div className="mb-1 flex items-center gap-1 text-[11px] text-slate-500 dark:text-zinc-400">
                        <Wrench className="h-3 w-3" /> {t('Agent 技能', 'Agent Skills')}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {agentSkillIDs.map((id) => (
                          <Badge key={id} tone="emerald">{skillMap.get(id)?.name || id}</Badge>
                        ))}
                      </div>
                    </div>
                  )}
                  {agentMCPBindings.length > 0 && (
                    <div>
                      <div className="mb-1 flex items-center gap-1 text-[11px] text-slate-500 dark:text-zinc-400">
                        <Plug className="h-3 w-3" /> {t('实例连接器', 'Instance Connectors')}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {agentMCPBindings.map((b) => (
                          <Badge key={b.mcp_id} tone="indigo">{mcpMap.get(b.mcp_id)?.name || b.mcp_id}</Badge>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              )}
            </div>
          </section>
        </div>

        <section className={`${CLS.card} p-5`}>
          <h3 className="mb-3 text-sm font-semibold text-slate-800 dark:text-zinc-100">
            {t('系统提示词', 'System Prompt')}
          </h3>
          <div className="space-y-3">
            <div>
              <div className="mb-1 text-[11px] font-medium text-slate-500 dark:text-zinc-400">{t('实例系统提示词', 'Instance System Prompt')}</div>
              {taskSystemPrompt ? (
                <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-xl border border-slate-200 bg-slate-50/70 p-3.5 text-xs leading-relaxed text-slate-700 dark:border-zinc-800 dark:bg-zinc-950/60 dark:text-zinc-300">
                  {taskSystemPrompt}
                </pre>
              ) : (
                <div className="rounded-xl border border-dashed border-slate-200 px-3.5 py-3 text-xs text-slate-500 dark:border-zinc-800 dark:text-zinc-400">
                  {t('未自定义系统提示词，使用平台默认提示词', 'No custom system prompt configured; using platform default')}
                </div>
              )}
            </div>
            {session.system_prompt && (
              <div>
                <div className="mb-1 flex items-center gap-2 text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                  <span>
                    {session.system_prompt_mode === 'append'
                      ? t('当前会话追加提示词', 'Session Appended Prompt')
                      : t('当前会话覆盖提示词', 'Session Override Prompt')}
                  </span>
                  <Badge tone={session.system_prompt_mode === 'append' ? 'emerald' : 'blue'}>
                    {session.system_prompt_mode === 'append' ? t('追加', 'Append') : t('覆盖', 'Override')}
                  </Badge>
                </div>
                <pre className="max-h-44 overflow-auto whitespace-pre-wrap break-words rounded-xl border border-blue-200/80 bg-blue-50/40 p-3.5 text-xs leading-relaxed text-slate-700 dark:border-blue-500/30 dark:bg-blue-500/10 dark:text-zinc-200">
                  {session.system_prompt}
                </pre>
              </div>
            )}
              </div>
            </section>
          </>
        )}
      </div>
    </div>
  );
}
