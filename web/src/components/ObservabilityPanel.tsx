import { useCallback, useEffect, useMemo, useState } from 'react';
import { Activity, BarChart3, Clock, Coins, Cpu, ExternalLink, Eye, GitBranch, MessagesSquare, RefreshCw } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AgentRunRecord, GlobalSessionSummary, RunStats } from '../types/api';
import { TraceDrawer, formatCost, formatDuration, formatTokens, sourceMeta, statusMeta } from './TraceDrawer';
import { Badge, Btn, CLS, EmptyState, Pager, SearchInput, Select, Tabs } from './ui';

export type ObsTab = 'overview' | 'traces' | 'lifecycle';
type TimeRange = '24h' | '7d' | '30d' | 'all';
type TrendMetric = 'runs' | 'duration' | 'cost';

function TableSkeletonRows({ rows = 5, cols = 7 }: { rows?: number; cols?: number }) {
  return (
    <div aria-hidden="true" className="divide-y divide-zinc-100 rounded-xl border border-zinc-200/85 bg-white p-4 dark:divide-zinc-800/80 dark:border-zinc-800/90 dark:bg-[#151822]">
      {Array.from({ length: rows }, (_, ri) => (
        <div key={ri} className="grid gap-3 py-2.5" style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}>
          {Array.from({ length: cols }, (_, ci) => (
            <div key={ci} className="h-3.5 w-4/5 animate-pulse rounded-sm bg-zinc-200/75 dark:bg-zinc-800" />
          ))}
        </div>
      ))}
    </div>
  );
}

interface BreakdownRow {
  key: string; title: string; sub?: string; tone: 'indigo' | 'blue';
  total_runs: number; completed_runs: number; avg_duration_ms: number;
  input_tokens: number; output_tokens: number; estimated_cost: number; cost_currency: string;
  onClick: () => void;
}

function BreakdownTable({ heading, colName, rows }: { heading: string; colName: string; rows: BreakdownRow[] }) {
  const { t } = useI18n();
  return (
    <div className="space-y-2.5">
      <h4 className="text-[14px] font-semibold tracking-[-0.015em] text-zinc-900 dark:text-zinc-100">{heading}</h4>
      <div className="overflow-x-auto rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800/90 dark:bg-[#151822]">
        <table className="w-full text-left text-xs">
          <thead className="border-b border-zinc-200/80 bg-[#F7F8FB]/70 dark:border-zinc-800/80 dark:bg-[#12151E]/60">
            <tr>
              <th className={CLS.th}>{colName}</th>
              <th className={`${CLS.th} text-center`}>{t('调用次数', 'Runs')}</th>
              <th className={`${CLS.th} text-center`}>{t('成功率', 'Success Rate')}</th>
              <th className={`${CLS.th} text-center`}>{t('平均耗时', 'Avg Duration')}</th>
              <th className={`${CLS.th} text-center`}>{t('输入 Token', 'Input Tokens')}</th>
              <th className={`${CLS.th} text-center`}>{t('输出 Token', 'Output Tokens')}</th>
              <th className={`${CLS.th} text-center`}>{t('预估费用', 'Est. Cost')}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
            {rows.map((r) => (
              <tr key={r.key} onClick={r.onClick} className={`cursor-pointer transition ${CLS.tr}`}>
                <td className="px-3.5 py-3">
                  <button
                    type="button"
                    onClick={(e) => { e.stopPropagation(); r.onClick(); }}
                    className="inline-flex items-center gap-1.5 rounded text-left font-medium text-zinc-900 hover:text-indigo-600 hover:underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-100 dark:hover:text-indigo-400"
                  >
                    <span>{r.title}</span>
                    {r.sub && <span className="font-mono text-[11px] font-normal text-zinc-500 dark:text-zinc-400">{r.sub}</span>}
                    <ExternalLink className="h-3 w-3 text-zinc-400" />
                  </button>
                </td>
                <td className="px-3.5 py-3 text-center font-mono tabular-nums text-zinc-700 dark:text-zinc-200">{r.total_runs}</td>
                <td className="px-3.5 py-3 text-center font-mono tabular-nums text-emerald-600 dark:text-emerald-400">{r.total_runs > 0 ? ((r.completed_runs / r.total_runs) * 100).toFixed(0) : '0'}%</td>
                <td className="px-3.5 py-3 text-center font-mono tabular-nums text-zinc-700 dark:text-zinc-200">{formatDuration(r.avg_duration_ms)}</td>
                <td className="px-3.5 py-3 text-center font-mono tabular-nums text-zinc-500 dark:text-zinc-400">{formatTokens(r.input_tokens)}</td>
                <td className="px-3.5 py-3 text-center font-mono tabular-nums text-zinc-500 dark:text-zinc-400">{formatTokens(r.output_tokens)}</td>
                <td className="px-3.5 py-3 text-center font-mono font-medium tabular-nums text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

export function ObservabilityPanel({
  actionRevision = 0, taskName, activeTab, onTabChange, hideTabBar = false, onOpenAgent, onOpenSessions, onAnalyzeTrace, onCopy, onNotify,
}: {
  actionRevision?: number; taskName?: string; activeTab?: ObsTab; onTabChange?: (tab: ObsTab) => void; hideTabBar?: boolean;
  onOpenAgent?: (taskName: string) => void;
  onOpenSessions: (task?: string, sessionID?: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
  onCopy?: (text: string) => void; onNotify?: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const isScoped = Boolean(taskName), pageSize = 25;
  const [innerTab, setInnerTab] = useState<ObsTab>('overview'), [range, setRange] = useState<TimeRange>('7d'), [refresh, setRefresh] = useState(0);
  const tab = activeTab ?? innerTab;
  const setTab = (next: ObsTab) => { setInnerTab(next); onTabChange?.(next); };
  const [loadingStats, setLoadingStats] = useState(false), [stats, setStats] = useState<RunStats | null>(null);
  const [runs, setRuns] = useState<AgentRunRecord[]>([]), [runsTotal, setRunsTotal] = useState(0), [runsPage, setRunsPage] = useState(0), [loadingRuns, setLoadingRuns] = useState(false);
  const [agentSessions, setAgentSessions] = useState<GlobalSessionSummary[]>([]), [loadingSessions, setLoadingSessions] = useState(false);
  const [sourceFilter, setSourceFilter] = useState(''), [statusFilter, setStatusFilter] = useState(''), [searchQuery, setSearchQuery] = useState('');
  const [activeTraceRunID, setActiveTraceRunID] = useState<string | null>(null);
  const [trendMetric, setTrendMetric] = useState<TrendMetric>('runs');
  const [activeBucketIdx, setActiveBucketIdx] = useState<number | null>(null);

  const loadStats = useCallback(async () => {
    setLoadingStats(true);
    try { setStats(await hubAPI.getRunStats({ task: taskName, range })); }
    catch (err) { onNotify?.(t('加载统计失败: {err}', 'Failed to load stats: {err}', { err: (err as Error).message }), 'err'); } finally { setLoadingStats(false); }
  }, [taskName, range, onNotify, t]);

  const loadRuns = useCallback(async () => {
    setLoadingRuns(true);
    try {
      const res = await hubAPI.listRuns({
        task: taskName,
        source: sourceFilter || undefined,
        status: statusFilter || undefined,
        q: searchQuery.trim() || undefined,
        root_only: !isScoped && sourceFilter !== 'collab' ? true : undefined,
        limit: pageSize,
        offset: runsPage * pageSize,
      });
      setRuns(res.runs || []); setRunsTotal(res.total || 0);
    } catch (err) { onNotify?.(t('加载调用历史失败: {err}', 'Failed to load runs: {err}', { err: (err as Error).message }), 'err'); } finally { setLoadingRuns(false); }
  }, [isScoped, taskName, sourceFilter, statusFilter, searchQuery, runsPage, onNotify, t]);

  const loadSessions = useCallback(async () => {
    setLoadingSessions(true);
    try {
      const res = await hubAPI.listGlobalSessions({ ...(taskName ? { task: taskName } : {}), limit: 50 });
      setAgentSessions(res.sessions || []);
    } catch (err) {
      onNotify?.(t('加载会话列表失败: {err}', 'Failed to load sessions: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setLoadingSessions(false);
    }
  }, [taskName, onNotify, t]);

  const hasRunningRuns = useMemo(
    () => runs.some((r) => r.status === 'running') || (stats?.running_runs ?? 0) > 0,
    [runs, stats?.running_runs],
  );

  useEffect(() => { void loadStats(); }, [loadStats]);
  useEffect(() => { void loadRuns(); }, [loadRuns]);
  useEffect(() => { void loadSessions(); }, [loadSessions, refresh, actionRevision]);

  useEffect(() => {
    if (!hasRunningRuns) return;
    let alive = true;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      hubAPI.listRuns({
        task: taskName,
        source: sourceFilter || undefined,
        status: statusFilter || undefined,
        q: searchQuery.trim() || undefined,
        root_only: !isScoped && sourceFilter !== 'collab' ? true : undefined,
        limit: pageSize,
        offset: runsPage * pageSize,
      }).then((res) => {
        if (!alive) return;
        setRuns(res.runs || []);
        setRunsTotal(res.total || 0);
      }).catch(() => { /* ignore transient poll error */ });
    }, 5000);
    return () => { alive = false; window.clearInterval(timer); };
  }, [hasRunningRuns, isScoped, taskName, sourceFilter, statusFilter, searchQuery, runsPage]);

  const maxRuns = useMemo(() => Math.max(1, ...(stats?.time_series || []).map((b) => b.total_runs)), [stats]);
  const maxDur = useMemo(() => Math.max(1, ...(stats?.time_series || []).map((b) => b.avg_duration_ms)), [stats]);
  const maxCost = useMemo(() => Math.max(0.000001, ...(stats?.time_series || []).map((b) => b.estimated_cost)), [stats]);
  const timeSeries = stats?.time_series || [];
  const selectedBucketIdx = activeBucketIdx !== null && activeBucketIdx < timeSeries.length
    ? activeBucketIdx
    : (timeSeries.length > 0 ? timeSeries.length - 1 : -1);
  const selectedBucket = selectedBucketIdx >= 0 ? timeSeries[selectedBucketIdx] : null;
  const trendMax = trendMetric === 'runs' ? maxRuns : trendMetric === 'duration' ? maxDur : maxCost;
  const formatTrendTick = (v: number) => (
    trendMetric === 'runs'
      ? Math.round(v).toLocaleString()
      : trendMetric === 'duration'
        ? formatDuration(v)
        : formatCost(v, stats?.cost_currency)
  );
  const costDisplay = useMemo(() => {
    if (!stats) return '—';
    const entries = Object.entries(stats.cost_by_currency || {}).filter(([, v]) => v > 0);
    return entries.length > 1 ? entries.map(([c, v]) => formatCost(v, c)).join(' + ') : formatCost(stats.estimated_cost, stats.cost_currency);
  }, [stats]);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          {!hideTabBar && (
            <Tabs value={tab} onChange={setTab} items={[
              { id: 'overview', label: t('概览与费用', 'Overview & Cost'), icon: BarChart3 },
              { id: 'lifecycle', label: t('会话', 'Sessions'), icon: MessagesSquare, badge: agentSessions.length || undefined },
              { id: 'traces', label: t('运行轨迹', 'Trajectories'), icon: GitBranch, badge: runsTotal || undefined },
            ]} />
          )}
        </div>
        <div className="flex items-center gap-2">
          {tab !== 'lifecycle' && (
            <Tabs value={range} onChange={setRange} items={[
              { id: '24h', label: '24h' },
              { id: '7d', label: t('7天', '7d') },
              { id: '30d', label: t('30天', '30d') },
              { id: 'all', label: t('全部', 'All') },
            ]} />
          )}
          <Btn onClick={() => { setRefresh((n) => n + 1); void loadStats(); void loadRuns(); void loadSessions(); }}><RefreshCw className={`h-3.5 w-3.5 ${loadingStats || loadingRuns || loadingSessions ? 'animate-spin' : ''}`} />{t('刷新', 'Refresh')}</Btn>
        </div>
      </div>

      {tab !== 'lifecycle' && (
        <dl className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <div className="min-w-0 rounded-xl border border-zinc-200/85 bg-white px-4 py-3.5 dark:border-zinc-800/90 dark:bg-[#151822]">
            <dt className="flex items-center justify-between gap-1.5 text-[12px] font-medium text-zinc-500 dark:text-zinc-400">
              <span>{t('调用总次数', 'Total Runs')}</span>
              <Activity className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
            </dt>
            <dd className="mt-1.5 font-mono text-[22px] leading-7 font-semibold tracking-[-0.02em] tabular-nums text-zinc-950 dark:text-zinc-50">
              {(stats?.total_runs ?? 0).toLocaleString()}
            </dd>
            <dd className="mt-1 flex gap-2 truncate text-[11.5px]">
              <span className="font-medium text-emerald-700 dark:text-emerald-400">
                {t('成功率 {rate}', 'Success {rate}', { rate: stats && stats.total_runs > 0 ? `${(stats.success_rate * 100).toFixed(1)}%` : '-' })}
              </span>
              {(stats?.failed_runs ?? 0) > 0 && (
                <span className="font-medium text-red-600 dark:text-red-400">{t('失败 {n}', 'Failed {n}', { n: stats?.failed_runs ?? 0 })}</span>
              )}
            </dd>
          </div>
          <div className="min-w-0 rounded-xl border border-zinc-200/85 bg-white px-4 py-3.5 dark:border-zinc-800/90 dark:bg-[#151822]">
            <dt className="flex items-center justify-between gap-1.5 text-[12px] font-medium text-zinc-500 dark:text-zinc-400">
              <span>{t('调用耗时', 'Latency')}</span>
              <Clock className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
            </dt>
            <dd className="mt-1.5 font-mono text-[22px] leading-7 font-semibold tracking-[-0.02em] tabular-nums text-zinc-950 dark:text-zinc-50">
              {formatDuration(stats?.avg_duration_ms)}
            </dd>
            <dd className="mt-1 truncate font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400">
              P50 {formatDuration(stats?.p50_duration_ms)} · P95 {formatDuration(stats?.p95_duration_ms)}{(stats?.avg_first_token_ms ?? 0) > 0 ? ` · TTFT ${formatDuration(stats?.avg_first_token_ms)}` : ''}
            </dd>
          </div>
          <div className="min-w-0 rounded-xl border border-zinc-200/85 bg-white px-4 py-3.5 dark:border-zinc-800/90 dark:bg-[#151822]">
            <dt className="flex items-center justify-between gap-1.5 text-[12px] font-medium text-zinc-500 dark:text-zinc-400">
              <span>{t('Token 消耗', 'Token Usage')}</span>
              <Cpu className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
            </dt>
            <dd className="mt-1.5 font-mono text-[22px] leading-7 font-semibold tracking-[-0.02em] tabular-nums text-zinc-950 dark:text-zinc-50">
              {formatTokens(stats?.total_tokens)}
            </dd>
            <dd className="mt-1 truncate font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400">
              {t('入 {inTok} · 出 {outTok}', 'In {inTok} · Out {outTok}', { inTok: formatTokens(stats?.input_tokens), outTok: formatTokens(stats?.output_tokens) })}
            </dd>
          </div>
          <div className="min-w-0 rounded-xl border border-zinc-200/85 bg-white px-4 py-3.5 dark:border-zinc-800/90 dark:bg-[#151822]">
            <dt className="flex items-center justify-between gap-1.5 text-[12px] font-medium text-zinc-500 dark:text-zinc-400">
              <span>{t('预估费用', 'Est. Cost')}</span>
              <Coins className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />
            </dt>
            <dd className="mt-1.5 font-mono text-[22px] leading-7 font-semibold tracking-[-0.02em] tabular-nums text-zinc-950 dark:text-zinc-50">
              {costDisplay}
            </dd>
            <dd className="mt-1 truncate text-[11.5px] text-zinc-500 dark:text-zinc-400">
              {(stats?.estimated_cost ?? 0) > 0 ? t('按 1M Token 单价实时核算', 'Calculated from per-1M token pricing') : t('可在模型与网关设置单价', 'Set pricing in Models & Gateways')}
            </dd>
          </div>
        </dl>
      )}

      {tab === 'lifecycle' && (
        <div className="space-y-3">
          <div className="flex items-center justify-between text-xs">
            <span className="text-[14px] font-semibold tracking-[-0.015em] text-zinc-900 dark:text-zinc-100">{t('会话列表 · {n}', 'Sessions · {n}', { n: agentSessions.length })}</span>
            <Btn variant="ghost" size="xs" onClick={() => onOpenSessions(taskName)}>
              <ExternalLink className="h-3.5 w-3.5" /> {t('在会话中心打开', 'Open in Sessions')}
            </Btn>
          </div>
          {loadingSessions && !agentSessions.length ? (
            <TableSkeletonRows rows={5} cols={isScoped ? 7 : 8} />
          ) : !agentSessions.length ? (
            <EmptyState
              compact
              icon={<MessagesSquare className="h-5 w-5" />}
              title={t('暂无会话', 'No sessions yet')}
              desc={t('发起会话后，每轮调用、耗时和费用会同步记录于此。', 'Start a session to track turns, latency, and cost here.')}
              action={(
                <Btn variant="primary" size="xs" onClick={() => onOpenSessions(taskName)}>
                  <MessagesSquare className="h-3.5 w-3.5" /> {t('前往发起会话', 'Start Session')}
                </Btn>
              )}
            />
          ) : (
            <div className="overflow-x-auto rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800/90 dark:bg-[#151822]">
              <table className="w-full table-fixed min-w-[820px] text-left text-xs whitespace-nowrap">
                <thead className="border-b border-zinc-200/80 bg-[#F7F8FB]/70 dark:border-zinc-800/80 dark:bg-[#12151E]/60">
                  <tr>
                    <th className={`${CLS.th} w-[136px]`}>ID</th>
                    <th className={CLS.th}>{t('会话', 'Session')}</th>
                    {!isScoped && <th className={`${CLS.th} w-[156px]`}>Agent</th>}
                    <th className={`${CLS.th} w-[78px] text-center`}>{t('状态', 'Status')}</th>
                    <th className={`${CLS.th} w-[74px] text-center`}>{t('消息数', 'Messages')}</th>
                    <th className={`${CLS.th} w-[80px] text-center`}>Token</th>
                    <th className={`${CLS.th} w-[88px] text-center`}>{t('费用', 'Cost')}</th>
                    <th className={`${CLS.th} w-[116px] text-center`}>{t('最近活跃', 'Last Active')}</th>
                    <th className={`${CLS.th} w-[80px] text-center`}>{t('操作', 'Action')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                  {agentSessions.map((s) => (
                    <tr key={`${s.task_name}:${s.session_id}`} className={CLS.tr}>
                      <td className="px-3.5 py-3">
                        <button type="button" title={s.session_id} onClick={() => onOpenSessions(s.task_name, s.session_id)} className="block w-full truncate text-left font-mono text-zinc-500 hover:text-indigo-600 hover:underline dark:text-zinc-400 dark:hover:text-indigo-400">
                          {s.session_id}
                        </button>
                      </td>
                      <td className="px-3.5 py-3">
                        <button type="button" title={s.title || s.session_id} onClick={() => onOpenSessions(s.task_name, s.session_id)} className="block w-full truncate text-left font-medium text-zinc-900 hover:text-indigo-600 hover:underline dark:text-zinc-100 dark:hover:text-indigo-400">
                          {s.title || s.session_id}
                        </button>
                      </td>
                      {!isScoped && (
                        <td className="px-3.5 py-3 font-medium text-zinc-700 dark:text-zinc-200">
                          {onOpenAgent ? (
                            <button type="button" onClick={() => onOpenAgent(s.task_name)} title={s.task_name} className="block w-full truncate text-left text-zinc-700 hover:text-indigo-600 hover:underline dark:text-zinc-300 dark:hover:text-indigo-400">
                              {s.task_name}
                            </button>
                          ) : <span className="block w-full truncate">{s.task_name}</span>}
                        </td>
                      )}
                      <td className="px-3.5 py-3 text-center">
                        <span className="inline-flex items-center gap-1.5 text-xs text-zinc-600 dark:text-zinc-300">
                          <span className={`h-1.5 w-1.5 rounded-full ${s.running ? 'animate-pulse bg-emerald-500' : 'bg-zinc-300 dark:bg-zinc-600'}`} />
                          {s.running ? t('执行中', 'Running') : t('空闲', 'Idle')}
                        </span>
                      </td>
                      <td className="px-3.5 py-3 text-center font-mono tabular-nums text-zinc-700 dark:text-zinc-200">{s.message_count}</td>
                      <td className="px-3.5 py-3 text-center font-mono tabular-nums text-zinc-700 dark:text-zinc-200">{formatTokens(s.total_tokens)}</td>
                      <td className="px-3.5 py-3 text-center font-mono tabular-nums text-amber-700 dark:text-amber-300">{formatCost(s.estimated_cost, s.cost_currency)}</td>
                      <td className="px-3.5 py-3 text-center font-mono text-zinc-500 dark:text-zinc-400">{formatTime(s.last_updated_at, lang)}</td>
                      <td className="px-3.5 py-3 text-center">
                        <Btn variant="ghost" size="xs" onClick={() => onOpenSessions(s.task_name, s.session_id)}>
                          <Eye className="h-3 w-3" /> {t('详情', 'Details')}
                        </Btn>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {tab === 'overview' && (
        <div className="space-y-6">
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <div className="rounded-xl border border-zinc-200/85 bg-white p-5 lg:col-span-2 dark:border-zinc-800/90 dark:bg-[#151822]">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h4 className="text-[14px] font-semibold tracking-[-0.015em] text-zinc-900 dark:text-zinc-100">{t('运行指标趋势', 'Telemetry Trend')}</h4>
                  <p className="text-[12px] text-zinc-500 dark:text-zinc-400">
                    {range === '24h'
                      ? t('按小时聚合分布，悬停或点击柱体查看明细', 'Hourly distribution; hover or select a bar to inspect')
                      : t('按天聚合分布，悬停或点击柱体查看明细', 'Daily distribution; hover or select a bar to inspect')}
                  </p>
                </div>
                <div className="flex flex-wrap items-center gap-3">
                  {trendMetric === 'runs' && timeSeries.length > 0 && (
                    <div className="flex items-center gap-3 text-[11px] text-zinc-500 dark:text-zinc-400">
                      <span className="inline-flex items-center gap-1.5">
                        <span className="h-2 w-2 rounded-xs bg-indigo-600 dark:bg-indigo-400" />
                        {t('成功', 'Succeeded')}
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <span className="h-2 w-2 rounded-xs bg-red-500" />
                        {t('失败', 'Failed')}
                      </span>
                    </div>
                  )}
                  <Tabs
                    value={trendMetric}
                    onChange={setTrendMetric}
                    items={[
                      { id: 'runs', label: t('调用次数', 'Runs') },
                      { id: 'duration', label: t('平均耗时', 'Avg Duration') },
                      { id: 'cost', label: t('费用', 'Cost') },
                    ]}
                  />
                </div>
              </div>
              {loadingStats && !timeSeries.length ? (
                <div aria-hidden="true" className="space-y-3 pt-2">
                  <div className="flex h-44 items-end gap-2">
                    {Array.from({ length: 12 }, (_, i) => (
                      <div key={i} className="flex-1 animate-pulse rounded-t-sm bg-zinc-200/80 dark:bg-zinc-800" style={{ height: `${28 + ((i * 23) % 62)}%` }} />
                    ))}
                  </div>
                  <div className="h-8 w-full animate-pulse rounded-md bg-zinc-100 dark:bg-zinc-800/70" />
                </div>
              ) : !timeSeries.length ? (
                <EmptyState
                  compact
                  icon={<BarChart3 className="h-5 w-5" />}
                  title={t('当前时间范围内暂无调用数据', 'No run data in selected time range')}
                />
              ) : (() => {
                const svgW = Math.max(520, timeSeries.length * 42);
                const svgH = 168;
                const padTop = 10;
                const padBottom = 24;
                const plotH = svgH - padTop - padBottom;
                const slotW = svgW / Math.max(1, timeSeries.length);
                const barW = Math.min(26, Math.max(10, slotW * 0.56));
                const primaryFill = trendMetric === 'runs'
                  ? 'fill-indigo-600 dark:fill-indigo-400'
                  : trendMetric === 'duration'
                    ? 'fill-violet-500 dark:fill-violet-400'
                    : 'fill-amber-500 dark:fill-amber-400';
                const labelStep = timeSeries.length > 16 ? Math.ceil(timeSeries.length / 10) : 1;
                return (
                <div className="space-y-3">
                  <div className="flex gap-2.5 pt-1">
                    <div aria-hidden="true" className="flex h-[168px] w-14 shrink-0 flex-col justify-between pt-1 pb-6 text-right font-mono text-[11px] tabular-nums text-zinc-500 dark:text-zinc-400">
                      <span className="truncate">{formatTrendTick(trendMax)}</span>
                      <span className="truncate">{formatTrendTick(trendMax / 2)}</span>
                      <span>0</span>
                    </div>
                    <div className="min-w-0 flex-1 overflow-x-auto">
                      <svg
                        viewBox={`0 0 ${svgW} ${svgH}`}
                        className="h-[168px] w-full min-w-[460px] select-none"
                        role="img"
                        aria-label={t('运行指标趋势柱状图', 'Telemetry trend bar chart')}
                      >
                        {[0, 0.5, 1].map((frac) => {
                          const y = padTop + plotH * frac;
                          return (
                            <line
                              key={frac}
                              x1={0}
                              x2={svgW}
                              y1={y}
                              y2={y}
                              stroke="currentColor"
                              strokeWidth={1}
                              strokeDasharray={frac === 1 ? undefined : '3 3'}
                              className="text-zinc-200 dark:text-zinc-800"
                            />
                          );
                        })}
                        {timeSeries.map((b, idx) => {
                          const rawVal = trendMetric === 'runs' ? b.total_runs : trendMetric === 'duration' ? b.avg_duration_ms : b.estimated_cost;
                          const ratio = rawVal > 0 ? Math.max(0.03, rawVal / trendMax) : 0;
                          const totalH = ratio * plotH;
                          const failRatio = trendMetric === 'runs' && b.total_runs > 0 && b.failed_runs > 0
                            ? Math.min(1, b.failed_runs / b.total_runs)
                            : 0;
                          const failH = failRatio > 0 ? Math.min(totalH, Math.max(3, totalH * failRatio)) : 0;
                          const okH = Math.max(0, totalH - failH);
                          const cx = idx * slotW + slotW / 2;
                          const x = cx - barW / 2;
                          const yTop = padTop + plotH - totalH;
                          const yOk = yTop + failH;
                          const isSelected = idx === selectedBucketIdx;
                          const showTick = isSelected || idx % labelStep === 0 || idx === timeSeries.length - 1;
                          return (
                            <g
                              key={b.bucket}
                              role="button"
                              tabIndex={0}
                              aria-label={`${b.bucket}: ${formatTrendTick(rawVal)}`}
                              onMouseEnter={() => setActiveBucketIdx(idx)}
                              onFocus={() => setActiveBucketIdx(idx)}
                              onClick={() => setActiveBucketIdx(idx)}
                              onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setActiveBucketIdx(idx); } }}
                              className="cursor-pointer outline-none"
                            >
                              <rect
                                x={idx * slotW + 2}
                                y={padTop}
                                width={Math.max(4, slotW - 4)}
                                height={plotH}
                                rx={4}
                                className={isSelected ? 'fill-indigo-500/[0.07] dark:fill-indigo-400/[0.08]' : 'fill-transparent hover:fill-zinc-500/[0.05]'}
                              />
                              {isSelected && (
                                <line
                                  x1={cx}
                                  x2={cx}
                                  y1={padTop}
                                  y2={padTop + plotH}
                                  stroke="currentColor"
                                  strokeWidth={1}
                                  strokeDasharray="2 2"
                                  className="text-indigo-400/70 dark:text-indigo-400/50"
                                />
                              )}
                              {totalH > 0 ? (
                                <>
                                  {okH > 0 && (
                                    <rect
                                      x={x}
                                      y={yOk}
                                      width={barW}
                                      height={okH}
                                      rx={failH > 0 ? 1 : 3}
                                      className={`${primaryFill} transition-opacity duration-150 ${isSelected ? 'opacity-100' : 'opacity-80 hover:opacity-100'}`}
                                    />
                                  )}
                                  {failH > 0 && (
                                    <rect
                                      x={x}
                                      y={yTop}
                                      width={barW}
                                      height={failH}
                                      rx={2}
                                      className={`fill-red-500 transition-opacity duration-150 ${isSelected ? 'opacity-100' : 'opacity-85 hover:opacity-100'}`}
                                    />
                                  )}
                                </>
                              ) : (
                                <rect
                                  x={x}
                                  y={padTop + plotH - 2}
                                  width={barW}
                                  height={2}
                                  rx={1}
                                  className="fill-zinc-200 dark:fill-zinc-800"
                                />
                              )}
                              {showTick && (
                                <text
                                  x={cx}
                                  y={svgH - 6}
                                  textAnchor="middle"
                                  className={`font-mono text-[10px] ${isSelected ? 'fill-zinc-900 font-semibold dark:fill-zinc-100' : 'fill-zinc-500 dark:fill-zinc-400'}`}
                                >
                                  {b.bucket.slice(-5)}
                                </text>
                              )}
                            </g>
                          );
                        })}
                      </svg>
                    </div>
                  </div>
                  {selectedBucket && (
                    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 rounded-lg border border-zinc-200/80 bg-[#F7F8FB] px-3.5 py-2 font-mono text-[11.5px] text-zinc-600 dark:border-zinc-800 dark:bg-[#12151E] dark:text-zinc-300">
                      <span className="font-semibold text-zinc-900 dark:text-zinc-100">{selectedBucket.bucket}</span>
                      <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1">
                        <span>{t('调用 {n}', 'Runs {n}', { n: selectedBucket.total_runs })}</span>
                        <span className="text-emerald-700 dark:text-emerald-400">{t('成功 {n}', 'OK {n}', { n: selectedBucket.completed_runs })}</span>
                        {selectedBucket.failed_runs > 0 && (
                          <span className="text-red-600 dark:text-red-400">{t('失败 {n}', 'Fail {n}', { n: selectedBucket.failed_runs })}</span>
                        )}
                        <span>{t('耗时 {dur}', 'Avg {dur}', { dur: formatDuration(selectedBucket.avg_duration_ms) })}</span>
                        <span>Token {formatTokens(selectedBucket.total_tokens)}</span>
                        <span className="font-semibold text-amber-700 dark:text-amber-300">{formatCost(selectedBucket.estimated_cost, stats?.cost_currency)}</span>
                      </div>
                    </div>
                  )}
                </div>
                );
              })()}
            </div>
            <div className="rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800/90 dark:bg-[#151822]">
              <h4 className="mb-3.5 text-[14px] font-semibold tracking-[-0.015em] text-zinc-900 dark:text-zinc-100">{t('调用来源分布', 'Runs by Source')}</h4>
              {!stats?.by_source?.length ? <div className="flex h-40 items-center justify-center text-xs text-zinc-500 dark:text-zinc-400">{t('暂无来源记录', 'No source data')}</div> : (
                <div className="space-y-3.5">
                  {stats.by_source.map((item) => {
                    const sm = sourceMeta(item.source, lang), pct = stats.total_runs > 0 ? Math.round((item.total_runs / stats.total_runs) * 100) : 0;
                    return (
                      <div key={item.source} className="space-y-1.5">
                        <div className="flex items-center justify-between text-xs"><span className="font-medium text-zinc-800 dark:text-zinc-200">{sm.label}</span><span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{t('{n} 次 · {pct}% · {dur}', '{n} runs · {pct}% · {dur}', { n: item.total_runs, pct, dur: formatDuration(item.avg_duration_ms) })}</span></div>
                        <div className="h-1.5 overflow-hidden rounded-full bg-zinc-100 dark:bg-zinc-800"><div className="h-full rounded-full bg-indigo-600 dark:bg-indigo-400" style={{ width: `${Math.max(4, pct)}%` }} /></div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          {!isScoped && stats?.by_agent?.length ? <BreakdownTable heading={t('各 Agent 耗时与费用排行', 'Agent Latency & Cost')} colName="Agent" rows={stats.by_agent.map((ag) => ({ key: ag.task_name, title: ag.task_name, tone: 'blue', ...ag, onClick: () => onOpenAgent?.(ag.task_name) }))} /> : null}

          <div className="space-y-2.5">
            <div className="flex items-center justify-between">
              <h4 className="text-[14px] font-semibold tracking-[-0.015em] text-zinc-900 dark:text-zinc-100">{t('最近调用记录', 'Recent Runs')}</h4>
              <button type="button" onClick={() => setTab('traces')} className="text-xs font-medium text-indigo-600 hover:underline dark:text-indigo-400">{t('查看全部轨迹 →', 'View all trajectories →')}</button>
            </div>
            <RunsTable runs={runs.slice(0, 8)} loading={loadingRuns} showAgent={!isScoped} onSelectRun={setActiveTraceRunID} onOpenAgent={onOpenAgent} />
          </div>
        </div>
      )}

      {tab === 'traces' && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2">
            <SearchInput value={searchQuery} onChange={(v) => { setSearchQuery(v); setRunsPage(0); }} placeholder={t('搜索 Prompt、回复、调用者、Run ID...', 'Search prompt, reply, caller, Run ID...')} className="min-w-[200px] max-w-md flex-1" />
            <Select
              value={sourceFilter}
              onChange={(v) => { setSourceFilter(v); setRunsPage(0); }}
              searchable={false}
              className="w-36"
              options={[
                { value: '', label: t('全部来源', 'All Sources') },
                { value: 'api_invoke', label: t('API 调用', 'API Invoke') },
                { value: 'a2a', label: t('A2A 协议', 'A2A Protocol') },
                { value: 'ui_chat', label: t('平台对话', 'Platform Chat') },
                { value: 'team', label: t('Agent 团队', 'Agent Team') },
                { value: 'collab', label: t('子 Agent 委派', 'Sub-Agent') },
              ]}
            />
            <Select
              value={statusFilter}
              onChange={(v) => { setStatusFilter(v); setRunsPage(0); }}
              searchable={false}
              className="w-32"
              options={[
                { value: '', label: t('全部状态', 'All Statuses') },
                { value: 'completed', label: t('成功', 'Succeeded') },
                { value: 'failed', label: t('失败', 'Failed') },
                { value: 'running', label: t('运行中', 'Running') },
                { value: 'canceled', label: t('已取消', 'Canceled') },
              ]}
            />
          </div>
          <div>
            <RunsTable runs={runs} loading={loadingRuns} showAgent={!isScoped} onSelectRun={setActiveTraceRunID} onOpenAgent={onOpenAgent} />
            {runsTotal > pageSize && <Pager className="mt-4 pt-3" page={runsPage} totalPages={Math.max(1, Math.ceil(runsTotal / pageSize))} total={runsTotal} loading={loadingRuns} onPage={setRunsPage} />}
          </div>
        </div>
      )}

      <TraceDrawer
        runID={activeTraceRunID}
        onClose={() => setActiveTraceRunID(null)}
        onCopy={onCopy}
        onOpenAgent={(n) => { setActiveTraceRunID(null); onOpenAgent?.(n); }}
        onOpenSession={(tn, sid) => { setActiveTraceRunID(null); onOpenSessions(tn, sid); }}
        onAnalyzeTrace={onAnalyzeTrace ? (rid, tn, sid) => { setActiveTraceRunID(null); onAnalyzeTrace(rid, tn, sid); } : undefined}
      />
    </div>
  );
}

function RunsTable({ runs, loading, showAgent, onSelectRun, onOpenAgent }: {
  runs: AgentRunRecord[]; loading: boolean; showAgent: boolean; onSelectRun: (runID: string) => void;
  onOpenAgent?: (taskName: string) => void;
}) {
  const { lang, t } = useI18n();
  if (loading && !runs.length) return <TableSkeletonRows rows={5} cols={showAgent ? 8 : 7} />;
  if (!runs.length) return <div className="p-4"><EmptyState compact icon={<GitBranch className="h-5 w-5" />} title={t('暂无调用记录', 'No runs yet')} desc={t('通过平台对话、REST API 或 A2A 发起调用后将自动记录。', 'Calls via Platform Chat, REST API, or A2A are recorded automatically.')} /></div>;
  return (
    <div className="overflow-x-auto rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800/90 dark:bg-[#151822]">
      <table className="w-full text-left text-xs">
        <thead className="border-b border-zinc-200/80 bg-[#F7F8FB]/70 dark:border-zinc-800/80 dark:bg-[#12151E]/60">
          <tr>
            <th className={`${CLS.th} text-center`}>{t('时间', 'Time')}</th>
            {showAgent && <th className={CLS.th}>Agent</th>}
            <th className={`${CLS.th} text-center`}>{t('来源', 'Source')}</th>
            <th className={CLS.th}>{t('调用者', 'Caller')}</th>
            <th className={CLS.th}>Prompt</th>
            <th className={`${CLS.th} text-center`}>{t('耗时', 'Duration')}</th>
            <th className={`${CLS.th} text-center`}>Token</th>
            <th className={`${CLS.th} text-center`}>{t('费用', 'Cost')}</th>
            <th className={`${CLS.th} text-center`}>{t('状态', 'Status')}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
          {runs.map((r) => {
            const sm = sourceMeta(r.source, lang), st = statusMeta(r.status, lang), tok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);
            const caller = r.caller_name || r.session_id || 'default';
            return (
              <tr key={r.id} onClick={() => onSelectRun(r.id)} className={`cursor-pointer transition ${CLS.tr}`}>
                <td className="whitespace-nowrap px-3.5 py-3 text-center font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{formatTime(r.created_at, lang)}</td>
                {showAgent && (
                  <td className="whitespace-nowrap px-3.5 py-3">
                    <button type="button" onClick={(e) => { e.stopPropagation(); onOpenAgent?.(r.task_name); }} className="rounded text-left font-medium text-zinc-900 hover:text-indigo-600 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-100 dark:hover:text-indigo-400">{r.task_name}</button>
                  </td>
                )}
                <td className="whitespace-nowrap px-3.5 py-3 text-center"><Badge tone="slate">{sm.label}</Badge></td>
                <td className="max-w-[140px] truncate px-3.5 py-3 font-mono text-[11px] text-zinc-500 dark:text-zinc-400" title={caller}>{caller}</td>
                <td className="max-w-[320px] xl:max-w-[480px] 2xl:max-w-[680px] px-3.5 py-3">
                  <button
                    type="button"
                    onClick={(e) => { e.stopPropagation(); onSelectRun(r.id); }}
                    title={r.prompt ? `${r.prompt}\n${r.id}` : r.id}
                    aria-label={t('查看运行轨迹 {id}', 'Inspect trajectory {id}', { id: r.id })}
                    className="block w-full truncate rounded text-left font-medium text-zinc-800 hover:text-indigo-600 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-200 dark:hover:text-indigo-400"
                  >
                    {r.prompt || '—'}
                  </button>
                </td>
                <td className="whitespace-nowrap px-3.5 py-3 text-center font-mono text-[11px] tabular-nums text-zinc-700 dark:text-zinc-200" title={(r.first_token_ms ?? 0) > 0 ? `TTFT ${formatDuration(r.first_token_ms)}` : undefined}>{formatDuration(r.duration_ms)}</td>
                <td className="whitespace-nowrap px-3.5 py-3 text-center font-mono text-[11px] tabular-nums text-zinc-600 dark:text-zinc-300">{tok > 0 ? formatTokens(tok) : '—'}</td>
                <td className="whitespace-nowrap px-3.5 py-3 text-center font-mono text-[11px] font-medium tabular-nums text-amber-700 dark:text-amber-300">{(r.estimated_cost ?? 0) > 0 ? formatCost(r.estimated_cost, r.cost_currency) : '—'}</td>
                <td className="whitespace-nowrap px-3.5 py-3 text-center">
                  <span className="inline-flex items-center gap-1.5 text-xs text-zinc-700 dark:text-zinc-200">
                    <span className={`h-1.5 w-1.5 rounded-full ${r.status === 'completed' ? 'bg-emerald-500' : r.status === 'failed' ? 'bg-red-500' : r.status === 'running' ? 'animate-pulse bg-amber-500' : 'bg-zinc-400'}`} />
                    {st.label}
                  </span>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
