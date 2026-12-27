import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  ArrowRight, Bot, Box, Check, ChevronDown, ChevronRight, ChevronsUpDown, Copy, Download, Eye,
  FileText, FolderTree, List, RefreshCw, Search, Trash2, X,
} from 'lucide-react';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, CLS, EmptyState, PageHeader, SearchInput, Tabs } from '../components/ui';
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
  onBatchDelete?: (keys: string[]) => Promise<void>;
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
const ACTION_BTN = 'inline-flex h-7 items-center gap-1 rounded-md border border-zinc-200/95 bg-white px-1.5 @min-[55rem]:px-2.5 text-xs font-medium text-zinc-700 transition hover:bg-zinc-100 hover:text-zinc-950 dark:border-zinc-700 dark:bg-[#171B26] dark:text-zinc-200 dark:hover:bg-zinc-800';

export function ArtifactsPage({
  artifacts, tasks = EMPTY_TASKS, bucket, filter, embedded = false, onFilterChange, onRefresh, onOpenAgent, onPreview, onDelete, onBatchDelete, onCopy,
}: ArtifactsPageProps) {
  const { lang, t } = useI18n();
  const [viewMode, setViewMode] = useState<'grouped' | 'list'>('grouped');
  const [selectedAgent, setSelectedAgent] = useState<string>('');
  const [scopeFilter, setScopeFilter] = useState<'all' | 'active' | 'archived'>('all');
  // Default collapsed: only agents explicitly toggled open (or explicitly selected) are expanded.
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(() => new Set());
  const [batchBusy, setBatchBusy] = useState(false);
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

  const filteredKeySet = useMemo(() => new Set(filteredArtifacts.map((a) => a.key)), [filteredArtifacts]);
  const activeSelectedKeys = useMemo(() => [...selectedKeys].filter((k) => filteredKeySet.has(k)), [filteredKeySet, selectedKeys]);
  const allFilteredSelected = filteredArtifacts.length > 0 && activeSelectedKeys.length === filteredArtifacts.length;

  const toggleSelectKey = useCallback((key: string) => {
    setSelectedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }, []);

  const toggleSelectAllFiltered = useCallback(() => {
    setSelectedKeys((prev) => {
      const next = new Set(prev);
      if (allFilteredSelected) {
        for (const a of filteredArtifacts) next.delete(a.key);
      } else {
        for (const a of filteredArtifacts) next.add(a.key);
      }
      return next;
    });
  }, [allFilteredSelected, filteredArtifacts]);

  const handleRunBatchDelete = useCallback(async () => {
    if (!onBatchDelete || !activeSelectedKeys.length || batchBusy) return;
    setBatchBusy(true);
    try {
      await onBatchDelete(activeSelectedKeys);
      setSelectedKeys(new Set());
    } finally {
      setBatchBusy(false);
    }
  }, [activeSelectedKeys, batchBusy, onBatchDelete]);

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
          className="inline-flex h-7 items-center gap-1 rounded-md border border-indigo-200/85 bg-indigo-50/75 px-1.5 @min-[55rem]:px-2.5 text-xs font-medium text-indigo-700 transition hover:bg-indigo-100/80 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300 dark:hover:bg-indigo-500/25">
          <Download className="h-3.5 w-3.5" /> <span className="hidden @min-[55rem]:inline">{t('下载', 'Download')}</span>
        </a>
        <Btn variant="danger" size="icon" aria-label={t('删除', 'Delete')} title={t('删除', 'Delete')} onClick={() => onDelete(a.key)}><Trash2 className="h-3.5 w-3.5" /></Btn>
      </div>
    );
  }, [onCopy, onDelete, onPreview, t]);

  const columns = useMemo<ColumnDef<ArtifactInfo, unknown>[]>(() => [
    ...(onBatchDelete ? [{
      id: 'select',
      meta: { className: 'w-[42px]', align: 'center' as const },
      enableSorting: false,
      header: () => (
        <input
          type="checkbox"
          checked={allFilteredSelected}
          aria-label={t('全选当前筛选产物', 'Select all filtered artifacts')}
          onChange={toggleSelectAllFiltered}
          className={CLS.checkbox}
        />
      ),
      cell: ({ row: { original: a } }: { row: { original: ArtifactInfo } }) => (
        <input
          type="checkbox"
          checked={selectedKeys.has(a.key)}
          aria-label={t('选择产物 {name}', 'Select artifact {name}', { name: a.filename })}
          onChange={() => toggleSelectKey(a.key)}
          className={CLS.checkbox}
        />
      ),
    }] : []),
    {
      id: 'filename',
      header: t('文件名', 'File Name'),
      accessorFn: (row) => `${String(row.filename ?? '')} ${String(row.task ?? '')} ${String(row.key ?? '')}`,
      cell: ({ row: { original: a } }) => (
        <div title={a.key || a.filename} className="truncate font-semibold text-zinc-900 dark:text-zinc-100">{a.filename}</div>
      ),
    },
    {
      id: 'task',
      header: t('所属 Agent', 'Agent'),
      meta: { align: 'center' },
      accessorKey: 'task',
      cell: ({ row: { original: a } }) => (
        <button
          type="button"
          onClick={() => selectAgent(String(a.task ?? '').trim())}
          title={t('仅查看该 Agent 的产物', 'Filter artifacts by this agent')}
          className="max-w-full"
        >
          <Badge tone="indigo" title={a.task || '-'} className="inline-block max-w-24 @min-[44rem]:max-w-28 truncate align-middle @min-[55rem]:max-w-44 hover:brightness-95">
            {a.task || t('未分类', 'Uncategorized')}
          </Badge>
        </button>
      ),
    },
    {
      id: 'size',
      header: t('大小', 'Size'),
      meta: { align: 'center' },
      accessorKey: 'size',
      cell: ({ row }) => <span className="whitespace-nowrap font-mono text-xs tabular-nums">{formatBytes(row.original.size)}</span>,
    },
    {
      id: 'last_modified',
      header: t('更新时间', 'Updated'),
      meta: { align: 'center' },
      accessorKey: 'last_modified',
      cell: ({ row }) => <span className="whitespace-nowrap font-mono text-xs text-zinc-500 tabular-nums dark:text-zinc-400">{formatTime(row.original.last_modified, lang)}</span>,
    },
    {
      id: 'actions',
      header: t('操作', 'Actions'),
      enableSorting: false,
      cell: ({ row: { original: a } }) => renderActions(a),
    },
  ], [allFilteredSelected, lang, onBatchDelete, renderActions, selectAgent, selectedKeys, t, toggleSelectAllFiltered, toggleSelectKey]);

  return (
    <div className={embedded ? 'flex min-h-0 flex-1 flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]' : 'flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]'}>
      {!embedded && (
        <PageHeader
          title={t('运行产物', 'Run Artifacts')}
          badge={(
            <>
              <Badge mono>{bucket || 'ax-artifacts'}</Badge>
              <Badge mono>
                {t('{agents} 个 Agent · {files} 份文件 · {size}', '{agents} agents · {files} files · {size}', {
                  agents: visibleGroups.length,
                  files: filteredArtifacts.length,
                  size: formatBytes(totalSize),
                })}
              </Badge>
            </>
          )}
          actions={(
            <>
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
            </>
          )}
        />
      )}

      <div className="@container flex-1 overflow-y-auto px-5 py-6 sm:px-7">
        <div className="mx-auto w-full max-w-[1440px]">
        {embedded && (
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <Badge mono>{bucket || 'ax-artifacts'}</Badge>
              <span className="text-xs text-zinc-500 dark:text-zinc-400">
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
        {/* Compact scalable filter bar */}
        <div className="mb-5 flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <div ref={pickerRef} className="relative">
              <button
                type="button"
                aria-haspopup="listbox"
                aria-expanded={pickerOpen}
                onClick={() => setPickerOpen((v) => !v)}
                className="flex h-8 min-w-[220px] max-w-[300px] items-center justify-between gap-2 rounded-md border border-zinc-200/95 bg-white px-2.5 text-left text-xs transition hover:border-zinc-300 focus:border-indigo-500/70 focus:ring-2 focus:ring-indigo-500/15 dark:border-zinc-800 dark:bg-[#161923] dark:hover:border-zinc-700"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <Bot className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
                  {activeGroupObj ? (
                    <>
                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${activeGroupObj.task?.bridge?.online ? 'bg-emerald-500' : activeGroupObj.task ? 'bg-zinc-400' : 'bg-zinc-300 dark:bg-zinc-600'}`} />
                      <span className="truncate font-mono font-medium text-zinc-900 dark:text-zinc-100">{activeGroupObj.agent || t('未分类', 'Uncategorized')}</span>
                      <span className="shrink-0 rounded-sm bg-zinc-100 px-1.5 py-0.2 font-mono text-[11px] text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">{activeGroupObj.items.length}</span>
                    </>
                  ) : (
                    <>
                      <span className="truncate font-medium text-zinc-700 dark:text-zinc-200">{t('全部 Agent', 'All Agents')}</span>
                      <span className="shrink-0 rounded-sm bg-zinc-100 px-1.5 py-0.2 font-mono text-[11px] text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400">{allGroups.length}</span>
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
                      className="rounded p-0.5 text-zinc-500 hover:bg-zinc-100 hover:text-zinc-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                    >
                      <X className="h-3 w-3" />
                    </span>
                  )}
                  <ChevronsUpDown className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
                </span>
              </button>

              {pickerOpen && (
                <div className="apex-popover-in absolute top-full left-0 z-40 mt-1.5 w-80 overflow-hidden rounded-xl border border-zinc-200/95 bg-white shadow-xl dark:border-zinc-800 dark:bg-[#161923]">
                  <div className="border-b border-zinc-100 p-2 dark:border-zinc-800">
                    <div className="relative">
                      <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-zinc-500 dark:text-zinc-400" />
                      <input
                        ref={pickerInputRef}
                        value={pickerQuery}
                        onChange={(e) => setPickerQuery(e.target.value)}
                        placeholder={t('搜索 Agent 名称...', 'Search agents...')}
                        className="w-full rounded-md border border-zinc-200 bg-[#F7F8FB] py-1.5 pr-2.5 pl-8 text-xs text-zinc-900 placeholder:text-zinc-500 outline-none focus:border-indigo-500/70 focus:bg-white dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-100 dark:placeholder:text-zinc-400"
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
                        !activeAgent ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300' : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-200 dark:hover:bg-zinc-800'
                      }`}
                    >
                      <span className="font-medium">{t('全部 Agent', 'All Agents')}</span>
                      <span className="flex items-center gap-1.5 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                        <span>{t('{n} 份', '{n} files', { n: artifacts.length })}</span>
                        {!activeAgent && <Check className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />}
                      </span>
                    </button>

                    {pickerGroups.length === 0 ? (
                      <div className="py-6 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('未匹配到 Agent', 'No matching agents')}</div>
                    ) : pickerGroups.map((g) => {
                      const selected = activeAgent === g.agent;
                      const label = g.agent || t('未分类', 'Uncategorized');
                      const taskStatus = g.task ? getTaskStatusInfo(g.task, lang) : null;
                      return (
                        <button
                          key={g.agent || '__uncategorized__'}
                          type="button"
                          role="option"
                          aria-selected={selected}
                          onClick={() => selectAgent(g.agent)}
                          className={`mt-0.5 flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
                            selected ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300' : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-200 dark:hover:bg-zinc-800'
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2">
                            <span className={`h-2 w-2 shrink-0 rounded-full ${taskStatus?.tone === 'ok' ? 'bg-emerald-500' : taskStatus?.tone === 'warn' ? 'bg-amber-500' : g.task ? 'bg-zinc-400' : 'bg-zinc-300 dark:bg-zinc-600'}`} />
                            <div className="min-w-0">
                              <div className="truncate font-mono text-[11.5px] font-medium">{label}</div>
                              <div className="text-[11px] text-zinc-500 dark:text-zinc-400">
                                {taskStatus ? taskStatus.label : t('历史归档', 'Archived')} · {formatBytes(g.totalSize)}
                              </div>
                            </div>
                          </div>
                          <span className="flex shrink-0 items-center gap-1.5">
                            <span className="rounded-full bg-zinc-100 px-1.5 py-0.2 font-mono text-[11px] text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">{g.items.length}</span>
                            {selected && <Check className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />}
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

          <div className="flex flex-wrap items-center gap-2">
            {activeSelectedKeys.length > 0 && onBatchDelete && (
              <div className="apex-popover-in flex flex-wrap items-center gap-1.5 rounded-lg border border-indigo-200/85 bg-indigo-50/80 px-2.5 py-1 text-xs dark:border-indigo-500/30 dark:bg-indigo-500/15">
                <span className="font-semibold text-indigo-800 dark:text-indigo-200">
                  {t('已选 {n} 份', '{n} selected', { n: activeSelectedKeys.length })}
                </span>
                <Btn size="xs" variant="danger" disabled={batchBusy} onClick={() => void handleRunBatchDelete()}>
                  <Trash2 className="h-3 w-3" /> {t('批量删除', 'Delete')}
                </Btn>
                <Btn size="xs" variant="ghost" disabled={batchBusy} onClick={() => setSelectedKeys(new Set())}>
                  <X className="h-3 w-3" /> {t('取消', 'Clear')}
                </Btn>
              </div>
            )}
            {viewMode === 'grouped' && visibleGroups.length > 0 && (
              <Btn size="xs" variant="secondary" onClick={toggleAllGroups}>
                {allExpanded ? t('全部收起', 'Collapse All') : t('全部展开', 'Expand All')}
              </Btn>
            )}
          </div>
        </div>

        {viewMode === 'grouped' ? (
          visibleGroups.length === 0 ? (
            <EmptyState
              compact
              icon={<Box className="h-5 w-5" />}
              title={filter || activeAgent || scopeFilter !== 'all' ? t('未找到匹配的运行产物', 'No matching artifacts') : t('暂无运行产物', 'No artifacts yet')}
              desc={t('智能体运行输出的报告、脚本和文件将自动归档到这里。', 'Reports, scripts, and generated files from agent runs are archived here automatically.')}
            />
          ) : (
            <div className="divide-y divide-zinc-200/75 overflow-hidden rounded-xl border border-zinc-200/85 bg-white dark:divide-zinc-800/80 dark:border-zinc-800/90 dark:bg-[#151822]">
              {visibleGroups.map((g) => {
                const open = isGroupExpanded(g.agent);
                const st = g.task ? getTaskStatusInfo(g.task, lang) : null;
                const groupLabel = g.agent || t('未分类', 'Uncategorized');
                return (
                  <section key={g.agent || '__uncategorized__'} data-agent-group={g.agent} data-expanded={open ? 'true' : 'false'}>
                    <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 transition-colors hover:bg-zinc-50/90 dark:hover:bg-white/[0.02]">
                      <button
                        type="button"
                        aria-expanded={open}
                        onClick={() => toggleGroup(g.agent)}
                        className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                      >
                        {open ? <ChevronDown className="h-4 w-4 shrink-0 text-zinc-500 dark:text-zinc-400" /> : <ChevronRight className="h-4 w-4 shrink-0 text-zinc-500 dark:text-zinc-400" />}
                        <Bot className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
                        <span className="truncate font-mono text-[13px] font-medium text-zinc-900 dark:text-zinc-100">{groupLabel}</span>
                        {st ? (
                          <span className="inline-flex items-center gap-1.5 text-xs text-zinc-600 dark:text-zinc-400">
                            <span className={`h-1.5 w-1.5 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : st.tone === 'warn' ? 'bg-amber-500' : 'bg-zinc-400'}`} />
                            {st.label}
                          </span>
                        ) : g.agent ? (
                          <Badge tone="slate">{t('历史归档', 'Archived')}</Badge>
                        ) : null}
                        <Badge tone="slate">{t('{n} 个文件', '{n} files', { n: g.items.length })}</Badge>
                        <Badge mono>{formatBytes(g.totalSize)}</Badge>
                      </button>

                      <div className="flex shrink-0 items-center gap-2">
                        {g.latestModified && (
                          <span className="hidden font-mono text-[11px] text-zinc-500 dark:text-zinc-400 sm:inline">
                            {formatTime(g.latestModified, lang)}
                          </span>
                        )}
                        {g.task && onOpenAgent && (
                          <Btn variant="ghost" size="xs" onClick={() => onOpenAgent(g.agent)}>
                            {t('打开实例', 'Open Instance')} <ArrowRight className="h-3 w-3" />
                          </Btn>
                        )}
                      </div>
                    </div>

                    {open && (
                      <div className="overflow-x-auto border-t border-zinc-100 bg-[#F7F8FB]/50 pb-1 pl-6 dark:border-zinc-800/70 dark:bg-[#12151E]/40">
                        <table className="w-full border-collapse text-left text-[13px]">
                          <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                            {g.items.map((a) => {
                              const fname = String(a.filename ?? '');
                              const slashIdx = fname.lastIndexOf('/');
                              const dirPrefix = slashIdx >= 0 ? fname.slice(0, slashIdx + 1) : '';
                              const baseName = slashIdx >= 0 ? fname.slice(slashIdx + 1) : fname;
                              return (
                                <tr key={a.key} className="transition-colors hover:bg-white/80 dark:hover:bg-white/[0.025]">
                                  {onBatchDelete && (
                                    <td className="w-[36px] py-2.5 pl-2 align-middle">
                                      <input
                                        type="checkbox"
                                        checked={selectedKeys.has(a.key)}
                                        aria-label={t('选择产物 {name}', 'Select artifact {name}', { name: baseName })}
                                        onChange={() => toggleSelectKey(a.key)}
                                        className={CLS.checkbox}
                                      />
                                    </td>
                                  )}
                                  <td className="w-full max-w-0 min-w-48 px-3 py-2.5 align-middle">
                                    <div className="flex min-w-0 items-center gap-2.5">
                                      <FileText className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
                                      <div title={a.key || fname} className="min-w-0 flex-1 truncate text-xs">
                                        {dirPrefix && <span className="font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400">{dirPrefix}</span>}
                                        <span className="font-medium text-zinc-900 dark:text-zinc-100">{baseName}</span>
                                      </div>
                                    </div>
                                  </td>
                                  <td className="whitespace-nowrap px-3.5 py-2.5 align-middle font-mono text-xs text-zinc-600 tabular-nums dark:text-zinc-300">
                                    {formatBytes(a.size)}
                                  </td>
                                  <td className="whitespace-nowrap px-3.5 py-2.5 align-middle font-mono text-xs text-zinc-500 tabular-nums dark:text-zinc-400">
                                    {formatTime(a.last_modified, lang)}
                                  </td>
                                  <td className="whitespace-nowrap px-3 py-2.5 align-middle">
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
          <div className={onBatchDelete
            ? '[&_tbody_td:nth-child(2)]:w-full [&_tbody_td:nth-child(2)]:max-w-0 [&_tbody_td:nth-child(2)]:min-w-44 @max-[44rem]:[&_td]:px-2 @max-[44rem]:[&_th]:px-2 @max-[44rem]:[&_tbody_td:nth-child(2)]:min-w-36'
            : '[&_tbody_td:first-child]:w-full [&_tbody_td:first-child]:max-w-0 [&_tbody_td:first-child]:min-w-44 @max-[44rem]:[&_td]:px-2 @max-[44rem]:[&_th]:px-2 @max-[44rem]:[&_tbody_td:first-child]:min-w-36'}>
            <DataTable
              data={filteredArtifacts}
              columns={columns}
              emptyNode={(
                <EmptyState
                  compact
                  icon={<Box className="h-5 w-5" />}
                  title={filter || activeAgent || scopeFilter !== 'all' ? t('未找到匹配的运行产物', 'No matching artifacts') : t('暂无运行产物', 'No artifacts yet')}
                  desc={t('智能体运行输出的报告、脚本和文件将自动归档到这里。', 'Reports, scripts, and generated files from agent runs are archived here automatically.')}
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
