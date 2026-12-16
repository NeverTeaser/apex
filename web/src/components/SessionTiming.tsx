import { useEffect, useState } from 'react';
import { ChevronDown, Clock3, GitBranch, Loader2, RefreshCw, Wrench } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { formatCost, formatDuration, formatTime, formatTokens } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AgentRunRecord, GlobalSessionSummary, StartTiming } from '../types/api';
import { sourceMeta, statusMeta } from './TraceDrawer';
import { Btn } from './ui';

const PAGE_SIZE = 10;

function StartValue({ timing }: { timing?: StartTiming }) {
  const { t } = useI18n();
  if (!timing) return <span className="text-slate-500 dark:text-zinc-400"><span>{t('暂无启动记录', 'No startup record')}</span>{t('，下次启动后显示', ', shown after next start')}</span>;
  const elapsed = formatDuration(timing.duration_ms);
  if (timing.pending) return <span className="text-blue-600 dark:text-blue-400">{t('启动中 {elapsed}', 'Starting {elapsed}', { elapsed })}</span>;
  if (timing.failure) return <span className="text-red-500">{timing.failure === 'timeout' ? t('超时', 'Timeout') : t('失败', 'Failed')} {elapsed}</span>;
  return <span>{elapsed}</span>;
}

export function SessionTiming({ session, revision, onTrace }: { session: GlobalSessionSummary; revision: number; onTrace: (id: string) => void }) {
  const { lang, t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const { latest_start: start, latest_wake: wake } = session;
  const sameStart = wake && wake.started_at === start?.started_at;
  const origin = sameStart
    ? t('本会话唤醒', 'Woken by this session')
    : start?.source === 'manual'
      ? t('手动启动', 'Manual start')
      : start?.source === 'create'
        ? t('创建实例', 'Instance created')
        : t('按需唤醒', 'On-demand wake');
  const metrics = [
    [t('最近调用', 'Last Run'), session.last_duration_ms],
    [t('平均耗时', 'Avg Duration'), session.avg_duration_ms],
    [t('累计耗时', 'Total Duration'), session.total_duration_ms],
    [t('平均首响', 'Avg TTFT'), session.avg_first_token_ms],
  ] as const;

  return (
    <div className="max-h-[40%] shrink-0 overflow-y-auto border-b border-slate-100 px-4 py-2.5 text-xs text-slate-500 dark:border-zinc-800 dark:text-zinc-400">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <span className="inline-flex items-center gap-1.5" title={t('从平台发起启动请求到运行时连接成功', 'Time from platform start request to runtime connection')}>
          <Clock3 className="h-3.5 w-3.5 text-blue-500" />{t('实例最近启动', 'Last Instance Start')}
          <strong className="text-slate-900 tabular-nums dark:text-zinc-100"><StartValue timing={start} /></strong>
          {start && <span className="text-[11px]">{t('（{origin} · {time}）', '({origin} · {time})', { origin, time: formatTime(start.started_at, lang) })}</span>}
        </span>
        {wake && !sameStart && <span>{t('本会话最近唤醒', 'Last Session Wake')} <strong><StartValue timing={wake} /></strong> · {formatTime(wake.started_at, lang)}</span>}
        <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}
          className="ml-auto inline-flex items-center gap-1 text-blue-600 hover:underline dark:text-blue-400">
          {t('调用明细', 'Run Details')} <ChevronDown className={`h-3.5 w-3.5 ${expanded ? 'rotate-180' : ''}`} />
        </button>
      </div>
      <dl className="mt-2 grid grid-cols-2 gap-2 lg:grid-cols-4" title={t('调用耗时只统计已结束的调用，包含失败和取消，不含启动等待。首响为首次收到思考、工具调用或回复的耗时。', 'Duration counts completed runs (including failed and canceled), excluding startup wait. TTFT measures time to first thinking, tool call, or reply.')}>
        {metrics.map(([label, value]) => (
          <div key={label} className="flex flex-wrap items-baseline gap-x-2">
            <dt>{label}</dt><dd className="font-mono font-semibold text-slate-800 dark:text-zinc-100">{formatDuration(value)}</dd>
          </div>
        ))}
      </dl>
      {expanded && <SessionRuns session={session} revision={revision} onTrace={onTrace} />}
    </div>
  );
}

function SessionRuns({ session, revision, onTrace }: { session: GlobalSessionSummary; revision: number; onTrace: (id: string) => void }) {
  const { lang, t } = useI18n();
  const [page, setPage] = useState(0);
  const [runs, setRuns] = useState<AgentRunRecord[]>([]);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const { task_name, session_id } = session;

  const runStatusLabel = (status?: string) => {
    if (status === 'completed') return t('成功', 'Success');
    if (status === 'failed') return t('失败', 'Failed');
    if (status === 'canceled') return t('已取消', 'Canceled');
    return t('运行中', 'Running');
  };

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    hubAPI.listRuns({ task: task_name, session_id, limit: PAGE_SIZE, offset: page * PAGE_SIZE })
      .then((d) => { if (active) { setRuns(d.runs || []); setTotal(d.total); } })
      .catch((err) => { if (active) setError((err as Error).message); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [task_name, session_id, page, revision]);

  if (error) return <p role="alert" className="mt-3 text-red-500">{error}</p>;
  if (loading) return <Loader2 className="mx-auto mt-3 h-4 w-4 animate-spin" />;
  if (!runs.length) return <p className="mt-3 text-center">{t('暂无调用记录', 'No run records')}</p>;
  return (
    <div className="mt-3 overflow-x-auto">
      <table className="w-full text-left text-[11px] whitespace-nowrap">
        <thead className="bg-slate-50 dark:bg-zinc-800">
          <tr>{[t('时间', 'Time'), t('状态', 'Status'), t('耗时', 'Duration'), t('首响', 'TTFT'), 'Token', t('费用', 'Cost'), t('链路', 'Trace')].map((h) => <th key={h} className="px-2 py-1.5 font-medium">{h}</th>)}</tr>
        </thead>
        <tbody>
          {runs.map((r) => (
            <tr key={r.id} className="border-b border-slate-100 tabular-nums dark:border-zinc-800">
              <td className="px-2 py-2" title={new Date(r.created_at).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN')}>{formatTime(r.created_at, lang)}</td>
              <td className="px-2" title={r.error_message}>{runStatusLabel(r.status)}</td>
              <td className="px-2 font-medium text-slate-800 dark:text-zinc-100">{formatDuration(r.duration_ms)}</td>
              <td className="px-2">{formatDuration(r.first_token_ms)}</td>
              <td className="px-2">{formatTokens((r.input_tokens || 0) + (r.output_tokens || 0))}</td>
              <td className="px-2">{formatCost(r.estimated_cost, r.cost_currency)}</td>
              <td className="px-2"><button type="button" className="text-blue-600 hover:underline dark:text-blue-400" onClick={() => onTrace(r.id)}>{t('查看链路', 'View Trace')}</button></td>
            </tr>
          ))}
        </tbody>
      </table>
      {total > PAGE_SIZE && (
        <div className="mt-2 flex justify-end gap-3">
          <button type="button" className="disabled:opacity-40" disabled={!page} onClick={() => setPage(page - 1)}>{t('上一页', 'Prev')}</button>
          <span>{page + 1} / {Math.ceil(total / PAGE_SIZE)}</span>
          <button type="button" className="disabled:opacity-40" disabled={(page + 1) * PAGE_SIZE >= total} onClick={() => setPage(page + 1)}>{t('下一页', 'Next')}</button>
        </div>
      )}
    </div>
  );
}

export function SessionTraceList({
  sessionID, runs, loading = false, onRefresh, onSelectRun,
}: {
  sessionID: string;
  runs: AgentRunRecord[];
  loading?: boolean;
  onRefresh?: () => void;
  onSelectRun: (runID: string) => void;
}) {
  const { lang, t } = useI18n();
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-5 py-5">
      <div className="mx-auto max-w-4xl space-y-3">
        <div className="flex items-center justify-between gap-2 text-xs text-slate-500 dark:text-zinc-400">
          <span>{t('当前会话「{sid}」共 {n} 次调用记录（点击查看完整调用链路与 Span 耗时）', '{n} runs in session "{sid}" (click to inspect trace & spans)', { sid: sessionID, n: runs.length })}</span>
          {onRefresh && <Btn size="xs" disabled={loading} onClick={onRefresh}><RefreshCw className={`h-3 w-3 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}</Btn>}
        </div>
        {loading && !runs.length ? (
          <div className="flex items-center justify-center gap-2 py-14 text-xs text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span>{t('正在加载链路记录…', 'Loading traces...')}</span>
          </div>
        ) : !runs.length ? (
          <div className="rounded-xl border border-dashed border-slate-200 bg-white py-16 text-center text-xs text-slate-400 dark:border-zinc-800 dark:bg-zinc-900">
            {t('当前会话暂无调用链路记录', 'No trace runs in this session yet')}
          </div>
        ) : runs.map((r) => {
          const st = statusMeta(r.status, lang), src = sourceMeta(r.source, lang);
          const totalTok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);
          return (
            <button
              key={r.id}
              type="button"
              onClick={() => onSelectRun(r.id)}
              className="flex w-full flex-col gap-2 rounded-xl border border-slate-200 bg-white p-3.5 text-left transition hover:border-blue-300 hover:shadow-xs dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-blue-500/40"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <span className={`inline-flex items-center rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${st.cls}`}>{st.label}</span>
                  <span className={`inline-flex items-center rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${src.cls}`}>{src.label}</span>
                  <span className="font-mono text-[11px] text-slate-400">{r.id}</span>
                </div>
                <div className="flex items-center gap-2 text-[11px] text-slate-400">
                  <span className="font-mono">{formatTime(r.created_at, lang)}</span>
                  <span className="inline-flex items-center gap-1 font-medium text-blue-600 dark:text-blue-400"><GitBranch className="h-3 w-3" /> {t('链路详情', 'Trace')}</span>
                </div>
              </div>
              <div className="line-clamp-2 text-xs font-medium text-slate-800 dark:text-zinc-100">{r.prompt || t('（无输入）', '(empty prompt)')}</div>
              <div className="flex flex-wrap items-center gap-3 font-mono text-[11px] text-slate-500 dark:text-zinc-400">
                {r.model && <span>{r.model}</span>}
                {!!r.duration_ms && <span>{t('耗时', 'Dur')}: {formatDuration(r.duration_ms)}</span>}
                {!!r.first_token_ms && <span>{t('首响', 'TTFT')}: {formatDuration(r.first_token_ms)}</span>}
                {totalTok > 0 && <span>{formatTokens(totalTok)} tok</span>}
                {!!r.tool_call_count && <span className="inline-flex items-center gap-1"><Wrench className="h-3 w-3" /> {r.tool_call_count}</span>}
                {!!r.estimated_cost && <span>{formatCost(r.estimated_cost, r.cost_currency)}</span>}
              </div>
              {r.error_message && <div className="line-clamp-1 text-[11px] text-red-600 dark:text-red-400">{r.error_message}</div>}
            </button>
          );
        })}
      </div>
    </div>
  );
}
