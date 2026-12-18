import { useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, Code2, Pause, Pencil, Play, Plus, RefreshCw, Terminal, Trash2 } from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, CLS, SearchInput, StatCard, Tabs } from '../components/ui';
import { isSystemWorkspace } from '../lib/api';
import { formatTime, getLazySandboxBadge, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXGateway, AXTask, AgentTemplate } from '../types/api';

export function AgentHubPage({
  tasks, templates, gateways, artifactCount, isAdmin, onRefresh, onOpenCreate, onOpenDetail,
  onOpenIntegrate, onOpenDebug, onFilterArtifacts, onTaskAction, onRecreateTask, onDeleteTask,
}: {
  tasks: AXTask[]; templates: AgentTemplate[]; gateways: AXGateway[]; artifactCount: number; isAdmin: boolean;
  onRefresh: () => void; onOpenCreate: () => void; onOpenDetail: (taskName: string) => void;
  onOpenIntegrate: (taskName: string) => void; onOpenDebug: (taskName: string) => void;
  onFilterArtifacts: (taskName: string) => void; onTaskAction: (taskName: string, action: 'suspend' | 'resume') => void;
  onRecreateTask: (task: AXTask) => void; onDeleteTask: (taskName: string) => void;
}) {
  const { lang, t } = useI18n();
  const [search, setSearch] = useState('');
  const [runnerFilter, setRunnerFilter] = useState('all');

  const onlineCnt = tasks.filter((task) => task.bridge?.online).length;
  const suspendedCnt = tasks.filter((task) => (task.status?.state || '').includes('SUSPENDED')).length;
  const filteredTasks = useMemo(() => (runnerFilter === 'all' ? tasks : tasks.filter((task) => getTaskRunner(task) === runnerFilter || getTaskEnv(task, 'AGENT_RUNNER') === runnerFilter)), [tasks, runnerFilter]);

  const columns = useMemo<ColumnDef<AXTask, unknown>[]>(() => [
    {
      id: 'name', header: t('实例', 'Instance'), accessorFn: (r) => `${r.metadata.name} ${getTaskEnv(r, 'AI_MODEL')} ${getTaskRunner(r)}`,
      cell: ({ row: { original: task } }) => {
        const st = getTaskStatusInfo(task, lang);
        return (
          <div>
            <button type="button" onClick={() => onOpenDetail(task.metadata.name)} title={t('查看该 Agent 的调用观测、费用、链路与对话历史', 'View observability, cost, traces, and sessions for this agent')} className="inline-flex items-center gap-2 font-semibold hover:text-blue-600 dark:hover:text-blue-400">
              <span className={`h-2 w-2 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : st.tone === 'warn' ? 'animate-pulse bg-amber-500' : 'bg-slate-400 dark:bg-zinc-500'}`} />
              {task.metadata.name}
            </button>
            <div className="mt-0.5 flex flex-wrap items-center gap-1.5 font-mono text-[11.5px] text-slate-500">
              <span>{!isSystemWorkspace(task.spec?.workspace?.name) ? `${task.spec?.workspace?.name} · ${formatTime(task.metadata.createTime, lang)}` : formatTime(task.metadata.createTime, lang)}</span>
              {isAdmin && <Badge>{t('归属: {owner}', 'Owner: {owner}', { owner: task.owner_username || t('管理员/系统', 'Admin / System') })}</Badge>}
            </div>
          </div>
        );
      },
    },
    {
      id: 'status', header: t('状态', 'Status'), accessorFn: (r) => getTaskStatusInfo(r, lang).label,
      cell: ({ row }) => {
        const st = getTaskStatusInfo(row.original, lang);
        const sb = getLazySandboxBadge(row.original, lang);
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>
            {sb && <Badge tone={sb.tone}>{sb.label}</Badge>}
          </div>
        );
      },
    },
    { id: 'runner', header: t('运行时', 'Runtime'), accessorFn: (r) => getTaskRunner(r), cell: ({ row }) => { const r = getTaskRunner(row.original), br = getTaskEnv(row.original, 'AGENT_RUNNER'); return <Badge tone={r === 'omp' ? 'violet' : r === 'acp' || br === 'acp' ? 'emerald' : r === 'pi' || r === 'builtin-react' ? 'blue' : 'slate'}>{runnerDisplayName(r, lang)}</Badge>; } },
    { id: 'model', header: t('模型 / 网关', 'Model / Gateway'), accessorFn: (r) => getTaskEnv(r, 'AI_MODEL'), cell: ({ row: { original: task } }) => <div><div className="font-mono text-xs">{getTaskEnv(task, 'AI_MODEL')}</div><div className="mt-0.5 text-[11.5px] text-slate-500">{t('网关: {gw}', 'Gateway: {gw}', { gw: task.spec?.gateway?.name || '-' })}</div></div> },
    {
      id: 'artifacts', header: t('产物', 'Artifacts'), accessorFn: (r) => r.artifact_count ?? 0,
      cell: ({ row: { original: task } }) => {
        const cnt = task.artifact_count ?? 0;
        return <button type="button" onClick={() => onFilterArtifacts(task.metadata.name)}><Badge tone={cnt > 0 ? 'blue' : 'slate'}>{cnt === 1 ? t('{cnt} 个文件', '{cnt} file', { cnt }) : t('{cnt} 个文件', '{cnt} files', { cnt })}</Badge></button>;
      },
    },
    {
      id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
      cell: ({ row: { original: task } }) => {
        const name = task.metadata.name;
        const isHarness = task.execution_mode === 'harness';
        const sbState = String(task.sandbox_state ?? task.status?.sandbox_state ?? '').toLowerCase();
        const suspended = String(task.status?.state ?? '').includes('SUSPENDED');
        const showLifecycleBtn = !isHarness || sbState === 'running';
        return (
          <div className="flex flex-nowrap items-center gap-1 whitespace-nowrap">
            <Btn size="xs" title={t('查看调用观测、费用、链路与对话历史', 'View observability, cost, traces, and sessions')} onClick={() => onOpenDetail(name)}><Activity className="h-3 w-3 text-blue-600 dark:text-blue-400" /> {t('观测', 'Observe')}</Btn>
            <Btn size="xs" title={t('打开调试台', 'Open debug console')} onClick={() => onOpenDebug(name)}><Terminal className="h-3 w-3" /> {t('调试', 'Debug')}</Btn>
            <Btn variant="soft" size="xs" title={t('查看 API 与 A2A 接入示例', 'View API & A2A integration examples')} onClick={() => onOpenIntegrate(name)}><Code2 className="h-3 w-3" /> API</Btn>
            {showLifecycleBtn && (
              <Btn size="icon" title={suspended ? t('唤醒实例', 'Resume instance') : isHarness ? t('休眠沙箱', 'Suspend sandbox') : t('休眠实例', 'Suspend instance')} onClick={() => onTaskAction(name, suspended ? 'resume' : 'suspend')} className={suspended ? 'text-emerald-600' : 'text-amber-600'}>
                {suspended ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
              </Btn>
            )}
            <Btn size="icon" title={t('编辑 Agent 实例配置', 'Edit agent instance config')} onClick={() => onRecreateTask(task)}><Pencil className="h-3.5 w-3.5" /></Btn>
            <Btn variant="danger" size="icon" title={t('删除实例', 'Delete instance')} onClick={() => onDeleteTask(name)}><Trash2 className="h-3.5 w-3.5" /></Btn>
          </div>
        );
      },
    },
  ], [isAdmin, lang, onDeleteTask, onFilterArtifacts, onOpenDebug, onOpenDetail, onOpenIntegrate, onRecreateTask, onTaskAction, t]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className={`${CLS.header} flex items-center justify-between gap-4`}>
        <h1 className="text-[17px] font-semibold tracking-tight">{t('Agent 实例', 'Agent Instances')}</h1>
        <div className="flex items-center gap-2">
          <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
          <Btn variant="primary" onClick={onOpenCreate}><Plus className="h-3.5 w-3.5" /> {t('新建实例', 'New Instance')}</Btn>
        </div>
      </header>
      <div className="flex-1 overflow-y-auto px-7 py-6">
        <div className="mb-6 grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
          <StatCard label={t('实例', 'Instances')} value={tasks.length} sub={t('在线 {online} · 休眠 {suspended}', 'Online {online} · Suspended {suspended}', { online: onlineCnt, suspended: suspendedCnt })} />
          <StatCard label={t('产物', 'Artifacts')} value={artifactCount} />
          <StatCard label={t('运行时', 'Runtimes')} value={templates.length} />
          <StatCard label={t('网关', 'Gateways')} value={gateways.length} />
        </div>
        <div className="mb-3.5 flex flex-wrap items-center gap-2.5">
          <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称、模型或运行时', 'Search name, model, or runtime')} className="w-64" />
          <Tabs value={runnerFilter} onChange={setRunnerFilter} items={[{ id: 'all', label: t('全部', 'All') }, { id: 'builtin-react', label: t('默认运行时', 'Default Runtime') }, { id: 'omp', label: 'OMP' }, { id: 'pi', label: 'Pi' }, { id: 'acp', label: 'ACP' }, { id: 'cli-json', label: 'CLI' }]} />
        </div>
        <DataTable data={filteredTasks} columns={columns} globalFilter={search} emptyText={t('暂无实例', 'No instances yet')} />
      </div>
    </div>
  );
}
