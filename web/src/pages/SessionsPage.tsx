import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowLeft, ArrowRight, Brain, Check, Cpu, Eye, GitBranch, Loader2, MessageSquare, MessagesSquare, Plus, RefreshCw, Send, SlidersHorizontal, Sparkles, Square } from 'lucide-react';
import { InlineApprovalBar } from '../components/ApprovalBanner';
import { DataTable } from '../components/DataTable';
import { DreamModal } from '../components/DreamModal';
import { InstancePicker } from '../components/InstancePicker';
import { MarkdownView } from '../components/MarkdownView';
import { MessageBubble } from '../components/MessageBubble';
import { SessionTiming, SessionTraceList } from '../components/SessionTiming';
import { TraceDrawer, formatCost, formatDuration, formatTokens, sourceMeta } from '../components/TraceDrawer';
import { Badge, Btn, CLS, CheckCard, Field, KVEditor, Modal, SearchInput, Select, Tabs, toggleItem, type KVRow } from '../components/ui';
import { hubAPI } from '../lib/api';
import { formatTime, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, AXWorkspace, AgentRunRecord, EnvProfile, GlobalSessionSummary, MCPServerItem, MemoryItem, MemorySourceSession, ModelConfig, SkillItem, ToolApproval, TranscriptMessage } from '../types/api';

export interface SessionScope { task?: string; agentID?: string; sessionID?: string }
const PAGE_SIZE = 30;
const skey = (s: Pick<GlobalSessionSummary, 'task_name' | 'session_id'>) => `${s.task_name}:${s.session_id}`;
const EMPTY_KV: KVRow = { key: '', value: '' };
const EMPTY_WS: AXWorkspace[] = [];
const EMPTY_MODELS: ModelConfig[] = [];

export function SessionsPage({ tasks, workspaces = EMPTY_WS, models = EMPTY_MODELS, canManage = true, scope, onScopeChange, onOpenAgent, onApprovalsChanged, onNotify, onCopy, onPreviewArtifact }: {
  tasks: AXTask[]; workspaces?: AXWorkspace[]; models?: ModelConfig[]; canManage?: boolean;
  scope: SessionScope; onScopeChange: (s: SessionScope) => void;
  onOpenAgent: (name: string) => void; onApprovalsChanged?: () => void; onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'running'>('all');
  const [page, setPage] = useState(0);
  const [sessions, setSessions] = useState<GlobalSessionSummary[]>([]);
  const [activeSession, setActiveSession] = useState<GlobalSessionSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [detailLoading, setDetailLoading] = useState(false);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const [traceID, setTraceID] = useState<string | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [modalMode, setModalMode] = useState<'create' | 'edit'>('create');
  const [newTask, setNewTask] = useState('');
  const [sessTitle, setSessTitle] = useState('');
  const [sessMemIDs, setSessMemIDs] = useState<string[]>([]);
  const [sessEnvProfIDs, setSessEnvProfIDs] = useState<string[]>([]);
  const [sessExtraEnv, setSessExtraEnv] = useState<KVRow[]>([EMPTY_KV]);
  const [sessSkillIDs, setSessSkillIDs] = useState<string[]>([]);
  const [sessMCPIDs, setSessMCPIDs] = useState<string[]>([]);
  const [sessSystemPrompt, setSessSystemPrompt] = useState('');
  const [sessModelID, setSessModelID] = useState('');
  const [sessMaxSteps, setSessMaxSteps] = useState('');
  const [memSearch, setMemSearch] = useState('');
  const [previewMem, setPreviewMem] = useState<MemoryItem | null>(null);
  const [creating, setCreating] = useState(false);
  const [memories, setMemories] = useState<MemoryItem[]>([]);
  const [envProfiles, setEnvProfiles] = useState<EnvProfile[]>([]);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [mcpServers, setMCPServers] = useState<MCPServerItem[]>([]);
  const [selectedForDream, setSelectedForDream] = useState<GlobalSessionSummary[]>([]);
  const [dreamOpen, setDreamOpen] = useState(false);
  const [listFilterTask, setListFilterTask] = useState<string | undefined>(() => (!scope.sessionID ? scope.task : undefined));
  const [listFilterAgent, setListFilterAgent] = useState<string | undefined>(() => (!scope.sessionID ? scope.agentID : undefined));

  const inDetail = Boolean(scope.sessionID);
  const refresh = useCallback(() => setRevision((v) => v + 1), []);
  const taskNameSet = useMemo(() => new Set(tasks.map((item) => item.metadata.name)), [tasks]);
  const memoryMap = useMemo(() => new Map(memories.map((m) => [m.id, m])), [memories]);
  const wsMap = useMemo(() => new Map(workspaces.map((w) => [w.metadata.name, w])), [workspaces]);

  const loadLibrary = useCallback(async () => {
    try {
      const [mRes, eRes, sRes, mcpRes] = await Promise.all([
        hubAPI.listMemories().catch(() => ({ memories: [] })),
        hubAPI.listEnvProfiles().catch(() => ({ env_profiles: [] })),
        hubAPI.listSkills().catch(() => ({ skills: [] })),
        hubAPI.listMCPServers().catch(() => ({ mcp_servers: [] })),
      ]);
      setMemories(mRes.memories || []);
      setEnvProfiles((eRes.env_profiles || []).filter((p) => p.enabled !== false));
      setSkills(sRes.skills || []);
      setMCPServers((mcpRes.mcp_servers || []).filter((m) => m.enabled !== false));
    } catch { /* ignore */ }
  }, []);

  useEffect(() => { void loadLibrary(); }, [loadLibrary]);

  // Keep list filters synced when navigating to list view with a task/agent scope
  useEffect(() => {
    if (!scope.sessionID) {
      setActiveSession(null);
      setListFilterTask(scope.task);
      setListFilterAgent(scope.agentID);
    }
  }, [scope.sessionID, scope.task, scope.agentID]);

  // Fetch paginated list when in List View
  useEffect(() => {
    if (inDetail) return;
    let alive = true;
    setLoading(true); setError('');
    const timer = window.setTimeout(async () => {
      try {
        const res = await hubAPI.listGlobalSessions({
          task: listFilterTask,
          agent_id: listFilterAgent,
          q: query.trim() || undefined,
          limit: PAGE_SIZE + 1,
          offset: page * PAGE_SIZE,
        });
        if (!alive) return;
        setSessions(res.sessions || []);
      } catch (err) {
        if (alive) setError((err as Error).message);
      } finally {
        if (alive) setLoading(false);
      }
    }, query ? 250 : 0);
    return () => { alive = false; clearTimeout(timer); };
  }, [inDetail, listFilterTask, listFilterAgent, query, page, revision]);

  // Fetch or refresh active session summary when in Detail View (handles deep links and live updates)
  useEffect(() => {
    if (!scope.sessionID) return;
    let alive = true;
    setDetailLoading(true); setError('');
    const targetTask = scope.task || activeSession?.task_name;
    const targetSID = scope.sessionID;
    hubAPI.listGlobalSessions({
      task: targetTask,
      agent_id: scope.agentID,
      session_id: targetSID,
      limit: 5,
    })
      .then((res) => {
        if (!alive) return;
        const rows = res.sessions || [];
        const match = rows.find((s) => (!targetTask || s.task_name === targetTask) && (s.session_id === targetSID || s.agent_session_id === targetSID)) || rows[0] || null;
        if (match) {
          setActiveSession(match);
        } else if (targetTask) {
          setActiveSession((prev) => prev || {
            atespace: 'default', task_name: targetTask, session_id: targetSID,
            message_count: 0, run_count: 0, total_tokens: 0, estimated_cost: 0,
            last_duration_ms: 0, total_duration_ms: 0, avg_duration_ms: 0, avg_first_token_ms: 0,
            running: false, last_updated_at: new Date().toISOString(),
          });
        } else {
          setActiveSession(null);
        }
      })
      .catch((err) => { if (alive) setError((err as Error).message); })
      .finally(() => { if (alive) setDetailLoading(false); });
    return () => { alive = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scope.sessionID, scope.task, scope.agentID, revision]);

  // Auto-poll while running/waking in either List or Detail view
  useEffect(() => {
    const busy = inDetail
      ? Boolean(activeSession?.running || activeSession?.latest_start?.pending || activeSession?.latest_wake?.pending)
      : sessions.some((s) => s.running || s.latest_start?.pending || s.latest_wake?.pending);
    if (!busy) return;
    const timer = window.setTimeout(refresh, 3000);
    return () => clearTimeout(timer);
  }, [inDetail, activeSession, sessions, refresh]);

  const openSessionDetail = useCallback((s: GlobalSessionSummary) => {
    setActiveSession(s);
    onScopeChange({ task: s.task_name, sessionID: s.session_id, ...(s.smart_agent_id ? { agentID: s.smart_agent_id } : {}) });
  }, [onScopeChange]);

  const backToList = useCallback(() => {
    setActiveSession(null);
    onScopeChange({ ...(listFilterTask ? { task: listFilterTask } : {}), ...(listFilterAgent ? { agentID: listFilterAgent } : {}) });
  }, [listFilterAgent, listFilterTask, onScopeChange]);

  const buildExtraEnvMap = () => {
    const out: Record<string, string> = {};
    for (const row of sessExtraEnv) {
      const k = row.key.trim();
      if (k) out[k] = row.value;
    }
    return Object.keys(out).length ? out : undefined;
  };

  const createOrUpdateSession = async () => {
    if (!newTask || creating) return;
    setCreating(true);
    const parsedSteps = Number.parseInt(sessMaxSteps.trim(), 10);
    const cfg = {
      title: sessTitle.trim() || undefined,
      memory_ids: sessMemIDs,
      env_profile_ids: sessEnvProfIDs,
      extra_env: buildExtraEnvMap(),
      skill_ids: sessSkillIDs,
      mcp_bindings: sessMCPIDs.map((id) => ({ mcp_id: id })),
      system_prompt: sessSystemPrompt.trim() || undefined,
      model_config_id: sessModelID || undefined,
      max_steps: Number.isFinite(parsedSteps) && parsedSteps > 0 ? parsedSteps : 0,
    };
    try {
      if (modalMode === 'edit' && activeSession) {
        const updated = await hubAPI.updateTaskSessionConfig(activeSession.task_name, activeSession.session_id, cfg);
        setActiveSession((prev) => (prev ? { ...prev, title: updated.title, memory_ids: updated.memory_ids, env_profile_ids: updated.env_profile_ids, extra_env: updated.extra_env, skill_ids: updated.skill_ids, mcp_bindings: updated.mcp_bindings, system_prompt: updated.system_prompt, model_config_id: updated.model_config_id, max_steps: updated.max_steps } : prev));
        setModalOpen(false);
        onNotify(t('会话配置已更新，将在下轮对话生效', 'Session config updated; takes effect on next turn'), 'ok');
        refresh();
        return;
      }
      const c = await hubAPI.createTaskSession(newTask, cfg);
      setModalOpen(false);
      setPage(0);
      const created: GlobalSessionSummary = {
        atespace: 'default', task_name: newTask, session_id: c.session_id, title: c.title,
        memory_ids: c.memory_ids, env_profile_ids: c.env_profile_ids, extra_env: c.extra_env,
        skill_ids: c.skill_ids, mcp_bindings: c.mcp_bindings, system_prompt: c.system_prompt, model_config_id: c.model_config_id,
        max_steps: c.max_steps,
        message_count: 0, run_count: 0, total_tokens: 0, estimated_cost: 0,
        last_duration_ms: 0, total_duration_ms: 0, avg_duration_ms: 0, avg_first_token_ms: 0,
        running: false, last_updated_at: new Date().toISOString(),
      };
      setActiveSession(created);
      onScopeChange({ task: newTask, sessionID: c.session_id });
      refresh();
    } catch (err) {
      onNotify(t(modalMode === 'edit' ? '更新会话配置失败：{err}' : '新建会话失败：{err}', modalMode === 'edit' ? 'Failed to update session config: {err}' : 'Failed to create session: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setCreating(false);
    }
  };

  const pageRows = useMemo(() => sessions.slice(0, PAGE_SIZE), [sessions]);
  const hasMore = sessions.length > PAGE_SIZE;
  const runningCnt = useMemo(() => pageRows.filter((s) => s.running).length, [pageRows]);
  const visibleRows = useMemo(() => (statusFilter === 'running' ? pageRows.filter((s) => s.running) : pageRows), [pageRows, statusFilter]);
  const selectedDreamKeys = useMemo(() => new Set(selectedForDream.map(skey)), [selectedForDream]);

  const toggleDreamPick = useCallback((s: GlobalSessionSummary) => {
    const k = skey(s);
    setSelectedForDream((prev) => (prev.some((x) => skey(x) === k) ? prev.filter((x) => skey(x) !== k) : [...prev, s]));
  }, []);

  const dreamPreselected = useMemo<MemorySourceSession[]>(() => selectedForDream.map((s) => ({
    atespace: s.atespace, task_name: s.task_name, session_id: s.session_id,
    smart_agent_id: s.smart_agent_id, smart_agent_name: s.smart_agent_name, title: s.title,
  })), [selectedForDream]);

  const filteredModalMemories = useMemo(() => {
    const q = memSearch.trim().toLowerCase();
    if (!q) return memories;
    return memories.filter((m) => `${m.name} ${m.slug} ${m.summary || ''} ${m.description || ''}`.toLowerCase().includes(q));
  }, [memories, memSearch]);

  const selectedTaskObj = useMemo(() => tasks.find((item) => item.metadata.name === newTask) || null, [tasks, newTask]);
  const selectedTaskWS = useMemo(() => {
    const wsName = selectedTaskObj?.spec?.workspace?.name;
    return wsName ? wsMap.get(wsName) || null : null;
  }, [selectedTaskObj, wsMap]);

  const columns = useMemo<ColumnDef<GlobalSessionSummary, unknown>[]>(() => [
    {
      id: 'pick',
      header: () => <span className="sr-only">{t('选择', 'Select')}</span>,
      enableSorting: false,
      cell: ({ row: { original: s } }) => {
        const checked = selectedDreamKeys.has(skey(s));
        return (
          <button
            type="button"
            title={t('勾选用于 Dreaming 提炼记忆', 'Select for Dreaming')}
            onClick={(e) => { e.stopPropagation(); toggleDreamPick(s); }}
            className={`grid h-4 w-4 place-items-center rounded border transition ${checked ? 'border-violet-600 bg-violet-600 text-white' : 'border-slate-300 bg-white hover:border-violet-400 dark:border-zinc-700 dark:bg-zinc-900'}`}
          >
            {checked && <Check className="h-2.5 w-2.5" />}
          </button>
        );
      },
    },
    {
      id: 'session',
      header: t('会话 / 最近消息', 'Session / Latest Message'),
      accessorFn: (r) => `${r.title || ''} ${r.last_prompt || r.last_message || ''} ${r.agent_session_id || r.session_id} ${r.smart_agent_name || r.task_name}`,
      cell: ({ row: { original: s } }) => {
        const title = (s.title || s.last_prompt || s.last_message || '').trim();
        return (
          <div className="max-w-[270px] min-w-0">
            <button
              type="button"
              onClick={() => openSessionDetail(s)}
              className="flex max-w-full items-center gap-2 text-left font-semibold text-slate-800 hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400"
            >
              <span className={`h-2 w-2 shrink-0 rounded-full ${s.running ? 'animate-pulse bg-blue-500' : 'bg-slate-300 dark:bg-zinc-600'}`} />
              <span className="truncate">{title || t('新会话', 'New Session')}</span>
            </button>
            <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-slate-500">
              <span className="max-w-[150px] truncate font-mono" title={s.session_id}>{s.agent_session_id || s.session_id}</span>
              {(s.memory_ids?.length || 0) > 0 && <Badge tone="violet"><Brain className="mr-0.5 inline h-2.5 w-2.5" /> {s.memory_ids?.length}</Badge>}
              {(s.skill_ids?.length || 0) > 0 && <Badge tone="emerald">Skill {s.skill_ids?.length}</Badge>}
              {(s.mcp_bindings?.length || 0) > 0 && <Badge tone="indigo">MCP {s.mcp_bindings?.length}</Badge>}
              {((s.env_profile_ids?.length || 0) + Object.keys(s.extra_env || {}).length) > 0 && (
                <Badge tone="blue"><SlidersHorizontal className="mr-0.5 inline h-2.5 w-2.5" /> {(s.env_profile_ids?.length || 0) + Object.keys(s.extra_env || {}).length}</Badge>
              )}
              {(s.sources || []).map((src) => <Badge key={src}>{sourceMeta(src, lang).label}</Badge>)}
            </div>
          </div>
        );
      },
    },
    {
      id: 'instance',
      header: t('所属实例 / 应用', 'Instance / App'),
      accessorFn: (r) => `${r.smart_agent_name || ''} ${r.task_name}`,
      cell: ({ row: { original: s } }) => {
        const avail = taskNameSet.has(s.task_name);
        return (
          <div className="max-w-[150px] min-w-0 text-xs">
            <div className="truncate font-medium text-slate-800 dark:text-zinc-100" title={s.smart_agent_name || s.task_name}>{s.smart_agent_name || s.task_name}</div>
            {s.smart_agent_name && s.smart_agent_name !== s.task_name && (
              <div className="mt-0.5 truncate font-mono text-[11px] text-slate-400" title={s.task_name}>{s.task_name}</div>
            )}
            {!avail && !s.smart_agent_id && (
              <div className="mt-0.5 truncate text-[10.5px] text-slate-400">{t('实例已移除（只读）', 'Instance removed (read-only)')}</div>
            )}
          </div>
        );
      },
    },
    {
      id: 'status',
      header: t('状态', 'Status'),
      accessorFn: (r) => (r.running ? t('执行中', 'Running') : t('空闲', 'Idle')),
      cell: ({ row: { original: s } }) => (
        <div className="space-y-1 whitespace-nowrap">
          <Badge tone={s.running ? 'blue' : 'slate'}>{s.running ? t('执行中', 'Running') : t('空闲', 'Idle')}</Badge>
          {s.latest_wake && (
            <div className="font-mono text-[10.5px] text-slate-400">
              {t('唤醒 {state}', 'Wake {state}', {
                state: s.latest_wake.pending ? t('进行中', 'in progress') : s.latest_wake.failure ? t('失败', 'failed') : formatDuration(s.latest_wake.duration_ms),
              })}
            </div>
          )}
        </div>
      ),
    },
    {
      id: 'activity',
      header: t('消息 / 耗时', 'Messages / Latency'),
      accessorFn: (r) => r.message_count,
      cell: ({ row: { original: s } }) => (
        <div className="whitespace-nowrap text-xs tabular-nums">
          <div className="font-medium text-slate-700 dark:text-zinc-200">{t('{n} 条消息', '{n} msgs', { n: s.message_count })}</div>
          <div className="mt-0.5 text-[11px] text-slate-500">
            {t('{runs} 次调用 · 最近 {dur}', '{runs} runs · Last {dur}', { runs: s.run_count, dur: formatDuration(s.last_duration_ms) })}
          </div>
        </div>
      ),
    },
    {
      id: 'usage',
      header: t('用量 / 费用', 'Usage / Cost'),
      accessorFn: (r) => r.total_tokens,
      cell: ({ row: { original: s } }) => (
        <div className="whitespace-nowrap font-mono text-xs tabular-nums">
          <div className="text-slate-700 dark:text-zinc-200">{formatTokens(s.total_tokens)}</div>
          <div className="mt-0.5 text-[11px] text-slate-500">{formatCost(s.estimated_cost, s.cost_currency)}</div>
        </div>
      ),
    },
    {
      id: 'updated',
      header: t('最近活跃', 'Last Active'),
      accessorFn: (r) => r.last_updated_at,
      cell: ({ row: { original: s } }) => <span className="whitespace-nowrap font-mono text-xs text-slate-500">{formatTime(s.last_updated_at, lang)}</span>,
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      enableSorting: false,
      cell: ({ row: { original: s } }) => (
        <div className="flex flex-nowrap items-center gap-1.5 whitespace-nowrap">
          <Btn variant="primary" size="xs" onClick={() => openSessionDetail(s)}>
            <Eye className="h-3.5 w-3.5" /> {t('详情', 'Details')}
          </Btn>
          {taskNameSet.has(s.task_name) && (
            <Btn size="xs" onClick={() => onOpenAgent(s.task_name)}>
              {t('实例', 'Instance')} <ArrowRight className="h-3 w-3" />
            </Btn>
          )}
        </div>
      ),
    },
  ], [lang, onOpenAgent, openSessionDetail, selectedDreamKeys, t, taskNameSet, toggleDreamPick]);

  const openNewModal = () => {
    setModalMode('create');
    setNewTask(tasks.find((item) => item.metadata.name === (listFilterTask || activeSession?.task_name))?.metadata.name || tasks[0]?.metadata.name || '');
    setSessTitle('');
    setSessMemIDs([]);
    setSessEnvProfIDs([]);
    setSessExtraEnv([EMPTY_KV]);
    setSessSkillIDs([]);
    setSessMCPIDs([]);
    setSessSystemPrompt('');
    setSessModelID('');
    setSessMaxSteps('');
    setMemSearch('');
    void loadLibrary();
    setModalOpen(true);
  };

  const openEditConfigModal = () => {
    if (!activeSession) return;
    setModalMode('edit');
    setNewTask(activeSession.task_name);
    setSessTitle(activeSession.title || '');
    setSessMemIDs(activeSession.memory_ids || []);
    setSessEnvProfIDs(activeSession.env_profile_ids || []);
    setSessSkillIDs(activeSession.skill_ids || []);
    setSessMCPIDs((activeSession.mcp_bindings || []).map((b) => b.mcp_id));
    setSessSystemPrompt(activeSession.system_prompt || '');
    setSessModelID(activeSession.model_config_id || '');
    const entries = Object.entries(activeSession.extra_env || {}).map(([key, value]) => ({ key, value }));
    setSessExtraEnv(entries.length ? entries : [EMPTY_KV]);
    setSessMaxSteps(activeSession.max_steps ? String(activeSession.max_steps) : '');
    setMemSearch('');
    void loadLibrary();
    setModalOpen(true);
  };

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className={`${CLS.header} flex items-center justify-between gap-4`}>
        <div className="flex min-w-0 items-center gap-3">
          {inDetail ? (
            <>
              <Btn size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('列表', 'Sessions')}</Btn>
              <div className="flex min-w-0 items-center gap-2">
                <span className={`h-2 w-2 shrink-0 rounded-full ${activeSession?.running ? 'animate-pulse bg-blue-500' : 'bg-slate-300 dark:bg-zinc-600'}`} />
                <h1 className="truncate text-[16px] font-semibold tracking-tight">
                  {activeSession?.title || activeSession?.smart_agent_name || activeSession?.task_name || scope.task || t('会话详情', 'Session Detail')}
                </h1>
                <Badge mono className="max-w-[200px] truncate">{activeSession?.agent_session_id || activeSession?.session_id || scope.sessionID}</Badge>
                {(activeSession?.memory_ids || []).map((mid) => {
                  const m = memoryMap.get(mid);
                  return (
                    <button key={mid} type="button" onClick={() => { if (m) setPreviewMem(m); }}>
                      <Badge tone="violet"><Brain className="mr-0.5 inline h-2.5 w-2.5" /> {m?.name || mid}</Badge>
                    </button>
                  );
                })}
                {(activeSession?.sources || []).map((src) => <Badge key={src}>{sourceMeta(src, lang).label}</Badge>)}
              </div>
            </>
          ) : (
            <h1 className="flex items-center gap-2 text-[17px] font-semibold tracking-tight">
              <MessagesSquare className="h-4.5 w-4.5 text-blue-600 dark:text-blue-400" />
              {t('会话', 'Sessions')}
            </h1>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Btn disabled={inDetail ? detailLoading : loading} onClick={refresh}>
            <RefreshCw className={`h-3.5 w-3.5 ${(inDetail ? detailLoading : loading) ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
          </Btn>
          {inDetail && activeSession && taskNameSet.has(activeSession.task_name) && !activeSession.smart_agent_id && (
            <Btn onClick={openEditConfigModal}>
              <SlidersHorizontal className="h-3.5 w-3.5" /> {t('记忆与环境', 'Memories & Env')}
            </Btn>
          )}
          {inDetail && activeSession && (
            <Btn onClick={() => { setSelectedForDream([activeSession]); setDreamOpen(true); }}>
              <Sparkles className="h-3.5 w-3.5 text-violet-500" /> {t('Dreaming', 'Dream')}
            </Btn>
          )}
          {inDetail && activeSession && taskNameSet.has(activeSession.task_name) && (
            <Btn onClick={() => onOpenAgent(activeSession.task_name)}>
              {t('实例详情', 'Instance Details')} <ArrowRight className="h-3.5 w-3.5" />
            </Btn>
          )}
          {!inDetail && selectedForDream.length > 0 && (
            <Btn onClick={() => setDreamOpen(true)}>
              <Sparkles className="h-3.5 w-3.5 text-violet-500" />
              {t('Dreaming 提炼 ({n})', 'Dream ({n})', { n: selectedForDream.length })}
            </Btn>
          )}
          {!inDetail && (
            <Btn variant="primary" onClick={openNewModal}>
              <Plus className="h-3.5 w-3.5" /> {t('新建会话', 'New Session')}
            </Btn>
          )}
        </div>
      </header>

      {!inDetail ? (
        <div className="flex-1 overflow-y-auto px-7 py-5">
          <div className="mb-3.5 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <SearchInput
                value={query}
                onChange={(v) => { setQuery(v); setPage(0); }}
                placeholder={t('搜索会话 ID、实例或最近消息', 'Search session ID, instance, or latest message')}
                className="w-72"
              />
              <InstancePicker
                tasks={tasks}
                value={listFilterAgent ? '' : listFilterTask || ''}
                allowAll
                customLabel={listFilterAgent ? t('应用 · {id}', 'App · {id}', { id: listFilterAgent }) : undefined}
                onChange={(next) => {
                  const nextTask = next || undefined;
                  setListFilterAgent(undefined);
                  setListFilterTask(nextTask);
                  onScopeChange({ ...(nextTask ? { task: nextTask } : {}) });
                  setPage(0);
                }}
                className="w-56"
              />
              <Tabs
                value={statusFilter}
                onChange={setStatusFilter}
                items={[
                  { id: 'all', label: t('全部', 'All'), badge: pageRows.length },
                  { id: 'running', label: t('执行中', 'Running'), badge: runningCnt || '' },
                ]}
              />
            </div>
            <span className="text-xs text-slate-400">
              {t('当前页 {n} 条', '{n} on page', { n: visibleRows.length })}
            </span>
          </div>

          {error && (
            <div role="alert" className="mb-3 rounded-xl border border-red-200 bg-red-50 px-4 py-2.5 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/60 dark:text-red-300">
              {error}
            </div>
          )}

          {loading && !pageRows.length ? (
            <div className={`${CLS.card} flex items-center justify-center gap-2 py-16 text-xs text-slate-400`}>
              <Loader2 className="h-4 w-4 animate-spin" />
              <span>{t('正在加载会话列表…', 'Loading sessions...')}</span>
            </div>
          ) : (
            <>
              <DataTable
                data={visibleRows}
                columns={columns}
                pageSize={PAGE_SIZE}
                emptyText={query || listFilterTask || listFilterAgent || statusFilter === 'running' ? t('未找到匹配的会话', 'No matching sessions') : t('暂无会话', 'No sessions yet')}
              />
              {(page > 0 || hasMore) && (
                <div className="mt-3 flex items-center justify-between text-xs text-slate-500 dark:text-zinc-400">
                  <span>{t('第 {p} 页（每页最多 {sz} 条）', 'Page {p} (up to {sz} per page)', { p: page + 1, sz: PAGE_SIZE })}</span>
                  <div className="flex items-center gap-2">
                    <Btn size="xs" disabled={!page || loading} onClick={() => setPage((p) => Math.max(0, p - 1))}>{t('上一页', 'Prev')}</Btn>
                    <Btn size="xs" disabled={!hasMore || loading} onClick={() => setPage((p) => p + 1)}>{t('下一页', 'Next')}</Btn>
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {error && !activeSession ? (
            <div className="m-auto max-w-md space-y-3 text-center">
              <p role="alert" className="text-xs text-red-500">{error}</p>
              <Btn size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('返回列表', 'Back to List')}</Btn>
            </div>
          ) : !activeSession ? (
            <div className="m-auto flex flex-col items-center gap-3 text-xs text-slate-500">
              {detailLoading ? (
                <><Loader2 className="h-5 w-5 animate-spin text-slate-400" /><span>{t('正在加载会话详情…', 'Loading session details...')}</span></>
              ) : (
                <>
                  <MessagesSquare className="h-8 w-8 text-slate-300" />
                  <span>{t('未找到该会话', 'Session not found')}</span>
                  <Btn size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('返回列表', 'Back to List')}</Btn>
                </>
              )}
            </div>
          ) : (
            <Conversation
              key={skey(activeSession)}
              session={activeSession}
              revision={revision}
              available={taskNameSet.has(activeSession.task_name)}
              canManage={canManage}
              onRefresh={refresh}
              onApprovalsChanged={onApprovalsChanged}
              onCopy={onCopy}
              onNotify={onNotify}
              onPreviewArtifact={onPreviewArtifact}
              onTrace={setTraceID}
            />
          )}
        </div>
      )}

      <Modal
        open={modalOpen}
        size="xl"
        title={modalMode === 'edit' ? t('会话记忆与环境配置', 'Session Memories & Environment') : t('新建会话（复用实例）', 'New Session (Reuse Instance)')}
        onClose={() => { if (!creating) setModalOpen(false); }}
        footer={(
          <>
            <Btn disabled={creating} onClick={() => setModalOpen(false)}>{t('取消', 'Cancel')}</Btn>
            <Btn variant="primary" disabled={!newTask || creating} onClick={() => void createOrUpdateSession()}>
              {creating ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
              {modalMode === 'edit' ? t('保存配置', 'Save Config') : t('创建会话', 'Create Session')}
            </Btn>
          </>
        )}
      >
        {tasks.length ? (
          <div className="space-y-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('Agent 实例', 'Agent Instance')}>
                <InstancePicker
                  tasks={tasks}
                  value={newTask}
                  disabled={creating || modalMode === 'edit'}
                  onChange={(next) => { if (next) setNewTask(next); }}
                />
              </Field>
              <Field label={t('会话标题（可选）', 'Session Title (optional)')}>
                <input value={sessTitle} onChange={(e) => setSessTitle(e.target.value)} placeholder={t('例如：支付接口排查', 'e.g. Payment API Debugging')} className={CLS.input} />
              </Field>
            </div>

            {selectedTaskObj && (() => {
              const st = getTaskStatusInfo(selectedTaskObj, lang);
              return (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200/80 bg-slate-50/70 px-3.5 py-2.5 text-xs dark:border-zinc-800 dark:bg-zinc-950/50">
                <div className="flex flex-wrap items-center gap-2">
                  <Cpu className="h-3.5 w-3.5 text-slate-400" />
                  <span className="font-medium text-slate-700 dark:text-zinc-200">{t('复用实例资源', 'Instance Resources')}:</span>
                  <Badge tone="blue">{runnerDisplayName(getTaskRunner(selectedTaskObj), lang)}</Badge>
                  <Badge mono>CPU {selectedTaskWS?.spec?.profile?.resources?.limits?.cpu || t('默认', 'Default')}</Badge>
                  <Badge mono>RAM {selectedTaskWS?.spec?.profile?.resources?.limits?.memory || t('默认', 'Default')}</Badge>
                  {selectedTaskObj.spec?.workspace?.name && <Badge mono>{selectedTaskObj.spec.workspace.name}</Badge>}
                  <Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>
                </div>
                <div className="flex items-center gap-1.5">
                  <span className="text-[11px] text-slate-400">{t('步数上限', 'Max Steps')}</span>
                  <input
                    type="number"
                    min={0}
                    max={100}
                    value={sessMaxSteps}
                    onChange={(e) => setSessMaxSteps(e.target.value)}
                    placeholder={t('默认', 'Auto')}
                    className="h-7 w-20 rounded-lg border border-slate-200 bg-white px-2 text-xs dark:border-zinc-700 dark:bg-zinc-900"
                  />
                </div>
              </div>
              );
            })()}

            <Field label={t('挂载记忆 ({n} 已选)', 'Mounted Memories ({n} selected)', { n: sessMemIDs.length })}>
              {memories.length ? (
                <div className="space-y-2">
                  <SearchInput value={memSearch} onChange={setMemSearch} placeholder={t('搜索记忆名称或摘要…', 'Search memories...')} className="w-full" />
                  <div className="grid max-h-44 grid-cols-1 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
                    {filteredModalMemories.map((m) => (
                      <div key={m.id} className="relative">
                        <CheckCard
                          checked={sessMemIDs.includes(m.id)}
                          accent="violet"
                          title={m.name}
                          code={`${m.slug}.md · v${m.version}`}
                          desc={m.summary || m.description || m.content.slice(0, 80)}
                          onClick={() => setSessMemIDs((prev) => toggleItem(prev, m.id))}
                        />
                        <button
                          type="button"
                          onClick={(e) => { e.stopPropagation(); setPreviewMem(m); }}
                          title={t('预览记忆原文', 'Preview memory')}
                          className="absolute top-2 right-2 rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                        >
                          <Eye className="h-3 w-3" />
                        </button>
                      </div>
                    ))}
                  </div>
                </div>
              ) : (
                <p className="rounded-xl border border-dashed border-slate-200 px-3 py-2.5 text-xs text-slate-400 dark:border-zinc-800">
                  {t('暂无记忆文档。可前往「记忆」上传 .md 或勾选历史会话执行 Dreaming 生成。', 'No memories yet. Upload .md files or run Dreaming on sessions in Memories.')}
                </p>
              )}
            </Field>

            {skills.length > 0 && (
              <Field label={t('挂载 Skill · 已选 {n}', 'Mounted Skills · {n} selected', { n: sessSkillIDs.length })}>
                <div className="grid max-h-36 grid-cols-1 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
                  {skills.map((sk) => (
                    <CheckCard
                      key={sk.id}
                      checked={sessSkillIDs.includes(sk.id)}
                      accent="blue"
                      title={sk.name}
                      code={sk.slug}
                      desc={sk.description || sk.content.slice(0, 72)}
                      onClick={() => setSessSkillIDs((prev) => toggleItem(prev, sk.id))}
                    />
                  ))}
                </div>
              </Field>
            )}

            {mcpServers.length > 0 && (
              <Field label={t('挂载 MCP · 已选 {n}', 'Mounted MCP · {n} selected', { n: sessMCPIDs.length })}>
                <div className="grid max-h-36 grid-cols-1 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
                  {mcpServers.map((m) => (
                    <CheckCard
                      key={m.id}
                      checked={sessMCPIDs.includes(m.id)}
                      accent="blue"
                      title={m.name}
                      code={`${m.slug} · ${m.transport}`}
                      desc={m.description || m.endpoint || m.command || ''}
                      onClick={() => setSessMCPIDs((prev) => toggleItem(prev, m.id))}
                    />
                  ))}
                </div>
              </Field>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              {models.length > 0 && (
                <Field label={t('会话模型覆盖', 'Session Model Override')}>
                  <Select
                    value={sessModelID}
                    onChange={setSessModelID}
                    options={[
                      { value: '', label: t('沿用实例默认模型', 'Use instance default model') },
                      ...models.map((m) => ({ value: m.id, label: `${m.name} · ${m.model_id}` })),
                    ]}
                  />
                </Field>
              )}
              <Field label={t('会话系统提示词覆盖', 'Session System Prompt Override')}>
                <textarea
                  rows={2}
                  value={sessSystemPrompt}
                  onChange={(e) => setSessSystemPrompt(e.target.value)}
                  placeholder={t('留空沿用实例默认提示词', 'Leave empty to use instance prompt')}
                  className={CLS.textarea}
                />
              </Field>
            </div>

            {envProfiles.length > 0 && (
              <Field label={t('环境变量配置集 ({n} 已选)', 'Env Profiles ({n} selected)', { n: sessEnvProfIDs.length })}>
                <div className="grid max-h-32 grid-cols-1 gap-2 overflow-y-auto sm:grid-cols-2">
                  {envProfiles.map((p) => (
                    <CheckCard
                      key={p.id}
                      checked={sessEnvProfIDs.includes(p.id)}
                      title={p.name}
                      desc={t('{n} 项变量', '{n} variables', { n: p.entries?.length || 0 })}
                      onClick={() => setSessEnvProfIDs((prev) => toggleItem(prev, p.id))}
                    />
                  ))}
                </div>
              </Field>
            )}

            <Field label={t('会话级自定义环境变量（仅注入当前会话子进程）', 'Session Extra Env Vars (injected per session)')}>
              <KVEditor
                rows={sessExtraEnv}
                onChange={setSessExtraEnv}
                keyPlaceholder="ENV_KEY"
                valPlaceholder={t('变量值（敏感键将自动脱敏）', 'Value (sensitive keys masked)')}
                addLabel={t('添加变量', 'Add Env Var')}
              />
            </Field>
          </div>
        ) : (
          <p className="text-xs text-slate-500">{t('当前空间没有可用实例，请先在「Agent 实例」中创建。', 'No available instances in this tenant. Create one in Agent Instances first.')}</p>
        )}
      </Modal>

      <Modal open={Boolean(previewMem)} size="lg" title={previewMem ? `${previewMem.name} (${previewMem.slug}.md)` : ''} onClose={() => setPreviewMem(null)} footer={<Btn onClick={() => setPreviewMem(null)}>{t('关闭', 'Close')}</Btn>}>
        {previewMem && (
          <div className="max-h-[55vh] overflow-y-auto rounded-xl border border-slate-200 bg-white p-4 dark:border-zinc-800 dark:bg-zinc-950">
            <MarkdownView content={previewMem.content} />
          </div>
        )}
      </Modal>

      <DreamModal
        open={dreamOpen}
        models={models}
        memories={memories}
        preselectedSessions={dreamPreselected}
        onClose={() => setDreamOpen(false)}
        onSaved={() => { setSelectedForDream([]); void loadLibrary(); }}
        onNotify={onNotify}
      />
      <TraceDrawer runID={traceID} onClose={() => setTraceID(null)} onCopy={onCopy} onOpenAgent={onOpenAgent} />
    </div>
  );
}

function Conversation({ session, available, canManage, revision, onRefresh, onApprovalsChanged, onCopy, onNotify, onPreviewArtifact, onTrace }: {
  session: GlobalSessionSummary; available: boolean; canManage: boolean; revision: number; onRefresh: () => void;
  onApprovalsChanged?: () => void; onCopy: (text: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void; onTrace: (id: string) => void;
}) {
  const { lang, t } = useI18n();
  const { task_name: task, session_id: sid, smart_agent_id: appID, agent_session_id: localID } = session;
  const [messages, setMessages] = useState<TranscriptMessage[]>([]), [draft, setDraft] = useState('');
  const [detailTab, setDetailTab] = useState<'chat' | 'traces'>('chat');
  const [runs, setRuns] = useState<AgentRunRecord[]>([]), [runsLoading, setRunsLoading] = useState(false);
  const [loading, setLoading] = useState(true), [error, setError] = useState(''), [sendError, setSendError] = useState('');
  const [running, setRunning] = useState(false), [sending, setSending] = useState(false), [status, setStatus] = useState('');
  const [startedAt, setStartedAt] = useState(0), [elapsedSec, setElapsedSec] = useState('');
  const [pendingApprovals, setPendingApprovals] = useState<ToolApproval[]>([]);
  const stream = useRef<AbortController | null>(null), bottom = useRef<HTMLDivElement>(null);
  const imeComposingRef = useRef(false), imeEndedAtRef = useRef(0);
  const readOnly = appID ? !localID : !available;

  useEffect(() => () => stream.current?.abort(), []);
  useEffect(() => {
    if (!startedAt || !(sending || running)) { setElapsedSec(''); return; }
    const tick = () => setElapsedSec(String(Math.max(0, Math.floor((Date.now() - startedAt) / 1000))));
    tick(); const id = window.setInterval(tick, 1000); return () => clearInterval(id);
  }, [startedAt, sending, running]);

  useEffect(() => {
    if (sending) return;
    let alive = true, timer: number | undefined;
    const load = async () => {
      try {
        const res = await hubAPI.getMessages(task, sid);
        if (!alive) return;
        const active = 'active_run' in res && res.active_run, rows = res.messages || [];
        setMessages(active ? [...rows, { role: 'user', content: active.prompt }, active.turn] : rows);
        setRunning(Boolean(active));
        if (active) {
          setStartedAt(Date.parse(active.created_at));
          void hubAPI.listApprovals({ status: 'pending', run_id: active.id, limit: 20 })
            .then((ap) => { if (alive) setPendingApprovals(ap.approvals || []); })
            .catch(() => { /* ignore */ });
          timer = window.setTimeout(load, 2500);
        } else {
          setPendingApprovals([]);
        }
      } catch (err) { if (alive) setError((err as Error).message); } finally { if (alive) setLoading(false); }
    };
    setError(''); void load();
    return () => { alive = false; clearTimeout(timer); };
  }, [task, sid, appID, localID, revision, sending]);

  const loadRuns = useCallback(async () => {
    setRunsLoading(true);
    try {
      const res = await hubAPI.listRuns({ task, session_id: sid, limit: 50 });
      setRuns(res.runs || []);
    } catch { /* ignore */ } finally { setRunsLoading(false); }
  }, [task, sid]);

  useEffect(() => {
    if (sending) return;
    void loadRuns();
  }, [loadRuns, revision, sending]);

  useEffect(() => { bottom.current?.scrollIntoView({ block: 'nearest' }); }, [messages.length, sending, messages.at(-1)?.content, messages.at(-1)?.steps?.length]);

  const send = async () => {
    const text = draft.trim();
    if (!text || readOnly || running || stream.current || loading) return;
    const ac = new AbortController(); stream.current = ac;
    setStartedAt(Date.now()); setSending(true); setDraft(''); setStatus(t('正在执行…', 'Running...')); setSendError('');
    const history: TranscriptMessage[] = [...messages, { role: 'user', content: text }];
    let turn: TranscriptMessage = { role: 'assistant', content: '', steps: [], artifacts: [] }, failure = '';
    setMessages([...history, turn]);
    try {
      await hubAPI.streamChat(task, text, (type, ev) => {
        if (ev.runner) {
          const nextRunner = runnerDisplayName(ev.runner, lang);
          if (turn.runner !== nextRunner) {
            turn = { ...turn, runner: nextRunner };
            setMessages([...history, turn]);
          }
        }
        if (type === 'error') failure = ev.error || t('执行失败', 'Execution failed');
        if (type === 'status') { setStatus(ev.message || ev.content || t('正在准备…', 'Preparing...')); onRefresh(); }
        if (type === 'run_started') { setStatus(t('正在执行…', 'Running...')); onRefresh(); }
        if (type === 'thinking') {
          const chunk = ev.content || '';
          const steps = [...(turn.steps ?? [])];
          if (steps.length && steps[steps.length - 1].kind === 'thinking') {
            steps[steps.length - 1] = { ...steps[steps.length - 1], content: (steps[steps.length - 1].content || '') + chunk };
          } else {
            steps.push({ kind: 'thinking', content: chunk });
          }
          turn = { ...turn, steps };
          setStatus(t('思考中…', 'Thinking...'));
          setMessages([...history, turn]);
        }
        if (type === 'tool_call') {
          const steps = [...(turn.steps ?? []), { kind: 'tool_call' as const, tool: ev.tool, input: ev.tool_input || '' }];
          turn = { ...turn, steps };
          setStatus(t('调用 {tool}', 'Calling {tool}', { tool: ev.tool || '' }));
          setMessages([...history, turn]);
        }
        if (type === 'tool_result') {
          if (ev.tool) setPendingApprovals((prev) => prev.filter((x) => x.tool_name !== ev.tool));
          const steps = [...(turn.steps ?? []), { kind: 'tool_result' as const, tool: ev.tool, content: ev.content || '', exit_code: ev.exit_code ?? 0 }];
          turn = { ...turn, steps };
          setStatus(t('处理中…', 'Processing...'));
          setMessages([...history, turn]);
        }
        if (type === 'artifact' && ev.artifact) {
          turn = { ...turn, artifacts: [...(turn.artifacts ?? []), ev.artifact] };
          setMessages([...history, turn]);
        }
        if (type === 'approval_req' && ev.approval_id) {
          setStatus(t('等待人工审批：{tool}', 'Awaiting approval: {tool}', { tool: ev.tool || 'tool' }));
          const nowISO = new Date().toISOString();
          const item: ToolApproval = {
            id: ev.approval_id,
            run_id: ev.run_id || ev.req_id || '',
            atespace: '',
            task_name: ev.task || task,
            tool_name: ev.tool || 'tool',
            tool_input: ev.tool_input || '',
            status: 'pending',
            created_at: nowISO,
            expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
          };
          setPendingApprovals((prev) => (prev.some((x) => x.id === item.id) ? prev : [...prev, item]));
          onApprovalsChanged?.();
        }
        if (type === 'delta') { setStatus(t('正在回复…', 'Responding...')); turn = { ...turn, content: turn.content + (ev.content || '') }; setMessages([...history, turn]); }
      }, ac.signal, sid);
    } catch (err) { if (!ac.signal.aborted) failure = (err as Error).message; }
    finally { stream.current = null; setSending(false); setStatus(''); setPendingApprovals([]); if (failure) { setDraft(text); setSendError(failure); } if (!ac.signal.aborted) onRefresh(); }
  };

  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200/80 bg-white/80 px-7 py-2 text-[11.5px] text-slate-500 dark:border-zinc-800 dark:bg-zinc-950/60 dark:text-zinc-400">
        <div className="flex flex-wrap items-center gap-3 tabular-nums">
          <Tabs
            value={detailTab}
            onChange={setDetailTab}
            items={[
              { id: 'chat', label: t('对话', 'Chat'), icon: MessageSquare },
              { id: 'traces', label: t('链路', 'Traces'), icon: GitBranch, badge: runs.length || session.run_count || undefined },
            ]}
          />
          <span>{t('{n} 条消息', '{n} msgs', { n: session.message_count })}</span>
          <span>{t('{n} 次调用', '{n} runs', { n: session.run_count })}</span>
          <span>{formatTokens(session.total_tokens)} tokens</span>
          <span>{formatCost(session.estimated_cost, session.cost_currency)}</span>
          {session.last_duration_ms > 0 && <span>{t('最近耗时 {dur}', 'Last {dur}', { dur: formatDuration(session.last_duration_ms) })}</span>}
        </div>
        <span className="font-mono text-[11px] text-slate-400">{task}</span>
      </div>
      <SessionTiming session={session} revision={revision} onTrace={onTrace} />
      {detailTab === 'traces' ? (
        <div className="flex min-h-0 flex-1 flex-col bg-slate-50/60 dark:bg-zinc-950/50">
          <SessionTraceList
            sessionID={localID || sid}
            runs={runs}
            loading={runsLoading}
            onRefresh={() => void loadRuns()}
            onSelectRun={onTrace}
          />
        </div>
      ) : (
      <>
      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto bg-slate-50/60 px-7 py-5 dark:bg-zinc-950/50">
        {loading ? (
          <div className="flex items-center justify-center gap-2 py-14 text-xs text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span>{t('正在加载消息…', 'Loading messages...')}</span>
          </div>
        ) : !messages.length && (
          <p className="my-12 text-center text-xs text-slate-500">{readOnly ? t('暂无消息', 'No messages') : t('发送第一条消息开始会话', 'Send your first message to start the session')}</p>
        )}
        {messages.map((m, i) => (
          <div key={i} className="mx-auto max-w-4xl">
            <MessageBubble message={m} isStreamingLast={(sending || running) && i === messages.length - 1} elapsedSec={elapsedSec} progressLabel={status || t('执行中', 'Running')} onCopy={onCopy} onPreviewArtifact={onPreviewArtifact} />
            {m.role === 'assistant' && (
              <div className="mt-1 ml-7 flex flex-wrap items-center gap-2.5 text-[11px] text-slate-500">
                <span>{m.model}</span>
                {!!m.duration_ms && <span>{t('调用耗时 {dur}', 'Duration {dur}', { dur: formatDuration(m.duration_ms) })}</span>}
                {!!m.first_token_ms && <span>{t('首响 {dur}', 'TTFT {dur}', { dur: formatDuration(m.first_token_ms) })}</span>}
                {!!(m.input_tokens || m.output_tokens) && <span>{formatTokens((m.input_tokens || 0) + (m.output_tokens || 0))} tokens</span>}
                {!!m.estimated_cost && <span>{formatCost(m.estimated_cost, m.cost_currency)}</span>}
                {m.run_id && <button type="button" className="inline-flex items-center gap-1 text-blue-600 hover:underline dark:text-blue-400" onClick={() => onTrace(m.run_id!)}><GitBranch className="h-3 w-3" /> {t('查看链路', 'View Trace')}</button>}
              </div>
            )}
          </div>
        ))}
        <div ref={bottom} />
      </div>
      {pendingApprovals.length > 0 && (
        <div className="shrink-0 border-t border-amber-200/70 bg-amber-50/40 px-7 py-2.5 dark:border-amber-500/25 dark:bg-amber-950/20">
          <div className="mx-auto max-w-4xl">
            <InlineApprovalBar
              approvals={pendingApprovals}
              canDecide={canManage}
              onDecided={(updated) => {
                setPendingApprovals((prev) => prev.filter((x) => x.id !== updated.id));
                onApprovalsChanged?.();
              }}
              onNotify={onNotify}
            />
          </div>
        </div>
      )}
      {(error || sendError) && <p role="alert" className="border-t border-red-200/70 bg-red-50/70 px-7 py-2 text-xs text-red-600 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-400">{error || sendError}</p>}
      {readOnly ? (
        <p className="border-t border-slate-200 bg-white px-7 py-3 text-center text-xs text-slate-500 dark:border-zinc-800 dark:bg-zinc-950">{appID ? t('其他调用方的应用会话，仅供查阅', 'App session from another caller (read-only)') : t('实例当前不可用，仅供查阅', 'Instance unavailable (read-only)')}</p>
      ) : (
        <div className="border-t border-slate-200 bg-white px-7 py-3 dark:border-zinc-800 dark:bg-zinc-950">
          <div className="mx-auto flex max-w-4xl items-end gap-2">
            <textarea
              rows={2}
              aria-label={t('会话消息', 'Session message')}
              value={draft}
              disabled={sending || running || loading}
              placeholder={running ? t('当前会话执行中…', 'Session is running...') : t('输入消息，Enter 发送，Shift + Enter 换行', 'Type a message, Enter to send, Shift + Enter for newline')}
              className="min-w-0 flex-1 resize-none rounded-xl border border-slate-200 p-3 text-sm focus:border-blue-500 focus:outline-none dark:border-zinc-700 dark:bg-zinc-900"
              onChange={(e) => { setSendError(''); setDraft(e.target.value); }}
              onCompositionStart={() => { imeComposingRef.current = true; }}
              onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
              onKeyDown={(e) => {
                const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                if (e.key === 'Enter' && !e.shiftKey && !isIME) { e.preventDefault(); void send(); }
              }}
            />
            {sending ? <Btn onClick={() => stream.current?.abort()}><Square className="h-3 w-3" />{t('停止接收', 'Stop')}</Btn> : <Btn variant="primary" disabled={!draft.trim() || running || loading} onClick={() => void send()}><Send className="h-3.5 w-3.5" />{t('发送', 'Send')}</Btn>}
          </div>
        </div>
      )}
      </>
      )}
    </>
  );
}
