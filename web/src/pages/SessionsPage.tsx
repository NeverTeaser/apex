import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowLeft, ArrowRight, Bot, Brain, Check, Code2, Cpu, GitBranch, Loader2, MessagesSquare, Package, Pause, Play, Plus, RefreshCw, Send, Sparkles } from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { DreamModal } from '../components/DreamModal';
import { InstancePicker } from '../components/InstancePicker';
import { MarkdownView } from '../components/MarkdownView';
import { NewSessionModal } from '../components/NewSessionModal';
import { SessionConversation } from '../components/SessionConversation';
import { formatCost, formatTokens, sourceMeta } from '../components/TraceDrawer';
import { ActionMenu, Badge, Btn, EmptyState, Modal, PageHeader, Pager, SearchInput, Tabs, type ActionMenuItem } from '../components/ui';
import { getActiveTenant, hubAPI } from '../lib/api';
import { formatTime, getTaskEnv } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { SessionDetailTab } from '../lib/urlState';
import type { AXTask, AXWorkspace, EnvProfile, GlobalSessionSummary, MCPServerItem, MemoryItem, MemorySourceSession, ModelConfig, SkillItem } from '../types/api';

export interface SessionScope { task?: string; sessionID?: string; tab?: SessionDetailTab }
const PAGE_SIZES = [10, 20, 50];
const skey = (s: Pick<GlobalSessionSummary, 'task_name' | 'session_id'>) => `${s.task_name}:${s.session_id}`;
const EMPTY_WS: AXWorkspace[] = [];
const EMPTY_MODELS: ModelConfig[] = [];

export function SessionsPage({
  tasks, workspaces = EMPTY_WS, models = EMPTY_MODELS, canManage = true, scope, onScopeChange,
  onOpenAgent, onAnalyzeTrace, onRefreshTasks, onOpenIntegrate, onTaskAction,
  onApprovalsChanged, onNotify, onCopy, onPreviewArtifact,
}: {
  tasks: AXTask[]; workspaces?: AXWorkspace[]; models?: ModelConfig[]; canManage?: boolean;
  scope: SessionScope; onScopeChange: (s: SessionScope) => void;
  onOpenAgent: (name: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
  onRefreshTasks?: () => void;
  onOpenIntegrate?: (taskName: string) => void;
  onTaskAction?: (name: string, action: 'suspend' | 'resume') => void;
  onApprovalsChanged?: () => void; onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'running'>('all');
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(10);
  const [sessions, setSessions] = useState<GlobalSessionSummary[]>([]);
  const [totalSessions, setTotalSessions] = useState<number | undefined>(undefined);
  const [activeSession, setActiveSession] = useState<GlobalSessionSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [detailLoading, setDetailLoading] = useState(false);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const [focusChatTick, setFocusChatTick] = useState(0);
  const [modalOpen, setModalOpen] = useState(false);
  const [previewMem, setPreviewMem] = useState<MemoryItem | null>(null);
  const [memories, setMemories] = useState<MemoryItem[]>([]);
  const [envProfiles, setEnvProfiles] = useState<EnvProfile[]>([]);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [mcpServers, setMCPServers] = useState<MCPServerItem[]>([]);
  const [selectedForDream, setSelectedForDream] = useState<GlobalSessionSummary[]>([]);
  const [selectingAgentAll, setSelectingAgentAll] = useState(false);
  const [dreamOpen, setDreamOpen] = useState(false);
  const [composerOpen, setComposerOpen] = useState(() => scope.tab === 'chat');
  const pendingComposerOpenRef = useRef(false);
  const [listFilterTask, setListFilterTask] = useState<string | undefined>(() => (!scope.sessionID ? scope.task : undefined));

  const inDetail = Boolean(scope.sessionID);
  const activeDetailTab: SessionDetailTab = scope.tab && scope.tab !== 'chat' ? scope.tab : 'traces';
  const currentSessionKey = scope.sessionID ? `${scope.task || ''}:${scope.sessionID}` : '';

  useEffect(() => {
    if (!currentSessionKey) {
      pendingComposerOpenRef.current = false;
      setComposerOpen(false);
      return;
    }
    const shouldOpen = pendingComposerOpenRef.current || scope.tab === 'chat';
    pendingComposerOpenRef.current = false;
    setComposerOpen(shouldOpen);
    if (shouldOpen) {
      setFocusChatTick((n) => n + 1);
    }
    // Only reset when switching sessions; tab transitions are handled explicitly below
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentSessionKey]);

  useEffect(() => {
    if (inDetail && scope.tab === 'chat') {
      setComposerOpen(true);
      setFocusChatTick((n) => n + 1);
    }
  }, [inDetail, scope.tab]);

  const setDetailTab = useCallback((tab: SessionDetailTab) => {
    onScopeChange({ ...scope, tab: tab === 'traces' ? undefined : tab });
  }, [onScopeChange, scope]);
  const openChatAndFocus = useCallback(() => {
    setComposerOpen(true);
    setFocusChatTick((n) => n + 1);
    if (scope.tab && scope.tab !== 'traces') {
      onScopeChange({ ...scope, tab: undefined });
    }
  }, [onScopeChange, scope]);
  const refresh = useCallback(() => setRevision((v) => v + 1), []);
  const taskNameSet = useMemo(() => new Set(tasks.map((item) => item.metadata.name)), [tasks]);
  const taskMap = useMemo(() => new Map(tasks.map((item) => [item.metadata.name, item])), [tasks]);
  const modelMap = useMemo(() => new Map(models.map((m) => [m.id, m])), [models]);
  const modelByModelID = useMemo(() => new Map(models.map((m) => [m.model_id, m])), [models]);
  const memoryMap = useMemo(() => new Map(memories.map((m) => [m.id, m])), [memories]);

  const resolveSessionModel = useCallback((s: GlobalSessionSummary): { primary: string; secondary?: string } => {
    const lastModel = s.last_model?.trim() || '';
    if (lastModel) {
      const cfg = (s.model_config_id ? modelMap.get(s.model_config_id) : undefined) || modelByModelID.get(lastModel);
      if (cfg && cfg.model_id === lastModel && cfg.name && cfg.name !== lastModel) {
        return { primary: cfg.name, secondary: lastModel };
      }
      return { primary: lastModel };
    }
    if (s.model_config_id) {
      const cfg = modelMap.get(s.model_config_id);
      if (cfg) {
        return { primary: cfg.name || cfg.model_id, secondary: cfg.name && cfg.model_id && cfg.name !== cfg.model_id ? cfg.model_id : undefined };
      }
      return { primary: s.model_config_id };
    }
    const task = taskMap.get(s.task_name);
    if (task) {
      const rawCfgID = getTaskEnv(task, 'AI_MODEL_CONFIG_ID');
      const rawAIModel = getTaskEnv(task, 'AI_MODEL');
      const cfgID = rawCfgID && rawCfgID !== '-' ? rawCfgID : '';
      const aiModel = rawAIModel && rawAIModel !== '-' ? rawAIModel : '';
      const cfg = (cfgID ? modelMap.get(cfgID) : undefined) || (aiModel ? modelByModelID.get(aiModel) : undefined);
      if (cfg) {
        return { primary: cfg.name || cfg.model_id, secondary: cfg.name && cfg.model_id && cfg.name !== cfg.model_id ? cfg.model_id : undefined };
      }
      if (aiModel) return { primary: aiModel };
    }
    return { primary: '-' };
  }, [modelMap, modelByModelID, taskMap]);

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

  // Keep list filters synced when navigating to list view with a task scope
  useEffect(() => {
    if (!scope.sessionID) {
      setActiveSession(null);
      setListFilterTask(scope.task);
    }
  }, [scope.sessionID, scope.task]);

  // Fetch paginated list when in List View
  useEffect(() => {
    if (inDetail) return;
    let alive = true;
    setLoading(true); setError('');
    const timer = window.setTimeout(async () => {
      try {
        const res = await hubAPI.listGlobalSessions({
          task: listFilterTask,
          q: query.trim() || undefined,
          limit: pageSize + 1,
          offset: page * pageSize,
        });
        if (!alive) return;
        setSessions(res.sessions || []);
        setTotalSessions(typeof res.total === 'number' ? res.total : undefined);
      } catch (err) {
        if (alive) setError((err as Error).message);
      } finally {
        if (alive) setLoading(false);
      }
    }, query ? 250 : 0);
    return () => { alive = false; clearTimeout(timer); };
  }, [inDetail, listFilterTask, query, page, pageSize, revision]);

  // Fetch or refresh active session summary when in Detail View (handles deep links and live updates)
  useEffect(() => {
    if (!scope.sessionID) return;
    let alive = true;
    setDetailLoading(true); setError('');
    const targetTask = scope.task || activeSession?.task_name;
    const targetSID = scope.sessionID;
    hubAPI.listGlobalSessions({
      task: targetTask,
      session_id: targetSID,
      limit: 5,
    })
      .then((res) => {
        if (!alive) return;
        const rows = res.sessions || [];
        const match = rows.find((s) => (!targetTask || s.task_name === targetTask) && s.session_id === targetSID) || rows[0] || null;
        if (match) {
          setActiveSession(match);
        } else if (targetTask) {
          setActiveSession((prev) => (prev && prev.task_name === targetTask && prev.session_id === targetSID ? prev : {
            atespace: getActiveTenant(), task_name: targetTask, session_id: targetSID,
            message_count: 0, run_count: 0, total_tokens: 0, estimated_cost: 0,
            last_duration_ms: 0, total_duration_ms: 0, avg_duration_ms: 0, avg_first_token_ms: 0,
            running: false, last_updated_at: new Date().toISOString(),
          }));
        } else {
          setActiveSession(null);
        }
      })
      .catch((err) => { if (alive) setError((err as Error).message); })
      .finally(() => { if (alive) setDetailLoading(false); });
    return () => { alive = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scope.sessionID, scope.task, revision]);

  // Auto-poll while running/waking in either List or Detail view
  useEffect(() => {
    const busy = inDetail
      ? Boolean(activeSession?.running || activeSession?.latest_start?.pending || activeSession?.latest_wake?.pending)
      : sessions.some((s) => s.running || s.latest_start?.pending || s.latest_wake?.pending);
    if (!busy) return;
    const timer = window.setTimeout(refresh, 3000);
    return () => clearTimeout(timer);
  }, [inDetail, activeSession, sessions, refresh]);

  const openSessionDetail = useCallback((s: GlobalSessionSummary, tab: SessionDetailTab = 'traces', openComposer = false) => {
    pendingComposerOpenRef.current = openComposer;
    setActiveSession(s);
    if (openComposer) {
      setComposerOpen(true);
      setFocusChatTick((n) => n + 1);
    }
    onScopeChange({ task: s.task_name, sessionID: s.session_id, ...(tab === 'traces' || tab === 'chat' ? {} : { tab }) });
  }, [onScopeChange]);

  const backToList = useCallback(() => {
    setActiveSession(null);
    setComposerOpen(false);
    onScopeChange({ ...(listFilterTask ? { task: listFilterTask } : {}) });
  }, [listFilterTask, onScopeChange]);

  const handleSessionCreated = useCallback((created: GlobalSessionSummary) => {
    setPage(0);
    pendingComposerOpenRef.current = true;
    setActiveSession(created);
    setComposerOpen(true);
    setFocusChatTick((n) => n + 1);
    onScopeChange({ task: created.task_name, sessionID: created.session_id });
    refresh();
  }, [onScopeChange, refresh]);

  const pageRows = useMemo(() => sessions.slice(0, pageSize), [sessions, pageSize]);
  const hasMore = sessions.length > pageSize;
  const effectiveTotal = totalSessions ?? (!hasMore ? page * pageSize + pageRows.length : undefined);
  const totalPages = effectiveTotal !== undefined ? Math.max(1, Math.ceil(effectiveTotal / pageSize)) : undefined;
  useEffect(() => {
    if (totalPages !== undefined && page >= totalPages) {
      setPage(Math.max(0, totalPages - 1));
    }
  }, [page, totalPages]);
  const runningCnt = useMemo(() => pageRows.filter((s) => s.running).length, [pageRows]);
  const visibleRows = useMemo(() => (statusFilter === 'running' ? pageRows.filter((s) => s.running) : pageRows), [pageRows, statusFilter]);
  const selectedDreamKeys = useMemo(() => new Set(selectedForDream.map(skey)), [selectedForDream]);

  const toggleDreamPick = useCallback((s: GlobalSessionSummary) => {
    const k = skey(s);
    setSelectedForDream((prev) => {
      if (prev.some((x) => skey(x) === k)) return prev.filter((x) => skey(x) !== k);
      if (prev.length >= 50) {
        onNotify(t('单次记忆提炼最多选择 50 个会话', 'Up to 50 sessions can be selected for Dreaming'), 'err');
        return prev;
      }
      return [...prev, s];
    });
  }, [onNotify, t]);

  const allVisiblePicked = useMemo(
    () => visibleRows.length > 0 && visibleRows.every((s) => selectedDreamKeys.has(skey(s))),
    [visibleRows, selectedDreamKeys],
  );

  const togglePickVisiblePage = useCallback(() => {
    if (allVisiblePicked) {
      const pageSet = new Set(visibleRows.map(skey));
      setSelectedForDream((prev) => prev.filter((x) => !pageSet.has(skey(x))));
      return;
    }
    setSelectedForDream((prev) => {
      const seen = new Set(prev.map(skey));
      const next = [...prev];
      for (const s of visibleRows) {
        if (next.length >= 50) break;
        const k = skey(s);
        if (!seen.has(k)) {
          seen.add(k);
          next.push(s);
        }
      }
      return next;
    });
  }, [allVisiblePicked, visibleRows]);

  const handleSelectAllForFilteredAgent = useCallback(async () => {
    if (!listFilterTask || selectingAgentAll) return;
    setSelectingAgentAll(true);
    try {
      const res = await hubAPI.listGlobalSessions({ task: listFilterTask, limit: 60 });
      const candidates = (res.sessions || []).filter((s) => (s.message_count || 0) > 0 || (s.run_count || 0) > 0);
      if (!candidates.length) {
        onNotify(t('该 Agent 暂无可提炼的会话', 'No sessions with messages for this Agent'), 'err');
        return;
      }
      const limited = candidates.slice(0, 50);
      setSelectedForDream((prev) => {
        const seen = new Set(prev.map(skey));
        const next = [...prev];
        for (const s of limited) {
          if (next.length >= 50) break;
          const k = skey(s);
          if (!seen.has(k)) {
            seen.add(k);
            next.push(s);
          }
        }
        return next;
      });
      if (candidates.length > 50) {
        onNotify(t('已选中该 Agent 最近 50 个会话，单次最多支持 50 个', 'Selected latest 50 sessions for this Agent, max 50 per run'), 'ok');
      } else {
        onNotify(t('已全选 {agent} 的 {n} 个会话', 'Selected all {n} sessions for {agent}', { agent: listFilterTask, n: limited.length }), 'ok');
      }
    } catch (err) {
      onNotify(t('加载 Agent 会话失败：{err}', 'Failed to load Agent sessions: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSelectingAgentAll(false);
    }
  }, [listFilterTask, selectingAgentAll, onNotify, t]);

  const dreamPreselected = useMemo<MemorySourceSession[]>(() => selectedForDream.map((s) => ({
    atespace: s.atespace, task_name: s.task_name, session_id: s.session_id, title: s.title,
  })), [selectedForDream]);

  const columns = useMemo<ColumnDef<GlobalSessionSummary, unknown>[]>(() => [
    {
      id: 'pick',
      header: () => (
        <button
          type="button"
          aria-label={allVisiblePicked ? t('取消全选当前页', 'Deselect page') : t('全选当前页', 'Select page')}
          aria-pressed={allVisiblePicked}
          title={allVisiblePicked ? t('取消全选当前页', 'Deselect page') : t('全选当前页', 'Select page')}
          onClick={togglePickVisiblePage}
          className={`grid h-4 w-4 place-items-center rounded-sm border transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 ${allVisiblePicked ? 'border-indigo-600 bg-indigo-600 text-white dark:border-indigo-500 dark:bg-indigo-500' : 'border-zinc-300 bg-white hover:border-indigo-400 dark:border-zinc-700 dark:bg-[#161923]'}`}
        >
          {allVisiblePicked && <Check className="h-2.5 w-2.5" />}
        </button>
      ),
      enableSorting: false,
      meta: { className: 'w-10', align: 'center' },
      cell: ({ row: { original: s } }) => {
        const checked = selectedDreamKeys.has(skey(s));
        return (
          <button
            type="button"
            aria-label={t('选择会话 {id} 用于提炼记忆', 'Select session {id} for memory consolidation', { id: s.session_id })}
            aria-pressed={checked}
            title={t('勾选用于提炼记忆', 'Select for memory consolidation')}
            onClick={(e) => { e.stopPropagation(); toggleDreamPick(s); }}
            className={`grid h-4 w-4 place-items-center rounded-sm border transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 ${checked ? 'border-indigo-600 bg-indigo-600 text-white dark:border-indigo-500 dark:bg-indigo-500' : 'border-zinc-300 bg-white hover:border-indigo-400 dark:border-zinc-700 dark:bg-[#161923]'}`}
          >
            {checked && <Check className="h-2.5 w-2.5" />}
          </button>
        );
      },
    },
    {
      id: 'session',
      header: t('会话', 'Session'),
      accessorFn: (r) => `${r.title || r.last_prompt || r.last_message || ''} ${r.session_id} ${r.task_name}`,
      cell: ({ row: { original: s } }) => {
        const title = (s.title || s.last_prompt || s.last_message || '').trim();
        const sources = s.sources?.filter(Boolean) || [];
        const firstSource = sources.length ? sourceMeta(sources[0], lang) : null;
        return (
          <button
            type="button"
            title={title || s.session_id}
            onClick={() => openSessionDetail(s, 'traces', false)}
            className="group flex w-full min-w-0 flex-col gap-0.5 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35"
          >
            <span className="flex min-w-0 items-center gap-2">
              <span className={`h-2 w-2 shrink-0 rounded-full ${s.running ? 'animate-pulse bg-emerald-500' : 'bg-zinc-300 dark:bg-zinc-600'}`} />
              <span className="truncate text-[13px] font-medium text-zinc-900 group-hover:text-indigo-600 dark:text-zinc-100 dark:group-hover:text-indigo-400">
                {title || t('新会话', 'New Session')}
              </span>
              {firstSource && (
                <Badge tone="slate">{firstSource.label}{sources.length > 1 ? ` +${sources.length - 1}` : ''}</Badge>
              )}
            </span>
            <span className="truncate pl-4 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
              {s.session_id}
            </span>
          </button>
        );
      },
    },
    {
      id: 'instance',
      header: t('所属 Agent', 'Agent'),
      meta: { className: 'w-[16%]' },
      accessorFn: (r) => r.task_name,
      cell: ({ row: { original: s } }) => {
        const avail = taskNameSet.has(s.task_name);
        return (
          <div className="min-w-0 space-y-0.5">
            {avail ? (
              <button
                type="button"
                onClick={() => onOpenAgent(s.task_name)}
                title={s.task_name}
                className="block w-full truncate text-left text-[12.5px] font-medium text-zinc-700 hover:text-indigo-600 hover:underline dark:text-zinc-200 dark:hover:text-indigo-400"
              >
                {s.task_name}
              </button>
            ) : (
              <span className="block w-full truncate text-[12.5px] font-medium text-red-600 dark:text-red-400" title={`${s.task_name} · ${t('已删除', 'Deleted')}`}>
                {s.task_name}
              </span>
            )}
            <span className={`block text-[11px] ${s.running ? 'font-medium text-emerald-700 dark:text-emerald-400' : 'text-zinc-500 dark:text-zinc-400'}`}>
              {s.running ? t('执行中', 'Running') : avail ? t('空闲', 'Idle') : t('已删除', 'Deleted')}
            </span>
          </div>
        );
      },
    },
    {
      id: 'model',
      header: t('模型', 'Model'),
      meta: { className: 'w-[16%]' },
      accessorFn: (r) => {
        const m = resolveSessionModel(r);
        return `${m.primary} ${m.secondary || ''}`;
      },
      cell: ({ row: { original: s } }) => {
        const m = resolveSessionModel(s);
        const tooltip = m.secondary ? `${m.primary} · ${m.secondary}` : m.primary;
        return (
          <div className="min-w-0 space-y-0.5" title={tooltip}>
            <div className={`truncate text-[12px] font-medium ${m.primary === '-' ? 'text-zinc-400 dark:text-zinc-500' : 'text-zinc-800 dark:text-zinc-200'}`}>
              {m.primary}
            </div>
            {m.secondary && (
              <div className="truncate font-mono text-[10.5px] text-zinc-500 dark:text-zinc-400">
                {m.secondary}
              </div>
            )}
          </div>
        );
      },
    },
    {
      id: 'usage',
      header: t('用量与费用', 'Usage & Cost'),
      meta: { className: 'w-[17%]' },
      accessorFn: (r) => r.total_tokens || r.message_count,
      cell: ({ row: { original: s } }) => (
        <div className="space-y-0.5 font-mono text-[11.5px] tabular-nums">
          <div className="truncate text-zinc-800 dark:text-zinc-200">
            {t('{n} 条', '{n} msgs', { n: s.message_count })} · {formatTokens(s.total_tokens)} tok
          </div>
          <div className={`truncate text-[11px] ${s.estimated_cost ? 'text-amber-700 dark:text-amber-400' : 'text-zinc-500 dark:text-zinc-400'}`}>
            {formatCost(s.estimated_cost, s.cost_currency)}
          </div>
        </div>
      ),
    },
    {
      id: 'updated',
      header: t('最近活跃', 'Last Active'),
      meta: { className: 'w-[12%]' },
      accessorFn: (r) => r.last_updated_at,
      cell: ({ row: { original: s } }) => (
        <span className="whitespace-nowrap font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400">
          {formatTime(s.last_updated_at, lang)}
        </span>
      ),
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      meta: { className: 'w-[146px]', align: 'right' },
      enableSorting: false,
      cell: ({ row: { original: s } }) => (
        <div className="flex flex-nowrap items-center justify-end gap-1 whitespace-nowrap">
          <Btn variant="soft" size="xs" title={t('查看运行轨迹', 'Inspect trajectory')} onClick={() => openSessionDetail(s, 'traces', false)}>
            <GitBranch className="h-3 w-3" /> {t('轨迹', 'Trace')}
          </Btn>
          <Btn variant="ghost" size="xs" title={t('打开并发送消息', 'Open and send message')} onClick={() => openSessionDetail(s, 'traces', true)}>
            <Send className="h-3 w-3" /> {t('发消息', 'Send')}
          </Btn>
        </div>
      ),
    },
  ], [allVisiblePicked, lang, onOpenAgent, openSessionDetail, resolveSessionModel, selectedDreamKeys, t, taskNameSet, toggleDreamPick, togglePickVisiblePage]);

  const openNewModal = () => {
    void loadLibrary();
    setModalOpen(true);
  };

  const isZeroEmpty = !inDetail && !loading && !pageRows.length && !query && !listFilterTask && statusFilter !== 'running' && page === 0;
  const activeTaskObj = activeSession ? taskMap.get(activeSession.task_name) : undefined;
  const activeAvail = Boolean(activeSession && taskNameSet.has(activeSession.task_name));
  const activeIsHarness = activeTaskObj?.execution_mode === 'harness';
  const activeCanResume = Boolean(activeAvail && activeTaskObj && !activeIsHarness && !activeTaskObj.bridge?.online);
  const activeCanSuspend = Boolean(
    activeAvail
    && activeTaskObj
    && (!String(activeTaskObj.status?.state ?? '').includes('SUSPENDED') || activeTaskObj.bridge?.online)
    && (!activeIsHarness || String(activeTaskObj.sandbox_state ?? activeTaskObj.status?.sandbox_state ?? '').toLowerCase() === 'running'),
  );

  const detailMenuItems = useMemo<ActionMenuItem[]>(() => {
    if (!activeSession) return [];
    const items: ActionMenuItem[] = [
      {
        id: 'consolidate',
        label: t('提炼记忆', 'Consolidate Memory'),
        icon: <Sparkles className="h-3.5 w-3.5" />,
        onSelect: () => { setSelectedForDream([activeSession]); setDreamOpen(true); },
      },
    ];
    if (activeAvail) {
      items.push({
        id: 'agent',
        label: t('Agent 详情', 'Agent Details'),
        icon: <ArrowRight className="h-3.5 w-3.5" />,
        onSelect: () => onOpenAgent(activeSession.task_name),
      });
      if (onOpenIntegrate && activeCanResume) {
        items.push({
          id: 'api',
          label: t('API 接入代码', 'API Integration'),
          icon: <Code2 className="h-3.5 w-3.5" />,
          onSelect: () => onOpenIntegrate(activeSession.task_name),
        });
      }
      if (activeCanSuspend && onTaskAction) {
        items.push({
          id: 'suspend',
          label: activeIsHarness ? t('释放环境', 'Release Env') : t('休眠 Agent', 'Suspend Agent'),
          icon: <Pause className="h-3.5 w-3.5 text-amber-600" />,
          onSelect: () => onTaskAction(activeSession.task_name, 'suspend'),
        });
      }
    }
    return items;
  }, [activeAvail, activeCanResume, activeCanSuspend, activeIsHarness, activeSession, onOpenAgent, onOpenIntegrate, onTaskAction, t]);

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <PageHeader
        back={inDetail ? (
          <Btn variant="ghost" size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('会话', 'Sessions')}</Btn>
        ) : undefined}
        icon={inDetail ? (
          <span className={`block h-2 w-2 rounded-full ${activeSession?.running ? 'animate-pulse bg-emerald-500' : 'bg-zinc-400 dark:bg-zinc-500'}`} />
        ) : (
          <MessagesSquare className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />
        )}
        title={inDetail
          ? (activeSession?.title || activeSession?.task_name || scope.task || t('会话详情', 'Session Detail'))
          : t('会话', 'Sessions')}
        badge={inDetail ? (
          <>
            <Badge mono className="max-w-[180px] truncate">{activeSession?.session_id || scope.sessionID}</Badge>
            {(activeSession?.memory_ids || []).map((mid) => {
              const m = memoryMap.get(mid);
              return (
                <button key={mid} type="button" onClick={() => { if (m) setPreviewMem(m); }}>
                  <Badge tone="violet"><Brain className="mr-0.5 inline h-2.5 w-2.5" /> {m?.name || mid}</Badge>
                </button>
              );
            })}
            {(activeSession?.sources || []).map((src) => <Badge key={src}>{sourceMeta(src, lang).label}</Badge>)}
          </>
        ) : undefined}
        tabs={inDetail && activeSession ? (
          <Tabs
            variant="underline"
            value={activeDetailTab}
            onChange={setDetailTab}
            items={[
              { id: 'traces', label: t('运行轨迹', 'Trajectories'), icon: GitBranch, badge: activeSession.run_count || undefined },
              { id: 'agent', label: t('智能体', 'Agent'), icon: Bot },
              { id: 'artifacts', label: t('产物', 'Artifacts'), icon: Package },
              { id: 'resources', label: t('资源与环境', 'Resources & Env'), icon: Cpu },
            ]}
          />
        ) : undefined}
        actions={(
          <>
            <Btn disabled={inDetail ? detailLoading : loading} onClick={refresh}>
              <RefreshCw className={`h-3.5 w-3.5 ${(inDetail ? detailLoading : loading) ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
            </Btn>
            {inDetail && activeSession && activeCanResume && onTaskAction && (
              <Btn variant="emeraldSoft" onClick={() => onTaskAction(activeSession.task_name, 'resume')}>
                <Play className="h-3.5 w-3.5" /> {t('唤醒', 'Resume')}
              </Btn>
            )}
            {inDetail && activeSession && activeAvail && !activeCanResume && onOpenIntegrate && (
              <Btn variant="soft" onClick={() => onOpenIntegrate(activeSession.task_name)}>
                <Code2 className="h-3.5 w-3.5" /> API
              </Btn>
            )}
            {inDetail && activeSession && (
              <Btn
                variant="accent"
                disabled={!activeAvail}
                title={!activeAvail ? t('实例当前不可用，无法发送消息', 'Instance unavailable') : undefined}
                onClick={openChatAndFocus}
              >
                <Send className="h-3.5 w-3.5" /> {t('发送消息', 'Send Message')}
              </Btn>
            )}
            {inDetail && detailMenuItems.length > 0 && (
              <ActionMenu items={detailMenuItems} label={t('更多会话操作', 'More session actions')} />
            )}
            {!inDetail && selectedForDream.length > 0 && (
              <Btn onClick={() => setDreamOpen(true)}>
                <Sparkles className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
                {t('提炼记忆 · {n}', 'Consolidate · {n}', { n: selectedForDream.length })}
              </Btn>
            )}
            {!inDetail && !isZeroEmpty && (
              <Btn variant="primary" onClick={openNewModal}>
                <Plus className="h-3.5 w-3.5" /> {t('新建会话', 'New Session')}
              </Btn>
            )}
          </>
        )}
      />

      {!inDetail ? (
        <div className="flex-1 overflow-y-auto px-5 py-6 sm:px-7">
          <div className="mx-auto w-full max-w-[1440px]">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <SearchInput
                value={query}
                onChange={(v) => { setQuery(v); setPage(0); }}
                placeholder={t('搜索会话 ID、Agent、模型或最近消息', 'Search session ID, Agent, model, or message')}
                className="w-72 max-w-full"
              />
              <InstancePicker
                tasks={tasks}
                value={listFilterTask || ''}
                allowAll
                onChange={(next) => {
                  const nextTask = next || undefined;
                  setListFilterTask(nextTask);
                  onScopeChange({ ...(nextTask ? { task: nextTask } : {}) });
                  setPage(0);
                }}
                className="w-52"
              />
              {listFilterTask && (
                <Btn size="sm" disabled={selectingAgentAll} onClick={() => void handleSelectAllForFilteredAgent()}>
                  {selectingAgentAll ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Sparkles className="h-3.5 w-3.5 text-indigo-500" />}
                  {t('全选该 Agent 会话', 'Select All Agent Sessions')}
                </Btn>
              )}
              <Tabs
                value={statusFilter}
                onChange={setStatusFilter}
                items={[
                  { id: 'all', label: t('全部', 'All'), badge: effectiveTotal ?? pageRows.length },
                  { id: 'running', label: t('执行中', 'Running'), badge: runningCnt || '' },
                ]}
              />
            </div>
          </div>

          {error && (
            <div role="alert" className="mb-4 rounded-lg border border-red-200 bg-red-50/70 px-4 py-2.5 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/60 dark:text-red-300">
              {error}
            </div>
          )}

          <DataTable
            data={visibleRows}
            columns={columns}
            pageSize={pageSize}
            hidePagination
            footer={(visibleRows.length > 0 || page > 0 || (effectiveTotal ?? 0) > 0) ? (
              <Pager
                className="mt-4 pt-2"
                page={page}
                totalPages={totalPages}
                total={effectiveTotal}
                hasMore={hasMore}
                loading={loading}
                pageSize={pageSize}
                pageSizes={PAGE_SIZES}
                onPage={setPage}
                onPageSize={(sz) => { setPageSize(sz); setPage(0); }}
              />
            ) : null}
            loading={loading && !pageRows.length}
            tableClassName="table-fixed min-w-[880px]"
            emptyNode={(
              <EmptyState
                compact
                icon={<MessagesSquare className="h-5 w-5" />}
                title={query || listFilterTask || statusFilter === 'running' ? t('未找到匹配的会话', 'No matching sessions') : t('暂无会话记录', 'No sessions yet')}
                desc={query || listFilterTask || statusFilter === 'running'
                  ? t('请调整搜索词、筛选的 Agent 或状态条件。', 'Try adjusting your search, agent filter, or status filter.')
                  : t('发起新会话，与已部署的 Agent 进行对话、调试与轨迹追踪。', 'Start a new session to chat, debug, and trace runs with any deployed Agent.')}
                action={!query && !listFilterTask && statusFilter !== 'running' ? (
                  <Btn variant="primary" onClick={openNewModal}><Plus className="h-3.5 w-3.5" /> {t('新建会话', 'New Session')}</Btn>
                ) : undefined}
              />
            )}
          />
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {error && !activeSession ? (
            <div className="m-auto max-w-md space-y-3 text-center">
              <p role="alert" className="text-xs text-red-600 dark:text-red-400">{error}</p>
              <Btn size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('返回列表', 'Back to List')}</Btn>
            </div>
          ) : !activeSession ? (
            <div className="m-auto flex flex-col items-center gap-3 text-xs text-zinc-500 dark:text-zinc-400">
              {detailLoading ? (
                <><Loader2 className="h-5 w-5 animate-spin text-zinc-400" /><span>{t('正在加载会话详情…', 'Loading session details...')}</span></>
              ) : (
                <>
                  <MessagesSquare className="h-8 w-8 text-zinc-300 dark:text-zinc-600" />
                  <span>{t('未找到该会话', 'Session not found')}</span>
                  <Btn size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('返回列表', 'Back to List')}</Btn>
                </>
              )}
            </div>
          ) : (
            <SessionConversation
              key={skey(activeSession)}
              session={activeSession}
              activeTask={taskMap.get(activeSession.task_name)}
              revision={revision}
              available={taskNameSet.has(activeSession.task_name)}
              canManage={canManage}
              activeTab={activeDetailTab}
              composerOpen={composerOpen}
              onComposerOpenChange={setComposerOpen}
              focusChatTick={focusChatTick}
              workspaces={workspaces}
              models={models}
              memories={memories}
              envProfiles={envProfiles}
              skills={skills}
              mcpServers={mcpServers}
              onPreviewMemory={setPreviewMem}
              onOpenAgent={onOpenAgent}
              onAnalyzeTrace={onAnalyzeTrace}
              onOpenChat={openChatAndFocus}
              onRefresh={refresh}
              onRefreshTasks={onRefreshTasks}
              onOpenIntegrate={onOpenIntegrate}
              onTaskAction={onTaskAction}
              onApprovalsChanged={onApprovalsChanged}
              onCopy={onCopy}
              onNotify={onNotify}
              onPreviewArtifact={onPreviewArtifact}
            />
          )}
        </div>
      )}

      <NewSessionModal
        open={modalOpen}
        defaultTask={listFilterTask || activeSession?.task_name || ''}
        tasks={tasks}
        workspaces={workspaces}
        envProfiles={envProfiles}
        onClose={() => setModalOpen(false)}
        onCreated={handleSessionCreated}
        onNotify={onNotify}
      />

      <Modal open={Boolean(previewMem)} size="lg" title={previewMem ? `${previewMem.name} · ${previewMem.slug}.md` : ''} onClose={() => setPreviewMem(null)} footer={<Btn onClick={() => setPreviewMem(null)}>{t('关闭', 'Close')}</Btn>}>
        {previewMem && (
          <div className="max-h-[55vh] overflow-y-auto rounded-xl border border-zinc-200/85 bg-white p-4 dark:border-zinc-800 dark:bg-[#12151E]">
            <MarkdownView content={previewMem.content} />
          </div>
        )}
      </Modal>

      <DreamModal
        open={dreamOpen}
        tasks={tasks}
        defaultAgent={listFilterTask}
        models={models}
        memories={memories}
        preselectedSessions={dreamPreselected}
        onClose={() => setDreamOpen(false)}
        onSaved={() => { setSelectedForDream([]); void loadLibrary(); }}
        onNotify={onNotify}
      />
    </div>
  );
}
