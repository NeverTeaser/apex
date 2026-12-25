import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowLeft, ArrowRight, Brain, Check, Eye, Loader2, MessagesSquare, Plus, RefreshCw, Sparkles } from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { DreamModal } from '../components/DreamModal';
import { InstancePicker } from '../components/InstancePicker';
import { MarkdownView } from '../components/MarkdownView';
import { NewSessionModal } from '../components/NewSessionModal';
import { SessionConversation } from '../components/SessionConversation';
import { formatCost, formatTokens, sourceMeta } from '../components/TraceDrawer';
import { Badge, Btn, EmptyState, Modal, PageHeader, Pager, SearchInput, Tabs } from '../components/ui';
import { getActiveTenant, hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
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
  const [dreamOpen, setDreamOpen] = useState(false);
  const [listFilterTask, setListFilterTask] = useState<string | undefined>(() => (!scope.sessionID ? scope.task : undefined));

  const inDetail = Boolean(scope.sessionID);
  const activeDetailTab: SessionDetailTab = scope.tab || 'traces';
  const setDetailTab = useCallback((tab: SessionDetailTab) => {
    onScopeChange({ ...scope, tab: tab === 'traces' ? undefined : tab });
  }, [onScopeChange, scope]);
  const openChatAndFocus = useCallback(() => {
    setFocusChatTick((n) => n + 1);
    onScopeChange({ ...scope, tab: 'chat' });
  }, [onScopeChange, scope]);
  const refresh = useCallback(() => setRevision((v) => v + 1), []);
  const taskNameSet = useMemo(() => new Set(tasks.map((item) => item.metadata.name)), [tasks]);
  const taskMap = useMemo(() => new Map(tasks.map((item) => [item.metadata.name, item])), [tasks]);
  const memoryMap = useMemo(() => new Map(memories.map((m) => [m.id, m])), [memories]);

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

  const openSessionDetail = useCallback((s: GlobalSessionSummary) => {
    setActiveSession(s);
    onScopeChange({ task: s.task_name, sessionID: s.session_id });
  }, [onScopeChange]);

  const backToList = useCallback(() => {
    setActiveSession(null);
    onScopeChange({ ...(listFilterTask ? { task: listFilterTask } : {}) });
  }, [listFilterTask, onScopeChange]);

  const handleSessionCreated = useCallback((created: GlobalSessionSummary) => {
    setPage(0);
    setActiveSession(created);
    setFocusChatTick((n) => n + 1);
    onScopeChange({ task: created.task_name, sessionID: created.session_id, tab: 'chat' });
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
    setSelectedForDream((prev) => (prev.some((x) => skey(x) === k) ? prev.filter((x) => skey(x) !== k) : [...prev, s]));
  }, []);

  const dreamPreselected = useMemo<MemorySourceSession[]>(() => selectedForDream.map((s) => ({
    atespace: s.atespace, task_name: s.task_name, session_id: s.session_id, title: s.title,
  })), [selectedForDream]);

  const columns = useMemo<ColumnDef<GlobalSessionSummary, unknown>[]>(() => [
    {
      id: 'pick',
      header: () => <span className="sr-only">{t('选择', 'Select')}</span>,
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
            className={`grid h-4 w-4 place-items-center rounded border transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-violet-500/45 ${checked ? 'border-violet-600 bg-violet-600 text-white' : 'border-slate-300 bg-white hover:border-violet-400 dark:border-zinc-700 dark:bg-zinc-900'}`}
          >
            {checked && <Check className="h-2.5 w-2.5" />}
          </button>
        );
      },
    },
    {
      id: 'session_id',
      header: 'ID',
      meta: { className: 'w-[10.5%]' },
      accessorFn: (r) => `${r.session_id} ${r.title || ''} ${r.last_prompt || r.last_message || ''} ${r.task_name}`,
      cell: ({ row: { original: s } }) => (
        <button
          type="button"
          title={s.session_id}
          onClick={() => openSessionDetail(s)}
          className="flex w-full min-w-0 items-center gap-1.5 text-left font-mono text-xs font-semibold text-slate-800 hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400"
        >
          <span className={`h-2 w-2 shrink-0 rounded-full ${s.running ? 'animate-pulse bg-blue-500' : 'bg-slate-300 dark:bg-zinc-600'}`} />
          <span className="truncate">{s.session_id}</span>
        </button>
      ),
    },
    {
      id: 'session',
      header: t('会话', 'Session'),
      accessorFn: (r) => (r.title || r.last_prompt || r.last_message || '').trim(),
      cell: ({ row: { original: s } }) => {
        const title = (s.title || s.last_prompt || s.last_message || '').trim();
        return (
          <button
            type="button"
            title={title || s.session_id}
            onClick={() => openSessionDetail(s)}
            className="block w-full truncate text-left text-xs font-medium text-slate-700 hover:text-blue-600 dark:text-zinc-200 dark:hover:text-blue-400"
          >
            {title || t('新会话', 'New Session')}
          </button>
        );
      },
    },
    {
      id: 'instance',
      header: t('所属 Agent', 'Agent'),
      meta: { className: 'w-[10.5%]' },
      accessorFn: (r) => r.task_name,
      cell: ({ row: { original: s } }) => {
        const avail = taskNameSet.has(s.task_name);
        if (avail) {
          return (
            <button
              type="button"
              onClick={() => onOpenAgent(s.task_name)}
              title={s.task_name}
              className="block w-full truncate text-left text-xs font-medium text-blue-600 hover:underline dark:text-blue-400"
            >
              {s.task_name}
            </button>
          );
        }
        return (
          <span className="block w-full truncate text-xs font-medium text-rose-500 dark:text-rose-400" title={`${s.task_name} · ${t('已删除', 'Deleted')}`}>
            {s.task_name}
          </span>
        );
      },
    },
    {
      id: 'source',
      header: t('调用方式', 'Source'),
      meta: { className: 'w-[9.5%]', align: 'center' },
      accessorFn: (r) => (r.sources?.length ? r.sources.map((src) => sourceMeta(src, lang).label).join(' ') : ''),
      cell: ({ row: { original: s } }) => {
        const list = s.sources?.filter(Boolean) || [];
        if (!list.length) {
          return <span className="text-xs text-slate-400 dark:text-zinc-500">-</span>;
        }
        const first = sourceMeta(list[0], lang);
        const allTitle = list.map((src) => sourceMeta(src, lang).label).join(' · ');
        return (
          <div className="inline-flex max-w-full items-center gap-1 whitespace-nowrap" title={allTitle}>
            <span className={`inline-flex items-center rounded-md border px-1.5 py-0.5 text-[11px] font-medium leading-none ${first.cls}`}>
              {first.label}
            </span>
            {list.length > 1 && (
              <span className="font-mono text-[10.5px] text-slate-500 dark:text-zinc-400">+{list.length - 1}</span>
            )}
          </div>
        );
      },
    },
    {
      id: 'status',
      header: t('状态', 'Status'),
      meta: { className: 'w-[6.5%]', align: 'center' },
      accessorFn: (r) => (r.running ? t('执行中', 'Running') : t('空闲', 'Idle')),
      cell: ({ row: { original: s } }) => (
        <div className="whitespace-nowrap">
          <Badge tone={s.running ? 'blue' : 'slate'}>{s.running ? t('执行中', 'Running') : t('空闲', 'Idle')}</Badge>
        </div>
      ),
    },
    {
      id: 'messages',
      header: t('消息数', 'Messages'),
      meta: { className: 'w-[7.5%]', align: 'center' },
      accessorFn: (r) => r.message_count,
      cell: ({ row: { original: s } }) => (
        <span className="whitespace-nowrap font-mono text-xs tabular-nums text-slate-700 dark:text-zinc-200">
          {s.message_count}
        </span>
      ),
    },
    {
      id: 'tokens',
      header: 'Token',
      meta: { className: 'w-[7%]', align: 'center' },
      accessorFn: (r) => r.total_tokens,
      cell: ({ row: { original: s } }) => (
        <span className="whitespace-nowrap font-mono text-xs tabular-nums text-slate-700 dark:text-zinc-200">
          {formatTokens(s.total_tokens)}
        </span>
      ),
    },
    {
      id: 'cost',
      header: t('金额', 'Cost'),
      meta: { className: 'w-[7.5%]', align: 'center' },
      accessorFn: (r) => r.estimated_cost || 0,
      cell: ({ row: { original: s } }) => (
        <span className="whitespace-nowrap font-mono text-xs tabular-nums text-slate-700 dark:text-zinc-200">
          {formatCost(s.estimated_cost, s.cost_currency)}
        </span>
      ),
    },
    {
      id: 'updated',
      header: t('最近活跃', 'Last Active'),
      meta: { className: 'w-[10%]', align: 'center' },
      accessorFn: (r) => r.last_updated_at,
      cell: ({ row: { original: s } }) => <span className="whitespace-nowrap font-mono text-xs text-slate-500">{formatTime(s.last_updated_at, lang)}</span>,
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      meta: { className: 'w-[96px] 2xl:w-[116px]', align: 'center' },
      enableSorting: false,
      cell: ({ row: { original: s } }) => (
        <div className="flex flex-nowrap items-center gap-1.5 whitespace-nowrap">
          <Btn variant="primary" size="xs" onClick={() => openSessionDetail(s)}>
            <Eye className="h-3.5 w-3.5" /> {t('详情', 'Details')}
          </Btn>
        </div>
      ),
    },
  ], [lang, onOpenAgent, openSessionDetail, selectedDreamKeys, t, taskNameSet, toggleDreamPick]);

  const openNewModal = () => {
    void loadLibrary();
    setModalOpen(true);
  };

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        back={inDetail ? (
          <Btn variant="ghost" size="xs" onClick={backToList}><ArrowLeft className="h-3.5 w-3.5" /> {t('列表', 'Sessions')}</Btn>
        ) : undefined}
        icon={inDetail ? (
          <span className={`block h-2 w-2 rounded-full ${activeSession?.running ? 'animate-pulse bg-blue-500' : 'bg-slate-300 dark:bg-zinc-600'}`} />
        ) : (
          <MessagesSquare className="h-4.5 w-4.5 text-blue-600 dark:text-blue-400" />
        )}
        title={inDetail
          ? (activeSession?.title || activeSession?.task_name || scope.task || t('会话详情', 'Session Detail'))
          : t('会话', 'Sessions')}
        badge={inDetail ? (
          <>
            <Badge mono className="max-w-[200px] truncate">{activeSession?.session_id || scope.sessionID}</Badge>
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
        actions={(
          <>
            <Btn disabled={inDetail ? detailLoading : loading} onClick={refresh}>
              <RefreshCw className={`h-3.5 w-3.5 ${(inDetail ? detailLoading : loading) ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
            </Btn>
            {inDetail && activeSession && (
              <Btn onClick={() => { setSelectedForDream([activeSession]); setDreamOpen(true); }}>
                <Sparkles className="h-3.5 w-3.5 text-violet-500" /> {t('提炼记忆', 'Consolidate')}
              </Btn>
            )}
            {inDetail && activeSession && taskNameSet.has(activeSession.task_name) && (
              <Btn onClick={() => onOpenAgent(activeSession.task_name)}>
                {t('Agent 详情', 'Agent Details')} <ArrowRight className="h-3.5 w-3.5" />
              </Btn>
            )}
            {!inDetail && selectedForDream.length > 0 && (
              <Btn onClick={() => setDreamOpen(true)}>
                <Sparkles className="h-3.5 w-3.5 text-violet-500" />
                {t('提炼记忆 · {n}', 'Consolidate · {n}', { n: selectedForDream.length })}
              </Btn>
            )}
            {!inDetail && (
              <Btn variant="primary" onClick={openNewModal}>
                <Plus className="h-3.5 w-3.5" /> {t('新建会话', 'New Session')}
              </Btn>
            )}
          </>
        )}
      />

      {!inDetail ? (
        <div className="flex-1 overflow-y-auto px-7 py-5">
          <div className="w-full">
          <div className="mb-3.5 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <SearchInput
                value={query}
                onChange={(v) => { setQuery(v); setPage(0); }}
                placeholder={t('搜索会话 ID、Agent 或最近消息', 'Search session ID, Agent, or latest message')}
                className="w-80 max-w-full"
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
                className="w-56"
              />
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
            <div role="alert" className="mb-3 rounded-xl border border-red-200 bg-red-50 px-4 py-2.5 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/60 dark:text-red-300">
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
                className="border-t border-slate-200/80 bg-[#f7f8fa]/80 px-4 py-2.5 dark:border-zinc-800 dark:bg-zinc-950/40"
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
            tableClassName="table-fixed min-w-[1080px]"
            emptyNode={(
              <EmptyState
                compact
                icon={<MessagesSquare className="h-5 w-5" />}
                title={query || listFilterTask || statusFilter === 'running' ? t('未找到匹配的会话', 'No matching sessions') : t('暂无会话记录', 'No sessions yet')}
                desc={query || listFilterTask || statusFilter === 'running'
                  ? t('请调整搜索词、筛选的 Agent 或状态条件。', 'Try adjusting your search, agent filter, or status filter.')
                  : t('发起新会话，与已部署的 Agent 进行对话、调试和链路追踪。', 'Start a new session to chat, debug, and trace runs with any deployed Agent.')}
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
            <SessionConversation
              key={skey(activeSession)}
              session={activeSession}
              activeTask={taskMap.get(activeSession.task_name)}
              revision={revision}
              available={taskNameSet.has(activeSession.task_name)}
              canManage={canManage}
              activeTab={activeDetailTab}
              onTabChange={setDetailTab}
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
    </div>
  );
}
