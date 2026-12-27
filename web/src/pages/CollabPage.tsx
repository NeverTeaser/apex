import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  ArrowLeft, ArrowRight, Check, ChevronDown, Code2, Download, ExternalLink, Eye,
  History, LayoutGrid, Loader2, MessageSquare, MessageSquarePlus, Network, Pencil,
  Plus, RefreshCw, Send, ShieldAlert, Sparkles, Trash2, Users,
} from 'lucide-react';
import { CollabFlowGraph } from '../components/CollabFlowGraph';
import { SwarmChatMessage } from '../components/SwarmChatMessage';
import { memberDotClass, SwarmStatusStrip } from '../components/SwarmStatusStrip';
import { SwarmWorkspace, type SwarmTab } from '../components/SwarmWorkspace';
import { TeamRosterEditor, validateExpertCallsign } from '../components/TeamRosterEditor';
import { TraceDrawer } from '../components/TraceDrawer';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { MarkdownView } from '../components/MarkdownView';
import { ActionMenu, AdvancedSection, Badge, Btn, CLS, EmptyState, Field, GatewaySelect, Modal, PageHeader, SearchInput, Select, Tabs, ToggleChip, toggleItem, type ActionMenuItem } from '../components/ui';
import { artifactDownloadURL, hubAPI } from '../lib/api';
import { formatTime, runnerDisplayName } from '../lib/format';
import { localizeTemplate, useI18n, type TranslateFn } from '../lib/i18n';
import type { AXGateway, AXWorkspace, AgentTeam, AgentTemplate, MCPServerItem, ModelConfig, SkillItem, SwarmSnapshot, TeamBoardMessage, TeamExpert, TeamSessionSummary, TranscriptMessage } from '../types/api';

function makeCollabSessionID(): string {
  const rand = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID().replace(/-/g, '').slice(0, 8)
    : Math.random().toString(36).slice(2, 10);
  return `sess-${rand}`;
}

function getMsgStyle(kind: string, t: TranslateFn): [string, string] {
  switch (kind) {
    case 'delegate': return [t('派单', 'Delegate'), 'border-zinc-200 bg-zinc-50/80 dark:border-zinc-800 dark:bg-zinc-900/60'];
    case 'result': return [t('回传', 'Result'), 'border-emerald-200/80 bg-emerald-50/40 dark:border-emerald-500/25 dark:bg-emerald-500/8'];
    case 'error': return [t('异常', 'Error'), 'border-red-200/80 bg-red-50/50 dark:border-red-500/25 dark:bg-red-500/8'];
    case 'goal': return [t('目标', 'Goal'), 'border-zinc-300 bg-zinc-100/70 dark:border-zinc-700 dark:bg-zinc-900'];
    case 'summary': return [t('汇总', 'Summary'), 'border-zinc-200 bg-zinc-50/70 dark:border-zinc-800 dark:bg-zinc-950'];
    default: return [t('备注', 'Note'), 'border-zinc-200 bg-zinc-50/70 dark:border-zinc-800 dark:bg-zinc-950'];
  }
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
          className="mt-1 inline-flex items-center gap-1 text-[11px] font-medium text-zinc-600 hover:text-zinc-950 hover:underline dark:text-zinc-400 dark:hover:text-zinc-100"
        >
          {expanded ? t('收起', 'Collapse') : t('展开全文', 'Show more')}
        </button>
      )}
    </div>
  );
}

const EXPLICIT_MENTION_RE = /(?:^|\s)@(?:[a-z0-9][a-z0-9_-]*|all|#[a-z0-9][a-z0-9_-]*)/i;

export function CollabPage({
  teams, templates, models, gateways, workspaces, defaultGateway = 'platform-ai-gw',
  selectedTeamID, onSelectTeamID, selectedSessionID, onSelectSessionID, flowTab, onFlowTabChange,
  onRefresh, onOpenDebug, onOpenIntegrateTeam, onPreviewArtifact, onNotify,
}: {
  teams: AgentTeam[]; templates: AgentTemplate[]; models: ModelConfig[]; gateways: AXGateway[];
  workspaces: AXWorkspace[]; defaultGateway?: string;
  selectedTeamID?: string; onSelectTeamID?: (id: string) => void;
  selectedSessionID?: string; onSelectSessionID?: (sid: string) => void;
  flowTab?: 'topology' | 'timeline'; onFlowTabChange?: (tab: 'topology' | 'timeline') => void;
  isAdmin?: boolean; onRefresh: () => void;
  onOpenDebug: (taskName: string, sessionID?: string) => void; onOpenIntegrateTeam: (team: AgentTeam) => void;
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

  // Legacy board + Swarm state
  const [board, setBoard] = useState<TeamBoardMessage[]>([]);
  const [goal, setGoal] = useState('');
  const [running, setRunning] = useState(false);
  const [swarmSnap, setSwarmSnap] = useState<SwarmSnapshot | null>(null);
  const swarmEtagRef = useRef('');
  const swarmLoadSeqRef = useRef(0);
  const [swarmPanelOpen, setSwarmPanelOpen] = useState(false);
  const [swarmTab, setSwarmTab] = useState<SwarmTab>('overview');
  const [viewedMemberName, setViewedMemberName] = useState('coordinator');
  const [decidingApproval, setDecidingApproval] = useState('');

  // Live chat messages for the selected Swarm member
  const [chatMessages, setChatMessages] = useState<TranscriptMessage[]>([]);
  const [activeChatRun, setActiveChatRun] = useState<{ id: string; prompt: string; turn: TranscriptMessage } | null>(null);
  const [inspectTraceRunID, setInspectTraceRunID] = useState<string | null>(null);
  const [chatLoading, setChatLoading] = useState(false);
  const chatLoadSeqRef = useRef(0);
  const chatScrollRef = useRef<HTMLDivElement | null>(null);
  const chatStickBottomRef = useRef(true);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);

  // Legacy session fallback state (preserved for pre-Swarm historical sessions)
  const [elapsedSec, setElapsedSec] = useState(0);
  const [noteInput, setNoteInput] = useState('');
  const [boardScope, setBoardScope] = useState<'latest' | 'all'>('latest');
  const boardScrollRef = useRef<HTMLDivElement | null>(null);
  const boardStickBottomRef = useRef(true);
  const imeComposingRef = useRef(false), imeEndedAtRef = useRef(0);

  // Create / Edit Team modal
  const [createOpen, setCreateOpen] = useState(false), [editingTeam, setEditingTeam] = useState<AgentTeam | null>(null), [creating, setCreating] = useState(false), [teamAdv, setTeamAdv] = useState(false);
  const [pendingTeam, setPendingTeam] = useState<AgentTeam | null>(null);
  const [skills, setSkills] = useState<SkillItem[]>([]), [mcpServers, setMCPServers] = useState<MCPServerItem[]>([]);
  const [f, setF] = useState({ id: '', name: '', desc: '', leaderRunner: 'builtin-react', modelConfigID: '', gatewayName: defaultGateway, wsName: '', wsPath: '/workspace', allowedTpls: [] as string[], roster: [] as TeamExpert[], maxSub: '4', maxCalls: '16' });
  const patch = (p: Partial<typeof f> | ((prev: typeof f) => Partial<typeof f>)) => setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) }));

  useEffect(() => {
    if (!createOpen) return;
    let alive = true;
    void Promise.all([
      hubAPI.listSkills().then((r) => r.skills ?? []).catch(() => [] as SkillItem[]),
      hubAPI.listMCPServers().then((r) => r.mcp_servers ?? []).catch(() => [] as MCPServerItem[]),
    ]).then(([sks, mcps]) => {
      if (!alive) return;
      setSkills(sks);
      setMCPServers(mcps);
    });
    return () => { alive = false; };
  }, [createOpen]);

  const activeTeam = selectedID ? (teams.find((tm) => tm.id === selectedID) || (pendingTeam?.id === selectedID ? pendingTeam : null)) : null;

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

  const filteredTeams = useMemo(() => leaderFilter === 'all' ? teams : teams.filter((tm) => tm.leader_runner === leaderFilter), [teams, leaderFilter]);

  const loadBoard = useCallback(async (id: string, sid?: string) => {
    if (!id) { setBoard([]); return; }
    const targetSID = sid ?? activeSessionIDRef.current;
    if (!targetSID) { setBoard([]); return; }
    try { setBoard((await hubAPI.getTeamBoard(id, 80, targetSID)).messages ?? []); } catch { /* ignore */ }
  }, []);

  const loadSwarm = useCallback(async (id: string, sid?: string, force = false) => {
    const seq = ++swarmLoadSeqRef.current;
    if (!id) { setSwarmSnap(null); swarmEtagRef.current = ''; return null; }
    const targetSID = sid ?? activeSessionIDRef.current;
    if (!targetSID) { setSwarmSnap(null); swarmEtagRef.current = ''; return null; }
    try {
      const res = await hubAPI.getSwarm({
        team_id: id,
        session_id: targetSID,
        ...(force || !swarmEtagRef.current ? {} : { etag: swarmEtagRef.current }),
      });
      if (seq !== swarmLoadSeqRef.current || targetSID !== activeSessionIDRef.current) return null;
      if (res.unchanged) return null;
      if (res.swarm) {
        swarmEtagRef.current = res.etag || '';
        setSwarmSnap(res);
        return res;
      }
      swarmEtagRef.current = '';
      setSwarmSnap(null);
      return null;
    } catch {
      return null;
    }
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

  const loadMemberChat = useCallback(async (taskName: string, sessionID: string, showSpinner = false) => {
    if (!taskName || !sessionID) return;
    const seq = ++chatLoadSeqRef.current;
    if (showSpinner) setChatLoading(true);
    try {
      const res = await hubAPI.getMessages(taskName, sessionID);
      if (seq !== chatLoadSeqRef.current) return;
      setChatMessages(res.messages ?? []);
      setActiveChatRun(res.active_run?.turn ? { id: res.active_run.id, prompt: res.active_run.prompt || '', turn: res.active_run.turn } : null);
    } catch {
      /* ignore transient poll error */
    } finally {
      if (showSpinner && seq === chatLoadSeqRef.current) setChatLoading(false);
    }
  }, []);

  // Enter team: attach to explicit URL session or live running session; otherwise open fresh New Session.
  useEffect(() => {
    let cancelled = false;
    setSessionMenuOpen(false);
    setSwarmPanelOpen(false);
    setViewedMemberName('coordinator');
    chatLoadSeqRef.current += 1;
    setChatMessages([]);
    setActiveChatRun(null);
    boardStickBottomRef.current = true;
    chatStickBottomRef.current = true;
    if (!activeTeam) {
      setTeamSessions([]);
      setBoard([]);
      setSwarmSnap(null);
      swarmEtagRef.current = '';
      return;
    }
    void (async () => {
      const list = await loadSessions(activeTeam.id);
      if (cancelled) return;
      const preset = activeSessionIDRef.current.trim();
      if (preset) {
        swarmEtagRef.current = '';
        await Promise.all([loadSwarm(activeTeam.id, preset, true), loadBoard(activeTeam.id, preset)]);
        return;
      }
      const liveRunning = list.find((s) => s.status === 'running');
      if (liveRunning) {
        setActiveSessionID(liveRunning.session_id);
        swarmEtagRef.current = '';
        await Promise.all([loadSwarm(activeTeam.id, liveRunning.session_id, true), loadBoard(activeTeam.id, liveRunning.session_id)]);
        return;
      }
      const freshSID = makeCollabSessionID();
      setActiveSessionID(freshSID);
      setBoard([]);
      setSwarmSnap(null);
      swarmEtagRef.current = '';
    })();
    return () => { cancelled = true; };
  }, [activeTeam?.id, loadBoard, loadSessions, loadSwarm, setActiveSessionID]);

  // Reload session-scoped Swarm & board on session switch within same team.
  useEffect(() => {
    if (!activeTeam || !activeSessionID) return;
    boardStickBottomRef.current = true;
    chatStickBottomRef.current = true;
    setViewedMemberName('coordinator');
    setSwarmPanelOpen(false);
    chatLoadSeqRef.current += 1;
    setChatMessages([]);
    setActiveChatRun(null);
    swarmEtagRef.current = '';
    void Promise.all([loadSwarm(activeTeam.id, activeSessionID, true), loadBoard(activeTeam.id, activeSessionID)]);
  }, [activeTeam?.id, activeSessionID, loadBoard, loadSwarm]);

  const activeSessionMeta = useMemo(
    () => teamSessions.find((s) => s.session_id === activeSessionID) || null,
    [teamSessions, activeSessionID],
  );

  const startNewSession = useCallback(() => {
    const freshSID = makeCollabSessionID();
    setActiveSessionID(freshSID);
    setBoard([]);
    setSwarmSnap(null);
    swarmEtagRef.current = '';
    setViewedMemberName('coordinator');
    setSwarmPanelOpen(false);
    chatLoadSeqRef.current += 1;
    setChatMessages([]);
    setActiveChatRun(null);
    setSessionMenuOpen(false);
  }, [setActiveSessionID]);

  const selectExistingSession = useCallback((sid: string) => {
    setActiveSessionID(sid);
    setSwarmSnap(null);
    swarmEtagRef.current = '';
    setViewedMemberName('coordinator');
    setSwarmPanelOpen(false);
    chatLoadSeqRef.current += 1;
    setChatMessages([]);
    setActiveChatRun(null);
    setSessionMenuOpen(false);
  }, [setActiveSessionID]);

  // Legacy running inference (preserved for non-Swarm historical sessions).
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
      const leaderNames = new Set([activeTeam.leader_task].filter(Boolean));
      for (let i = latestGoalIdx + 1; i < board.length; i += 1) {
        const m = board[i];
        if (m.kind === 'summary') return null;
        if (m.kind === 'error' && (!m.from || leaderNames.has(m.from))) return null;
      }
      return goalTs;
    }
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

  const swarm = swarmSnap?.swarm ?? null;
  const swarmMembers = swarmSnap?.members ?? [];
  const liveSwarmMembers = useMemo(
    () => swarmMembers.filter((m) => m.state !== 'killed'),
    [swarmMembers],
  );
  const viewedMember = useMemo(() => {
    if (!swarmMembers.length) return null;
    return swarmMembers.find((m) => m.name === viewedMemberName)
      || swarmMembers.find((m) => m.role === 'coordinator')
      || swarmMembers[0]
      || null;
  }, [swarmMembers, viewedMemberName]);

  const viewedTaskName = viewedMember?.task_name || '';
  const viewedSessionID = viewedMember?.session_id || '';
  const viewedMemberState = String(viewedMember?.state || '');
  const swarmPostCount = swarmSnap?.posts?.length ?? 0;

  const activeTeamID = activeTeam?.id || '';
  const hasSwarm = Boolean(swarm);
  const hasActiveChatRun = Boolean(activeChatRun);
  const swarmActive = Boolean(swarm && !swarm.done);
  const effectiveRunning = running || swarmActive || inferredRunningSince !== null;

  // Load viewed member's transcript whenever target member changes.
  useEffect(() => {
    chatLoadSeqRef.current += 1;
    setChatMessages([]);
    setActiveChatRun(null);
    chatStickBottomRef.current = true;
    if (!viewedTaskName || !viewedSessionID) return;
    void loadMemberChat(viewedTaskName, viewedSessionID, true);
  }, [viewedTaskName, viewedSessionID, loadMemberChat]);

  // Refresh chat transcript promptly whenever board advances or member state changes.
  useEffect(() => {
    if (!viewedTaskName || !viewedSessionID) return;
    void loadMemberChat(viewedTaskName, viewedSessionID, false);
  }, [viewedTaskName, viewedSessionID, swarmPostCount, viewedMemberState, loadMemberChat]);

  // Immediately refresh Swarm snapshot when opening the Swarm panel or switching tabs.
  useEffect(() => {
    if (!activeTeamID || !activeSessionID || !swarmPanelOpen) return;
    void loadSwarm(activeTeamID, activeSessionID, true);
  }, [activeTeamID, activeSessionID, swarmPanelOpen, swarmTab, loadSwarm]);

  // Poll Swarm snapshot using stable primitive deps so intervals are never reset on every poll.
  useEffect(() => {
    if (!activeTeamID || !activeSessionID) return;
    if (!hasSwarm && !effectiveRunning) return;
    const pollMs = swarmActive || effectiveRunning || swarmPanelOpen ? 1500 : 6000;
    const tick = () => {
      if (document.hidden) return;
      void loadSwarm(activeTeamID, activeSessionIDRef.current);
      if (!hasSwarm) void loadBoard(activeTeamID, activeSessionIDRef.current);
    };
    const timer = window.setInterval(tick, pollMs);
    const onVis = () => { if (!document.hidden) void loadSwarm(activeTeamID, activeSessionIDRef.current, true); };
    document.addEventListener('visibilitychange', onVis);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVis);
    };
  }, [activeTeamID, activeSessionID, hasSwarm, swarmActive, effectiveRunning, swarmPanelOpen, loadBoard, loadSwarm]);

  // Poll viewed member's live chat stream while active.
  useEffect(() => {
    if (!viewedTaskName || !viewedSessionID) return;
    const busy = swarmActive || viewedMemberState === 'working' || viewedMemberState === 'starting' || hasActiveChatRun;
    if (!busy) return;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      void loadMemberChat(viewedTaskName, viewedSessionID, false);
    }, 1500);
    return () => window.clearInterval(timer);
  }, [viewedTaskName, viewedSessionID, swarmActive, viewedMemberState, hasActiveChatRun, loadMemberChat]);

  useEffect(() => {
    if (!effectiveRunning || !activeTeam) return;
    if (!running && inferredRunningSince !== null) {
      setElapsedSec(Math.max(0, Math.floor((Date.now() - inferredRunningSince) / 1000)));
    }
    const timer = window.setInterval(() => {
      if (running) setElapsedSec((s) => s + 1);
      else if (inferredRunningSince !== null) setElapsedSec(Math.max(0, Math.floor((Date.now() - inferredRunningSince) / 1000)));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [effectiveRunning, running, inferredRunningSince, activeTeam]);

  // Auto-scroll chat stream when pinned to bottom.
  const activeRunContentLen = activeChatRun?.turn.content?.length ?? 0;
  const activeRunStepCount = activeChatRun?.turn.steps?.length ?? 0;
  useEffect(() => {
    const el = chatScrollRef.current;
    if (!el || !chatStickBottomRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [chatMessages.length, activeChatRun?.id, activeRunContentLen, activeRunStepCount, viewedMemberName]);

  const visibleBoard = useMemo(() => (boardScope === 'latest' && latestGoalIdx >= 0 ? board.slice(latestGoalIdx) : board), [board, boardScope, latestGoalIdx]);
  useEffect(() => {
    const el = boardScrollRef.current;
    if (!el || !boardStickBottomRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [visibleBoard.length, activeTeam?.id, boardScope]);

  const handleCopyText = useCallback((text: string) => {
    void navigator.clipboard?.writeText(text).then(
      () => onNotify(t('已复制到剪贴板', 'Copied to clipboard'), 'ok'),
      () => onNotify(t('复制失败', 'Failed to copy'), 'err'),
    );
  }, [onNotify, t]);

  const handleSelectMemberChat = useCallback((memberName: string) => {
    setViewedMemberName(memberName);
    setSwarmPanelOpen(false);
  }, []);

  const handleOpenPanel = useCallback((tab?: SwarmTab) => {
    if (tab) setSwarmTab(tab);
    setSwarmPanelOpen(true);
  }, []);

  const handlePrefillMention = useCallback((mention: string) => {
    const prefix = mention.startsWith('@') ? mention : `@${mention}`;
    setGoal((prev) => {
      const trimmed = prev.trimStart();
      if (trimmed.toLowerCase().startsWith(`${prefix.toLowerCase()} `)) return prev;
      return `${prefix} ${trimmed}`;
    });
    window.setTimeout(() => composerRef.current?.focus(), 0);
  }, []);

  const handleDecideApproval = useCallback(async (approvalID: string, approved: boolean) => {
    if (!activeTeam) return;
    setDecidingApproval(approvalID);
    try {
      await hubAPI.decideApproval(approvalID, approved);
      onNotify(approved ? t('已批准工具执行', 'Tool execution approved') : t('已拒绝工具执行', 'Tool execution rejected'), 'ok');
      await loadSwarm(activeTeam.id, activeSessionIDRef.current, true);
    } catch (err) {
      onNotify(t('审批失败: {err}', 'Approval failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setDecidingApproval('');
    }
  }, [activeTeam, loadSwarm, onNotify, t]);

  const openCreateModal = () => {
    const suf = Math.floor((Date.now() / 1000) % 10000), defMC = models.find((m) => m.is_default) || models[0];
    const gw = defMC?.gateway_name || (gateways.some((g) => g.metadata.name === defaultGateway) ? defaultGateway : gateways[0]?.metadata.name || defaultGateway);
    setEditingTeam(null);
    setTeamAdv(false);
    setF({ id: `team-${suf}`, name: t('Agent 团队-{suf}', 'Agent Team-{suf}', { suf }), desc: '', leaderRunner: 'builtin-react', modelConfigID: defMC?.id || '', gatewayName: gw, wsName: '', wsPath: '/workspace', allowedTpls: [], roster: [], maxSub: '4', maxCalls: '16' });
    setCreateOpen(true);
  };

  const openEditModal = useCallback((tm: AgentTeam) => {
    setEditingTeam(tm);
    setTeamAdv(false);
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
      roster: (tm.roster ?? []).map((e) => ({
        ...e,
        skill_ids: [...(e.skill_ids ?? [])],
        mcp_bindings: (e.mcp_bindings ?? []).map((b) => ({ ...b, allowed_tools: [...(b.allowed_tools ?? [])] })),
      })),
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
    const seenRoster = new Set<string>();
    for (const item of f.roster) {
      const nm = (item.name || '').trim().toLowerCase();
      const bad = validateExpertCallsign(nm, t);
      if (bad) return onNotify(t('预置专家 @{name}：{err}', 'Preset expert @{name}: {err}', { name: nm || 'unnamed', err: bad }), 'err');
      if (seenRoster.has(nm)) return onNotify(t('预置专家角色标识 @{name} 重复', 'Duplicate preset expert callsign @{name}', { name: nm }), 'err');
      seenRoster.add(nm);
    }
    if (editingTeam) {
      if (!f.name.trim()) return onNotify(t('请输入团队名称', 'Please enter a team name'), 'err');
      setCreating(true);
      try {
        const updated = await hubAPI.updateTeam(editingTeam.id, {
          name: f.name.trim(),
          description: f.desc.trim(),
          max_subagents: maxSubagents,
          max_calls: maxCalls,
          gateway_name: f.gatewayName,
          workspace_name: f.wsName.trim(),
          workspace_path: f.wsPath.trim() || '/workspace',
          model_config_id: f.modelConfigID,
          allowed_templates: f.allowedTpls,
          roster: f.roster,
        });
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
      const created = await hubAPI.createTeam({ id: f.id.trim(), name: f.name.trim() || f.id.trim(), description: f.desc.trim(), gateway_name: f.gatewayName, workspace_name: f.wsName.trim(), workspace_path: f.wsPath.trim() || '/workspace', leader_runner: f.leaderRunner, model_config_id: f.modelConfigID, allowed_templates: f.allowedTpls, roster: f.roster, max_subagents: maxSubagents, max_calls: maxCalls });
      onNotify(t('团队 {name} 已创建', 'Team {name} created', { name: created.name }), 'ok');
      setPendingTeam(created);
      setCreateOpen(false);
      setActiveSessionID('');
      setSelectedID(created.id);
      onRefresh();
    } catch (err) { onNotify(t('创建团队失败: {err}', 'Failed to create team: {err}', { err: (err as Error).message }), 'err'); } finally { setCreating(false); }
  };

  const handleDeleteTeam = useCallback(async (tm: AgentTeam) => {
    if (!(await confirm({ title: t('删除 Agent 团队', 'Delete Agent Team'), target: `${tm.name} · ${tm.id}`, confirmText: t('确认删除', 'Delete'), description: t('将销毁 Leader 及关联子 Agent，已有产物保留。', 'Destroys the Leader and linked sub-agents; existing artifacts are preserved.') }))) return;
    try { await hubAPI.deleteTeam(tm.id); onNotify(t('已删除团队 {name}', 'Deleted team {name}', { name: tm.name }), 'ok'); if (selectedID === tm.id) setSelectedID(''); onRefresh(); }
    catch (err) { onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [confirm, onNotify, onRefresh, selectedID, setSelectedID, t]);

  const handleSendChat = async () => {
    const text = goal.trim();
    if (!activeTeam || !text || running) return;
    const sid = activeSessionID || makeCollabSessionID();
    if (!activeSessionID) setActiveSessionID(sid);
    setRunning(true);
    setElapsedSec(0);
    chatStickBottomRef.current = true;
    try {
      if (swarm) {
        const target = viewedMember?.name || 'coordinator';
        const routed = EXPLICIT_MENTION_RE.test(text) ? text : `@${target} ${text}`;
        await hubAPI.postSwarm({ swarm_id: swarm.id, text: routed });
        setGoal('');
        await loadSwarm(activeTeam.id, sid, true);
        if (viewedTaskName && viewedSessionID) {
          void loadMemberChat(viewedTaskName, viewedSessionID, false);
        }
        void loadSessions(activeTeam.id);
      } else {
        const started = await hubAPI.startSwarm(activeTeam.id, text, sid);
        setGoal('');
        setViewedMemberName('coordinator');
        if (started.snapshot?.swarm) {
          swarmEtagRef.current = started.snapshot.etag || '';
          setSwarmSnap(started.snapshot);
        } else {
          await loadSwarm(activeTeam.id, sid, true);
        }
        void loadSessions(activeTeam.id);
        onRefresh();
      }
    } catch (err) {
      onNotify(t('发送失败: {err}', 'Failed to send: {err}', { err: (err as Error).message }), 'err');
      void loadBoard(activeTeam.id, sid);
      void loadSessions(activeTeam.id);
    } finally {
      setRunning(false);
    }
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
    } catch (err) {
      onNotify(t('发布失败: {err}', 'Failed to post: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const isLeaderReady = (tm: AgentTeam) => Boolean(tm.leader_online || tm.leader_runner === 'builtin-react');

  const teamColumns = useMemo<ColumnDef<AgentTeam, unknown>[]>(() => [
    {
      id: 'id', header: 'ID', meta: { className: 'w-[14%]' }, accessorFn: (r) => `${r.id} ${r.name} ${r.leader_task} ${r.workspace_name || ''}`,
      cell: ({ row: { original: tm } }) => (
        <button type="button" title={tm.id} onClick={() => { setActiveSessionID(''); setSelectedID(tm.id); }} className="block w-full min-w-0 truncate rounded text-left font-mono text-xs font-medium text-zinc-900 hover:underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:text-zinc-100 dark:focus-visible:ring-zinc-100/25">
          {tm.id}
        </button>
      ),
    },
    {
      id: 'name', header: t('Agent 团队', 'Agent Team'), accessorFn: (r) => r.name,
      cell: ({ row: { original: tm } }) => (
        <button type="button" title={tm.name} onClick={() => { setActiveSessionID(''); setSelectedID(tm.id); }} className="flex w-full min-w-0 items-center gap-2 text-left font-medium text-zinc-900 hover:underline underline-offset-2 dark:text-zinc-100">
          <span className="truncate">{tm.name}</span>
          {(tm.roster?.length ?? 0) > 0 && (
            <Badge tone="slate">{t('{n} 位专家', '{n} experts', { n: tm.roster?.length ?? 0 })}</Badge>
          )}
        </button>
      ),
    },
    {
      id: 'status', header: t('状态', 'Status'), meta: { className: 'w-[9%]', align: 'center' }, accessorFn: (r) => (isLeaderReady(r) ? t('就绪', 'Ready') : t('休眠', 'Suspended')),
      cell: ({ row: { original: tm } }) => {
        const ready = isLeaderReady(tm);
        return (
          <span className="inline-flex items-center justify-center gap-1.5 text-xs font-medium text-zinc-700 dark:text-zinc-200">
            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${ready ? 'bg-emerald-500' : 'bg-zinc-400 dark:bg-zinc-500'}`} />
            <span>{tm.leader_online ? t('在线', 'Online') : ready ? t('就绪', 'Ready') : t('休眠', 'Suspended')}</span>
          </span>
        );
      },
    },
    {
      id: 'leader_runner', header: t('运行时', 'Runtime'), meta: { className: 'w-[11%]', align: 'center' }, accessorFn: (r) => r.leader_runner,
      cell: ({ row: { original: tm } }) => <Badge tone="slate">{runnerDisplayName(tm.leader_runner, lang)}</Badge>,
    },
    {
      id: 'workspace', header: t('工作环境', 'Environment'), meta: { className: 'w-[15%]' }, accessorFn: (r) => r.workspace_name || t('默认工作环境', 'Default Environment'),
      cell: ({ row: { original: tm } }) => (
        <span className="block w-full truncate text-xs text-zinc-600 dark:text-zinc-300" title={tm.workspace_name || t('默认工作环境', 'Default Environment')}>
          {tm.workspace_name || t('默认工作环境', 'Default Environment')}
        </span>
      ),
    },
    {
      id: 'stats', header: t('消息数', 'Messages'), meta: { className: 'w-[9%]', align: 'center' }, accessorFn: (r) => r.board_count ?? 0,
      cell: ({ row: { original: tm } }) => <span className="whitespace-nowrap font-mono text-xs tabular-nums text-zinc-600 dark:text-zinc-300">{tm.board_count ?? 0}</span>,
    },
    { id: 'created_at', header: t('创建时间', 'Created'), meta: { className: 'w-[12%]', align: 'center' }, accessorFn: (r) => r.created_at, cell: ({ row }) => <span className="whitespace-nowrap text-xs text-zinc-500 dark:text-zinc-400">{formatTime(row.original.created_at, lang)}</span> },
    {
      id: 'actions', header: t('操作', 'Actions'), meta: { className: 'w-[164px]' }, enableSorting: false,
      cell: ({ row: { original: tm } }) => {
        const menuItems: ActionMenuItem[] = [
          {
            id: 'chat',
            label: t('在会话页打开 Leader', 'Open Leader in Sessions'),
            icon: <ExternalLink className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />,
            onSelect: () => onOpenDebug(tm.leader_task),
          },
          {
            id: 'api',
            label: t('API 接入代码', 'API Integration'),
            icon: <Code2 className="h-3.5 w-3.5" />,
            onSelect: () => onOpenIntegrateTeam(tm),
          },
          {
            id: 'edit',
            label: t('编辑团队', 'Edit Team'),
            icon: <Pencil className="h-3.5 w-3.5" />,
            onSelect: () => openEditModal(tm),
          },
          {
            id: 'delete',
            label: t('删除团队', 'Delete Team'),
            icon: <Trash2 className="h-3.5 w-3.5" />,
            danger: true,
            onSelect: () => { void handleDeleteTeam(tm); },
          },
        ];
        return (
          <div className="flex flex-nowrap items-center gap-1.5 whitespace-nowrap">
            <Btn size="xs" onClick={() => { setActiveSessionID(''); setSelectedID(tm.id); }}><MessageSquare className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('进入对话', 'Open')}</Btn>
            <ActionMenu items={menuItems} size="xs" label={t('{name} 更多操作', 'More actions for {name}', { name: tm.name })} />
          </div>
        );
      },
    },
  ], [handleDeleteTeam, lang, onOpenDebug, onOpenIntegrateTeam, openEditModal, setActiveSessionID, setSelectedID, t]);

  const starterPrompts = useMemo(() => [
    t('拆分前端与后端并行实现一个需求，最后统一联调汇总', 'Split frontend and backend work in parallel and integrate at the end'),
    t('并行调研 3 个技术方案的优缺点，汇总成选型对比报告', 'Research 3 technical options in parallel and summarize a comparison report'),
    t('审查当前工作区的代码质量与潜在 Bug，并给出修复清单', 'Review code quality and bugs in the workspace and list fixes'),
  ], [t]);

  // Fallback preview post while member transcript hasn't recorded turn #1 yet
  const pendingSeedPosts = useMemo(() => {
    if (!swarm || !viewedMember || chatMessages.length > 0 || activeChatRun) return [];
    const posts = swarmSnap?.posts ?? [];
    if (viewedMember.role === 'coordinator') {
      return posts.filter((p) => p.agent === 'you').slice(-2);
    }
    return posts.filter((p) => p.to?.includes(viewedMember.name) || p.all).slice(-2);
  }, [swarm, viewedMember, chatMessages.length, activeChatRun, swarmSnap?.posts]);

  const isLegacySession = !swarm && board.length > 0;
  const blockedMembers = swarm && !swarm.done ? (swarm.blocked ?? []) : [];
  const openAskPosts = useMemo(() => {
    if (!swarm || swarm.done || !swarm.asks?.length) return [];
    const seqSet = new Set(swarm.asks);
    return (swarmSnap?.posts ?? []).filter((p) => seqSet.has(p.seq));
  }, [swarm, swarmSnap?.posts]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        back={activeTeam ? (
          <Btn variant="ghost" size="xs" onClick={() => { setActiveSessionID(''); setSelectedID(''); }}><ArrowLeft className="h-3.5 w-3.5" /> {t('列表', 'Teams')}</Btn>
        ) : undefined}
        icon={activeTeam ? (
          <span className={`block h-2 w-2 rounded-full ${isLeaderReady(activeTeam) ? 'bg-emerald-500' : 'bg-zinc-400'}`} />
        ) : (
          <Network className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />
        )}
        title={activeTeam ? activeTeam.name : t('Agent 团队', 'Agent Teams')}
        badge={activeTeam ? <Badge>{runnerDisplayName(activeTeam.leader_runner, lang)}</Badge> : <Badge mono>{teams.length}</Badge>}
        actions={(
          <>
            <Btn onClick={() => {
              onRefresh();
              if (activeTeam) {
                void loadSessions(activeTeam.id);
                void loadSwarm(activeTeam.id, activeSessionID, true);
                if (!swarm) void loadBoard(activeTeam.id, activeSessionID);
                if (viewedTaskName && viewedSessionID) void loadMemberChat(viewedTaskName, viewedSessionID, false);
              }
            }}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
            <Btn variant="primary" onClick={openCreateModal}><Plus className="h-3.5 w-3.5" /> {t('新建团队', 'New Team')}</Btn>
          </>
        )}
      />

      {!activeTeam ? (
        <div className="flex flex-1 flex-col overflow-y-auto px-7 py-5">
          <div className="w-full">
            <div className="mb-3.5 flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2.5">
                <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称、ID 或工作环境', 'Search name, ID, or environment')} className="w-64" />
                {(() => {
                  const present = new Set(teams.map((tm) => tm.leader_runner));
                  const items = [
                    { id: 'all', label: t('全部', 'All') },
                    { id: 'builtin-react', label: t('默认运行时', 'Default Runtime') },
                    ...([{ id: 'omp', label: 'OMP' }, { id: 'pi', label: 'Pi' }, { id: 'acp', label: 'ACP' }].filter((x) => present.has(x.id) || leaderFilter === x.id)),
                  ];
                  return items.length > 2 ? <Tabs value={leaderFilter} onChange={setLeaderFilter} items={items} /> : null;
                })()}
              </div>
              <span className="text-xs text-slate-600 dark:text-zinc-400">{filteredTeams.length === 1 ? t('共 {count} 个团队', '{count} team', { count: 1 }) : t('共 {count} 个团队', '{count} teams', { count: filteredTeams.length })}</span>
            </div>
            <DataTable
              data={filteredTeams}
              columns={teamColumns}
              globalFilter={search}
              tableClassName="table-fixed min-w-[940px]"
              emptyNode={(
                <EmptyState
                  compact
                  icon={<Network className="h-5 w-5" />}
                  title={search || leaderFilter !== 'all' ? t('未找到匹配的 Agent 团队', 'No matching Agent teams') : t('暂无 Agent 团队', 'No Agent teams yet')}
                  desc={t('在对话中自动拆分任务并调度多个智能体并行协作。', 'Break down tasks in chat and coordinate multiple agents in parallel.')}
                  action={!search && leaderFilter === 'all' ? (
                    <Btn variant="primary" onClick={openCreateModal}><Plus className="h-3.5 w-3.5" /> {t('新建团队', 'New Team')}</Btn>
                  ) : undefined}
                />
              )}
            />
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {/* Compact top utility bar */}
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-200/80 bg-white/80 px-5 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950/80">
            <div className="flex flex-wrap items-center gap-2">
              <div ref={sessionMenuRef} className="relative">
                <button
                  type="button"
                  data-collab-session-picker="true"
                  aria-haspopup="listbox"
                  aria-expanded={sessionMenuOpen}
                  onClick={() => setSessionMenuOpen((v) => !v)}
                  className="inline-flex h-7 max-w-[300px] items-center gap-2 rounded-lg border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 transition hover:border-slate-300 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-zinc-600"
                >
                  <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${effectiveRunning ? 'animate-pulse bg-slate-900 dark:bg-zinc-100' : activeSessionMeta?.status === 'error' ? 'bg-red-500' : activeSessionMeta?.status === 'completed' || swarm?.done || board.length > 0 ? 'bg-emerald-500' : 'bg-blue-500'}`} />
                  <span className="truncate">
                    {swarm?.title
                      || (activeSessionMeta
                        ? (activeSessionMeta.title || (activeSessionMeta.session_id === 'default' ? t('默认历史会话', 'Default History Session') : activeSessionMeta.session_id))
                        : t('新对话', 'New Chat'))}
                  </span>
                  {teamSessions.length > 0 && (
                    <span className="inline-flex shrink-0 items-center gap-0.5 font-mono text-[10.5px] text-slate-400">
                      <History className="h-3 w-3" />{teamSessions.length}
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
                        className="flex w-full items-center justify-between gap-2 rounded-lg bg-slate-100 px-2.5 py-2 text-left text-xs font-medium text-slate-900 transition hover:bg-slate-200/80 dark:bg-zinc-800 dark:text-zinc-100 dark:hover:bg-zinc-700"
                      >
                        <span className="inline-flex items-center gap-1.5"><Plus className="h-3.5 w-3.5" /> {t('新建对话', 'New Chat')}</span>
                      </button>
                    </div>
                    <div className="max-h-72 overflow-y-auto p-1.5">
                      {!teamSessions.length ? (
                        <div className="px-3 py-6 text-center text-[11.5px] text-slate-400">{t('暂无历史对话', 'No past chats yet')}</div>
                      ) : (
                        teamSessions.map((sess) => {
                          const isSelected = sess.session_id === activeSessionID;
                          const dotCls = sess.status === 'running' ? 'animate-pulse bg-slate-900 dark:bg-zinc-100' : sess.status === 'error' ? 'bg-red-500' : 'bg-emerald-500';
                          const titleText = sess.title || (sess.session_id === 'default' ? t('默认历史会话', 'Default History Session') : sess.session_id);
                          return (
                            <button
                              key={sess.session_id}
                              type="button"
                              role="option"
                              aria-selected={isSelected}
                              onClick={() => selectExistingSession(sess.session_id)}
                              className={`mt-0.5 flex w-full items-start justify-between gap-2 rounded-lg px-2.5 py-2 text-left transition ${isSelected ? 'bg-slate-100 text-slate-900 dark:bg-zinc-800 dark:text-zinc-100' : 'text-slate-700 hover:bg-slate-50 dark:text-zinc-200 dark:hover:bg-zinc-800/60'}`}
                            >
                              <div className="min-w-0 flex-1">
                                <div className="flex items-center gap-1.5">
                                  <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotCls}`} />
                                  <span className="truncate font-medium">{titleText}</span>
                                </div>
                                <div className="mt-0.5 flex flex-wrap items-center gap-1.5 font-mono text-[10px] text-slate-400">
                                  <span>{formatTime(sess.last_activity_at, lang)}</span>
                                  {sess.round_count > 0 && <><span>·</span><span>{t('{n} 轮', '{n}r', { n: sess.round_count })}</span></>}
                                </div>
                              </div>
                              {isSelected && <Check className="mt-0.5 h-3.5 w-3.5 shrink-0 text-slate-900 dark:text-zinc-100" />}
                            </button>
                          );
                        })
                      )}
                    </div>
                  </div>
                )}
              </div>

              {(activeSessionMeta || swarm || board.length > 0) && (
                <Btn size="xs" disabled={running} onClick={startNewSession}>
                  <Plus className="h-3.5 w-3.5" /> {t('新对话', 'New Chat')}
                </Btn>
              )}

              {activeTeam.workspace_name && (
                <Badge tone="slate">{activeTeam.workspace_name}</Badge>
              )}
              {(activeTeam.roster?.length ?? 0) > 0 && (
                <button
                  type="button"
                  onClick={() => openEditModal(activeTeam)}
                  className="inline-flex items-center gap-1 rounded-full bg-slate-100 px-2 py-0.5 text-[11px] font-medium text-slate-600 transition hover:bg-slate-200 dark:bg-zinc-800 dark:text-zinc-300 dark:hover:bg-zinc-700"
                >
                  <Users className="h-3 w-3" />
                  {t('{n} 位预置专家', '{n} preset experts', { n: activeTeam.roster?.length ?? 0 })}
                </button>
              )}
            </div>

            <div className="flex items-center gap-1.5">
              {swarm && (
                <Btn size="xs" onClick={() => handleOpenPanel('overview')}>
                  <LayoutGrid className="h-3.5 w-3.5" /> {t('协作面板', 'Collab Panel')}
                </Btn>
              )}
              <Btn size="xs" onClick={() => openEditModal(activeTeam)}><Pencil className="h-3.5 w-3.5" /> {t('编辑', 'Edit')}</Btn>
              <Btn size="xs" onClick={() => onOpenIntegrateTeam(activeTeam)}><Code2 className="h-3.5 w-3.5" /> API</Btn>
              <Btn variant="danger" size="icon" aria-label={t('删除团队及关联环境', 'Delete team and linked environments')} title={t('删除团队及关联环境', 'Delete team and linked environments')} onClick={() => void handleDeleteTeam(activeTeam)}><Trash2 className="h-3.5 w-3.5" /></Btn>
            </div>
          </div>

          {/* In-place Swarm member switcher bar */}
          {swarm && liveSwarmMembers.length > 0 && (
            <div className="flex shrink-0 items-center justify-between gap-3 border-b border-slate-200/70 bg-slate-50/70 px-5 py-1.5 text-xs dark:border-zinc-800/80 dark:bg-zinc-900/50">
              <div className="flex min-w-0 flex-1 items-center gap-1.5 overflow-x-auto">
                {liveSwarmMembers.map((m) => {
                  const selected = viewedMember?.name === m.name;
                  return (
                    <button
                      key={m.name}
                      type="button"
                      onClick={() => setViewedMemberName(m.name)}
                      className={`inline-flex shrink-0 items-center gap-1.5 rounded-full px-2.5 py-1 text-[11.5px] font-medium transition ${
                        selected
                          ? 'bg-slate-900 text-white shadow-2xs dark:bg-zinc-100 dark:text-zinc-900'
                          : 'bg-white text-slate-600 ring-1 ring-slate-200/90 hover:text-slate-900 dark:bg-zinc-900 dark:text-zinc-300 dark:ring-zinc-700/80 dark:hover:text-zinc-100'
                      }`}
                    >
                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${selected && m.state === 'working' ? 'animate-pulse bg-white dark:bg-zinc-900' : memberDotClass(m)}`} />
                      <span className="font-mono">@{m.name}</span>
                      {m.done && m.role !== 'coordinator' && <Check className="h-3 w-3 opacity-75" />}
                      {m.unread > 0 && !selected && (
                        <span className="rounded-full bg-slate-200 px-1 font-mono text-[10px] text-slate-700 dark:bg-zinc-700 dark:text-zinc-200">{m.unread}</span>
                      )}
                    </button>
                  );
                })}
              </div>

              {viewedMember && (
                <div className="flex shrink-0 items-center gap-2 text-[11px] text-slate-500 dark:text-zinc-400">
                  <span className="hidden font-mono sm:inline">
                    {runnerDisplayName(viewedMember.runtime, lang)}
                    {viewedMember.model ? ` · ${viewedMember.model}` : ''}
                  </span>
                  <button
                    type="button"
                    onClick={() => onOpenDebug(viewedMember.task_name, viewedMember.session_id)}
                    title={t('在会话页打开完整调试视图', 'Open full session view')}
                    className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-slate-500 transition hover:bg-slate-200/70 hover:text-slate-900 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                  >
                    <ExternalLink className="h-3 w-3" />
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Main body: Chat-first canvas OR Legacy non-Swarm historical session */}
          {isLegacySession ? (
            <div className="flex-1 overflow-y-auto px-6 py-5">
              <div className="mx-auto max-w-6xl space-y-5">
                <CollabFlowGraph
                  team={activeTeam}
                  sessionKey={activeSessionID}
                  board={board}
                  templates={templates}
                  running={effectiveRunning}
                  elapsedSec={elapsedSec}
                  viewMode={flowTab}
                  onViewModeChange={onFlowTabChange}
                  onOpenDebug={onOpenDebug}
                  onPreviewArtifact={onPreviewArtifact}
                />
                <div className={`${CLS.card} flex max-h-[540px] min-w-0 flex-col overflow-hidden`}>
                  <div className="flex shrink-0 items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 dark:border-zinc-800">
                    <div className="flex items-center gap-2">
                      <h3 className="text-xs font-semibold">{t('历史消息板', 'Historical Board')}</h3>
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
                    {visibleBoard.map((m) => {
                      const [lbl, cls] = getMsgStyle(m.kind, t);
                      return (
                        <div key={m.id} className={`min-w-0 overflow-hidden rounded-xl border p-3 text-xs ${cls}`}>
                          <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 flex-wrap items-center gap-1.5 font-medium">
                              <span className="shrink-0 rounded bg-white/80 px-1.5 py-0.5 text-[10.5px] font-semibold dark:bg-zinc-900">{lbl}</span>
                              <span className="break-all font-mono text-[11px]">{m.from}</span>
                              {m.to && <><ArrowRight className="h-3 w-3 shrink-0 text-slate-400" /><span className="break-all font-mono text-[11px] text-blue-700 dark:text-blue-400">{m.to}</span></>}
                              {m.template && m.template !== m.to && m.template !== m.from && <Badge>{runnerDisplayName(m.template, lang)}</Badge>}
                            </div>
                            <span className="shrink-0 font-mono text-[10.5px] text-slate-400">{m.duration_ms ? `${(m.duration_ms / 1000).toFixed(1)}s · ` : ''}{formatTime(m.timestamp, lang)}</span>
                          </div>
                          <BoardMessageBody content={m.content} />
                          {m.artifacts?.length ? (
                            <div className="mt-2 flex flex-wrap gap-1.5">
                              {m.artifacts.filter((art) => art.filename || art.key).map((art, aIdx) => (
                                <div key={art.key || `${art.filename}-${aIdx}`} className="inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-md border border-slate-200 bg-white px-2 py-1 text-[11px] dark:border-zinc-700 dark:bg-zinc-900">
                                  <span className="truncate font-mono">{art.filename || art.key}</span>
                                  {art.download_path ? (
                                    <>
                                      <button type="button" title={t('预览', 'Preview')} onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })} className="shrink-0 text-blue-600"><Eye className="h-3 w-3" /></button>
                                      <a href={artifactDownloadURL(art.download_path)} download title={t('下载', 'Download')} className="shrink-0 text-slate-500"><Download className="h-3 w-3" /></a>
                                    </>
                                  ) : null}
                                </div>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                  <div className="flex shrink-0 items-center gap-2 border-t border-slate-200 bg-slate-50 p-3 dark:border-zinc-800 dark:bg-zinc-950/60">
                    <input
                      value={noteInput}
                      onChange={(e) => setNoteInput(e.target.value)}
                      placeholder={t('在历史消息板留言...', 'Post to legacy board...')}
                      className={`${CLS.input} flex-1`}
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
          ) : (
            <>
              {/* Full-height centered chat stream */}
              <div
                ref={chatScrollRef}
                onScroll={() => {
                  const el = chatScrollRef.current;
                  if (!el) return;
                  chatStickBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 96;
                }}
                className="flex-1 overflow-y-auto px-5 py-6"
              >
                {!swarm ? (
                  <div className="mx-auto flex h-full max-w-2xl flex-col items-center justify-center text-center">
                    <div className="mb-3 grid h-10 w-10 place-items-center rounded-lg border border-zinc-200 bg-zinc-50 text-zinc-900 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100">
                      <Network className="h-4.5 w-4.5" />
                    </div>
                    <h2 className="text-lg font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">{activeTeam.name}</h2>
                    {activeTeam.description && (
                      <p className="mt-1.5 max-w-md text-xs leading-relaxed text-slate-500 dark:text-zinc-400">{activeTeam.description}</p>
                    )}
                    <div className="mt-2.5 flex flex-wrap items-center justify-center gap-2 text-[11px] text-slate-400 dark:text-zinc-500">
                      <span>{runnerDisplayName(activeTeam.leader_runner, lang)}</span>
                      <span>·</span>
                      <span>{t('最多 {n} 个并行子 Agent', 'Up to {n} parallel workers', { n: activeTeam.max_subagents || 4 })}</span>
                      {activeTeam.allowed_templates?.length ? (
                        <>
                          <span>·</span>
                          <span>{activeTeam.allowed_templates.map((tpl) => runnerDisplayName(tpl, lang)).join(' / ')}</span>
                        </>
                      ) : null}
                    </div>

                    <div className="mt-4 flex flex-wrap items-center justify-center gap-1.5">
                      {(activeTeam.roster ?? []).map((exp) => (
                        <button
                          key={exp.name}
                          type="button"
                          onClick={() => openEditModal(activeTeam)}
                          title={exp.description || exp.title || `@${exp.name}`}
                          className="inline-flex items-center gap-1.5 rounded-full border border-slate-200 bg-white px-2.5 py-1 text-[11.5px] text-slate-700 transition hover:border-slate-300 hover:bg-slate-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-zinc-600"
                        >
                          <span className="font-mono font-semibold">@{exp.name}</span>
                          {exp.title && <span className="text-slate-500 dark:text-zinc-400">{exp.title}</span>}
                        </button>
                      ))}
                      <button
                        type="button"
                        onClick={() => openEditModal(activeTeam)}
                        className="inline-flex items-center gap-1 rounded-full border border-dashed border-slate-300 px-2.5 py-1 text-[11.5px] text-slate-500 transition hover:border-slate-400 hover:text-slate-800 dark:border-zinc-700 dark:text-zinc-400 dark:hover:border-zinc-500 dark:hover:text-zinc-200"
                      >
                        <Users className="h-3 w-3" />
                        {(activeTeam.roster?.length ?? 0) > 0 ? t('管理专家名册', 'Edit Roster') : t('配置预置专家名册', 'Configure Expert Roster')}
                      </button>
                    </div>

                    <div className="mt-7 grid w-full grid-cols-1 gap-2 sm:grid-cols-3">
                      {starterPrompts.map((prompt) => (
                        <button
                          key={prompt}
                          type="button"
                          onClick={() => {
                            setGoal(prompt);
                            window.setTimeout(() => composerRef.current?.focus(), 0);
                          }}
                          className="group flex flex-col items-start gap-1.5 rounded-lg border border-zinc-200 bg-white p-3 text-left text-xs leading-relaxed text-zinc-600 transition hover:border-zinc-300 hover:bg-zinc-50 hover:text-zinc-950 dark:border-zinc-800 dark:bg-zinc-900/70 dark:text-zinc-300 dark:hover:border-zinc-700 dark:hover:bg-zinc-900 dark:hover:text-zinc-100"
                        >
                          <Sparkles className="h-3.5 w-3.5 text-slate-400 transition group-hover:text-slate-700 dark:group-hover:text-zinc-200" />
                          <span>{prompt}</span>
                        </button>
                      ))}
                    </div>
                  </div>
                ) : (
                  <div className="mx-auto max-w-3xl space-y-5 pb-4">
                    {chatLoading && !chatMessages.length && !activeChatRun && !pendingSeedPosts.length && (
                      <div className="flex items-center justify-center gap-2 py-12 text-xs text-slate-400">
                        <Loader2 className="h-4 w-4 animate-spin" />
                        <span>{t('正在加载 @{name} 对话...', 'Loading @{name} conversation...', { name: viewedMember?.name || 'coordinator' })}</span>
                      </div>
                    )}

                    {/* Instant feedback before transcript turn #1 persists */}
                    {pendingSeedPosts.map((p) => (
                      <div key={p.seq} className={p.agent === 'you' ? 'flex justify-end' : ''}>
                        {p.agent === 'you' ? (
                          <div className="max-w-[80%] rounded-xl rounded-br-sm bg-zinc-900 px-4 py-2.5 text-[13.5px] leading-relaxed whitespace-pre-wrap break-words text-zinc-50 dark:bg-zinc-100 dark:text-zinc-950">
                            {p.text.replace(/^@coordinator\s+/i, '')}
                          </div>
                        ) : (
                          <div className="rounded-xl border border-slate-200 bg-slate-50 px-4 py-3 text-xs text-slate-700 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200">
                            <div className="mb-1 font-mono text-[11px] text-slate-400">#{p.seq} @{p.agent}</div>
                            <MarkdownView content={p.text} />
                          </div>
                        )}
                      </div>
                    ))}

                    {chatMessages.map((msg, idx) => (
                      <SwarmChatMessage
                        key={msg.run_id ? `${msg.role}-${msg.run_id}-${idx}` : `${viewedMemberName}-${idx}`}
                        message={msg}
                        viewedMember={viewedMember?.name || 'coordinator'}
                        isStreamingLast={false}
                        onCopy={handleCopyText}
                        onPreviewArtifact={onPreviewArtifact}
                        onInspectTrace={setInspectTraceRunID}
                        onSelectMemberChat={handleSelectMemberChat}
                        onOpenBoard={() => handleOpenPanel('board')}
                      />
                    ))}

                    {activeChatRun && (
                      <>
                        {activeChatRun.prompt && !(chatMessages.length > 0 && chatMessages[chatMessages.length - 1].role === 'user' && chatMessages[chatMessages.length - 1].content === activeChatRun.prompt) && (
                          <SwarmChatMessage
                            message={{ role: 'user', content: activeChatRun.prompt }}
                            viewedMember={viewedMember?.name || 'coordinator'}
                            isStreamingLast={false}
                            onCopy={handleCopyText}
                            onPreviewArtifact={onPreviewArtifact}
                            onSelectMemberChat={handleSelectMemberChat}
                            onOpenBoard={() => handleOpenPanel('board')}
                          />
                        )}
                        <SwarmChatMessage
                          message={activeChatRun.turn}
                          viewedMember={viewedMember?.name || 'coordinator'}
                          isStreamingLast={true}
                          progressLabel={viewedMember?.activity || t('思考中...', 'Thinking...')}
                          onCopy={handleCopyText}
                          onPreviewArtifact={onPreviewArtifact}
                          onSelectMemberChat={handleSelectMemberChat}
                          onOpenBoard={() => handleOpenPanel('board')}
                        />
                      </>
                    )}

                    {!activeChatRun && viewedMember && (viewedMemberState === 'working' || viewedMemberState === 'starting') && (
                      <div className="flex items-center gap-2 text-xs text-slate-500 dark:text-zinc-400">
                        <span className="h-2 w-2 animate-pulse rounded-full bg-slate-900 dark:bg-zinc-100" />
                        <span className="font-mono font-medium text-slate-700 dark:text-zinc-200">@{viewedMember.name}</span>
                        <span>{viewedMember.activity || (viewedMemberState === 'starting' ? t('正在启动环境...', 'Starting runtime...') : t('思考中...', 'Working...'))}</span>
                      </div>
                    )}
                  </div>
                )}
              </div>

              {/* Sticky bottom dock: Needs You banner + Floating SwarmStatusStrip + Unified Composer */}
              <div className="shrink-0 bg-gradient-to-t from-white via-white to-white/90 px-5 pt-1 pb-4 dark:from-zinc-950 dark:via-zinc-950 dark:to-zinc-950/90">
                <div className="mx-auto max-w-3xl space-y-2">
                  {/* Inline Needs You approvals / questions */}
                  {(blockedMembers.length > 0 || openAskPosts.length > 0) && (
                    <div className="space-y-1.5">
                      {blockedMembers.map((b) => (
                        <div key={b.approval_id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200/90 bg-amber-50/70 px-3 py-2 text-xs dark:border-amber-500/30 dark:bg-amber-500/10">
                          <div className="flex min-w-0 items-center gap-2 text-amber-900 dark:text-amber-200">
                            <ShieldAlert className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
                            <span className="font-mono font-semibold">@{b.member_name}</span>
                            <span className="truncate">{t('请求执行工具 {tool}', 'wants to run {tool}', { tool: b.tool || b.summary || 'tool' })}</span>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <Btn variant="primary" size="xs" disabled={decidingApproval === b.approval_id} onClick={() => void handleDecideApproval(b.approval_id, true)}>{t('批准', 'Approve')}</Btn>
                            <Btn size="xs" disabled={decidingApproval === b.approval_id} onClick={() => void handleDecideApproval(b.approval_id, false)}>{t('拒绝', 'Reject')}</Btn>
                          </div>
                        </div>
                      ))}
                      {openAskPosts.slice(0, 2).map((ask) => (
                        <div key={ask.seq} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-zinc-300 bg-zinc-50 px-3 py-2 text-xs dark:border-zinc-700 dark:bg-zinc-900">
                          <div className="flex min-w-0 flex-1 items-center gap-2 text-zinc-900 dark:text-zinc-100">
                            <span className="h-1.5 w-1.5 shrink-0 animate-pulse rounded-full bg-zinc-900 dark:bg-zinc-100" />
                            <span className="shrink-0 font-mono font-semibold">@{ask.agent}</span>
                            <span className="truncate text-zinc-600 dark:text-zinc-300">{ask.text}</span>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <Btn variant="primary" size="xs" onClick={() => handlePrefillMention(ask.agent)}>{t('回复', 'Reply')}</Btn>
                            <Btn size="xs" onClick={() => handleOpenPanel('board')}>{t('查看消息板', 'Board')}</Btn>
                          </div>
                        </div>
                      ))}
                    </div>
                  )}

                  {/* Alma-style floating Swarm status strip directly above composer */}
                  {swarmSnap?.swarm && (
                    <SwarmStatusStrip
                      snapshot={swarmSnap}
                      onOpenPanel={handleOpenPanel}
                      onJumpNeedsYou={() => handleOpenPanel(blockedMembers.length > 0 ? 'overview' : 'board')}
                    />
                  )}

                  {/* Unified Chat Composer */}
                  <div className="rounded-xl border border-zinc-200 bg-white transition focus-within:border-zinc-400 dark:border-zinc-800 dark:bg-zinc-900 dark:focus-within:border-zinc-600">
                    <textarea
                      ref={composerRef}
                      rows={2}
                      value={goal}
                      onChange={(e) => setGoal(e.target.value)}
                      placeholder={
                        swarm && viewedMember
                          ? t('给 @{name} 发消息，Enter 发送，Shift+Enter 换行...', 'Message @{name} · Enter to send, Shift+Enter for newline...', { name: viewedMember.name })
                          : t('描述你想完成的任务，团队会自动拆分并协作执行...', 'Describe what you want done — the team will plan and run in parallel...')
                      }
                      className="w-full resize-none bg-transparent px-4 pt-3 pb-1.5 text-[13.5px] leading-relaxed text-slate-900 outline-none placeholder:text-slate-400 dark:text-zinc-100 dark:placeholder:text-zinc-500"
                      onCompositionStart={() => { imeComposingRef.current = true; }}
                      onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
                      onKeyDown={(e) => {
                        const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                        if (e.key === 'Enter' && !e.shiftKey && !isIME) {
                          e.preventDefault();
                          void handleSendChat();
                        }
                      }}
                    />

                    <div className="flex items-center justify-between gap-2 px-3 pb-2.5">
                      <div className="flex min-w-0 flex-wrap items-center gap-1">
                        {swarm && liveSwarmMembers.length > 1 ? (
                          <>
                            {liveSwarmMembers.slice(0, 6).map((m) => (
                              <button
                                key={m.name}
                                type="button"
                                onClick={() => handlePrefillMention(m.name)}
                                className="rounded-md px-1.5 py-0.5 font-mono text-[11px] text-slate-500 transition hover:bg-slate-100 hover:text-slate-900 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                              >
                                @{m.name}
                              </button>
                            ))}
                            <button
                              type="button"
                              onClick={() => handlePrefillMention('all')}
                              className="rounded-md px-1.5 py-0.5 font-mono text-[11px] text-slate-400 transition hover:bg-slate-100 hover:text-slate-900 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                            >
                              @all
                            </button>
                          </>
                        ) : (
                          <span className="px-1 text-[11px] text-slate-400 dark:text-zinc-500">
                            {swarm && viewedMember
                              ? t('默认发给 @{name}', 'Routes to @{name}', { name: viewedMember.name })
                              : t('Enter 发送 · Shift+Enter 换行', 'Enter to send · Shift+Enter for newline')}
                          </span>
                        )}
                      </div>

                      <button
                        type="button"
                        disabled={running || !goal.trim()}
                        onClick={() => void handleSendChat()}
                        aria-label={t('发送', 'Send')}
                        className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-zinc-950 text-white transition hover:bg-zinc-800 disabled:cursor-not-allowed disabled:opacity-35 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-zinc-200"
                      >
                        {running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-3.5 w-3.5" />}
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </>
          )}

          {/* Alma-style Frosted Modal Overlay Panel */}
          {swarmSnap?.swarm && (
            <SwarmWorkspace
              open={swarmPanelOpen}
              onClose={() => setSwarmPanelOpen(false)}
              snapshot={swarmSnap}
              models={models}
              activeTab={swarmTab}
              onTabChange={setSwarmTab}
              onRefreshSnapshot={async () => {
                await loadSwarm(activeTeam.id, activeSessionIDRef.current, true);
                void loadSessions(activeTeam.id);
              }}
              onSelectMemberChat={handleSelectMemberChat}
              onOpenExternalChat={(taskName, sid) => onOpenDebug(taskName, sid)}
              onPreviewArtifact={onPreviewArtifact}
              onNotify={onNotify}
            />
          )}

          <TraceDrawer
            runID={inspectTraceRunID}
            onClose={() => setInspectTraceRunID(null)}
            onCopy={handleCopyText}
            onOpenSession={(taskName, sid) => {
              setInspectTraceRunID(null);
              onOpenDebug(taskName, sid);
            }}
          />
        </div>
      )}

      <Modal open={createOpen} title={editingTeam ? t('编辑 Agent 团队', 'Edit Agent Team') : t('新建 Agent 团队', 'New Agent Team')} onClose={() => { setCreateOpen(false); setEditingTeam(null); }} footer={<><Btn onClick={() => { setCreateOpen(false); setEditingTeam(null); }}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={creating} onClick={() => void handleSaveTeam()}>{creating ? (editingTeam ? t('保存中...', 'Saving...') : t('创建中...', 'Creating...')) : (editingTeam ? t('保存', 'Save') : t('创建', 'Create'))}</Btn></>}>
        <div className="max-h-[70vh] space-y-4 overflow-y-auto pr-1 text-xs">
          <div className={`grid grid-cols-1 gap-3 ${models.length > 0 ? 'sm:grid-cols-2' : ''}`}>
            <Field label={t('团队名称', 'Team Name')}><input value={f.name} onChange={(e) => patch({ name: e.target.value })} className={CLS.input} /></Field>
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
                    label: `${m.name} · ${m.model_id}${m.is_default ? t(' · 默认', ' · Default') : ''}`,
                    searchText: `${m.name} ${m.model_id} ${m.api_protocol}`,
                  }))}
                />
              </Field>
            )}
          </div>
          <Field label={t('描述', 'Description')}><input value={f.desc} onChange={(e) => patch({ desc: e.target.value })} placeholder={t('描述该团队的职责分工', 'Describe the team responsibilities and roles')} className={CLS.input} /></Field>
          <TeamRosterEditor
            roster={f.roster}
            onChange={(roster) => patch({ roster })}
            templates={templates}
            allowedTemplates={f.allowedTpls}
            models={models}
            skills={skills}
            mcpServers={mcpServers}
          />
          <AdvancedSection open={teamAdv} onToggle={() => setTeamAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('团队 ID', 'Team ID')}><input value={f.id} disabled={Boolean(editingTeam)} onChange={(e) => patch({ id: e.target.value })} className={`${CLS.input} font-mono ${editingTeam ? 'cursor-not-allowed bg-slate-100 text-slate-500 dark:bg-zinc-900 dark:text-zinc-500' : ''}`} /></Field>
              <Field label={t('出网网关', 'Egress Gateway')}><GatewaySelect value={f.gatewayName} onChange={(gatewayName) => patch({ gatewayName })} gateways={gateways} fallback={defaultGateway} /></Field>
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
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
                      return { value: tpl.id, label: `${lt.name.split(' (')[0]} · ${tpl.base_runner || tpl.id}`, searchText: `${lt.name} ${tpl.id}` };
                    }),
                  ]}
                />
              </Field>
              <Field label={t('工作环境', 'Environment')}>
                <Select
                  value={f.wsName}
                  onChange={(wsName) => patch({ wsName })}
                  options={[
                    { value: '', label: t('默认工作环境', 'Default Environment') },
                    ...workspaces.map((w) => ({
                      value: w.metadata.name,
                      label: `${w.metadata.name} · ${(w.status?.phase || 'Ready').replace('WORKSPACE_PHASE_', '')}`,
                      searchText: w.metadata.name,
                    })),
                  ]}
                />
              </Field>
              <Field label={t('挂载路径', 'Mount Path')}><input value={f.wsPath} onChange={(e) => patch({ wsPath: e.target.value })} placeholder="/workspace" className={`${CLS.input} font-mono`} /></Field>
            </div>
            <Field label={t('允许调用的运行时', 'Allowed Runtimes')}>
              <div className="flex flex-wrap gap-2">{templates.filter((tpl) => tpl.id !== 'cli-json' && tpl.id !== 'acp').map((tpl) => {
                const lt = localizeTemplate(tpl, lang);
                return <ToggleChip key={tpl.id} active={f.allowedTpls.includes(tpl.id)} label={`${f.allowedTpls.includes(tpl.id) ? '✓ ' : '+ '}${lt.name.split(' (')[0]}`} onClick={() => patch((p) => ({ allowedTpls: toggleItem(p.allowedTpls, tpl.id) }))} />;
              })}</div>
            </Field>
            <div className={`${CLS.subcard} grid grid-cols-2 gap-3 p-3`}>
              <Field label={t('最大子 Agent 数', 'Max Sub-Agents')}>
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
          </AdvancedSection>
        </div>
      </Modal>
    </div>
  );
}
