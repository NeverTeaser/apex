import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { AlertCircle, ArrowLeft, ArrowRight, Bot, Brain, Check, CheckCircle2, ChevronDown, ChevronRight, Code2, Download, Eye, History, Layers, Loader2, MessageSquare, MessageSquarePlus, Pencil, Play, Plus, RefreshCw, ShieldCheck, Sparkles, Terminal, Trash2, Wrench } from 'lucide-react';
import { CollabFlowGraph } from '../components/CollabFlowGraph';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { MarkdownView } from '../components/MarkdownView';
import { Badge, Btn, CLS, Field, GatewaySelect, Modal, SearchInput, Select, Tabs, ToggleChip, toggleItem, type Tone } from '../components/ui';
import { artifactDownloadURL, hubAPI } from '../lib/api';
import { formatBytes, formatTime, runnerDisplayName } from '../lib/format';
import { localizeTemplate, useI18n, type TranslateFn } from '../lib/i18n';
import type { AXGateway, AXWorkspace, AgentTeam, AgentTemplate, ModelConfig, TeamBoardMessage, TeamRunResponse, TeamSessionSummary, TranscriptStep } from '../types/api';

function makeCollabSessionID(): string {
  const rand = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID().replace(/-/g, '').slice(0, 8)
    : Math.random().toString(36).slice(2, 10);
  return `sess-${rand}`;
}

function getMsgStyle(kind: string, t: TranslateFn): [string, string] {
  switch (kind) {
    case 'delegate': return [t('派单', 'Delegate'), 'border-violet-200 bg-violet-50/50 dark:border-violet-500/30 dark:bg-violet-500/10'];
    case 'result': return [t('回传', 'Result'), 'border-emerald-200 bg-emerald-50/50 dark:border-emerald-500/30 dark:bg-emerald-500/10'];
    case 'error': return [t('异常', 'Error'), 'border-red-200 bg-red-50/60 dark:border-red-500/30 dark:bg-red-500/10'];
    case 'goal': return [t('目标', 'Goal'), 'border-blue-200 bg-blue-50/50 dark:border-blue-500/30 dark:bg-blue-500/10'];
    case 'summary': return [t('汇总', 'Summary'), 'border-slate-200 bg-slate-50/70 dark:border-zinc-800 dark:bg-zinc-950'];
    default: return [t('备注', 'Note'), 'border-slate-200 bg-slate-50/70 dark:border-zinc-800 dark:bg-zinc-950'];
  }
}

function formatStepPayload(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  if ((trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'))) {
    try { return JSON.stringify(JSON.parse(trimmed), null, 2); } catch { /* keep raw */ }
  }
  return raw;
}

function getStepDisplay(st: TranscriptStep, t: TranslateFn): { tone: Tone; tag: string; title: string; right: string; raw: string; isErr?: boolean } {
  const raw = (st.kind === 'tool_call' ? (st.input || st.content) : (st.content || st.input)) || '';
  if (st.kind === 'thinking') {
    return { tone: 'violet', tag: t('思考', 'Think'), title: t('推理过程', 'Reasoning'), right: t('{n} 字', '{n} chars', { n: raw.length }), raw };
  }
  if (st.kind === 'tool_call') {
    return { tone: 'blue', tag: t('工具', 'Tool'), title: st.tool || t('工具调用', 'Tool Call'), right: t('调用参数', 'Args'), raw };
  }
  if (st.kind === 'tool_result') {
    const ok = (st.exit_code ?? 0) === 0;
    return { tone: ok ? 'emerald' : 'amber', tag: ok ? t('结果', 'Result') : t('异常', 'Error'), title: st.tool || t('工具返回', 'Tool Output'), right: `exit ${st.exit_code ?? 0}`, raw, isErr: !ok };
  }
  return { tone: 'slate', tag: String(st.kind || t('步骤', 'Step')), title: st.tool || '', right: raw ? t('{n} 字', '{n} chars', { n: raw.length }) : '', raw };
}

function BoardMessageBody({ content }: { content: string }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const isLong = content.length > 520 || content.split('\n').length > 8;

  return (
    <div className="min-w-0">
      <div className={`relative text-xs leading-relaxed text-slate-700 dark:text-zinc-300 ${isLong && !expanded ? 'max-h-48 overflow-hidden' : ''}`}>
        <MarkdownView content={content} />
        {isLong && !expanded && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-t from-white/95 via-white/70 to-transparent dark:from-zinc-900/95 dark:via-zinc-900/70" />
        )}
      </div>
      {isLong && (
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="mt-1 inline-flex items-center gap-1 text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400"
        >
          {expanded ? t('收起', 'Collapse') : t('展开全文', 'Show more')}
        </button>
      )}
    </div>
  );
}

function ExecutionStepRow({ step, index }: { step: TranscriptStep; index: number }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const meta = getStepDisplay(step, t);
  const preview = meta.raw.slice(0, 160).replace(/\s+/g, ' ').trim();
  const body = useMemo(() => {
    if (!expanded || !meta.raw) return '';
    const formatted = formatStepPayload(meta.raw);
    return formatted.length > 24000
      ? `${formatted.slice(0, 24000)}\n\n${t('...（已截断，仅显示前 24,000 字符）', '...(truncated, showing first 24,000 characters)')}`
      : formatted;
  }, [expanded, meta.raw, t]);

  return (
    <div className="min-w-0 overflow-hidden rounded-lg border border-slate-200/90 bg-white dark:border-zinc-800 dark:bg-zinc-900">
      <button
        type="button"
        onClick={() => setExpanded((v) => !v)}
        className="flex w-full items-center justify-between gap-2.5 px-3 py-2 text-left text-xs transition hover:bg-slate-50 dark:hover:bg-zinc-800/60"
      >
        <span className="flex min-w-0 flex-1 items-center gap-2">
          {expanded ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />}
          <span className="w-6 shrink-0 font-mono text-[10.5px] text-slate-400 tabular-nums">#{index + 1}</span>
          <Badge tone={meta.tone}>
            {step.kind === 'thinking' ? <Brain className="h-3 w-3" /> : step.kind === 'tool_call' ? <Wrench className="h-3 w-3" /> : meta.isErr ? <AlertCircle className="h-3 w-3" /> : <CheckCircle2 className="h-3 w-3" />}
            {meta.tag}
          </Badge>
          {meta.title && (
            <span className={`shrink-0 font-medium text-slate-800 dark:text-zinc-100 ${step.kind === 'tool_call' || step.kind === 'tool_result' ? 'font-mono text-[11.5px]' : ''}`}>
              {meta.title}
            </span>
          )}
          {preview && <span className="min-w-0 truncate text-[11px] text-slate-400 dark:text-zinc-500">{preview}</span>}
        </span>
        {meta.right && <span className="shrink-0 font-mono text-[10.5px] text-slate-400">{meta.right}</span>}
      </button>
      {expanded && body && (
        <pre className="max-h-60 overflow-auto border-t border-slate-100 bg-slate-50/70 p-3 font-mono text-[11.5px] leading-relaxed whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
          {body}
        </pre>
      )}
    </div>
  );
}

function ExecutionStepsPanel({ steps }: { steps: TranscriptStep[] }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState<'all' | 'tools' | 'thinking'>('all');

  const normalized = useMemo(() => {
    const out: TranscriptStep[] = [];
    for (const st of steps) {
      const prev = out[out.length - 1];
      if (st.kind === 'thinking' && prev?.kind === 'thinking') {
        const a = prev.content || '', b = st.content || '';
        prev.content = a && b ? `${a}${a.endsWith('\n') || b.startsWith('\n') ? '' : '\n'}${b}` : (a || b);
      } else {
        out.push({ ...st });
      }
    }
    return out;
  }, [steps]);

  const counts = useMemo(() => {
    let think = 0, toolCalls = 0, errs = 0;
    for (const st of normalized) {
      if (st.kind === 'thinking') think++;
      else if (st.kind === 'tool_call') toolCalls++;
      else if (st.kind === 'tool_result' && (st.exit_code ?? 0) !== 0) errs++;
    }
    return { think, toolCalls, errs };
  }, [normalized]);

  const visible = useMemo(() => (
    filter === 'all'
      ? normalized
      : filter === 'thinking'
        ? normalized.filter((s) => s.kind === 'thinking')
        : normalized.filter((s) => s.kind !== 'thinking')
  ), [normalized, filter]);

  return (
    <div className="overflow-hidden rounded-xl border border-slate-200 bg-slate-50/75 dark:border-zinc-800 dark:bg-zinc-950/70">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-left text-xs transition hover:bg-slate-100/80 dark:hover:bg-zinc-900/70"
      >
        <span className="inline-flex items-center gap-2 font-medium text-slate-700 dark:text-zinc-200">
          {open ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
          <span>{t('执行步骤', 'Execution Steps')}</span>
          <span className="font-mono text-[11px] text-slate-400">{normalized.length}</span>
        </span>
        <span className="flex flex-wrap items-center gap-1.5">
          {counts.toolCalls > 0 && <Badge tone="blue"><Wrench className="h-3 w-3" /> {t('工具 {n}', '{n} tools', { n: counts.toolCalls })}</Badge>}
          {counts.think > 0 && <Badge tone="violet"><Brain className="h-3 w-3" /> {t('思考 {n}', '{n} thoughts', { n: counts.think })}</Badge>}
          {counts.errs > 0 && <Badge tone="amber"><AlertCircle className="h-3 w-3" /> {t('异常 {n}', '{n} errors', { n: counts.errs })}</Badge>}
        </span>
      </button>

      {open && (
        <div className="border-t border-slate-200 p-3 dark:border-zinc-800">
          <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
            <Tabs
              value={filter}
              onChange={setFilter}
              items={[
                { id: 'all', label: t('全部', 'All'), badge: normalized.length },
                { id: 'tools', label: t('工具调用', 'Tools'), badge: normalized.length - counts.think },
                { id: 'thinking', label: t('思考过程', 'Thinking'), badge: counts.think },
              ]}
            />
            <span className="font-mono text-[10.5px] text-slate-400">{t('点击单步展开详情', 'Click any step for details')}</span>
          </div>

          <div className="max-h-[400px] space-y-1.5 overflow-x-hidden overflow-y-auto pr-0.5">
            {!visible.length ? (
              <div className="py-6 text-center text-xs text-slate-400">{t('当前筛选下无步骤', 'No steps match this filter')}</div>
            ) : visible.map((st, idx) => <ExecutionStepRow key={`${filter}-${idx}`} step={st} index={idx} />)}
          </div>
        </div>
      )}
    </div>
  );
}

export function CollabPage({
  teams, templates, models, gateways, workspaces, defaultGateway = 'platform-ai-gw',
  selectedTeamID, onSelectTeamID, selectedSessionID, onSelectSessionID, flowTab, onFlowTabChange, isAdmin,
  onRefresh, onOpenDebug, onOpenIntegrateTeam, onPreviewArtifact, onNotify,
}: {
  teams: AgentTeam[]; templates: AgentTemplate[]; models: ModelConfig[]; gateways: AXGateway[];
  workspaces: AXWorkspace[]; defaultGateway?: string;
  selectedTeamID?: string; onSelectTeamID?: (id: string) => void;
  selectedSessionID?: string; onSelectSessionID?: (sid: string) => void;
  flowTab?: 'topology' | 'timeline'; onFlowTabChange?: (tab: 'topology' | 'timeline') => void;
  isAdmin: boolean; onRefresh: () => void;
  onOpenDebug: (taskName: string) => void; onOpenIntegrateTeam: (team: AgentTeam) => void;
  onPreviewArtifact: (item: { key: string; filename: string; downloadPath: string }) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const [localSelectedID, setLocalSelectedID] = useState('');
  const selectedID = selectedTeamID !== undefined ? selectedTeamID : localSelectedID;
  const setSelectedID = useCallback((id: string) => {
    if (onSelectTeamID) onSelectTeamID(id);
    else setLocalSelectedID(id);
  }, [onSelectTeamID]);
  const [localSessionID, setLocalSessionID] = useState('');
  const activeSessionID = selectedSessionID !== undefined ? selectedSessionID : localSessionID;
  const setActiveSessionID = useCallback((sid: string) => {
    if (onSelectSessionID) onSelectSessionID(sid);
    else setLocalSessionID(sid);
  }, [onSelectSessionID]);
  const activeSessionIDRef = useRef(activeSessionID);
  activeSessionIDRef.current = activeSessionID;
  const [teamSessions, setTeamSessions] = useState<TeamSessionSummary[]>([]);
  const [sessionMenuOpen, setSessionMenuOpen] = useState(false);
  const sessionMenuRef = useRef<HTMLDivElement | null>(null);
  const [search, setSearch] = useState(''), [leaderFilter, setLeaderFilter] = useState('all');
  const [board, setBoard] = useState<TeamBoardMessage[]>([]), [goal, setGoal] = useState(''), [running, setRunning] = useState(false);
  const [elapsedSec, setElapsedSec] = useState(0), [lastRun, setLastRun] = useState<TeamRunResponse | null>(null), [noteInput, setNoteInput] = useState('');
  const [boardScope, setBoardScope] = useState<'latest' | 'all'>('latest');
  const boardScrollRef = useRef<HTMLDivElement | null>(null);
  const boardStickBottomRef = useRef(true);
  const imeComposingRef = useRef(false), imeEndedAtRef = useRef(0);
  const [createOpen, setCreateOpen] = useState(false), [editingTeam, setEditingTeam] = useState<AgentTeam | null>(null), [creating, setCreating] = useState(false);
  const [pendingTeam, setPendingTeam] = useState<AgentTeam | null>(null);
  const [f, setF] = useState({ id: '', name: '', desc: '', leaderRunner: 'builtin-react', modelConfigID: '', gatewayName: defaultGateway, wsName: '', wsPath: '/workspace', allowedTpls: [] as string[], maxSub: '4', maxCalls: '16' });
  const patch = (p: Partial<typeof f> | ((prev: typeof f) => Partial<typeof f>)) => setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) }));

  const activeTeam = selectedID ? (teams.find((tm) => tm.id === selectedID) || (pendingTeam?.id === selectedID ? pendingTeam : null)) : null;
  const isSmartTeam = (tm: AgentTeam) => tm.mode === 'smart_agent' || Boolean(tm.leader_agent_id);
  useEffect(() => {
    if (pendingTeam && teams.some((tm) => tm.id === pendingTeam.id)) setPendingTeam(null);
    if (selectedID && teams.length > 0 && !teams.some((tm) => tm.id === selectedID) && pendingTeam?.id !== selectedID) {
      setSelectedID('');
    }
  }, [teams, selectedID, pendingTeam, setSelectedID]);

  useEffect(() => {
    if (!sessionMenuOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      if (sessionMenuRef.current && !sessionMenuRef.current.contains(e.target as Node)) setSessionMenuOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => { if (e.key === 'Escape') setSessionMenuOpen(false); };
    document.addEventListener('mousedown', onMouseDown);
    window.addEventListener('keydown', onKeyDown);
    return () => { document.removeEventListener('mousedown', onMouseDown); window.removeEventListener('keydown', onKeyDown); };
  }, [sessionMenuOpen]);

  const filteredTeams = useMemo(() => leaderFilter === 'all' ? teams : leaderFilter === 'smart_agent' ? teams.filter(isSmartTeam) : teams.filter((tm) => tm.leader_runner === leaderFilter), [teams, leaderFilter]);
  const loadBoard = useCallback(async (id: string, sid?: string) => {
    if (!id) { setBoard([]); return; }
    const targetSID = sid ?? activeSessionIDRef.current;
    if (!targetSID) { setBoard([]); return; }
    try { setBoard((await hubAPI.getTeamBoard(id, 80, targetSID)).messages ?? []); } catch { /* ignore */ }
  }, []);
  const loadSessions = useCallback(async (id: string) => {
    if (!id) { setTeamSessions([]); return [] as TeamSessionSummary[]; }
    try {
      const list = (await hubAPI.listTeamSessions(id)).sessions ?? [];
      setTeamSessions(list);
      return list;
    } catch {
      setTeamSessions([]);
      return [] as TeamSessionSummary[];
    }
  }, []);

  // When entering a team: attach to explicit URL session or an actively running session;
  // otherwise start cleanly in a fresh New Session instead of dumping all historical runs.
  useEffect(() => {
    let cancelled = false;
    setSessionMenuOpen(false);
    boardStickBottomRef.current = true;
    if (!activeTeam) {
      setTeamSessions([]);
      setBoard([]);
      return;
    }
    void (async () => {
      const list = await loadSessions(activeTeam.id);
      if (cancelled) return;
      const preset = activeSessionIDRef.current.trim();
      if (preset) {
        await loadBoard(activeTeam.id, preset);
        return;
      }
      const liveRunning = list.find((s) => s.status === 'running');
      if (liveRunning) {
        setActiveSessionID(liveRunning.session_id);
        await loadBoard(activeTeam.id, liveRunning.session_id);
        return;
      }
      const freshSID = makeCollabSessionID();
      setActiveSessionID(freshSID);
      setBoard([]);
    })();
    return () => { cancelled = true; };
  }, [activeTeam?.id, loadBoard, loadSessions, setActiveSessionID]);

  // Reload session-scoped board whenever the user switches sessions within the same team.
  useEffect(() => {
    if (!activeTeam || !activeSessionID) return;
    boardStickBottomRef.current = true;
    void loadBoard(activeTeam.id, activeSessionID);
  }, [activeTeam?.id, activeSessionID, loadBoard]);

  const activeSessionMeta = useMemo(
    () => teamSessions.find((s) => s.session_id === activeSessionID) || null,
    [teamSessions, activeSessionID],
  );
  const startNewSession = useCallback(() => {
    const freshSID = makeCollabSessionID();
    setActiveSessionID(freshSID);
    setBoard([]);
    setLastRun(null);
    setSessionMenuOpen(false);
  }, [setActiveSessionID]);
  const selectExistingSession = useCallback((sid: string) => {
    setActiveSessionID(sid);
    setLastRun(null);
    setSessionMenuOpen(false);
  }, [setActiveSessionID]);

  // Infer whether a server-side team run is still active (e.g. after F5 reload).
  const latestGoalIdx = useMemo(() => {
    for (let i = board.length - 1; i >= 0; i -= 1) {
      if (board[i].kind === 'goal') return i;
    }
    return -1;
  }, [board]);
  const inferredRunningSince = useMemo(() => {
    if (!activeTeam) return null;
    if (latestGoalIdx >= 0) {
      const goalTs = Date.parse(board[latestGoalIdx].timestamp);
      if (!Number.isFinite(goalTs) || Date.now() - goalTs > 12 * 60_000) return null;
      const leaderNames = new Set([activeTeam.leader_task, activeTeam.leader_agent_name].filter(Boolean));
      for (let i = latestGoalIdx + 1; i < board.length; i += 1) {
        const m = board[i];
        if (m.kind === 'summary') return null;
        if (m.kind === 'error' && (!m.from || leaderNames.has(m.from))) return null;
      }
      return goalTs;
    }
    // Also detect implicit Debug/API triggered team runs with open delegations and no terminal summary yet.
    let openDelegations = 0;
    let firstDelegateTs = 0;
    for (const m of board) {
      if (m.kind === 'delegate') {
        openDelegations += 1;
        if (!firstDelegateTs) firstDelegateTs = Date.parse(m.timestamp) || 0;
      } else if (m.kind === 'result' || m.kind === 'error') {
        openDelegations = Math.max(0, openDelegations - 1);
      } else if (m.kind === 'summary') {
        openDelegations = 0;
        firstDelegateTs = 0;
      }
    }
    if (openDelegations > 0 && firstDelegateTs > 0 && Date.now() - firstDelegateTs <= 12 * 60_000) {
      return firstDelegateTs;
    }
    return null;
  }, [activeTeam, board, latestGoalIdx]);
  const effectiveRunning = running || inferredRunningSince !== null;

  useEffect(() => {
    if (!effectiveRunning || !activeTeam) return;
    if (!running && inferredRunningSince !== null) {
      setElapsedSec(Math.max(0, Math.floor((Date.now() - inferredRunningSince) / 1000)));
    }
    const t1 = window.setInterval(() => void loadBoard(activeTeam.id, activeSessionIDRef.current), 1200);
    const t2 = window.setInterval(() => {
      if (running) setElapsedSec((s) => s + 1);
      else if (inferredRunningSince !== null) setElapsedSec(Math.max(0, Math.floor((Date.now() - inferredRunningSince) / 1000)));
    }, 1000);
    return () => { window.clearInterval(t1); window.clearInterval(t2); };
  }, [effectiveRunning, running, inferredRunningSince, activeTeam, loadBoard]);

  const visibleBoard = useMemo(() => (boardScope === 'latest' && latestGoalIdx >= 0 ? board.slice(latestGoalIdx) : board), [board, boardScope, latestGoalIdx]);
  useEffect(() => {
    const el = boardScrollRef.current;
    if (!el || !boardStickBottomRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [visibleBoard.length, activeTeam?.id, boardScope]);

  const openCreateModal = () => {
    const suf = Math.floor((Date.now() / 1000) % 10000), defMC = models.find((m) => m.is_default) || models[0];
    const gw = defMC?.gateway_name || (gateways.some((g) => g.metadata.name === defaultGateway) ? defaultGateway : gateways[0]?.metadata.name || defaultGateway);
    setEditingTeam(null);
    setF({ id: `team-${suf}`, name: t('协作团队-{suf}', 'Collab Team-{suf}', { suf }), desc: '', leaderRunner: 'builtin-react', modelConfigID: defMC?.id || '', gatewayName: gw, wsName: '', wsPath: '/workspace', allowedTpls: [], maxSub: '4', maxCalls: '16' });
    setCreateOpen(true);
  };
  const openEditModal = useCallback((tm: AgentTeam) => {
    setEditingTeam(tm);
    setF({
      id: tm.id,
      name: tm.name || tm.id,
      desc: tm.description || '',
      leaderRunner: tm.leader_runner || 'builtin-react',
      modelConfigID: tm.model_config_id || '',
      gatewayName: tm.gateway_name || defaultGateway,
      wsName: tm.workspace_name || '',
      wsPath: tm.workspace_path || '/workspace',
      allowedTpls: [...(tm.allowed_templates ?? [])],
      maxSub: String(tm.max_subagents || 4),
      maxCalls: String(tm.max_calls || 16),
    });
    setCreateOpen(true);
  }, [defaultGateway]);
  const handleSaveTeam = async () => {
    const parsedSub = Number.parseInt(f.maxSub.trim(), 10);
    const parsedCalls = Number.parseInt(f.maxCalls.trim(), 10);
    const maxSubagents = Number.isFinite(parsedSub) ? Math.min(20, Math.max(1, parsedSub)) : 4;
    const maxCalls = Number.isFinite(parsedCalls) ? Math.min(50, Math.max(1, parsedCalls)) : 16;
    if (editingTeam) {
      if (!f.name.trim()) return onNotify(t('请输入团队名称', 'Please enter a team name'), 'err');
      setCreating(true);
      try {
        const smart = isSmartTeam(editingTeam);
        const payload: Record<string, unknown> = {
          name: f.name.trim(),
          description: f.desc.trim(),
          max_subagents: maxSubagents,
          max_calls: maxCalls,
        };
        if (!smart) {
          payload.gateway_name = f.gatewayName;
          payload.workspace_name = f.wsName.trim();
          payload.workspace_path = f.wsPath.trim() || '/workspace';
          payload.model_config_id = f.modelConfigID;
          payload.allowed_templates = f.allowedTpls;
        }
        const updated = await hubAPI.updateTeam(editingTeam.id, payload);
        onNotify(t('团队 {name} 已更新', 'Team {name} updated', { name: updated.name }), 'ok');
        setCreateOpen(false);
        setEditingTeam(null);
        onRefresh();
      } catch (err) {
        onNotify(t('更新团队失败: {err}', 'Failed to update team: {err}', { err: (err as Error).message }), 'err');
      } finally {
        setCreating(false);
      }
      return;
    }
    if (!f.id.trim()) return onNotify(t('请输入团队 ID', 'Please enter a team ID'), 'err');
    setCreating(true);
    try {
      const created = await hubAPI.createTeam({ id: f.id.trim(), name: f.name.trim() || f.id.trim(), description: f.desc.trim(), mode: 'instance', gateway_name: f.gatewayName, workspace_name: f.wsName.trim(), workspace_path: f.wsPath.trim() || '/workspace', leader_runner: f.leaderRunner, model_config_id: f.modelConfigID, allowed_templates: f.allowedTpls, max_subagents: maxSubagents, max_calls: maxCalls });
      onNotify(t('团队 {name} 已创建', 'Team {name} created', { name: created.name }), 'ok');
      setPendingTeam(created);
      setCreateOpen(false);
      setActiveSessionID('');
      setSelectedID(created.id);
      onRefresh();
    } catch (err) { onNotify(t('创建团队失败: {err}', 'Failed to create team: {err}', { err: (err as Error).message }), 'err'); } finally { setCreating(false); }
  };
  const handleDeleteTeam = useCallback(async (tm: AgentTeam) => {
    if (!(await confirm({ title: t('删除协作团队', 'Delete Collab Team'), target: `${tm.name} (${tm.id})`, confirmText: t('确认删除', 'Delete'), description: isSmartTeam(tm) ? t('仅删除协作组和消息板记录，保留关联应用及其运行实例。', 'Deletes only the collab team and message board history; linked apps and running instances are preserved.') : t('将销毁 Leader 及关联子实例，已有产物保留。', 'Destroys the Leader and linked sub-instances; existing artifacts are preserved.') }))) return;
    try { await hubAPI.deleteTeam(tm.id); onNotify(t('已删除团队 {name}', 'Deleted team {name}', { name: tm.name }), 'ok'); if (selectedID === tm.id) setSelectedID(''); setLastRun(null); onRefresh(); }
    catch (err) { onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [confirm, onNotify, onRefresh, selectedID, setSelectedID, t]);
  const handleRunTeam = async () => {
    if (!activeTeam || !goal.trim() || running) return;
    const sid = activeSessionID || makeCollabSessionID();
    if (!activeSessionID) setActiveSessionID(sid);
    setRunning(true); setElapsedSec(0); setLastRun(null);
    try {
      const res = await hubAPI.runTeam(activeTeam.id, goal.trim(), 600, sid);
      setLastRun(res); setBoard(res.board ?? []);
      onNotify(t('执行完成 ({sec}s)', 'Completed ({sec}s)', { sec: (res.result.duration_ms / 1000).toFixed(1) }), 'ok');
      void loadSessions(activeTeam.id);
      onRefresh();
    } catch (err) {
      onNotify(t('协作执行失败: {err}', 'Collab run failed: {err}', { err: (err as Error).message }), 'err');
      void loadBoard(activeTeam.id, sid);
      void loadSessions(activeTeam.id);
    } finally { setRunning(false); }
  };
  const handlePostNote = async () => {
    if (!activeTeam || !noteInput.trim()) return;
    const sid = activeSessionID || makeCollabSessionID();
    if (!activeSessionID) setActiveSessionID(sid);
    try {
      await hubAPI.postTeamBoard(activeTeam.id, { session_id: sid, from: 'user', to: 'all', content: noteInput.trim() });
      setNoteInput('');
      void loadBoard(activeTeam.id, sid);
      void loadSessions(activeTeam.id);
    }
    catch (err) { onNotify(t('发布失败: {err}', 'Failed to post: {err}', { err: (err as Error).message }), 'err'); }
  };

  const teamColumns = useMemo<ColumnDef<AgentTeam, unknown>[]>(() => [
    {
      id: 'name', header: t('协作团队', 'Collab Team'), accessorFn: (r) => `${r.name} ${r.id} ${r.leader_agent_name || ''} ${r.leader_task} ${r.workspace_name || ''}`,
      cell: ({ row: { original: tm } }) => {
        const subline = `${tm.id} · ${isSmartTeam(tm) ? t('统筹：{name}', 'Coordinator: {name}', { name: tm.leader_agent_name || tm.leader_agent_id || '' }) : tm.leader_task}`;
        return (
          <div className="max-w-[230px] min-w-0">
            <button type="button" title={tm.name} onClick={() => { setActiveSessionID(''); setSelectedID(tm.id); setLastRun(null); }} className="flex max-w-full items-center gap-2 font-semibold hover:text-blue-600 dark:hover:text-blue-400">
              <span className={`h-2 w-2 shrink-0 rounded-full ${tm.leader_online ? 'bg-emerald-500' : 'bg-slate-300 dark:bg-zinc-600'}`} />
              <span className="truncate">{tm.name}</span>
            </button>
            <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[11px] text-slate-500">
              <span className="min-w-0 truncate" title={subline}>{subline}</span>
              {isAdmin && <span className="shrink-0"><Badge>{tm.owner_username || t('管理员', 'Admin')}</Badge></span>}
            </div>
          </div>
        );
      },
    },
    {
      id: 'leader_runner', header: t('状态 / 引擎', 'Status / Runtime'), accessorFn: (r) => `${r.leader_online ? t('在线', 'Online') : t('休眠', 'Suspended')} ${isSmartTeam(r) ? 'smart_agent' : r.leader_runner}`,
      cell: ({ row: { original: tm } }) => (
        <div className="flex flex-nowrap items-center gap-1.5 whitespace-nowrap">
          <Badge tone={tm.leader_online ? 'emerald' : 'slate'}>{tm.leader_online ? t('在线', 'Online') : t('休眠', 'Suspended')}</Badge>
          {isSmartTeam(tm) ? <Badge tone="indigo"><Sparkles className="h-3 w-3" /> {t('应用协作', 'App Collab')}</Badge> : <Badge tone={tm.leader_runner === 'omp' ? 'violet' : 'blue'}>{runnerDisplayName(tm.leader_runner, lang)}</Badge>}
        </div>
      ),
    },
    {
      id: 'workspace', header: t('成员 / 工作区', 'Members / Workspace'), accessorFn: (r) => `${(r.member_agents || []).map((m) => m.name).join(' ')} ${r.workspace_name || t('默认', 'Default')} ${r.gateway_name}`,
      cell: ({ row: { original: tm } }) => isSmartTeam(tm) ? (
        <div className="flex max-w-[160px] flex-wrap items-center gap-1 text-xs">
          {(tm.member_agents ?? []).length ? (tm.member_agents ?? []).slice(0, 2).map((m) => <Badge key={m.id}><Bot className="h-3 w-3 text-indigo-500" /><span className="max-w-[80px] truncate">{m.name}</span></Badge>) : <span className="truncate text-[11px] text-slate-400">{t('使用统筹自带协作列表', 'Uses coordinator collab list')}</span>}
          {(tm.member_agents ?? []).length > 2 && <span className="text-[11px] text-slate-400">+{(tm.member_agents ?? []).length - 2}</span>}
        </div>
      ) : (
        <div className="max-w-[140px] min-w-0 text-xs">
          <div className="truncate" title={tm.workspace_name ? `${tm.workspace_name} (${tm.workspace_path || '/workspace'})` : t('默认工作区', 'Default Workspace')}>
            {tm.workspace_name ? `${tm.workspace_name} (${tm.workspace_path || '/workspace'})` : t('默认工作区', 'Default Workspace')}
          </div>
          <div className="mt-0.5 truncate text-[11px] text-slate-500" title={tm.gateway_name}>{tm.gateway_name}</div>
        </div>
      ),
    },
    { id: 'stats', header: t('记录 / 配额', 'Messages / Quota'), accessorFn: (r) => r.board_count ?? 0, cell: ({ row: { original: tm } }) => <div className="whitespace-nowrap text-xs"><div className="font-medium">{t('{count} 条记录', '{count} msgs', { count: tm.board_count ?? 0 })}</div><div className="mt-0.5 text-[11px] text-slate-500">{t('子实例 ≤ {sub} · 委派 ≤ {calls}', 'Sub-agents ≤ {sub} · Calls ≤ {calls}', { sub: tm.max_subagents, calls: tm.max_calls })}</div></div> },
    { id: 'created_at', header: t('创建时间', 'Created'), accessorFn: (r) => r.created_at, cell: ({ row }) => <span className="whitespace-nowrap text-xs text-slate-500">{formatTime(row.original.created_at, lang)}</span> },
    {
      id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
      cell: ({ row: { original: tm } }) => (
        <div className="flex flex-nowrap items-center gap-1 whitespace-nowrap">
          <Btn variant="primary" size="xs" onClick={() => { setActiveSessionID(''); setSelectedID(tm.id); setLastRun(null); }}><Layers className="h-3.5 w-3.5" /> {t('工作流', 'Workflow')}</Btn>
          <Btn size="icon" aria-label={t('编辑团队', 'Edit team')} title={t('编辑团队', 'Edit team')} onClick={() => openEditModal(tm)}><Pencil className="h-3.5 w-3.5" /></Btn>
          <Btn size="icon" aria-label={t('查看 API 调用代码', 'View API integration code')} title={t('查看 API 调用代码', 'View API integration code')} onClick={() => onOpenIntegrateTeam(tm)}><Code2 className="h-3.5 w-3.5" /></Btn>
          <Btn size="icon" aria-label={t('调试 Leader', 'Debug Leader')} title={t('调试 Leader', 'Debug Leader')} onClick={() => onOpenDebug(tm.leader_task)}><Terminal className="h-3.5 w-3.5" /></Btn>
          <Btn variant="danger" size="icon" aria-label={t('删除团队', 'Delete team')} title={t('删除团队', 'Delete team')} onClick={() => void handleDeleteTeam(tm)}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [handleDeleteTeam, isAdmin, lang, onOpenDebug, onOpenIntegrateTeam, openEditModal, setActiveSessionID, setSelectedID, t]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className={`${CLS.header} flex items-center justify-between gap-4`}>
        <div className="flex items-center gap-3">
          {activeTeam ? (
            <>
              <Btn size="xs" onClick={() => { setActiveSessionID(''); setSelectedID(''); setLastRun(null); }}><ArrowLeft className="h-3.5 w-3.5" /> {t('列表', 'Teams')}</Btn>
              <div className="flex min-w-0 items-center gap-2"><span className={`h-2 w-2 shrink-0 rounded-full ${activeTeam.leader_online ? 'bg-emerald-500' : 'bg-slate-300'}`} /><h1 className="max-w-[420px] truncate text-[17px] font-semibold tracking-tight" title={activeTeam.name}>{activeTeam.name}</h1><Badge>{runnerDisplayName(activeTeam.leader_runner, lang)}</Badge></div>
            </>
          ) : <h1 className="text-[17px] font-semibold tracking-tight">{t('多 Agent 协作', 'Multi-Agent Collab')}</h1>}
        </div>
        <div className="flex items-center gap-2"><Btn onClick={() => { onRefresh(); if (activeTeam) { void loadSessions(activeTeam.id); void loadBoard(activeTeam.id, activeSessionID); } }}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn><Btn variant="primary" onClick={openCreateModal}><Plus className="h-3.5 w-3.5" /> {t('创建协作团队', 'Create Team')}</Btn></div>
      </header>

      <div className="flex flex-1 flex-col overflow-y-auto px-7 py-5">
        {!activeTeam ? (
          <div>
            <div className="mb-3.5 flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2.5">
                <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称、ID 或工作区', 'Search name, ID, or workspace')} className="w-64" />
                <Tabs value={leaderFilter} onChange={setLeaderFilter} items={[{ id: 'all', label: t('全部', 'All') }, { id: 'smart_agent', label: t('应用协作', 'App Collab') }, { id: 'builtin-react', label: t('默认运行时', 'Default Runtime') }, { id: 'omp', label: 'OMP' }, { id: 'pi', label: 'Pi' }, { id: 'acp', label: 'ACP' }]} />
              </div>
              <span className="text-xs text-slate-400">{filteredTeams.length === 1 ? t('共 {count} 个团队', '{count} team', { count: 1 }) : t('共 {count} 个团队', '{count} teams', { count: filteredTeams.length })}</span>
            </div>
            <DataTable data={filteredTeams} columns={teamColumns} globalFilter={search} emptyText={t('暂无协作团队', 'No collab teams yet')} />
          </div>
        ) : (
          <div className="space-y-5">
            <div className="flex flex-wrap items-center justify-between gap-2.5 text-xs">
              <div className="flex flex-wrap items-center gap-2">
                {/* Per-session switcher: keeps CollabFlowGraph & Message Board focused on the current session */}
                <div ref={sessionMenuRef} className="relative">
                  <button
                    type="button"
                    data-collab-session-picker="true"
                    aria-haspopup="listbox"
                    aria-expanded={sessionMenuOpen}
                    onClick={() => setSessionMenuOpen((v) => !v)}
                    className="inline-flex h-8 max-w-[340px] items-center gap-2 rounded-lg border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 shadow-2xs transition hover:border-slate-300 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-zinc-600"
                  >
                    <span className={`h-2 w-2 shrink-0 rounded-full ${effectiveRunning ? 'animate-pulse bg-amber-500' : activeSessionMeta?.status === 'error' ? 'bg-red-500' : activeSessionMeta?.status === 'completed' || board.length > 0 ? 'bg-emerald-500' : 'bg-blue-500'}`} />
                    <MessageSquare className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                    <span className="truncate">
                      {activeSessionMeta
                        ? (activeSessionMeta.title || (activeSessionMeta.session_id === 'default' ? t('默认历史会话', 'Default History Session') : activeSessionMeta.session_id))
                        : t('新会话', 'New Session')}
                    </span>
                    <span className="shrink-0 rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[10px] text-slate-500 dark:bg-zinc-800 dark:text-zinc-400">
                      {activeSessionMeta
                        ? (activeSessionMeta.round_count > 0 ? t('{n} 轮', '{n}r', { n: activeSessionMeta.round_count }) : activeSessionMeta.session_id.slice(0, 10))
                        : t('待命', 'Ready')}
                    </span>
                    {teamSessions.length > 0 && (
                      <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-blue-50 px-1.5 py-0.5 text-[10px] font-medium text-blue-600 dark:bg-blue-500/15 dark:text-blue-300">
                        <History className="h-2.5 w-2.5" />{teamSessions.length}
                      </span>
                    )}
                    <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                  </button>

                  {sessionMenuOpen && (
                    <div
                      role="listbox"
                      aria-label={t('协作会话列表', 'Collab sessions')}
                      className="absolute left-0 z-40 mt-1.5 w-80 overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xl dark:border-zinc-700 dark:bg-zinc-900"
                    >
                      <div className="border-b border-slate-100 p-2 dark:border-zinc-800">
                        <button
                          type="button"
                          onClick={startNewSession}
                          className="flex w-full items-center justify-between gap-2 rounded-lg bg-blue-50 px-2.5 py-2 text-left text-xs font-medium text-blue-700 transition hover:bg-blue-100 dark:bg-blue-500/15 dark:text-blue-300 dark:hover:bg-blue-500/25"
                        >
                          <span className="inline-flex items-center gap-1.5"><Plus className="h-3.5 w-3.5" /> {t('新建空白会话', 'Start Fresh Session')}</span>
                          <span className="text-[10.5px] opacity-75">{t('不混入历史', 'Clean slate')}</span>
                        </button>
                      </div>
                      <div className="max-h-72 overflow-y-auto p-1.5">
                        {!teamSessions.length ? (
                          <div className="px-3 py-6 text-center text-[11.5px] text-slate-400">{t('暂无历史会话记录', 'No historical sessions yet')}</div>
                        ) : (
                          <>
                            <div className="px-2 py-1 text-[10.5px] font-medium text-slate-400">{t('历史会话（按最近活跃排序）', 'Historical Sessions (Most Recent)')}</div>
                            {teamSessions.map((sess) => {
                              const isSelected = sess.session_id === activeSessionID;
                              const dotCls = sess.status === 'running' ? 'animate-pulse bg-amber-500' : sess.status === 'error' ? 'bg-red-500' : 'bg-emerald-500';
                              const statusText = sess.status === 'running' ? t('执行中', 'Running') : sess.status === 'error' ? t('异常', 'Error') : t('已完成', 'Done');
                              const titleText = sess.title || (sess.session_id === 'default' ? t('默认历史会话', 'Default History Session') : sess.session_id);
                              return (
                                <button
                                  key={sess.session_id}
                                  type="button"
                                  role="option"
                                  aria-selected={isSelected}
                                  onClick={() => selectExistingSession(sess.session_id)}
                                  className={`mt-0.5 flex w-full items-start justify-between gap-2 rounded-lg px-2.5 py-2 text-left transition ${isSelected ? 'bg-blue-50/90 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300' : 'text-slate-700 hover:bg-slate-50 dark:text-zinc-200 dark:hover:bg-zinc-800/70'}`}
                                >
                                  <div className="min-w-0 flex-1">
                                    <div className="flex items-center gap-1.5">
                                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotCls}`} />
                                      <span className="truncate font-medium">{titleText}</span>
                                    </div>
                                    <div className="mt-0.5 flex flex-wrap items-center gap-1.5 font-mono text-[10px] text-slate-400">
                                      <span>{sess.session_id === 'default' ? 'default' : sess.session_id}</span>
                                      <span>·</span>
                                      <span>{statusText}</span>
                                      {sess.round_count > 0 && <><span>·</span><span>{t('{n} 轮', '{n}r', { n: sess.round_count })}</span></>}
                                      <span>·</span>
                                      <span>{formatTime(sess.last_activity_at, lang)}</span>
                                    </div>
                                  </div>
                                  {isSelected && <Check className="mt-0.5 h-3.5 w-3.5 shrink-0 text-blue-600 dark:text-blue-400" />}
                                </button>
                              );
                            })}
                          </>
                        )}
                      </div>
                    </div>
                  )}
                </div>

                {(activeSessionMeta || board.length > 0) && (
                  <Btn size="xs" disabled={running} onClick={startNewSession}>
                    <Plus className="h-3.5 w-3.5" /> {t('新会话', 'New Session')}
                  </Btn>
                )}

                {isSmartTeam(activeTeam) && <><Badge tone="indigo"><Sparkles className="h-3 w-3" /> {t('统筹：{name}', 'Coordinator: {name}', { name: activeTeam.leader_agent_name || activeTeam.leader_agent_id || '' })}</Badge>{(activeTeam.member_agents ?? []).map((m) => <Badge key={m.id}><Bot className="h-3 w-3 text-indigo-500" />{m.name}</Badge>)}</>}
                {activeTeam.workspace_name && <Badge tone="blue">{t('工作区：{ws} ({path})', 'Workspace: {ws} ({path})', { ws: activeTeam.workspace_name, path: activeTeam.workspace_path || '/workspace' })}</Badge>}
                <Badge><ShieldCheck className="h-3.5 w-3.5 text-emerald-600" />{isSmartTeam(activeTeam) ? t('单轮协作委派 ≤ {calls}', 'Max delegations/round ≤ {calls}', { calls: activeTeam.max_calls }) : t('配额：子实例 ≤ {sub} · 委派 ≤ {calls}', 'Quota: Sub-agents ≤ {sub} · Calls ≤ {calls}', { sub: activeTeam.max_subagents, calls: activeTeam.max_calls })}</Badge>
              </div>
              <div className="flex items-center gap-2">
                <Btn size="xs" onClick={() => openEditModal(activeTeam)}><Pencil className="h-3.5 w-3.5" /> {t('编辑', 'Edit')}</Btn>
                <Btn size="xs" onClick={() => onOpenIntegrateTeam(activeTeam)}><Code2 className="h-3.5 w-3.5" /> API</Btn>
                <Btn size="xs" onClick={() => onOpenDebug(activeTeam.leader_task)}><Terminal className="h-3.5 w-3.5" /> {t('调试', 'Debug')}</Btn>
                <Btn variant="danger" size="icon" title={t('删除团队及关联沙箱', 'Delete team and linked sandboxes')} onClick={() => void handleDeleteTeam(activeTeam)}><Trash2 className="h-3.5 w-3.5" /></Btn>
              </div>
            </div>

            <CollabFlowGraph team={activeTeam} sessionKey={activeSessionID} board={board} templates={templates} running={effectiveRunning} elapsedSec={elapsedSec} viewMode={flowTab} onViewModeChange={onFlowTabChange} onOpenDebug={onOpenDebug} onPreviewArtifact={onPreviewArtifact} />

            <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,0.9fr)]">
              <div className="flex min-w-0 flex-col gap-4">
                <div className={`${CLS.card} p-4`}>
                  <div className="mb-2 flex items-center justify-between text-xs"><span className="font-semibold">{t('任务目标', 'Goal')}</span><span className="text-[10.5px] text-slate-400">{t('Ctrl / ⌘ + Enter 快速运行', 'Ctrl / ⌘ + Enter to run')}</span></div>
                  <textarea rows={4} value={goal} onChange={(e) => setGoal(e.target.value)} placeholder={t('输入要交给协作团队拆分执行的目标...', 'Enter a goal for the team to plan and execute...')} className={CLS.textarea}
                    onCompositionStart={() => { imeComposingRef.current = true; }}
                    onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
                    onKeyDown={(e) => {
                      const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !isIME) { e.preventDefault(); void handleRunTeam(); }
                    }}
                  />
                  <div className="mt-3 flex items-center justify-between gap-3">
                    <span className="text-[11px] text-slate-500">{isSmartTeam(activeTeam) ? t('成员应用：{members}', 'Member apps: {members}', { members: (activeTeam.member_agents ?? []).map((m) => m.name).join(t('、', ', ')) || t('统筹自带协作列表', 'Uses coordinator collab list') }) : t('可用运行时：{runtimes}', 'Allowed runtimes: {runtimes}', { runtimes: activeTeam.allowed_templates?.length ? activeTeam.allowed_templates.map((tpl) => runnerDisplayName(tpl, lang)).join(', ') : t('全部', 'All') })}</span>
                    <Btn variant="primary" disabled={running || !goal.trim()} onClick={() => void handleRunTeam()}>{running ? <><Loader2 className="h-3.5 w-3.5 animate-spin" /> {t('运行中 ({sec}s)', 'Running ({sec}s)', { sec: elapsedSec })}</> : <><Play className="h-3.5 w-3.5" /> {t('运行', 'Run')}</>}</Btn>
                  </div>
                </div>
                {lastRun && (
                  <div className={`${CLS.card} space-y-3 p-5`}>
                    <div className="flex items-center justify-between border-b border-slate-100 pb-2.5 dark:border-zinc-800">
                      <div className="flex items-center gap-2"><span className="text-sm font-semibold">{t('执行结果', 'Execution Result')}</span><Badge tone="emerald">{(lastRun.result.duration_ms / 1000).toFixed(1)}s</Badge></div>
                      <span className="font-mono text-[11px] text-slate-400">{lastRun.result.task} ({runnerDisplayName(lastRun.result.runner, lang)})</span>
                    </div>
                    {lastRun.result.steps?.length > 0 && <ExecutionStepsPanel steps={lastRun.result.steps} />}
                    <MarkdownView content={lastRun.result.content} />
                    {(() => {
                      const leaderArts = lastRun.result.artifacts ?? [];
                      const runBoard = lastRun.board ?? board;
                      let roundStart = 0;
                      for (let i = runBoard.length - 1; i >= 0; i--) {
                        if (runBoard[i].kind === 'goal') { roundStart = i; break; }
                      }
                      const seen = new Set<string>();
                      const workerArts = runBoard.slice(roundStart)
                        .filter((m) => m.kind === 'result')
                        .flatMap((m) => m.artifacts ?? [])
                        .filter((a) => Boolean(a?.key) && !seen.has(a.key) && Boolean(seen.add(a.key)));
                      const finalArts = leaderArts.length > 0 ? leaderArts : workerArts;
                      const finalKeys = new Set(finalArts.map((a) => a.key));
                      const intermediateArts = workerArts.filter((a) => !finalKeys.has(a.key));
                      if (!finalArts.length && !intermediateArts.length) return null;
                      return (
                        <div className="space-y-2 border-t border-slate-100 pt-3 dark:border-zinc-800">
                          {finalArts.length > 0 && (
                            <div className="space-y-1.5">
                              <div className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">{t('最终产物', 'Final Deliverables')}</div>
                              <div className="flex flex-wrap gap-2">
                                {finalArts.map((art) => <div key={art.key} className="inline-flex max-w-full min-w-0 items-center gap-2 rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1.5 text-xs dark:border-zinc-700 dark:bg-zinc-950"><span className="truncate font-mono">{art.filename}</span><span className="shrink-0 text-[11px] text-slate-400">{formatBytes(art.size)}</span><button type="button" onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })} className="shrink-0 text-blue-600 hover:underline dark:text-blue-400">{t('预览', 'Preview')}</button></div>)}
                              </div>
                            </div>
                          )}
                          {intermediateArts.length > 0 && (
                            <details className="rounded-lg border border-slate-200/80 bg-slate-50/70 px-3 py-2 text-[11.5px] dark:border-zinc-800 dark:bg-zinc-950/70">
                              <summary className="cursor-pointer font-medium text-slate-500 select-none hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200">
                                {t('中间产物（{count}，来自子 Agent）', 'Intermediate Artifacts ({count}, from sub-agents)', { count: intermediateArts.length })}
                              </summary>
                              <div className="mt-2 flex flex-wrap gap-2">
                                {intermediateArts.map((art) => <div key={art.key} className="inline-flex max-w-full min-w-0 items-center gap-2 rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 text-xs dark:border-zinc-700 dark:bg-zinc-900"><span className="truncate font-mono">{art.filename}</span><span className="shrink-0 text-[11px] text-slate-400">{formatBytes(art.size)}</span><button type="button" onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })} className="shrink-0 text-blue-600 hover:underline dark:text-blue-400">{t('预览', 'Preview')}</button></div>)}
                              </div>
                            </details>
                          )}
                        </div>
                      );
                    })()}
                  </div>
                )}
              </div>

              <div className={`${CLS.card} flex max-h-[540px] min-w-0 flex-col overflow-hidden`}>
                <div className="flex shrink-0 items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 dark:border-zinc-800">
                  <div className="flex items-center gap-2">
                    <h3 className="text-xs font-semibold">{t('消息板', 'Message Board')}</h3>
                    {latestGoalIdx > 0 && (
                      <div className="inline-flex rounded-md border border-slate-200 bg-slate-100 p-0.5 text-[10.5px] dark:border-zinc-800 dark:bg-zinc-950">
                        <button type="button" onClick={() => setBoardScope('latest')} className={`rounded px-1.5 py-0.5 font-medium transition ${boardScope === 'latest' ? 'bg-white text-slate-900 shadow-2xs dark:bg-zinc-800 dark:text-zinc-100' : 'text-slate-500'}`}>{t('本轮', 'Latest')}</button>
                        <button type="button" onClick={() => setBoardScope('all')} className={`rounded px-1.5 py-0.5 font-medium transition ${boardScope === 'all' ? 'bg-white text-slate-900 shadow-2xs dark:bg-zinc-800 dark:text-zinc-100' : 'text-slate-500'}`}>{t('全部', 'All')}</button>
                      </div>
                    )}
                  </div>
                  <Badge mono>{t('{shown} 条', '{shown} msgs', { shown: `${visibleBoard.length}${boardScope === 'latest' && latestGoalIdx > 0 ? ` / ${board.length}` : ''}` })}</Badge>
                </div>
                <div
                  ref={boardScrollRef}
                  onScroll={() => {
                    const el = boardScrollRef.current;
                    if (!el) return;
                    boardStickBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
                  }}
                  className="flex-1 space-y-2.5 overflow-x-hidden overflow-y-auto p-4"
                >
                  {!visibleBoard.length ? <div className="py-12 text-center text-xs text-slate-400">{t('当前会话暂无消息，输入任务目标开始新一轮协作', 'No messages in this session yet — enter a goal to start')}</div> : visibleBoard.map((m) => {
                    const [lbl, cls] = getMsgStyle(m.kind, t);
                    return (
                      <div key={m.id} className={`min-w-0 overflow-hidden rounded-xl border p-3 text-xs ${cls}`}>
                        <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                          <div className="flex min-w-0 flex-wrap items-center gap-1.5 font-medium"><span className="shrink-0 rounded bg-white/80 px-1.5 py-0.5 text-[10.5px] font-semibold dark:bg-zinc-900">{lbl}</span><span className="break-all font-mono text-[11px]">{m.from}</span>{m.to && <><ArrowRight className="h-3 w-3 shrink-0 text-slate-400" /><span className="break-all font-mono text-[11px] text-blue-700 dark:text-blue-400">{m.to}</span></>}{m.template && m.template !== m.to && m.template !== m.from && <Badge>{runnerDisplayName(m.template, lang)}</Badge>}</div>
                          <span className="shrink-0 font-mono text-[10.5px] text-slate-400">{m.duration_ms ? `${(m.duration_ms / 1000).toFixed(1)}s · ` : ''}{formatTime(m.timestamp, lang)}</span>
                        </div>
                        <BoardMessageBody content={m.content} />
                        {m.artifacts?.length ? <div className="mt-2 flex flex-wrap gap-1.5">{m.artifacts.filter((art) => art.filename || art.key).map((art, aIdx) => <div key={art.key || `${art.filename}-${aIdx}`} className="inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-md border border-slate-200 bg-white px-2 py-1 text-[11px] dark:border-zinc-700 dark:bg-zinc-900"><span className="truncate font-mono">{art.filename || art.key}</span>{art.download_path ? <><button type="button" title={t('预览', 'Preview')} onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })} className="shrink-0 text-blue-600"><Eye className="h-3 w-3" /></button><a href={artifactDownloadURL(art.download_path)} download title={t('下载', 'Download')} className="shrink-0 text-slate-500"><Download className="h-3 w-3" /></a></> : null}</div>)}</div> : null}
                      </div>
                    );
                  })}
                </div>
                {/* Quick human board post with BUG-08 IME composition guard */}
                <div className="flex shrink-0 items-center gap-2 border-t border-slate-200 bg-slate-50 p-3 dark:border-zinc-800 dark:bg-zinc-950/60">
                  <input value={noteInput} onChange={(e) => setNoteInput(e.target.value)} placeholder={t('发送消息...', 'Post a message...')} className={`${CLS.input} flex-1`}
                    onCompositionStart={() => { imeComposingRef.current = true; }}
                    onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
                    onKeyDown={(e) => {
                      const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                      if (e.key === 'Enter' && !isIME) { e.preventDefault(); void handlePostNote(); }
                    }}
                  />
                  <Btn disabled={!noteInput.trim()} onClick={() => void handlePostNote()}><MessageSquarePlus className="h-3.5 w-3.5" /> {t('发布', 'Post')}</Btn>
                </div>
              </div>
            </div>
          </div>
        )}
      </div>

      <Modal open={createOpen} title={editingTeam ? t('编辑协作团队', 'Edit Collab Team') : t('创建协作团队', 'Create Collab Team')} onClose={() => { setCreateOpen(false); setEditingTeam(null); }} footer={<><Btn onClick={() => { setCreateOpen(false); setEditingTeam(null); }}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={creating} onClick={() => void handleSaveTeam()}>{creating ? (editingTeam ? t('保存中...', 'Saving...') : t('创建中...', 'Creating...')) : (editingTeam ? t('保存', 'Save') : t('创建', 'Create'))}</Btn></>}>
        <div className="space-y-4 text-xs">
          <div className="grid grid-cols-2 gap-3">
            <Field label={t('团队 ID', 'Team ID')}><input value={f.id} disabled={Boolean(editingTeam)} onChange={(e) => patch({ id: e.target.value })} className={`${CLS.input} font-mono ${editingTeam ? 'cursor-not-allowed bg-slate-100 text-slate-500 dark:bg-zinc-900 dark:text-zinc-500' : ''}`} /></Field>
            <Field label={t('团队名称', 'Team Name')}><input value={f.name} onChange={(e) => patch({ name: e.target.value })} className={CLS.input} /></Field>
          </div>
          <Field label={t('描述（可选）', 'Description (optional)')}><input value={f.desc} onChange={(e) => patch({ desc: e.target.value })} placeholder={t('描述该协作组的职责分工', 'Describe the team responsibilities and roles')} className={CLS.input} /></Field>
          {(!editingTeam || !isSmartTeam(editingTeam)) && (
            <>
              <div className="grid grid-cols-2 gap-3">
                <Field label={t('Leader 运行时', 'Leader Runtime')}>
                  <Select
                    value={f.leaderRunner}
                    disabled={Boolean(editingTeam)}
                    onChange={(leaderRunner) => patch({ leaderRunner })}
                    options={[
                      { value: 'builtin-react', label: t('默认运行时', 'Default Runtime') },
                      { value: 'omp', label: 'OMP' },
                      { value: 'pi', label: 'Pi' },
                      ...templates.filter((tpl) => !tpl.builtin && tpl.id !== 'cli-json' && tpl.id !== 'acp').map((tpl) => {
                        const lt = localizeTemplate(tpl, lang);
                        return { value: tpl.id, label: `${lt.name.split(' (')[0]} (${tpl.base_runner || tpl.id})`, searchText: `${lt.name} ${tpl.id}` };
                      }),
                    ]}
                  />
                </Field>
                <Field label={t('出网网关', 'Egress Gateway')}><GatewaySelect value={f.gatewayName} onChange={(gatewayName) => patch({ gatewayName })} gateways={gateways} fallback={defaultGateway} /></Field>
              </div>
              {models.length > 0 && (
                <Field label={t('模型配置', 'Model Config')}>
                  <Select
                    value={f.modelConfigID}
                    onChange={(modelConfigID) => {
                      const mc = models.find((m) => m.id === modelConfigID);
                      patch({ modelConfigID, ...(mc?.gateway_name ? { gatewayName: mc.gateway_name } : {}) });
                    }}
                    options={models.map((m) => ({
                      value: m.id,
                      label: `${m.name} [${m.api_protocol}] · ${m.model_id}${m.is_default ? t(' (默认)', ' (Default)') : ''}`,
                      searchText: `${m.name} ${m.model_id} ${m.api_protocol}`,
                    }))}
                  />
                </Field>
              )}
              <div className="grid grid-cols-2 gap-3">
                <Field label={t('工作区', 'Workspace')}>
                  <Select
                    value={f.wsName}
                    onChange={(wsName) => patch({ wsName })}
                    options={[
                      { value: '', label: t('默认工作区', 'Default Workspace') },
                      ...workspaces.map((w) => ({
                        value: w.metadata.name,
                        label: `${w.metadata.name} (${(w.status?.phase || 'Ready').replace('WORKSPACE_PHASE_', '')})`,
                        searchText: w.metadata.name,
                      })),
                    ]}
                  />
                </Field>
                <Field label={t('挂载路径', 'Mount Path')}><input value={f.wsPath} onChange={(e) => patch({ wsPath: e.target.value })} placeholder="/workspace" className={`${CLS.input} font-mono`} /></Field>
              </div>
              <Field label={t('允许调用的运行时（留空为全部）', 'Allowed Runtimes (empty for all)')}>
                <div className="flex flex-wrap gap-2">{templates.filter((tpl) => tpl.id !== 'cli-json' && tpl.id !== 'acp').map((tpl) => {
                  const lt = localizeTemplate(tpl, lang);
                  return <ToggleChip key={tpl.id} active={f.allowedTpls.includes(tpl.id)} label={`${f.allowedTpls.includes(tpl.id) ? '✓ ' : '+ '}${lt.name.split(' (')[0]}`} onClick={() => patch((p) => ({ allowedTpls: toggleItem(p.allowedTpls, tpl.id) }))} />;
                })}</div>
              </Field>
            </>
          )}
          <div className={`${CLS.subcard} grid grid-cols-2 gap-3 p-3`}>
            <Field label={t('最大子实例数', 'Max Sub-Agents')}>
              <input
                type="number"
                min={1}
                max={20}
                value={f.maxSub}
                placeholder="4"
                onChange={(e) => patch({ maxSub: e.target.value })}
                onBlur={() => {
                  const n = Number.parseInt(f.maxSub.trim(), 10);
                  if (Number.isFinite(n)) patch({ maxSub: String(Math.min(20, Math.max(1, n))) });
                }}
                className={`${CLS.input} font-mono`}
              />
            </Field>
            <Field label={t('单轮最大委派数', 'Max Delegations / Round')}>
              <input
                type="number"
                min={1}
                max={50}
                value={f.maxCalls}
                placeholder="16"
                onChange={(e) => patch({ maxCalls: e.target.value })}
                onBlur={() => {
                  const n = Number.parseInt(f.maxCalls.trim(), 10);
                  if (Number.isFinite(n)) patch({ maxCalls: String(Math.min(50, Math.max(1, n))) });
                }}
                className={`${CLS.input} font-mono`}
              />
            </Field>
          </div>
        </div>
      </Modal>
    </div>
  );
}
