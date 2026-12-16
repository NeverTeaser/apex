import { useCallback, useEffect, useMemo, useState } from 'react';
import { Activity, BarChart3, Clock, Coins, Cpu, ExternalLink, GitBranch, History, MessageSquare, Radio, RefreshCw, Wrench } from 'lucide-react';
import { portalAPI } from '../lib/api';
import type { Assistant, PortalMetricsSnapshot, PortalRunRecord, PortalRunStats, PortalSessionSummary } from '../types';
import { TraceModal } from './TraceModal';
import { Badge, cx, formatCost, formatDuration, formatTime, formatTokens, Loading, RunMetaBar, SearchBox, sourceMeta, StatCard, statusMeta } from './ui';

type ObsTab = 'overview' | 'traces' | 'sessions';
type TimeRange = '24h' | '7d' | '30d' | 'all';
const PAGE = 25;
export function ObservabilityView({ assistants, initialAssistantID = '', onOpenChat }: { assistants: Assistant[]; initialAssistantID?: string; onOpenChat: (assistantID: string, sessionID?: string) => void }) {
  const [tab, setTab] = useState<ObsTab>('overview');
  const [range, setRange] = useState<TimeRange>('7d');
  const [f, setF] = useState({ aid: initialAssistantID, source: '', status: '', q: '', offset: 0, sq: '' });
  const [stat, setStat] = useState<{ stats: PortalRunStats | null; metrics: PortalMetricsSnapshot | null; loading: boolean }>({ stats: null, metrics: null, loading: false });
  const [runs, setRuns] = useState<{ list: PortalRunRecord[]; total: number; loading: boolean }>({ list: [], total: 0, loading: false });
  const [sess, setSess] = useState<{ list: PortalSessionSummary[]; selected: PortalSessionSummary | null; msgs: any[]; loading: boolean; loadingMsgs: boolean }>({ list: [], selected: null, msgs: [], loading: false, loadingMsgs: false });
  const [errorMsg, setErrorMsg] = useState('');
  const [traceID, setTraceID] = useState<string | null>(null);
  useEffect(() => setF((p) => ({ ...p, aid: initialAssistantID, offset: 0 })), [initialAssistantID]);
  const loadStats = useCallback(async () => {
    setStat((p) => ({ ...p, loading: true })); setErrorMsg('');
    try { const r = await portalAPI.getObservabilityStats({ assistant_id: f.aid || undefined, range }); setStat({ stats: r.stats, metrics: r.portal_metrics, loading: false }); }
    catch (e) { setErrorMsg((e as Error).message || '加载统计数据失败'); setStat((p) => ({ ...p, loading: false })); }
  }, [f.aid, range]);
  const loadRuns = useCallback(async () => {
    setRuns((p) => ({ ...p, loading: true }));
    try { const r = await portalAPI.listObservabilityRuns({ assistant_id: f.aid || undefined, source: f.source || undefined, status: f.status || undefined, q: f.q.trim() || undefined, limit: PAGE, offset: f.offset }); setRuns({ list: r.runs || [], total: r.total || 0, loading: false }); }
    catch (e) { setErrorMsg((e as Error).message || '加载调用记录失败'); setRuns((p) => ({ ...p, loading: false })); }
  }, [f.aid, f.source, f.status, f.q, f.offset]);
  const loadSessions = useCallback(async () => {
    setSess((p) => ({ ...p, loading: true }));
    try { const list = (await portalAPI.listObservabilitySessions({ assistant_id: f.aid || undefined, q: f.sq.trim() || undefined, limit: 80 })).sessions || []; setSess((p) => ({ ...p, list, loading: false, selected: p.selected && list.some((s) => s.assistant_id === p.selected!.assistant_id && s.session_id === p.selected!.session_id) ? p.selected : list[0] || null })); }
    catch (e) { setErrorMsg((e as Error).message || '加载对话历史失败'); setSess((p) => ({ ...p, loading: false })); }
  }, [f.aid, f.sq]);
  useEffect(() => { void loadStats(); }, [loadStats]);
  useEffect(() => { if (tab === 'sessions') void loadSessions(); else void loadRuns(); }, [tab, loadRuns, loadSessions]);
  useEffect(() => {
    if (!sess.selected) return setSess((p) => ({ ...p, msgs: [] }));
    let alive = true; setSess((p) => ({ ...p, loadingMsgs: true }));
    portalAPI.getMessages(sess.selected.assistant_id, sess.selected.session_id)
      .then((r) => alive && setSess((p) => ({ ...p, msgs: r.messages || [], loadingMsgs: false })))
      .catch(() => alive && setSess((p) => ({ ...p, msgs: [], loadingMsgs: false })));
    return () => { alive = false; };
  }, [sess.selected?.assistant_id, sess.selected?.session_id]);
  const { stats, metrics } = stat, setFilter = (p: Partial<typeof f>) => setF((prev) => ({ ...prev, offset: 0, ...p }));
  const maxB = useMemo(() => { const ts = stats?.time_series || []; return { runs: Math.max(1, ...ts.map((b) => b.total_runs)), dur: Math.max(1, ...ts.map((b) => b.avg_duration_ms)), cost: Math.max(1e-6, ...ts.map((b) => b.estimated_cost)) }; }, [stats]);
  const costDisplay = useMemo(() => {
    if (!stats) return '¥0.0000';
    const cur = Object.entries(stats.cost_by_currency || {}).filter(([, v]) => v > 0);
    return cur.length > 1 ? cur.map(([c, v]) => formatCost(v, c)).join(' + ') : formatCost(stats.estimated_cost, stats.cost_currency);
  }, [stats]);

  return (
    <div className="h-full overflow-y-auto px-6 py-7 sm:px-8">
      <div className="mx-auto max-w-6xl space-y-5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 className="flex items-center gap-2 text-xl font-bold tracking-tight"><Activity className="h-5 w-5 text-blue-600 dark:text-blue-400" />使用观测与记录</h1>
            <p className="mt-1 text-xs text-slate-500 dark:text-zinc-400">实时追踪各智能体助手的调用耗时、Token 消耗、预估费用、执行链路与历史对话</p>
          </div>
          {metrics && <div className={`${cx.card} inline-flex flex-wrap items-center gap-3 px-3.5 py-2 text-[11px] text-slate-600 shadow-2xs dark:text-zinc-300`}>
            <span className="inline-flex items-center gap-1.5 font-medium text-emerald-600 dark:text-emerald-400"><Radio className="h-3.5 w-3.5" />门户服务在线</span>
            <span className="font-mono">请求 {metrics.total_requests}</span><span className="font-mono">活跃流 {metrics.active_streams}</span><span className="font-mono">网关均耗 {metrics.avg_latency_ms}ms</span>
          </div>}
        </div>
        {errorMsg && <div className={cx.err}>{errorMsg}</div>}

        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="inline-flex rounded-2xl border border-slate-200 bg-white/80 p-1 dark:border-zinc-800 dark:bg-zinc-900">
            {([['overview', '概览与费用', BarChart3], ['traces', `调用链路${runs.total > 0 ? ` (${runs.total})` : ''}`, GitBranch], ['sessions', '对话历史', History]] as const).map(([id, label, Icon]) => (
              <button key={id} type="button" onClick={() => setTab(id)} className={`inline-flex items-center gap-1.5 rounded-xl px-3.5 py-1.5 text-xs font-medium transition ${tab === id ? 'bg-slate-900 text-white shadow-2xs dark:bg-white dark:text-zinc-900' : 'text-slate-600 hover:text-slate-900 dark:text-zinc-400 dark:hover:text-zinc-200'}`}><Icon className="h-3.5 w-3.5" />{label}</button>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <select value={f.aid} onChange={(e) => setFilter({ aid: e.target.value })} className={cx.select}><option value="">全部助手</option>{assistants.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</select>
            <div className="inline-flex rounded-xl border border-slate-200 bg-white p-0.5 text-xs dark:border-zinc-800 dark:bg-zinc-900">
              {([['24h', '24h'], ['7d', '7天'], ['30d', '30天'], ['all', '全部']] as const).map(([id, label]) => (
                <button key={id} type="button" onClick={() => setRange(id)} className={`rounded-lg px-2.5 py-1 text-[11.5px] font-medium transition ${range === id ? 'bg-blue-600 text-white' : 'text-slate-600 hover:text-slate-900 dark:text-zinc-400 dark:hover:text-zinc-100'}`}>{label}</button>
              ))}
            </div>
            <button type="button" onClick={() => { void loadStats(); if (tab === 'sessions') void loadSessions(); else void loadRuns(); }} className={cx.ghost}><RefreshCw className={`h-3.5 w-3.5 ${stat.loading || runs.loading ? 'animate-spin' : ''}`} />刷新</button>
          </div>
        </div>

        <div className="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
          <StatCard label="调用总次数" value={(stats?.total_runs ?? 0).toLocaleString()} icon={<Activity className="h-4 w-4 text-blue-500" />}
            sub={<><span className="text-emerald-600 dark:text-emerald-400">成功率 {stats && stats.total_runs > 0 ? `${(stats.success_rate * 100).toFixed(1)}%` : '-'}</span>{(stats?.failed_runs ?? 0) > 0 && <span className="text-red-600 dark:text-red-400">失败 {stats?.failed_runs}</span>}</>} />
          <StatCard label="平均响应耗时" value={formatDuration(stats?.avg_duration_ms)} icon={<Clock className="h-4 w-4 text-violet-500" />}
            sub={<span className="font-mono">P50 {formatDuration(stats?.p50_duration_ms)} · P95 {formatDuration(stats?.p95_duration_ms)}{(stats?.avg_first_token_ms ?? 0) > 0 ? ` · TTFT ${formatDuration(stats?.avg_first_token_ms)}` : ''}</span>} />
          <StatCard label="Token 消耗" value={formatTokens(stats?.total_tokens)} icon={<Cpu className="h-4 w-4 text-emerald-500" />}
            sub={<span className="font-mono">入 {formatTokens(stats?.input_tokens)} · 出 {formatTokens(stats?.output_tokens)}</span>} />
          <StatCard label="预估费用" value={costDisplay} valueCls="text-amber-700 dark:text-amber-300" icon={<Coins className="h-4 w-4 text-amber-500" />}
            sub={(stats?.estimated_cost ?? 0) > 0 ? '按模型 Token 单价实时核算' : '当前模型未配置计费单价'} />
        </div>

        {tab === 'overview' && (
          <div className="space-y-4">
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
              <div className={`${cx.card} p-4 lg:col-span-2`}>
                <div className="mb-3"><h4 className="text-sm font-semibold">调用量、耗时与费用趋势</h4><p className="text-[11.5px] text-slate-500 dark:text-zinc-400">按{range === '24h' ? '小时' : '天'}聚合展示</p></div>
                {!stats?.time_series.length ? <div className="flex h-44 items-center justify-center rounded-xl border border-dashed border-slate-200 text-xs text-slate-400 dark:border-zinc-800 dark:text-zinc-500">当前时间范围内暂无调用数据</div> : (
                  <div className="space-y-3">
                    <div className="flex h-44 items-end gap-2 overflow-x-auto pb-1 pt-4">
                      {stats.time_series.map((b) => (
                        <div key={b.bucket} className="group flex min-w-[44px] flex-1 flex-col items-center gap-1"
                          title={`${b.bucket}\n调用: ${b.total_runs}（成功 ${b.completed_runs} / 失败 ${b.failed_runs}）\n平均耗时: ${formatDuration(b.avg_duration_ms)}\nToken: ${formatTokens(b.total_tokens)}\n费用: ${formatCost(b.estimated_cost, stats.cost_currency)}`}>
                          <div className="font-mono text-[10px] text-slate-500 dark:text-zinc-400">{b.total_runs}</div>
                          <div className="flex h-28 w-full items-end justify-center gap-1">
                            <div className="w-3 rounded-t bg-blue-500/85 transition group-hover:bg-blue-600" style={{ height: `${Math.max(6, Math.round((b.total_runs / maxB.runs) * 100))}%` }} />
                            <div className="w-2 rounded-t bg-violet-400/80 transition group-hover:bg-violet-500" style={{ height: `${Math.max(4, Math.round((b.avg_duration_ms / maxB.dur) * 100))}%` }} />
                            {b.estimated_cost > 0 && <div className="w-2 rounded-t bg-amber-400/85 transition group-hover:bg-amber-500" style={{ height: `${Math.max(4, Math.round((b.estimated_cost / maxB.cost) * 100))}%` }} />}
                          </div>
                          <div className="truncate text-[10px] text-slate-500 dark:text-zinc-500">{b.bucket.slice(-5)}</div>
                        </div>
                      ))}
                    </div>
                    <div className="flex flex-wrap items-center gap-4 border-t border-slate-100 pt-2 text-[11px] text-slate-500 dark:border-zinc-800 dark:text-zinc-400">
                      {[['bg-blue-500', '调用次数'], ['bg-violet-400', '平均耗时'], ['bg-amber-400', '费用']].map(([c, l]) => <span key={l} className="inline-flex items-center gap-1.5"><span className={`h-2.5 w-2.5 rounded-xs ${c}`} />{l}</span>)}
                    </div>
                  </div>
                )}
              </div>
              <div className={`${cx.card} p-4`}>
                <h4 className="mb-3 text-sm font-semibold">使用来源分布</h4>
                {!stats?.by_source.length ? <div className="flex h-40 items-center justify-center text-xs text-slate-400 dark:text-zinc-500">暂无来源记录</div> : (
                  <div className="space-y-3">{stats.by_source.map((it) => {
                    const pct = stats.total_runs > 0 ? Math.round((it.total_runs / stats.total_runs) * 100) : 0;
                    return (<div key={it.source} className="space-y-1">
                      <div className="flex items-center justify-between text-xs"><Badge {...sourceMeta(it.source)} /><span className="font-mono text-[11.5px] text-slate-600 dark:text-zinc-300">{it.total_runs} 次 ({pct}%) · {formatDuration(it.avg_duration_ms)}</span></div>
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800"><div className="h-full rounded-full bg-blue-500" style={{ width: `${Math.max(4, pct)}%` }} /></div>
                    </div>);
                  })}</div>
                )}
              </div>
            </div>
            {!f.aid && Boolean(stats?.by_assistant.length) && (
              <div className={`${cx.card} overflow-hidden`}>
                <div className="border-b border-slate-100 px-4 py-3 dark:border-zinc-800"><h4 className="text-sm font-semibold">各助手调用与费用排行</h4></div>
                <div className="overflow-x-auto"><table className="w-full text-left text-xs">
                  <thead className={cx.thead}><tr>{['助手名称', '调用次数', '成功率', '平均耗时', 'Token (入/出)', '预估费用'].map((h, i) => <th key={h} className={`px-4 py-2.5 font-medium ${i === 5 ? 'text-right' : ''}`}>{h}</th>)}</tr></thead>
                  <tbody className={cx.div}>{stats!.by_assistant.map((sa) => (
                    <tr key={sa.assistant_id} onClick={() => setFilter({ aid: sa.assistant_id })} className={cx.row}>
                      <td className="px-4 py-2.5 font-semibold text-blue-600 dark:text-blue-400"><span className="inline-flex items-center gap-1.5">{sa.assistant_name}<ExternalLink className="h-3 w-3 opacity-60" /></span></td>
                      <td className="px-4 py-2.5 font-mono">{sa.total_runs}</td>
                      <td className="px-4 py-2.5 font-mono text-emerald-600 dark:text-emerald-400">{sa.total_runs > 0 ? ((sa.completed_runs / sa.total_runs) * 100).toFixed(0) : '0'}%</td>
                      <td className="px-4 py-2.5 font-mono">{formatDuration(sa.avg_duration_ms)}</td>
                      <td className="px-4 py-2.5 font-mono text-slate-500 dark:text-zinc-400">{formatTokens(sa.input_tokens)} / {formatTokens(sa.output_tokens)}</td>
                      <td className="px-4 py-2.5 text-right font-mono font-semibold text-amber-700 dark:text-amber-300">{formatCost(sa.estimated_cost, sa.cost_currency)}</td>
                    </tr>
                  ))}</tbody>
                </table></div>
              </div>
            )}
            <div className={`${cx.card} overflow-hidden`}>
              <div className="flex items-center justify-between border-b border-slate-100 px-4 py-3 dark:border-zinc-800"><h4 className="text-sm font-semibold">最近调用记录</h4><button type="button" onClick={() => setTab('traces')} className="text-xs font-medium text-blue-600 hover:underline dark:text-blue-400">查看全部链路 →</button></div>
              <RunsTable runs={runs.list.slice(0, 8)} loading={runs.loading} onSelect={setTraceID} onOpenAssistant={onOpenChat} />
            </div>
          </div>
        )}

        {tab === 'traces' && (
          <div className="space-y-3">
            <div className={`${cx.card} flex flex-wrap items-center gap-2 p-3`}>
              <SearchBox value={f.q} onChange={(q) => setFilter({ q })} placeholder="搜索提问、回复或记录 ID..." className="min-w-[200px] flex-1" />
              <select value={f.source} onChange={(e) => setFilter({ source: e.target.value })} className={cx.select}><option value="">全部来源</option><option value="ui_chat">门户对话</option><option value="team">专家团队</option><option value="collab">助手协同</option><option value="api_invoke">接口调用</option></select>
              <select value={f.status} onChange={(e) => setFilter({ status: e.target.value })} className={cx.select}><option value="">全部状态</option><option value="completed">成功</option><option value="failed">失败</option><option value="running">执行中</option><option value="canceled">已取消</option></select>
            </div>
            <div className={`${cx.card} overflow-hidden`}>
              <RunsTable runs={runs.list} loading={runs.loading} onSelect={setTraceID} onOpenAssistant={onOpenChat} />
              {runs.total > PAGE && (
                <div className="flex items-center justify-between border-t border-slate-100 px-4 py-2.5 text-xs text-slate-500 dark:border-zinc-800 dark:text-zinc-400">
                  <span>共 {runs.total} 条 · 第 {Math.floor(f.offset / PAGE) + 1} / {Math.max(1, Math.ceil(runs.total / PAGE))} 页</span>
                  <div className="flex items-center gap-2">
                    <button type="button" disabled={f.offset === 0} onClick={() => setF((p) => ({ ...p, offset: Math.max(0, p.offset - PAGE) }))} className={cx.ghost}>上一页</button>
                    <button type="button" disabled={f.offset + PAGE >= runs.total} onClick={() => setF((p) => ({ ...p, offset: p.offset + PAGE }))} className={cx.ghost}>下一页</button>
                  </div>
                </div>
              )}
            </div>
          </div>
        )}

        {tab === 'sessions' && (
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
            <div className={`${cx.card} flex h-[540px] flex-col overflow-hidden lg:col-span-4`}>
              <div className="border-b border-slate-100 p-3 dark:border-zinc-800"><SearchBox value={f.sq} onChange={(sq) => setF((p) => ({ ...p, sq }))} placeholder="搜索会话内容或助手..." /></div>
              <div className={`${cx.div} flex-1 overflow-y-auto`}>
                {sess.loading ? <Loading text="加载会话..." /> : !sess.list.length ? <div className="p-6 text-center text-xs text-slate-400">暂无对话历史</div> : sess.list.map((s) => (
                  <button key={`${s.assistant_id}:${s.session_id}`} type="button" onClick={() => setSess((p) => ({ ...p, selected: s }))}
                    className={`w-full px-3.5 py-3 text-left transition ${sess.selected?.assistant_id === s.assistant_id && sess.selected?.session_id === s.session_id ? 'bg-blue-50/70 dark:bg-blue-500/10' : 'hover:bg-slate-50 dark:hover:bg-zinc-800/40'}`}>
                    <div className="flex items-center justify-between gap-2"><span className="truncate text-xs font-semibold">{s.assistant_name}</span><span className="shrink-0 text-[10.5px] text-slate-400">{formatTime(s.last_updated_at)}</span></div>
                    <span className="mt-1 inline-block rounded-md bg-slate-100 px-1.5 py-0.5 font-mono text-[10px] text-slate-600 dark:bg-zinc-800 dark:text-zinc-300">{s.session_id}</span>
                    <div className="mt-1.5 line-clamp-1 text-[11.5px] text-slate-500 dark:text-zinc-400">{s.last_prompt || s.last_message || '(无内容预览)'}</div>
                    <div className="mt-1 flex items-center justify-between font-mono text-[10.5px] text-slate-400"><span>{s.run_count} 轮 · {s.message_count} 条消息</span>{s.estimated_cost > 0 && <span className="text-amber-600 dark:text-amber-400">{formatCost(s.estimated_cost, s.cost_currency)}</span>}</div>
                  </button>
                ))}
              </div>
            </div>
            <div className={`${cx.card} flex h-[540px] flex-col overflow-hidden lg:col-span-8`}>
              {sess.selected ? (<>
                <div className="flex shrink-0 items-center justify-between border-b border-slate-100 px-4 py-3 dark:border-zinc-800">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2"><MessageSquare className="h-4 w-4 text-blue-500" /><span className="truncate text-xs font-semibold">{sess.selected.assistant_name} / {sess.selected.session_id}</span></div>
                    <div className="mt-0.5 font-mono text-[11px] text-slate-500 dark:text-zinc-400">共 {sess.selected.run_count} 次调用 · {formatTokens(sess.selected.total_tokens)} tokens · {formatCost(sess.selected.estimated_cost, sess.selected.cost_currency)}</div>
                  </div>
                  <button type="button" onClick={() => onOpenChat(sess.selected!.assistant_id, sess.selected!.session_id)} className={cx.btn}>继续对话</button>
                </div>
                <div className="flex-1 space-y-3 overflow-y-auto p-4">
                  {sess.loadingMsgs ? <Loading text="加载对话内容..." /> : !sess.msgs.length ? <div className="py-12 text-center text-xs text-slate-400">该会话暂无消息</div> : sess.msgs.map((msg, i) => (
                    <div key={i} className={`flex ${msg.role === 'user' ? 'justify-end' : 'justify-start'}`}>
                      <div className={`max-w-[85%] rounded-2xl px-3.5 py-2.5 text-xs ${msg.role === 'user' ? 'bg-blue-600 text-white' : 'border border-slate-200 bg-slate-50/80 text-slate-800 dark:border-zinc-800 dark:bg-zinc-950/70 dark:text-zinc-200'}`}>
                        <div className="whitespace-pre-wrap break-words leading-relaxed">{msg.content}</div>
                        {msg.role !== 'user' && <RunMetaBar msg={msg} onTrace={setTraceID} toolCalls={(msg.steps || []).filter((s: any) => s.kind === 'tool_call').length} />}
                      </div>
                    </div>
                  ))}
                </div>
              </>) : <div className="flex flex-1 items-center justify-center text-xs text-slate-400">请选择左侧会话查看完整对话记录</div>}
            </div>
          </div>
        )}
      </div>
      <TraceModal runID={traceID} onClose={() => setTraceID(null)} onOpenAssistant={(aid) => onOpenChat(aid)} />
    </div>
  );
}

function RunsTable({ runs, loading, onSelect, onOpenAssistant }: { runs: PortalRunRecord[]; loading: boolean; onSelect: (id: string) => void; onOpenAssistant: (id: string) => void }) {
  if (loading && !runs.length) return <Loading text="加载调用记录..." cls="h-36 text-xs text-slate-400" />;
  if (!runs.length) return <div className="py-12 text-center text-xs text-slate-400">暂无调用记录，和智能体助手发起对话后将自动出现在这里</div>;
  return (
    <div className="overflow-x-auto"><table className="w-full text-left text-xs">
      <thead className={cx.thead}><tr>{['时间', '智能体助手', '来源', '提问摘要', '耗时 / TTFT', 'Token / 费用', '状态'].map((h) => <th key={h} className="px-4 py-2.5 font-medium">{h}</th>)}</tr></thead>
      <tbody className={cx.div}>{runs.map((r) => {
        const tok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);
        return (
          <tr key={r.id} onClick={() => onSelect(r.id)} className={cx.row}>
            <td className="whitespace-nowrap px-4 py-2.5 font-mono text-[11px] text-slate-500 dark:text-zinc-400">{formatTime(r.created_at)}</td>
            <td className="whitespace-nowrap px-4 py-2.5">{r.assistant_id ? <button type="button" onClick={(e) => { e.stopPropagation(); onOpenAssistant(r.assistant_id!); }} className="font-semibold text-blue-600 hover:underline dark:text-blue-400">{r.assistant_name}</button> : <span className="font-semibold">{r.assistant_name}</span>}</td>
            <td className="whitespace-nowrap px-4 py-2.5"><Badge {...sourceMeta(r.source)} size="text-[10px]" /></td>
            <td className="max-w-[260px] px-4 py-2.5"><div className="truncate font-medium">{r.prompt || '(空)'}</div>
              <div className="mt-0.5 flex items-center gap-2 font-mono text-[10.5px] text-slate-400"><span>{r.session_id}</span>{(r.tool_call_count ?? 0) > 0 && <span className="inline-flex items-center gap-0.5 text-amber-600 dark:text-amber-400"><Wrench className="h-2.5 w-2.5" />{r.tool_call_count}</span>}{r.parent_run_id && <span className="inline-flex items-center gap-0.5 text-purple-600 dark:text-purple-400"><GitBranch className="h-2.5 w-2.5" />协同子链路</span>}</div>
            </td>
            <td className="whitespace-nowrap px-4 py-2.5 font-mono text-[11px]"><div className="font-medium">{formatDuration(r.duration_ms)}</div>{(r.first_token_ms ?? 0) > 0 && <div className="text-[10px] text-slate-400">TTFT {formatDuration(r.first_token_ms)}</div>}</td>
            <td className="whitespace-nowrap px-4 py-2.5 font-mono text-[11px]"><div>{tok > 0 ? formatTokens(tok) : '-'}</div>{(r.estimated_cost ?? 0) > 0 && <div className="text-[10.5px] font-semibold text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</div>}</td>
            <td className="whitespace-nowrap px-4 py-2.5"><Badge {...statusMeta(r.status)} /></td>
          </tr>
        );
      })}</tbody>
    </table></div>
  );
}
