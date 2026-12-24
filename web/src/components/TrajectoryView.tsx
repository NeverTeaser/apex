import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type WheelEvent } from 'react';
import {
  ChevronDown, ChevronRight, Clock, Coins, Copy, ExternalLink, GitBranch,
  Layers, Loader2, Package, Search, Wrench, X, ZoomIn, ZoomOut,
} from 'lucide-react';
import { APP_BASE } from '../lib/api';
import { formatBytes, formatCost, formatDuration, formatTime, formatTokens } from '../lib/format';
import { useI18n, type Lang } from '../lib/i18n';
import {
  buildTrajectoryItems, computeSwimlaneLayout, computeTrajectoryStats, formatPrettyPayload,
  type TrajectoryItem, type TrajectoryKind, type TrajectoryLane, type TrajectoryStats,
} from '../lib/trajectory';
import type { TraceRunNode } from '../types/api';

const ZOOM_STEPS = [0.5, 0.75, 1, 1.5, 2, 3, 5, 8] as const;

interface PillStyle {
  zh: string;
  en: string;
  pill: string;
  dot: string;
  bar: string;
}

const KIND_STYLE: Record<TrajectoryKind, PillStyle> = {
  input: {
    zh: '输入',
    en: 'Input',
    pill: 'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-200/70 dark:bg-emerald-500/15 dark:text-emerald-300 dark:ring-emerald-500/30',
    dot: 'bg-emerald-500',
    bar: 'bg-emerald-500/80 hover:bg-emerald-500 dark:bg-emerald-400/80',
  },
  assistant: {
    zh: '助手',
    en: 'Assistant',
    pill: 'bg-violet-50 text-violet-700 ring-1 ring-inset ring-violet-200/70 dark:bg-violet-500/15 dark:text-violet-300 dark:ring-violet-500/30',
    dot: 'bg-violet-400 dark:bg-violet-400',
    bar: 'bg-violet-400/85 hover:bg-violet-500 dark:bg-violet-400/80',
  },
  tool: {
    zh: '工具',
    en: 'Tool',
    pill: 'bg-amber-50 text-amber-700 ring-1 ring-inset ring-amber-200/70 dark:bg-amber-500/15 dark:text-amber-300 dark:ring-amber-500/30',
    dot: 'bg-amber-500',
    bar: 'bg-amber-500/85 hover:bg-amber-500 dark:bg-amber-400/85',
  },
  compaction: {
    zh: '已压缩',
    en: 'Compacted',
    pill: 'bg-slate-100 text-slate-600 ring-1 ring-inset ring-slate-200/80 dark:bg-zinc-800 dark:text-zinc-300 dark:ring-zinc-700',
    dot: 'bg-slate-400 dark:bg-zinc-500',
    bar: 'bg-slate-300 hover:bg-slate-400 dark:bg-zinc-600',
  },
  context: {
    zh: '上下文',
    en: 'Context',
    pill: 'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-200/70 dark:bg-emerald-500/15 dark:text-emerald-300 dark:ring-emerald-500/30',
    dot: 'bg-emerald-500',
    bar: 'bg-emerald-500/80 hover:bg-emerald-500 dark:bg-emerald-400/80',
  },
  subcall: {
    zh: '子调用',
    en: 'Sub-call',
    pill: 'bg-indigo-50 text-indigo-700 ring-1 ring-inset ring-indigo-200/70 dark:bg-indigo-500/15 dark:text-indigo-300 dark:ring-indigo-500/30',
    dot: 'bg-indigo-500',
    bar: 'bg-indigo-500/85 hover:bg-indigo-600 dark:bg-indigo-400/85',
  },
  artifact: {
    zh: '产物',
    en: 'Artifact',
    pill: 'bg-cyan-50 text-cyan-700 ring-1 ring-inset ring-cyan-200/70 dark:bg-cyan-500/15 dark:text-cyan-300 dark:ring-cyan-500/30',
    dot: 'bg-cyan-500',
    bar: 'bg-cyan-500/80 hover:bg-cyan-500 dark:bg-cyan-400/80',
  },
  sandbox: {
    zh: '环境',
    en: 'Env',
    pill: 'bg-sky-50 text-sky-700 ring-1 ring-inset ring-sky-200/70 dark:bg-sky-500/15 dark:text-sky-300 dark:ring-sky-500/30',
    dot: 'bg-sky-500',
    bar: 'bg-sky-500/80 hover:bg-sky-500 dark:bg-sky-400/80',
  },
  webhook: {
    zh: '回调',
    en: 'Webhook',
    pill: 'bg-teal-50 text-teal-700 ring-1 ring-inset ring-teal-200/70 dark:bg-teal-500/15 dark:text-teal-300 dark:ring-teal-500/30',
    dot: 'bg-teal-500',
    bar: 'bg-teal-500/80 hover:bg-teal-500 dark:bg-teal-400/80',
  },
  error: {
    zh: '异常',
    en: 'Error',
    pill: 'bg-red-50 text-red-700 ring-1 ring-inset ring-red-200/70 dark:bg-red-500/15 dark:text-red-300 dark:ring-red-500/30',
    dot: 'bg-red-500',
    bar: 'bg-red-500/85 hover:bg-red-600 dark:bg-red-400/85',
  },
};

const LANES: Array<{ id: TrajectoryLane; zh: string; en: string; activeCls: string }> = [
  { id: 'input', zh: '输入', en: 'Input', activeCls: 'font-semibold text-emerald-700 dark:text-emerald-300' },
  { id: 'model', zh: '模型', en: 'Model', activeCls: 'font-semibold text-violet-700 dark:text-violet-300' },
  { id: 'tool', zh: '工具', en: 'Tool', activeCls: 'font-semibold text-amber-700 dark:text-amber-300' },
];

function kindLabel(kind: TrajectoryKind, lang: Lang): string {
  const s = KIND_STYLE[kind] || KIND_STYLE.assistant;
  return lang === 'en' ? s.en : s.zh;
}

function blockColorClass(item: TrajectoryItem): string {
  if (item.status === 'error') return KIND_STYLE.error.bar;
  return (KIND_STYLE[item.kind] || KIND_STYLE.assistant).bar;
}

const TrajectoryRow = memo(function TrajectoryRow({
  item,
  depth = 0,
  showTurnBadge,
  expanded,
  highlighted,
  onToggle,
  onHover,
  onCopy,
  onOpenAgent,
  registerRef,
}: {
  item: TrajectoryItem;
  depth?: number;
  showTurnBadge: boolean;
  expanded: boolean;
  highlighted: boolean;
  onToggle: (id: string) => void;
  onHover?: (id: string | null) => void;
  onCopy?: (text: string) => void;
  onOpenAgent?: (taskName: string) => void;
  registerRef?: (id: string, el: HTMLDivElement | null) => void;
}) {
  const { lang, t } = useI18n();
  const [nestedOpen, setNestedOpen] = useState<Record<string, boolean>>({});
  const toggleNested = useCallback((id: string) => {
    setNestedOpen((prev) => ({ ...prev, [id]: !prev[id] }));
  }, []);

  const st = KIND_STYLE[item.kind] || KIND_STYLE.assistant;
  const isError = item.status === 'error';
  const isRunning = item.status === 'running';
  const totalTok = (item.inputTokens || 0) + (item.outputTokens || 0);
  const prettyInput = useMemo(() => (expanded ? formatPrettyPayload(item.input) : ''), [expanded, item.input]);
  const prettyOutput = useMemo(() => (expanded ? formatPrettyPayload(item.output) : ''), [expanded, item.output]);

  return (
    <div
      ref={registerRef ? (el) => registerRef(item.id, el) : undefined}
      onMouseEnter={onHover ? () => onHover(item.id) : undefined}
      onMouseLeave={onHover ? () => onHover(null) : undefined}
      className={`group relative transition-colors ${highlighted ? 'rounded-md bg-blue-50/75 ring-1 ring-blue-300/80 dark:bg-blue-500/10 dark:ring-blue-500/40' : ''}`}
    >
      <button
        type="button"
        onClick={() => onToggle(item.id)}
        aria-expanded={expanded}
        className="flex w-full items-center gap-2.5 rounded-md py-1.5 pr-2 pl-0 text-left transition hover:bg-slate-50/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 dark:hover:bg-zinc-900/70"
      >
        {/* Timeline dot */}
        <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
          <span
            className={`h-1.5 w-1.5 rounded-full transition-transform ${
              isError ? 'bg-red-500' : st.dot
            } ${isRunning ? 'animate-pulse scale-125' : ''} ${
              expanded || highlighted ? 'scale-125 ring-2 ring-white dark:ring-zinc-950' : 'opacity-75 group-hover:opacity-100'
            }`}
          />
        </span>

        {/* Kind pill */}
        <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${st.pill}`}>
          {kindLabel(item.kind, lang)}
        </span>

        {/* Single-line preview */}
        <span className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-[12.5px] leading-5">
          {showTurnBadge && item.kind === 'input' && item.turnIndex ? (
            <span className="shrink-0 font-mono text-[10.5px] text-slate-400 dark:text-zinc-500">#{item.turnIndex}</span>
          ) : null}

          {(item.kind === 'tool' || item.kind === 'subcall' || item.kind === 'webhook') ? (
            <>
              <span className="shrink-0 font-mono text-[12.5px] font-semibold text-slate-800 dark:text-zinc-100">
                {item.name}
              </span>
              {item.inputPreview && (
                <span className="min-w-0 max-w-[46%] truncate font-mono text-[12px] text-slate-500 dark:text-zinc-400">
                  {item.inputPreview}
                </span>
              )}
              {item.outputPreview && (
                <>
                  <span className="shrink-0 text-slate-300 dark:text-zinc-600">→</span>
                  <span className={`min-w-0 flex-1 truncate font-mono text-[12px] ${isError ? 'text-red-600 dark:text-red-400' : 'text-slate-500 dark:text-zinc-400'}`}>
                    {item.outputPreview}
                  </span>
                </>
              )}
              {!item.inputPreview && !item.outputPreview && item.preview && item.preview !== item.name && (
                <span className="min-w-0 flex-1 truncate text-slate-500 dark:text-zinc-400">{item.preview}</span>
              )}
            </>
          ) : item.kind === 'artifact' ? (
            <>
              <span className="shrink-0 font-mono font-medium text-slate-800 dark:text-zinc-100">{item.name}</span>
              {item.sizeBytes ? (
                <span className="shrink-0 font-mono text-[11px] text-slate-400 dark:text-zinc-500">{formatBytes(item.sizeBytes)}</span>
              ) : null}
            </>
          ) : (
            <span className={`min-w-0 flex-1 truncate ${
              item.kind === 'error'
                ? 'text-red-600 dark:text-red-400'
                : item.kind === 'input'
                  ? 'font-medium text-slate-800 dark:text-zinc-100'
                  : 'text-slate-700 dark:text-zinc-300'
            }`}>
              {item.preview}
            </span>
          )}
        </span>

        {/* Subtle right metadata */}
        <span className="flex shrink-0 items-center gap-2 font-mono text-[11px] tabular-nums text-slate-400 dark:text-zinc-500">
          {item.kind === 'subcall' && (item.children?.length ?? 0) > 0 && (
            <span className="rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-300">
              {t('{n} 步', '{n} steps', { n: item.children?.length ?? 0 })}
            </span>
          )}
          {item.exitCode !== undefined && item.exitCode !== 0 && (
            <span className="rounded bg-red-50 px-1.5 py-0.5 text-[10px] text-red-600 dark:bg-red-500/15 dark:text-red-300">
              exit {item.exitCode}
            </span>
          )}
          {isRunning && <Loader2 className="h-3 w-3 animate-spin text-blue-500" />}
          {totalTok > 0 && <span className="hidden sm:inline">{formatTokens(totalTok)} tok</span>}
          {item.durationMs > 0 && <span>{formatDuration(item.durationMs)}</span>}
          <span className="text-slate-300 transition-opacity group-hover:text-slate-500 dark:text-zinc-600 dark:group-hover:text-zinc-400">
            {expanded ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5 opacity-0 group-hover:opacity-100" />}
          </span>
        </span>
      </button>

      {expanded && (
        <div className="mb-2 ml-7 mr-2 space-y-2.5 rounded-lg border border-slate-200/80 bg-slate-50/75 p-3 text-xs dark:border-zinc-800 dark:bg-zinc-900/70">
          {/* Meta strip */}
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-500 dark:text-zinc-400">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono">
              {item.timestamp && <span>{formatTime(item.timestamp, lang)}</span>}
              {item.model && <span className="text-slate-700 dark:text-zinc-300">{item.model}</span>}
              {item.step ? <span>step #{item.step}</span> : null}
              {item.durationMs > 0 && <span>{formatDuration(item.durationMs)}</span>}
              {totalTok > 0 && (
                <span>
                  {t('入 {inTok} / 出 {outTok}', 'In {inTok} / Out {outTok}', {
                    inTok: formatTokens(item.inputTokens),
                    outTok: formatTokens(item.outputTokens),
                  })}
                </span>
              )}
              {item.exitCode !== undefined && (
                <span className={item.exitCode === 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'}>
                  exit {item.exitCode}
                </span>
              )}
              {item.run && (
                <>
                  <button
                    type="button"
                    onClick={() => onCopy?.(item.run?.id || '')}
                    className="inline-flex items-center gap-1 hover:text-blue-600 dark:hover:text-blue-400"
                    title={t('复制 Run ID', 'Copy Run ID')}
                  >
                    <span>{item.run.id}</span>
                    <Copy className="h-3 w-3" />
                  </button>
                  {item.run.duration_ms ? <span>{t('轮次耗时', 'Turn')} {formatDuration(item.run.duration_ms)}</span> : null}
                  {(item.run.estimated_cost ?? 0) > 0 && (
                    <span className="text-amber-700 dark:text-amber-300">
                      {formatCost(item.run.estimated_cost, item.run.cost_currency)}
                    </span>
                  )}
                </>
              )}
            </div>
            {item.kind === 'subcall' && item.name && onOpenAgent && (
              <button
                type="button"
                onClick={() => onOpenAgent(item.name || '')}
                className="inline-flex items-center gap-1 text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400"
              >
                <span>{t('查看智能体', 'Open Agent')}</span>
                <ExternalLink className="h-3 w-3" />
              </button>
            )}
            {item.kind === 'artifact' && item.downloadPath && (
              <a
                href={`${APP_BASE}${item.downloadPath}`}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 rounded-md border border-cyan-200 bg-cyan-50 px-2 py-0.5 text-[11px] font-medium text-cyan-700 hover:bg-cyan-100 dark:border-cyan-500/30 dark:bg-cyan-500/15 dark:text-cyan-300"
              >
                <Package className="h-3 w-3" /> {t('下载文件', 'Download')}
              </a>
            )}
          </div>

          {prettyInput && (
            <div>
              <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                <span>{item.kind === 'input' ? t('输入内容', 'Prompt') : t('输入参数', 'Input')}</span>
                {onCopy && (
                  <button
                    type="button"
                    onClick={() => onCopy(item.input || '')}
                    className="inline-flex items-center gap-1 text-[10.5px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200"
                  >
                    <Copy className="h-3 w-3" /> {t('复制', 'Copy')}
                  </button>
                )}
              </div>
              <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-md bg-white p-2.5 font-mono text-[11.5px] leading-relaxed text-slate-800 ring-1 ring-slate-200/80 dark:bg-zinc-950 dark:text-zinc-200 dark:ring-zinc-800">
                {prettyInput}
              </pre>
            </div>
          )}

          {prettyOutput && (
            <div>
              <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                <span>
                  {item.subKind === 'thinking'
                    ? t('推理过程', 'Reasoning')
                    : item.subKind === 'response'
                      ? t('回复内容', 'Response')
                      : item.kind === 'compaction' || item.kind === 'context'
                        ? t('压缩摘要', 'Compaction Summary')
                        : item.kind === 'error'
                          ? t('异常信息', 'Error')
                          : t('输出结果', 'Output')}
                </span>
                {onCopy && (
                  <button
                    type="button"
                    onClick={() => onCopy(item.output || '')}
                    className="inline-flex items-center gap-1 text-[10.5px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200"
                  >
                    <Copy className="h-3 w-3" /> {t('复制', 'Copy')}
                  </button>
                )}
              </div>
              <pre className={`max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md bg-white p-2.5 font-mono text-[11.5px] leading-relaxed ring-1 dark:bg-zinc-950 ${
                item.kind === 'error'
                  ? 'text-red-700 ring-red-200/80 dark:text-red-300 dark:ring-red-500/30'
                  : 'text-slate-800 ring-slate-200/80 dark:text-zinc-200 dark:ring-zinc-800'
              }`}>
                {prettyOutput}
              </pre>
            </div>
          )}

          {/* Nested sub-agent trajectory */}
          {item.kind === 'subcall' && item.children && item.children.length > 0 && depth < 3 && (
            <div className="border-t border-slate-200/80 pt-2.5 dark:border-zinc-800">
              <div className="mb-1.5 text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                {t('子调用内部轨迹 · {n} 步', 'Nested Trajectory · {n} steps', { n: item.children.length })}
              </div>
              <div className="relative pl-1">
                <div aria-hidden="true" className="pointer-events-none absolute top-2 bottom-2 left-[11px] w-px bg-slate-200 dark:bg-zinc-800" />
                {item.children.map((child) => (
                  <TrajectoryRow
                    key={child.id}
                    item={child}
                    depth={depth + 1}
                    showTurnBadge={false}
                    expanded={Boolean(nestedOpen[child.id])}
                    highlighted={false}
                    onToggle={toggleNested}
                    onCopy={onCopy}
                    onOpenAgent={onOpenAgent}
                  />
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
});

export interface TrajectoryViewProps {
  runs: TraceRunNode[];
  statsOverride?: Partial<TrajectoryStats>;
  compactionSummary?: string;
  compactedBefore?: string;
  isLive?: boolean;
  focusRunID?: string | null;
  headerActions?: ReactNode;
  onCopy?: (text: string) => void;
  onOpenAgent?: (taskName: string) => void;
  className?: string;
}

export function TrajectoryView({
  runs,
  statsOverride,
  compactionSummary,
  compactedBefore,
  isLive = false,
  focusRunID,
  headerActions,
  onCopy,
  onOpenAgent,
  className = '',
}: TrajectoryViewProps) {
  const { lang, t } = useI18n();
  const [query, setQuery] = useState('');
  const [laneFilter, setLaneFilter] = useState<TrajectoryLane | null>(null);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [highlightedId, setHighlightedId] = useState<string | null>(null);
  const [zoom, setZoom] = useState<number>(1);
  const [viewportWidth, setViewportWidth] = useState<number>(720);

  const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const swimlaneScrollRef = useRef<HTMLDivElement>(null);
  const highlightTimerRef = useRef<number | undefined>(undefined);

  const items = useMemo(
    () => buildTrajectoryItems({ runs, compactionSummary, compactedBefore, lang }),
    [runs, compactionSummary, compactedBefore, lang],
  );

  const hasItems = items.length > 0;
  const firstRunID = runs[0]?.run?.id ?? '';

  useEffect(() => {
    setZoom(1);
  }, [firstRunID]);

  useEffect(() => {
    if (!hasItems) return;
    const el = swimlaneScrollRef.current;
    if (!el) return;
    const syncWidth = () => {
      const next = Math.floor(el.clientWidth);
      if (next > 0) setViewportWidth((prev) => (Math.abs(prev - next) >= 4 ? next : prev));
    };
    syncWidth();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(syncWidth);
    ro.observe(el);
    return () => ro.disconnect();
  }, [hasItems]);

  const stats = useMemo(
    () => computeTrajectoryStats(runs, statsOverride),
    [runs, statsOverride],
  );

  const normalizedQuery = query.trim().toLowerCase();

  const matchingIds = useMemo(() => {
    const set = new Set<string>();
    for (const it of items) {
      if (laneFilter && it.lane !== laneFilter) continue;
      if (normalizedQuery && !it.searchText.includes(normalizedQuery)) continue;
      set.add(it.id);
    }
    return set;
  }, [items, laneFilter, normalizedQuery]);

  const visibleItems = useMemo(
    () => (laneFilter || normalizedQuery ? items.filter((it) => matchingIds.has(it.id)) : items),
    [items, laneFilter, normalizedQuery, matchingIds],
  );

  const itemById = useMemo(() => {
    const map = new Map<string, TrajectoryItem>();
    for (const it of items) map.set(it.id, it);
    return map;
  }, [items]);

  const hoveredItem = hoveredId ? itemById.get(hoveredId) ?? null : null;
  const showTurnBadge = stats.turns > 1;

  const swimlane = useMemo(
    () => computeSwimlaneLayout(items, viewportWidth, zoom),
    [items, viewportWidth, zoom],
  );

  const applyZoom = useCallback((nextZoom: number, anchorRatio = 0.5) => {
    const clamped = Math.max(ZOOM_STEPS[0], Math.min(ZOOM_STEPS[ZOOM_STEPS.length - 1], nextZoom));
    const el = swimlaneScrollRef.current;
    const prevScrollLeft = el?.scrollLeft ?? 0;
    const prevScrollWidth = el?.scrollWidth ?? 1;
    const prevClientWidth = el?.clientWidth ?? 0;
    const anchorFrac = prevScrollWidth > 0 ? (prevScrollLeft + prevClientWidth * anchorRatio) / prevScrollWidth : 0;
    setZoom(clamped);
    if (el) {
      window.requestAnimationFrame(() => {
        const nextW = el.scrollWidth;
        el.scrollLeft = Math.max(0, anchorFrac * nextW - el.clientWidth * anchorRatio);
      });
    }
  }, []);

  const stepZoom = useCallback((dir: 1 | -1) => {
    const idx = ZOOM_STEPS.findIndex((z) => z >= zoom - 0.01);
    const cur = idx >= 0 ? idx : ZOOM_STEPS.length - 1;
    const nextIdx = Math.max(0, Math.min(ZOOM_STEPS.length - 1, cur + dir));
    applyZoom(ZOOM_STEPS[nextIdx]);
  }, [zoom, applyZoom]);

  const handleSwimlaneWheel = useCallback((e: WheelEvent<HTMLDivElement>) => {
    if (!e.ctrlKey && !e.metaKey) return;
    e.preventDefault();
    const el = swimlaneScrollRef.current;
    const rect = el?.getBoundingClientRect();
    const anchorRatio = rect && rect.width > 0 ? Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)) : 0.5;
    const factor = e.deltaY < 0 ? 1.25 : 0.8;
    applyZoom(Math.round(zoom * factor * 100) / 100, anchorRatio);
  }, [zoom, applyZoom]);

  const registerRef = useCallback((id: string, el: HTMLDivElement | null) => {
    if (el) rowRefs.current.set(id, el);
    else rowRefs.current.delete(id);
  }, []);

  const toggleRow = useCallback((id: string) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  }, []);

  const jumpToItem = useCallback((id: string, autoExpand = true) => {
    const target = itemById.get(id);
    if (!target) return;
    if (laneFilter && target.lane !== laneFilter) setLaneFilter(null);
    if (normalizedQuery && !target.searchText.includes(normalizedQuery)) setQuery('');
    if (autoExpand) {
      setExpandedIds((prev) => ({ ...prev, [id]: true }));
    }
    setHighlightedId(id);
    window.clearTimeout(highlightTimerRef.current);
    highlightTimerRef.current = window.setTimeout(() => setHighlightedId(null), 2200);
    window.requestAnimationFrame(() => {
      rowRefs.current.get(id)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    });
  }, [itemById, laneFilter, normalizedQuery]);

  useEffect(() => () => window.clearTimeout(highlightTimerRef.current), []);

  useEffect(() => {
    if (!focusRunID || !items.length) return;
    const match = items.find((it) => it.runId === focusRunID && it.kind === 'input')
      || items.find((it) => it.runId === focusRunID);
    if (!match) return;
    if (match.kind === 'subcall') {
      setExpandedIds((prev) => (prev[match.id] ? prev : { ...prev, [match.id]: true }));
    }
    setHighlightedId(match.id);
    window.clearTimeout(highlightTimerRef.current);
    highlightTimerRef.current = window.setTimeout(() => setHighlightedId(null), 2200);
    window.requestAnimationFrame(() => {
      rowRefs.current.get(match.id)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    });
  }, [focusRunID, items]);

  const toggleLane = useCallback((lane: TrajectoryLane) => {
    setLaneFilter((prev) => (prev === lane ? null : lane));
  }, []);

  const isFiltered = Boolean(laneFilter || normalizedQuery);

  return (
    <div className={`flex min-h-0 flex-1 flex-col overflow-hidden bg-white dark:bg-zinc-950 ${className}`}>
      {/* Top stats + search bar */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-slate-200/80 px-5 py-2.5 dark:border-zinc-800">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-600 tabular-nums dark:text-zinc-300">
          <span className="inline-flex items-center gap-1.5" title={t('累计耗时', 'Total Duration')}>
            <Clock className="h-3.5 w-3.5 text-slate-400 dark:text-zinc-500" />
            <span className="text-slate-500 dark:text-zinc-400">{t('时长', 'Duration')}</span>
            <span className="font-mono font-medium text-slate-800 dark:text-zinc-100">{formatDuration(stats.totalDurationMs)}</span>
          </span>
          <span className="inline-flex items-center gap-1.5" title={t('对话轮次', 'Turns')}>
            <Layers className="h-3.5 w-3.5 text-slate-400 dark:text-zinc-500" />
            <span className="text-slate-500 dark:text-zinc-400">{t('轮次', 'Turns')}</span>
            <span className="font-mono font-medium text-slate-800 dark:text-zinc-100">{stats.turns}</span>
          </span>
          <span className="inline-flex items-center gap-1.5" title={t('工具调用次数', 'Tool Calls')}>
            <Wrench className="h-3.5 w-3.5 text-slate-400 dark:text-zinc-500" />
            <span className="text-slate-500 dark:text-zinc-400">{t('调用', 'Calls')}</span>
            <span className="font-mono font-medium text-slate-800 dark:text-zinc-100">{stats.calls}</span>
          </span>
          <span className="inline-flex items-center gap-1.5" title={t('子智能体调用次数', 'Sub-agent Calls')}>
            <GitBranch className="h-3.5 w-3.5 text-slate-400 dark:text-zinc-500" />
            <span className="text-slate-500 dark:text-zinc-400">{t('子调用', 'Sub-calls')}</span>
            <span className="font-mono font-medium text-slate-800 dark:text-zinc-100">{stats.subCalls}</span>
          </span>
          {stats.totalTokens > 0 && (
            <span className="hidden items-center gap-1 font-mono text-[11px] text-slate-500 md:inline-flex dark:text-zinc-400">
              {formatTokens(stats.totalTokens)} tok
            </span>
          )}
          {stats.estimatedCost > 0 && (
            <span className="hidden items-center gap-1 font-mono text-[11px] font-medium text-amber-700 md:inline-flex dark:text-amber-300">
              <Coins className="h-3 w-3 text-amber-500" />
              {formatCost(stats.estimatedCost, stats.costCurrency)}
            </span>
          )}
          {isLive && (
            <span className="inline-flex items-center gap-1 rounded-full bg-blue-50 px-2 py-0.5 text-[11px] font-medium text-blue-600 dark:bg-blue-500/15 dark:text-blue-400">
              <Loader2 className="h-2.5 w-2.5 animate-spin" />
              {t('实时', 'Live')}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400 dark:text-zinc-500" />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t('搜索', 'Search')}
              aria-label={t('搜索轨迹步骤', 'Search trajectory')}
              className="h-7 w-44 rounded-lg border border-slate-200/90 bg-slate-50/70 pr-7 pl-8 text-xs text-slate-800 placeholder-slate-400 transition focus:border-blue-400 focus:bg-white focus:outline-none focus:ring-2 focus:ring-blue-500/20 sm:w-56 dark:border-zinc-800 dark:bg-zinc-900/70 dark:text-zinc-100 dark:placeholder-zinc-500 dark:focus:border-blue-500 dark:focus:bg-zinc-900"
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                aria-label={t('清除搜索', 'Clear search')}
                className="absolute top-1/2 right-2 -translate-y-1/2 rounded p-0.5 text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200"
              >
                <X className="h-3 w-3" />
              </button>
            )}
          </div>
          {headerActions}
        </div>
      </div>

      {/* 3-lane Duration-Proportional Swimlane Timeline */}
      {items.length > 0 && (
        <div className="relative shrink-0 border-b border-slate-200/80 bg-slate-50/40 px-5 pt-2 pb-1.5 dark:border-zinc-800 dark:bg-zinc-950/80">
          <div className="flex items-start gap-2.5">
            {/* Left lane labels */}
            <div className="flex w-9 shrink-0 flex-col gap-[3px] pt-[1px]">
              {LANES.map((lane) => {
                const active = laneFilter === lane.id;
                return (
                  <button
                    key={lane.id}
                    type="button"
                    onClick={() => toggleLane(lane.id)}
                    aria-pressed={active}
                    title={active ? t('点击显示全部泳道', 'Click to show all lanes') : t('点击筛选该泳道', 'Click to filter this lane')}
                    className={`h-[10px] text-right text-[10.5px] leading-[10px] transition ${
                      active
                        ? lane.activeCls
                        : laneFilter
                          ? 'text-slate-300 hover:text-slate-600 dark:text-zinc-600 dark:hover:text-zinc-300'
                          : 'text-slate-400 hover:text-slate-700 dark:text-zinc-500 dark:hover:text-zinc-200'
                    }`}
                  >
                    {lang === 'en' ? lane.en : lane.zh}
                  </button>
                );
              })}
            </div>

            {/* Duration-scaled chronological blocks + micro ruler */}
            <div
              ref={swimlaneScrollRef}
              onWheel={handleSwimlaneWheel}
              className="min-w-0 flex-1 overflow-x-auto pb-0.5"
            >
              <div style={{ width: `${Math.max(swimlane.totalWidth, 1)}px` }}>
                <div className="flex items-stretch" style={{ gap: `${swimlane.gapPx}px` }}>
                  {items.map((item, idx) => {
                    const widthPx = swimlane.widths[idx] ?? 8;
                    const matched = !isFiltered || matchingIds.has(item.id);
                    const isFocused = hoveredId === item.id || highlightedId === item.id;
                    const blockCls = blockColorClass(item);
                    const pct = swimlane.totalTimedMs > 0 && item.durationMs > 0
                      ? Math.round((item.durationMs / swimlane.totalTimedMs) * 100)
                      : 0;
                    const tip = `${kindLabel(item.kind, lang)}${item.name ? ` · ${item.name}` : ''}${item.durationMs > 0 ? ` · ${formatDuration(item.durationMs)}` : ''}${pct > 0 ? ` · ${pct}%` : ''}`;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => jumpToItem(item.id, true)}
                        onMouseEnter={() => setHoveredId(item.id)}
                        onMouseLeave={() => setHoveredId(null)}
                        title={tip}
                        aria-label={tip}
                        style={{ width: `${widthPx}px` }}
                        className={`flex shrink-0 flex-col gap-[3px] rounded-[2px] py-[1px] transition-opacity focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-blue-500 ${
                          matched ? 'opacity-100' : 'opacity-20 hover:opacity-60'
                        }`}
                      >
                        {LANES.map((lane) => (
                          <span key={lane.id} className="block h-[9px] w-full">
                            {item.lane === lane.id && (
                              <span
                                className={`block h-full w-full rounded-[2px] transition-colors ${blockCls} ${
                                  item.status === 'running' ? 'animate-pulse' : ''
                                } ${isFocused ? 'ring-1.5 ring-slate-900/50 dark:ring-white/70' : ''}`}
                              />
                            )}
                          </span>
                        ))}
                      </button>
                    );
                  })}
                </div>

                {/* Duration scale ruler */}
                {swimlane.ticks.length > 0 && (
                  <div className="relative mt-1 h-3.5 border-t border-slate-200/80 font-mono text-[9.5px] leading-3 text-slate-400 select-none dark:border-zinc-800 dark:text-zinc-500">
                    {swimlane.ticks.map((tk, i) => (
                      <span
                        key={`${tk.leftPx}-${i}`}
                        style={{ left: `${tk.leftPx}px` }}
                        className={`absolute top-0.5 whitespace-nowrap ${
                          tk.align === 'right'
                            ? '-translate-x-full'
                            : tk.align === 'center'
                              ? '-translate-x-1/2'
                              : ''
                        }`}
                      >
                        {tk.label}
                      </span>
                    ))}
                  </div>
                )}
              </div>
            </div>

            {/* Compact zoom controls */}
            <div className="flex shrink-0 items-center gap-0.5 rounded-md border border-slate-200/90 bg-white/90 p-0.5 text-[10.5px] text-slate-500 dark:border-zinc-800 dark:bg-zinc-900/80 dark:text-zinc-400">
              <button
                type="button"
                disabled={zoom <= ZOOM_STEPS[0]}
                onClick={() => stepZoom(-1)}
                title={t('缩小时间轴', 'Zoom out timeline')}
                aria-label={t('缩小时间轴', 'Zoom out timeline')}
                className="rounded p-1 transition hover:bg-slate-100 hover:text-slate-800 disabled:opacity-35 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
              >
                <ZoomOut className="h-3 w-3" />
              </button>
              <button
                type="button"
                onClick={() => applyZoom(1)}
                title={t('重置为适应宽度', 'Reset to fit width')}
                className={`min-w-[36px] rounded px-1 py-0.5 text-center font-mono tabular-nums transition hover:bg-slate-100 hover:text-slate-800 dark:hover:bg-zinc-800 dark:hover:text-zinc-100 ${
                  zoom !== 1 ? 'font-semibold text-blue-600 dark:text-blue-400' : ''
                }`}
              >
                {Math.round(zoom * 100)}%
              </button>
              <button
                type="button"
                disabled={zoom >= ZOOM_STEPS[ZOOM_STEPS.length - 1]}
                onClick={() => stepZoom(1)}
                title={t('放大时间轴', 'Zoom in timeline')}
                aria-label={t('放大时间轴', 'Zoom in timeline')}
                className="rounded p-1 transition hover:bg-slate-100 hover:text-slate-800 disabled:opacity-35 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
              >
                <ZoomIn className="h-3 w-3" />
              </button>
            </div>
          </div>

          {/* Non-shifting hover readout pill */}
          {hoveredItem && (
            <div className="pointer-events-none absolute top-1.5 right-32 z-20 hidden max-w-[360px] items-center gap-1.5 rounded-md border border-slate-200/90 bg-white/95 px-2 py-0.5 text-[11px] shadow-xs backdrop-blur-xs sm:inline-flex dark:border-zinc-700 dark:bg-zinc-900/95">
              <span className={`rounded px-1 py-0.2 text-[10px] font-medium ${(KIND_STYLE[hoveredItem.kind] || KIND_STYLE.assistant).pill}`}>
                {kindLabel(hoveredItem.kind, lang)}
              </span>
              <span className="truncate font-mono text-slate-700 dark:text-zinc-200">
                {hoveredItem.name || hoveredItem.preview}
              </span>
              {hoveredItem.durationMs > 0 && (
                <span className="shrink-0 font-mono text-slate-500 dark:text-zinc-400">
                  {formatDuration(hoveredItem.durationMs)}
                  {swimlane.totalTimedMs > 0 ? ` · ${Math.max(1, Math.round((hoveredItem.durationMs / swimlane.totalTimedMs) * 100))}%` : ''}
                </span>
              )}
            </div>
          )}
        </div>
      )}

      {/* Active filter indicator */}
      {isFiltered && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-slate-100 bg-slate-50/70 px-5 py-1.5 text-[11px] text-slate-500 dark:border-zinc-800/80 dark:bg-zinc-900/50 dark:text-zinc-400">
          <span>
            {t('已匹配 {matched} / {total} 步', 'Showing {matched} of {total} steps', {
              matched: visibleItems.length,
              total: items.length,
            })}
            {laneFilter ? ` · ${lang === 'en' ? LANES.find((l) => l.id === laneFilter)?.en : LANES.find((l) => l.id === laneFilter)?.zh}` : ''}
          </span>
          <button
            type="button"
            onClick={() => { setLaneFilter(null); setQuery(''); }}
            className="font-medium text-blue-600 hover:underline dark:text-blue-400"
          >
            {t('重置筛选', 'Reset filter')}
          </button>
        </div>
      )}

      {/* High-density single-line chronological stream */}
      <div className="min-h-0 flex-1 overflow-y-auto px-5 py-2.5">
        {!visibleItems.length ? (
          <div className="flex h-36 items-center justify-center text-xs text-slate-400 dark:text-zinc-500">
            {isFiltered
              ? t('没有匹配的轨迹步骤', 'No matching trajectory steps')
              : t('暂无轨迹事件', 'No trajectory events')}
          </div>
        ) : (
          <div className="relative">
            {/* Thin vertical timeline rail */}
            <div aria-hidden="true" className="pointer-events-none absolute top-3 bottom-3 left-[7.5px] w-px bg-slate-200/85 dark:bg-zinc-800" />
            <div className="space-y-0.5">
              {visibleItems.map((item) => (
                <TrajectoryRow
                  key={item.id}
                  item={item}
                  showTurnBadge={showTurnBadge}
                  expanded={Boolean(expandedIds[item.id])}
                  highlighted={highlightedId === item.id}
                  onToggle={toggleRow}
                  onHover={setHoveredId}
                  onCopy={onCopy}
                  onOpenAgent={onOpenAgent}
                  registerRef={registerRef}
                />
              ))}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
