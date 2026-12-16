import { useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { BookOpen, Copy, Cpu, Layers, Play, Plus, Trash2 } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { MarkdownView } from '../components/MarkdownView';
import { Badge, Btn, CLS, SearchInput, Spinner, Tabs } from '../components/ui';
import { hubAPI, isSystemWorkspace } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AgentTemplate } from '../types/api';

type RuntimesTab = 'builtin' | 'custom' | 'spec';

export function RuntimesPage({
  templates, onRefresh, onOpenRegister, onDeployTemplate, onCopy, onNotify,
}: {
  templates: AgentTemplate[]; onRefresh: () => void; onOpenRegister: () => void;
  onDeployTemplate: (tplID: string) => void; onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [tab, setTab] = useState<RuntimesTab>(() => {
    const s = localStorage.getItem('apex_runtimes_tab');
    return s === 'builtin' || s === 'custom' || s === 'spec' ? s : 'builtin';
  });
  const [search, setSearch] = useState('');
  const [specMD, setSpecMD] = useState('');
  const [loadingSpec, setLoadingSpec] = useState(false);

  useEffect(() => { localStorage.setItem('apex_runtimes_tab', tab); }, [tab]);

  const builtinTemplates = useMemo(() => templates.filter((tpl) => tpl.builtin), [templates]);
  const customTemplates = useMemo(() => templates.filter((tpl) => !tpl.builtin), [templates]);
  const filteredBuiltin = useMemo(() => {
    const q = search.trim().toLowerCase();
    return q ? builtinTemplates.filter((tpl) => `${tpl.name} ${tpl.id} ${tpl.description || ''}`.toLowerCase().includes(q)) : builtinTemplates;
  }, [builtinTemplates, search]);

  useEffect(() => {
    if (tab !== 'spec' || specMD) return;
    setLoadingSpec(true);
    hubAPI.getSpec()
      .then((d) => setSpecMD(d.markdown || ''))
      .catch((e) => setSpecMD(t('加载规范失败: {err}', 'Failed to load spec: {err}', { err: (e as Error).message })))
      .finally(() => setLoadingSpec(false));
  }, [tab, specMD, t]);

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
      id: 'name',
      header: t('运行时名称 / ID', 'Runtime Name / ID'),
      accessorFn: (r) => `${r.name} ${r.id}`,
      cell: ({ row: { original: tpl } }) => (
        <div>
          <div className="font-semibold">{tpl.name}</div>
          <div className="mt-0.5 font-mono text-[11px] text-slate-500">{tpl.id}</div>
        </div>
      ),
    },
    {
      id: 'base',
      header: t('底层引擎', 'Base Engine'),
      accessorFn: (r) => r.base_runner || 'cli-json',
      cell: ({ row }) => {
        const b = row.original.base_runner || 'cli-json';
        return <Badge mono tone={b === 'omp' ? 'violet' : b === 'acp' ? 'emerald' : b === 'pi' ? 'blue' : 'amber'}>{b}</Badge>;
      },
    },
    {
      id: 'ext',
      header: t('扩展与脚本', 'Extensions & Scripts'),
      enableSorting: false,
      cell: ({ row: { original: tpl } }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          {tpl.mcp_json && <Badge tone="violet">MCP</Badge>}
          {(tpl.skills_count ?? 0) > 0 && <Badge tone="blue">Skills: {tpl.skills_count}</Badge>}
          {(tpl.files_count ?? 0) > 0 && <Badge>{t('脚本', 'Scripts')}: {tpl.files_count}</Badge>}
          {tpl.command && <span className="max-w-[220px] truncate font-mono text-[11px] text-slate-500" title={tpl.command}>{tpl.command}</span>}
        </div>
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
          <Btn variant="primary" size="xs" onClick={() => onDeployTemplate(tpl.id)}><Play className="h-3 w-3" /> {t('创建实例', 'Create Instance')}</Btn>
          <Btn variant="danger" size="icon" title={t('移除运行时', 'Remove runtime')} onClick={() => void handleDelete(tpl.id)}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [onDeployTemplate, t]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className="shrink-0 border-b border-slate-200 bg-white px-7 pt-4 dark:border-zinc-800 dark:bg-zinc-950">
        <div className="flex items-center justify-between gap-4">
          <h1 className="text-[17px] font-semibold tracking-tight">{t('运行时', 'Runtimes')}</h1>
          <Btn variant="primary" onClick={onOpenRegister}><Plus className="h-3.5 w-3.5" /> {t('注册运行时', 'Register Runtime')}</Btn>
        </div>
        <Tabs
          variant="underline"
          value={tab}
          onChange={setTab}
          items={[
            { id: 'builtin', label: t('内置运行时', 'Built-in Runtimes'), badge: builtinTemplates.length, icon: Cpu },
            { id: 'custom', label: t('自定义运行时', 'Custom Runtimes'), badge: customTemplates.length, icon: Layers },
            { id: 'spec', label: t('开发规范', 'Dev Spec'), icon: BookOpen },
          ]}
        />
      </header>

      <div className="flex-1 overflow-y-auto px-7 py-6">
        {tab === 'builtin' && (
          <div className="space-y-4">
            <SearchInput value={search} onChange={setSearch} placeholder={t('搜索内置运行时', 'Search built-in runtimes')} className="w-full max-w-xs" />
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
              {filteredBuiltin.map((tpl) => (
                <div key={tpl.id} className={`${CLS.card} flex flex-col gap-3 p-5`}>
                  <div className="flex items-center justify-between gap-2">
                    <h3 className="text-sm font-semibold">{tpl.name}</h3>
                    <Badge tone={tpl.id === 'omp' ? 'violet' : tpl.id === 'pi' ? 'blue' : 'emerald'}>{tpl.badge || tpl.id}</Badge>
                  </div>
                  {tpl.description && <p className="text-xs leading-relaxed text-slate-500 dark:text-zinc-400">{tpl.description}</p>}
                  <div className="space-y-1.5 font-mono text-[11.5px] text-slate-600 dark:text-zinc-400">
                    {!isSystemWorkspace(tpl.default_workspace) && (
                      <div className="truncate rounded-md border border-slate-200 bg-slate-50 px-2.5 py-1.5 dark:border-zinc-800 dark:bg-zinc-950">
                        {t('工作区：{ws}', 'Workspace: {ws}', { ws: tpl.default_workspace })}
                      </div>
                    )}
                    <div className="truncate rounded-md border border-slate-200 bg-slate-50 px-2.5 py-1.5 dark:border-zinc-800 dark:bg-zinc-950" title={tpl.default_image}>
                      {t('镜像：{img}', 'Image: {img}', { img: tpl.default_image })}
                    </div>
                  </div>
                  <div className="mt-auto flex items-center justify-between pt-1">
                    <Btn variant="primary" onClick={() => onDeployTemplate(tpl.id)}>{t('创建实例', 'Create Instance')}</Btn>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {tab === 'custom' && (
          <div className="space-y-4">
            <SearchInput value={search} onChange={setSearch} placeholder={t('搜索自定义运行时', 'Search custom runtimes')} className="w-full max-w-xs" />
            <DataTable data={customTemplates} columns={columns} globalFilter={search} emptyText={t('暂无自定义运行时', 'No custom runtimes yet')} />
          </div>
        )}

        {tab === 'spec' && (
          <div className="mx-auto max-w-4xl space-y-4">
            <div className="flex justify-end"><Btn disabled={!specMD} onClick={() => onCopy(specMD)}><Copy className="h-3.5 w-3.5" /> {t('复制', 'Copy')}</Btn></div>
            <div className={`${CLS.card} rounded-2xl p-6`}>{loadingSpec ? <Spinner /> : <MarkdownView content={specMD} onCopy={onCopy} />}</div>
          </div>
        )}
      </div>
    </div>
  );
}
