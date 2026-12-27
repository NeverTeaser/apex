import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity, AlertTriangle, ArrowUpRight, Cpu, HardDrive,
  Loader2, MemoryStick, Pause, RefreshCw, Server, ShieldAlert, ShieldCheck, Trash2, Zap,
} from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { Badge, Btn, PageHeader, Select } from '../components/ui';
import { hubAPI } from '../lib/api';
import { formatBytes, formatTime, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { RunningSandboxResource, SystemInfo, SystemResourceStatus } from '../types/api';

function fmtCores(millicores: number): string {
  if (!Number.isFinite(millicores) || millicores <= 0) return '0';
  const c = millicores / 1000;
  return Number.isInteger(c) ? `${c}` : c.toFixed(1);
}

function fmtGiB(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(1)} GiB`;
  if (bytes >= 1024 ** 2) return `${Math.round(bytes / 1024 ** 2)} MiB`;
  return formatBytes(bytes);
}

function fmtIdle(sec: number, isZh: boolean): string {
  if (!Number.isFinite(sec) || sec <= 0) return isZh ? '刚刚活跃' : 'Just now';
  if (sec < 60) return isZh ? `${sec} 秒` : `${sec}s`;
  const mins = Math.floor(sec / 60);
  if (mins < 60) return isZh ? `${mins} 分钟` : `${mins}m`;
  const hrs = Math.floor(mins / 60);
  const rem = mins % 60;
  return isZh ? `${hrs} 小时 ${rem} 分` : `${hrs}h ${rem}m`;
}

function fmtUptime(sec: number, isZh: boolean): string {
  if (!Number.isFinite(sec) || sec < 60) return isZh ? `${Math.max(0, sec)} 秒` : `${Math.max(0, sec)}s`;
  const mins = Math.floor(sec / 60);
  if (mins < 60) return isZh ? `${mins} 分钟` : `${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return isZh ? `${hrs} 小时 ${mins % 60} 分` : `${hrs}h ${mins % 60}m`;
  const days = Math.floor(hrs / 24);
  return isZh ? `${days} 天 ${hrs % 24} 小时` : `${days}d ${hrs % 24}h`;
}

function meterColor(pct: number): string {
  if (pct >= 85) return 'bg-red-500';
  if (pct >= 70) return 'bg-amber-500';
  return 'bg-emerald-500';
}

export function SystemResourcesPage({
  activeTenant,
  sysInfo,
  onOpenAgent,
  onRefreshAll,
  onNotify,
}: {
  activeTenant: string;
  sysInfo: SystemInfo | null;
  onOpenAgent: (taskName: string) => void;
  onRefreshAll: () => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const isZh = lang === 'zh';
  const confirm = useConfirm();
  const [data, setData] = useState<SystemResourceStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [autoPoll, setAutoPoll] = useState(true);
  const [idleThresholdMin, setIdleThresholdMin] = useState<number>(15);
  const [batchSuspending, setBatchSuspending] = useState(false);
  const [busyTaskKey, setBusyTaskKey] = useState<string>('');

  const load = useCallback(async (force = false) => {
    if (force) setRefreshing(true);
    try {
      const res = await hubAPI.getSystemResources(force);
      setData(res);
    } catch (err) {
      onNotify(t('加载系统资源失败: {err}', 'Failed to load system resources: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, [onNotify, t]);

  useEffect(() => { void load(false); }, [load]);
  useEffect(() => {
    if (!autoPoll) return;
    const timer = window.setInterval(() => void load(false), 10_000);
    return () => window.clearInterval(timer);
  }, [autoPoll, load]);

  const idleCandidateCount = useMemo(() => {
    if (!data) return 0;
    const thrSec = idleThresholdMin * 60;
    return (data.running_sandboxes ?? []).filter((sb) => !sb.active_run && (thrSec === 0 || sb.idle_seconds >= thrSec)).length;
  }, [data, idleThresholdMin]);

  const handleSuspendOne = useCallback(async (sb: RunningSandboxResource) => {
    const key = `${sb.atespace}/${sb.task_name}`;
    setBusyTaskKey(key);
    try {
      await hubAPI.suspendTask(sb.task_name);
      onNotify(t('已休眠实例 {name}', 'Suspended {name}', { name: sb.task_name }), 'ok');
      await load(true);
      onRefreshAll();
    } catch (err) {
      onNotify(t('休眠失败: {err}', 'Suspend failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setBusyTaskKey('');
    }
  }, [load, onNotify, onRefreshAll, t]);

  const handleDeleteOne = useCallback(async (sb: RunningSandboxResource) => {
    if (!(await confirm({
      title: t('删除运行中实例', 'Delete Running Instance'),
      target: `${sb.atespace}/${sb.task_name}`,
      confirmText: t('确认删除', 'Delete'),
      description: t('将删除该实例并释放 {cpu} 核 / {mem}，已发布产物会保留。', 'Deletes this instance and frees {cpu} CPU / {mem}. Published artifacts are preserved.', { cpu: fmtCores(sb.cpu_millicores), mem: fmtGiB(sb.memory_bytes) }),
    }))) return;
    const key = `${sb.atespace}/${sb.task_name}`;
    setBusyTaskKey(key);
    try {
      await hubAPI.deleteTask(sb.task_name);
      onNotify(t('已删除实例 {name}', 'Deleted {name}', { name: sb.task_name }), 'ok');
      await load(true);
      onRefreshAll();
    } catch (err) {
      onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setBusyTaskKey('');
    }
  }, [confirm, load, onNotify, onRefreshAll, t]);

  const handleSuspendIdle = async () => {
    if (batchSuspending || idleCandidateCount === 0) return;
    const desc = idleThresholdMin === 0
      ? t('将休眠 {n} 个空闲实例，正在执行任务的实例会自动跳过。', 'Suspends {n} idle instances. Active runs are skipped automatically.', { n: idleCandidateCount })
      : t('将休眠 {n} 个空闲超过 {m} 分钟的实例，下次调用时会自动唤醒。', 'Suspends {n} instances idle for at least {m} min. They resume automatically on next use.', { n: idleCandidateCount, m: idleThresholdMin });
    if (!(await confirm({ title: t('休眠空闲实例', 'Suspend Idle Instances'), target: t('{n} 个空闲实例', '{n} idle instances', { n: idleCandidateCount }), confirmText: t('确认休眠', 'Suspend'), description: desc }))) return;
    setBatchSuspending(true);
    try {
      const res = await hubAPI.suspendIdleSandboxes(idleThresholdMin);
      const freed = `${fmtCores(res.freed_cpu_millicores)}C / ${fmtGiB(res.freed_memory_bytes)}`;
      onNotify(t('已休眠 {n} 个实例，释放 {freed}', 'Suspended {n} instances, freed {freed}', { n: res.suspended.length, freed }), 'ok');
      await load(true);
      onRefreshAll();
    } catch (err) {
      onNotify(t('批量休眠失败: {err}', 'Batch suspend failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setBatchSuspending(false);
    }
  };

  const pool = data?.pool;
  const infra = data?.infra;
  const rt = data?.runtime;
  const runningList = data?.running_sandboxes ?? [];
  const workers = data?.workers ?? [];
  const nodes = data?.nodes ?? [];
  const alerts = data?.alerts ?? [];
  const pgReady = Boolean(infra?.postgres_ready ?? sysInfo?.postgres?.ready);
  const minioReady = Boolean(infra?.minio_ready ?? sysInfo?.minio?.ready);
  const haReady = Boolean(infra?.ha_bus_ready ?? true);
  const bridgeBinReady = sysInfo ? Boolean(sysInfo.bridge_binary_ready) : true;
  const healthyServices = [pgReady, minioReady, haReady, bridgeBinReady].filter(Boolean).length;
  const runningPct = pool && pool.total_tasks > 0 ? (pool.running_tasks / pool.total_tasks) * 100 : 0;
  const serviceSummaryTip = [
    sysInfo?.ax_server ? `AX: ${sysInfo.ax_server}` : '',
    `PostgreSQL v${infra?.postgres_version || sysInfo?.postgres?.migration_version || 1}`,
    `MinIO ${infra?.minio_bucket || sysInfo?.minio?.bucket || 'ready'} (${infra?.artifact_count ?? 0} files · ${fmtGiB(infra?.artifact_total_bytes ?? 0)})`,
    `HA ${infra?.ha_bus_mode || 'local'}`,
    `agent-bridge ${bridgeBinReady ? 'ready' : 'missing'}`,
    rt ? `Heap ${fmtGiB(rt.heap_alloc_bytes)} · ${fmtUptime(rt.uptime_seconds, isZh)}` : '',
  ].filter(Boolean).join('\n');

  const pollControls = (
    <div className="flex items-center gap-2">
      <button
        type="button"
        onClick={() => setAutoPoll((v) => !v)}
        className={`inline-flex h-7 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium transition ${autoPoll ? 'border-emerald-200 bg-emerald-50/70 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300' : 'border-zinc-200 bg-white text-zinc-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400'}`}
      >
        <span className={`h-1.5 w-1.5 rounded-full ${autoPoll ? 'animate-pulse bg-emerald-500' : 'bg-zinc-300 dark:bg-zinc-600'}`} />
        {autoPoll ? t('自动刷新 10s', 'Auto 10s') : t('已暂停', 'Paused')}
      </button>
      <Btn onClick={() => void load(true)} disabled={refreshing}>
        <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
      </Btn>
    </div>
  );

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <PageHeader
        title={t('系统资源', 'System Resources')}
        icon={<Server className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />}
        badge={data?.collected_at ? (
          <Badge mono>{t('更新于 {time}', 'Updated {time}', { time: formatTime(data.collected_at, lang) })}</Badge>
        ) : undefined}
        actions={pollControls}
      />

      <div className="flex-1 space-y-6 overflow-y-auto px-6 py-5 sm:px-8">
        {loading && !data ? (
          <div aria-hidden="true" className="space-y-6">
            <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2 xl:grid-cols-4">
              {Array.from({ length: 4 }, (_, i) => (
                <div key={i} className="space-y-2.5 rounded-xl border border-zinc-200/80 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#151822]">
                  <div className="h-3.5 w-24 animate-pulse rounded bg-zinc-100 dark:bg-zinc-800" />
                  <div className="h-7 w-2/3 animate-pulse rounded bg-zinc-100 dark:bg-zinc-800" />
                  <div className="h-1.5 w-full animate-pulse rounded-full bg-zinc-100 dark:bg-zinc-800" />
                </div>
              ))}
            </div>
            <div className="space-y-3 rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
              <div className="h-4 w-36 animate-pulse rounded bg-zinc-100 dark:bg-zinc-800" />
              {Array.from({ length: 4 }, (_, i) => (
                <div key={i} className="h-9 w-full animate-pulse rounded bg-zinc-100/80 dark:bg-zinc-800/70" />
              ))}
            </div>
          </div>
        ) : (
          <>
            {/* Alerts / K8s RBAC Notice */}
            {alerts.length > 0 && (
              <div className="space-y-2">
                {alerts.map((al, idx) => (
                  <div
                    key={`${al.code}-${idx}`}
                    className={`flex items-center gap-2.5 rounded-xl border px-4 py-2.5 text-xs font-medium ${al.level === 'critical' ? 'border-red-200 bg-red-50/80 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300' : 'border-amber-200 bg-amber-50/80 text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300'}`}
                  >
                    {al.level === 'critical' ? <ShieldAlert className="h-4 w-4 shrink-0" /> : <AlertTriangle className="h-4 w-4 shrink-0" />}
                    <span>{al.message}</span>
                  </div>
                ))}
              </div>
            )}

            {data && !data.k8s_available && (
              <div className="flex items-center gap-2.5 rounded-xl border border-amber-200 bg-amber-50/80 px-4 py-2.5 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>{t('集群节点详情暂不可用：{err}', 'Cluster node details unavailable: {err}', { err: data.k8s_error || 'N/A' })}</span>
              </div>
            )}

            {/* Elevated Metric Cards */}
            <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2 xl:grid-cols-4">
              {/* CPU */}
              <div className="flex flex-col justify-between rounded-xl border border-zinc-200/80 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#151822]">
                <div className="flex items-center justify-between text-xs text-zinc-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><Cpu className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" /> {t('CPU 资源', 'CPU')}</span>
                  {pool && pool.capacity_cpu_millicores > 0 && (
                    <span className={`font-mono text-xs font-medium tabular-nums ${pool.cpu_utilization_pct >= 85 ? 'text-red-600 dark:text-red-400' : pool.cpu_utilization_pct >= 70 ? 'text-amber-600 dark:text-amber-400' : 'text-zinc-500 dark:text-zinc-400'}`}>{pool.cpu_utilization_pct.toFixed(1)}%</span>
                  )}
                </div>
                <div className="mt-2.5 flex items-baseline gap-1.5 font-mono tabular-nums">
                  <span className="text-2xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">{fmtCores(pool?.allocated_cpu_millicores ?? 0)}</span>
                  <span className="text-xs text-zinc-500 dark:text-zinc-400">/ {pool?.capacity_cpu_millicores ? `${fmtCores(pool.capacity_cpu_millicores)} ${t('核', 'cores')}` : t('未知', 'unknown')}</span>
                </div>
                <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-zinc-100 dark:bg-zinc-800">
                  <div className={`h-full rounded-full transition-all ${meterColor(pool?.cpu_utilization_pct ?? 0)}`} style={{ width: `${Math.min(100, pool?.cpu_utilization_pct ?? 0)}%` }} />
                </div>
                <div className="mt-2 truncate text-xs text-zinc-500 dark:text-zinc-400">
                  {pool?.capacity_cpu_millicores
                    ? t('可用 {avail} 核', '{avail} cores free', { avail: fmtCores(pool.available_cpu_millicores) })
                    : t('已分配 {cpu} 核', '{cpu} cores used', { cpu: fmtCores(pool?.allocated_cpu_millicores ?? 0) })}
                </div>
              </div>

              {/* Memory */}
              <div className="flex flex-col justify-between rounded-xl border border-zinc-200/80 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#151822]">
                <div className="flex items-center justify-between text-xs text-zinc-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><MemoryStick className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" /> {t('内存资源', 'Memory')}</span>
                  {pool && pool.capacity_memory_bytes > 0 && (
                    <span className={`font-mono text-xs font-medium tabular-nums ${pool.memory_utilization_pct >= 85 ? 'text-red-600 dark:text-red-400' : pool.memory_utilization_pct >= 70 ? 'text-amber-600 dark:text-amber-400' : 'text-zinc-500 dark:text-zinc-400'}`}>{pool.memory_utilization_pct.toFixed(1)}%</span>
                  )}
                </div>
                <div className="mt-2.5 flex items-baseline gap-1.5 font-mono tabular-nums">
                  <span className="text-2xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">{fmtGiB(pool?.allocated_memory_bytes ?? 0)}</span>
                  <span className="text-xs text-zinc-500 dark:text-zinc-400">/ {pool?.capacity_memory_bytes ? fmtGiB(pool.capacity_memory_bytes) : t('未知', 'unknown')}</span>
                </div>
                <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-zinc-100 dark:bg-zinc-800">
                  <div className={`h-full rounded-full transition-all ${meterColor(pool?.memory_utilization_pct ?? 0)}`} style={{ width: `${Math.min(100, pool?.memory_utilization_pct ?? 0)}%` }} />
                </div>
                <div className="mt-2 truncate text-xs text-zinc-500 dark:text-zinc-400">
                  {pool?.capacity_memory_bytes
                    ? t('可用 {avail} · Worker {r}/{t}', '{avail} free · {r}/{t} workers', { avail: fmtGiB(pool.available_memory_bytes), r: pool.ready_worker_count, t: pool.worker_count })
                    : t('Worker {r}/{t} 就绪', '{r}/{t} workers ready', { r: pool?.ready_worker_count ?? 0, t: pool?.worker_count ?? 0 })}
                </div>
              </div>

              {/* Instances */}
              <div className="flex flex-col justify-between rounded-xl border border-zinc-200/80 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#151822]">
                <div className="flex items-center justify-between text-xs text-zinc-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><Zap className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" /> {t('运行实例', 'Instances')}</span>
                  {(pool?.active_runs ?? 0) > 0 && <span className="font-mono text-xs font-medium text-amber-600 dark:text-amber-400">{t('{n} 执行中', '{n} running', { n: pool?.active_runs ?? 0 })}</span>}
                </div>
                <div className="mt-2.5 flex items-baseline gap-1.5 font-mono tabular-nums">
                  <span className="text-2xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">{pool?.running_tasks ?? 0}</span>
                  <span className="text-xs text-zinc-500 dark:text-zinc-400">/ {pool?.total_tasks ?? 0} {t('实例', 'total')}</span>
                </div>
                <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-zinc-100 dark:bg-zinc-800">
                  <div className="h-full rounded-full bg-indigo-500 transition-all dark:bg-indigo-400" style={{ width: `${Math.min(100, runningPct)}%` }} />
                </div>
                <div className="mt-2 truncate text-xs text-zinc-500 dark:text-zinc-400">
                  {t('休眠 {s} · 在线 {o} · 执行中 {a}', 'Suspended {s} · Online {o} · Active {a}', { s: pool?.suspended_tasks ?? 0, o: pool?.online_bridges ?? 0, a: pool?.active_runs ?? 0 })}
                </div>
              </div>

              {/* Platform Services */}
              <div title={serviceSummaryTip} className="flex flex-col justify-between rounded-xl border border-zinc-200/80 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#151822]">
                <div className="flex items-center justify-between text-xs text-zinc-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><ShieldCheck className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" /> {t('平台服务', 'Services')}</span>
                  <span className={`text-xs font-medium ${healthyServices === 4 ? 'text-emerald-600 dark:text-emerald-400' : 'text-amber-600 dark:text-amber-400'}`}>
                    {healthyServices === 4 ? t('正常', 'Healthy') : t('异常', 'Degraded')}
                  </span>
                </div>
                <div className="mt-2.5 flex items-baseline gap-1.5 font-mono tabular-nums">
                  <span className="text-2xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">{healthyServices}</span>
                  <span className="text-xs text-zinc-500 dark:text-zinc-400">/ 4 {t('组件就绪', 'ready')}</span>
                </div>
                <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-zinc-100 dark:bg-zinc-800">
                  <div className={`h-full rounded-full transition-all ${healthyServices === 4 ? 'bg-emerald-500' : 'bg-amber-500'}`} style={{ width: `${(healthyServices / 4) * 100}%` }} />
                </div>
                <div className="mt-2 flex items-center gap-2.5 text-xs text-zinc-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1"><span className={`h-1.5 w-1.5 rounded-full ${pgReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />PG</span>
                  <span className="inline-flex items-center gap-1"><span className={`h-1.5 w-1.5 rounded-full ${minioReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />MinIO</span>
                  <span className="inline-flex items-center gap-1"><span className={`h-1.5 w-1.5 rounded-full ${haReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />HA</span>
                  <span className="inline-flex items-center gap-1"><span className={`h-1.5 w-1.5 rounded-full ${bridgeBinReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />Bridge</span>
                </div>
              </div>
            </div>

            {/* Running Instances Card */}
            <div className="overflow-hidden rounded-xl border border-zinc-200/80 bg-white dark:border-zinc-800/80 dark:bg-[#151822]">
              <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-200/70 px-5 py-3.5 dark:border-zinc-800/80">
                <div className="flex items-center gap-2">
                  <Activity className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
                  <h2 className="text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">{t('运行中', 'Running')}</h2>
                  <span className="rounded-md bg-zinc-100 px-1.5 py-0.5 font-mono text-[11px] font-medium text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">{runningList.length}</span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Select
                    ariaLabel={t('空闲休眠阈值', 'Idle suspend threshold')}
                    value={String(idleThresholdMin)}
                    onChange={(v) => setIdleThresholdMin(Number(v))}
                    searchable={false}
                    align="right"
                    className="w-36"
                    options={[
                      { value: '15', label: t('空闲 ≥ 15 分钟', 'Idle ≥ 15 min') },
                      { value: '30', label: t('空闲 ≥ 30 分钟', 'Idle ≥ 30 min') },
                      { value: '60', label: t('空闲 ≥ 60 分钟', 'Idle ≥ 60 min') },
                      { value: '0', label: t('全部空闲实例', 'All idle instances') },
                    ]}
                  />
                  <Btn size="xs" disabled={batchSuspending || idleCandidateCount === 0} onClick={() => void handleSuspendIdle()}>
                    {batchSuspending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Pause className="h-3.5 w-3.5" />}
                    {t('休眠空闲 · {n}', 'Suspend Idle · {n}', { n: idleCandidateCount })}
                  </Btn>
                </div>
              </div>

              {!runningList.length ? (
                <div className="py-10 text-center text-xs text-zinc-500 dark:text-zinc-400">
                  {t('当前无运行中实例', 'No running instances')}
                </div>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-zinc-200/70 bg-zinc-50/80 text-[11.5px] font-medium text-zinc-500 dark:border-zinc-800/80 dark:bg-zinc-900/50 dark:text-zinc-400">
                      <tr>
                        <th className="whitespace-nowrap px-5 py-2.5">{t('实例', 'Instance')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5 text-center">{t('空间', 'Space')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5 text-center">{t('运行时', 'Runtime')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5 text-center">{t('资源', 'Resources')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5 text-center">{t('状态', 'Status')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5 text-center">{t('空闲', 'Idle')}</th>
                        <th className="whitespace-nowrap px-5 py-2.5 text-center">{t('操作', 'Actions')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                      {runningList.map((sb) => {
                        const rowKey = `${sb.atespace}/${sb.task_name}`;
                        const isBusy = busyTaskKey === rowKey;
                        const canOpen = sb.atespace === activeTenant;
                        return (
                          <tr key={rowKey} className="transition hover:bg-zinc-50/90 dark:hover:bg-zinc-800/35">
                            <td className="max-w-[260px] px-5 py-3">
                              {canOpen ? (
                                <button type="button" onClick={() => onOpenAgent(sb.task_name)} className="inline-flex max-w-full items-center gap-1 truncate font-mono font-medium text-zinc-900 hover:text-indigo-600 hover:underline dark:text-zinc-100 dark:hover:text-indigo-400">
                                  <span className="truncate">{sb.task_name}</span>
                                  <ArrowUpRight className="h-3 w-3 shrink-0 opacity-60" />
                                </button>
                              ) : (
                                <div className="flex min-w-0 items-center gap-2">
                                  <span className="truncate font-mono font-medium text-zinc-700 dark:text-zinc-200">{sb.task_name}</span>
                                  <Badge tone="amber">{t('其他空间', 'Other space')}</Badge>
                                </div>
                              )}
                            </td>
                            <td className="whitespace-nowrap px-3 py-3 text-center font-mono text-zinc-500 dark:text-zinc-400">{sb.atespace || 'default'}</td>
                            <td className="whitespace-nowrap px-3 py-3 text-center text-zinc-600 dark:text-zinc-300">{runnerDisplayName(sb.runner, lang)}</td>
                            <td className="whitespace-nowrap px-3 py-3 text-center font-mono tabular-nums text-zinc-700 dark:text-zinc-200">{fmtCores(sb.cpu_millicores)}C / {fmtGiB(sb.memory_bytes)}</td>
                            <td className="whitespace-nowrap px-3 py-3 text-center">
                              {sb.active_run ? (
                                <span className="inline-flex items-center gap-1.5 font-medium text-amber-600 dark:text-amber-400"><span className="h-1.5 w-1.5 rounded-full bg-amber-500" />{t('执行中', 'Running')}</span>
                              ) : sb.bridge_online ? (
                                <span className="inline-flex items-center gap-1.5 text-emerald-600 dark:text-emerald-400"><span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />{t('空闲', 'Idle')}</span>
                              ) : (
                                <span className="inline-flex items-center gap-1.5 text-zinc-500 dark:text-zinc-400"><span className="h-1.5 w-1.5 rounded-full bg-zinc-400" />{t('启动中', 'Starting')}</span>
                              )}
                            </td>
                            <td className="whitespace-nowrap px-3 py-3 text-center font-mono tabular-nums text-zinc-500 dark:text-zinc-400">
                              {sb.active_run ? '—' : fmtIdle(sb.idle_seconds, isZh)}
                            </td>
                            <td className="whitespace-nowrap px-5 py-3 text-center">
                              <div className="inline-flex items-center gap-1">
                                <Btn variant="ghost" size="xs" disabled={isBusy || sb.active_run || !canOpen} title={!canOpen ? t('请先切换至对应空间', 'Switch to that space first') : sb.active_run ? t('执行中不可休眠', 'Cannot suspend while running') : t('休眠实例', 'Suspend instance')} onClick={() => void handleSuspendOne(sb)}>
                                  <Pause className="h-3 w-3" /> {t('休眠', 'Suspend')}
                                </Btn>
                                <Btn variant="ghost" size="icon" className="hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400" disabled={isBusy || !canOpen} aria-label={t('删除实例', 'Delete instance')} title={t('删除实例', 'Delete instance')} onClick={() => void handleDeleteOne(sb)}>
                                  <Trash2 className="h-3.5 w-3.5" />
                                </Btn>
                              </div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </div>

            {/* Worker Pods + Cluster Nodes Cards */}
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
              {/* Worker Pods */}
              <div className="rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
                <div className="mb-3 flex items-center justify-between">
                  <div className="flex items-center gap-2">
                    <Server className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
                    <h2 className="text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">{t('Worker 节点', 'Worker Pods')}</h2>
                    <span className="rounded-md bg-zinc-100 px-1.5 py-0.5 font-mono text-[11px] font-medium text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">{workers.length}</span>
                  </div>
                  <span className="font-mono text-xs tabular-nums text-zinc-500 dark:text-zinc-400">{fmtCores(pool?.capacity_cpu_millicores ?? 0)}C · {fmtGiB(pool?.capacity_memory_bytes ?? 0)}</span>
                </div>
                {!workers.length ? (
                  <div className="py-10 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('未发现 Worker Pod', 'No worker pods found')}</div>
                ) : (
                  <div className="divide-y divide-zinc-100 border-t border-zinc-200/70 dark:divide-zinc-800/60 dark:border-zinc-800/80">
                    {workers.map((w) => (
                      <div key={`${w.namespace}/${w.name}`} className="flex items-center justify-between gap-3 py-3 text-xs">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${w.ready ? 'bg-emerald-500' : 'bg-red-500'}`} />
                            <span className="truncate font-mono font-medium text-zinc-900 dark:text-zinc-100">{w.name}</span>
                            {!w.ready && <Badge tone="red">{w.phase || t('异常', 'NotReady')}</Badge>}
                          </div>
                          <div className="mt-0.5 truncate font-mono text-xs text-zinc-500 dark:text-zinc-400">
                            {w.pool || 'ax-pool'} · {w.node_name || '—'} · {w.pod_ip || '—'}{w.restarts > 0 ? ` · ${t('重启 {n}', 'restarts {n}', { n: w.restarts })}` : ''}
                          </div>
                        </div>
                        <div className="shrink-0 text-right font-mono text-xs tabular-nums text-zinc-700 dark:text-zinc-200">
                          {fmtCores(w.cpu_limit_millicores)}C / {fmtGiB(w.memory_limit_bytes)}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              {/* Cluster Nodes */}
              <div className="rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
                <div className="mb-3 flex items-center justify-between">
                  <div className="flex items-center gap-2">
                    <HardDrive className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
                    <h2 className="text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">{t('集群节点', 'Cluster Nodes')}</h2>
                    <span className="rounded-md bg-zinc-100 px-1.5 py-0.5 font-mono text-[11px] font-medium text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">{nodes.length}</span>
                  </div>
                </div>
                {!nodes.length ? (
                  <div className="py-10 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('暂无节点信息', 'No node info available')}</div>
                ) : (
                  <div className="divide-y divide-zinc-100 border-t border-zinc-200/70 dark:divide-zinc-800/60 dark:border-zinc-800/80">
                    {nodes.map((nd) => (
                      <div key={nd.name} className="flex items-center justify-between gap-3 py-3 text-xs">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${nd.ready ? 'bg-emerald-500' : 'bg-red-500'}`} />
                            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{nd.name}</span>
                            {!nd.ready && <Badge tone="red">NotReady</Badge>}
                          </div>
                          <div className="mt-0.5 truncate font-mono text-xs text-zinc-500 dark:text-zinc-400">
                            {nd.kubelet_version || '—'}{nd.os_image ? ` · ${nd.os_image}` : ''}
                          </div>
                        </div>
                        <div className="shrink-0 text-right font-mono text-xs tabular-nums text-zinc-700 dark:text-zinc-200">
                          <div>{fmtCores(nd.cpu_allocatable_millicores)}C / {fmtGiB(nd.memory_allocatable_bytes)}</div>
                          <div className="text-xs text-zinc-500 dark:text-zinc-400">{t('总 {c}C / {m}', 'Total {c}C / {m}', { c: fmtCores(nd.cpu_capacity_millicores), m: fmtGiB(nd.memory_capacity_bytes) })}</div>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
