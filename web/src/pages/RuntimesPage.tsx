import { useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Cpu, Layers, Play, Plus, SlidersHorizontal, Terminal, Trash2 } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, EmptyState, PageHeader, SearchInput, Tabs } from '../components/ui';
import { hubAPI, isSystemWorkspace } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AgentTemplate } from '../types/api';

type RuntimesTopTab = 'runtimes' | 'env-profiles' | 'sandboxes';

export function RuntimesPage({
  templates, embedded = false, onRefresh, onOpenRegister, onDeployTemplate, onSwitchToEnvProfiles, onSwitchToSandboxes, onNotify,
}: {
  templates: AgentTemplate[]; embedded?: boolean; onRefresh: () => void; onOpenRegister: () => void;
  onDeployTemplate: (tplID: string) => void; onSwitchToEnvProfiles?: () => void; onSwitchToSandboxes?: () => void; onCopy?: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [tab, setTab] = useState<'builtin' | 'custom'>(() => {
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
      cell: ({ row: { original: tpl } }) => <span className="whitespace-nowrap font-mono text-xs font-semibold text-zinc-900 dark:text-zinc-100">{tpl.id}</span>,
    },
    {
      id: 'name',
      header: t('名称', 'Name'),
      accessorFn: (r) => r.name,
      cell: ({ row: { original: tpl } }) => <span className="font-medium text-zinc-800 dark:text-zinc-200">{tpl.name}</span>,
    },
    {
      id: 'base',
      header: t('底层引擎', 'Base Engine'),
      meta: { align: 'center' },
      accessorFn: (r) => r.base_runner || 'cli-json',
      cell: ({ row }) => {
        const b = row.original.base_runner || 'cli-json';
        return <Badge mono tone="indigo">{b}</Badge>;
      },
    },
    {
      id: 'command',
      header: t('启动命令', 'Command'),
      accessorFn: (r) => r.command || '',
      cell: ({ row: { original: tpl } }) => (
        <span className="block max-w-[220px] truncate font-mono text-xs text-zinc-500 dark:text-zinc-400" title={tpl.command || undefined}>
          {tpl.command || '-'}
        </span>
      ),
    },
    {
      id: 'image',
      header: t('基础镜像', 'Base Image'),
      accessorFn: (r) => r.default_image,
      cell: ({ row }) => <span className="block max-w-xs truncate font-mono text-xs text-zinc-500 dark:text-zinc-400" title={row.original.default_image}>{row.original.default_image}</span>,
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      enableSorting: false,
      cell: ({ row: { original: tpl } }) => (
        <div className="flex items-center gap-1">
          <Btn variant="ghost" size="xs" onClick={() => onDeployTemplate(tpl.id)}><Play className="h-3 w-3 text-indigo-600 dark:text-indigo-400" /> {t('创建实例', 'Deploy')}</Btn>
          <Btn variant="ghost" size="icon" className="text-zinc-500 hover:bg-red-500/10 hover:text-red-600 dark:hover:text-red-400" title={t('移除运行时', 'Remove runtime')} aria-label={t('移除运行时 {id}', 'Remove runtime {id}', { id: tpl.id })} onClick={() => void handleDelete(tpl.id)}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [onDeployTemplate, t]);

  const subTabs = [
    { id: 'builtin' as const, label: t('内置运行时', 'Built-in Runtimes'), badge: builtinTemplates.length, icon: Cpu },
    { id: 'custom' as const, label: t('自定义运行时', 'Custom Runtimes'), badge: customTemplates.length, icon: Layers },
  ];

  const topTabs = [
    { id: 'runtimes' as const, label: t('Agent 运行时', 'Agent Runtimes'), badge: templates.length, icon: Cpu },
    ...(onSwitchToEnvProfiles ? [{ id: 'env-profiles' as const, label: t('环境变量', 'Env Profiles'), icon: SlidersHorizontal }] : []),
    ...(onSwitchToSandboxes ? [{ id: 'sandboxes' as const, label: t('通用沙箱', 'Sandboxes'), icon: Terminal }] : []),
  ];

  const handleTopTabChange = (next: RuntimesTopTab) => {
    if (next === 'env-profiles') {
      onSwitchToEnvProfiles?.();
    } else if (next === 'sandboxes') {
      onSwitchToSandboxes?.();
    }
  };

  const isCustomEmpty = tab === 'custom' && !search && customTemplates.length === 0;

  return (
    <div className={embedded ? 'space-y-4' : 'flex h-full flex-col overflow-hidden'}>
      {!embedded ? (
        <PageHeader
          title={onSwitchToSandboxes ? t('运行时与沙箱', 'Runtimes & Sandboxes') : t('运行时与变量', 'Runtimes & Env')}
          actions={!isCustomEmpty ? <Btn variant="primary" onClick={onOpenRegister}><Plus className="h-3.5 w-3.5" /> {t('注册运行时', 'Register Runtime')}</Btn> : undefined}
          tabs={topTabs.length > 1 ? <Tabs variant="underline" value="runtimes" onChange={handleTopTabChange} items={topTabs} /> : undefined}
        />
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <Tabs value={tab} onChange={(next) => setTab(next)} items={subTabs} />
            <SearchInput
              value={search}
              onChange={setSearch}
              placeholder={tab === 'builtin' ? t('搜索内置运行时', 'Search built-in runtimes') : t('搜索自定义运行时', 'Search custom runtimes')}
              className="w-56"
            />
          </div>
          {!isCustomEmpty && <Btn variant="primary" onClick={onOpenRegister}><Plus className="h-3.5 w-3.5" /> {t('注册运行时', 'Register Runtime')}</Btn>}
        </div>
      )}

      <div className={embedded ? '' : 'flex-1 overflow-y-auto bg-[#F7F8FB] px-5 py-6 sm:px-7 dark:bg-[#0D1017]'}>
        <div className={embedded ? '' : 'w-full'}>
          {!embedded && (
            <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2.5">
                <Tabs value={tab} onChange={(next) => setTab(next)} items={subTabs} />
                <SearchInput
                  value={search}
                  onChange={setSearch}
                  placeholder={tab === 'builtin' ? t('搜索内置运行时', 'Search built-in runtimes') : t('搜索自定义运行时', 'Search custom runtimes')}
                  className="w-64 max-w-full"
                />
              </div>
              <span className="font-mono text-xs text-zinc-500 dark:text-zinc-400">
                {t('共 {n} 个运行时', '{n} runtimes', { n: tab === 'builtin' ? filteredBuiltin.length : customTemplates.length })}
              </span>
            </div>
          )}
          {tab === 'builtin' && (
            <div>
              <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2 xl:grid-cols-3">
                {filteredBuiltin.map((tpl) => (
                  <div key={tpl.id} className="group flex flex-col justify-between rounded-lg border border-zinc-200/90 bg-white p-4 transition-colors hover:border-indigo-300/80 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40">
                    <div className="space-y-2">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <h3 className="truncate text-[14px] font-semibold tracking-[-0.015em] text-zinc-950 dark:text-zinc-50">{tpl.name}</h3>
                          <code className="font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400">{tpl.id}</code>
                        </div>
                        <Badge tone="indigo">{tpl.badge || tpl.id}</Badge>
                      </div>
                      {tpl.description && <p className="line-clamp-2 text-[12.5px] leading-relaxed text-zinc-600 dark:text-zinc-400">{tpl.description}</p>}
                    </div>
                    <div className="mt-4 flex items-center justify-between gap-3 border-t border-zinc-100 pt-3 dark:border-zinc-800/80">
                      <div className="min-w-0 flex-1 space-y-0.5 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                        <div className="truncate" title={tpl.default_image}>{tpl.default_image}</div>
                        {!isSystemWorkspace(tpl.default_workspace) && (
                          <div className="truncate">{t('环境：{ws}', 'Env: {ws}', { ws: tpl.default_workspace })}</div>
                        )}
                      </div>
                      <Btn variant="secondary" size="xs" onClick={() => onDeployTemplate(tpl.id)}>
                        <Play className="h-3 w-3 text-indigo-600 dark:text-indigo-400" /> {t('部署', 'Deploy')}
                      </Btn>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}

          {tab === 'custom' && (
            <div>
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
