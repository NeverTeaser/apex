import { useCallback, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, Bot, Box, Code2, MessageSquare, Network, Pause, Pencil, Play, Plus, RefreshCw, Sparkles, Trash2, X } from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { ActionMenu, Badge, Btn, CLS, EmptyState, PageHeader, SearchInput, StatCard, Tabs, type ActionMenuItem } from '../components/ui';
import { getLazySandboxBadge, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask } from '../types/api';

export function AgentHubPage({
  tasks, artifactCount, loading = false, onRefresh, onOpenCreate, onOpenCopilotCreate, onOpenDetail,
  onOpenIntegrate, onOpenDebug, onFilterArtifacts, onTaskAction, onBatchTaskAction, onRecreateTask, onDeleteTask,
}: {
  tasks: AXTask[]; artifactCount: number; loading?: boolean; isAdmin?: boolean;
  onRefresh: () => void; onOpenCreate: () => void; onOpenCopilotCreate?: () => void; onOpenDetail: (taskName: string) => void;
  onOpenIntegrate: (taskName: string) => void; onOpenDebug: (taskName: string) => void;
  onFilterArtifacts: (taskName: string) => void; onTaskAction: (taskName: string, action: 'suspend' | 'resume') => void;
  onBatchTaskAction?: (names: string[], action: 'suspend' | 'resume' | 'delete') => Promise<void>;
  onRecreateTask: (task: AXTask) => void; onDeleteTask: (taskName: string) => void;
}) {
  const { lang, t } = useI18n();
  const [search, setSearch] = useState('');
  const [runnerFilter, setRunnerFilter] = useState('all');
  const [selectedNames, setSelectedNames] = useState<Set<string>>(() => new Set());
  const [batchBusy, setBatchBusy] = useState(false);

  const readyCnt = tasks.filter((task) => getTaskStatusInfo(task, lang).tone === 'ok').length;
  const suspendedCnt = tasks.filter((task) => task.execution_mode !== 'harness' && String(task.status?.state ?? '').includes('SUSPENDED')).length;
  const teamEnabledCnt = tasks.filter((task) => getTaskEnv(task, 'AX_ENABLE_COLLAB') === '1' || task.metadata?.labels?.collab === 'enabled').length;
  const filteredTasks = useMemo(() => (runnerFilter === 'all' ? tasks : tasks.filter((task) => getTaskRunner(task) === runnerFilter || getTaskEnv(task, 'AGENT_RUNNER') === runnerFilter)), [tasks, runnerFilter]);
  const visibleTasks = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return filteredTasks;
    return filteredTasks.filter((task) => `${task.metadata.id || ''} ${task.metadata.name} ${getTaskEnv(task, 'AI_MODEL')} ${getTaskRunner(task)}`.toLowerCase().includes(q));
  }, [filteredTasks, search]);
  const visibleNameSet = useMemo(() => new Set(visibleTasks.map((task) => task.metadata.name)), [visibleTasks]);
  const activeSelected = useMemo(() => [...selectedNames].filter((name) => visibleNameSet.has(name)), [selectedNames, visibleNameSet]);
  const allVisibleSelected = visibleTasks.length > 0 && activeSelected.length === visibleTasks.length;

  const toggleSelectOne = useCallback((name: string) => {
    setSelectedNames((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  }, []);

  const toggleSelectAll = useCallback(() => {
    setSelectedNames((prev) => {
      const next = new Set(prev);
      if (allVisibleSelected) {
        for (const task of visibleTasks) next.delete(task.metadata.name);
      } else {
        for (const task of visibleTasks) next.add(task.metadata.name);
      }
      return next;
    });
  }, [allVisibleSelected, visibleTasks]);

  const runBatch = useCallback(async (action: 'suspend' | 'resume' | 'delete') => {
    if (!onBatchTaskAction || !activeSelected.length || batchBusy) return;
    setBatchBusy(true);
    try {
      await onBatchTaskAction(activeSelected, action);
      setSelectedNames(new Set());
    } finally {
      setBatchBusy(false);
    }
  }, [activeSelected, batchBusy, onBatchTaskAction]);

  const runnerTabs = useMemo(() => {
    const present = new Set(tasks.map((task) => getTaskRunner(task)));
    const items = [
      { id: 'all', label: t('全部', 'All') },
      { id: 'builtin-react', label: t('默认运行时', 'Default Runtime') },
    ];
    for (const ext of [{ id: 'omp', label: 'OMP' }, { id: 'pi', label: 'Pi' }, { id: 'acp', label: 'ACP' }, { id: 'cli-json', label: 'CLI' }]) {
      if (present.has(ext.id) || runnerFilter === ext.id) items.push(ext);
    }
    return items;
  }, [tasks, runnerFilter, t]);

  const columns = useMemo<ColumnDef<AXTask, unknown>[]>(() => [
    ...(onBatchTaskAction ? [{
      id: 'select',
      meta: { className: 'w-[42px]', align: 'center' as const },
      enableSorting: false,
      header: () => (
        <input
          type="checkbox"
          checked={allVisibleSelected}
          aria-label={t('全选当前列表 Agent', 'Select all visible agents')}
          onChange={toggleSelectAll}
          className={CLS.checkbox}
        />
      ),
      cell: ({ row: { original: task } }: { row: { original: AXTask } }) => {
        const name = task.metadata.name;
        return (
          <input
            type="checkbox"
            checked={selectedNames.has(name)}
            aria-label={t('选择 Agent {name}', 'Select Agent {name}', { name })}
            onChange={() => toggleSelectOne(name)}
            className={CLS.checkbox}
          />
        );
      },
    }] : []),
    {
      id: 'id', header: 'ID', meta: { className: 'w-[13%]' }, accessorFn: (r) => `${r.metadata.id || ''} ${r.metadata.name} ${getTaskEnv(r, 'AI_MODEL')} ${getTaskRunner(r)}`,
      cell: ({ row: { original: task } }) => {
        const id = task.metadata.id || '';
        return (
          <button type="button" onClick={() => onOpenDetail(task.metadata.name)} title={id || task.metadata.name} className="block w-full min-w-0 truncate rounded text-left font-mono text-xs font-medium text-zinc-900 hover:underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:text-zinc-100 dark:focus-visible:ring-zinc-100/25">
            {id || '—'}
          </button>
        );
      },
    },
    {
      id: 'name', header: 'Agent', accessorFn: (r) => r.metadata.name,
      cell: ({ row: { original: task } }) => (
        <button type="button" onClick={() => onOpenDetail(task.metadata.name)} title={task.metadata.name} className="block w-full truncate rounded text-left font-medium text-zinc-900 hover:underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:text-zinc-100 dark:focus-visible:ring-zinc-100/25">
          {task.metadata.name}
        </button>
      ),
    },
    {
      id: 'status', header: t('状态', 'Status'), meta: { className: 'w-[14%]', align: 'center' }, accessorFn: (r) => getTaskStatusInfo(r, lang).label,
      cell: ({ row }) => {
        const st = getTaskStatusInfo(row.original, lang);
        const sb = getLazySandboxBadge(row.original, lang);
        return (
          <div className="flex flex-nowrap items-center justify-center gap-1.5 whitespace-nowrap">
            <span className="inline-flex items-center gap-1.5 text-xs font-medium text-zinc-700 dark:text-zinc-200">
              <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : st.tone === 'warn' ? 'animate-pulse bg-amber-500' : 'bg-zinc-400 dark:bg-zinc-500'}`} />
              <span>{st.label}</span>
            </span>
            {sb && <Badge tone={sb.tone}>{sb.label}</Badge>}
          </div>
        );
      },
    },
    { id: 'runner', header: t('运行时', 'Runtime'), meta: { className: 'w-[10%]', align: 'center' }, accessorFn: (r) => getTaskRunner(r), cell: ({ row }) => <Badge tone="slate">{runnerDisplayName(getTaskRunner(row.original), lang)}</Badge> },
    {
      id: 'model', header: t('模型', 'Model'), meta: { className: 'w-[18%]' }, accessorFn: (r) => getTaskEnv(r, 'AI_MODEL'),
      cell: ({ row: { original: task } }) => {
        const model = getTaskEnv(task, 'AI_MODEL');
        return <span title={model !== '-' ? model : undefined} className="block w-full truncate font-mono text-xs text-zinc-600 dark:text-zinc-300">{model || '-'}</span>;
      },
    },
    {
      id: 'artifacts', header: t('产物', 'Artifacts'), meta: { className: 'w-[9%]', align: 'center' }, accessorFn: (r) => r.artifact_count ?? 0,
      cell: ({ row: { original: task } }) => {
        const cnt = task.artifact_count ?? 0;
        const label = cnt === 1 ? t('{cnt} 个文件', '{cnt} file', { cnt }) : t('{cnt} 个文件', '{cnt} files', { cnt });
        return (
          <button
            type="button"
            aria-label={t('查看 {name} 的运行产物，{label}', 'View artifacts for {name}, {label}', { name: task.metadata.name, label })}
            onClick={() => onFilterArtifacts(task.metadata.name)}
            className={`rounded px-1.5 py-0.5 font-mono text-xs tabular-nums transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:focus-visible:ring-zinc-100/25 ${
              cnt > 0
                ? 'font-medium text-zinc-900 hover:bg-zinc-100 hover:underline underline-offset-2 dark:text-zinc-100 dark:hover:bg-zinc-800'
                : 'text-zinc-400 hover:text-zinc-700 dark:text-zinc-500 dark:hover:text-zinc-300'
            }`}
          >
            {label}
          </button>
        );
      },
    },
    {
      id: 'actions', header: t('操作', 'Actions'), meta: { className: 'w-[192px] 2xl:w-[216px]' }, enableSorting: false,
      cell: ({ row: { original: task } }) => {
        const name = task.metadata.name;
        const isHarness = task.execution_mode === 'harness';
        const sbState = String(task.sandbox_state ?? task.status?.sandbox_state ?? '').toLowerCase();
        const suspended = String(task.status?.state ?? '').includes('SUSPENDED');
        const showLifecycleBtn = !isHarness || sbState === 'running';
        const menuItems: ActionMenuItem[] = [
          {
            id: 'api',
            label: t('API / A2A 接入', 'API / A2A'),
            icon: <Code2 className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />,
            onSelect: () => onOpenIntegrate(name),
          },
          ...(showLifecycleBtn ? [{
            id: 'lifecycle',
            label: suspended ? t('唤醒实例', 'Resume') : isHarness ? t('释放环境', 'Release Env') : t('休眠实例', 'Suspend'),
            icon: suspended ? <Play className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" /> : <Pause className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />,
            onSelect: () => onTaskAction(name, suspended ? 'resume' : 'suspend'),
          }] : []),
          {
            id: 'edit',
            label: t('编辑配置', 'Edit Config'),
            icon: <Pencil className="h-3.5 w-3.5" />,
            onSelect: () => onRecreateTask(task),
          },
          {
            id: 'delete',
            label: t('删除 Agent', 'Delete Agent'),
            icon: <Trash2 className="h-3.5 w-3.5" />,
            danger: true,
            onSelect: () => onDeleteTask(name),
          },
        ];
        return (
          <div className="flex flex-nowrap items-center gap-1.5 whitespace-nowrap">
            <Btn size="xs" title={t('发送消息', 'Send message')} onClick={() => onOpenDebug(name)}><MessageSquare className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('对话', 'Chat')}</Btn>
            <Btn size="xs" title={t('观测详情', 'Observability')} onClick={() => onOpenDetail(name)}><Activity className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('详情', 'Details')}</Btn>
            <ActionMenu items={menuItems} size="xs" label={t('{name} 更多操作', 'More actions for {name}', { name })} />
          </div>
        );
      },
    },
  ], [allVisibleSelected, lang, onBatchTaskAction, onDeleteTask, onFilterArtifacts, onOpenDebug, onOpenDetail, onOpenIntegrate, onRecreateTask, onTaskAction, selectedNames, t, toggleSelectAll, toggleSelectOne]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        title={t('Agent', 'Agents')}
        badge={<Badge mono>{tasks.length}</Badge>}
        actions={(
          <>
            <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
            {onOpenCopilotCreate && (
              <Btn variant="soft" onClick={onOpenCopilotCreate}>
                <Sparkles className="h-3.5 w-3.5 text-zinc-600 dark:text-zinc-300" /> {t('AI 创建', 'AI Create')}
              </Btn>
            )}
            <Btn variant="primary" onClick={onOpenCreate}><Plus className="h-3.5 w-3.5" /> {t('新建 Agent', 'New Agent')}</Btn>
          </>
        )}
      />
      <div className="flex-1 overflow-y-auto px-7 py-6">
        <div className="w-full">
        <div className="mb-6 grid grid-cols-1 gap-4 sm:grid-cols-3">
          <StatCard
            label="Agent"
            icon={<Bot className="h-4 w-4 text-zinc-400 dark:text-zinc-500" />}
            value={loading && !tasks.length ? '—' : tasks.length}
            sub={loading && !tasks.length
              ? t('同步中...', 'Syncing...')
              : suspendedCnt > 0
                ? t('就绪 {ready} · 休眠 {suspended}', 'Ready {ready} · Suspended {suspended}', { ready: readyCnt, suspended: suspendedCnt })
                : t('就绪 {ready}', 'Ready {ready}', { ready: readyCnt })}
          />
          <StatCard
            label={t('运行产物', 'Artifacts')}
            icon={<Box className="h-4 w-4 text-zinc-400 dark:text-zinc-500" />}
            value={loading && !tasks.length ? '—' : artifactCount}
            sub={t('工作区输出文件累计', 'Total published output files')}
          />
          <StatCard
            label={t('支持团队协作', 'Team-Enabled')}
            icon={<Network className="h-4 w-4 text-zinc-400 dark:text-zinc-500" />}
            value={loading && !tasks.length ? '—' : teamEnabledCnt}
            sub={t('可参与跨 Agent 委派与消息板', 'Eligible for delegation and team board')}
          />
        </div>
        <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5">
            <SearchInput value={search} onChange={setSearch} placeholder={t('搜索 ID、名称、模型或运行时', 'Search ID, name, model, or runtime')} className="w-80 max-w-full" />
            {runnerTabs.length > 2 && <Tabs value={runnerFilter} onChange={setRunnerFilter} items={runnerTabs} />}
          </div>
          {activeSelected.length > 0 && onBatchTaskAction && (
            <div className="apex-popover-in flex flex-wrap items-center gap-1.5 rounded-xl border border-zinc-300 bg-zinc-50 px-3 py-1.5 text-xs dark:border-zinc-700 dark:bg-zinc-900">
              <span className="font-medium text-zinc-800 dark:text-zinc-200">
                {t('已选 {n} 个', '{n} selected', { n: activeSelected.length })}
              </span>
              <Btn size="xs" variant="amberSoft" disabled={batchBusy} onClick={() => void runBatch('suspend')}>
                <Pause className="h-3 w-3" /> {t('批量休眠', 'Suspend')}
              </Btn>
              <Btn size="xs" variant="emeraldSoft" disabled={batchBusy} onClick={() => void runBatch('resume')}>
                <Play className="h-3 w-3" /> {t('批量唤醒', 'Resume')}
              </Btn>
              <Btn size="xs" variant="danger" disabled={batchBusy} onClick={() => void runBatch('delete')}>
                <Trash2 className="h-3 w-3" /> {t('批量删除', 'Delete')}
              </Btn>
              <Btn size="xs" variant="ghost" disabled={batchBusy} onClick={() => setSelectedNames(new Set())}>
                <X className="h-3 w-3" /> {t('取消', 'Clear')}
              </Btn>
            </div>
          )}
        </div>
        <DataTable
          data={visibleTasks}
          columns={columns}
          loading={loading && !tasks.length}
          tableClassName="table-fixed min-w-[980px]"
          emptyNode={(
            <EmptyState
              compact
              icon={<Bot className="h-5 w-5" />}
              title={search || runnerFilter !== 'all' ? t('未找到匹配的 Agent', 'No matching Agents') : t('暂无 Agent 实例', 'No Agents yet')}
              desc={search || runnerFilter !== 'all'
                ? t('请调整搜索词或切换运行时筛选。', 'Try adjusting your search query or runtime filter.')
                : t('创建首个智能体实例，配置模型、能力与工作环境。', 'Create your first Agent instance with a model, capabilities, and environment.')}
              action={!search && runnerFilter === 'all' ? (
                <>
                  {onOpenCopilotCreate && (
                    <Btn variant="soft" onClick={onOpenCopilotCreate}>
                      <Sparkles className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" /> {t('AI 创建', 'AI Create')}
                    </Btn>
                  )}
                  <Btn variant="primary" onClick={onOpenCreate}><Plus className="h-3.5 w-3.5" /> {t('新建 Agent', 'New Agent')}</Btn>
                </>
              ) : undefined}
            />
          )}
        />
        </div>
      </div>
    </div>
  );
}
