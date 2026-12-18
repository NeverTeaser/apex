import { useEffect, useState } from 'react';
import { ArrowRight, Loader2 } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { formatTime, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { LifecycleReport } from '../types/api';
import { formatDuration, sourceMeta } from './TraceDrawer';
import { CLS, Pager, Select } from './ui';

const PAGE_SIZE = 20, LINK = 'text-blue-600 hover:underline dark:text-blue-400';

export function LifecyclePanel({ task, range, refresh, detailed, onDetails, onOpenAgent, onOpenSessions }: {
  task?: string; range: string; refresh: number; detailed: boolean;
  onDetails: () => void; onOpenAgent?: (task: string) => void; onOpenSessions: (task: string, sessionID?: string) => void;
}) {
  const { lang, t } = useI18n();
  const [kind, setKind] = useState(''), [page, setPage] = useState(0);
  const [report, setReport] = useState<LifecycleReport | null>(null), [error, setError] = useState(''), [loading, setLoading] = useState(true);

  const sources: Record<string, string> = {
    create: t('创建实例', 'Instance Created'),
    manual: t('手动启动', 'Manual Start'),
    wake: t('按需唤醒', 'On-demand Wake'),
    explicit: t('显式创建', 'Explicit Create'),
    historical: t('历史首条记录', 'Historical First Record'),
    ui_chat: t('首次对话', 'First Chat'),
  };
  const failures: Record<string, string> = {
    timeout: t('60 秒内未就绪', 'Not ready within 60s'),
    resume_failed: t('启动请求失败', 'Start request failed'),
    deleted: t('实例已删除', 'Instance deleted'),
    suspended: t('实例已休眠', 'Instance suspended'),
  };

  useEffect(() => {
    let active = true, timer: number | undefined;
    const load = async () => {
      try {
        const data = await hubAPI.lifecycle({ task, range, kind, limit: PAGE_SIZE, offset: page * PAGE_SIZE });
        if (!active) return;
        setReport(data); setError('');
        if (data.starts > data.ready + data.failed) timer = window.setTimeout(load, 3000);
      } catch (err) { if (active) setError((err as Error).message); } finally { if (active) setLoading(false); }
    };
    setLoading(true); void load();
    return () => { active = false; clearTimeout(timer); };
  }, [task, range, kind, page, refresh]);

  if (error) return <div role="alert" className={`${CLS.card} p-4 text-xs text-red-500`}>{t('加载启动与会话记录失败，请刷新重试。', 'Failed to load startup & session records. Please refresh to retry. ')}{error}</div>;
  if (!report) return <Loader2 className="mx-auto h-4 w-4 animate-spin text-slate-400" />;

  const { starts, ready, failed, avg_ready_ms, sessions, historical, events, total } = report;
  const pending = starts - ready - failed, pages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const metrics = [
    ['starts', t('Agent 启动', 'Agent Starts'), starts.toLocaleString(), pending ? t('{n} 个启动中', '{n} starting', { n: pending }) : t('创建实例、手动启动和按需唤醒', 'Created, manual start, and on-demand wake')],
    ['rate', t('启动成功率', 'Start Success Rate'), ready + failed ? `${((100 * ready) / (ready + failed)).toFixed(1)}%` : '—', t('已就绪 {ready} · 失败 {failed}', 'Ready {ready} · Failed {failed}', { ready, failed })],
    ['avg', t('平均就绪耗时', 'Avg Ready Time'), ready ? formatDuration(avg_ready_ms) : '—', !starts ? t('所选时间内暂无启动记录', 'No start records in selected range') : t('从发起启动到运行时连接成功', 'From start request to runtime connected')],
    ['sessions', t('新建会话', 'Sessions Created'), sessions.toLocaleString(), historical ? t('含 {n} 条按历史首条记录估算', 'Includes {n} estimated from earliest record', { n: historical }) : t('含显式创建和首次调用', 'Includes explicit creation and first call')],
  ];

  return (
    <section className={`${CLS.card} text-xs text-slate-600 dark:text-zinc-400`}>
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 pt-4">
        <h3 className="text-sm font-semibold text-slate-900 dark:text-zinc-100">{t('Agent 启动与会话创建', 'Agent Startup & Session Creation')}</h3>
        {!detailed && <button type="button" className={`${LINK} inline-flex items-center gap-1`} onClick={onDetails}>{t('查看明细', 'View Details')} <ArrowRight className="h-3.5 w-3.5" /></button>}
      </div>
      <div className="grid grid-cols-2 gap-4 p-4 lg:grid-cols-4">
        {metrics.map(([key, label, value, note]) => <div key={key}><div>{label}</div><div className="my-1 font-mono text-xl font-bold text-slate-900 dark:text-zinc-100">{value}</div><div className="text-[11.5px]">{note}</div></div>)}
      </div>
      {detailed && (
        <>
          <div className="flex items-center gap-3 border-t border-slate-100 px-4 py-3 dark:border-zinc-800">
            <Select
              ariaLabel={t('事件类型', 'Event type')}
              value={kind}
              onChange={(v) => { setKind(v); setPage(0); }}
              searchable={false}
              className="w-36"
              options={[
                { value: '', label: t('全部事件', 'All Events') },
                { value: 'agent_start', label: t('Agent 启动', 'Agent Start') },
                { value: 'session_create', label: t('会话创建', 'Session Created') },
              ]}
            />
            {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <span>{t('共 {n} 条', '{n} total', { n: total })}</span>}
            {pending > 0 && <span className="text-blue-500">{t('启动中，每 3 秒刷新', 'Starting, refreshing every 3s')}</span>}
          </div>
          <div className="overflow-x-auto">
            <table className="w-full text-left whitespace-nowrap">
              <thead className="bg-slate-50 dark:bg-zinc-800/60">
                <tr>
                  {[
                    t('时间', 'Time'),
                    t('实例', 'Instance'),
                    t('事件', 'Event'),
                    t('来源', 'Source'),
                    t('发起人', 'Initiator'),
                    t('状态', 'Status'),
                    t('启动耗时', 'Start Duration'),
                    t('运行时 / 会话 ID', 'Runtime / Session ID'),
                  ].map((h) => <th key={h} className="px-4 py-2 font-medium">{h}</th>)}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-zinc-800">
                {!events.length && <tr><td colSpan={8} className="py-12 text-center">{t('所选范围内暂无事件', 'No events in selected range')}</td></tr>}
                {events.map((e) => {
                  const start = e.kind === 'agent_start';
                  return (
                    <tr key={e.id} className={CLS.tr}>
                      <td className="px-4 py-3" title={new Date(e.started_at).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN')}>{formatTime(e.started_at, lang)}</td>
                      <td className="px-4 py-3">{onOpenAgent ? <button type="button" onClick={() => onOpenAgent(e.task_name)} className={LINK}>{e.task_name}</button> : e.task_name}</td>
                      <td className="px-4 py-3">{start ? t('Agent 启动', 'Agent Start') : t('会话创建', 'Session Created')}</td>
                      <td className="px-4 py-3">{sources[e.source] || sourceMeta(e.source, lang).label}</td>
                      <td className="px-4 py-3">{e.caller_name || '—'}</td>
                      <td className="px-4 py-3">{e.status === 'failed' ? <span className="text-red-500">{t('失败 · {reason}', 'Failed · {reason}', { reason: failures[e.failure || ''] || t('启动异常', 'Startup error') })}</span> : e.status === 'pending' ? <span className="text-blue-500">{t('启动中', 'Starting')}</span> : <span className="text-emerald-600 dark:text-emerald-400">{start ? t('已就绪', 'Ready') : t('已创建', 'Created')}</span>}</td>
                      <td className="px-4 py-3 font-mono">{start ? formatDuration(e.duration_ms) : '—'}</td>
                      <td className="px-4 py-3 font-mono">{start ? (e.runner ? runnerDisplayName(e.runner, lang) : '—') : e.retired ? t('{id}（已删除）', '{id} (deleted)', { id: e.session_id || '' }) : <button type="button" className={`${LINK} block max-w-60 truncate`} title={e.session_id} onClick={() => onOpenSessions(e.task_name, e.session_id)}>{e.session_id}</button>}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {pages > 1 && <Pager className="p-4" page={page} totalPages={pages} loading={loading} onPage={setPage} />}
        </>
      )}
    </section>
  );
}
