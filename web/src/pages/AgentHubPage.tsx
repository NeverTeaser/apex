import { useCallback, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, Bot, Box, Code2, MessageSquare, Network, Pause, Pencil, Play, Plus, RefreshCw, Sparkles, Trash2, X } from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { ActionMenu, Badge, Btn, CLS, EmptyState, PageHeader, SearchInput, Tabs, type ActionMenuItem } from '../components/ui';
import { getLazySandboxBadge, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask } from '../types/api';

type FleetStatusFilter = 'all' | 'ready' | 'suspended' | 'collab';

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
  const [statusFilter, setStatusFilter] = useState<FleetStatusFilter>('all');
  const [selectedNames, setSelectedNames] = useState<Set<string>>(() => new Set());
  const [batchBusy, setBatchBusy] = useState(false);

  const isTaskReady = useCallback((task: AXTask) => getTaskStatusInfo(task, lang).tone === 'ok', [lang]);
  const isTaskSuspended = useCallback((task: AXTask) => task.execution_mode !== 'harness' && String(task.status?.state ?? '').includes('SUSPENDED'), []);
  const isTaskCollab = useCallback((task: AXTask) => getTaskEnv(task, 'AX_ENABLE_COLLAB') === '1' || task.metadata?.labels?.collab === 'enabled', []);

  const readyCnt = useMemo(() => tasks.filter(isTaskReady).length, [tasks, isTaskReady]);
  const suspendedCnt = useMemo(() => tasks.filter(isTaskSuspended).length, [tasks, isTaskSuspended]);
  const teamEnabledCnt = useMemo(() => tasks.filter(isTaskCollab).length, [tasks, isTaskCollab]);

  const filteredTasks = useMemo(() => {
    return tasks.filter((task) => {
      if (runnerFilter !== 'all' && getTaskRunner(task) !== runnerFilter && getTaskEnv(task, 'AGENT_RUNNER') !== runnerFilter) {
        return false;
      }
      if (statusFilter === 'ready' && !isTaskReady(task)) return false;
      if (statusFilter === 'suspended' && !isTaskSuspended(task)) return false;
      if (statusFilter === 'collab' && !isTaskCollab(task)) return false;
      return true;
    });
  }, [tasks, runnerFilter, statusFilter, isTaskReady, isTaskSuspended, isTaskCollab]);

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
      { id: 'all', label: t('全部运行时', 'All Runtimes') },
      { id: 'builtin-react', label: t('默认运行时', 'Default') },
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
      id: 'name',
      header: 'Agent',
      accessorFn: (r) => `${r.metadata.name} ${r.metadata.id || ''}`,
      cell: ({ row: { original: task } }) => {
        const collabOn = isTaskCollab(task);
        return (
          <div className="min-w-0 py-0.5">
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => onOpenDetail(task.metadata.name)}
                title={task.metadata.name}
                className="truncate rounded text-left text-[13.5px] font-semibold text-zinc-950 transition-colors hover:text-indigo-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-50 dark:hover:text-indigo-400"
              >
                {task.metadata.name}
              </button>
              {collabOn && (
                <span title={t('支持团队协作', 'Team-enabled')} className="inline-flex shrink-0 items-center text-indigo-600 dark:text-indigo-400">
                  <Network className="h-3.5 w-3.5" />
                </span>
              )}
            </div>
            {task.metadata.id && (
              <div className="mt-0.5 truncate font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400" title={task.metadata.id}>
                {task.metadata.id}
              </div>
            )}
          </div>
        );
      },
    },
    {
      id: 'status',
      header: t('状态', 'Status'),
      meta: { className: 'w-[16%]', align: 'center' },
      accessorFn: (r) => getTaskStatusInfo(r, lang).label,
      cell: ({ row }) => {
        const st = getTaskStatusInfo(row.original, lang);
        const sb = getLazySandboxBadge(row.original, lang);
        return (
          <div className="flex flex-nowrap items-center justify-center gap-1.5 whitespace-nowrap">
            <span className="inline-flex items-center gap-1.5 text-[12.5px] font-medium text-zinc-800 dark:text-zinc-200">
              <span className={`h-2 w-2 shrink-0 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : st.tone === 'warn' ? 'animate-pulse bg-amber-500' : 'bg-zinc-400 dark:bg-zinc-500'}`} />
              <span>{st.label}</span>
            </span>
            {sb && <Badge tone={sb.tone}>{sb.label}</Badge>}
          </div>
        );
      },
    },
    {
      id: 'runner',
      header: t('运行时', 'Runtime'),
      meta: { className: 'w-[12%]', align: 'center' },
      accessorFn: (r) => getTaskRunner(r),
      cell: ({ row }) => {
        const r = getTaskRunner(row.original);
        const tone = r === 'builtin-react' ? 'indigo' : r === 'omp' || r === 'pi' || r === 'acp' ? 'violet' : 'slate';
        return <Badge tone={tone}>{runnerDisplayName(r, lang)}</Badge>;
      },
    },
    {
      id: 'model',
      header: t('模型', 'Model'),
      meta: { className: 'w-[20%]' },
      accessorFn: (r) => getTaskEnv(r, 'AI_MODEL'),
      cell: ({ row: { original: task } }) => {
        const model = getTaskEnv(task, 'AI_MODEL');
        return <span title={model !== '-' ? model : undefined} className="block w-full truncate font-mono text-xs text-zinc-700 dark:text-zinc-300">{model || '—'}</span>;
      },
    },
    {
      id: 'artifacts',
      header: t('产物', 'Artifacts'),
      meta: { className: 'w-[11%]', align: 'center' },
      accessorFn: (r) => r.artifact_count ?? 0,
      cell: ({ row: { original: task } }) => {
        const cnt = task.artifact_count ?? 0;
        const label = cnt === 1 ? t('{cnt} 个文件', '{cnt} file', { cnt }) : t('{cnt} 个文件', '{cnt} files', { cnt });
        return (
          <button
            type="button"
            aria-label={t('查看 {name} 的运行产物，{label}', 'View artifacts for {name}, {label}', { name: task.metadata.name, label })}
            onClick={() => onFilterArtifacts(task.metadata.name)}
            className={`rounded-md px-2 py-0.5 font-mono text-xs tabular-nums transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 ${
              cnt > 0
                ? 'font-medium text-zinc-900 hover:bg-indigo-50 hover:text-indigo-700 dark:text-zinc-100 dark:hover:bg-indigo-500/15 dark:hover:text-indigo-300'
                : 'text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200'
            }`}
          >
            {label}
          </button>
        );
      },
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      meta: { className: 'w-[200px]' },
      enableSorting: false,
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
          <div className="flex flex-nowrap items-center gap-1 whitespace-nowrap">
            <Btn variant="soft" size="xs" title={t('发送消息', 'Send message')} onClick={() => onOpenDebug(name)}>
              <MessageSquare className="h-3 w-3 text-indigo-600 dark:text-indigo-400" /> {t('对话', 'Chat')}
            </Btn>
            <Btn variant="ghost" size="xs" title={t('观测详情', 'Observability')} onClick={() => onOpenDetail(name)}>
              <Activity className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('详情', 'Details')}
            </Btn>
            <ActionMenu items={menuItems} size="xs" label={t('{name} 更多操作', 'More actions for {name}', { name })} />
          </div>
        );
      },
    },
  ], [allVisibleSelected, isTaskCollab, lang, onBatchTaskAction, onDeleteTask, onFilterArtifacts, onOpenDebug, onOpenDetail, onOpenIntegrate, onRecreateTask, onTaskAction, selectedNames, t, toggleSelectAll, toggleSelectOne]);

  const isZeroEmpty = !loading && tasks.length === 0;
  const hasFilters = Boolean(search || runnerFilter !== 'all' || statusFilter !== 'all');

  const fleetTiles: Array<{ id: FleetStatusFilter; label: string; count: string | number; dot?: string; sub: string }> = [
    {
      id: 'all',
      label: t('全部实例', 'Total Fleet'),
      count: loading && !tasks.length ? '—' : tasks.length,
      sub: t('{n} 份归档产物', '{n} archived files', { n: loading && !tasks.length ? '—' : artifactCount }),
    },
    {
      id: 'ready',
      label: t('就绪运行', 'Ready'),
      count: loading && !tasks.length ? '—' : readyCnt,
      dot: 'bg-emerald-500',
      sub: t('可即时响应请求', 'Ready for invocations'),
    },
    {
      id: 'suspended',
      label: t('已休眠', 'Suspended'),
      count: loading && !tasks.length ? '—' : suspendedCnt,
      dot: 'bg-zinc-400',
      sub: t('按需冷启动唤醒', 'Auto-wakes on call'),
    },
    {
      id: 'collab',
      label: t('支持团队协作', 'Team-Enabled'),
      count: loading && !tasks.length ? '—' : teamEnabledCnt,
      dot: 'bg-indigo-500',
      sub: t('可参与 Swarm 编排', 'Swarm capable'),
    },
  ];

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        title={t('Agent', 'Agents')}
        badge={<Badge mono>{tasks.length}</Badge>}
        actions={(
          <>
            <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
            {onOpenCopilotCreate && !isZeroEmpty && (
              <Btn variant="soft" onClick={onOpenCopilotCreate}>
                <Sparkles className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" /> {t('AI 创建', 'AI Create')}
              </Btn>
            )}
            {!isZeroEmpty && (
              <Btn variant="primary" onClick={onOpenCreate}><Plus className="h-3.5 w-3.5" /> {t('新建 Agent', 'New Agent')}</Btn>
            )}
          </>
        )}
      />

      <div className="flex-1 overflow-y-auto bg-[#F7F8FB] px-5 py-6 sm:px-7 dark:bg-[#0D1017]">
        <div className="w-full space-y-5">
          {!isZeroEmpty && (
            <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
              {fleetTiles.map((tile) => {
                const active = statusFilter === tile.id;
                return (
                  <button
                    key={tile.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setStatusFilter(tile.id)}
                    className={`flex flex-col justify-between rounded-lg border px-4 py-3 text-left transition-all focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 ${
                      active
                        ? 'border-indigo-400/80 bg-white ring-1 ring-indigo-500/15 dark:border-indigo-400/50 dark:bg-[#171B27]'
                        : 'border-zinc-200/85 bg-white hover:border-zinc-300 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-zinc-700'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2 text-xs font-medium text-zinc-500 dark:text-zinc-400">
                      <span className="inline-flex items-center gap-1.5">
                        {tile.dot && <span className={`h-1.5 w-1.5 rounded-full ${tile.dot}`} />}
                        {tile.label}
                      </span>
                      {tile.id === 'all' && <Box className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />}
                    </div>
                    <div className="mt-1.5 flex items-baseline justify-between gap-2">
                      <span className="font-mono text-2xl leading-7 font-semibold tracking-tight text-zinc-950 dark:text-zinc-50">
                        {tile.count}
                      </span>
                      <span className="truncate text-[11.5px] text-zinc-500 dark:text-zinc-400">{tile.sub}</span>
                    </div>
                  </button>
                );
              })}
            </div>
          )}

          {!isZeroEmpty && (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2.5">
                <SearchInput value={search} onChange={setSearch} placeholder={t('搜索 ID、名称、模型或运行时', 'Search ID, name, model, or runtime')} className="w-80 max-w-full" />
                {runnerTabs.length > 2 && <Tabs value={runnerFilter} onChange={setRunnerFilter} items={runnerTabs} />}
              </div>
              {activeSelected.length > 0 && onBatchTaskAction && (
                <div className="apex-popover-in flex flex-wrap items-center gap-1.5 rounded-md border border-indigo-200/90 bg-indigo-50/80 px-3 py-1 text-xs dark:border-indigo-500/30 dark:bg-indigo-500/15">
                  <span className="font-medium text-indigo-950 dark:text-indigo-100">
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
          )}

          <DataTable
            data={visibleTasks}
            columns={columns}
            loading={loading && !tasks.length}
            tableClassName="table-fixed min-w-[840px]"
            emptyNode={(
              <EmptyState
                icon={<Bot className="h-5 w-5 text-indigo-600 dark:text-indigo-400" />}
                title={hasFilters ? t('未找到匹配的 Agent', 'No matching Agents') : t('创建你的第一个智能体', 'Deploy your first Agent')}
                desc={hasFilters
                  ? t('请调整搜索词或切换状态与运行时筛选。', 'Try adjusting your search query, status tile, or runtime filter.')
                  : t('配置模型、系统提示词、技能与隔离沙箱，几秒内即可发起对话或开放 API/A2A 接入。', 'Configure a model, system prompt, skills, and isolated sandbox to start chatting or expose API/A2A endpoints.')}
                action={!hasFilters ? (
                  <>
                    {onOpenCopilotCreate && (
                      <Btn variant="secondary" onClick={onOpenCopilotCreate}>
                        <Sparkles className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" /> {t('AI 对话创建', 'Create with AI')}
                      </Btn>
                    )}
                    <Btn variant="primary" onClick={onOpenCreate}><Plus className="h-3.5 w-3.5" /> {t('新建 Agent', 'New Agent')}</Btn>
                  </>
                ) : (
                  <Btn variant="secondary" onClick={() => { setSearch(''); setRunnerFilter('all'); setStatusFilter('all'); }}>
                    {t('清除全部筛选', 'Clear filters')}
                  </Btn>
                )}
              />
            )}
          />
        </div>
      </div>
    </div>
  );
}
