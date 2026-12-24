import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle, Bell, Box, Brain, CheckCircle2, ChevronDown, ChevronRight,
  Clock, Coins, Copy, GitBranch, Loader2, MessageSquare, Minimize2, Sparkles, Wrench, XCircle,
} from 'lucide-react';
import { APP_BASE, hubAPI } from '../lib/api';
import { formatCost, formatDuration, formatTime, formatTokens } from '../lib/format';
import { getLang, useI18n, type Lang } from '../lib/i18n';
import type { RunTraceDetail, TraceRunNode, TraceSpan } from '../types/api';
import { TrajectoryView } from './TrajectoryView';
import { Badge, Btn, Drawer, Spinner, Tabs } from './ui';

export { formatCost, formatDuration, formatTokens };

const SOURCE_MAP: Record<string, { zh: string; en: string; cls: string }> = {
  api_invoke: { zh: 'API 调用', en: 'API Invoke', cls: 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300' },
  openai: { zh: 'OpenAI 接口', en: 'OpenAI API', cls: 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300' },
  a2a: { zh: 'A2A 协议', en: 'A2A Protocol', cls: 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300' },
  team: { zh: 'Agent 团队', en: 'Agent Team', cls: 'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300' },
  collab: { zh: '子 Agent 委派', en: 'Sub-Agent', cls: 'border-purple-200 bg-purple-50 text-purple-700 dark:border-purple-500/30 dark:bg-purple-500/15 dark:text-purple-300' },
  trigger: { zh: '触发器', en: 'Trigger', cls: 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300' },
};
const DEF_SOURCE = { zh: '平台对话', en: 'Platform Chat', cls: 'border-slate-200 bg-slate-100 text-slate-700 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-300' };
export const sourceMeta = (source?: string, lang: Lang = getLang()) => {
  const m = (source && SOURCE_MAP[source]) || DEF_SOURCE;
  return { label: lang === 'en' ? m.en : m.zh, cls: m.cls };
};

const STATUS_MAP: Record<string, { zh: string; en: string; cls: string }> = {
  completed: { zh: '成功', en: 'Succeeded', cls: 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300' },
  failed: { zh: '失败', en: 'Failed', cls: 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-300' },
  canceled: { zh: '已取消', en: 'Canceled', cls: 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300' },
};
const DEF_STATUS = { zh: '运行中', en: 'Running', cls: 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300' };
export const statusMeta = (status?: string, lang: Lang = getLang()) => {
  const m = (status && STATUS_MAP[status]) || DEF_STATUS;
  return { label: lang === 'en' ? m.en : m.zh, cls: m.cls };
};

const SPAN_VIS: Record<string, { bar: string; badge: string; icon: typeof Clock }> = {
  error: { bar: 'bg-red-500', badge: 'text-red-600 dark:text-red-400', icon: AlertCircle },
  queue: { bar: 'bg-slate-400 dark:bg-zinc-500', badge: 'text-slate-500 dark:text-zinc-400', icon: Clock },
  sandbox_boot: { bar: 'bg-cyan-500', badge: 'text-cyan-600 dark:text-cyan-400', icon: Box },
  llm_step: { bar: 'bg-indigo-500', badge: 'text-indigo-600 dark:text-indigo-400', icon: Brain },
  thinking: { bar: 'bg-violet-500', badge: 'text-violet-600 dark:text-violet-400', icon: Brain },
  tool_call: { bar: 'bg-amber-500', badge: 'text-amber-600 dark:text-amber-400', icon: Wrench },
  response: { bar: 'bg-blue-500', badge: 'text-blue-600 dark:text-blue-400', icon: Sparkles },
  compaction: { bar: 'bg-slate-400 dark:bg-zinc-500', badge: 'text-slate-600 dark:text-zinc-300', icon: Minimize2 },
  status: { bar: 'bg-slate-400 dark:bg-zinc-500', badge: 'text-slate-500 dark:text-zinc-400', icon: Clock },
  artifact: { bar: 'bg-emerald-500', badge: 'text-emerald-600 dark:text-emerald-400', icon: Box },
  webhook: { bar: 'bg-cyan-500', badge: 'text-cyan-600 dark:text-cyan-400', icon: Bell },
};

export function hasRunningTraceNode(node?: TraceRunNode | null): boolean {
  if (!node?.run) return false;
  if (node.run.status === 'running') return true;
  return Boolean(node.children?.some((c) => hasRunningTraceNode(c)));
}

export function RunNodeCard({ node, depth, focusRunID, onCopy, onOpenAgent }: {
  node: TraceRunNode; depth: number; focusRunID: string; onCopy?: (text: string) => void; onOpenAgent?: (taskName: string) => void;
}) {
  const { lang, t } = useI18n();
  const [expanded, setExpanded] = useState(true);
  const [openSpans, setOpenSpans] = useState<Record<string, boolean>>({});
  const r = node?.run;
  const spans = Array.isArray(node?.spans) ? node.spans : [];
  const [showIO, setShowIO] = useState(r?.id === focusRunID || depth === 0 || r?.status === 'running');
  const autoOpenedLiveRef = useRef(false);
  const src = sourceMeta(r?.source, lang), st = statusMeta(r?.status, lang);
  useEffect(() => {
    if (r?.status === 'running' && r?.content && !autoOpenedLiveRef.current) {
      autoOpenedLiveRef.current = true;
      setShowIO(true);
    }
  }, [r?.status, r?.content]);
  if (!r) return null;
  const totalMs = Math.max(r.duration_ms || 0, ...spans.map((s) => (s.offset_ms || 0) + Math.max(s.duration_ms || 0, 1)), 1);
  const totalTok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);

  return (
    <div className={depth > 0 ? 'ml-4 border-l-2 border-slate-200 pl-3.5 dark:border-zinc-800' : ''}>
      <div className={`rounded-xl border transition ${r.id === focusRunID ? 'border-blue-300 bg-white shadow-2xs dark:border-blue-500/40 dark:bg-zinc-900' : 'border-slate-200 bg-white dark:border-zinc-800 dark:bg-zinc-900/80'}`}>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 px-3.5 py-2.5 dark:border-zinc-800/80">
          <div className="flex min-w-0 items-center gap-2">
            <button type="button" onClick={() => setExpanded((v) => !v)} className="rounded p-0.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-zinc-800">
              {expanded ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
            </button>
            <button type="button" onClick={() => onOpenAgent?.(r.task_name)} className="truncate text-[13px] font-semibold hover:text-blue-600 dark:hover:text-blue-400">{r.task_name}</button>
            <span className={`inline-flex rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${src.cls}`}>{src.label}</span>
            <span className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${st.cls}`}>
              {r.status === 'running' && <Loader2 className="h-2.5 w-2.5 animate-spin" />}
              {st.label}
            </span>
            {r.model && <Badge mono className="hidden sm:inline-flex">{r.model}</Badge>}
          </div>
          <div className="flex flex-wrap items-center gap-2.5 font-mono text-[11px] text-slate-500 dark:text-zinc-400">
            <span title={t('总耗时', 'Total duration')} className="inline-flex items-center gap-1"><Clock className="h-3 w-3" />{formatDuration(r.duration_ms)}</span>
            {(r.first_token_ms ?? 0) > 0 && <span title={t('首字延迟', 'Time to first token')} className="text-slate-400">TTFT {formatDuration(r.first_token_ms)}</span>}
            {totalTok > 0 && <span title={t('输入 {inTok} / 输出 {outTok}', 'Input {inTok} / Output {outTok}', { inTok: r.input_tokens ?? 0, outTok: r.output_tokens ?? 0 })}>{formatTokens(totalTok)} tok</span>}
            {(r.estimated_cost ?? 0) > 0 && <span className="font-semibold text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</span>}
          </div>
        </div>

        {expanded && (
          <div className="space-y-3 p-3.5">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11.5px] text-slate-500 dark:text-zinc-400">
              <span>Run: <button type="button" onClick={() => onCopy?.(r.id)} className="font-mono text-slate-700 hover:text-blue-600 dark:text-zinc-300">{r.id}</button></span>
              <span>Session: <span className="font-mono text-slate-700 dark:text-zinc-300">{r.session_id || 'default'}</span></span>
              {r.caller_name && <span>{t('调用者:', 'Caller:')} <span className="font-medium text-slate-700 dark:text-zinc-300">{r.caller_type === 'api_key' ? 'Key ' : ''}{r.caller_name}</span></span>}
              <span>{t('开始:', 'Started:')} {formatTime(r.created_at, lang)}</span>
              {totalTok > 0 && <span>Tokens: <span className="font-mono">{formatTokens(r.input_tokens)} in / {formatTokens(r.output_tokens)} out</span></span>}
            </div>

            <div className="rounded-lg border border-slate-200/80 bg-slate-50/70 dark:border-zinc-800 dark:bg-zinc-950/60">
              <button type="button" onClick={() => setShowIO((v) => !v)} className="flex w-full items-center justify-between px-3 py-2 text-left text-xs font-medium text-slate-700 dark:text-zinc-300">
                <span className="inline-flex items-center gap-1.5"><MessageSquare className="h-3.5 w-3.5 text-slate-400" />{t('输入与最终输出', 'Input & Final Output')}</span>
                {showIO ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
              </button>
              {showIO && (
                <div className="space-y-2.5 border-t border-slate-200/80 p-3 dark:border-zinc-800">
                  {[{ key: 'prompt', label: 'Prompt', text: r.prompt || t('无', 'Empty'), raw: r.prompt, h: 'max-h-36' }, ...(r.content ? [{ key: 'output', label: t('输出内容', 'Output'), text: r.content, raw: r.content, h: 'max-h-48' }] : [])].map((b) => (
                    <div key={b.key}>
                      <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-slate-500">
                        <span>{b.label}</span>
                        {onCopy && <button type="button" onClick={() => onCopy(b.raw || '')} className="inline-flex items-center gap-1 text-[10.5px] text-slate-400 hover:text-slate-700"><Copy className="h-3 w-3" /> {t('复制', 'Copy')}</button>}
                      </div>
                      <pre className={`${b.h} overflow-auto whitespace-pre-wrap break-words rounded-md bg-white p-2.5 text-xs ring-1 ring-slate-200/70 dark:bg-zinc-900 dark:ring-zinc-800`}>{b.text}</pre>
                    </div>
                  ))}
                  {r.error_message && <div className="rounded-md border border-red-200 bg-red-50/80 p-2.5 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300"><span className="font-semibold">{t('错误：', 'Error: ')}</span>{r.error_message}</div>}
                </div>
              )}
            </div>

            <div>
              <div className="mb-1.5 flex items-center justify-between text-[11px] font-semibold uppercase tracking-wide text-slate-500">
                <span>{t('执行时间轴 · {n} 步', 'Execution Timeline · {n} steps', { n: spans.length })}</span>
                <span className="font-mono font-normal normal-case">0ms → {formatDuration(totalMs)}</span>
              </div>
              {!spans.length ? <div className="rounded-lg border border-dashed border-slate-200 px-3 py-4 text-center text-xs text-slate-400 dark:border-zinc-800">{t('暂无细粒度事件记录', 'No detailed span events')}</div> : (
                <div className="divide-y divide-slate-100 rounded-lg border border-slate-200/90 dark:divide-zinc-800/80 dark:border-zinc-800">
                  {spans.map((sp: TraceSpan) => {
                    const vis = sp.status === 'error' || sp.kind === 'error' ? SPAN_VIS.error : (SPAN_VIS[sp.kind] || SPAN_VIS.queue);
                    const Icon = vis.icon, leftPct = Math.min(96, Math.max(0, ((sp.offset_ms || 0) / totalMs) * 100));
                    const widthPct = Math.max(1.5, Math.min(100 - leftPct, (Math.max(sp.duration_ms || 1, 1) / totalMs) * 100));
                    const inTok = typeof sp.meta?.input_tokens === 'number' ? sp.meta.input_tokens : 0;
                    const outTok = typeof sp.meta?.output_tokens === 'number' ? sp.meta.output_tokens : 0;
                    const thinkChars = typeof sp.meta?.thinking_chars === 'number' ? sp.meta.thinking_chars : 0;
                    const respChars = typeof sp.meta?.response_chars === 'number' ? sp.meta.response_chars : 0;
                    const toolCalls = typeof sp.meta?.tool_calls === 'number' ? sp.meta.tool_calls : 0;
                    const hasTokenMeta = inTok > 0 || outTok > 0;
                    const hasStatsRow = hasTokenMeta || thinkChars > 0 || respChars > 0 || toolCalls > 0;
                    const hasStepPrefix = /^第\s*\d+\s*步/.test(sp.name);
                    const hasDetail = Boolean(sp.input || sp.output || sp.exit_code !== undefined || sp.kind === 'llm_step' || hasStatsRow);
                    const isOpen = Boolean(openSpans[sp.id]);
                    const outputLabel = sp.kind === 'thinking'
                      ? t('思考内容', 'Thinking')
                      : sp.kind === 'response'
                        ? t('回复内容', 'Response')
                        : sp.kind === 'llm_step'
                          ? t('推理说明', 'Step Note')
                          : t('输出结果', 'Output');
                    return (
                      <div key={sp.id} className="text-xs">
                        <button type="button" disabled={!hasDetail} onClick={() => hasDetail && setOpenSpans((p) => ({ ...p, [sp.id]: !p[sp.id] }))} className={`grid w-full grid-cols-12 items-center gap-2 px-3 py-2 text-left transition ${hasDetail ? 'hover:bg-slate-50 dark:hover:bg-zinc-800/40' : 'cursor-default'}`}>
                          <div className="col-span-5 flex min-w-0 items-center gap-1.5">
                            {hasDetail ? (isOpen ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />) : <span className="inline-block w-3.5 shrink-0" />}
                            <Icon className={`h-3.5 w-3.5 shrink-0 ${vis.badge}`} />
                            {sp.step && !hasStepPrefix ? <span className="shrink-0 font-mono text-[10.5px] text-slate-400">#{sp.step}</span> : null}
                            <span className="truncate font-medium" title={sp.kind === 'queue' ? t('等待响应', 'Waiting for Response') : sp.name}>{sp.kind === 'queue' ? t('等待响应', 'Waiting for Response') : sp.name}</span>
                            {sp.exit_code !== undefined && <Badge mono tone={sp.exit_code === 0 ? 'emerald' : 'red'}>exit {sp.exit_code}</Badge>}
                            {hasTokenMeta && <Badge mono>{formatTokens(inTok + outTok)} tok</Badge>}
                            {sp.kind === 'thinking' && thinkChars > 0 && <Badge mono>{t('{n} 字', '{n} chars', { n: thinkChars })}</Badge>}
                          </div>
                          <div className="col-span-5"><div className="relative h-2.5 overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800"><div className={`absolute top-0 h-full rounded-full ${vis.bar} ${sp.status === 'running' ? 'animate-pulse' : ''}`} style={{ left: `${leftPct}%`, width: `${widthPct}%` }} /></div></div>
                          <div className="col-span-2 text-right font-mono text-[11px] text-slate-500">{formatDuration(sp.duration_ms)}</div>
                        </button>
                        {isOpen && hasDetail && (
                          <div className="space-y-2 border-t border-slate-100 bg-slate-50/80 px-4 py-2.5 dark:border-zinc-800/80 dark:bg-zinc-950/70">
                            {hasStatsRow && (
                              <div className="flex flex-wrap items-center gap-3 font-mono text-[11px] text-slate-500 dark:text-zinc-400">
                                {hasTokenMeta && <><span>{t('输入', 'In')}: {formatTokens(inTok)}</span><span>{t('输出', 'Out')}: {formatTokens(outTok)}</span></>}
                                {thinkChars > 0 && <span>{t('思考', 'Think')}: {thinkChars} {t('字', 'chars')}</span>}
                                {respChars > 0 && <span>{t('回复', 'Reply')}: {respChars} {t('字', 'chars')}</span>}
                                {toolCalls > 0 && <span>{t('工具', 'Tools')}: {toolCalls}</span>}
                              </div>
                            )}
                            {sp.input && <div><div className="mb-0.5 text-[10.5px] font-medium text-slate-500">{t('输入参数', 'Input')}</div><pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded bg-white p-2 font-mono text-[11px] ring-1 ring-slate-200/70 dark:bg-zinc-900 dark:ring-zinc-800">{sp.input}</pre></div>}
                            {sp.output && <div><div className="mb-0.5 text-[10.5px] font-medium text-slate-500">{outputLabel}</div><pre className="max-h-48 overflow-auto whitespace-pre-wrap break-words rounded bg-white p-2 font-mono text-[11px] ring-1 ring-slate-200/70 dark:bg-zinc-900 dark:ring-zinc-800">{sp.output}</pre></div>}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {r.artifacts?.length ? (
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[11px] font-medium text-slate-500">{t('产出文件:', 'Artifacts:')}</span>
                {Array.from(new Map(r.artifacts.map((art) => [art.key || art.download_path || art.filename, art])).values()).map((art) => <a key={art.key || art.download_path || art.filename} href={`${APP_BASE}${art.download_path}`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 rounded-md border border-emerald-200 bg-emerald-50 px-2 py-0.5 text-[11px] font-medium text-emerald-700 hover:bg-emerald-100 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300"><Box className="h-3 w-3" />{art.filename}</a>)}
              </div>
            ) : null}

            {node.deliveries?.length ? (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-slate-500">{t('回调投递记录', 'Webhook Deliveries')}</div>
                {node.deliveries.map((d) => {
                  const actionLabel = d.event === 'run.completed' ? t('执行成功', 'Run Completed')
                    : d.event === 'run.failed' ? t('执行失败', 'Run Failed')
                    : d.event === 'run.canceled' ? t('任务取消', 'Run Canceled')
                    : d.event === 'approval.requested' ? t('人工审批请求', 'Approval Requested')
                    : d.event === 'webhook.ping' ? t('连通性测试', 'Test Ping')
                    : d.event;
                  return (
                  <div key={d.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-slate-200 bg-slate-50/70 px-2.5 py-1.5 text-[11px] dark:border-zinc-800 dark:bg-zinc-950/60">
                    <div className="flex min-w-0 items-center gap-1.5">
                      {d.status === 'succeeded' ? <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-500" /> : <XCircle className="h-3.5 w-3.5 shrink-0 text-red-500" />}
                      <span className="shrink-0 font-medium text-slate-700 dark:text-zinc-200" title={d.event}>{actionLabel}</span><span className="truncate text-slate-500">{d.url}</span>
                    </div>
                    <div className="flex items-center gap-2 font-mono text-slate-500"><span>{formatTime(d.created_at, lang)}</span><span>HTTP {d.http_status || '-'}</span><span>{d.attempts === 1 ? t('{n} 次', '{n} attempt', { n: d.attempts }) : t('{n} 次', '{n} attempts', { n: d.attempts })}</span><span>{formatDuration(d.duration_ms)}</span></div>
                  </div>
                  );
                })}
              </div>
            ) : null}
          </div>
        )}
      </div>
      {expanded && node.children?.length ? <div className="mt-3 space-y-3">{node.children.map((c) => <RunNodeCard key={c.run.id} node={c} depth={depth + 1} focusRunID={focusRunID} onCopy={onCopy} onOpenAgent={onOpenAgent} />)}</div> : null}
    </div>
  );
}

export function TraceDrawer({ runID, onClose, onCopy, onOpenAgent, onOpenSession, onAnalyzeTrace }: {
  runID: string | null; onClose: () => void; onCopy?: (text: string) => void; onOpenAgent?: (taskName: string) => void;
  onOpenSession?: (taskName: string, sessionID: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
}) {
  const { t } = useI18n();
  const [viewMode, setViewMode] = useState<'trajectory' | 'waterfall'>('trajectory');
  const [trace, setTrace] = useState<RunTraceDetail | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const isLive = hasRunningTraceNode(trace?.root);

  useEffect(() => {
    if (!runID) { setTrace(null); setError(null); return; }
    let alive = true;
    setLoading(true); setError(null);
    hubAPI.getRunTrace(runID).then((r) => alive && setTrace(r)).catch((e) => alive && setError((e as Error).message || '__load_trace_failed__')).finally(() => alive && setLoading(false));
    return () => { alive = false; };
  }, [runID]);

  useEffect(() => {
    if (!runID || !isLive) return;
    let alive = true;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      hubAPI.getRunTrace(runID).then((r) => { if (alive) setTrace(r); }).catch(() => { /* ignore transient poll error */ });
    }, 3000);
    return () => { alive = false; window.clearInterval(timer); };
  }, [runID, isLive]);

  const trajRuns = useMemo(() => (trace?.root ? [trace.root] : []), [trace?.root]);
  const trajStatsOverride = useMemo(() => {
    if (!trace) return undefined;
    return {
      totalDurationMs: trace.total_duration_ms,
      turns: 1,
      totalTokens: trace.total_tokens,
      estimatedCost: trace.estimated_cost,
      costCurrency: trace.cost_currency,
    };
  }, [trace]);
  const modeTabs = useMemo(() => [
    { id: 'trajectory' as const, label: t('轨迹', 'Trajectory') },
    { id: 'waterfall' as const, label: t('瀑布流', 'Waterfall') },
  ], [t]);

  const errorText = error === '__load_trace_failed__' ? t('加载调用轨迹失败', 'Failed to load trajectory') : error;
  const rootTask = trace?.root?.run?.task_name;
  const rootSession = trace?.root?.run?.session_id;
  const useFullHeightBody = viewMode === 'trajectory' && !loading && !errorText && Boolean(trace?.root);

  return (
    <Drawer open={Boolean(runID)} width="max-w-4xl" onClose={onClose}
      bodyClassName={useFullHeightBody ? 'flex min-h-0 flex-1 flex-col overflow-hidden' : undefined}
      title={
        <>
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-400"><GitBranch className="h-3.5 w-3.5" /></span>
          <span>{t('调用轨迹', 'Call Trajectory')}</span>
          {isLive && <Badge tone="blue"><Loader2 className="h-2.5 w-2.5 animate-spin" /> {t('实时更新', 'Live')}</Badge>}
        </>
      }
      subtitle={
        <span className="inline-flex flex-wrap items-center gap-2 font-mono text-[11px]">
          {rootTask && (
            onOpenAgent ? (
              <button type="button" onClick={() => onOpenAgent(rootTask)} className="font-semibold text-blue-600 hover:underline dark:text-blue-400">{rootTask}</button>
            ) : <span className="font-semibold text-slate-700 dark:text-zinc-200">{rootTask}</span>
          )}
          {rootSession && (
            rootTask && onOpenSession ? (
              <button
                type="button"
                onClick={() => onOpenSession(rootTask, rootSession)}
                title={t('查看完整会话轨迹', 'Open full session trajectory')}
                className="text-slate-500 hover:text-blue-600 hover:underline dark:text-zinc-400 dark:hover:text-blue-400"
              >
                · {rootSession}
              </button>
            ) : <span className="text-slate-400 dark:text-zinc-500">· {rootSession}</span>
          )}
          <span>· Trace: {trace?.trace_id || runID}</span>
          {onCopy && runID && <button type="button" aria-label={t('复制 Trace ID', 'Copy Trace ID')} title={t('复制 Trace ID', 'Copy Trace ID')} onClick={() => onCopy(trace?.trace_id || runID)} className="rounded p-0.5 text-slate-500 hover:text-slate-800 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/45 dark:text-zinc-400 dark:hover:text-zinc-100"><Copy className="h-3 w-3" /></button>}
        </span>
      }
      headerExtra={
        <div className="flex items-center gap-2">
          <Tabs value={viewMode} onChange={setViewMode} items={modeTabs} />
          {runID && onAnalyzeTrace && (
            <Btn size="xs" variant="soft" onClick={() => onAnalyzeTrace(runID, trace?.root?.run?.task_name, trace?.root?.run?.session_id)}>
              <Sparkles className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" /> {t('AI 分析', 'AI Diagnose')}
            </Btn>
          )}
        </div>
      }
    >
      {loading ? (
        <Spinner label={t('正在加载调用轨迹...', 'Loading trajectory...')} />
      ) : errorText ? (
        <div className="rounded-xl border border-red-200 bg-red-50 p-4 text-sm text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300">{errorText}</div>
      ) : trace?.root ? (
        viewMode === 'trajectory' ? (
          <TrajectoryView
            runs={trajRuns}
            statsOverride={trajStatsOverride}
            isLive={isLive}
            focusRunID={trace.focus_run_id && trace.focus_run_id !== trace.root.run.id ? trace.focus_run_id : null}
            onCopy={onCopy}
            onOpenAgent={onOpenAgent}
          />
        ) : (
          <div className="space-y-4">
            <div className="grid grid-cols-4 gap-2 rounded-xl border border-slate-200 bg-slate-50/80 px-4 py-2.5 dark:border-zinc-800 dark:bg-zinc-950/60">
              {[
                ['dur', t('链路总耗时', 'Total Duration'), formatDuration(trace.total_duration_ms), false],
                ['nodes', t('涉及节点', 'Agents Involved'), trace.total_runs === 1 ? t('{n} 个 Agent', '{n} Agent', { n: trace.total_runs }) : t('{n} 个 Agent', '{n} Agents', { n: trace.total_runs }), false],
                ['tokens', t('总 Token', 'Total Tokens'), formatTokens(trace.total_tokens), false],
                ['cost', t('预估费用', 'Est. Cost'), formatCost(trace.estimated_cost, trace.cost_currency), true],
              ].map(([key, label, val, amber]) => (
                <div key={String(key)}>
                  <div className="flex items-center gap-1 text-[11px] text-slate-600 dark:text-zinc-400">{amber && <Coins className="h-3 w-3 text-amber-500" />}{label}</div>
                  <div className={`mt-0.5 font-mono text-sm font-semibold ${amber ? 'text-amber-700 dark:text-amber-300' : ''}`}>{val}</div>
                </div>
              ))}
            </div>
            <RunNodeCard node={trace.root} depth={0} focusRunID={trace.focus_run_id} onCopy={onCopy} onOpenAgent={onOpenAgent} />
          </div>
        )
      ) : null}
    </Drawer>
  );
}
