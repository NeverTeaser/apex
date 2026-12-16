import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity, AlertTriangle, ArrowUpRight, Box, Cpu, Database, HardDrive,
  Loader2, MemoryStick, Pause, RefreshCw, Server, ShieldAlert, Trash2, Zap,
} from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { Badge, Btn, CLS, Select } from '../components/ui';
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
      onNotify(t('已休眠实例 {name}，算力已释放', 'Suspended {name}, capacity freed', { name: sb.task_name }), 'ok');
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
      title: t('删除运行中实例', 'Delete Running Sandbox'),
      target: `${sb.atespace}/${sb.task_name}`,
      confirmText: t('确认删除', 'Delete'),
      description: t('将立即销毁该沙箱容器并释放 {cpu} 核 / {mem} 算力，已发布产物会保留。', 'Destroys this sandbox immediately and frees {cpu} CPU / {mem}. Published artifacts are preserved.', { cpu: fmtCores(sb.cpu_millicores), mem: fmtGiB(sb.memory_bytes) }),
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
      ? t('将休眠全部 {n} 个当前非繁忙运行中沙箱（自动跳过正在执行任务的实例），并立即释放其 CPU/内存槽位。', 'Suspends all {n} non-busy running sandboxes (active runs are automatically skipped) and immediately frees their CPU/memory slots.', { n: idleCandidateCount })
      : t('将休眠 {n} 个闲置超过 {m} 分钟的运行中沙箱（自动跳过正在执行任务的实例），下次调用时会自动唤醒恢复。', 'Suspends {n} sandboxes idle for >= {m} min (active runs are automatically skipped). They auto-resume on next invocation.', { n: idleCandidateCount, m: idleThresholdMin });
    if (!(await confirm({ title: t('一键休眠闲置实例', 'Suspend Idle Sandboxes'), target: t('{n} 个闲置沙箱', '{n} idle sandboxes', { n: idleCandidateCount }), confirmText: t('立即休眠释放', 'Suspend Now'), description: desc }))) return;
    setBatchSuspending(true);
    try {
      const res = await hubAPI.suspendIdleSandboxes(idleThresholdMin);
      const freed = `${fmtCores(res.freed_cpu_millicores)}C / ${fmtGiB(res.freed_memory_bytes)}`;
      onNotify(t('已休眠 {n} 个实例，释放 {freed}', 'Suspended {n} sandboxes, freed {freed}', { n: res.suspended.length, freed }), 'ok');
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
  const allServicesHealthy = Boolean(data) && pgReady && minioReady && haReady && bridgeBinReady;

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className={`${CLS.header} flex flex-wrap items-center justify-between gap-3`}>
        <div className="flex items-center gap-2.5">
          <h1 className="text-[17px] font-semibold tracking-tight">{t('系统资源与算力池', 'System Resources & Pool')}</h1>
          <Badge tone="indigo">{t('管理员视图', 'Admin')}</Badge>
          {data?.collected_at && (
            <span className="font-mono text-[11px] text-slate-400">
              {t('更新于 {time}', 'Updated {time}', { time: formatTime(data.collected_at, lang) })}
            </span>
          )}
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => setAutoPoll((v) => !v)}
            className={`inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition ${autoPoll ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300' : 'border-slate-200 bg-white text-slate-500 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-400'}`}
          >
            <span className={`h-1.5 w-1.5 rounded-full ${autoPoll ? 'animate-pulse bg-emerald-500' : 'bg-slate-300 dark:bg-zinc-600'}`} />
            {autoPoll ? t('自动刷新 10s', 'Auto 10s') : t('已暂停轮询', 'Paused')}
          </button>
          <Btn onClick={() => void load(true)} disabled={refreshing}>
            <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
          </Btn>
        </div>
      </header>

      <div className="flex-1 space-y-5 overflow-y-auto px-7 py-5">
        {loading && !data ? (
          <div className="flex items-center justify-center gap-2 py-20 text-xs text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" /> {t('正在采集集群与算力池资源状态...', 'Collecting cluster & worker pool metrics...')}
          </div>
        ) : (
          <>
            {/* Alerts / K8s RBAC Notice */}
            {alerts.length > 0 && (
              <div className="space-y-2">
                {alerts.map((al, idx) => (
                  <div
                    key={`${al.code}-${idx}`}
                    className={`flex items-center gap-2.5 rounded-xl border px-4 py-2.5 text-xs font-medium ${al.level === 'critical' ? 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300' : 'border-amber-200 bg-amber-50 text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300'}`}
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
                <span>{t('宿主机与 Worker Pod 详情暂不可用：{err}（已降级展示运行中沙箱配额与基础组件状态）', 'Cluster node/worker details unavailable: {err} (showing sandbox allocations and infra status)', { err: data.k8s_error || 'N/A' })}</span>
              </div>
            )}

            {/* Core Service Health Strip (moved from Sidebar for a cleaner navigation bar) */}
            <div className={`${CLS.card} flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs`}>
              <div className="flex items-center gap-2.5">
                <span className={`h-2.5 w-2.5 shrink-0 rounded-full ${allServicesHealthy ? 'bg-emerald-500' : 'animate-pulse bg-amber-500'}`} />
                <span className="font-semibold text-slate-900 dark:text-zinc-100">
                  {allServicesHealthy ? t('平台服务正常', 'All Services Healthy') : t('部分组件降级或连接中', 'Degraded / Connecting')}
                </span>
                {sysInfo?.ax_server && (
                  <span className="hidden font-mono text-[11px] text-slate-400 sm:inline">AX: {sysInfo.ax_server}</span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2 font-mono text-[11px]">
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200/80 bg-slate-50 px-2.5 py-1 text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
                  <span className={`h-1.5 w-1.5 rounded-full ${pgReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />
                  PostgreSQL {pgReady ? `v${infra?.postgres_version || sysInfo?.postgres?.migration_version || 1}` : t('连接中', 'Connecting')}
                </span>
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200/80 bg-slate-50 px-2.5 py-1 text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
                  <span className={`h-1.5 w-1.5 rounded-full ${minioReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />
                  MinIO / S3 {minioReady ? (infra?.minio_bucket || sysInfo?.minio?.bucket || 'ready') : t('连接中', 'Connecting')}
                </span>
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200/80 bg-slate-50 px-2.5 py-1 text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
                  <span className={`h-1.5 w-1.5 rounded-full ${haReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />
                  HA {infra?.ha_bus_mode || 'local'}
                </span>
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200/80 bg-slate-50 px-2.5 py-1 text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
                  <span className={`h-1.5 w-1.5 rounded-full ${bridgeBinReady ? 'bg-emerald-500' : 'bg-amber-500'}`} />
                  agent-bridge {bridgeBinReady ? t('就绪', 'ready') : t('缺失', 'missing')}
                </span>
              </div>
            </div>

            {/* 4 KPI Overview Cards */}
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
              {/* CPU Pool */}
              <div className={`${CLS.card} p-4`}>
                <div className="flex items-center justify-between text-xs text-slate-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><Cpu className="h-3.5 w-3.5 text-blue-500" /> {t('算力池 CPU', 'Worker Pool CPU')}</span>
                  {pool && pool.capacity_cpu_millicores > 0 && (
                    <Badge tone={pool.cpu_utilization_pct >= 85 ? 'red' : pool.cpu_utilization_pct >= 70 ? 'amber' : 'emerald'} mono>{pool.cpu_utilization_pct.toFixed(1)}%</Badge>
                  )}
                </div>
                <div className="mt-2 flex items-baseline gap-1.5 font-mono">
                  <span className="text-2xl font-bold text-slate-900 dark:text-zinc-100">{fmtCores(pool?.allocated_cpu_millicores ?? 0)}</span>
                  <span className="text-xs text-slate-400">/ {pool?.capacity_cpu_millicores ? `${fmtCores(pool.capacity_cpu_millicores)} ${t('核', 'cores')}` : t('未知上限', 'unknown cap')}</span>
                </div>
                {pool && pool.capacity_cpu_millicores > 0 && (
                  <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800">
                    <div className={`h-full rounded-full transition-all ${meterColor(pool.cpu_utilization_pct)}`} style={{ width: `${Math.min(100, pool.cpu_utilization_pct)}%` }} />
                  </div>
                )}
                <div className="mt-2.5 text-[11px] text-slate-500 dark:text-zinc-400">
                  {pool?.capacity_cpu_millicores
                    ? t('约可再调度 {std} 标准(0.5C) · {pro} 专业(1C)', 'Est. headroom: {std} std (0.5C) · {pro} pro (1C)', { std: pool.estimated_standard_slots, pro: pool.estimated_pro_slots })
                    : t('当前已分配 {cpu} 核给运行中沙箱', '{cpu} cores allocated to running sandboxes', { cpu: fmtCores(pool?.allocated_cpu_millicores ?? 0) })}
                </div>
              </div>

              {/* Memory Pool */}
              <div className={`${CLS.card} p-4`}>
                <div className="flex items-center justify-between text-xs text-slate-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><MemoryStick className="h-3.5 w-3.5 text-violet-500" /> {t('算力池内存', 'Worker Pool Memory')}</span>
                  {pool && pool.capacity_memory_bytes > 0 && (
                    <Badge tone={pool.memory_utilization_pct >= 85 ? 'red' : pool.memory_utilization_pct >= 70 ? 'amber' : 'emerald'} mono>{pool.memory_utilization_pct.toFixed(1)}%</Badge>
                  )}
                </div>
                <div className="mt-2 flex items-baseline gap-1.5 font-mono">
                  <span className="text-2xl font-bold text-slate-900 dark:text-zinc-100">{fmtGiB(pool?.allocated_memory_bytes ?? 0)}</span>
                  <span className="text-xs text-slate-400">/ {pool?.capacity_memory_bytes ? fmtGiB(pool.capacity_memory_bytes) : t('未知上限', 'unknown cap')}</span>
                </div>
                {pool && pool.capacity_memory_bytes > 0 && (
                  <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800">
                    <div className={`h-full rounded-full transition-all ${meterColor(pool.memory_utilization_pct)}`} style={{ width: `${Math.min(100, pool.memory_utilization_pct)}%` }} />
                  </div>
                )}
                <div className="mt-2.5 text-[11px] text-slate-500 dark:text-zinc-400">
                  {pool?.capacity_memory_bytes
                    ? t('剩余 {avail} · 就绪 Worker {r}/{t}', 'Free {avail} · Ready workers {r}/{t}', { avail: fmtGiB(pool.available_memory_bytes), r: pool.ready_worker_count, t: pool.worker_count })
                    : t('就绪 Worker {r}/{t}', 'Ready workers {r}/{t}', { r: pool?.ready_worker_count ?? 0, t: pool?.worker_count ?? 0 })}
                </div>
              </div>

              {/* Sandbox & Bridges */}
              <div className={`${CLS.card} p-4`}>
                <div className="flex items-center justify-between text-xs text-slate-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><Zap className="h-3.5 w-3.5 text-emerald-500" /> {t('沙箱实例与连接', 'Sandboxes & Bridges')}</span>
                  {(pool?.active_runs ?? 0) > 0 && <Badge tone="amber">{t('{n} 执行中', '{n} active', { n: pool?.active_runs ?? 0 })}</Badge>}
                </div>
                <div className="mt-2 flex items-baseline gap-2 font-mono">
                  <span className="text-2xl font-bold text-slate-900 dark:text-zinc-100">{pool?.running_tasks ?? 0}</span>
                  <span className="text-xs text-slate-400">{t('运行中', 'running')} / {pool?.total_tasks ?? 0} {t('总计', 'total')}</span>
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2 text-[11px] text-slate-500 dark:text-zinc-400">
                  <span>{t('休眠 {n}', 'Suspended {n}', { n: pool?.suspended_tasks ?? 0 })}</span>
                  <span>·</span>
                  <span>{t('在线桥接 {n}', 'Online bridges {n}', { n: pool?.online_bridges ?? 0 })}</span>
                  <span>·</span>
                  <span>{t('活跃任务 {n}', 'Active runs {n}', { n: pool?.active_runs ?? 0 })}</span>
                </div>
              </div>

              {/* Infra & Control Plane */}
              <div className={`${CLS.card} p-4`}>
                <div className="flex items-center justify-between text-xs text-slate-500 dark:text-zinc-400">
                  <span className="inline-flex items-center gap-1.5 font-medium"><Database className="h-3.5 w-3.5 text-indigo-500" /> {t('存储与控制面', 'Storage & Control Plane')}</span>
                  <Badge tone={infra?.postgres_ready && infra?.minio_ready ? 'emerald' : 'amber'}>{infra?.postgres_ready && infra?.minio_ready ? t('正常', 'Healthy') : t('降级', 'Degraded')}</Badge>
                </div>
                <div className="mt-2 flex items-baseline gap-2 font-mono">
                  <span className="text-lg font-bold text-slate-900 dark:text-zinc-100">PG v{infra?.postgres_version ?? 0}</span>
                  <span className="text-xs text-slate-400">· {infra?.artifact_count ?? 0} {t('产物', 'files')} ({fmtGiB(infra?.artifact_total_bytes ?? 0)})</span>
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-1.5 font-mono text-[10.5px] text-slate-500 dark:text-zinc-400">
                  <span>Heap {fmtGiB(rt?.heap_alloc_bytes ?? 0)}</span>
                  <span>·</span>
                  <span>{rt?.goroutines ?? 0} goroutines</span>
                  <span>·</span>
                  <span>{fmtUptime(rt?.uptime_seconds ?? 0, isZh)}</span>
                </div>
              </div>
            </div>

            {/* Running Sandboxes Governance Table */}
            <div className={`${CLS.card} overflow-hidden`}>
              <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 px-4 py-3 dark:border-zinc-800">
                <div className="flex items-center gap-2">
                  <Activity className="h-4 w-4 text-blue-600 dark:text-blue-400" />
                  <h2 className="text-sm font-semibold">{t('占槽运行中沙箱', 'Running Sandboxes Occupying Pool')}</h2>
                  <Badge mono>{runningList.length}</Badge>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Select
                    ariaLabel={t('闲置休眠阈值', 'Idle suspend threshold')}
                    value={String(idleThresholdMin)}
                    onChange={(v) => setIdleThresholdMin(Number(v))}
                    searchable={false}
                    align="right"
                    className="w-40"
                    options={[
                      { value: '15', label: t('闲置 ≥ 15 分钟', 'Idle ≥ 15 min') },
                      { value: '30', label: t('闲置 ≥ 30 分钟', 'Idle ≥ 30 min') },
                      { value: '60', label: t('闲置 ≥ 60 分钟', 'Idle ≥ 60 min') },
                      { value: '0', label: t('全部非繁忙实例', 'All non-busy sandboxes') },
                    ]}
                  />
                  <Btn variant="primary" size="xs" disabled={batchSuspending || idleCandidateCount === 0} onClick={() => void handleSuspendIdle()}>
                    {batchSuspending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Pause className="h-3.5 w-3.5" />}
                    {t('一键休眠闲置 ({n})', 'Suspend Idle ({n})', { n: idleCandidateCount })}
                  </Btn>
                </div>
              </div>

              {!runningList.length ? (
                <div className="py-12 text-center text-xs text-slate-400">
                  {t('当前没有占用算力池的运行中沙箱，所有槽位均为空闲状态。', 'No running sandboxes currently occupying pool capacity — all slots are free.')}
                </div>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-slate-200 bg-slate-50/80 text-[11px] font-medium text-slate-500 dark:border-zinc-800 dark:bg-zinc-950/60 dark:text-zinc-400">
                      <tr>
                        <th className="whitespace-nowrap px-4 py-2.5">{t('实例名称', 'Sandbox')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5">{t('租户', 'Tenant')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5">{t('运行时', 'Runtime')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5">{t('配额占用', 'Allocation')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5">{t('运行状态', 'Status')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5">{t('闲置时长', 'Idle Time')}</th>
                        <th className="whitespace-nowrap px-3 py-2.5">{t('归属', 'Owner')}</th>
                        <th className="whitespace-nowrap px-4 py-2.5 text-right">{t('操作', 'Actions')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-zinc-800/80">
                      {runningList.map((sb) => {
                        const rowKey = `${sb.atespace}/${sb.task_name}`;
                        const isBusy = busyTaskKey === rowKey;
                        const canOpen = sb.atespace === activeTenant;
                        return (
                          <tr key={rowKey} className="transition hover:bg-slate-50/70 dark:hover:bg-zinc-800/40">
                            <td className="max-w-[260px] px-4 py-2.5">
                              <div className="flex items-center gap-1.5">
                                {canOpen ? (
                                  <button type="button" onClick={() => onOpenAgent(sb.task_name)} className="inline-flex min-w-0 items-center gap-1 truncate font-mono font-medium text-slate-800 hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400">
                                    <span className="truncate">{sb.task_name}</span>
                                    <ArrowUpRight className="h-3 w-3 shrink-0 opacity-60" />
                                  </button>
                                ) : (
                                  <span className="truncate font-mono font-medium text-slate-800 dark:text-zinc-100">{sb.task_name}</span>
                                )}
                              </div>
                              {sb.team_id && <div className="mt-0.5 truncate font-mono text-[10.5px] text-slate-400">team: {sb.team_id}</div>}
                            </td>
                            <td className="whitespace-nowrap px-3 py-2.5 font-mono text-slate-500">{sb.atespace}</td>
                            <td className="whitespace-nowrap px-3 py-2.5"><Badge tone="blue">{runnerDisplayName(sb.runner, lang)}</Badge></td>
                            <td className="whitespace-nowrap px-3 py-2.5 font-mono text-slate-700 dark:text-zinc-200">{fmtCores(sb.cpu_millicores)}C / {fmtGiB(sb.memory_bytes)}</td>
                            <td className="whitespace-nowrap px-3 py-2.5">
                              {sb.active_run ? (
                                <Badge tone="amber">{t('执行中', 'Active Run')}</Badge>
                              ) : sb.bridge_online ? (
                                <Badge tone="emerald">{t('在线待命', 'Online Idle')}</Badge>
                              ) : (
                                <Badge tone="slate">{t('启动中 / 离线', 'Starting / Offline')}</Badge>
                              )}
                            </td>
                            <td className="whitespace-nowrap px-3 py-2.5 font-mono text-slate-500">
                              {sb.active_run ? <span className="text-amber-600 dark:text-amber-400">{t('执行中（受保护）', 'Busy (Protected)')}</span> : fmtIdle(sb.idle_seconds, isZh)}
                            </td>
                            <td className="whitespace-nowrap px-3 py-2.5 text-slate-500">{sb.owner_username || '—'}</td>
                            <td className="whitespace-nowrap px-4 py-2.5 text-right">
                              <div className="inline-flex items-center gap-1.5">
                                <Btn size="xs" disabled={isBusy || sb.active_run || !canOpen} title={!canOpen ? t('请先切换至对应租户空间', 'Switch to that tenant workspace first') : sb.active_run ? t('执行中不可休眠', 'Cannot suspend active run') : t('休眠释放算力', 'Suspend to free capacity')} onClick={() => void handleSuspendOne(sb)}>
                                  <Pause className="h-3 w-3" /> {t('休眠', 'Suspend')}
                                </Btn>
                                <Btn variant="danger" size="icon" disabled={isBusy || !canOpen} aria-label={t('删除实例', 'Delete sandbox')} title={t('删除实例', 'Delete sandbox')} onClick={() => void handleDeleteOne(sb)}>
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

            {/* Worker Pool Pods + K8s Host Nodes */}
            <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
              {/* AX Worker Pool Pods */}
              <div className={`${CLS.card} overflow-hidden`}>
                <div className="flex items-center justify-between border-b border-slate-200 px-4 py-3 dark:border-zinc-800">
                  <div className="flex items-center gap-2">
                    <Server className="h-4 w-4 text-violet-600 dark:text-violet-400" />
                    <h2 className="text-sm font-semibold">{t('AX 沙箱算力池（Worker Pods）', 'AX Sandbox Worker Pool')}</h2>
                    <Badge mono>{workers.length}</Badge>
                  </div>
                  <span className="font-mono text-[11px] text-slate-400">{fmtCores(pool?.capacity_cpu_millicores ?? 0)}C · {fmtGiB(pool?.capacity_memory_bytes ?? 0)}</span>
                </div>
                {!workers.length ? (
                  <div className="py-10 text-center text-xs text-slate-400">{t('未发现带 ate.dev/worker-pool 标签的 Worker Pod', 'No worker pods with label ate.dev/worker-pool found')}</div>
                ) : (
                  <div className="divide-y divide-slate-100 dark:divide-zinc-800/80">
                    {workers.map((w) => (
                      <div key={`${w.namespace}/${w.name}`} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className={`h-2 w-2 shrink-0 rounded-full ${w.ready ? 'bg-emerald-500' : 'bg-red-500'}`} />
                            <span className="truncate font-mono font-semibold text-slate-800 dark:text-zinc-100">{w.name}</span>
                            <Badge tone="indigo">{w.pool || 'ax-pool'}</Badge>
                          </div>
                          <div className="mt-1 flex flex-wrap items-center gap-2 font-mono text-[10.5px] text-slate-400">
                            <span>node: {w.node_name || '—'}</span>
                            <span>·</span>
                            <span>IP: {w.pod_ip || '—'}</span>
                            <span>·</span>
                            <span>{t('重启 {n} 次', 'restarts: {n}', { n: w.restarts })}</span>
                          </div>
                        </div>
                        <div className="flex items-center gap-2">
                          <Badge tone={w.ready ? 'emerald' : 'red'}>{w.ready ? t('就绪', 'Ready') : w.phase || t('异常', 'NotReady')}</Badge>
                          <div className="rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1 text-right font-mono text-[11px] dark:border-zinc-700 dark:bg-zinc-950">
                            <div className="font-semibold text-slate-800 dark:text-zinc-100">{fmtCores(w.cpu_limit_millicores)}C / {fmtGiB(w.memory_limit_bytes)}</div>
                            <div className="text-[10px] text-slate-400">{t('单 Pod 装箱上限', 'Pod cap')}</div>
                          </div>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              {/* Cluster Host Nodes */}
              <div className={`${CLS.card} overflow-hidden`}>
                <div className="flex items-center justify-between border-b border-slate-200 px-4 py-3 dark:border-zinc-800">
                  <div className="flex items-center gap-2">
                    <HardDrive className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                    <h2 className="text-sm font-semibold">{t('宿主机节点（Kubernetes Nodes）', 'Cluster Host Nodes')}</h2>
                    <Badge mono>{nodes.length}</Badge>
                  </div>
                  <span className="inline-flex items-center gap-1.5 font-mono text-[11px] text-slate-400">
                    <Box className="h-3 w-3" /> {rt?.go_version || 'Go'}
                  </span>
                </div>
                {!nodes.length ? (
                  <div className="py-10 text-center text-xs text-slate-400">{t('暂无宿主机节点信息', 'No cluster node info available')}</div>
                ) : (
                  <div className="divide-y divide-slate-100 dark:divide-zinc-800/80">
                    {nodes.map((nd) => (
                      <div key={nd.name} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className={`h-2 w-2 shrink-0 rounded-full ${nd.ready ? 'bg-emerald-500' : 'bg-red-500'}`} />
                            <span className="font-mono font-semibold text-slate-800 dark:text-zinc-100">{nd.name}</span>
                            <Badge tone={nd.ready ? 'emerald' : 'red'}>{nd.ready ? 'Ready' : 'NotReady'}</Badge>
                          </div>
                          <div className="mt-1 font-mono text-[10.5px] text-slate-400">
                            {nd.kubelet_version || '—'}{nd.os_image ? ` · ${nd.os_image}` : ''}
                          </div>
                        </div>
                        <div className="rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1 text-right font-mono text-[11px] dark:border-zinc-700 dark:bg-zinc-950">
                          <div className="font-semibold text-slate-800 dark:text-zinc-100">{fmtCores(nd.cpu_allocatable_millicores)}C / {fmtGiB(nd.memory_allocatable_bytes)}</div>
                          <div className="text-[10px] text-slate-400">{t('总容量 {c}C / {m}', 'Cap {c}C / {m}', { c: fmtCores(nd.cpu_capacity_millicores), m: fmtGiB(nd.memory_capacity_bytes) })}</div>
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
