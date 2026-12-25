import { useEffect, useMemo, useState } from 'react';
import {
  Activity, Coins, Copy, GitBranch, Loader2, RefreshCw, Send, Sparkles, Wrench,
} from 'lucide-react';
import { hubAPI } from '../lib/api';
import { formatCost, formatDuration, formatTime, formatTokens } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AgentRunRecord, GlobalSessionSummary, RunTraceDetail } from '../types/api';
import { hasRunningTraceNode, RunNodeCard, sourceMeta, statusMeta } from './TraceDrawer';
import { Badge, Btn, Spinner } from './ui';

export function SessionTracesTab({
  session, runs, loading, selectedRunID, onSelectRun, onRefresh,
  onOpenChat, onOpenAgent, onAnalyzeTrace, onCopy, readOnly,
}: {
  session: GlobalSessionSummary;
  runs: AgentRunRecord[];
  loading: boolean;
  selectedRunID: string | null;
  onSelectRun: (runID: string) => void;
  onRefresh: () => void;
  onOpenChat?: () => void;
  onOpenAgent?: (taskName: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
  onCopy: (text: string) => void;
  readOnly: boolean;
}) {
  const { lang, t } = useI18n();
  const [trace, setTrace] = useState<RunTraceDetail | null>(null);
  const [traceLoading, setTraceLoading] = useState(false);
  const [traceError, setTraceError] = useState('');

  const effectiveRun = useMemo(() => {
    if (!runs.length) return null;
    if (selectedRunID) {
      const found = runs.find((r) => r.id === selectedRunID);
      if (found) return found;
    }
    return runs[0];
  }, [runs, selectedRunID]);

  const effectiveRunID = selectedRunID || effectiveRun?.id || null;
  const runSyncKey = effectiveRun
    ? `${effectiveRun.id}:${effectiveRun.status}:${effectiveRun.step_count ?? 0}:${effectiveRun.duration_ms ?? 0}:${effectiveRun.finished_at ?? ''}`
    : '';

  const isLive = effectiveRun?.status === 'running' || hasRunningTraceNode(trace?.root);

  useEffect(() => {
    if (!effectiveRunID) {
      setTrace(null);
      setTraceError('');
      setTraceLoading(false);
      return;
    }
    let alive = true;
    setTraceLoading(true);
    setTraceError('');
    hubAPI.getRunTrace(effectiveRunID)
      .then((res) => { if (alive) setTrace(res); })
      .catch((err) => { if (alive) setTraceError((err as Error).message || '__load_failed__'); })
      .finally(() => { if (alive) setTraceLoading(false); });
    return () => { alive = false; };
  }, [effectiveRunID, runSyncKey]);

  useEffect(() => {
    if (!effectiveRunID || !isLive) return;
    let alive = true;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      hubAPI.getRunTrace(effectiveRunID)
        .then((res) => { if (alive) setTrace(res); })
        .catch(() => { /* ignore transient poll error */ });
    }, 3000);
    return () => { alive = false; window.clearInterval(timer); };
  }, [effectiveRunID, isLive]);

  const errorText = traceError === '__load_failed__' ? t('加载调用链路失败', 'Failed to load trace') : traceError;

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-white dark:bg-zinc-950/50">
      <div className="shrink-0 border-b border-slate-200/80 bg-white px-7 py-3 dark:border-zinc-800 dark:bg-zinc-950">
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
          <div className="rounded-lg border border-slate-200 bg-slate-50/70 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
            <div className="text-[11px] text-slate-600 dark:text-zinc-400">{t('调用次数', 'Total Runs')}</div>
            <div className="mt-0.5 font-mono text-xs font-semibold text-slate-900 tabular-nums dark:text-zinc-100">
              {runs.length || session.run_count}
            </div>
            {session.last_updated_at && (
              <div className="mt-0.5 truncate font-mono text-[11px] text-slate-500 dark:text-zinc-400">
                {formatTime(session.last_updated_at, lang)}
              </div>
            )}
          </div>
          <div className="rounded-lg border border-slate-200 bg-slate-50/70 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
            <div className="text-[11px] text-slate-600 dark:text-zinc-400">{t('最近耗时', 'Last Duration')}</div>
            <div className="mt-0.5 font-mono text-xs font-semibold text-slate-900 tabular-nums dark:text-zinc-100">
              {formatDuration(session.last_duration_ms)}
            </div>
            {session.avg_duration_ms > 0 && (
              <div className="mt-0.5 font-mono text-[11px] text-slate-500 dark:text-zinc-400">
                {t('均值', 'Avg')} {formatDuration(session.avg_duration_ms)}
              </div>
            )}
          </div>
          <div className="rounded-lg border border-slate-200 bg-slate-50/70 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
            <div className="text-[11px] text-slate-600 dark:text-zinc-400">{t('平均首响', 'Avg TTFT')}</div>
            <div className="mt-0.5 font-mono text-xs font-semibold text-slate-900 tabular-nums dark:text-zinc-100">
              {formatDuration(session.avg_first_token_ms)}
            </div>
            {session.total_duration_ms > 0 && (
              <div className="mt-0.5 font-mono text-[11px] text-slate-500 dark:text-zinc-400">
                {t('累计', 'Total')} {formatDuration(session.total_duration_ms)}
              </div>
            )}
          </div>
          <div className="rounded-lg border border-slate-200 bg-slate-50/70 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
            <div className="text-[11px] text-slate-600 dark:text-zinc-400">{t('总 Token', 'Total Tokens')}</div>
            <div className="mt-0.5 font-mono text-xs font-semibold text-slate-900 tabular-nums dark:text-zinc-100">
              {formatTokens(session.total_tokens)}
            </div>
            <div className="mt-0.5 text-[11px] text-slate-500 dark:text-zinc-400">
              {t('{n} 条消息', '{n} msgs', { n: session.message_count })}
            </div>
          </div>
          <div className="rounded-lg border border-slate-200 bg-slate-50/70 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
            <div className="flex items-center gap-1 text-[11px] text-slate-600 dark:text-zinc-400">
              <Coins className="h-3 w-3 text-amber-500" />
              {t('预估费用', 'Est. Cost')}
            </div>
            <div className="mt-0.5 font-mono text-xs font-semibold text-amber-700 tabular-nums dark:text-amber-300">
              {formatCost(session.estimated_cost, session.cost_currency)}
            </div>
          </div>
        </div>
      </div>

      {loading && !runs.length ? (
        <div className="flex flex-1 items-center justify-center gap-2 text-xs text-slate-400">
          <Loader2 className="h-4 w-4 animate-spin" />
          <span>{t('正在加载链路与事件…', 'Loading traces and events...')}</span>
        </div>
      ) : !runs.length ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
          <div className="flex h-12 w-12 items-center justify-center rounded-2xl bg-slate-100 text-slate-400 dark:bg-zinc-900 dark:text-zinc-500">
            <Activity className="h-6 w-6" />
          </div>
          <div className="space-y-1">
            <div className="text-sm font-medium text-slate-700 dark:text-zinc-200">
              {t('当前会话暂无调用与事件记录', 'No runs or events in this session yet')}
            </div>
            <p className="text-xs text-slate-500 dark:text-zinc-400">
              {readOnly
                ? t('该会话目前为只读状态。', 'This session is read-only.')
                : t('发送消息后，调用链路、工具执行与子智能体委派将实时展示于此。', 'Send a message to inspect traces, tool calls, and sub-agent delegations here.')}
            </p>
          </div>
          {!readOnly && onOpenChat && (
            <Btn variant="primary" onClick={onOpenChat}>
              <Send className="h-3.5 w-3.5" /> {t('发送消息', 'Send Message')}
            </Btn>
          )}
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden lg:flex-row">
          <div className="flex max-h-64 w-full shrink-0 flex-col border-b border-slate-200/80 bg-white lg:max-h-none lg:w-[340px] lg:border-r lg:border-b-0 xl:w-[380px] 2xl:w-[420px] dark:border-zinc-800 dark:bg-zinc-950">
            <div className="flex shrink-0 items-center justify-between border-b border-slate-100 px-4 py-2.5 text-xs dark:border-zinc-800/80">
              <span className="font-semibold text-slate-700 dark:text-zinc-200">
                {t('调用记录 · {n}', 'Runs · {n}', { n: runs.length })}
              </span>
              <Btn variant="ghost" size="xs" disabled={loading} onClick={onRefresh}>
                <RefreshCw className={`h-3 w-3 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
              </Btn>
            </div>
            <div className="min-h-0 flex-1 divide-y divide-slate-100 overflow-y-auto dark:divide-zinc-800/80">
              {runs.map((r) => {
                const selected = r.id === effectiveRunID;
                const st = statusMeta(r.status, lang);
                const src = sourceMeta(r.source, lang);
                const totalTok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);
                return (
                  <button
                    key={r.id}
                    type="button"
                    onClick={() => onSelectRun(r.id)}
                    className={`flex w-full flex-col gap-1.5 px-4 py-3 text-left transition ${
                      selected
                        ? 'bg-blue-50/70 ring-1 ring-inset ring-blue-200 dark:bg-blue-500/10 dark:ring-blue-500/30'
                        : 'hover:bg-slate-50 dark:hover:bg-zinc-900/70'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-1.5">
                        <span className={`inline-flex shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-medium ${st.cls}`}>{st.label}</span>
                        <span className={`inline-flex shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-medium ${src.cls}`}>{src.label}</span>
                      </div>
                      <span className="shrink-0 font-mono text-[10.5px] text-slate-400">{formatTime(r.created_at, lang)}</span>
                    </div>
                    <div className="line-clamp-2 text-xs font-medium text-slate-800 dark:text-zinc-100">
                      {r.prompt || t('无输入内容', 'Empty prompt')}
                    </div>
                    {r.status === 'running' && (r.step_summary || r.current_step) && (
                      <div className="truncate text-[11px] text-blue-600 dark:text-blue-400">
                        {r.step_summary || r.current_step}
                      </div>
                    )}
                    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[10.5px] text-slate-500 dark:text-zinc-400">
                      {r.model && <span className="max-w-[140px] truncate" title={r.model}>{r.model}</span>}
                      {!!r.duration_ms && <span>{formatDuration(r.duration_ms)}</span>}
                      {!!r.first_token_ms && <span>TTFT {formatDuration(r.first_token_ms)}</span>}
                      {totalTok > 0 && <span>{formatTokens(totalTok)} tok</span>}
                      {!!r.tool_call_count && (
                        <span className="inline-flex items-center gap-0.5">
                          <Wrench className="h-2.5 w-2.5" /> {r.tool_call_count}
                        </span>
                      )}
                      {!!r.estimated_cost && <span className="text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</span>}
                    </div>
                    {r.error_message && (
                      <div className="line-clamp-1 text-[11px] text-red-600 dark:text-red-400">{r.error_message}</div>
                    )}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto p-5">
            <div className="w-full space-y-4">
              {trace && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-zinc-800 dark:bg-zinc-900">
                  <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
                    <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-400">
                      <GitBranch className="h-3.5 w-3.5" />
                    </span>
                    <span className="font-semibold text-slate-800 dark:text-zinc-100">{t('调用链路详情', 'Trace Detail')}</span>
                    <button
                      type="button"
                      onClick={() => onCopy(trace.trace_id)}
                      className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-slate-50 px-2 py-0.5 font-mono text-[11px] text-slate-600 hover:border-blue-300 hover:text-blue-600 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-300"
                    >
                      <span>{trace.trace_id}</span>
                      <Copy className="h-3 w-3" />
                    </button>
                    {trace.total_runs > 1 && (
                      <Badge tone="violet">
                        {t('涉及 {n} 个智能体', '{n} Agents Involved', { n: trace.total_runs })}
                      </Badge>
                    )}
                    {isLive && (
                      <Badge tone="blue">
                        <Loader2 className="h-2.5 w-2.5 animate-spin" /> {t('实时更新', 'Live')}
                      </Badge>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center gap-3 font-mono text-xs text-slate-600 tabular-nums dark:text-zinc-300">
                    <span>{t('总耗时', 'Total')} <strong>{formatDuration(trace.total_duration_ms)}</strong></span>
                    <span>{formatTokens(trace.total_tokens)} tok</span>
                    {trace.estimated_cost > 0 && (
                      <span className="font-semibold text-amber-700 dark:text-amber-300">
                        {formatCost(trace.estimated_cost, trace.cost_currency)}
                      </span>
                    )}
                    {onAnalyzeTrace && effectiveRunID && (
                      <Btn size="xs" variant="soft" onClick={() => onAnalyzeTrace(effectiveRunID, trace.root?.run?.task_name || session.task_name, session.session_id)}>
                        <Sparkles className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" /> {t('AI 分析', 'AI Diagnose')}
                      </Btn>
                    )}
                  </div>
                </div>
              )}

              {traceLoading && !trace ? (
                <Spinner label={t('正在加载调用链路…', 'Loading trace...')} />
              ) : errorText ? (
                <div role="alert" className="rounded-xl border border-red-200 bg-red-50 p-4 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300">
                  {errorText}
                </div>
              ) : trace?.root ? (
                <RunNodeCard
                  key={`${trace.trace_id}:${trace.focus_run_id}`}
                  node={trace.root}
                  depth={0}
                  focusRunID={trace.focus_run_id}
                  onCopy={onCopy}
                  onOpenAgent={onOpenAgent}
                />
              ) : null}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
