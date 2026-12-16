import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  ArrowRight, Bot, Check, ChevronDown, ChevronRight, ChevronsUpDown, Copy, Download, Eye,
  FileText, FolderTree, List, RefreshCw, Search, Trash2, X,
} from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, CLS, SearchInput, Tabs } from '../components/ui';
import { APP_BASE, artifactDownloadURL } from '../lib/api';
import { formatBytes, formatTime, getTaskStatusInfo } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, ArtifactInfo } from '../types/api';

interface ArtifactsPageProps {
  artifacts: ArtifactInfo[];
  tasks?: AXTask[];
  bucket: string;
  filter: string;
  embedded?: boolean;
  onFilterChange: (val: string) => void;
  onRefresh: () => void;
  onOpenAgent?: (name: string) => void;
  onPreview: (art: { key: string; filename: string; downloadPath: string }) => void;
  onDelete: (key: string) => void;
  onCopy: (text: string) => void;
}

interface AgentArtifactGroup {
  agent: string;
  items: ArtifactInfo[];
  totalSize: number;
  latestModified: string;
  latestTs: number;
  task?: AXTask;
}

const EMPTY_TASKS: AXTask[] = [];
const ACTION_BTN = 'inline-flex h-7 items-center gap-1 rounded-lg border border-slate-200 bg-white px-1.5 @min-[55rem]:px-2.5 text-xs font-medium text-slate-700 hover:bg-slate-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800';

export function ArtifactsPage({
  artifacts, tasks = EMPTY_TASKS, bucket, filter, embedded = false, onFilterChange, onRefresh, onOpenAgent, onPreview, onDelete, onCopy,
}: ArtifactsPageProps) {
  const { lang, t } = useI18n();
  const [viewMode, setViewMode] = useState<'grouped' | 'list'>('grouped');
  const [selectedAgent, setSelectedAgent] = useState<string>('');
  const [scopeFilter, setScopeFilter] = useState<'all' | 'active' | 'archived'>('all');
  // Default collapsed: only agents explicitly toggled open (or explicitly selected) are expanded.
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerQuery, setPickerQuery] = useState('');
  const pickerRef = useRef<HTMLDivElement>(null);
  const pickerInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!pickerOpen) return;
    const onDown = (e: MouseEvent) => {
      if (pickerRef.current && !pickerRef.current.contains(e.target as Node)) setPickerOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setPickerOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    const raf = window.requestAnimationFrame(() => pickerInputRef.current?.focus());
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
      window.cancelAnimationFrame(raf);
    };
  }, [pickerOpen]);

  const taskMap = useMemo(() => {
    const m = new Map<string, AXTask>();
    for (const tk of tasks) {
      const name = String(tk?.metadata?.name ?? '');
      if (name) m.set(name, tk);
    }
    return m;
  }, [tasks]);

  const allGroups = useMemo<AgentArtifactGroup[]>(() => {
    const map = new Map<string, AgentArtifactGroup>();
    for (const a of artifacts) {
      const agent = String(a?.task ?? '').trim();
      const ts = a?.last_modified ? Date.parse(String(a.last_modified)) || 0 : 0;
      let g = map.get(agent);
      if (!g) {
        g = { agent, items: [], totalSize: 0, latestModified: String(a?.last_modified ?? ''), latestTs: ts, task: agent ? taskMap.get(agent) : undefined };
        map.set(agent, g);
      }
      g.items.push(a);
      g.totalSize += Number(a?.size ?? 0) || 0;
      if (ts > g.latestTs) {
        g.latestTs = ts;
        g.latestModified = String(a?.last_modified ?? '');
      }
    }
    const list = Array.from(map.values());
    for (const g of list) {
      g.items.sort((x, y) => (Date.parse(String(y.last_modified ?? '')) || 0) - (Date.parse(String(x.last_modified ?? '')) || 0));
    }
    list.sort((a, b) => b.latestTs - a.latestTs || a.agent.localeCompare(b.agent));
    return list;
  }, [artifacts, taskMap]);

  const activeAgent = useMemo(() => (
    selectedAgent && allGroups.some((g) => g.agent === selectedAgent) ? selectedAgent : ''
  ), [allGroups, selectedAgent]);

  const activeGroupObj = useMemo(() => (
    activeAgent ? allGroups.find((g) => g.agent === activeAgent) || null : null
  ), [activeAgent, allGroups]);

  const pickerGroups = useMemo(() => {
    const q = pickerQuery.trim().toLowerCase();
    return allGroups.filter((g) => {
      if (scopeFilter === 'active' && !g.task) return false;
      if (scopeFilter === 'archived' && g.task) return false;
      if (!q) return true;
      return (g.agent || t('未分类', 'Uncategorized')).toLowerCase().includes(q);
    });
  }, [allGroups, pickerQuery, scopeFilter, t]);

  const filteredArtifacts = useMemo(() => {
    const q = filter.trim().toLowerCase();
    return artifacts.filter((a) => {
      const agent = String(a?.task ?? '').trim();
      const hasTask = Boolean(agent && taskMap.has(agent));
      if (scopeFilter === 'active' && !hasTask) return false;
      if (scopeFilter === 'archived' && hasTask) return false;
      if (activeAgent && agent !== activeAgent) return false;
      if (!q) return true;
      const hay = `${String(a?.filename ?? '')} ${agent} ${String(a?.key ?? '')}`.toLowerCase();
      return hay.includes(q);
    });
  }, [activeAgent, artifacts, filter, scopeFilter, taskMap]);

  const visibleGroups = useMemo<AgentArtifactGroup[]>(() => {
    const map = new Map<string, AgentArtifactGroup>();
    for (const a of filteredArtifacts) {
      const agent = String(a?.task ?? '').trim();
      const ts = a?.last_modified ? Date.parse(String(a.last_modified)) || 0 : 0;
      let g = map.get(agent);
      if (!g) {
        g = { agent, items: [], totalSize: 0, latestModified: String(a?.last_modified ?? ''), latestTs: ts, task: agent ? taskMap.get(agent) : undefined };
        map.set(agent, g);
      }
      g.items.push(a);
      g.totalSize += Number(a?.size ?? 0) || 0;
      if (ts > g.latestTs) {
        g.latestTs = ts;
        g.latestModified = String(a?.last_modified ?? '');
      }
    }
    const list = Array.from(map.values());
    for (const g of list) {
      g.items.sort((x, y) => (Date.parse(String(y.last_modified ?? '')) || 0) - (Date.parse(String(x.last_modified ?? '')) || 0));
    }
    list.sort((a, b) => b.latestTs - a.latestTs || a.agent.localeCompare(b.agent));
    return list;
  }, [filteredArtifacts, taskMap]);

  const totalSize = useMemo(() => filteredArtifacts.reduce((acc, a) => acc + (Number(a?.size ?? 0) || 0), 0), [filteredArtifacts]);
  const activeCount = useMemo(() => allGroups.filter((g) => Boolean(g.task)).length, [allGroups]);
  const archivedCount = useMemo(() => allGroups.filter((g) => !g.task).length, [allGroups]);

  const isGroupExpanded = useCallback((agentKey: string) => {
    if (agentKey in expanded) return Boolean(expanded[agentKey]);
    // Auto-expand when user explicitly picked a single agent or filtered directly to 1 exact agent.
    if (activeAgent && activeAgent === agentKey) return true;
    return false;
  }, [activeAgent, expanded]);

  const toggleGroup = useCallback((agentKey: string) => {
    setExpanded((prev) => {
      const cur = agentKey in prev ? Boolean(prev[agentKey]) : Boolean(activeAgent && activeAgent === agentKey);
      return { ...prev, [agentKey]: !cur };
    });
  }, [activeAgent]);

  const allExpanded = useMemo(
    () => visibleGroups.length > 0 && visibleGroups.every((g) => isGroupExpanded(g.agent)),
    [isGroupExpanded, visibleGroups],
  );

  const toggleAllGroups = useCallback(() => {
    const nextVal = !allExpanded;
    const next: Record<string, boolean> = {};
    for (const g of visibleGroups) next[g.agent] = nextVal;
    setExpanded(next);
  }, [allExpanded, visibleGroups]);

  const selectAgent = useCallback((agentKey: string) => {
    setSelectedAgent(agentKey);
    setPickerOpen(false);
    setPickerQuery('');
    if (agentKey) {
      setExpanded((prev) => ({ ...prev, [agentKey]: true }));
    }
  }, []);

  const renderActions = useCallback((a: ArtifactInfo) => {
    const absURL = `${window.location.origin}${APP_BASE}/${String(a.download_path ?? '').replace(/^\/+/, '')}`;
    return (
      <div className="flex w-max items-center gap-1.5 whitespace-nowrap">
        <button type="button" aria-label={t('预览', 'Preview')} title={t('预览', 'Preview')} className={ACTION_BTN}
          onClick={() => onPreview({ key: a.key, filename: a.filename, downloadPath: a.download_path })}>
          <Eye className="h-3.5 w-3.5" /> <span className="hidden @min-[55rem]:inline">{t('预览', 'Preview')}</span>
        </button>
        <button type="button" aria-label={t('复制链接', 'Copy Link')} title={t('复制链接', 'Copy Link')} className={ACTION_BTN} onClick={() => onCopy(absURL)}>
          <Copy className="h-3.5 w-3.5" /> <span className="hidden @min-[55rem]:inline">{t('链接', 'Link')}</span>
        </button>
        <a href={artifactDownloadURL(a.download_path)} download aria-label={t('下载', 'Download')} title={t('下载', 'Download')}
          className="inline-flex h-7 items-center gap-1 rounded-lg bg-blue-600 px-1.5 @min-[55rem]:px-2.5 text-xs font-medium text-white hover:bg-blue-700">
          <Download className="h-3.5 w-3.5" /> <span className="hidden @min-[55rem]:inline">{t('下载', 'Download')}</span>
        </a>
        <Btn variant="danger" size="icon" aria-label={t('删除', 'Delete')} title={t('删除', 'Delete')} onClick={() => onDelete(a.key)}><Trash2 className="h-3.5 w-3.5" /></Btn>
      </div>
    );
  }, [onCopy, onDelete, onPreview, t]);

  const columns = useMemo<ColumnDef<ArtifactInfo, unknown>[]>(() => [
    {
      id: 'filename',
      header: t('文件名', 'File Name'),
      accessorFn: (row) => `${String(row.filename ?? '')} ${String(row.task ?? '')} ${String(row.key ?? '')}`,
      cell: ({ row: { original: a } }) => (
        <div>
          <div title={a.filename} className="truncate font-semibold text-slate-900 dark:text-zinc-100">{a.filename}</div>
          <div title={a.key} className="mt-0.5 truncate font-mono text-[11px] text-slate-400">{a.key}</div>
        </div>
      ),
    },
    {
      id: 'task',
      header: t('所属 Agent', 'Agent'),
      accessorKey: 'task',
      cell: ({ row: { original: a } }) => (
        <button
          type="button"
          onClick={() => selectAgent(String(a.task ?? '').trim())}
          title={t('仅查看该 Agent 的产物', 'Filter artifacts by this agent')}
          className="max-w-full text-left"
        >
          <Badge tone="blue" title={a.task || '-'} className="inline-block max-w-24 @min-[44rem]:max-w-28 truncate align-middle @min-[55rem]:max-w-44 hover:brightness-95">
            {a.task || t('未分类', 'Uncategorized')}
          </Badge>
        </button>
      ),
    },
    {
      id: 'size',
      header: t('大小', 'Size'),
      accessorKey: 'size',
      cell: ({ row }) => <span className="whitespace-nowrap tabular-nums">{formatBytes(row.original.size)}</span>,
    },
    {
      id: 'last_modified',
      header: t('更新时间', 'Updated'),
      accessorKey: 'last_modified',
      cell: ({ row }) => <span className="whitespace-nowrap text-slate-500 tabular-nums dark:text-zinc-400">{formatTime(row.original.last_modified, lang)}</span>,
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      enableSorting: false,
      cell: ({ row: { original: a } }) => renderActions(a),
    },
  ], [lang, renderActions, selectAgent, t]);

  return (
    <div className={embedded ? 'flex min-h-0 flex-1 flex-col overflow-hidden' : 'flex h-full flex-col overflow-hidden'}>
      {!embedded && (
        <header className={`${CLS.header} flex flex-wrap items-center justify-between gap-4`}>
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-[17px] font-semibold tracking-tight">{t('运行产物', 'Run Artifacts')}</h1>
            <Badge mono>{bucket || 'ax-artifacts'}</Badge>
            <span className="text-xs text-slate-500 dark:text-zinc-400">
              {t('{agents} 个 Agent · {files} 份文件 · {size}', '{agents} agents · {files} files · {size}', {
                agents: visibleGroups.length,
                files: filteredArtifacts.length,
                size: formatBytes(totalSize),
              })}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Tabs
              className="shrink-0 flex-nowrap"
              value={viewMode}
              onChange={setViewMode}
              items={[
                { id: 'grouped', label: t('按 Agent 分类', 'By Agent'), icon: FolderTree },
                { id: 'list', label: t('全部列表', 'All Files'), icon: List },
              ]}
            />
            <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
          </div>
        </header>
      )}

      <div className="@container flex-1 overflow-y-auto px-7 py-5">
        {embedded && (
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <Badge mono>{bucket || 'ax-artifacts'}</Badge>
              <span className="text-xs text-slate-500 dark:text-zinc-400">
                {t('{agents} 个 Agent · {files} 份文件 · {size}', '{agents} agents · {files} files · {size}', {
                  agents: visibleGroups.length,
                  files: filteredArtifacts.length,
                  size: formatBytes(totalSize),
                })}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Tabs
                className="shrink-0 flex-nowrap"
                value={viewMode}
                onChange={setViewMode}
                items={[
                  { id: 'grouped', label: t('按 Agent 分类', 'By Agent'), icon: FolderTree },
                  { id: 'list', label: t('全部列表', 'All Files'), icon: List },
                ]}
              />
              <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
            </div>
          </div>
        )}
        {/* Compact scalable filter bar: Searchable Agent Picker + Status Scope + Filename Search + Expand/Collapse */}
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <div ref={pickerRef} className="relative">
              <button
                type="button"
                aria-haspopup="listbox"
                aria-expanded={pickerOpen}
                onClick={() => setPickerOpen((v) => !v)}
                className="flex h-8 min-w-[230px] max-w-[300px] items-center justify-between gap-2 rounded-lg border border-slate-300 bg-white px-2.5 text-left text-xs transition hover:border-slate-400 focus:border-blue-500 focus:ring-2 focus:ring-blue-500/15 dark:border-zinc-700 dark:bg-zinc-900 dark:hover:border-zinc-600"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <Bot className="h-3.5 w-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
                  {activeGroupObj ? (
                    <>
                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${activeGroupObj.task?.bridge?.online ? 'bg-emerald-500' : activeGroupObj.task ? 'bg-slate-400' : 'bg-slate-300 dark:bg-zinc-600'}`} />
                      <span className="truncate font-mono font-medium text-slate-900 dark:text-zinc-100">{activeGroupObj.agent || t('未分类', 'Uncategorized')}</span>
                      <span className="shrink-0 rounded-full bg-blue-50 px-1.5 py-0.2 font-mono text-[10px] text-blue-700 dark:bg-blue-500/15 dark:text-blue-300">{activeGroupObj.items.length}</span>
                    </>
                  ) : (
                    <>
                      <span className="truncate font-medium text-slate-700 dark:text-zinc-200">{t('全部 Agent', 'All Agents')}</span>
                      <span className="shrink-0 rounded-full bg-slate-100 px-1.5 py-0.2 font-mono text-[10px] text-slate-500 dark:bg-zinc-800 dark:text-zinc-400">{allGroups.length}</span>
                    </>
                  )}
                </span>
                <span className="flex shrink-0 items-center gap-1">
                  {activeAgent && (
                    <span
                      role="button"
                      tabIndex={0}
                      aria-label={t('清除 Agent 筛选', 'Clear agent filter')}
                      onClick={(e) => { e.stopPropagation(); selectAgent(''); }}
                      onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); e.stopPropagation(); selectAgent(''); } }}
                      className="rounded p-0.5 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                    >
                      <X className="h-3 w-3" />
                    </span>
                  )}
                  <ChevronsUpDown className="h-3.5 w-3.5 text-slate-400" />
                </span>
              </button>

              {pickerOpen && (
                <div className="absolute top-full left-0 z-40 mt-1.5 w-80 overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xl ring-1 ring-slate-900/5 dark:border-zinc-800 dark:bg-zinc-900 dark:ring-black/40">
                  <div className="border-b border-slate-100 p-2 dark:border-zinc-800">
                    <div className="relative">
                      <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
                      <input
                        ref={pickerInputRef}
                        value={pickerQuery}
                        onChange={(e) => setPickerQuery(e.target.value)}
                        placeholder={t('搜索 Agent 名称...', 'Search agents...')}
                        className="w-full rounded-lg border border-slate-200 bg-slate-50 py-1.5 pr-2.5 pl-8 text-xs outline-none focus:border-blue-500 focus:bg-white dark:border-zinc-700 dark:bg-zinc-950 dark:focus:bg-zinc-950"
                      />
                    </div>
                  </div>
                  <div role="listbox" className="max-h-72 overflow-y-auto p-1">
                    <button
                      type="button"
                      role="option"
                      aria-selected={!activeAgent}
                      onClick={() => selectAgent('')}
                      className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
                        !activeAgent ? 'bg-blue-50 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300' : 'text-slate-700 hover:bg-slate-100 dark:text-zinc-200 dark:hover:bg-zinc-800'
                      }`}
                    >
                      <span className="font-medium">{t('全部 Agent', 'All Agents')}</span>
                      <span className="flex items-center gap-1.5 font-mono text-[10.5px] text-slate-400">
                        <span>{t('{n} 份', '{n} files', { n: artifacts.length })}</span>
                        {!activeAgent && <Check className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />}
                      </span>
                    </button>

                    {pickerGroups.length === 0 ? (
                      <div className="py-6 text-center text-xs text-slate-400">{t('未匹配到 Agent', 'No matching agents')}</div>
                    ) : pickerGroups.map((g) => {
                      const selected = activeAgent === g.agent;
                      const label = g.agent || t('未分类', 'Uncategorized');
                      const liveOnline = Boolean(g.task?.bridge?.online);
                      return (
                        <button
                          key={g.agent || '__uncategorized__'}
                          type="button"
                          role="option"
                          aria-selected={selected}
                          onClick={() => selectAgent(g.agent)}
                          className={`mt-0.5 flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
                            selected ? 'bg-blue-50 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300' : 'text-slate-700 hover:bg-slate-100 dark:text-zinc-200 dark:hover:bg-zinc-800'
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2">
                            <span className={`h-2 w-2 shrink-0 rounded-full ${liveOnline ? 'bg-emerald-500' : g.task ? 'bg-slate-400' : 'bg-slate-300 dark:bg-zinc-600'}`} />
                            <div className="min-w-0">
                              <div className="truncate font-mono text-[11.5px] font-medium">{label}</div>
                              <div className="text-[10px] text-slate-400">
                                {g.task ? (liveOnline ? t('在线实例', 'Online') : t('休眠实例', 'Suspended')) : t('历史归档', 'Archived')} · {formatBytes(g.totalSize)}
                              </div>
                            </div>
                          </div>
                          <span className="flex shrink-0 items-center gap-1.5">
                            <span className="rounded-full bg-slate-100 px-1.5 py-0.2 font-mono text-[10px] text-slate-600 dark:bg-zinc-800 dark:text-zinc-300">{g.items.length}</span>
                            {selected && <Check className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>

            <Tabs
              className="shrink-0 flex-nowrap"
              value={scopeFilter}
              onChange={(next) => { setScopeFilter(next); setSelectedAgent(''); }}
              items={[
                { id: 'all', label: t('全部', 'All'), badge: allGroups.length || undefined },
                { id: 'active', label: t('活跃实例', 'Active'), badge: activeCount || undefined },
                { id: 'archived', label: t('历史归档', 'Archived'), badge: archivedCount || undefined },
              ]}
            />

            <SearchInput value={filter} onChange={onFilterChange} placeholder={t('搜索文件名或路径...', 'Search filename or path...')} className="w-56" />
          </div>

          {viewMode === 'grouped' && visibleGroups.length > 0 && (
            <Btn size="xs" variant="secondary" onClick={toggleAllGroups}>
              {allExpanded ? t('全部收起', 'Collapse All') : t('全部展开', 'Expand All')}
            </Btn>
          )}
        </div>

        {viewMode === 'grouped' ? (
          visibleGroups.length === 0 ? (
            <div className={`${CLS.card} py-14 text-center text-sm text-slate-400 dark:text-zinc-500`}>
              {t('暂无产物', 'No artifacts yet')}
            </div>
          ) : (
            <div className="space-y-2.5">
              {visibleGroups.map((g) => {
                const open = isGroupExpanded(g.agent);
                const st = g.task ? getTaskStatusInfo(g.task, lang) : null;
                const groupLabel = g.agent || t('未分类', 'Uncategorized');
                return (
                  <section key={g.agent || '__uncategorized__'} data-agent-group={g.agent} data-expanded={open ? 'true' : 'false'} className={`${CLS.card} overflow-hidden`}>
                    <div className={`flex flex-wrap items-center justify-between gap-2 px-4 py-3 transition-colors ${open ? 'border-b border-slate-200/80 bg-slate-50/80 dark:border-zinc-800 dark:bg-zinc-950/50' : 'hover:bg-slate-50/70 dark:hover:bg-zinc-800/30'}`}>
                      <button
                        type="button"
                        aria-expanded={open}
                        onClick={() => toggleGroup(g.agent)}
                        className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                      >
                        {open ? <ChevronDown className="h-4 w-4 shrink-0 text-slate-400" /> : <ChevronRight className="h-4 w-4 shrink-0 text-slate-400" />}
                        <span className="grid h-7 w-7 shrink-0 place-items-center rounded-lg bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-400">
                          <Bot className="h-3.5 w-3.5" />
                        </span>
                        <span className="truncate font-mono text-[13px] font-semibold text-slate-900 dark:text-zinc-100">{groupLabel}</span>
                        {st ? (
                          <Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>
                        ) : g.agent ? (
                          <Badge tone="slate">{t('历史归档', 'Archived')}</Badge>
                        ) : null}
                        <Badge tone="blue">{t('{n} 个文件', '{n} files', { n: g.items.length })}</Badge>
                        <Badge mono>{formatBytes(g.totalSize)}</Badge>
                      </button>

                      <div className="flex shrink-0 items-center gap-2">
                        {g.latestModified && (
                          <span className="hidden font-mono text-[11px] text-slate-400 sm:inline">
                            {formatTime(g.latestModified, lang)}
                          </span>
                        )}
                        {g.task && onOpenAgent && (
                          <Btn size="xs" onClick={() => onOpenAgent(g.agent)}>
                            {t('打开实例', 'Open Instance')} <ArrowRight className="h-3 w-3" />
                          </Btn>
                        )}
                      </div>
                    </div>

                    {open && (
                      <div className="overflow-x-auto">
                        <table className="w-full border-collapse text-left text-[13px]">
                          <tbody className="divide-y divide-slate-200/70 dark:divide-zinc-800/70">
                            {g.items.map((a) => {
                              const fname = String(a.filename ?? '');
                              const slashIdx = fname.lastIndexOf('/');
                              const dirPrefix = slashIdx >= 0 ? fname.slice(0, slashIdx + 1) : '';
                              const baseName = slashIdx >= 0 ? fname.slice(slashIdx + 1) : fname;
                              return (
                                <tr key={a.key} className="transition-colors hover:bg-slate-50/80 dark:hover:bg-zinc-800/40">
                                  <td className="w-full max-w-0 min-w-48 px-4 py-2.5 align-middle">
                                    <div className="flex min-w-0 items-center gap-2.5">
                                      <FileText className="h-4 w-4 shrink-0 text-slate-400 dark:text-zinc-500" />
                                      <div className="min-w-0 flex-1">
                                        <div title={fname} className="truncate text-[13px]">
                                          {dirPrefix && <span className="font-mono text-[12px] text-slate-400 dark:text-zinc-500">{dirPrefix}</span>}
                                          <span className="font-semibold text-slate-900 dark:text-zinc-100">{baseName}</span>
                                        </div>
                                        <div title={a.key} className="truncate font-mono text-[10.5px] text-slate-400 dark:text-zinc-500">{a.key}</div>
                                      </div>
                                    </div>
                                  </td>
                                  <td className="whitespace-nowrap px-4 py-2.5 align-middle font-mono text-xs text-slate-600 tabular-nums dark:text-zinc-300">
                                    {formatBytes(a.size)}
                                  </td>
                                  <td className="whitespace-nowrap px-4 py-2.5 align-middle font-mono text-xs text-slate-500 tabular-nums dark:text-zinc-400">
                                    {formatTime(a.last_modified, lang)}
                                  </td>
                                  <td className="whitespace-nowrap px-4 py-2.5 align-middle">
                                    {renderActions(a)}
                                  </td>
                                </tr>
                              );
                            })}
                          </tbody>
                        </table>
                      </div>
                    )}
                  </section>
                );
              })}
            </div>
          )
        ) : (
          <div className="[&_tbody_td:first-child]:w-full [&_tbody_td:first-child]:max-w-0 [&_tbody_td:first-child]:min-w-44 @max-[44rem]:[&_td]:px-2 @max-[44rem]:[&_th]:px-2 @max-[44rem]:[&_tbody_td:first-child]:min-w-36">
            <DataTable data={filteredArtifacts} columns={columns} emptyText={t('暂无产物', 'No artifacts yet')} />
          </div>
        )}
      </div>
    </div>
  );
}
