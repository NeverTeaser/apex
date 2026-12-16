import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  Activity, AlertCircle, ArrowRight, Bot, Box, CheckCircle2, Clock, Cpu, Download,
  Eye, Flag, GitBranch, Layers, ListTree, Loader2, PlayCircle, Sparkles, Terminal,
} from 'lucide-react';
import { artifactDownloadURL } from '../lib/api';
import { formatBytes, formatDuration, formatTime, runnerDisplayName } from '../lib/format';
import { localizeTemplate, useI18n } from '../lib/i18n';
import type { AgentTeam, AgentTemplate, ArtifactInfo, TeamBoardMessage } from '../types/api';
import { MarkdownView } from './MarkdownView';
import { Badge, Btn, CLS } from './ui';

type NodeState = 'idle' | 'running' | 'done' | 'error';

interface WorkerCall {
  seq: number;
  from: string;
  to: string;
  prompt: string;
  response?: string;
  error?: string;
  durationMs?: number;
  artifacts: ArtifactInfo[];
  timestamp: string;
  finishedAt?: string;
  status: NodeState;
}

interface WorkerNode {
  taskName: string;
  template: string;
  status: NodeState;
  calls: WorkerCall[];
  totalDurationMs: number;
  artifacts: ArtifactInfo[];
  standby?: boolean;
  online?: boolean;
  description?: string;
}

interface CollabRun {
  index: number;
  goalMsg: TeamBoardMessage;
  summaryMsg?: TeamBoardMessage;
  errorMsg?: TeamBoardMessage;
  workers: WorkerNode[];
  timeline: WorkerCall[];
  artifacts: ArtifactInfo[];
  finalArtifacts: ArtifactInfo[];
  intermediateArtifacts: ArtifactInfo[];
  notes: TeamBoardMessage[];
  totalDurationMs: number;
}

type SelectedNode = { kind: 'goal' | 'leader' | 'summary' } | { kind: 'worker'; taskName: string } | null;

function buildRuns(board: TeamBoardMessage[], implicitGoalText: string): CollabRun[] {
  const runs: CollabRun[] = [];
  let cur: CollabRun | null = null;
  let wMap = new Map<string, WorkerNode>();
  let seq = 0;

  const getW = (name: string, tpl?: string, initStatus: NodeState = 'running') => {
    let n = wMap.get(name);
    if (!n) {
      n = { taskName: name, template: tpl || '', status: initStatus, calls: [], totalDurationMs: 0, artifacts: [] };
      wMap.set(name, n);
    } else if (!n.template && tpl) {
      n.template = tpl;
    }
    return n;
  };

  const dedupArts = (list: ArtifactInfo[]) => {
    const seen = new Set<string>();
    return list.filter((a) => Boolean(a?.key) && !seen.has(a.key) && Boolean(seen.add(a.key)));
  };

  const flush = () => {
    if (!cur) return;
    cur.workers = [...wMap.values()];
    // If the round already reached a terminal summary or error, never leave orphaned worker calls spinning as 'running'.
    if (cur.summaryMsg || cur.errorMsg) {
      for (const w of cur.workers) {
        let changed = false;
        for (const c of w.calls) {
          if (c.status === 'running') {
            c.status = 'error';
            c.error = c.error || (cur.errorMsg ? cur.errorMsg.content : '本轮已结束，未收到该成员回传');
            changed = true;
          }
        }
        if (changed || w.status === 'running') {
          const last = w.calls[w.calls.length - 1];
          w.status = last ? last.status : (cur.errorMsg ? 'error' : 'done');
        }
      }
    }
    const summaryArts = dedupArts(cur.summaryMsg?.artifacts ?? []);
    const workerArts = dedupArts(cur.workers.flatMap((w) => w.artifacts));
    cur.finalArtifacts = summaryArts.length > 0 ? summaryArts : workerArts;
    const finalKeys = new Set(cur.finalArtifacts.map((a) => a.key));
    cur.intermediateArtifacts = workerArts.filter((a) => !finalKeys.has(a.key));
    cur.artifacts = dedupArts([...cur.finalArtifacts, ...cur.intermediateArtifacts]);
    const workerDurSum = cur.workers.reduce((s, w) => s + w.totalDurationMs, 0);
    cur.totalDurationMs = cur.summaryMsg?.duration_ms || workerDurSum;
    runs.push(cur);
  };

  for (const m of board) {
    if (m.kind === 'goal') {
      flush();
      wMap = new Map();
      seq = 0;
      cur = { index: runs.length + 1, goalMsg: m, workers: [], timeline: [], artifacts: [], finalArtifacts: [], intermediateArtifacts: [], notes: [], totalDurationMs: 0 };
      continue;
    }
    if (!cur) {
      if (m.kind !== 'delegate') continue;
      wMap = new Map();
      seq = 0;
      cur = {
        index: runs.length + 1,
        goalMsg: { ...m, id: `implicit-${m.id}`, kind: 'goal', from: 'debug', content: implicitGoalText },
        workers: [],
        timeline: [],
        artifacts: [],
        finalArtifacts: [],
        intermediateArtifacts: [],
        notes: [],
        totalDurationMs: 0,
      };
    }
    if (m.kind === 'delegate') {
      seq += 1;
      const target = m.to || m.template || 'worker';
      const n = getW(target, m.template, 'running');
      n.status = 'running';
      const call: WorkerCall = {
        seq,
        from: m.from || 'Leader',
        to: target,
        prompt: m.content,
        artifacts: [],
        timestamp: m.timestamp,
        status: 'running',
      };
      n.calls.push(call);
      cur.timeline.push(call);
    } else if (m.kind === 'result') {
      const target = m.from || m.template || 'worker';
      const n = getW(target, m.template, 'done');
      let call = [...n.calls].reverse().find((c) => c.status === 'running') ?? n.calls[n.calls.length - 1];
      if (!call) {
        seq += 1;
        call = { seq, from: m.to || 'Leader', to: target, prompt: '', artifacts: [], timestamp: m.timestamp, status: 'done' };
        n.calls.push(call);
        cur.timeline.push(call);
      }
      call.status = 'done';
      call.response = m.content;
      call.durationMs = m.duration_ms;
      call.artifacts = m.artifacts ?? [];
      call.finishedAt = m.timestamp;
      n.status = n.calls.some((c) => c.status === 'running') ? 'running' : 'done';
      n.totalDurationMs += m.duration_ms ?? 0;
      (m.artifacts ?? []).forEach((a) => { if (!n.artifacts.some((x) => x.key === a.key)) n.artifacts.push(a); });
    } else if (m.kind === 'error') {
      const n = wMap.get(m.from || '');
      if (n) {
        n.status = 'error';
        const call = [...n.calls].reverse().find((c) => c.status === 'running') ?? n.calls[n.calls.length - 1];
        if (call) {
          call.status = 'error';
          call.error = m.content;
          call.finishedAt = m.timestamp;
        }
      } else {
        cur.errorMsg = m;
      }
    } else if (m.kind === 'summary') {
      cur.summaryMsg = m;
    } else if (m.kind === 'note' && m.from !== 'system') {
      cur.notes.push(m);
    }
  }
  flush();
  return runs;
}

const STATE_TONE: Record<NodeState, 'slate' | 'amber' | 'emerald' | 'red'> = { idle: 'slate', running: 'amber', done: 'emerald', error: 'red' };

function edgeStroke(state: NodeState): string {
  if (state === 'running') return '#f59e0b';
  if (state === 'done') return '#10b981';
  if (state === 'error') return '#ef4444';
  return '#cbd5e1';
}

export function CollabFlowGraph({ team, sessionKey, board, templates, running, elapsedSec, viewMode: controlledViewMode, onViewModeChange, onOpenDebug, onPreviewArtifact }: {
  team: AgentTeam;
  sessionKey?: string;
  board: TeamBoardMessage[];
  templates: AgentTemplate[];
  running: boolean;
  elapsedSec: number;
  viewMode?: 'topology' | 'timeline';
  onViewModeChange?: (mode: 'topology' | 'timeline') => void;
  onOpenDebug: (taskName: string) => void;
  onPreviewArtifact: (item: { key: string; filename: string; downloadPath: string }) => void;
}) {
  const { lang, t } = useI18n();
  const stateLabel: Record<NodeState, string> = {
    idle: t('待命', 'Idle'),
    running: t('执行中', 'Running'),
    done: t('已完成', 'Done'),
    error: t('异常', 'Error'),
  };
  const runs = useMemo(
    () => buildRuns(board, t('来自调试台 / 外部调用的协作', 'Collaboration triggered from Debug Console / External API')),
    [board, t],
  );
  const [selectedRunIdx, setSelectedRunIdx] = useState<number | null>(null);
  const [selectedNode, setSelectedNode] = useState<SelectedNode>(null);
  const [localViewMode, setLocalViewMode] = useState<'topology' | 'timeline'>('topology');
  const viewMode = controlledViewMode ?? localViewMode;
  const setViewMode = (mode: 'topology' | 'timeline') => {
    if (onViewModeChange) onViewModeChange(mode);
    else setLocalViewMode(mode);
  };
  const [expandedSeq, setExpandedSeq] = useState<number | null>(null);
  useEffect(() => {
    setSelectedRunIdx(null);
    setSelectedNode(null);
    setExpandedSeq(null);
  }, [team.id, sessionKey]);

  const activeRun = runs.length ? runs[selectedRunIdx != null && selectedRunIdx < runs.length ? selectedRunIdx : runs.length - 1] : null;
  const runInProgress = running && (!activeRun || activeRun.index === runs.length);
  const isSmart = team.mode === 'smart_agent' || Boolean(team.leader_agent_id);
  const invokedWorkers = useMemo(() => activeRun?.workers ?? [], [activeRun]);

  const candTpls = useMemo(() => {
    const allow = team.allowed_templates?.length ? team.allowed_templates : null;
    return templates.filter((tpl) => tpl.id !== 'cli-json' && tpl.id !== 'acp' && (!allow || allow.includes(tpl.id))).slice(0, 4);
  }, [templates, team.allowed_templates]);

  // Combine actively invoked workers with standby team members (smart_agent) or candidate templates (when idle)
  const displayWorkers = useMemo<WorkerNode[]>(() => {
    if (invokedWorkers.length > 0) {
      if (!isSmart) return invokedWorkers;
      const invokedSet = new Set(invokedWorkers.map((w) => w.taskName.toLowerCase()));
      const standbyMembers: WorkerNode[] = (team.member_agents ?? [])
        .filter((m) => !invokedSet.has(m.name.toLowerCase()) && !invokedSet.has(m.id.toLowerCase()))
        .map((m) => ({
          taskName: m.name, template: 'smart-agent', status: 'idle', calls: [], totalDurationMs: 0, artifacts: [],
          standby: true, online: m.online, description: m.description,
        }));
      return [...invokedWorkers, ...standbyMembers];
    }
    if (isSmart && (team.member_agents ?? []).length > 0) {
      return (team.member_agents ?? []).map((m) => ({
        taskName: m.name, template: 'smart-agent', status: 'idle', calls: [], totalDurationMs: 0, artifacts: [],
        standby: true, online: m.online, description: m.description,
      }));
    }
    return candTpls.map((tpl) => ({
      taskName: localizeTemplate(tpl, lang).name.split(' (')[0], template: tpl.id, status: 'idle', calls: [], totalDurationMs: 0, artifacts: [], standby: true,
    }));
  }, [invokedWorkers, isSmart, team.member_agents, candTpls, lang]);

  const activeCall = useMemo(() => {
    if (!runInProgress || !activeRun) return null;
    return [...activeRun.timeline].reverse().find((c) => c.status === 'running') ?? null;
  }, [runInProgress, activeRun]);

  const doneWorkerCnt = invokedWorkers.filter((w) => w.status === 'done').length;
  const runningWorkerCnt = invokedWorkers.filter((w) => w.status === 'running').length;
  const totalCalls = invokedWorkers.reduce((s, w) => s + w.calls.length, 0);

  const leaderState: NodeState = runInProgress ? 'running' : activeRun?.errorMsg ? 'error' : activeRun?.summaryMsg ? 'done' : 'idle';
  const isSummarizing = runInProgress && invokedWorkers.length > 0 && runningWorkerCnt === 0;
  const summaryState: NodeState = activeRun?.summaryMsg ? 'done' : activeRun?.errorMsg ? 'error' : isSummarizing ? 'running' : 'idle';
  const inspectedWorker = selectedNode?.kind === 'worker' ? displayWorkers.find((w) => w.taskName === selectedNode.taskName) || null : null;

  // Measure worker row centers relative to workersColRef using getBoundingClientRect()
  // (immune to CSS offsetParent quirks) for pixel-accurate curved SVG Bezier fan-out / fan-in connectors.
  const workersColRef = useRef<HTMLDivElement | null>(null);
  const workerItemRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const [layout, setLayout] = useState<{ height: number; centers: number[] }>({ height: 180, centers: [90] });

  const measureLayout = useCallback(() => {
    const col = workersColRef.current;
    if (!col) return;
    workerItemRefs.current.length = displayWorkers.length;
    const colRect = col.getBoundingClientRect();
    const h = Math.max(Math.round(colRect.height), 120);
    const centers = displayWorkers.map((_, i) => {
      const el = workerItemRefs.current[i];
      if (!el) return h / 2;
      const r = el.getBoundingClientRect();
      const y = r.top - colRect.top + r.height / 2;
      return Math.max(12, Math.min(h - 12, y));
    });
    setLayout((prev) => {
      if (prev.height === h && prev.centers.length === centers.length && prev.centers.every((v, idx) => Math.abs(v - centers[idx]) < 1)) {
        return prev;
      }
      return { height: h, centers: centers.length ? centers : [h / 2] };
    });
  }, [displayWorkers]);

  useLayoutEffect(() => {
    if (viewMode !== 'topology') return;
    measureLayout();
    const raf = window.requestAnimationFrame(() => measureLayout());
    return () => window.cancelAnimationFrame(raf);
  }, [viewMode, measureLayout, activeRun, running]);

  useEffect(() => {
    if (viewMode !== 'topology' || !workersColRef.current || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => measureLayout());
    ro.observe(workersColRef.current);
    return () => ro.disconnect();
  }, [viewMode, measureLayout]);

  // 4-stage pipeline status for the top progress stepper
  const stages: { id: number; title: string; sub: string; state: NodeState }[] = [
    {
      id: 1,
      title: t('下发目标', 'Dispatch Goal'),
      sub: activeRun ? formatTime(activeRun.goalMsg.timestamp, lang) : t('等待输入', 'Awaiting input'),
      state: activeRun ? 'done' : runInProgress ? 'running' : 'idle',
    },
    {
      id: 2,
      title: isSmart ? t('统筹拆分', 'Plan & Orchestrate') : t('Leader 规划', 'Leader Planning'),
      sub: team.leader_agent_name || team.leader_task,
      state: activeRun?.summaryMsg ? 'done' : activeRun?.errorMsg ? 'error' : runInProgress && invokedWorkers.length === 0 ? 'running' : invokedWorkers.length > 0 ? 'done' : 'idle',
    },
    {
      id: 3,
      title: t('成员协作执行', 'Member Execution'),
      sub: invokedWorkers.length
        ? runningWorkerCnt > 0
          ? t('{done}/{total} 完成 · {running} 执行中', '{done}/{total} done · {running} running', { done: doneWorkerCnt, total: invokedWorkers.length, running: runningWorkerCnt })
          : t('{workers} 成员 · {calls} 次委派', '{workers} members · {calls} calls', { workers: invokedWorkers.length, calls: totalCalls })
        : activeRun?.summaryMsg
          ? t('Leader 直接完成', 'Completed by Leader')
          : t('{count} 个成员就绪', '{count} members ready', { count: displayWorkers.length }),
      state: runningWorkerCnt > 0 ? 'running' : invokedWorkers.some((w) => w.status === 'error') ? 'error' : invokedWorkers.length > 0 || Boolean(activeRun?.summaryMsg) ? 'done' : 'idle',
    },
    {
      id: 4,
      title: t('汇总与交付', 'Summarize & Deliver'),
      sub: activeRun?.summaryMsg
        ? t('{count} 产物{dur}', '{count} artifacts{dur}', { count: activeRun.artifacts.length, dur: activeRun.summaryMsg.duration_ms ? ` · ${(activeRun.summaryMsg.duration_ms / 1000).toFixed(1)}s` : '' })
        : activeRun?.errorMsg
          ? t('执行异常', 'Execution Error')
          : isSummarizing
            ? t('汇总中 · {sec}s', 'Summarizing · {sec}s', { sec: elapsedSec })
            : runInProgress
              ? (runningWorkerCnt > 0 ? t('等待成员回传', 'Awaiting results') : t('等待规划完成', 'Awaiting plan'))
              : t('等待汇总', 'Pending summary'),
      state: summaryState,
    },
  ];

  const renderArtifacts = (list: ArtifactInfo[]) => (
    <div className="flex flex-wrap gap-2">
      {list.map((art) => (
        <div key={art.key} className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-[11px] dark:border-zinc-700 dark:bg-zinc-900">
          <span className="font-mono font-medium">{art.filename}</span>
          <span className="text-slate-400">{formatBytes(art.size)}</span>
          <button type="button" onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })} className="text-blue-600 hover:underline dark:text-blue-400"><Eye className="inline h-3 w-3" /> {t('预览', 'Preview')}</button>
          <a href={artifactDownloadURL(art.download_path)} download title={t('下载', 'Download')} className="text-slate-500 hover:text-slate-800 dark:hover:text-zinc-200"><Download className="h-3 w-3" /></a>
        </div>
      ))}
    </div>
  );

  return (
    <div className={`${CLS.card} overflow-hidden`}>
      {/* Header bar with view switcher, round picker, and status pill */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 dark:border-zinc-800">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="flex items-center gap-1.5 text-xs font-semibold">
            <Layers className="h-4 w-4 text-blue-600 dark:text-blue-400" />
            {t('协作流程', 'Collab Flow')}
          </div>
          <div className="inline-flex rounded-lg border border-slate-200 bg-slate-100 p-0.5 text-[11px] dark:border-zinc-800 dark:bg-zinc-950">
            <button type="button" onClick={() => setViewMode('topology')} className={`inline-flex items-center gap-1 rounded-md px-2.5 py-0.5 font-medium transition ${viewMode === 'topology' ? 'bg-white text-slate-900 shadow-xs dark:bg-zinc-800 dark:text-zinc-100' : 'text-slate-500 hover:text-slate-700 dark:hover:text-zinc-300'}`}>
              <GitBranch className="h-3 w-3" /> {t('拓扑视图', 'Topology')}
            </button>
            <button type="button" onClick={() => setViewMode('timeline')} className={`inline-flex items-center gap-1 rounded-md px-2.5 py-0.5 font-medium transition ${viewMode === 'timeline' ? 'bg-white text-slate-900 shadow-xs dark:bg-zinc-800 dark:text-zinc-100' : 'text-slate-500 hover:text-slate-700 dark:hover:text-zinc-300'}`}>
              <ListTree className="h-3 w-3" /> {t('时序链路', 'Timeline')}{activeRun?.timeline.length ? ` · ${activeRun.timeline.length}` : ''}
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {runs.length > 1 && (
            <div className="inline-flex rounded-lg border border-slate-200 bg-slate-100 p-0.5 text-[11px] dark:border-zinc-800 dark:bg-zinc-950">
              {runs.map((r, idx) => (
                <button key={r.index} type="button" onClick={() => { setSelectedRunIdx(idx); setSelectedNode(null); setExpandedSeq(null); }} className={`rounded-md px-2 py-0.5 font-medium transition ${activeRun?.index === r.index ? 'bg-white text-slate-900 shadow-xs dark:bg-zinc-800 dark:text-zinc-100' : 'text-slate-500'}`}>
                  {t('第 {idx} 轮', 'Round {idx}', { idx: r.index })}
                </button>
              ))}
            </div>
          )}
          {runInProgress ? (
            <Badge tone="amber"><Loader2 className="h-3 w-3 animate-spin" /> {t('协作执行中 ({sec}s)', 'Running ({sec}s)', { sec: elapsedSec })}</Badge>
          ) : activeRun?.errorMsg ? (
            <Badge tone="red"><AlertCircle className="h-3 w-3" /> {t('执行异常', 'Error')}</Badge>
          ) : activeRun?.summaryMsg ? (
            <Badge tone="emerald"><CheckCircle2 className="h-3 w-3" /> {t('已完成 · {workers} 成员 · {calls} 次委派 · {artifacts} 产物', 'Done · {workers} members · {calls} calls · {artifacts} artifacts', { workers: invokedWorkers.length, calls: totalCalls, artifacts: activeRun.artifacts.length })}</Badge>
          ) : (
            <Badge>{t('待命就绪 · 点击节点可查详情', 'Ready · Click any node to inspect')}</Badge>
          )}
        </div>
      </div>

      {/* 4-Stage Pipeline Progress Ribbon */}
      <div className="grid grid-cols-2 gap-2 border-b border-slate-200/80 bg-white px-4 py-2.5 sm:grid-cols-4 dark:border-zinc-800 dark:bg-zinc-900/70">
        {stages.map((st, idx) => {
          const isRunning = st.state === 'running';
          const isDone = st.state === 'done';
          const isErr = st.state === 'error';
          return (
            <div key={st.id} className={`relative flex items-center gap-2.5 rounded-lg border px-2.5 py-2 transition ${isRunning ? 'border-amber-300 bg-amber-50/70 dark:border-amber-500/40 dark:bg-amber-500/10' : isDone ? 'border-emerald-200/90 bg-emerald-50/40 dark:border-emerald-500/25 dark:bg-emerald-500/5' : isErr ? 'border-red-200 bg-red-50/60 dark:border-red-500/30 dark:bg-red-500/10' : 'border-slate-200/70 bg-slate-50/60 dark:border-zinc-800 dark:bg-zinc-950/40'}`}>
              <span className={`grid h-6 w-6 shrink-0 place-items-center rounded-full text-[11px] font-bold ${isRunning ? 'bg-amber-500 text-white' : isDone ? 'bg-emerald-600 text-white' : isErr ? 'bg-red-500 text-white' : 'bg-slate-200 text-slate-600 dark:bg-zinc-800 dark:text-zinc-400'}`}>
                {isRunning ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : isDone ? <CheckCircle2 className="h-3.5 w-3.5" /> : isErr ? <AlertCircle className="h-3.5 w-3.5" /> : st.id}
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex items-center justify-between gap-1 text-[11.5px] font-semibold">
                  <span className="truncate">{st.title}</span>
                  {idx < stages.length - 1 && <ArrowRight className="hidden h-3 w-3 shrink-0 text-slate-300 sm:inline dark:text-zinc-700" />}
                </div>
                <div className="truncate text-[10.5px] text-slate-500 dark:text-zinc-400">{st.sub}</div>
              </div>
            </div>
          );
        })}
      </div>

      {/* Live Execution Ticker while running */}
      {runInProgress && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-amber-200/80 bg-amber-50/80 px-4 py-2 text-[11.5px] text-amber-900 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-200">
          <div className="flex min-w-0 items-center gap-2">
            <Activity className="h-3.5 w-3.5 shrink-0 animate-pulse text-amber-600 dark:text-amber-400" />
            {activeCall ? (
              <span className="truncate">
                {t('正在委派', 'Delegating')} <span className="font-mono font-semibold">#{activeCall.seq}</span>{t('：', ': ')}
                <span className="font-semibold">{activeCall.from}</span> → <span className="font-semibold">{activeCall.to}</span>
                {activeCall.prompt ? <span className="ml-1.5 text-amber-700 dark:text-amber-300/80">{t('「{text}」', '"{text}"', { text: `${activeCall.prompt.slice(0, 72)}${activeCall.prompt.length > 72 ? '…' : ''}` })}</span> : null}
              </span>
            ) : isSummarizing ? (
              <span>
                {t('成员已回传，', 'Members reported back; ')}<span className="font-semibold">{team.leader_agent_name || team.leader_task}</span>{t(' 正在汇总最终结果…', ' is summarizing the final result…')}
              </span>
            ) : (
              <span>
                <span className="font-semibold">{team.leader_agent_name || team.leader_task}</span>{t(' 正在分析目标并规划协作拆分…', ' is analyzing the goal and planning tasks…')}
              </span>
            )}
          </div>
          <span className="shrink-0 font-mono text-[11px] font-medium">{t('实时刷新中 · {sec}s', 'Live · {sec}s', { sec: elapsedSec })}</span>
        </div>
      )}

      {/* VIEW 1: Curved SVG Branching Topology Graph */}
      {viewMode === 'topology' ? (
        <div className="overflow-x-auto bg-slate-50/80 px-5 py-6 dark:bg-zinc-950/80" style={{ backgroundImage: 'radial-gradient(rgba(148,163,184,0.22) 1px, transparent 1px)', backgroundSize: '18px 18px' }}>
          <div className="mx-auto flex min-w-[920px] items-center justify-center">
            {/* 1. Goal Node */}
            <button type="button" onClick={() => setSelectedNode(selectedNode?.kind === 'goal' ? null : { kind: 'goal' })}
              className={`group relative flex w-[178px] shrink-0 flex-col rounded-xl border bg-white p-3.5 text-left shadow-xs transition hover:-translate-y-0.5 hover:border-blue-400 hover:shadow-sm dark:bg-zinc-900 ${selectedNode?.kind === 'goal' ? 'border-blue-600 ring-2 ring-blue-500/25' : activeRun ? 'border-blue-200 dark:border-blue-500/40' : 'border-dashed border-slate-300 dark:border-zinc-700'}`}>
              <div className="flex items-center justify-between gap-1.5">
                <span className="inline-flex items-center gap-1.5 text-[11px] font-semibold text-blue-700 dark:text-blue-400"><Flag className="h-3.5 w-3.5" /> {t('任务目标', 'Goal')}</span>
                <Badge tone={activeRun ? 'blue' : 'slate'}>{activeRun ? `R${activeRun.index}` : t('输入', 'Input')}</Badge>
              </div>
              <p className="mt-2 line-clamp-3 text-[11.5px] leading-relaxed text-slate-600 dark:text-zinc-300">{activeRun ? activeRun.goalMsg.content : t('在下方输入目标并点击运行', 'Enter a goal below and click Run')}</p>
              {activeRun && <div className="mt-2 font-mono text-[10px] text-slate-400">{formatTime(activeRun.goalMsg.timestamp, lang)}</div>}
            </button>

            {/* Connector: Goal -> Leader */}
            <StraightEdge state={runInProgress && !invokedWorkers.length ? 'running' : activeRun ? 'done' : 'idle'} label={t('下发', 'Dispatch')} />

            {/* 2. Leader Node */}
            <button type="button" onClick={() => setSelectedNode(selectedNode?.kind === 'leader' ? null : { kind: 'leader' })}
              className={`group relative flex w-[212px] shrink-0 flex-col rounded-xl border bg-white p-3.5 text-left shadow-xs transition hover:-translate-y-0.5 hover:border-indigo-400 hover:shadow-sm dark:bg-zinc-900 ${selectedNode?.kind === 'leader' ? 'border-blue-600 ring-2 ring-blue-500/25' : leaderState === 'running' ? 'border-amber-400 ring-2 ring-amber-400/25' : leaderState === 'done' ? 'border-emerald-300 dark:border-emerald-500/40' : leaderState === 'error' ? 'border-red-300' : 'border-slate-200 dark:border-zinc-700'}`}>
              <div className="flex items-center justify-between gap-1.5">
                <span className="inline-flex items-center gap-1.5 text-[11px] font-semibold text-indigo-700 dark:text-indigo-400"><Cpu className="h-3.5 w-3.5" /> {isSmart ? t('统筹智能体', 'Coordinator') : t('Leader 节点', 'Leader')}</span>
                <StatusDot state={leaderState} online={team.leader_online} />
              </div>
              <div className="mt-2 truncate font-mono text-xs font-semibold text-slate-900 dark:text-zinc-100">{team.leader_agent_name || team.leader_task}</div>
              <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                <Badge tone="violet">{runnerDisplayName(team.leader_runner, lang)}</Badge>
                <Badge tone={STATE_TONE[leaderState]}>{leaderState === 'idle' ? (team.leader_online ? t('在线', 'Online') : t('休眠', 'Suspended')) : stateLabel[leaderState]}</Badge>
              </div>
              {team.workspace_name && <div className="mt-2 truncate font-mono text-[10px] text-blue-600 dark:text-blue-400">WS: {team.workspace_name}</div>}
              {totalCalls > 0 && <div className="mt-1.5 font-mono text-[10px] text-slate-500">{t('已派发 {count} 次协作任务', 'Dispatched {count} tasks', { count: totalCalls })}</div>}
            </button>

            {/* Curved SVG Fan-Out: Leader -> Each Worker */}
            <BranchFanSVG
              direction="out"
              height={layout.height}
              centers={layout.centers}
              workers={displayWorkers}
              label={totalCalls > 0 ? t('派单 ×{count}', 'Assign ×{count}', { count: totalCalls }) : t('派单', 'Assign')}
            />

            {/* 3. Workers Column */}
            <div ref={workersColRef} className="relative flex w-[286px] shrink-0 flex-col gap-2.5">
              {displayWorkers.map((w, idx) => {
                const sel = selectedNode?.kind === 'worker' && selectedNode.taskName === w.taskName;
                const latestCall = w.calls[w.calls.length - 1];
                const previewText = latestCall?.error || latestCall?.response || latestCall?.prompt || w.description || '';
                const previewTone = latestCall?.error ? 'error' : latestCall?.response ? 'result' : latestCall?.prompt ? 'prompt' : '';
                const previewKind = previewTone === 'error' ? t('异常', 'Error') : previewTone === 'result' ? t('回传', 'Result') : previewTone === 'prompt' ? t('指令', 'Prompt') : '';
                return (
                  <button
                    key={w.taskName}
                    ref={(el) => { workerItemRefs.current[idx] = el; }}
                    type="button"
                    onClick={() => setSelectedNode(sel ? null : { kind: 'worker', taskName: w.taskName })}
                    className={`relative flex flex-col rounded-xl border p-3 text-left transition hover:-translate-y-0.5 hover:shadow-sm ${w.standby ? 'border-dashed border-slate-300 bg-white/75 opacity-80 hover:opacity-100 dark:border-zinc-700 dark:bg-zinc-900/60' : 'bg-white shadow-xs dark:bg-zinc-900'} ${sel ? 'border-blue-600 opacity-100 ring-2 ring-blue-500/25' : w.status === 'running' ? 'border-amber-400 ring-2 ring-amber-400/25' : w.status === 'error' ? 'border-red-300 dark:border-red-500/50' : w.status === 'done' ? 'border-emerald-300/90 dark:border-emerald-500/40' : ''}`}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <div className="flex min-w-0 items-center gap-1.5">
                        {isSmart ? <Bot className="h-3.5 w-3.5 shrink-0 text-indigo-500" /> : <Cpu className="h-3.5 w-3.5 shrink-0 text-violet-500" />}
                        <span className="truncate font-mono text-xs font-semibold text-slate-900 dark:text-zinc-100">{w.taskName}</span>
                      </div>
                      <div className="flex shrink-0 items-center gap-1">
                        {w.calls.map((c) => (
                          <span key={c.seq} className={`rounded px-1 py-0.5 font-mono text-[9.5px] font-bold ${c.status === 'running' ? 'bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300' : c.status === 'error' ? 'bg-red-100 text-red-700 dark:bg-red-500/20 dark:text-red-300' : 'bg-blue-50 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300'}`}>#{c.seq}</span>
                        ))}
                        <StatusDot state={w.status} online={w.online} />
                      </div>
                    </div>

                    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[10.5px]">
                      {w.template && w.template !== w.taskName ? (
                        <Badge tone={w.standby ? 'slate' : 'blue'}>{runnerDisplayName(w.template, lang)}</Badge>
                      ) : (
                        <Badge tone="slate">{isSmart ? t('成员应用', 'Member App') : t('子实例', 'Sub-Agent')}</Badge>
                      )}
                      <Badge tone={STATE_TONE[w.status]}>{w.standby ? (w.online ? t('在线待命', 'Standby (Online)') : t('待命', 'Standby')) : stateLabel[w.status]}</Badge>
                      {w.calls.length > 1 && <Badge tone="violet">{t('{count} 次任务', '{count} tasks', { count: w.calls.length })}</Badge>}
                      {w.artifacts.length > 0 && <Badge tone="emerald"><Box className="h-2.5 w-2.5" />{t('{count} 产物', '{count} artifacts', { count: w.artifacts.length })}</Badge>}
                      {w.totalDurationMs > 0 && <span className="inline-flex items-center gap-0.5 font-mono text-slate-500"><Clock className="h-2.5 w-2.5" />{formatDuration(w.totalDurationMs)}</span>}
                    </div>

                    {previewText && (
                      <div className="mt-2 line-clamp-2 rounded-md bg-slate-50/90 px-2 py-1 text-[10.5px] leading-snug text-slate-600 dark:bg-zinc-950/70 dark:text-zinc-400">
                        {previewKind && <span className={`mr-1 font-semibold ${previewTone === 'error' ? 'text-red-600' : previewTone === 'result' ? 'text-emerald-600 dark:text-emerald-400' : 'text-violet-600 dark:text-violet-400'}`}>{previewKind}:</span>}
                        {previewText}
                      </div>
                    )}
                  </button>
                );
              })}
            </div>

            {/* Curved SVG Fan-In: Each Worker -> Output */}
            <BranchFanSVG
              direction="in"
              height={layout.height}
              centers={layout.centers}
              workers={displayWorkers}
              label={activeRun?.finalArtifacts.length ? t('交付 ×{count}', 'Deliverables ×{count}', { count: activeRun.finalArtifacts.length }) : t('回传汇总', 'Aggregate')}
            />

            {/* 4. Summary / Output Node */}
            <button type="button" onClick={() => setSelectedNode(selectedNode?.kind === 'summary' ? null : { kind: 'summary' })}
              className={`group relative flex w-[202px] shrink-0 flex-col rounded-xl border bg-white p-3.5 text-left shadow-xs transition hover:-translate-y-0.5 hover:border-emerald-400 hover:shadow-sm dark:bg-zinc-900 ${selectedNode?.kind === 'summary' ? 'border-blue-600 ring-2 ring-blue-500/25' : summaryState === 'done' ? 'border-emerald-300 dark:border-emerald-500/40' : summaryState === 'running' ? 'border-amber-400 ring-2 ring-amber-400/25' : summaryState === 'error' ? 'border-red-300' : 'border-dashed border-slate-300 dark:border-zinc-700'}`}>
              <div className="flex items-center justify-between gap-1.5">
                <span className="inline-flex items-center gap-1.5 text-[11px] font-semibold text-emerald-700 dark:text-emerald-400"><Sparkles className="h-3.5 w-3.5" /> {t('汇总输出', 'Summary')}</span>
                <StatusDot state={summaryState} />
              </div>
              <div className="mt-2 text-[11.5px] leading-relaxed text-slate-600 dark:text-zinc-300">
                {activeRun?.summaryMsg ? (
                  <>
                    <div className="line-clamp-3">{activeRun.summaryMsg.content}</div>
                    <div className="mt-2 flex items-center justify-between border-t border-slate-100 pt-1.5 font-mono text-[10px] text-slate-500 dark:border-zinc-800">
                      <span>
                        {t('最终产物: {count}', 'Deliverables: {count}', { count: activeRun.finalArtifacts.length })}
                        {activeRun.intermediateArtifacts.length > 0 ? t(' (+{n} 中间)', ' (+{n} intermediate)', { n: activeRun.intermediateArtifacts.length }) : ''}
                      </span>
                      {activeRun.summaryMsg.duration_ms ? <span>{formatDuration(activeRun.summaryMsg.duration_ms)}</span> : null}
                    </div>
                  </>
                ) : activeRun?.errorMsg ? (
                  <span className="line-clamp-3 text-red-600 dark:text-red-400">{activeRun.errorMsg.content}</span>
                ) : isSummarizing ? (
                  <span className="text-amber-600 dark:text-amber-400">{t('正在汇总输出…', 'Summarizing output…')}</span>
                ) : runInProgress ? (
                  <span className="text-slate-400">{t('等待成员执行完毕…', 'Waiting for members…')}</span>
                ) : (
                  <span className="text-slate-400">{t('暂无输出', 'No output yet')}</span>
                )}
              </div>
            </button>
          </div>
        </div>
      ) : (
        /* VIEW 2: Chronological Execution Timeline / Sequence Trace */
        <div className="bg-slate-50/60 px-5 py-4 dark:bg-zinc-950/60">
          {!activeRun ? (
            <div className="py-10 text-center text-xs text-slate-400">{t('运行协作任务后，这里会按时间顺序展示每一次 Agent 派单、耗时与回传结果。', 'After running a collaboration task, each agent delegation, duration, and result will appear here in order.')}</div>
          ) : (
            <div className="relative space-y-3 pl-5 before:absolute before:top-3 before:bottom-3 before:left-[9px] before:w-0.5 before:bg-slate-200 dark:before:bg-zinc-800">
              {/* Goal entry */}
              <div className="relative rounded-xl border border-blue-200/80 bg-white p-3 text-xs shadow-2xs dark:border-blue-500/30 dark:bg-zinc-900">
                <span className="absolute -left-[20px] top-3.5 grid h-4 w-4 place-items-center rounded-full bg-blue-600 text-[9px] font-bold text-white">0</span>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-1.5 font-semibold text-blue-700 dark:text-blue-400">
                    <Flag className="h-3.5 w-3.5" /> {t('下发目标', 'Dispatch Goal')}
                    <span className="font-mono text-[11px] font-normal text-slate-500">{t('用户', 'User')} → {team.leader_agent_name || team.leader_task}</span>
                  </div>
                  <span className="font-mono text-[10.5px] text-slate-400">{formatTime(activeRun.goalMsg.timestamp, lang)}</span>
                </div>
                <p className="mt-1.5 whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-[11.5px] leading-relaxed text-slate-700 dark:text-zinc-300">{activeRun.goalMsg.content}</p>
              </div>

              {/* Chronological Delegation Hops */}
              {activeRun.timeline.map((step) => {
                const open = expandedSeq === step.seq;
                return (
                  <div key={step.seq} className={`relative rounded-xl border bg-white p-3 text-xs shadow-2xs transition dark:bg-zinc-900 ${step.status === 'running' ? 'border-amber-300 ring-1 ring-amber-300/40 dark:border-amber-500/40' : step.status === 'error' ? 'border-red-300 dark:border-red-500/40' : 'border-slate-200 dark:border-zinc-800'}`}>
                    <span className={`absolute -left-[20px] top-3.5 grid h-4 w-4 place-items-center rounded-full font-mono text-[9px] font-bold text-white ${step.status === 'running' ? 'bg-amber-500' : step.status === 'error' ? 'bg-red-500' : 'bg-emerald-600'}`}>
                      {step.seq}
                    </span>
                    <button type="button" onClick={() => setExpandedSeq(open ? null : step.seq)} className="flex w-full flex-wrap items-center justify-between gap-2 text-left">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone="violet">{t('派单 #{seq}', 'Call #{seq}', { seq: step.seq })}</Badge>
                        <span className="font-mono text-[11.5px] font-semibold">{step.from}</span>
                        <ArrowRight className="h-3.5 w-3.5 text-slate-400" />
                        <span className="font-mono text-[11.5px] font-semibold text-blue-700 dark:text-blue-400">{step.to}</span>
                        <Badge tone={STATE_TONE[step.status]}>{stateLabel[step.status]}</Badge>
                        {step.artifacts.length > 0 && <Badge tone="emerald">{t('{count} 产物', '{count} artifacts', { count: step.artifacts.length })}</Badge>}
                      </div>
                      <div className="flex items-center gap-2 font-mono text-[10.5px] text-slate-400">
                        {step.durationMs ? <span className="font-semibold text-slate-600 dark:text-zinc-300">{formatDuration(step.durationMs)}</span> : step.status === 'running' ? <span className="text-amber-600">{t('运行中…', 'Running…')}</span> : null}
                        <span>{formatTime(step.timestamp, lang)}</span>
                        <span className="text-blue-600 dark:text-blue-400">{open ? t('收起', 'Collapse') : t('展开', 'Expand')}</span>
                      </div>
                    </button>

                    {!open ? (
                      <div className="mt-2 grid grid-cols-1 gap-2 text-[11px] md:grid-cols-2">
                        <div className="truncate rounded-md bg-slate-50 px-2 py-1 text-slate-600 dark:bg-zinc-950 dark:text-zinc-400"><span className="mr-1 font-semibold text-violet-600 dark:text-violet-400">{t('指令:', 'Prompt:')}</span>{step.prompt || t('(无)', '(none)')}</div>
                        <div className="truncate rounded-md bg-slate-50 px-2 py-1 text-slate-600 dark:bg-zinc-950 dark:text-zinc-400"><span className={`mr-1 font-semibold ${step.error ? 'text-red-600' : 'text-emerald-600 dark:text-emerald-400'}`}>{step.error ? t('异常:', 'Error:') : t('回传:', 'Result:')}</span>{step.error || step.response || t('执行中…', 'Running…')}</div>
                      </div>
                    ) : (
                      <div className="mt-2.5 space-y-2.5 border-t border-slate-100 pt-2.5 dark:border-zinc-800">
                        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                          <div className="min-w-0 rounded-lg border border-slate-200 bg-slate-50/70 p-2.5 dark:border-zinc-800 dark:bg-zinc-950">
                            <div className="mb-1 text-[10.5px] font-semibold text-violet-600 dark:text-violet-400">{t('派单指令', 'Delegated Prompt')}</div>
                            <div className="max-h-48 overflow-y-auto whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-[11.5px] leading-relaxed text-slate-700 dark:text-zinc-300">{step.prompt || t('(无)', '(none)')}</div>
                          </div>
                          <div className="min-w-0 rounded-lg border border-slate-200 bg-slate-50/70 p-2.5 dark:border-zinc-800 dark:bg-zinc-950">
                            <div className="mb-1 text-[10.5px] font-semibold text-emerald-600 dark:text-emerald-400">{t('回传结果', 'Returned Result')}</div>
                            <div className="max-h-48 overflow-y-auto break-words [overflow-wrap:anywhere] text-[11.5px] leading-relaxed text-slate-700 dark:text-zinc-300">
                              {step.error ? <span className="text-red-600">{step.error}</span> : step.response ? <MarkdownView content={step.response} /> : <span className="text-amber-600">{t('执行中…', 'Running…')}</span>}
                            </div>
                          </div>
                        </div>
                        {step.artifacts.length > 0 && renderArtifacts(step.artifacts)}
                      </div>
                    )}
                  </div>
                );
              })}

              {/* Summary / Error entry */}
              {(activeRun.summaryMsg || activeRun.errorMsg) && (
                <div className={`relative rounded-xl border bg-white p-3 text-xs shadow-2xs dark:bg-zinc-900 ${activeRun.errorMsg ? 'border-red-300 dark:border-red-500/40' : 'border-emerald-300/80 dark:border-emerald-500/35'}`}>
                  <span className={`absolute -left-[20px] top-3.5 grid h-4 w-4 place-items-center rounded-full text-white ${activeRun.errorMsg ? 'bg-red-500' : 'bg-emerald-600'}`}>
                    {activeRun.errorMsg ? <AlertCircle className="h-2.5 w-2.5" /> : <CheckCircle2 className="h-2.5 w-2.5" />}
                  </span>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className={`inline-flex items-center gap-1.5 font-semibold ${activeRun.errorMsg ? 'text-red-600' : 'text-emerald-700 dark:text-emerald-400'}`}>
                      <Sparkles className="h-3.5 w-3.5" /> {activeRun.errorMsg ? t('执行失败', 'Execution Failed') : t('最终汇总输出', 'Final Summary')}
                    </span>
                    <span className="font-mono text-[10.5px] text-slate-400">
                      {activeRun.summaryMsg?.duration_ms ? `${formatDuration(activeRun.summaryMsg.duration_ms)} · ` : ''}
                      {formatTime((activeRun.summaryMsg || activeRun.errorMsg)!.timestamp, lang)}
                    </span>
                  </div>
                  <div className="mt-2 max-h-44 overflow-y-auto text-[11.5px] leading-relaxed text-slate-700 dark:text-zinc-300">
                    {activeRun.errorMsg ? activeRun.errorMsg.content : <MarkdownView content={activeRun.summaryMsg!.content} />}
                  </div>
                  {activeRun.artifacts.length > 0 && <div className="mt-2.5 border-t border-slate-100 pt-2 dark:border-zinc-800">{renderArtifacts(activeRun.artifacts)}</div>}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* Node Inspector Drawer */}
      {selectedNode && viewMode === 'topology' && (
        <div className="space-y-3 border-t border-slate-200 bg-slate-50/90 px-5 py-4 text-xs dark:border-zinc-800 dark:bg-zinc-950/90">
          {selectedNode.kind === 'goal' && (
            <>
              <div className="flex justify-between"><span className="font-semibold text-blue-700 dark:text-blue-400">{t('任务目标', 'Goal')}</span><button type="button" onClick={() => setSelectedNode(null)} className="text-[11px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">{t('收起', 'Close')}</button></div>
              <p className="whitespace-pre-wrap break-words [overflow-wrap:anywhere] rounded-lg border border-slate-200 bg-white p-3 leading-relaxed text-slate-700 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300">{activeRun ? activeRun.goalMsg.content : t('尚未下发任务目标', 'No goal dispatched yet')}</p>
            </>
          )}
          {selectedNode.kind === 'leader' && (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <div className="font-semibold">{t('{role}：{name}（{runner}）', '{role}: {name} ({runner})', { role: isSmart ? t('统筹智能体', 'Coordinator') : 'Leader', name: team.leader_agent_name || team.leader_task, runner: runnerDisplayName(team.leader_runner, lang) })}</div>
                <div className="mt-0.5 text-[11.5px] text-slate-500">{t('状态：{status} · 网关：{gw}{ws} · 上限：{sub} 子实例 / {calls} 次委派', 'Status: {status} · Gateway: {gw}{ws} · Limits: {sub} sub-agents / {calls} calls', { status: team.leader_online ? t('在线', 'Online') : t('休眠', 'Suspended'), gw: team.gateway_name, ws: team.workspace_name ? t(' · 工作区：{ws}', ' · Workspace: {ws}', { ws: team.workspace_name }) : '', sub: team.max_subagents, calls: team.max_calls })}</div>
              </div>
              <div className="flex items-center gap-2">
                <Btn size="xs" onClick={() => onOpenDebug(team.leader_task)}><Terminal className="h-3.5 w-3.5" /> {t('打开调试台', 'Open Debug Console')}</Btn>
                <button type="button" onClick={() => setSelectedNode(null)} className="text-[11px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">{t('收起', 'Close')}</button>
              </div>
            </div>
          )}
          {selectedNode.kind === 'worker' && inspectedWorker && (
            <>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold text-violet-700 dark:text-violet-300">{t('{role}：{name}', '{role}: {name}', { role: isSmart ? t('成员应用', 'Member App') : t('子实例', 'Sub-Agent'), name: inspectedWorker.taskName })}</span>
                  {inspectedWorker.template && inspectedWorker.template !== inspectedWorker.taskName && (
                    <Badge tone="blue">{runnerDisplayName(inspectedWorker.template, lang)}</Badge>
                  )}
                  <Badge tone={STATE_TONE[inspectedWorker.status]}>{inspectedWorker.standby ? t('待命', 'Standby') : stateLabel[inspectedWorker.status]}</Badge>
                  {inspectedWorker.totalDurationMs > 0 && <span className="font-mono text-[11px] text-slate-500">{t('累计耗时 {dur}', 'Total {dur}', { dur: formatDuration(inspectedWorker.totalDurationMs) })}</span>}
                </div>
                <div className="flex items-center gap-2">
                  {!isSmart && !inspectedWorker.standby && <Btn size="xs" onClick={() => onOpenDebug(inspectedWorker.taskName)}><Terminal className="h-3.5 w-3.5" /> {t('调试', 'Debug')}</Btn>}
                  <button type="button" onClick={() => setSelectedNode(null)} className="text-[11px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">{t('收起', 'Close')}</button>
                </div>
              </div>
              {inspectedWorker.calls.length === 0 ? (
                <div className="rounded-lg border border-dashed border-slate-300 bg-white/80 p-3 text-[11.5px] text-slate-500 dark:border-zinc-700 dark:bg-zinc-900">
                  {t('本轮尚未向该成员派单。', 'No tasks delegated to this member in this round.')}{inspectedWorker.description ? t('职责说明：{desc}', ' Role: {desc}', { desc: inspectedWorker.description }) : ''}
                </div>
              ) : inspectedWorker.calls.map((c) => (
                <div key={c.seq} className="rounded-lg border border-slate-200 bg-white p-3 dark:border-zinc-800 dark:bg-zinc-900">
                  <div className="mb-2 flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 pb-1.5 text-[11px] dark:border-zinc-800">
                    <div className="flex items-center gap-1.5">
                      <Badge tone="violet">{t('派单 #{seq}', 'Call #{seq}', { seq: c.seq })}</Badge>
                      <span className="font-mono text-slate-500">{c.from} → {c.to}</span>
                      <Badge tone={STATE_TONE[c.status]}>{stateLabel[c.status]}</Badge>
                    </div>
                    <span className="font-mono text-slate-400">{c.durationMs ? `${formatDuration(c.durationMs)} · ` : ''}{formatTime(c.timestamp, lang)}</span>
                  </div>
                  <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                    <div className="min-w-0">
                      <div className="mb-1 text-[10.5px] font-semibold text-slate-500">{t('指令内容', 'Prompt')}</div>
                      <div className="max-h-40 overflow-y-auto whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-[11.5px] leading-relaxed text-slate-700 dark:text-zinc-300">{c.prompt || t('(无)', '(none)')}</div>
                    </div>
                    <div className="min-w-0 border-t border-slate-100 pt-2 md:border-t-0 md:border-l md:pt-0 md:pl-3 dark:border-zinc-800">
                      <div className="mb-1 text-[10.5px] font-semibold text-emerald-600 dark:text-emerald-400">{t('回传结果', 'Result')}</div>
                      <div className="max-h-40 overflow-y-auto break-words [overflow-wrap:anywhere] text-[11.5px] leading-relaxed text-slate-700 dark:text-zinc-300">
                        {c.error ? <span className="text-red-600">{c.error}</span> : c.response ? <MarkdownView content={c.response} /> : <span className="text-amber-600">{t('执行中…', 'Running…')}</span>}
                      </div>
                    </div>
                  </div>
                </div>
              ))}
              {inspectedWorker.artifacts.length > 0 && <div className="flex flex-wrap items-center gap-2"><span className="text-[11px] font-medium text-slate-500">{t('产物：', 'Artifacts:')}</span>{renderArtifacts(inspectedWorker.artifacts)}</div>}
            </>
          )}
          {selectedNode.kind === 'summary' && (
            <>
              <div className="flex justify-between">
                <span className="font-semibold text-emerald-700 dark:text-emerald-400">
                  {t('汇总输出与最终产物（{count}）', 'Summary & Deliverables ({count})', { count: activeRun?.finalArtifacts.length ?? 0 })}
                </span>
                <button type="button" onClick={() => setSelectedNode(null)} className="text-[11px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">{t('收起', 'Close')}</button>
              </div>
              {activeRun?.finalArtifacts.length ? renderArtifacts(activeRun.finalArtifacts) : null}
              {activeRun?.intermediateArtifacts.length ? (
                <details className="rounded-lg border border-slate-200/80 bg-white/80 px-3 py-2 text-[11px] dark:border-zinc-800 dark:bg-zinc-900/80">
                  <summary className="cursor-pointer font-medium text-slate-500 select-none hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200">
                    {t('中间产物（{count}，来自子 Agent）', 'Intermediate Artifacts ({count}, from sub-agents)', { count: activeRun.intermediateArtifacts.length })}
                  </summary>
                  <div className="mt-2">{renderArtifacts(activeRun.intermediateArtifacts)}</div>
                </details>
              ) : null}
              {activeRun?.summaryMsg && <div className="max-h-56 overflow-y-auto rounded-lg border border-slate-200 bg-white p-3.5 text-[11.5px] leading-relaxed text-slate-700 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300"><MarkdownView content={activeRun.summaryMsg.content} /></div>}
            </>
          )}
        </div>
      )}
    </div>
  );
}

function StatusDot({ state, online }: { state: NodeState; online?: boolean }) {
  if (state === 'running') return <Loader2 className="h-3.5 w-3.5 animate-spin text-amber-500" />;
  if (state === 'done') return <CheckCircle2 className="h-3.5 w-3.5 text-emerald-500" />;
  if (state === 'error') return <AlertCircle className="h-3.5 w-3.5 text-red-500" />;
  if (online) return <PlayCircle className="h-3.5 w-3.5 text-emerald-500" />;
  return <span className="h-2 w-2 rounded-full bg-slate-300 dark:bg-zinc-600" />;
}

function StraightEdge({ state, label }: { state: NodeState; label: string }) {
  const stroke = edgeStroke(state);
  const animated = state === 'running';
  return (
    <div className="flex w-[58px] shrink-0 flex-col items-center gap-1 select-none">
      <span className="whitespace-nowrap rounded-full border border-slate-200/80 bg-white px-2 py-0.5 text-[10px] font-medium text-slate-600 shadow-2xs dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300">{label}</span>
      <svg width="56" height="16" viewBox="0 0 56 16" fill="none" aria-hidden="true">
        <line x1="2" y1="8" x2="46" y2="8" stroke={stroke} strokeWidth="2.2" strokeDasharray={state === 'idle' ? '4 4' : undefined} className={animated ? 'collab-edge-animated' : undefined} />
        <path d="M44 3.5 L53 8 L44 12.5 Z" fill={stroke} />
      </svg>
    </div>
  );
}

function BranchFanSVG({ direction, height, centers, workers, label }: {
  direction: 'out' | 'in';
  height: number;
  centers: number[];
  workers: WorkerNode[];
  label: string;
}) {
  const W = 86;
  const H = Math.max(height, 120);
  const midY = H / 2;

  return (
    <div className="relative shrink-0 select-none" style={{ width: W, height: H }}>
      <span className="pointer-events-none absolute top-1/2 left-1/2 z-10 -translate-x-1/2 -translate-y-1/2 whitespace-nowrap rounded-full border border-slate-200/90 bg-white/95 px-2 py-0.5 text-[10px] font-semibold text-slate-600 shadow-2xs dark:border-zinc-700 dark:bg-zinc-900/95 dark:text-zinc-300">
        {label}
      </span>
      <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} fill="none" className="block overflow-visible" aria-hidden="true">
        {workers.map((w, idx) => {
          const y = centers[idx] ?? midY;
          // Outbound edge (Leader -> Worker) pulses amber while worker runs;
          // Inbound edge (Worker -> Summary) stays calm idle dashed until worker actually finishes or errors.
          const st: NodeState = w.standby ? 'idle' : direction === 'in' && w.status === 'running' ? 'idle' : w.status;
          const stroke = edgeStroke(st);
          const animated = st === 'running';
          const dashed = st === 'idle';
          const d = direction === 'out'
            ? `M 2 ${midY} C ${W * 0.48} ${midY}, ${W * 0.52} ${y}, ${W - 8} ${y}`
            : `M 2 ${y} C ${W * 0.48} ${y}, ${W * 0.52} ${midY}, ${W - 8} ${midY}`;
          const arrowTipY = direction === 'out' ? y : midY;
          return (
            <g key={w.taskName}>
              <path
                d={d}
                stroke={stroke}
                strokeWidth={st === 'idle' ? 1.5 : 2.2}
                strokeOpacity={st === 'idle' ? 0.7 : 0.95}
                strokeDasharray={dashed ? '4 4' : undefined}
                className={animated ? 'collab-edge-animated' : undefined}
              />
              <path d={`M ${W - 10} ${arrowTipY - 4} L ${W - 2} ${arrowTipY} L ${W - 10} ${arrowTipY + 4} Z`} fill={stroke} opacity={st === 'idle' ? 0.7 : 1} />
            </g>
          );
        })}
      </svg>
    </div>
  );
}
