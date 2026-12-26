import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle, ArrowDown, ArrowRight, Check, CheckCircle2, Cpu, Download, ExternalLink, Eye,
  MessageSquare, RefreshCw, Send, ShieldAlert, Skull, Square, X,
} from 'lucide-react';
import { artifactDownloadURL, hubAPI } from '../lib/api';
import { formatTime, runnerDisplayName } from '../lib/format';
import { useI18n, type TranslateFn } from '../lib/i18n';
import type { ModelConfig, SwarmMemberView, SwarmPost, SwarmSnapshot } from '../types/api';
import { MarkdownView } from './MarkdownView';
import { SwarmMentionGraph } from './SwarmMentionGraph';
import { memberDotClass } from './SwarmStatusStrip';
import { Badge, Btn, CLS, Select } from './ui';

export type SwarmTab = 'overview' | 'board' | 'members' | 'graph';

function memberStateLabel(state: string, t: TranslateFn): string {
  switch (String(state || '')) {
    case 'working': return t('运行中', 'Working');
    case 'starting': return t('启动中', 'Starting');
    case 'blocked': return t('需要你', 'Needs you');
    case 'waiting': return t('等待中', 'Waiting');
    case 'stopped': return t('已休眠', 'Stopped');
    case 'killed': return t('已终止', 'Killed');
    default: return state || t('等待中', 'Waiting');
  }
}

function postKindLabel(kind: string, t: TranslateFn): string {
  switch (kind) {
    case 'goal': return t('目标', 'Goal');
    case 'brief': return t('派单', 'Brief');
    case 'done': return t('完成', 'Done');
    case 'stall': return t('停滞', 'Stall');
    case 'nudge': return t('提醒', 'Nudge');
    case 'error': return t('异常', 'Error');
    case 'system': return t('系统', 'System');
    default: return '';
  }
}

interface TreeRow { member: SwarmMemberView; depth: number }

function buildMemberTree(members: SwarmMemberView[]): TreeRow[] {
  const byName = new Map(members.map((m) => [m.name, m]));
  const kids = new Map<string, SwarmMemberView[]>();
  const roots: SwarmMemberView[] = [];
  const killed: SwarmMemberView[] = [];
  for (const m of members) {
    if (m.state === 'killed') killed.push(m);
    else if (m.role === 'coordinator' || !m.parent || !byName.has(m.parent)) roots.push(m);
    else {
      const list = kids.get(m.parent) ?? [];
      list.push(m);
      kids.set(m.parent, list);
    }
  }
  roots.sort((a, b) => (a.role === 'coordinator' ? -1 : b.role === 'coordinator' ? 1 : 0));
  const seen = new Set<string>();
  const out: TreeRow[] = [];
  const walk = (m: SwarmMemberView, d: number) => {
    if (seen.has(m.name)) return;
    seen.add(m.name);
    out.push({ member: m, depth: d });
    for (const k of kids.get(m.name) ?? []) walk(k, d + 1);
  };
  for (const r of roots) walk(r, r.role === 'coordinator' ? 0 : 1);
  for (const k of killed) out.push({ member: k, depth: 0 });
  return out;
}

function MemberAvatar({ name, isCoord, isYou }: { name: string; isCoord?: boolean; isYou?: boolean }) {
  const ch = isYou ? 'Y' : (name.slice(0, 1) || '?').toUpperCase();
  return (
    <span
      className={`grid h-6 w-6 shrink-0 place-items-center rounded-full text-[11px] font-semibold ${
        isYou
          ? 'bg-blue-600 text-white dark:bg-blue-500'
          : isCoord
            ? 'bg-slate-900 text-white dark:bg-zinc-100 dark:text-zinc-900'
            : 'bg-slate-200 text-slate-700 dark:bg-zinc-800 dark:text-zinc-200'
      }`}
    >
      {ch}
    </span>
  );
}

function BoardPostBody({ content }: { content: string }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const isLong = content.length > 720 || content.split('\n').length > 12;
  return (
    <div className="min-w-0">
      <div className={`relative leading-relaxed text-slate-700 dark:text-zinc-300 ${isLong && !expanded ? 'max-h-52 overflow-hidden' : ''}`}>
        <MarkdownView content={content} />
        {isLong && !expanded && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-t from-white via-white/80 to-transparent dark:from-zinc-900 dark:via-zinc-900/80" />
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

function samePostTargets(a: SwarmPost, b: SwarmPost): boolean {
  if (Boolean(a.all) !== Boolean(b.all)) return false;
  const ta = a.to ?? [];
  const tb = b.to ?? [];
  if (ta.length !== tb.length) return false;
  return ta.every((x, i) => x === tb[i]);
}

function BoardPostArtifacts({
  artifacts,
  onPreviewArtifact,
}: {
  artifacts: NonNullable<SwarmPost['artifacts']>;
  onPreviewArtifact: (item: { key: string; filename: string; downloadPath: string }) => void;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const valid = artifacts.filter((a) => a.filename || a.key);
  if (!valid.length) return null;
  const shown = valid.length <= 3 || expanded ? valid : valid.slice(0, 2);
  return (
    <>
      {shown.map((art, aIdx) => (
        <div key={art.key || `${art.filename}-${aIdx}`} className="inline-flex max-w-full items-center gap-1.5 rounded-md border border-slate-200 bg-white px-2 py-0.5 text-[11px] dark:border-zinc-700 dark:bg-zinc-900">
          <span className="truncate font-mono">{art.filename || art.key}</span>
          {art.download_path && (
            <>
              <button type="button" onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })} className="text-blue-600">
                <Eye className="h-3 w-3" />
              </button>
              <a href={artifactDownloadURL(art.download_path)} download className="text-slate-500">
                <Download className="h-3 w-3" />
              </a>
            </>
          )}
        </div>
      ))}
      {valid.length > 3 && (
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="rounded-md bg-slate-100 px-2 py-0.5 text-[11px] font-medium text-blue-600 hover:bg-slate-200 dark:bg-zinc-800 dark:text-blue-400"
        >
          {expanded ? t('收起文件', 'Collapse') : t('+{n} 份文件', '+{n} more files', { n: valid.length - 2 })}
        </button>
      )}
    </>
  );
}

export function SwarmWorkspace({
  open,
  onClose,
  snapshot,
  models,
  activeTab,
  onTabChange,
  onRefreshSnapshot,
  onSelectMemberChat,
  onOpenExternalChat,
  onPreviewArtifact,
  onNotify,
}: {
  open: boolean;
  onClose: () => void;
  snapshot: SwarmSnapshot;
  models: ModelConfig[];
  activeTab: SwarmTab;
  onTabChange: (tab: SwarmTab) => void;
  onRefreshSnapshot: () => Promise<void> | void;
  onSelectMemberChat: (memberName: string) => void;
  onOpenExternalChat: (taskName: string, sessionID: string) => void;
  onPreviewArtifact: (item: { key: string; filename: string; downloadPath: string }) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const swarm = snapshot.swarm;
  const members = snapshot.members ?? [];
  const posts = snapshot.posts ?? [];
  const channels = snapshot.channels ?? [{ name: 'main' }];
  const plan = snapshot.plan ?? null;

  const [channelFilter, setChannelFilter] = useState<string>('all');
  const [postChannel, setPostChannel] = useState('main');
  const [draft, setDraft] = useState('');
  const [posting, setPosting] = useState(false);
  const [highlightSeq, setHighlightSeq] = useState<number | null>(null);
  const [armedAction, setArmedAction] = useState<{ key: string; at: number } | null>(null);
  const [switchingMember, setSwitchingMember] = useState<string | null>(null);
  const [switchModelID, setSwitchModelID] = useState('');
  const [decidingApproval, setDecidingApproval] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [hasNewBelow, setHasNewBelow] = useState(false);

  const boardRef = useRef<HTMLDivElement | null>(null);
  const stickBottomRef = useRef(true);
  const prevPostCountRef = useRef(posts.length);
  const imeComposingRef = useRef(false);
  const imeEndedAtRef = useRef(0);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose(); };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (!armedAction) return;
    const id = window.setTimeout(() => setArmedAction(null), 3200);
    return () => window.clearTimeout(id);
  }, [armedAction]);

  const workers = useMemo(
    () => members.filter((m) => m.role !== 'coordinator' && m.state !== 'killed'),
    [members],
  );
  const doneWorkers = useMemo(() => workers.filter((m) => m.done).length, [workers]);
  const memberTree = useMemo(() => buildMemberTree(members), [members]);

  const openAskPosts = useMemo(() => {
    const askSet = new Set(swarm?.asks ?? []);
    return posts.filter((p) => askSet.has(p.seq));
  }, [posts, swarm?.asks]);

  const filteredPosts = useMemo(() => {
    if (channelFilter === 'all') return posts;
    return posts.filter((p) => (p.channel || 'main') === channelFilter);
  }, [posts, channelFilter]);

  const workingMembers = useMemo(
    () => members.filter((m) => m.state === 'working' || m.state === 'starting'),
    [members],
  );

  // When opening panel or switching to Board, re-pin to latest posts.
  useEffect(() => {
    if (!open || activeTab !== 'board') return;
    stickBottomRef.current = true;
    setHasNewBelow(false);
    const id = window.requestAnimationFrame(() => {
      const el = boardRef.current;
      if (el) el.scrollTop = el.scrollHeight;
    });
    return () => window.cancelAnimationFrame(id);
  }, [open, activeTab, channelFilter]);

  useEffect(() => {
    const prevCount = prevPostCountRef.current;
    prevPostCountRef.current = filteredPosts.length;
    if (!open || activeTab !== 'board') return;
    const el = boardRef.current;
    if (!el) return;
    if (stickBottomRef.current) {
      el.scrollTop = el.scrollHeight;
      setHasNewBelow(false);
    } else if (filteredPosts.length > prevCount) {
      setHasNewBelow(true);
    }
  }, [filteredPosts.length, workingMembers.length, open, activeTab]);

  const planSections = useMemo(() => {
    const byName = new Map(workers.map((w) => [w.name, w]));
    const placed = new Set<string>();
    const out: Array<{ id: string; title: string; goal?: string; members: SwarmMemberView[] }> = [];
    if (plan?.threads?.length) {
      plan.threads.forEach((th, idx) => {
        const list: SwarmMemberView[] = [];
        for (const raw of th.tasks ?? []) {
          const name = raw.replace(/^@/, '').toLowerCase();
          const m = byName.get(name);
          if (m && !placed.has(m.name)) {
            placed.add(m.name);
            list.push(m);
          }
          for (const w of workers) {
            if (w.group === name && !placed.has(w.name)) {
              placed.add(w.name);
              list.push(w);
            }
          }
        }
        if (list.length > 0) {
          out.push({ id: th.id || String(idx), title: th.title || t('任务组 {n}', 'Thread {n}', { n: idx + 1 }), goal: th.goal, members: list });
        }
      });
    }
    const rest = workers.filter((w) => !placed.has(w.name));
    if (rest.length > 0) {
      out.push({ id: 'other', title: out.length > 0 ? t('其他成员', 'Other') : t('任务分配', 'Tasks'), members: rest });
    }
    return out;
  }, [plan, workers, t]);

  const jumpToPost = useCallback((seq: number) => {
    onTabChange('board');
    setChannelFilter('all');
    setHighlightSeq(seq);
    window.setTimeout(() => {
      document.getElementById(`swarm-post-${seq}`)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }, 60);
    window.setTimeout(() => setHighlightSeq((cur) => (cur === seq ? null : cur)), 2400);
  }, [onTabChange]);

  const replyToAgent = useCallback((agentName: string) => {
    onTabChange('board');
    setDraft((prev) => {
      const prefix = `@${agentName} `;
      return prev.startsWith(prefix) ? prev : `${prefix}${prev}`;
    });
  }, [onTabChange]);

  const handlePost = async () => {
    if (!swarm || !draft.trim() || posting) return;
    setPosting(true);
    try {
      await hubAPI.postSwarm({
        swarm_id: swarm.id,
        text: draft.trim(),
        channel: postChannel === 'main' ? undefined : postChannel,
      });
      setDraft('');
      stickBottomRef.current = true;
      await onRefreshSnapshot();
    } catch (err) {
      onNotify(t('发送失败: {err}', 'Post failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setPosting(false);
    }
  };

  const handleEndSwarm = async () => {
    if (!swarm) return;
    if (armedAction?.key !== 'end') {
      setArmedAction({ key: 'end', at: Date.now() });
      return;
    }
    setArmedAction(null);
    try {
      await hubAPI.endSwarm(swarm.id);
      onNotify(t('已结束协作', 'Collaboration ended'), 'ok');
      await onRefreshSnapshot();
    } catch (err) {
      onNotify(t('结束失败: {err}', 'Failed to end swarm: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const handleKillMember = async (memberName: string) => {
    if (!swarm) return;
    const key = `kill:${memberName}`;
    if (armedAction?.key !== key) {
      setArmedAction({ key, at: Date.now() });
      return;
    }
    setArmedAction(null);
    try {
      await hubAPI.killSwarmMember(swarm.id, memberName);
      onNotify(t('已终止 @{name}', 'Killed @{name}', { name: memberName }), 'ok');
      await onRefreshSnapshot();
    } catch (err) {
      onNotify(t('终止失败: {err}', 'Kill failed: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const handleSwitchModel = async (memberName: string) => {
    if (!swarm || !switchModelID) return;
    try {
      const mc = models.find((m) => m.id === switchModelID);
      await hubAPI.switchSwarmMemberModel(swarm.id, memberName, {
        model_config_id: switchModelID,
        model: mc?.model_id,
      });
      onNotify(t('已切换 @{name} 的模型', 'Switched model for @{name}', { name: memberName }), 'ok');
      setSwitchingMember(null);
      await onRefreshSnapshot();
    } catch (err) {
      onNotify(t('切换模型失败: {err}', 'Model switch failed: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const handleDecideApproval = async (approvalID: string, approved: boolean) => {
    setDecidingApproval(approvalID);
    try {
      await hubAPI.decideApproval(approvalID, approved);
      onNotify(approved ? t('已批准工具执行', 'Approved tool call') : t('已拒绝工具执行', 'Rejected tool call'), 'ok');
      await onRefreshSnapshot();
    } catch (err) {
      onNotify(t('审批处理失败: {err}', 'Approval action failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setDecidingApproval(null);
    }
  };

  if (!open || !swarm) return null;

  const needsYouCount = openAskPosts.length + (swarm.blocked?.length ?? 0);
  const workingCount = (swarm.counts?.working ?? 0) + (swarm.counts?.starting ?? 0);
  const waitingCount = swarm.counts?.waiting ?? 0;
  const blockedCount = swarm.counts?.blocked ?? 0;
  const stoppedCount = swarm.counts?.stopped ?? 0;
  const progressPct = swarm.done ? 100 : workers.length > 0 ? Math.round((doneWorkers / workers.length) * 100) : 0;
  const openChannels = channels.filter((c) => !c.archived);

  const handleManualRefresh = async () => {
    setRefreshing(true);
    try { await onRefreshSnapshot(); } finally { setRefreshing(false); }
  };

  const tabItems: Array<{ id: SwarmTab; label: string; count?: number }> = [
    { id: 'overview', label: t('概览', 'Overview') },
    { id: 'board', label: t('消息板', 'Board'), count: needsYouCount > 0 ? needsYouCount : undefined },
    { id: 'members', label: t('成员', 'Members') },
    { id: 'graph', label: t('关系图', 'Graph') },
  ];

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/35 p-4 backdrop-blur-[3px] dark:bg-black/55"
      onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={swarm.title}
        className="flex h-[min(82vh,680px)] w-full max-w-[900px] flex-col overflow-hidden rounded-2xl border border-slate-200/80 bg-white shadow-2xl dark:border-zinc-700/80 dark:bg-zinc-900"
      >
        {/* Alma-style panel header with monochrome segmented control */}
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-slate-200/80 px-5 py-3.5 dark:border-zinc-800">
          <div className="min-w-0">
            <h2 className="truncate text-[15px] font-semibold text-slate-900 dark:text-zinc-100">{swarm.title}</h2>
            <div className="mt-0.5 flex items-center gap-2 text-[11.5px] text-slate-500 dark:text-zinc-400">
              <span>
                {t('{w} 个成员 · {p} 条发言 · {t}', '{w} workers · {p} posts · since {t}', {
                  w: workers.length,
                  p: snapshot.total ?? posts.length,
                  t: formatTime(swarm.created_at, lang),
                })}
              </span>
              {!swarm.done && (
                <span className="inline-flex items-center gap-1 rounded-full bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300">
                  <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500" />
                  {t('实时同步', 'Live')}
                </span>
              )}
            </div>
          </div>

          <div className="flex items-center gap-2">
            <div className="inline-flex items-center rounded-xl bg-slate-100/90 p-0.5 dark:bg-zinc-800/90">
              {tabItems.map((item) => {
                const active = activeTab === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => onTabChange(item.id)}
                    className={`rounded-[9px] px-3 py-1 text-xs font-medium transition ${
                      active
                        ? 'bg-white text-slate-900 shadow-2xs dark:bg-zinc-700 dark:text-zinc-100'
                        : 'text-slate-500 hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                    }`}
                  >
                    {item.label}
                    {item.count ? ` · ${item.count}` : ''}
                  </button>
                );
              })}
            </div>

            <button
              type="button"
              onClick={() => void handleManualRefresh()}
              aria-label={t('刷新协作状态', 'Refresh collaboration')}
              title={t('刷新', 'Refresh')}
              className="grid h-7 w-7 place-items-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} />
            </button>

            <button
              type="button"
              onClick={onClose}
              aria-label={t('关闭面板', 'Close panel')}
              className="grid h-7 w-7 place-items-center rounded-lg text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Body */}
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === 'overview' && (
            <div className="flex-1 space-y-5 overflow-y-auto px-6 py-5">
              <div>
                <h3 className="text-lg font-semibold text-slate-900 dark:text-zinc-100">
                  {plan?.goal?.title || swarm.title}
                </h3>
                {plan?.goal?.line && (
                  <p className="mt-1 text-xs leading-relaxed text-slate-500 dark:text-zinc-400">{plan.goal.line}</p>
                )}
              </div>

              {swarm.done && (
                <div className="flex items-start gap-2.5 rounded-xl bg-slate-100/80 p-3.5 text-xs dark:bg-zinc-800/70">
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-slate-900 dark:text-zinc-100" />
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="font-semibold text-slate-900 dark:text-zinc-100">{t('已完成', 'Finished')}</div>
                    {swarm.done.summary && <MarkdownView content={swarm.done.summary} />}
                  </div>
                </div>
              )}

              {needsYouCount > 0 && (
                <div className="space-y-2 rounded-xl border border-blue-200 bg-blue-50/70 p-3.5 text-xs dark:border-blue-500/30 dark:bg-blue-500/10">
                  <div className="flex items-center gap-1.5 font-semibold text-blue-700 dark:text-blue-300">
                    <AlertCircle className="h-3.5 w-3.5" />
                    {t('需要你处理', 'Needs you')}
                  </div>
                  {(swarm.blocked ?? []).map((b) => (
                    <div key={b.approval_id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-white px-3 py-2 shadow-2xs dark:bg-zinc-900">
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5 font-medium text-slate-900 dark:text-zinc-100">
                          <ShieldAlert className="h-3.5 w-3.5 text-blue-600" />
                          <span className="font-mono">@{b.member_name}</span>
                          <span className="font-mono text-[11px] text-slate-500">{b.tool}</span>
                        </div>
                        {b.summary && <p className="mt-0.5 truncate font-mono text-[11px] text-slate-500">{b.summary}</p>}
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Btn size="xs" variant="primary" disabled={decidingApproval === b.approval_id} onClick={() => void handleDecideApproval(b.approval_id, true)}>
                          <Check className="h-3 w-3" /> {t('批准', 'Approve')}
                        </Btn>
                        <Btn size="xs" variant="danger" disabled={decidingApproval === b.approval_id} onClick={() => void handleDecideApproval(b.approval_id, false)}>
                          <X className="h-3 w-3" /> {t('拒绝', 'Reject')}
                        </Btn>
                      </div>
                    </div>
                  ))}
                  {openAskPosts.map((p) => (
                    <div key={p.seq} className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-white px-3 py-2 shadow-2xs dark:bg-zinc-900">
                      <div className="min-w-0 flex-1 truncate">
                        <span className="mr-1.5 font-mono text-[11px] font-semibold text-blue-600 dark:text-blue-400">#{p.seq} @{p.agent}</span>
                        <span className="text-slate-700 dark:text-zinc-200">{p.text}</span>
                      </div>
                      <Btn size="xs" onClick={() => replyToAgent(p.agent)}>
                        {t('回复', 'Reply')}
                      </Btn>
                    </div>
                  ))}
                </div>
              )}

              <div className="space-y-2.5">
                <div className="flex items-center justify-between text-xs">
                  <span className="font-semibold text-slate-500 dark:text-zinc-400">{t('进度', 'Progress')}</span>
                  <span className="font-mono text-xs tabular-nums text-slate-500 dark:text-zinc-400">
                    {swarm.done
                      ? t('已结案', 'Completed')
                      : workers.length > 0
                        ? t('{done} / {total} 已完成', '{done} of {total} done', { done: doneWorkers, total: workers.length })
                        : t('规划中', 'Planning')}
                  </span>
                </div>
                <div className="h-[5px] w-full overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800">
                  <div
                    className="h-full rounded-full bg-slate-900 transition-all duration-300 dark:bg-zinc-100"
                    style={{ width: `${progressPct}%` }}
                  />
                </div>

                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                  {[
                    { id: 'working', label: t('运行中', 'Working'), val: workingCount, isBlocked: false },
                    { id: 'waiting', label: t('等待中', 'Waiting'), val: waitingCount, isBlocked: false },
                    { id: 'blocked', label: t('需要你', 'Needs you'), val: blockedCount + openAskPosts.length, isBlocked: blockedCount + openAskPosts.length > 0 },
                    { id: 'stopped', label: t('已休眠', 'Stopped'), val: stoppedCount, isBlocked: false },
                  ].map((tile) => (
                    <div
                      key={tile.id}
                      className={`rounded-xl border px-3 py-2.5 ${
                        tile.isBlocked
                          ? 'border-blue-300/70 bg-blue-50/60 dark:border-blue-500/35 dark:bg-blue-500/10'
                          : 'border-slate-200/80 dark:border-zinc-800'
                      }`}
                    >
                      <div className="text-[11px] text-slate-500 dark:text-zinc-400">{tile.label}</div>
                      <div className={`mt-0.5 font-mono text-lg font-semibold tabular-nums ${
                        tile.isBlocked ? 'text-blue-600 dark:text-blue-400' : tile.val > 0 ? 'text-slate-900 dark:text-zinc-100' : 'text-slate-400 dark:text-zinc-600'
                      }`}>
                        {tile.val}
                      </div>
                    </div>
                  ))}
                </div>
              </div>

              {planSections.map((sec) => (
                <div key={sec.id} className="space-y-1">
                  <div className="flex items-center gap-2 px-1 text-xs">
                    <span className="font-semibold text-slate-500 dark:text-zinc-400">{sec.title}</span>
                    {sec.goal && <span className="truncate text-slate-400">{sec.goal}</span>}
                  </div>
                  <div className="space-y-0.5">
                    {sec.members.map((m) => {
                      const taskDesc = plan?.tasks?.[m.name] || m.brief || '';
                      return (
                        <button
                          key={m.name}
                          type="button"
                          onClick={() => { onSelectMemberChat(m.name); onClose(); }}
                          className="flex w-full items-center gap-2.5 rounded-xl px-2.5 py-2 text-left text-xs transition hover:bg-slate-100/80 dark:hover:bg-zinc-800/70"
                        >
                          {m.done ? (
                            <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-slate-900 dark:text-zinc-100" />
                          ) : (
                            <span className={`h-2 w-2 shrink-0 rounded-full ${memberDotClass(m)}`} />
                          )}
                          <span className="shrink-0 font-mono font-semibold text-slate-900 dark:text-zinc-100">{m.name}</span>
                          <span className={`min-w-0 flex-1 truncate ${m.done ? 'text-slate-400' : 'text-slate-500 dark:text-zinc-400'}`}>
                            {(m.state === 'working' && m.activity) ? m.activity : taskDesc || runnerDisplayName(m.runtime || 'builtin-react', lang)}
                          </span>
                          <span className={`shrink-0 text-[11.5px] ${m.state === 'blocked' ? 'font-medium text-blue-600 dark:text-blue-400' : 'text-slate-400'}`}>
                            {swarm.done && m.state === 'waiting' && !m.done ? t('已结束', 'Ended') : memberStateLabel(m.state, t)}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              ))}

              {!swarm.done && (
                <div className="flex justify-end pt-2">
                  <Btn
                    size="xs"
                    variant={armedAction?.key === 'end' ? 'danger' : 'secondary'}
                    onClick={() => void handleEndSwarm()}
                  >
                    <Square className="h-3 w-3" />
                    {armedAction?.key === 'end' ? t('再次点击确认结束', 'Click again to end') : t('结束协作', 'End session')}
                  </Btn>
                </div>
              )}
            </div>
          )}

          {activeTab === 'board' && (
            <div className="flex min-h-0 flex-1 flex-col">
              {openChannels.length > 1 && (
                <div className="flex shrink-0 items-center gap-1.5 border-b border-slate-100 px-5 py-2 text-xs dark:border-zinc-800">
                  {['all', ...openChannels.map((c) => c.name)].map((ch) => {
                    const active = channelFilter === ch;
                    return (
                      <button
                        key={ch}
                        type="button"
                        onClick={() => setChannelFilter(ch)}
                        className={`rounded-full px-2.5 py-0.5 text-[11.5px] font-medium transition ${
                          active
                            ? 'bg-slate-900 text-white dark:bg-zinc-100 dark:text-zinc-900'
                            : 'text-slate-500 hover:bg-slate-100 dark:text-zinc-400 dark:hover:bg-zinc-800'
                        }`}
                      >
                        {ch === 'all' ? t('全部', 'All') : `#${ch}`}
                      </button>
                    );
                  })}
                </div>
              )}

              <div className="relative flex min-h-0 flex-1 flex-col">
                <div
                  ref={boardRef}
                  onScroll={() => {
                    const el = boardRef.current;
                    if (!el) return;
                    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 64;
                    stickBottomRef.current = atBottom;
                    if (atBottom) setHasNewBelow(false);
                  }}
                  className="flex-1 space-y-1 overflow-x-hidden overflow-y-auto px-4 py-3"
                >
                  {!filteredPosts.length ? (
                    <div className="py-16 text-center text-xs text-slate-400">{t('消息板暂无发言', 'Nothing on the board yet')}</div>
                  ) : filteredPosts.map((p: SwarmPost, idx) => {
                    const prev = idx > 0 ? filteredPosts[idx - 1] : null;
                    const grouped = Boolean(
                      prev && prev.agent === p.agent && samePostTargets(prev, p) && !p.kind && !prev.kind &&
                      Math.abs(Date.parse(p.time) - Date.parse(prev.time)) < 120_000,
                    );
                    const mentionsYou = (p.to ?? []).includes('you');
                    const isHighlighted = highlightSeq === p.seq;
                    const kindLbl = postKindLabel(p.kind || '', t);
                    const recipients = p.all ? ['all'] : (p.to ?? []);
                    return (
                      <div
                        key={p.seq}
                        id={`swarm-post-${p.seq}`}
                        className={`flex items-start gap-2.5 rounded-xl px-2.5 py-1.5 text-xs transition ${
                          !grouped ? 'mt-2' : ''
                        } ${
                          isHighlighted
                            ? 'bg-blue-50 ring-1 ring-blue-300 dark:bg-blue-500/15 dark:ring-blue-500/40'
                            : mentionsYou
                              ? 'bg-blue-50/70 dark:bg-blue-500/10'
                              : 'hover:bg-slate-50 dark:hover:bg-zinc-800/40'
                        } ${p.kind === 'stall' || p.kind === 'nudge' || p.kind === 'system' ? 'opacity-80' : ''}`}
                      >
                        <div className="w-6 shrink-0 pt-0.5">
                          {!grouped && <MemberAvatar name={p.agent} isCoord={p.agent === 'coordinator'} isYou={p.agent === 'you'} />}
                        </div>
                        <div className="min-w-0 flex-1">
                          <div className="mb-0.5 flex flex-wrap items-center gap-1.5">
                            {!grouped && (
                              <span className="font-semibold text-slate-900 dark:text-zinc-100">
                                {p.agent === 'you' ? t('你', 'You') : p.agent}
                              </span>
                            )}
                            {!grouped && recipients.length > 0 && (
                              <span className="inline-flex flex-wrap items-center gap-1 text-[11px] text-slate-400">
                                <ArrowRight className="h-3 w-3 shrink-0" />
                                {recipients.map((rec) => (
                                  rec === 'all' || rec === 'you' ? (
                                    <span key={rec} className={`font-mono ${rec === 'you' ? 'font-semibold text-blue-600 dark:text-blue-400' : 'text-slate-500 dark:text-zinc-400'}`}>
                                      @{rec}
                                    </span>
                                  ) : (
                                    <button
                                      key={rec}
                                      type="button"
                                      onClick={() => { onSelectMemberChat(rec); onClose(); }}
                                      className="font-mono text-slate-600 hover:text-blue-600 hover:underline dark:text-zinc-300 dark:hover:text-blue-400"
                                    >
                                      @{rec}
                                    </button>
                                  )
                                ))}
                              </span>
                            )}
                            {kindLbl && (
                              <span className="rounded bg-slate-100 px-1.5 py-0.2 text-[10px] font-medium text-slate-600 dark:bg-zinc-800 dark:text-zinc-300">
                                {kindLbl}
                              </span>
                            )}
                            {p.channel && p.channel !== 'main' && (
                              <span className="font-mono text-[11px] text-slate-400">#{p.channel}</span>
                            )}
                            <span className="font-mono text-[10.5px] text-slate-400">{formatTime(p.time, lang)}</span>
                            <span className="ml-auto font-mono text-[10.5px] text-slate-400/80">#{p.seq}</span>
                          </div>
                          <BoardPostBody content={p.text} />
                          {((p.refs?.length ?? 0) > 0 || (p.artifacts?.length ?? 0) > 0) && (
                            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                              {(p.refs ?? []).map((refSeq) => (
                                <button
                                  key={refSeq}
                                  type="button"
                                  onClick={() => jumpToPost(refSeq)}
                                  className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[10.5px] text-slate-600 hover:text-blue-600 dark:bg-zinc-800 dark:text-zinc-300"
                                >
                                  #{refSeq}
                                </button>
                              ))}
                              <BoardPostArtifacts artifacts={p.artifacts ?? []} onPreviewArtifact={onPreviewArtifact} />
                            </div>
                          )}
                        </div>
                      </div>
                    );
                  })}

                  {/* Live activity indicator for members currently running */}
                  {workingMembers.length > 0 && (
                    <div className="mt-3 space-y-1 rounded-xl border border-slate-200/80 bg-slate-50/80 px-3 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950/60">
                      {workingMembers.map((wm) => (
                        <button
                          key={wm.name}
                          type="button"
                          onClick={() => { onSelectMemberChat(wm.name); onClose(); }}
                          className="flex w-full items-center gap-2 rounded-lg px-1 py-0.5 text-left transition hover:bg-slate-100 dark:hover:bg-zinc-800/70"
                        >
                          <span className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-slate-900 dark:bg-zinc-100" />
                          <span className="shrink-0 font-mono font-semibold text-slate-800 dark:text-zinc-100">@{wm.name}</span>
                          <span className="min-w-0 flex-1 truncate text-[11.5px] text-slate-500 dark:text-zinc-400">
                            {wm.activity || (wm.state === 'starting' ? t('正在启动环境...', 'Starting runtime...') : t('正在处理中...', 'Working...'))}
                          </span>
                        </button>
                      ))}
                    </div>
                  )}
                </div>

                {hasNewBelow && (
                  <button
                    type="button"
                    onClick={() => {
                      const el = boardRef.current;
                      if (el) el.scrollTop = el.scrollHeight;
                      stickBottomRef.current = true;
                      setHasNewBelow(false);
                    }}
                    className="absolute right-5 bottom-3 inline-flex items-center gap-1 rounded-full bg-slate-900 px-3 py-1 text-[11.5px] font-medium text-white shadow-md transition hover:bg-slate-800 dark:bg-zinc-100 dark:text-zinc-900"
                  >
                    <ArrowDown className="h-3 w-3" /> {t('新消息', 'New posts')}
                  </button>
                )}
              </div>

              <div className="shrink-0 border-t border-slate-200/80 px-4 py-3 dark:border-zinc-800">
                <div className="mb-1.5 flex flex-wrap items-center gap-1 text-[11px]">
                  {['coordinator', 'all', ...workers.map((w) => w.name)].slice(0, 10).map((name) => (
                    <button
                      key={name}
                      type="button"
                      onClick={() => setDraft((prev) => `${prev}${prev && !prev.endsWith(' ') ? ' ' : ''}@${name} `)}
                      className="rounded-md bg-slate-100 px-1.5 py-0.5 font-mono text-slate-600 transition hover:bg-slate-200 hover:text-slate-900 dark:bg-zinc-800 dark:text-zinc-300 dark:hover:bg-zinc-700"
                    >
                      @{name}
                    </button>
                  ))}
                </div>
                <div className="flex items-center gap-2">
                  {openChannels.length > 1 && (
                    <div className="w-24 shrink-0">
                      <Select
                        value={postChannel}
                        onChange={setPostChannel}
                        options={openChannels.map((c) => ({ value: c.name, label: `#${c.name}` }))}
                      />
                    </div>
                  )}
                  <input
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    placeholder={t('在消息板发言，使用 @成员 唤醒对应 Agent...', 'Post on the board; @name wakes that member...')}
                    className={`${CLS.input} flex-1`}
                    onCompositionStart={() => { imeComposingRef.current = true; }}
                    onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
                    onKeyDown={(e) => {
                      const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                      if (e.key === 'Enter' && !e.shiftKey && !isIME) { e.preventDefault(); void handlePost(); }
                    }}
                  />
                  <Btn variant="primary" disabled={posting || !draft.trim()} onClick={() => void handlePost()}>
                    <Send className="h-3.5 w-3.5" /> {t('发送', 'Send')}
                  </Btn>
                </div>
              </div>
            </div>
          )}

          {activeTab === 'members' && (
            <div className="flex-1 space-y-1.5 overflow-y-auto px-5 py-4">
              {memberTree.map(({ member: m, depth }) => {
                const isKilled = m.state === 'killed';
                const killKey = `kill:${m.name}`;
                const canSwitchModel = !isKilled && (m.state === 'waiting' || m.state === 'stopped') && models.length > 0;
                return (
                  <div
                    key={m.name}
                    style={{ marginLeft: `${Math.min(depth, 3) * 18}px` }}
                    className={`group rounded-xl border px-3.5 py-2.5 text-xs transition ${
                      isKilled
                        ? 'border-slate-200/60 opacity-55 dark:border-zinc-800/60'
                        : 'border-slate-200/80 hover:border-slate-300 dark:border-zinc-800 dark:hover:border-zinc-700'
                    }`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <button
                        type="button"
                        onClick={() => { onSelectMemberChat(m.name); onClose(); }}
                        className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                      >
                        <span className={`h-2 w-2 shrink-0 rounded-full ${memberDotClass(m)}`} />
                        <span className="font-mono font-semibold text-slate-900 dark:text-zinc-100">@{m.name}</span>
                        {m.done && <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-slate-900 dark:text-zinc-100" />}
                        <span className={`text-[11.5px] ${m.state === 'blocked' ? 'font-medium text-blue-600 dark:text-blue-400' : 'text-slate-500 dark:text-zinc-400'}`}>
                          {memberStateLabel(m.state, t)}
                        </span>
                        <span className="min-w-0 truncate text-slate-400">{m.activity || m.brief || ''}</span>
                      </button>

                      <div className="flex shrink-0 items-center gap-2">
                        <span className="hidden font-mono text-[11px] text-slate-400 sm:inline">
                          {runnerDisplayName(m.runtime || 'builtin-react', lang)}
                          {m.model ? ` · ${m.model}` : ''}
                        </span>
                        <span className="inline-flex items-center gap-1 font-mono text-[11px] text-slate-400">
                          <MessageSquare className="h-3 w-3" />{m.posts}
                        </span>
                        {m.unread > 0 && !isKilled && <Badge mono>{m.unread}</Badge>}
                        {canSwitchModel && (
                          <Btn
                            size="xs"
                            variant="ghost"
                            onClick={() => {
                              if (switchingMember === m.name) setSwitchingMember(null);
                              else { setSwitchingMember(m.name); setSwitchModelID(m.model_config_id || models[0]?.id || ''); }
                            }}
                          >
                            <Cpu className="h-3 w-3" />
                          </Btn>
                        )}
                        <Btn
                          size="xs"
                          variant="ghost"
                          title={t('在会话页中独立打开', 'Open in Sessions')}
                          onClick={() => { onOpenExternalChat(m.task_name, m.session_id); onClose(); }}
                        >
                          <ExternalLink className="h-3 w-3" />
                        </Btn>
                        {m.role !== 'coordinator' && !isKilled && (
                          <Btn
                            size="xs"
                            variant={armedAction?.key === killKey ? 'danger' : 'ghost'}
                            onClick={() => void handleKillMember(m.name)}
                          >
                            <Skull className="h-3 w-3" />
                            {armedAction?.key === killKey ? t('确认', 'Kill') : ''}
                          </Btn>
                        )}
                      </div>
                    </div>

                    {switchingMember === m.name && (
                      <div className="mt-2.5 flex flex-wrap items-center gap-2 border-t border-slate-100 pt-2.5 dark:border-zinc-800">
                        <div className="min-w-[200px] flex-1">
                          <Select
                            value={switchModelID}
                            onChange={setSwitchModelID}
                            options={models.map((mc) => ({
                              value: mc.id,
                              label: `${mc.name} · ${mc.model_id}`,
                              searchText: `${mc.name} ${mc.model_id}`,
                            }))}
                          />
                        </div>
                        <Btn size="xs" variant="primary" onClick={() => void handleSwitchModel(m.name)}>{t('应用', 'Apply')}</Btn>
                        <Btn size="xs" onClick={() => setSwitchingMember(null)}>{t('取消', 'Cancel')}</Btn>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}

          {activeTab === 'graph' && (
            <div className="flex-1 overflow-hidden p-4">
              <SwarmMentionGraph
                snapshot={snapshot}
                onOpenMember={(m) => { onSelectMemberChat(m.name); onClose(); }}
              />
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
