import { useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Cpu, Layers, Play, Plus, Puzzle, Trash2 } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, CLS, EmptyState, PageHeader, SearchInput, Tabs } from '../components/ui';
import { hubAPI, isSystemWorkspace } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AgentTemplate } from '../types/api';

type RuntimesTab = 'builtin' | 'custom';

export function RuntimesPage({
  templates, embedded = false, onRefresh, onOpenRegister, onDeployTemplate, onNotify,
}: {
  templates: AgentTemplate[]; embedded?: boolean; onRefresh: () => void; onOpenRegister: () => void;
  onDeployTemplate: (tplID: string) => void; onCopy?: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [tab, setTab] = useState<RuntimesTab>(() => {
    const s = localStorage.getItem('apex_runtimes_tab');
    return s === 'builtin' || s === 'custom' ? s : 'builtin';
  });
  const [search, setSearch] = useState('');

  useEffect(() => { localStorage.setItem('apex_runtimes_tab', tab); }, [tab]);

  const builtinTemplates = useMemo(() => templates.filter((tpl) => tpl.builtin), [templates]);
  const customTemplates = useMemo(() => templates.filter((tpl) => !tpl.builtin), [templates]);
  const filteredBuiltin = useMemo(() => {
    const q = search.trim().toLowerCase();
    return q ? builtinTemplates.filter((tpl) => `${tpl.name} ${tpl.id} ${tpl.description || ''}`.toLowerCase().includes(q)) : builtinTemplates;
  }, [builtinTemplates, search]);

  const handleDelete = async (id: string) => {
    if (!(await confirm({
      title: t('移除自定义运行时', 'Remove Custom Runtime'),
      target: id,
      description: t('确认移除该运行时？', 'Remove this custom runtime?'),
      confirmText: t('确认移除', 'Remove'),
    }))) return;
    try {
      await hubAPI.deleteTemplate(id);
      onNotify(t('已移除运行时 {id}', 'Removed runtime {id}', { id }), 'ok');
      onRefresh();
    } catch (err) {
      onNotify(t('移除失败: {err}', 'Remove failed: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const columns = useMemo<ColumnDef<AgentTemplate, unknown>[]>(() => [
    {
      id: 'id',
      header: 'ID',
      accessorFn: (r) => `${r.id} ${r.name}`,
      cell: ({ row: { original: tpl } }) => <span className="whitespace-nowrap font-mono text-xs font-semibold text-slate-800 dark:text-zinc-100">{tpl.id}</span>,
    },
    {
      id: 'name',
      header: t('名称', 'Name'),
      accessorFn: (r) => r.name,
      cell: ({ row: { original: tpl } }) => <span className="font-medium text-slate-700 dark:text-zinc-200">{tpl.name}</span>,
    },
    {
      id: 'base',
      header: t('底层引擎', 'Base Engine'),
      meta: { align: 'center' },
      accessorFn: (r) => r.base_runner || 'cli-json',
      cell: ({ row }) => {
        const b = row.original.base_runner || 'cli-json';
        return <Badge mono tone="slate">{b}</Badge>;
      },
    },
    {
      id: 'command',
      header: t('启动命令', 'Command'),
      accessorFn: (r) => r.command || '',
      cell: ({ row: { original: tpl } }) => (
        <span className="block max-w-[220px] truncate font-mono text-xs text-slate-500 dark:text-zinc-400" title={tpl.command || undefined}>
          {tpl.command || '-'}
        </span>
      ),
    },
    {
      id: 'image',
      header: t('基础镜像', 'Base Image'),
      accessorFn: (r) => r.default_image,
      cell: ({ row }) => <span className="block max-w-xs truncate font-mono text-xs text-slate-500" title={row.original.default_image}>{row.original.default_image}</span>,
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      enableSorting: false,
      cell: ({ row: { original: tpl } }) => (
        <div className="flex items-center gap-1.5">
          <Btn size="xs" onClick={() => onDeployTemplate(tpl.id)}><Play className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('创建实例', 'Create Instance')}</Btn>
          <Btn variant="danger" size="icon" title={t('移除运行时', 'Remove runtime')} onClick={() => void handleDelete(tpl.id)}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [onDeployTemplate, t]);

  const tabItems = [
    { id: 'builtin' as const, label: t('内置运行时', 'Built-in Runtimes'), badge: builtinTemplates.length, icon: Cpu },
    { id: 'custom' as const, label: t('自定义运行时', 'Custom Runtimes'), badge: customTemplates.length, icon: Layers },
  ];

  return (
    <div className={embedded ? 'space-y-4' : 'flex h-full flex-col overflow-hidden'}>
      {!embedded ? (
        <PageHeader
          title={t('运行时', 'Runtimes')}
          icon={<Puzzle className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />}
          actions={<Btn variant="primary" onClick={onOpenRegister}><Plus className="h-3.5 w-3.5" /> {t('注册运行时', 'Register Runtime')}</Btn>}
          tabs={<Tabs variant="underline" value={tab} onChange={setTab} items={tabItems} />}
        />
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <Tabs value={tab} onChange={setTab} items={tabItems} />
            <SearchInput
              value={search}
              onChange={setSearch}
              placeholder={tab === 'builtin' ? t('搜索内置运行时', 'Search built-in runtimes') : t('搜索自定义运行时', 'Search custom runtimes')}
              className="w-56"
            />
          </div>
          <Btn variant="primary" onClick={onOpenRegister}><Plus className="h-3.5 w-3.5" /> {t('注册运行时', 'Register Runtime')}</Btn>
        </div>
      )}

      <div className={embedded ? '' : 'flex-1 overflow-y-auto px-7 py-6'}>
        <div className={embedded ? '' : 'w-full'}>
        {tab === 'builtin' && (
          <div className="space-y-4">
            {!embedded && <SearchInput value={search} onChange={setSearch} placeholder={t('搜索内置运行时', 'Search built-in runtimes')} className="w-full max-w-xs" />}
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
              {filteredBuiltin.map((tpl) => (
                <div key={tpl.id} className={`${CLS.card} flex flex-col p-5 transition-colors hover:border-zinc-300 dark:hover:border-zinc-700`}>
                  <div className="flex items-center justify-between gap-2">
                    <h3 className="truncate text-sm font-semibold text-zinc-950 dark:text-zinc-100">{tpl.name}</h3>
                    <Badge tone="slate">{tpl.badge || tpl.id}</Badge>
                  </div>
                  {tpl.description && <p className="mt-2 line-clamp-3 text-xs leading-relaxed text-zinc-500 dark:text-zinc-400">{tpl.description}</p>}
                  <div className="mt-4 space-y-1.5 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                    {!isSystemWorkspace(tpl.default_workspace) && (
                      <div className="truncate rounded-lg border border-zinc-200/80 bg-[#fafafa] px-2.5 py-1.5 dark:border-zinc-800 dark:bg-zinc-950/60">
                        {t('工作环境：{ws}', 'Environment: {ws}', { ws: tpl.default_workspace })}
                      </div>
                    )}
                    <div className="truncate rounded-lg border border-zinc-200/80 bg-[#fafafa] px-2.5 py-1.5 dark:border-zinc-800 dark:bg-zinc-950/60" title={tpl.default_image}>
                      {tpl.default_image}
                    </div>
                  </div>
                  <div className="mt-auto pt-4">
                    <div className="flex items-center justify-between border-t border-zinc-100 pt-3.5 dark:border-zinc-800/80">
                      <span className="font-mono text-[11px] text-zinc-400 dark:text-zinc-500">{tpl.id}</span>
                      <Btn size="xs" onClick={() => onDeployTemplate(tpl.id)}>
                        <Play className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('创建实例', 'Create Instance')}
                      </Btn>
                    </div>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {tab === 'custom' && (
          <div className="space-y-4">
            {!embedded && <SearchInput value={search} onChange={setSearch} placeholder={t('搜索自定义运行时', 'Search custom runtimes')} className="w-full max-w-xs" />}
            <DataTable
              data={customTemplates}
              columns={columns}
              globalFilter={search}
              emptyNode={(
                <EmptyState
                  compact
                  icon={<Layers className="h-5 w-5" />}
                  title={search ? t('未找到匹配的自定义运行时', 'No matching custom runtimes') : t('暂无自定义运行时', 'No custom runtimes yet')}
                  desc={t('注册自定义 ACP 或 CLI-JSON 运行时镜像与启动命令，扩展平台支持的智能体引擎。', 'Register custom ACP or CLI-JSON runtime images and commands to extend supported agent engines.')}
                  action={!search ? (
                    <Btn variant="primary" onClick={onOpenRegister}><Plus className="h-3.5 w-3.5" /> {t('注册运行时', 'Register Runtime')}</Btn>
                  ) : undefined}
                />
              )}
            />
          </div>
        )}
        </div>
      </div>
    </div>
  );
}
