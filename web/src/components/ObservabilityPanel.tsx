import { useCallback, useEffect, useMemo, useState } from 'react';
import { Activity, BarChart3, Clock, Coins, Cpu, ExternalLink, GitBranch, History, RefreshCw, Wrench } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AgentRunRecord, RunStats } from '../types/api';
import { LifecyclePanel } from './LifecyclePanel';
import { TraceDrawer, formatCost, formatDuration, formatTokens, sourceMeta, statusMeta } from './TraceDrawer';
import { Btn, CLS, Pager, SearchInput, Select, Spinner, StatCard, Tabs } from './ui';

export type ObsTab = 'overview' | 'traces' | 'lifecycle';
type TimeRange = '24h' | '7d' | '30d' | 'all';

interface BreakdownRow {
  key: string; title: string; sub?: string; tone: 'indigo' | 'blue';
  total_runs: number; completed_runs: number; avg_duration_ms: number;
  input_tokens: number; output_tokens: number; estimated_cost: number; cost_currency: string;
  onClick: () => void;
}

function BreakdownTable({ heading, colName, rows }: { heading: string; colName: string; rows: BreakdownRow[] }) {
  const { t } = useI18n();
  return (
    <div className={`${CLS.card} overflow-hidden`}>
      <div className="border-b border-slate-100 px-4 py-3 text-sm font-semibold dark:border-zinc-800">{heading}</div>
      <div className="overflow-x-auto">
        <table className="w-full text-left text-xs">
          <thead className="bg-slate-50/80 dark:bg-zinc-950/60">
            <tr>
              <th className={CLS.th}>{colName}</th>
              <th className={CLS.th}>{t('调用次数', 'Runs')}</th>
              <th className={CLS.th}>{t('成功率', 'Success Rate')}</th>
              <th className={CLS.th}>{t('平均耗时', 'Avg Duration')}</th>
              <th className={CLS.th}>{t('Token (入/出)', 'Tokens (In/Out)')}</th>
              <th className={`${CLS.th} text-right`}>{t('预估费用', 'Est. Cost')}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-zinc-800/80">
            {rows.map((r) => (
              <tr key={r.key} onClick={r.onClick} className={`cursor-pointer transition ${CLS.tr}`}>
                <td className={`px-3.5 py-2.5 font-semibold ${r.tone === 'indigo' ? 'text-indigo-600 dark:text-indigo-400' : 'text-blue-600 dark:text-blue-400'}`}>
                  <span className="inline-flex items-center gap-1.5"><span>{r.title}</span>{r.sub && <span className="font-mono text-[10.5px] font-normal text-slate-400">{r.sub}</span>}<ExternalLink className="h-3 w-3 opacity-60" /></span>
                </td>
                <td className="px-3.5 py-2.5 font-mono">{r.total_runs}</td>
                <td className="px-3.5 py-2.5 font-mono text-emerald-600 dark:text-emerald-400">{r.total_runs > 0 ? ((r.completed_runs / r.total_runs) * 100).toFixed(0) : '0'}%</td>
                <td className="px-3.5 py-2.5 font-mono">{formatDuration(r.avg_duration_ms)}</td>
                <td className="px-3.5 py-2.5 font-mono text-slate-500">{formatTokens(r.input_tokens)} / {formatTokens(r.output_tokens)}</td>
                <td className="px-3.5 py-2.5 text-right font-mono font-semibold text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

export function ObservabilityPanel({
  actionRevision = 0, taskName, activeTab, onTabChange, hideTabBar = false, onOpenAgent, onOpenApplication, onOpenSessions, onCopy, onNotify,
}: {
  actionRevision?: number; taskName?: string; activeTab?: ObsTab; onTabChange?: (tab: ObsTab) => void; hideTabBar?: boolean;
  onOpenAgent?: (taskName: string) => void;
  onOpenApplication?: (agentID: string) => void; onOpenSessions: (task?: string, sessionID?: string) => void;
  onCopy?: (text: string) => void; onNotify?: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const isScoped = Boolean(taskName), pageSize = 25;
  const [innerTab, setInnerTab] = useState<ObsTab>('overview'), [range, setRange] = useState<TimeRange>('7d'), [refresh, setRefresh] = useState(0);
  const tab = activeTab ?? innerTab;
  const setTab = (next: ObsTab) => { setInnerTab(next); onTabChange?.(next); };
  const [loadingStats, setLoadingStats] = useState(false), [stats, setStats] = useState<RunStats | null>(null);
  const [runs, setRuns] = useState<AgentRunRecord[]>([]), [runsTotal, setRunsTotal] = useState(0), [runsPage, setRunsPage] = useState(0), [loadingRuns, setLoadingRuns] = useState(false);
  const [sourceFilter, setSourceFilter] = useState(''), [statusFilter, setStatusFilter] = useState(''), [searchQuery, setSearchQuery] = useState('');
  const [activeTraceRunID, setActiveTraceRunID] = useState<string | null>(null);

  const loadStats = useCallback(async () => {
    setLoadingStats(true);
    try { setStats(await hubAPI.getRunStats({ task: taskName, range })); }
    catch (err) { onNotify?.(t('加载统计失败: {err}', 'Failed to load stats: {err}', { err: (err as Error).message }), 'err'); } finally { setLoadingStats(false); }
  }, [taskName, range, onNotify, t]);

  const loadRuns = useCallback(async () => {
    setLoadingRuns(true);
    try {
      const res = await hubAPI.listRuns({ task: taskName, source: sourceFilter || undefined, status: statusFilter || undefined, q: searchQuery.trim() || undefined, limit: pageSize, offset: runsPage * pageSize });
      setRuns(res.runs || []); setRunsTotal(res.total || 0);
    } catch (err) { onNotify?.(t('加载调用历史失败: {err}', 'Failed to load runs: {err}', { err: (err as Error).message }), 'err'); } finally { setLoadingRuns(false); }
  }, [taskName, sourceFilter, statusFilter, searchQuery, runsPage, onNotify, t]);

  useEffect(() => { void loadStats(); }, [loadStats]);
  useEffect(() => { void loadRuns(); }, [loadRuns]);

  const maxRuns = useMemo(() => Math.max(1, ...(stats?.time_series || []).map((b) => b.total_runs)), [stats]);
  const maxDur = useMemo(() => Math.max(1, ...(stats?.time_series || []).map((b) => b.avg_duration_ms)), [stats]);
  const maxCost = useMemo(() => Math.max(0.000001, ...(stats?.time_series || []).map((b) => b.estimated_cost)), [stats]);
  const costDisplay = useMemo(() => {
    if (!stats) return '¥0.0000';
    const entries = Object.entries(stats.cost_by_currency || {}).filter(([, v]) => v > 0);
    return entries.length > 1 ? entries.map(([c, v]) => formatCost(v, c)).join(' + ') : formatCost(stats.estimated_cost, stats.cost_currency);
  }, [stats]);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          {!hideTabBar && (
            <Tabs value={tab} onChange={setTab} items={[
              { id: 'overview', label: t('概览与费用', 'Overview & Cost'), icon: BarChart3 },
              { id: 'lifecycle', label: t('启动与会话', 'Startup & Sessions'), icon: Activity },
              { id: 'traces', label: `${t('调用链路', 'Traces')}${runsTotal > 0 ? ` (${runsTotal})` : ''}`, icon: GitBranch },
            ]} />
          )}
          <Btn variant="ghost" size="xs" onClick={() => onOpenSessions(taskName)}><History className="h-3.5 w-3.5" /> {t('查看会话', 'View Sessions')}</Btn>
        </div>
        <div className="flex items-center gap-2">
          <Tabs value={range} onChange={setRange} items={[
            { id: '24h', label: '24h' },
            { id: '7d', label: t('7天', '7d') },
            { id: '30d', label: t('30天', '30d') },
            { id: 'all', label: t('全部', 'All') },
          ]} />
          <Btn onClick={() => { setRefresh((n) => n + 1); void loadStats(); void loadRuns(); }}><RefreshCw className={`h-3.5 w-3.5 ${loadingStats || loadingRuns ? 'animate-spin' : ''}`} />{t('刷新', 'Refresh')}</Btn>
        </div>
      </div>

      {tab !== 'lifecycle' && (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <StatCard
            label={t('调用总次数', 'Total Runs')}
            icon={<Activity className="h-4 w-4 text-blue-500" />}
            value={(stats?.total_runs ?? 0).toLocaleString()}
            sub={
              <span className="flex gap-2">
                <span className="text-emerald-600 dark:text-emerald-400">
                  {t('成功率 {rate}', 'Success {rate}', { rate: stats && stats.total_runs > 0 ? `${(stats.success_rate * 100).toFixed(1)}%` : '-' })}
                </span>
                {(stats?.failed_runs ?? 0) > 0 && (
                  <span className="text-red-600 dark:text-red-400">{t('失败 {n}', 'Failed {n}', { n: stats?.failed_runs ?? 0 })}</span>
                )}
              </span>
            }
          />
          <StatCard label={t('调用耗时', 'Latency')} icon={<Clock className="h-4 w-4 text-violet-500" />} value={formatDuration(stats?.avg_duration_ms)} sub={<span className="font-mono">P50 {formatDuration(stats?.p50_duration_ms)} · P95 {formatDuration(stats?.p95_duration_ms)}{(stats?.avg_first_token_ms ?? 0) > 0 ? ` · TTFT ${formatDuration(stats?.avg_first_token_ms)}` : ''}</span>} />
          <StatCard label={t('Token 消耗', 'Token Usage')} icon={<Cpu className="h-4 w-4 text-emerald-500" />} value={formatTokens(stats?.total_tokens)} sub={<span className="font-mono">{t('入 {inTok} · 出 {outTok}', 'In {inTok} · Out {outTok}', { inTok: formatTokens(stats?.input_tokens), outTok: formatTokens(stats?.output_tokens) })}</span>} />
          <StatCard label={t('预估费用', 'Est. Cost')} icon={<Coins className="h-4 w-4 text-amber-500" />} value={<span className="text-amber-700 dark:text-amber-300">{costDisplay}</span>} sub={(stats?.estimated_cost ?? 0) > 0 ? t('按模型配置的 1M Token 单价实时核算', 'Calculated in real time from per-1M token model pricing') : t('可在「模型与网关」设置单价', 'Set token pricing in Models & Gateways')} />
        </div>
      )}

      {tab !== 'traces' && <LifecyclePanel key={range} task={taskName} range={range} refresh={refresh + actionRevision} detailed={tab === 'lifecycle'} onDetails={() => setTab('lifecycle')} onOpenSessions={onOpenSessions} onOpenAgent={onOpenAgent} />}

      {tab === 'overview' && (
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <div className={`${CLS.card} p-4 lg:col-span-2`}>
              <div className="mb-3">
                <h4 className="text-sm font-semibold">{t('调用量、耗时与费用趋势', 'Runs, Latency & Cost Trend')}</h4>
                <p className="text-[11.5px] text-slate-500">
                  {range === '24h'
                    ? t('按小时聚合（柱高：调用次数；圆点/标签：平均耗时与费用）', 'Hourly buckets (bar height: runs, avg duration, and cost)')
                    : t('按天聚合（柱高：调用次数；圆点/标签：平均耗时与费用）', 'Daily buckets (bar height: runs, avg duration, and cost)')}
                </p>
              </div>
              {!stats?.time_series?.length ? <div className="flex h-44 items-center justify-center rounded-lg border border-dashed border-slate-200 text-xs text-slate-400 dark:border-zinc-800">{t('当前时间范围内暂无调用数据', 'No run data in selected time range')}</div> : (
                <div className="space-y-3">
                  <div className="flex h-44 items-end gap-2 overflow-x-auto pb-1 pt-4">
                    {stats.time_series.map((b) => (
                      <div
                        key={b.bucket}
                        className="group flex min-w-[44px] flex-1 flex-col items-center gap-1"
                        title={t(
                          '{bucket}\n调用: {total}（成功 {ok} / 失败 {fail}）\n平均耗时: {dur}\nToken: {tok}\n费用: {cost}',
                          '{bucket}\nRuns: {total} (OK {ok} / Failed {fail})\nAvg Duration: {dur}\nTokens: {tok}\nCost: {cost}',
                          {
                            bucket: b.bucket,
                            total: b.total_runs,
                            ok: b.completed_runs,
                            fail: b.failed_runs,
                            dur: formatDuration(b.avg_duration_ms),
                            tok: formatTokens(b.total_tokens),
                            cost: formatCost(b.estimated_cost, stats.cost_currency),
                          },
                        )}
                      >
                        <div className="font-mono text-[10px] text-slate-500">{b.total_runs}</div>
                        <div className="flex h-28 w-full items-end justify-center gap-1">
                          <div className="w-3 rounded-t bg-blue-500/85 group-hover:bg-blue-600" style={{ height: `${Math.max(6, Math.round((b.total_runs / maxRuns) * 100))}%` }} />
                          <div className="w-2 rounded-t bg-violet-400/80 group-hover:bg-violet-500" style={{ height: `${Math.max(4, Math.round((b.avg_duration_ms / maxDur) * 100))}%` }} />
                          {b.estimated_cost > 0 && <div className="w-2 rounded-t bg-amber-400/85 group-hover:bg-amber-500" style={{ height: `${Math.max(4, Math.round((b.estimated_cost / maxCost) * 100))}%` }} />}
                        </div>
                        <div className="truncate text-[10px] text-slate-500">{b.bucket.slice(-5)}</div>
                      </div>
                    ))}
                  </div>
                  <div className="flex flex-wrap gap-4 border-t border-slate-100 pt-2 text-[11px] text-slate-500 dark:border-zinc-800">
                    {[['bg-blue-500', t('调用次数', 'Runs')], ['bg-violet-400', t('平均耗时', 'Avg Duration')], ['bg-amber-400', t('费用', 'Cost')]].map(([c, l]) => <span key={l} className="inline-flex items-center gap-1.5"><span className={`h-2.5 w-2.5 rounded-xs ${c}`} />{l}</span>)}
                  </div>
                </div>
              )}
            </div>
            <div className={`${CLS.card} p-4`}>
              <h4 className="mb-3 text-sm font-semibold">{t('调用来源分布', 'Runs by Source')}</h4>
              {!stats?.by_source?.length ? <div className="flex h-40 items-center justify-center text-xs text-slate-400">{t('暂无来源记录', 'No source data')}</div> : (
                <div className="space-y-3">
                  {stats.by_source.map((item) => {
                    const sm = sourceMeta(item.source, lang), pct = stats.total_runs > 0 ? Math.round((item.total_runs / stats.total_runs) * 100) : 0;
                    return (
                      <div key={item.source} className="space-y-1">
                        <div className="flex items-center justify-between text-xs"><span className={`inline-flex rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${sm.cls}`}>{sm.label}</span><span className="font-mono text-[11.5px] text-slate-600 dark:text-zinc-300">{t('{n} 次 ({pct}%) · {dur}', '{n} runs ({pct}%) · {dur}', { n: item.total_runs, pct, dur: formatDuration(item.avg_duration_ms) })}</span></div>
                        <div className="h-1.5 overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800"><div className="h-full rounded-full bg-blue-500" style={{ width: `${Math.max(4, pct)}%` }} /></div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          {!isScoped && stats?.by_smart_agent?.length ? <BreakdownTable heading={t('应用调用耗时与费用', 'App Latency & Cost')} colName={t('应用', 'App')} rows={stats.by_smart_agent.map((sa) => ({ key: sa.smart_agent_id, title: sa.smart_agent_name || sa.smart_agent_id, sub: sa.smart_agent_id, tone: 'indigo', ...sa, onClick: () => onOpenApplication?.(sa.smart_agent_id) }))} /> : null}
          {!isScoped && stats?.by_agent?.length ? <BreakdownTable heading={t('各 Agent 实例耗时与费用排行', 'Agent Instance Latency & Cost')} colName={t('Agent 实例', 'Agent Instance')} rows={stats.by_agent.map((ag) => ({ key: ag.task_name, title: ag.task_name, tone: 'blue', ...ag, onClick: () => onOpenAgent?.(ag.task_name) }))} /> : null}

          <div className={`${CLS.card} overflow-hidden`}>
            <div className="flex items-center justify-between border-b border-slate-100 px-4 py-3 dark:border-zinc-800">
              <h4 className="text-sm font-semibold">{t('最近调用记录', 'Recent Runs')}</h4>
              <button type="button" onClick={() => setTab('traces')} className="text-xs font-medium text-blue-600 hover:underline dark:text-blue-400">{t('查看全部链路 →', 'View all traces →')}</button>
            </div>
            <RunsTable runs={runs.slice(0, 8)} loading={loadingRuns} showAgent={!isScoped} onSelectRun={setActiveTraceRunID} onOpenAgent={onOpenAgent} onOpenApplication={onOpenApplication} />
          </div>
        </div>
      )}

      {tab === 'traces' && (
        <div className="space-y-3">
          <div className={`${CLS.card} flex flex-wrap items-center gap-2 p-3`}>
            <SearchInput value={searchQuery} onChange={(v) => { setSearchQuery(v); setRunsPage(0); }} placeholder={t('搜索 Prompt、回复、调用者、Run ID...', 'Search prompt, reply, caller, Run ID...')} className="min-w-[200px] flex-1" />
            <Select
              value={sourceFilter}
              onChange={(v) => { setSourceFilter(v); setRunsPage(0); }}
              searchable={false}
              className="w-36"
              options={[
                { value: '', label: t('全部来源', 'All Sources') },
                { value: 'api_invoke', label: t('API 调用', 'API Invoke') },
                { value: 'a2a', label: t('A2A 协议', 'A2A Protocol') },
                { value: 'ui_chat', label: t('调试台', 'Playground') },
                { value: 'team', label: t('多 Agent 协作', 'Multi-Agent') },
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
          <div className={`${CLS.card} overflow-hidden`}>
            <RunsTable runs={runs} loading={loadingRuns} showAgent={!isScoped} onSelectRun={setActiveTraceRunID} onOpenAgent={onOpenAgent} onOpenApplication={onOpenApplication} />
            {runsTotal > pageSize && <Pager className="border-t border-slate-100 px-4 py-2.5 dark:border-zinc-800" page={runsPage} totalPages={Math.max(1, Math.ceil(runsTotal / pageSize))} total={runsTotal} loading={loadingRuns} onPage={setRunsPage} />}
          </div>
        </div>
      )}

      <TraceDrawer runID={activeTraceRunID} onClose={() => setActiveTraceRunID(null)} onCopy={onCopy} onOpenAgent={(n) => { setActiveTraceRunID(null); onOpenAgent?.(n); }} />
    </div>
  );
}

function RunsTable({ runs, loading, showAgent, onSelectRun, onOpenAgent, onOpenApplication }: {
  runs: AgentRunRecord[]; loading: boolean; showAgent: boolean; onSelectRun: (runID: string) => void;
  onOpenAgent?: (taskName: string) => void; onOpenApplication?: (agentID: string) => void;
}) {
  const { lang, t } = useI18n();
  if (loading && !runs.length) return <Spinner label={t('加载调用记录...', 'Loading runs...')} />;
  if (!runs.length) return <div className="py-12 text-center text-xs text-slate-400">{t('暂无调用记录（通过调试台、REST API 或 A2A 发起调用后将自动记录）', 'No runs yet (calls via Playground, REST API, or A2A are recorded automatically)')}</div>;
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-xs">
        <thead className="bg-slate-50/80 dark:bg-zinc-950/60">
          <tr>
            <th className={CLS.th}>{t('时间', 'Time')}</th>
            {showAgent && <th className={CLS.th}>{t('应用 / 实例', 'App / Instance')}</th>}
            <th className={CLS.th}>{t('来源 / 调用者', 'Source / Caller')}</th>
            <th className={CLS.th}>{t('Prompt 摘要', 'Prompt')}</th>
            <th className={CLS.th}>{t('耗时 / TTFT', 'Duration / TTFT')}</th>
            <th className={CLS.th}>{t('Token / 费用', 'Tokens / Cost')}</th>
            <th className={CLS.th}>{t('状态', 'Status')}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-zinc-800/80">
          {runs.map((r) => {
            const sm = sourceMeta(r.source, lang), st = statusMeta(r.status, lang), tok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);
            return (
              <tr key={r.id} onClick={() => onSelectRun(r.id)} className={`cursor-pointer transition ${CLS.tr}`}>
                <td className="whitespace-nowrap px-3.5 py-2.5 font-mono text-[11px] text-slate-500">{formatTime(r.created_at, lang)}</td>
                {showAgent && (
                  <td className="whitespace-nowrap px-3.5 py-2.5">
                    <div className="flex flex-col gap-0.5">
                      {r.smart_agent_name && <button type="button" onClick={(e) => { e.stopPropagation(); if (r.smart_agent_id) onOpenApplication?.(r.smart_agent_id); }} className="w-fit rounded bg-indigo-50 px-1.5 py-0.2 text-[10px] font-medium text-indigo-700 hover:bg-indigo-100 dark:bg-indigo-500/15 dark:text-indigo-300">{t('应用: {name}', 'App: {name}', { name: r.smart_agent_name })}</button>}
                      <button type="button" onClick={(e) => { e.stopPropagation(); onOpenAgent?.(r.task_name); }} className="text-left font-semibold hover:text-blue-600 dark:hover:text-blue-400">{r.task_name}</button>
                    </div>
                  </td>
                )}
                <td className="whitespace-nowrap px-3.5 py-2.5"><div className="flex flex-col gap-0.5"><span className={`inline-flex w-fit rounded-full border px-2 py-0.2 text-[10px] font-medium ${sm.cls}`}>{sm.label}</span><span className="max-w-[140px] truncate text-[10.5px] text-slate-500">{r.caller_name || r.session_id || 'default'}</span></div></td>
                <td className="max-w-[280px] px-3.5 py-2.5">
                  <div className="truncate font-medium">{r.prompt || t('(空)', '(empty)')}</div>
                  <div className="mt-0.5 flex items-center gap-2 font-mono text-[10.5px] text-slate-400"><span>{r.id}</span>{(r.tool_call_count ?? 0) > 0 && <span className="inline-flex items-center gap-0.5 text-amber-600 dark:text-amber-400"><Wrench className="h-2.5 w-2.5" />{r.tool_call_count}</span>}{r.parent_run_id && <span className="inline-flex items-center gap-0.5 text-purple-600 dark:text-purple-400"><GitBranch className="h-2.5 w-2.5" /> {t('子链路', 'Child Span')}</span>}</div>
                </td>
                <td className="whitespace-nowrap px-3.5 py-2.5 font-mono text-[11px]"><div className="font-medium">{formatDuration(r.duration_ms)}</div>{(r.first_token_ms ?? 0) > 0 && <div className="text-[10px] text-slate-400">TTFT {formatDuration(r.first_token_ms)}</div>}</td>
                <td className="whitespace-nowrap px-3.5 py-2.5 font-mono text-[11px]"><div>{tok > 0 ? formatTokens(tok) : '-'}</div>{(r.estimated_cost ?? 0) > 0 && <div className="text-[10.5px] font-semibold text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</div>}</td>
                <td className="whitespace-nowrap px-3.5 py-2.5"><span className={`inline-flex rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${st.cls}`}>{st.label}</span></td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
