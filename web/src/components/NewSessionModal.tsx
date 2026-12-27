import { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronDown, ChevronRight, Cpu, FileText, Loader2, Network, SlidersHorizontal,
} from 'lucide-react';
import { InstancePicker } from './InstancePicker';
import {
  Badge, Btn, CLS, CheckCard, Field, KVEditor, Modal, SearchInput, SectionCard, Select, Tabs, toggleItem,
  type KVRow,
} from './ui';
import { getActiveTenant, hubAPI, isSystemWorkspace } from '../lib/api';
import { getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, AXWorkspace, EnvProfile, GlobalSessionSummary } from '../types/api';

type CollabPolicyMode = 'inherit' | 'selected' | 'disabled';

const EMPTY_KV: KVRow = { key: '', value: '' };

function cleanTaskEnv(task: AXTask | null, key: string): string {
  if (!task) return '';
  const v = getTaskEnv(task, key);
  return v === '-' ? '' : v.trim();
}

export function NewSessionModal({
  open, defaultTask, tasks, workspaces, envProfiles,
  onClose, onCreated, onNotify,
}: {
  open: boolean;
  defaultTask: string;
  tasks: AXTask[];
  workspaces: AXWorkspace[];
  envProfiles: EnvProfile[];
  onClose: () => void;
  onCreated: (session: GlobalSessionSummary) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const wasOpenRef = useRef(false);
  const [taskName, setTaskName] = useState('');
  const [title, setTitle] = useState('');
  const [systemPrompt, setSystemPrompt] = useState('');
  const [promptMode, setPromptMode] = useState<'append' | 'override'>('append');
  const [showAgentPrompt, setShowAgentPrompt] = useState(false);
  const [collabPolicy, setCollabPolicy] = useState<CollabPolicyMode>('inherit');
  const [collabAllowed, setCollabAllowed] = useState<string[]>([]);
  const [collabSearch, setCollabSearch] = useState('');
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [workspace, setWorkspace] = useState('');
  const [isolation, setIsolation] = useState<'shared' | 'persistent' | 'session'>('shared');
  const [reasoningEffort, setReasoningEffort] = useState('');
  const [maxSteps, setMaxSteps] = useState('');
  const [envProfIDs, setEnvProfIDs] = useState<string[]>([]);
  const [extraEnv, setExtraEnv] = useState<KVRow[]>([EMPTY_KV]);
  const [creating, setCreating] = useState(false);

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!justOpened) return;
    const initTask = tasks.find((it) => it.metadata.name === defaultTask)?.metadata.name || tasks[0]?.metadata.name || '';
    setTaskName(initTask);
    setTitle('');
    setSystemPrompt('');
    setPromptMode('append');
    setShowAgentPrompt(false);
    setCollabPolicy('inherit');
    setCollabAllowed([]);
    setCollabSearch('');
    setShowAdvanced(false);
    setWorkspace('');
    setIsolation('shared');
    setReasoningEffort('');
    setMaxSteps('');
    setEnvProfIDs([]);
    setExtraEnv([EMPTY_KV]);
  }, [open, defaultTask, tasks]);

  useEffect(() => {
    if (!open || taskName || !tasks.length) return;
    setTaskName(tasks.find((it) => it.metadata.name === defaultTask)?.metadata.name || tasks[0]?.metadata.name || '');
  }, [open, taskName, defaultTask, tasks]);

  const wsMap = useMemo(() => new Map(workspaces.map((w) => [w.metadata.name, w])), [workspaces]);
  const selectedTask = useMemo(() => tasks.find((it) => it.metadata.name === taskName) || null, [tasks, taskName]);
  const selectedTaskWS = useMemo(() => {
    const wsName = selectedTask?.spec?.workspace?.name;
    return wsName ? wsMap.get(wsName) || null : null;
  }, [selectedTask, wsMap]);
  const agentModel = useMemo(() => cleanTaskEnv(selectedTask, 'AI_MODEL'), [selectedTask]);
  const agentSystemPrompt = useMemo(() => cleanTaskEnv(selectedTask, 'AGENT_SYSTEM_PROMPT'), [selectedTask]);
  const agentCollabEnabled = useMemo(() => {
    if (!selectedTask) return false;
    return cleanTaskEnv(selectedTask, 'AX_ENABLE_COLLAB') === '1' || selectedTask.metadata?.labels?.collab === 'enabled';
  }, [selectedTask]);
  const agentCollabTargets = useMemo(() => {
    const raw = cleanTaskEnv(selectedTask, 'AX_COLLAB_ALLOWED_AGENTS') || cleanTaskEnv(selectedTask, 'AX_ALLOWED_COLLAB_AGENTS');
    return raw.split(',').map((s) => s.trim()).filter((s) => s && s !== '*');
  }, [selectedTask]);

  const candidateCollabTasks = useMemo(() => {
    if (!agentCollabEnabled) return [];
    const allowSet = agentCollabTargets.length > 0 ? new Set(agentCollabTargets.map((s) => s.toLowerCase())) : null;
    return tasks.filter((item) => {
      const tn = item.metadata.name;
      if (!tn || tn === taskName) return false;
      return !allowSet || allowSet.has(tn.toLowerCase());
    });
  }, [agentCollabEnabled, tasks, taskName, agentCollabTargets]);

  const filteredCollabTasks = useMemo(() => {
    const q = collabSearch.trim().toLowerCase();
    if (!q) return candidateCollabTasks;
    return candidateCollabTasks.filter((item) => `${item.metadata.name} ${getTaskRunner(item)} ${item.spec?.goal?.text || ''}`.toLowerCase().includes(q));
  }, [candidateCollabTasks, collabSearch]);

  useEffect(() => {
    if (!agentCollabEnabled) {
      setCollabPolicy('inherit');
      setCollabAllowed([]);
      return;
    }
    const allowedSet = new Set(candidateCollabTasks.map((it) => it.metadata.name));
    setCollabAllowed((prev) => {
      const next = prev.filter((name) => allowedSet.has(name));
      return next.length === prev.length ? prev : next;
    });
  }, [agentCollabEnabled, candidateCollabTasks]);

  const selectableWorkspaces = useMemo(
    () => workspaces.filter((w) => !isSystemWorkspace(w.metadata.name)),
    [workspaces],
  );

  const manualEnvCount = useMemo(
    () => extraEnv.filter((row) => row.key.trim() !== '').length,
    [extraEnv],
  );

  const advancedCount = (workspace ? 1 : 0)
    + (isolation !== 'shared' ? 1 : 0)
    + (reasoningEffort ? 1 : 0)
    + (maxSteps.trim() && Number.parseInt(maxSteps.trim(), 10) > 0 ? 1 : 0)
    + envProfIDs.length
    + manualEnvCount;

  const footerSummary = useMemo(() => {
    const parts: string[] = [];
    if (systemPrompt.trim()) {
      parts.push(promptMode === 'append' ? t('追加提示词', 'Append prompt') : t('覆盖提示词', 'Override prompt'));
    }
    if (agentCollabEnabled) {
      if (collabPolicy === 'disabled') {
        parts.push(t('本会话关闭子 Agent', 'Sub-agents off'));
      } else if (collabPolicy === 'selected' && collabAllowed.length > 0) {
        parts.push(t('限定 {n} 个子 Agent', '{n} sub-agents', { n: collabAllowed.length }));
      }
    }
    if (advancedCount > 0) {
      parts.push(t('{n} 项高级设置', '{n} advanced', { n: advancedCount }));
    }
    return parts.length ? parts.join(' · ') : t('沿用 Agent 默认配置', 'Uses Agent defaults');
  }, [systemPrompt, promptMode, agentCollabEnabled, collabPolicy, collabAllowed.length, advancedCount, t]);

  const handleCreate = async () => {
    if (!taskName || creating) return;
    const cleanAllowed = collabAllowed.filter((name) => name.trim() && name.trim() !== taskName);
    if (agentCollabEnabled && collabPolicy === 'selected' && !cleanAllowed.length) {
      onNotify(t('请至少选择 1 个允许协作的子 Agent，或切换为沿用默认', 'Select at least 1 allowed sub-agent or switch to Inherit'), 'err');
      return;
    }
    setCreating(true);
    const parsedSteps = Number.parseInt(maxSteps.trim(), 10);
    const trimmedPrompt = systemPrompt.trim();
    const extraEnvMap: Record<string, string> = {};
    for (const row of extraEnv) {
      const k = row.key.trim();
      if (k) extraEnvMap[k] = row.value;
    }
    const cfg = {
      title: title.trim() || undefined,
      workspace_name: workspace.trim() || undefined,
      sandbox_isolation: isolation,
      env_profile_ids: envProfIDs,
      extra_env: Object.keys(extraEnvMap).length ? extraEnvMap : undefined,
      system_prompt: trimmedPrompt || undefined,
      system_prompt_mode: trimmedPrompt ? promptMode : undefined,
      collab_enabled: agentCollabEnabled && collabPolicy === 'disabled' ? false : undefined,
      collab_allowed_agents: agentCollabEnabled && collabPolicy === 'selected' ? cleanAllowed : undefined,
      reasoning_effort: reasoningEffort || '',
      max_steps: Number.isFinite(parsedSteps) && parsedSteps > 0 ? parsedSteps : 0,
    };
    try {
      const c = await hubAPI.createTaskSession(taskName, cfg);
      onClose();
      onCreated({
        atespace: getActiveTenant(), task_name: taskName, session_id: c.session_id, title: c.title,
        workspace_name: c.workspace_name, sandbox_isolation: c.sandbox_isolation,
        memory_ids: c.memory_ids, env_profile_ids: c.env_profile_ids, extra_env: c.extra_env,
        skill_ids: c.skill_ids, mcp_bindings: c.mcp_bindings,
        system_prompt: c.system_prompt, system_prompt_mode: c.system_prompt_mode,
        collab_enabled: c.collab_enabled, collab_allowed_agents: c.collab_allowed_agents,
        model_config_id: c.model_config_id, reasoning_effort: c.reasoning_effort,
        max_steps: c.max_steps,
        message_count: 0, run_count: 0, total_tokens: 0, estimated_cost: 0,
        last_duration_ms: 0, total_duration_ms: 0, avg_duration_ms: 0, avg_first_token_ms: 0,
        running: false, last_updated_at: new Date().toISOString(),
      });
    } catch (err) {
      onNotify(t('新建会话失败：{err}', 'Failed to create session: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setCreating(false);
    }
  };

  const taskStatus = selectedTask ? getTaskStatusInfo(selectedTask, lang) : null;

  return (
    <Modal
      open={open}
      size="2xl"
      title={t('新建会话', 'New Session')}
      onClose={() => { if (!creating) onClose(); }}
      footer={(
        <div className="flex w-full items-center justify-between gap-4">
          <span className="truncate text-[11.5px] text-zinc-500 dark:text-zinc-400" title={footerSummary}>
            {footerSummary}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            <Btn disabled={creating} onClick={onClose}>{t('取消', 'Cancel')}</Btn>
            <Btn variant="primary" disabled={!taskName || creating} onClick={() => void handleCreate()}>
              {creating ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
              {t('创建会话', 'Create Session')}
            </Btn>
          </div>
        </div>
      )}
    >
      {!tasks.length ? (
        <p className="py-8 text-center text-xs text-zinc-500 dark:text-zinc-400">
          {t('当前空间没有可用 Agent，请先在「Agent」页面创建。', 'No available agents in this tenant. Create one in Agents first.')}
        </p>
      ) : (
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label="Agent">
              <InstancePicker
                tasks={tasks}
                value={taskName}
                disabled={creating}
                onChange={(next) => { if (next) setTaskName(next); }}
              />
            </Field>
            <Field label={t('会话标题', 'Session Title')}>
              <input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder={t('例如：支付接口排查', 'e.g. Payment API Debugging')}
                className={CLS.input}
              />
            </Field>
          </div>

          {selectedTask && taskStatus && (
            <div className="flex flex-wrap items-center gap-2 rounded-xl border border-zinc-200/80 bg-[#F7F8FB] px-3.5 py-2 text-[11.5px] text-zinc-600 dark:border-zinc-800 dark:bg-[#0D1017] dark:text-zinc-300">
              <Cpu className="h-3.5 w-3.5 shrink-0 text-indigo-500 dark:text-indigo-400" />
              <Badge tone="indigo">{runnerDisplayName(getTaskRunner(selectedTask), lang)}</Badge>
              {agentModel && <Badge mono>{agentModel}</Badge>}
              <Badge mono>CPU {selectedTaskWS?.spec?.profile?.resources?.limits?.cpu || t('默认', 'Default')}</Badge>
              <Badge mono>RAM {selectedTaskWS?.spec?.profile?.resources?.limits?.memory || t('默认', 'Default')}</Badge>
              <Badge tone={taskStatus.tone === 'ok' ? 'emerald' : taskStatus.tone === 'warn' ? 'amber' : 'slate'}>{taskStatus.label}</Badge>
            </div>
          )}

          <SectionCard
            title={t('会话提示词', 'Session Prompt')}
            icon={<FileText className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />}
            extra={(
              <div className="flex items-center gap-2">
                {systemPrompt.trim() && (
                  <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                    {t('{n} 字', '{n} chars', { n: systemPrompt.trim().length })}
                  </span>
                )}
                <Tabs
                  value={promptMode}
                  onChange={setPromptMode}
                  items={[
                    { id: 'append', label: t('追加', 'Append') },
                    { id: 'override', label: t('覆盖', 'Override') },
                  ]}
                />
              </div>
            )}
          >
            <textarea
              rows={3}
              value={systemPrompt}
              onChange={(e) => setSystemPrompt(e.target.value)}
              placeholder={promptMode === 'append'
                ? t('补充本次任务的额外要求，追加到 Agent 提示词之后', 'Add task-specific instructions appended after the Agent prompt')
                : t('替换 Agent 默认提示词，留空则沿用默认配置', 'Replace the Agent default prompt; leave empty to inherit')}
              className={`${CLS.textarea} min-h-[84px] resize-y leading-relaxed`}
            />
            {agentSystemPrompt && (
              <div className="rounded-lg border border-zinc-200/80 bg-white dark:border-zinc-800 dark:bg-[#151822]">
                <button
                  type="button"
                  onClick={() => setShowAgentPrompt((v) => !v)}
                  className="flex w-full items-center justify-between px-3 py-1.5 text-left text-[11px] font-medium text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"
                >
                  <span className="inline-flex items-center gap-1.5">
                    {showAgentPrompt ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                    {t('查看 Agent 默认提示词', 'View Agent default prompt')}
                  </span>
                  <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                    {t('{n} 字', '{n} chars', { n: agentSystemPrompt.length })}
                  </span>
                </button>
                {showAgentPrompt && (
                  <pre className="max-h-32 overflow-auto whitespace-pre-wrap break-words border-t border-zinc-200/80 bg-[#F7F8FB] px-3 py-2 text-[11px] leading-relaxed text-zinc-600 dark:border-zinc-800 dark:bg-[#0D1017] dark:text-zinc-300">
                    {agentSystemPrompt}
                  </pre>
                )}
              </div>
            )}
          </SectionCard>

          <SectionCard
            title={t('子 Agent 配置', 'Sub-Agent Scope')}
            icon={<Network className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />}
            extra={agentCollabEnabled ? (
              <Tabs
                value={collabPolicy}
                onChange={setCollabPolicy}
                items={[
                  { id: 'inherit', label: t('沿用默认', 'Inherit') },
                  { id: 'selected', label: t('限定子集', 'Restrict') },
                  { id: 'disabled', label: t('本会话关闭', 'Disable') },
                ]}
              />
            ) : (
              <Badge tone="slate">{t('未开启', 'Disabled')}</Badge>
            )}
          >
            {!agentCollabEnabled ? (
              <p className="text-xs text-zinc-500 dark:text-zinc-400">
                {t('当前 Agent 未开启多 Agent 协作，会话仅支持在 Agent 已授权范围内收窄，如需协作请先在 Agent 配置中开启。', 'Collaboration is off on this Agent. Sessions can only narrow authorized sub-agents; enable collaboration on the Agent first.')}
              </p>
            ) : collabPolicy === 'disabled' ? (
              <p className="rounded-lg border border-amber-200/80 bg-amber-50/70 px-3 py-2 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300">
                {t('当前会话不注入协作工具，服务端将拦截全部子 Agent 调用。', 'Collaboration tools are omitted and all sub-agent calls are blocked by the server.')}
              </p>
            ) : collabPolicy === 'inherit' ? (
              <div className="space-y-2">
                <p className="text-xs text-zinc-500 dark:text-zinc-400">
                  {agentCollabTargets.length > 0
                    ? t('沿用 Agent 允许调用的子 Agent 白名单。', 'Inherits the Agent allowed sub-agent list.')
                    : t('沿用 Agent 默认协作范围，可调用同空间全部可用 Agent。', 'Inherits Agent default collaboration scope across this tenant.')}
                </p>
                {agentCollabTargets.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {agentCollabTargets.map((target) => <Badge key={target} tone="violet" mono>{target}</Badge>)}
                  </div>
                )}
              </div>
            ) : (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <SearchInput
                    value={collabSearch}
                    onChange={setCollabSearch}
                    placeholder={t('搜索子 Agent 名称或说明', 'Search sub-agents')}
                    className="min-w-[180px] flex-1"
                  />
                  <div className="flex items-center gap-2 text-[11px]">
                    <span className="text-zinc-500 dark:text-zinc-400">
                      {t('已选 {n} / {total}', '{n} / {total} selected', { n: collabAllowed.length, total: candidateCollabTasks.length })}
                    </span>
                    {candidateCollabTasks.length > 0 && (
                      <button
                        type="button"
                        onClick={() => setCollabAllowed(candidateCollabTasks.map((it) => it.metadata.name))}
                        className="font-medium text-indigo-600 hover:underline dark:text-indigo-400"
                      >
                        {t('全选', 'All')}
                      </button>
                    )}
                    {collabAllowed.length > 0 && (
                      <button
                        type="button"
                        onClick={() => setCollabAllowed([])}
                        className="font-medium text-zinc-500 hover:underline dark:text-zinc-400"
                      >
                        {t('清空', 'Clear')}
                      </button>
                    )}
                  </div>
                </div>
                {filteredCollabTasks.length > 0 ? (
                  <div className="grid max-h-44 grid-cols-1 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
                    {filteredCollabTasks.map((item) => {
                      const tn = item.metadata.name;
                      const st = getTaskStatusInfo(item, lang);
                      return (
                        <CheckCard
                          key={tn}
                          checked={collabAllowed.includes(tn)}
                          accent="violet"
                          title={<span className="font-mono">{tn}</span>}
                          desc={item.spec?.goal?.text?.trim() || runnerDisplayName(getTaskRunner(item), lang)}
                          meta={<Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>}
                          onClick={() => setCollabAllowed((prev) => toggleItem(prev, tn))}
                        />
                      );
                    })}
                  </div>
                ) : (
                  <p className="rounded-lg border border-dashed border-zinc-200 bg-white px-3 py-3 text-center text-xs text-zinc-500 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-400">
                    {candidateCollabTasks.length > 0
                      ? t('未找到匹配的子 Agent', 'No matching sub-agents')
                      : t('当前空间暂无其他可选子 Agent', 'No other selectable sub-agents in this tenant')}
                  </p>
                )}
                <p className="text-[11px] text-zinc-500 dark:text-zinc-400">
                  {t('白名单由服务端在发现与调用环节强制校验，不会突破 Agent 授权边界。', 'Enforced by the server during discovery and invocation within the Agent boundary.')}
                </p>
              </div>
            )}
          </SectionCard>

          <div className="rounded-xl border border-zinc-200/80 bg-[#F7F8FB] dark:border-zinc-800 dark:bg-[#0D1017]">
            <button
              type="button"
              onClick={() => setShowAdvanced((v) => !v)}
              className="flex w-full items-center justify-between gap-2 px-3.5 py-2.5 text-left text-xs font-medium text-zinc-600 hover:text-zinc-900 dark:text-zinc-300 dark:hover:text-zinc-100"
            >
              <span className="inline-flex items-center gap-1.5">
                {showAdvanced ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                <SlidersHorizontal className="h-3.5 w-3.5 text-zinc-400" />
                <span>{t('高级设置', 'Advanced Settings')}</span>
              </span>
              {advancedCount > 0 ? (
                <Badge tone="indigo">{t('已配置 {n} 项', '{n} configured', { n: advancedCount })}</Badge>
              ) : (
                <span className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('环境、思考强度、步数与变量', 'Environment, reasoning, steps & env vars')}</span>
              )}
            </button>
            {showAdvanced && (
              <div className="space-y-3.5 border-t border-zinc-200/80 p-3.5 dark:border-zinc-800">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field label={t('工作环境', 'Environment')}>
                    <Select
                      value={workspace}
                      onChange={setWorkspace}
                      options={[
                        { value: '', label: t('跟随 Agent 默认环境', 'Use Agent Default') },
                        ...selectableWorkspaces.map((w) => ({ value: w.metadata.name, label: w.metadata.name })),
                      ]}
                    />
                  </Field>
                  <Field label={t('环境隔离模式', 'Environment Isolation')}>
                    <Select
                      value={isolation}
                      searchable={false}
                      onChange={(v) => setIsolation(v === 'session' ? 'session' : v === 'persistent' ? 'persistent' : 'shared')}
                      options={[
                        { value: 'shared', label: t('复用 Agent 持久环境', 'Reuse Agent persistent environment') },
                        { value: 'persistent', label: t('会话专属持久环境', 'Dedicated persistent session environment') },
                        { value: 'session', label: t('会话独立快照环境', 'Isolated per-session snapshot environment') },
                      ]}
                    />
                  </Field>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field label={t('思考强度', 'Reasoning Effort')}>
                    <Select
                      value={reasoningEffort}
                      searchable={false}
                      onChange={setReasoningEffort}
                      options={[
                        { value: '', label: t('跟随 Agent', 'Inherit Agent') },
                        { value: 'none', label: t('关闭', 'None') },
                        { value: 'minimal', label: t('极低', 'Minimal') },
                        { value: 'low', label: t('低', 'Low') },
                        { value: 'medium', label: t('中', 'Medium') },
                        { value: 'high', label: t('高', 'High') },
                        { value: 'xhigh', label: t('极高', 'XHigh') },
                      ]}
                    />
                  </Field>
                  <Field label={t('步数上限', 'Max Steps')}>
                    <input
                      type="number"
                      min={0}
                      value={maxSteps}
                      onChange={(e) => setMaxSteps(e.target.value)}
                      placeholder={t('不限', 'Unlimited')}
                      className={CLS.input}
                    />
                  </Field>
                </div>

                {envProfiles.length > 0 && (
                  <Field label={t('环境变量配置集 · 已选 {n}', 'Env Profiles · {n} selected', { n: envProfIDs.length })}>
                    <div className="grid max-h-32 grid-cols-1 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
                      {envProfiles.map((p) => (
                        <CheckCard
                          key={p.id}
                          checked={envProfIDs.includes(p.id)}
                          title={p.name}
                          desc={t('{n} 项变量', '{n} variables', { n: p.entries?.length || 0 })}
                          onClick={() => setEnvProfIDs((prev) => toggleItem(prev, p.id))}
                        />
                      ))}
                    </div>
                  </Field>
                )}

                <Field label={t('自定义环境变量', 'Extra Env Vars')}>
                  <KVEditor
                    rows={extraEnv}
                    onChange={setExtraEnv}
                    keyPlaceholder="ENV_KEY"
                    valPlaceholder={t('变量值，敏感键自动脱敏', 'Value, sensitive keys masked')}
                    addLabel={t('添加变量', 'Add Env Var')}
                  />
                </Field>
              </div>
            )}
          </div>
        </div>
      )}
    </Modal>
  );
}
