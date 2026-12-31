import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type WheelEvent } from 'react';
import {
  ArrowDown, ChevronDown, ChevronRight, Clock, Coins, Copy, ExternalLink, GitBranch,
  Layers, Loader2, Package, Search, Wrench, X, ZoomIn, ZoomOut,
} from 'lucide-react';
import { MarkdownView } from './MarkdownView';
import { artifactDownloadURL } from '../lib/api';
import { formatBytes, formatCost, formatDuration, formatTime, formatTokens, toolDisplayName } from '../lib/format';
import { useI18n, type Lang } from '../lib/i18n';
import {
  buildTrajectoryItems, computeSwimlaneLayout, computeTrajectoryStats, formatPrettyPayload, singleLinePreview,
  type TrajectoryItem, type TrajectoryKind, type TrajectoryLane, type TrajectoryStats,
} from '../lib/trajectory';
import type { AgentRunRecord, ArtifactInfo, TraceRunNode, TranscriptStep, TurnMessage } from '../types/api';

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
    zh: '用户',
    en: 'User',
    pill: 'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-200/70 dark:bg-emerald-500/15 dark:text-emerald-300 dark:ring-emerald-500/30',
    dot: 'bg-emerald-500',
    bar: 'bg-emerald-500/80 hover:bg-emerald-500 dark:bg-emerald-400/80',
  },
  thinking: {
    zh: '思考',
    en: 'Thinking',
    pill: 'bg-violet-50 text-violet-700 ring-1 ring-inset ring-violet-200/70 dark:bg-violet-500/15 dark:text-violet-300 dark:ring-violet-500/30',
    dot: 'bg-violet-400 dark:bg-violet-400',
    bar: 'bg-violet-400/85 hover:bg-violet-500 dark:bg-violet-400/80',
  },
  assistant: {
    zh: 'Agent',
    en: 'Agent',
    pill: 'bg-indigo-50 text-indigo-700 ring-1 ring-inset ring-indigo-200/70 dark:bg-indigo-500/15 dark:text-indigo-300 dark:ring-indigo-500/30',
    dot: 'bg-indigo-500',
    bar: 'bg-indigo-500/85 hover:bg-indigo-600 dark:bg-indigo-400/85',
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
    pill: 'bg-zinc-100 text-zinc-600 ring-1 ring-inset ring-zinc-200/80 dark:bg-zinc-800 dark:text-zinc-300 dark:ring-zinc-700',
    dot: 'bg-zinc-400 dark:bg-zinc-500',
    bar: 'bg-zinc-300 hover:bg-zinc-400 dark:bg-zinc-600',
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
    pill: 'bg-blue-50 text-blue-700 ring-1 ring-inset ring-blue-200/70 dark:bg-blue-500/15 dark:text-blue-300 dark:ring-blue-500/30',
    dot: 'bg-blue-500',
    bar: 'bg-blue-500/85 hover:bg-blue-600 dark:bg-blue-400/85',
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
  { id: 'input', zh: '用户', en: 'User', activeCls: 'font-semibold text-emerald-700 dark:text-emerald-300' },
  { id: 'model', zh: 'Agent', en: 'Agent', activeCls: 'font-semibold text-indigo-700 dark:text-indigo-300' },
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
      className={`group relative transition-colors ${highlighted ? 'rounded-md bg-indigo-50/75 ring-1 ring-indigo-300/80 dark:bg-indigo-500/12 dark:ring-indigo-500/40' : ''}`}
    >
      <button
        type="button"
        onClick={() => onToggle(item.id)}
        aria-expanded={expanded}
        className="flex w-full items-center gap-2.5 rounded-md py-1.5 pr-2 pl-0 text-left transition hover:bg-zinc-50/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:hover:bg-zinc-900/70"
      >
        {/* Timeline dot */}
        <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
          <span
            className={`h-1.5 w-1.5 rounded-full transition-transform ${
              isError ? 'bg-red-500' : st.dot
            } ${isRunning ? 'animate-pulse scale-125' : ''} ${
              expanded || highlighted ? 'scale-125 ring-2 ring-white dark:ring-[#151822]' : 'opacity-75 group-hover:opacity-100'
            }`}
          />
        </span>

        {/* Kind pill */}
        <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${st.pill}`}>
          {kindLabel(item.kind, lang)}
        </span>

        {/* Single-line preview */}
        <span className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-[12.5px] leading-5">
          {(item.kind === 'tool' || item.kind === 'subcall' || item.kind === 'webhook') ? (
            <>
              <span
                className={`shrink-0 font-semibold text-zinc-900 dark:text-zinc-100 ${item.kind === 'tool' ? 'text-[12.5px]' : 'font-mono text-[12.5px]'}`}
                title={item.name}
              >
                {item.kind === 'tool' ? toolDisplayName(item.name, lang) : item.name}
              </span>
              {item.inputPreview && (
                <span className="min-w-0 max-w-[46%] truncate font-mono text-[12px] text-zinc-500 dark:text-zinc-400">
                  {item.inputPreview}
                </span>
              )}
              {item.outputPreview && (
                <>
                  <span className="shrink-0 text-zinc-300 dark:text-zinc-600">→</span>
                  <span className={`min-w-0 flex-1 truncate font-mono text-[12px] ${isError ? 'text-red-600 dark:text-red-400' : 'text-zinc-500 dark:text-zinc-400'}`}>
                    {item.outputPreview}
                  </span>
                </>
              )}
              {!item.inputPreview && !item.outputPreview && item.preview && item.preview !== item.name && (
                <span className="min-w-0 flex-1 truncate text-zinc-500 dark:text-zinc-400">{item.preview}</span>
              )}
            </>
          ) : item.kind === 'artifact' ? (
            <>
              <span className="shrink-0 font-mono font-medium text-zinc-900 dark:text-zinc-100">{item.name}</span>
              {item.sizeBytes ? (
                <span className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{formatBytes(item.sizeBytes)}</span>
              ) : null}
            </>
          ) : (
            <span className={`min-w-0 flex-1 truncate ${
              item.kind === 'error'
                ? 'text-red-600 dark:text-red-400'
                : item.kind === 'input'
                  ? 'font-medium text-zinc-900 dark:text-zinc-100'
                  : item.kind === 'thinking'
                    ? 'text-zinc-500 dark:text-zinc-400'
                    : 'text-zinc-700 dark:text-zinc-300'
            }`}>
              {item.preview}
            </span>
          )}
        </span>

        {/* Subtle right metadata */}
        <span className="flex shrink-0 items-center gap-2 font-mono text-[11px] tabular-nums text-zinc-500 dark:text-zinc-400">
          {item.kind === 'subcall' && (item.children?.length ?? 0) > 0 && (
            <span className="rounded bg-indigo-50 px-1.5 py-0.5 text-[11px] text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-300">
              {t('{n} 步', '{n} steps', { n: item.children?.length ?? 0 })}
            </span>
          )}
          {item.exitCode !== undefined && item.exitCode !== 0 && (
            <span className="rounded bg-red-50 px-1.5 py-0.5 text-[11px] text-red-600 dark:bg-red-500/15 dark:text-red-300">
              exit {item.exitCode}
            </span>
          )}
          {isRunning && <Loader2 className="h-3 w-3 animate-spin text-indigo-500" />}
          {totalTok > 0 && <span className="hidden sm:inline">{formatTokens(totalTok)} tok</span>}
          {item.durationMs > 0 && <span>{formatDuration(item.durationMs)}</span>}
          <span className="text-zinc-400 transition-opacity group-hover:text-zinc-600 dark:text-zinc-600 dark:group-hover:text-zinc-400">
            {expanded ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5 opacity-0 group-hover:opacity-100" />}
          </span>
        </span>
      </button>

      {expanded && (
        <div className="mb-2 ml-7 mr-2 space-y-2.5 rounded-lg border border-zinc-200/80 bg-[#F7F8FB] p-3 text-xs dark:border-zinc-800 dark:bg-[#12151E]">
          {/* Meta strip */}
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-500 dark:text-zinc-400">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono">
              {item.timestamp && <span>{formatTime(item.timestamp, lang)}</span>}
              {item.model && <span className="text-zinc-700 dark:text-zinc-300">{item.model}</span>}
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
                    className="inline-flex items-center gap-1 hover:text-indigo-600 dark:hover:text-indigo-400"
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
                className="inline-flex items-center gap-1 text-[11px] font-medium text-indigo-600 hover:underline dark:text-indigo-400"
              >
                <span>{t('查看智能体', 'Open Agent')}</span>
                <ExternalLink className="h-3 w-3" />
              </button>
            )}
            {item.kind === 'artifact' && item.downloadPath && (
              <a
                href={artifactDownloadURL(item.downloadPath)}
                download
                className="inline-flex items-center gap-1 rounded-md border border-cyan-200 bg-cyan-50 px-2 py-0.5 text-[11px] font-medium text-cyan-700 hover:bg-cyan-100 dark:border-cyan-500/30 dark:bg-cyan-500/15 dark:text-cyan-300"
              >
                <Package className="h-3 w-3" /> {t('下载文件', 'Download')}
              </a>
            )}
          </div>

          {prettyInput && (
            <div>
              <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-zinc-500 dark:text-zinc-400">
                <span>{item.kind === 'input' ? t('输入内容', 'Prompt') : t('输入参数', 'Input')}</span>
                {onCopy && (
                  <button
                    type="button"
                    onClick={() => onCopy(item.input || '')}
                    className="inline-flex items-center gap-1 text-[11px] text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"
                  >
                    <Copy className="h-3 w-3" /> {t('复制', 'Copy')}
                  </button>
                )}
              </div>
              <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-md bg-white p-2.5 font-mono text-[11.5px] leading-relaxed text-zinc-800 ring-1 ring-zinc-200/80 dark:bg-[#0D1017] dark:text-zinc-200 dark:ring-zinc-800">
                {prettyInput}
              </pre>
            </div>
          )}

          {prettyOutput && (
            <div>
              <div className="mb-1 flex items-center justify-between text-[11px] font-medium text-zinc-500 dark:text-zinc-400">
                <span>
                  {item.kind === 'thinking' || item.subKind === 'thinking'
                    ? t('思考过程', 'Thinking')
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
                    className="inline-flex items-center gap-1 text-[11px] text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"
                  >
                    <Copy className="h-3 w-3" /> {t('复制', 'Copy')}
                  </button>
                )}
              </div>
              {item.subKind === 'response' && item.output ? (
                <div className="max-h-96 overflow-auto rounded-md bg-white p-3 ring-1 ring-zinc-200/80 dark:bg-[#0D1017] dark:ring-zinc-800">
                  <MarkdownView content={item.output} onCopy={onCopy} />
                </div>
              ) : (
                <pre className={`max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md bg-white p-2.5 font-mono text-[11.5px] leading-relaxed ring-1 dark:bg-[#0D1017] ${
                  item.kind === 'error'
                    ? 'text-red-700 ring-red-200/80 dark:text-red-300 dark:ring-red-500/30'
                    : 'text-zinc-800 ring-zinc-200/80 dark:text-zinc-200 dark:ring-zinc-800'
                }`}>
                  {prettyOutput}
                </pre>
              )}
            </div>
          )}

          {/* Nested sub-agent trajectory */}
          {item.kind === 'subcall' && item.children && item.children.length > 0 && depth < 3 && (
            <div className="border-t border-zinc-200/80 pt-2.5 dark:border-zinc-800">
              <div className="mb-1.5 text-[11px] font-medium text-zinc-500 dark:text-zinc-400">
                {t('子调用内部轨迹 · {n} 步', 'Nested Trajectory · {n} steps', { n: item.children.length })}
              </div>
              <div className="relative pl-1">
                <div aria-hidden="true" className="pointer-events-none absolute top-2 bottom-2 left-[11px] w-px bg-zinc-200 dark:bg-zinc-800" />
                {item.children.map((child) => (
                  <TrajectoryRow
                    key={child.id}
                    item={child}
                    depth={depth + 1}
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

export interface LiveTrajectoryTurn {
  runId?: string;
  prompt: string;
  startedAt: string;
  statusLabel: string;
  elapsedSec: string;
  runner?: string;
  messages?: TurnMessage[];
  steps: TranscriptStep[];
  content: string;
  artifacts: ArtifactInfo[];
  error?: string;
  streaming: boolean;
}

interface PairedLiveStep {
  key: string;
  kind: 'thinking' | 'tool';
  tool?: string;
  toolCallId?: string;
  input?: string;
  output?: string;
  summary?: string;
  exitCode?: number;
  durationMs?: number;
  running: boolean;
}

function pairLiveSteps(steps: TranscriptStep[], streaming: boolean, hasContent: boolean): PairedLiveStep[] {
  const out: PairedLiveStep[] = [];
  for (let i = 0; i < steps.length; i++) {
    const st = steps[i];
    if (st.kind === 'thinking') {
      const isLast = i === steps.length - 1;
      out.push({
        key: `think-${i}`,
        kind: 'thinking',
        summary: st.summary,
        output: st.content || '',
        durationMs: st.duration_ms,
        running: Boolean(streaming && isLast && !hasContent),
      });
    } else if (st.kind === 'tool_call') {
      out.push({
        key: st.tool_call_id ? `tool-${st.tool_call_id}` : `tool-${i}`,
        kind: 'tool',
        tool: st.tool || 'tool',
        toolCallId: st.tool_call_id,
        input: st.input || '',
        output: st.content || '',
        summary: st.summary,
        running: Boolean(streaming),
      });
    } else if (st.kind === 'tool_result') {
      let matched = false;
      if (st.tool_call_id) {
        const idx = out.findIndex((item) => item.kind === 'tool' && item.toolCallId === st.tool_call_id);
        if (idx >= 0) {
          out[idx] = {
            ...out[idx],
            output: st.content || '',
            summary: st.summary || out[idx].summary,
            exitCode: st.exit_code,
            durationMs: st.duration_ms,
            running: false,
          };
          matched = true;
        }
      }
      if (!matched) {
        for (let j = out.length - 1; j >= 0; j--) {
          if (out[j].kind === 'tool' && out[j].running && (!st.tool || out[j].tool === st.tool)) {
            out[j] = {
              ...out[j],
              output: st.content || '',
              summary: st.summary || out[j].summary,
              exitCode: st.exit_code,
              durationMs: st.duration_ms,
              running: false,
            };
            matched = true;
            break;
          }
        }
      }
      if (!matched) {
        out.push({
          key: st.tool_call_id ? `toolres-${st.tool_call_id}` : `toolres-${i}`,
          kind: 'tool',
          tool: st.tool || 'tool',
          toolCallId: st.tool_call_id,
          output: st.content || '',
          summary: st.summary,
          exitCode: st.exit_code,
          durationMs: st.duration_ms,
          running: false,
        });
      }
    }
  }
  return out;
}

function buildLiveTrajectoryItems(
  liveTurn: LiveTrajectoryTurn,
  pairedSteps: PairedLiveStep[],
  turnIndex: number,
  lang: Lang,
): TrajectoryItem[] {
  const runId = liveTurn.runId || '__live__';
  const elapsedMs = Math.max(0, Number(liveTurn.elapsedSec || 0) * 1000);
  const out: TrajectoryItem[] = [
    {
      id: 'live:input',
      runId,
      turnIndex,
      kind: 'input',
      lane: 'input',
      status: liveTurn.error && !liveTurn.streaming ? 'error' : liveTurn.streaming ? 'running' : 'ok',
      preview: singleLinePreview(liveTurn.prompt) || (lang === 'en' ? 'Empty prompt' : '无输入内容'),
      input: liveTurn.prompt,
      timestamp: liveTurn.startedAt,
      durationMs: 0,
      searchText: `${liveTurn.prompt}`.toLowerCase(),
    },
  ];
  for (const st of pairedSteps) {
    if (st.kind === 'thinking') {
      out.push({
        id: `live:${st.key}`,
        runId,
        kind: 'thinking',
        lane: 'model',
        subKind: 'thinking',
        status: st.running ? 'running' : 'ok',
        preview: singleLinePreview(st.output || st.summary) || (lang === 'en' ? 'Thinking...' : '思考中…'),
        output: st.output,
        durationMs: st.durationMs || (st.running ? Math.max(400, elapsedMs) : 300),
        searchText: `${st.output || ''} ${st.summary || ''}`.toLowerCase(),
      });
    } else {
      out.push({
        id: `live:${st.key}`,
        runId,
        kind: 'tool',
        lane: 'tool',
        status: st.running ? 'running' : (st.exitCode ?? 0) !== 0 ? 'error' : 'ok',
        name: st.tool,
        preview: singleLinePreview(st.input || st.output || st.tool),
        inputPreview: singleLinePreview(st.input, 120),
        outputPreview: singleLinePreview(st.output, 150),
        input: st.input,
        output: st.output,
        exitCode: st.exitCode,
        durationMs: st.durationMs || (st.running ? 600 : 250),
        searchText: `${st.tool || ''} ${toolDisplayName(st.tool, lang)} ${st.input || ''} ${st.output || ''}`.toLowerCase(),
      });
    }
  }
  for (let i = 0; i < liveTurn.artifacts.length; i++) {
    const art = liveTurn.artifacts[i];
    out.push({
      id: `live:art:${i}`,
      runId,
      kind: 'artifact',
      lane: 'tool',
      status: 'ok',
      name: art.filename,
      preview: art.filename,
      downloadPath: art.download_path,
      sizeBytes: art.size,
      durationMs: 0,
      searchText: art.filename.toLowerCase(),
    });
  }
  if (liveTurn.content || liveTurn.streaming) {
    out.push({
      id: 'live:resp',
      runId,
      kind: 'assistant',
      lane: 'model',
      subKind: liveTurn.content ? 'response' : 'live',
      status: liveTurn.streaming ? 'running' : 'ok',
      preview: singleLinePreview(liveTurn.content) || liveTurn.statusLabel || (lang === 'en' ? 'Streaming...' : '正在执行…'),
      output: liveTurn.content,
      durationMs: Math.max(400, elapsedMs),
      searchText: (liveTurn.content || liveTurn.statusLabel || '').toLowerCase(),
    });
  }
  if (liveTurn.error) {
    out.push({
      id: 'live:err',
      runId,
      kind: 'error',
      lane: 'model',
      status: 'error',
      preview: singleLinePreview(liveTurn.error),
      output: liveTurn.error,
      durationMs: 0,
      searchText: liveTurn.error.toLowerCase(),
    });
  }
  return out;
}

export interface TrajectoryViewProps {
  runs: TraceRunNode[];
  statsOverride?: Partial<TrajectoryStats>;
  compactionSummary?: string;
  compactedBefore?: string;
  isLive?: boolean;
  liveTurn?: LiveTrajectoryTurn | null;
  focusRunID?: string | null;
  headerActions?: ReactNode;
  onCopy?: (text: string) => void;
  onOpenAgent?: (taskName: string) => void;
  onPreviewArtifact?: (art: { key: string; filename: string; downloadPath: string }) => void;
  className?: string;
}

export function TrajectoryView({
  runs,
  statsOverride,
  compactionSummary,
  compactedBefore,
  isLive = false,
  liveTurn = null,
  focusRunID,
  headerActions,
  onCopy,
  onOpenAgent,
  onPreviewArtifact,
  className = '',
}: TrajectoryViewProps) {
  const { lang, t } = useI18n();
  const [query, setQuery] = useState('');
  const [laneFilter, setLaneFilter] = useState<TrajectoryLane | null>(null);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [liveStepOpen, setLiveStepOpen] = useState<Record<string, boolean>>({});
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [highlightedId, setHighlightedId] = useState<string | null>(null);
  const [zoom, setZoom] = useState<number>(1);
  const [viewportWidth, setViewportWidth] = useState<number>(720);
  const [showJumpBottom, setShowJumpBottom] = useState(false);

  const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const swimlaneScrollRef = useRef<HTMLDivElement>(null);
  const streamScrollRef = useRef<HTMLDivElement>(null);
  const streamContentRef = useRef<HTMLDivElement>(null);
  const liveCardRef = useRef<HTMLElement>(null);
  const stickBottomRef = useRef(true);
  const highlightTimerRef = useRef<number | undefined>(undefined);

  const hasPersistedLiveRun = Boolean(
    liveTurn?.runId && runs.some((n) => n?.run?.id === liveTurn.runId),
  );
  const showLiveTurn = Boolean(liveTurn && (liveTurn.streaming || !hasPersistedLiveRun));
  const effectiveRuns = useMemo(
    () => (showLiveTurn && liveTurn?.runId ? runs.filter((n) => n?.run?.id !== liveTurn.runId) : runs),
    [runs, showLiveTurn, liveTurn?.runId],
  );

  const persistedItems = useMemo(
    () => buildTrajectoryItems({ runs: effectiveRuns, compactionSummary, compactedBefore, lang }),
    [effectiveRuns, compactionSummary, compactedBefore, lang],
  );

  const liveTurnNumber = effectiveRuns.length + 1;
  const pairedLiveSteps = useMemo(
    () => (showLiveTurn && liveTurn ? pairLiveSteps(liveTurn.steps, liveTurn.streaming, Boolean(liveTurn.content)) : []),
    [showLiveTurn, liveTurn],
  );
  const liveItems = useMemo(
    () => (showLiveTurn && liveTurn ? buildLiveTrajectoryItems(liveTurn, pairedLiveSteps, liveTurnNumber, lang) : []),
    [showLiveTurn, liveTurn, pairedLiveSteps, liveTurnNumber, lang],
  );
  const items = useMemo(
    () => (liveItems.length ? [...persistedItems, ...liveItems] : persistedItems),
    [persistedItems, liveItems],
  );

  const hasItems = items.length > 0;
  const firstRunID = effectiveRuns[0]?.run?.id ?? '';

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

  const baseStats = useMemo(
    () => computeTrajectoryStats(effectiveRuns, showLiveTurn ? undefined : statsOverride),
    [effectiveRuns, showLiveTurn, statsOverride],
  );
  const liveElapsedMs = showLiveTurn && liveTurn ? Math.max(0, Number(liveTurn.elapsedSec || 0) * 1000) : 0;
  const liveToolCalls = useMemo(
    () => pairedLiveSteps.filter((st) => st.kind === 'tool').length,
    [pairedLiveSteps],
  );
  const stats = useMemo(
    () => (showLiveTurn
      ? {
          ...baseStats,
          totalDurationMs: baseStats.totalDurationMs + liveElapsedMs,
          turns: Math.max(baseStats.turns, effectiveRuns.length) + 1,
          calls: baseStats.calls + liveToolCalls,
        }
      : baseStats),
    [baseStats, showLiveTurn, liveElapsedMs, effectiveRuns.length, liveToolCalls],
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
    () => (laneFilter || normalizedQuery ? persistedItems.filter((it) => matchingIds.has(it.id)) : persistedItems),
    [persistedItems, laneFilter, normalizedQuery, matchingIds],
  );

  const itemById = useMemo(() => {
    const map = new Map<string, TrajectoryItem>();
    for (const it of items) map.set(it.id, it);
    return map;
  }, [items]);

  const hoveredItem = hoveredId ? itemById.get(hoveredId) ?? null : null;

  const runMetaById = useMemo(() => {
    const map = new Map<string, { turnIndex: number; run: AgentRunRecord }>();
    const safeRuns = Array.isArray(effectiveRuns) ? effectiveRuns.filter((n) => Boolean(n?.run)) : [];
    for (let i = 0; i < safeRuns.length; i++) {
      map.set(safeRuns[i].run.id, { turnIndex: i + 1, run: safeRuns[i].run });
    }
    return map;
  }, [effectiveRuns]);

  type TrajectorySection =
    | { kind: 'turn'; key: string; runId: string; turnIndex: number; run?: AgentRunRecord; items: TrajectoryItem[] }
    | { kind: 'checkpoint'; key: string; items: TrajectoryItem[] };

  const sections = useMemo<TrajectorySection[]>(() => {
    const out: TrajectorySection[] = [];
    for (const item of visibleItems) {
      const isSessionCheckpoint = (item.kind === 'compaction' || item.kind === 'context')
        && item.id.startsWith('session-compaction:');
      if (isSessionCheckpoint) {
        const prev = out[out.length - 1];
        if (prev && prev.kind === 'checkpoint') {
          prev.items.push(item);
        } else {
          out.push({ kind: 'checkpoint', key: `ckpt:${item.id}`, items: [item] });
        }
        continue;
      }
      const meta = runMetaById.get(item.runId);
      const turnIndex = item.turnIndex ?? meta?.turnIndex ?? 1;
      const prev = out[out.length - 1];
      if (prev && prev.kind === 'turn' && prev.runId === item.runId && item.kind !== 'input') {
        prev.items.push(item);
      } else {
        out.push({
          kind: 'turn',
          key: `turn:${item.runId}:${out.length}`,
          runId: item.runId,
          turnIndex,
          run: item.run ?? meta?.run,
          items: [item],
        });
      }
    }
    return out;
  }, [visibleItems, runMetaById]);

  const swimlane = useMemo(
    () => computeSwimlaneLayout(items, viewportWidth, zoom),
    [items, viewportWidth, zoom],
  );

  const turnDividerOffsets = useMemo(() => {
    const offsets: Array<{ leftPx: number; turnIndex: number }> = [];
    let x = 0;
    for (let i = 0; i < items.length; i++) {
      if (i > 0 && items[i].kind === 'input') {
        offsets.push({
          leftPx: Math.max(0, x - swimlane.gapPx / 2),
          turnIndex: items[i].turnIndex ?? offsets.length + 2,
        });
      }
      x += (swimlane.widths[i] ?? 8) + swimlane.gapPx;
    }
    return offsets;
  }, [items, swimlane.widths, swimlane.gapPx]);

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
    if (id.startsWith('live:')) {
      liveCardRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
      return;
    }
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

  const scrollStreamToBottom = useCallback((force = false) => {
    const el = streamScrollRef.current;
    if (!el) return;
    if (force) {
      stickBottomRef.current = true;
      setShowJumpBottom(false);
    }
    if (force || stickBottomRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, []);

  useEffect(() => {
    setLiveStepOpen({});
    if (showLiveTurn) {
      stickBottomRef.current = true;
      setShowJumpBottom(false);
      const id = window.requestAnimationFrame(() => scrollStreamToBottom(true));
      return () => window.cancelAnimationFrame(id);
    }
  }, [liveTurn?.startedAt, showLiveTurn, scrollStreamToBottom]);

  useEffect(() => {
    if (!showLiveTurn) return;
    const contentEl = streamContentRef.current;
    if (!contentEl || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      if (stickBottomRef.current) scrollStreamToBottom(false);
    });
    ro.observe(contentEl);
    return () => ro.disconnect();
  }, [showLiveTurn, scrollStreamToBottom]);

  useEffect(() => {
    if (!showLiveTurn || !stickBottomRef.current) return;
    const id = window.requestAnimationFrame(() => scrollStreamToBottom(false));
    return () => window.cancelAnimationFrame(id);
  }, [showLiveTurn, liveTurn?.steps, liveTurn?.content, liveTurn?.artifacts.length, liveTurn?.error, scrollStreamToBottom]);

  const handleStreamScroll = useCallback(() => {
    const el = streamScrollRef.current;
    if (!el) return;
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight;
    const nearBottom = dist < 96;
    stickBottomRef.current = nearBottom;
    setShowJumpBottom(Boolean(showLiveTurn && !nearBottom && el.scrollHeight - el.clientHeight > 140));
  }, [showLiveTurn]);

  const isFiltered = Boolean(laneFilter || normalizedQuery);

  return (
    <div className={`flex min-h-0 flex-1 flex-col overflow-hidden bg-white dark:bg-[#0D1017] ${className}`}>
      {/* Top stats + search bar */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-zinc-200/80 bg-white px-5 py-2.5 dark:border-zinc-800 dark:bg-[#12151E]">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-zinc-600 tabular-nums dark:text-zinc-300">
          <span className="inline-flex items-center gap-1.5" title={t('累计耗时', 'Total Duration')}>
            <Clock className="h-3.5 w-3.5 text-zinc-400 dark:text-zinc-500" />
            <span className="text-zinc-500 dark:text-zinc-400">{t('时长', 'Duration')}</span>
            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{formatDuration(stats.totalDurationMs)}</span>
          </span>
          <span className="inline-flex items-center gap-1.5" title={t('对话轮次', 'Turns')}>
            <Layers className="h-3.5 w-3.5 text-zinc-400 dark:text-zinc-500" />
            <span className="text-zinc-500 dark:text-zinc-400">{t('轮次', 'Turns')}</span>
            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{stats.turns}</span>
          </span>
          <span className="inline-flex items-center gap-1.5" title={t('工具调用次数', 'Tool Calls')}>
            <Wrench className="h-3.5 w-3.5 text-zinc-400 dark:text-zinc-500" />
            <span className="text-zinc-500 dark:text-zinc-400">{t('调用', 'Calls')}</span>
            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{stats.calls}</span>
          </span>
          <span className="inline-flex items-center gap-1.5" title={t('子智能体调用次数', 'Sub-agent Calls')}>
            <GitBranch className="h-3.5 w-3.5 text-zinc-400 dark:text-zinc-500" />
            <span className="text-zinc-500 dark:text-zinc-400">{t('子调用', 'Sub-calls')}</span>
            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{stats.subCalls}</span>
          </span>
          {stats.totalTokens > 0 && (
            <span className="hidden items-center gap-1 font-mono text-[11px] text-zinc-500 md:inline-flex dark:text-zinc-400">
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
            <span className="inline-flex items-center gap-1 rounded-full bg-indigo-50 px-2 py-0.5 text-[11px] font-medium text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-400">
              <Loader2 className="h-2.5 w-2.5 animate-spin" />
              {t('实时', 'Live')}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-zinc-400 dark:text-zinc-500" />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t('搜索', 'Search')}
              aria-label={t('搜索轨迹步骤', 'Search trajectory')}
              className="h-7 w-44 rounded-lg border border-zinc-200/90 bg-zinc-50/70 pr-7 pl-8 text-xs text-zinc-800 placeholder-zinc-500 transition focus:border-indigo-500 focus:bg-white focus:outline-none focus:ring-2 focus:ring-indigo-500/20 sm:w-56 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-100 dark:placeholder-zinc-400 dark:focus:border-indigo-400 dark:focus:bg-[#161923]"
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                aria-label={t('清除搜索', 'Clear search')}
                className="absolute top-1/2 right-2 -translate-y-1/2 rounded p-0.5 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200"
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
        <div className="relative shrink-0 border-b border-zinc-200/80 bg-[#F7F8FB] px-5 pt-2 pb-1.5 dark:border-zinc-800 dark:bg-[#0D1017]">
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
                    className={`h-[10px] text-right text-[11px] leading-[10px] transition ${
                      active
                        ? lane.activeCls
                        : laneFilter
                          ? 'text-zinc-300 hover:text-zinc-600 dark:text-zinc-600 dark:hover:text-zinc-300'
                          : 'text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200'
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
              <div className="relative" style={{ width: `${Math.max(swimlane.totalWidth, 1)}px` }}>
                {turnDividerOffsets.map((div) => (
                  <div
                    key={`turn-div-${div.turnIndex}-${div.leftPx}`}
                    aria-hidden="true"
                    style={{ left: `${div.leftPx}px` }}
                    className="pointer-events-none absolute top-0 bottom-4 z-10 w-px border-l border-dashed border-zinc-400/75 dark:border-zinc-500/75"
                  />
                ))}
                <div className="flex items-stretch" style={{ gap: `${swimlane.gapPx}px` }}>
                  {items.map((item, idx) => {
                    const widthPx = swimlane.widths[idx] ?? 8;
                    const matched = !isFiltered || matchingIds.has(item.id);
                    const isFocused = hoveredId === item.id || highlightedId === item.id;
                    const blockCls = blockColorClass(item);
                    const pct = swimlane.totalTimedMs > 0 && item.durationMs > 0
                      ? Math.round((item.durationMs / swimlane.totalTimedMs) * 100)
                      : 0;
                    const displayName = item.kind === 'tool' ? toolDisplayName(item.name, lang) : item.name;
                    const tip = `${kindLabel(item.kind, lang)}${displayName ? ` · ${displayName}` : ''}${item.durationMs > 0 ? ` · ${formatDuration(item.durationMs)}` : ''}${pct > 0 ? ` · ${pct}%` : ''}`;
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
                        className={`flex shrink-0 flex-col gap-[3px] rounded-[2px] py-[1px] transition-opacity focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-indigo-500 ${
                          matched ? 'opacity-100' : 'opacity-20 hover:opacity-60'
                        }`}
                      >
                        {LANES.map((lane) => (
                          <span key={lane.id} className="block h-[9px] w-full">
                            {item.lane === lane.id && (
                              <span
                                className={`block h-full w-full rounded-[2px] transition-colors ${blockCls} ${
                                  item.status === 'running' ? 'animate-pulse' : ''
                                } ${isFocused ? 'ring-1.5 ring-zinc-900/50 dark:ring-white/70' : ''}`}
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
                  <div className="relative mt-1 h-3.5 border-t border-zinc-200/80 font-mono text-[10px] leading-3 text-zinc-500 select-none dark:border-zinc-800 dark:text-zinc-400">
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
            <div className="flex shrink-0 items-center gap-0.5 rounded-md border border-zinc-200/90 bg-white p-0.5 text-[11px] text-zinc-500 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-400">
              <button
                type="button"
                disabled={zoom <= ZOOM_STEPS[0]}
                onClick={() => stepZoom(-1)}
                title={t('缩小时间轴', 'Zoom out timeline')}
                aria-label={t('缩小时间轴', 'Zoom out timeline')}
                className="rounded p-1 transition hover:bg-zinc-100 hover:text-zinc-800 disabled:opacity-35 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
              >
                <ZoomOut className="h-3 w-3" />
              </button>
              <button
                type="button"
                onClick={() => applyZoom(1)}
                title={t('重置为适应宽度', 'Reset to fit width')}
                className={`min-w-[36px] rounded px-1 py-0.5 text-center font-mono tabular-nums transition hover:bg-zinc-100 hover:text-zinc-800 dark:hover:bg-zinc-800 dark:hover:text-zinc-100 ${
                  zoom !== 1 ? 'font-semibold text-indigo-600 dark:text-indigo-400' : ''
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
                className="rounded p-1 transition hover:bg-zinc-100 hover:text-zinc-800 disabled:opacity-35 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
              >
                <ZoomIn className="h-3 w-3" />
              </button>
            </div>
          </div>

          {/* Non-shifting hover readout pill */}
          {hoveredItem && (
            <div className="pointer-events-none absolute top-1.5 right-32 z-20 hidden max-w-[360px] items-center gap-1.5 rounded-md border border-zinc-200/90 bg-white/95 px-2 py-0.5 text-[11px] shadow-sm backdrop-blur-xs sm:inline-flex dark:border-zinc-700 dark:bg-[#151822]/95">
              <span className={`rounded px-1 py-0.2 text-[11px] font-medium ${(KIND_STYLE[hoveredItem.kind] || KIND_STYLE.assistant).pill}`}>
                {kindLabel(hoveredItem.kind, lang)}
              </span>
              <span className="truncate font-mono text-zinc-700 dark:text-zinc-200">
                {(hoveredItem.kind === 'tool' ? toolDisplayName(hoveredItem.name, lang) : hoveredItem.name) || hoveredItem.preview}
              </span>
              {hoveredItem.durationMs > 0 && (
                <span className="shrink-0 font-mono text-zinc-500 dark:text-zinc-400">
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
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-zinc-100 bg-zinc-50/70 px-5 py-1.5 text-[11px] text-zinc-500 dark:border-zinc-800/80 dark:bg-[#12151E] dark:text-zinc-400">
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
            className="font-medium text-indigo-600 hover:underline dark:text-indigo-400"
          >
            {t('重置筛选', 'Reset filter')}
          </button>
        </div>
      )}

      {/* Turn-separated chronological stream */}
      <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      <div
        ref={streamScrollRef}
        onScroll={handleStreamScroll}
        className="min-h-0 flex-1 overflow-y-auto bg-[#F7F8FB] px-5 py-3.5 dark:bg-[#0D1017]"
      >
        {!visibleItems.length && !showLiveTurn ? (
          <div className="flex h-36 items-center justify-center text-xs text-zinc-500 dark:text-zinc-400">
            {isFiltered
              ? t('没有匹配的轨迹步骤', 'No matching trajectory steps')
              : t('暂无轨迹事件', 'No trajectory events')}
          </div>
        ) : (
          <div ref={streamContentRef} className="space-y-3.5">
            {sections.map((sec, secIdx) => {
              if (sec.kind === 'checkpoint') {
                return (
                  <div
                    key={sec.key}
                    className="rounded-xl border border-dashed border-zinc-300/90 bg-zinc-50/80 px-3 py-1.5 dark:border-zinc-700/80 dark:bg-[#151822]/70"
                  >
                    <div className="relative">
                      <div aria-hidden="true" className="pointer-events-none absolute top-3 bottom-3 left-[7.5px] w-px bg-zinc-200/85 dark:bg-zinc-800" />
                      <div className="space-y-0.5">
                        {sec.items.map((item) => (
                          <TrajectoryRow
                            key={item.id}
                            item={item}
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
                  </div>
                );
              }

              const run = sec.run;
              const runStatus = run?.status;
              const turnTokens = (run?.input_tokens ?? 0) + (run?.output_tokens ?? 0);
              const isTurnRunning = runStatus === 'running' || sec.items.some((it) => it.status === 'running');
              const isTurnError = runStatus === 'failed' || runStatus === 'canceled';

              return (
                <div key={sec.key} className={secIdx > 0 ? 'space-y-3.5' : ''}>
                  {secIdx > 0 && sections[secIdx - 1]?.kind === 'turn' && (
                    <div className="flex items-center gap-3 px-1">
                      <div className="h-px flex-1 border-t border-dashed border-zinc-200/95 dark:border-zinc-800" />
                      <span className="font-mono text-[10px] font-medium tracking-wider text-zinc-400 uppercase dark:text-zinc-500">
                        {t('新会话轮次', 'Next Turn')}
                      </span>
                      <div className="h-px flex-1 border-t border-dashed border-zinc-200/95 dark:border-zinc-800" />
                    </div>
                  )}
                  <section
                    aria-label={t('第 {n} 轮对话', 'Turn {n}', { n: sec.turnIndex })}
                    className="overflow-hidden rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800/90 dark:bg-[#12151E]"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-100 bg-zinc-50/75 px-3.5 py-2 dark:border-zinc-800/80 dark:bg-[#161923]/75">
                      <div className="flex min-w-0 items-center gap-2">
                        <span
                          className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                            isTurnError
                              ? 'bg-red-500'
                              : isTurnRunning
                                ? 'animate-pulse bg-indigo-500'
                                : 'bg-emerald-500'
                          }`}
                        />
                        <span className="font-mono text-[11.5px] font-semibold text-zinc-900 dark:text-zinc-100">
                          {t('第 {n} 轮对话', 'Turn {n}', { n: sec.turnIndex })}
                        </span>
                        {run?.created_at && (
                          <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                            {formatTime(run.created_at, lang)}
                          </span>
                        )}
                        {isTurnRunning && (
                          <span className="inline-flex items-center gap-1 rounded-full bg-indigo-50 px-1.5 py-0.5 text-[10.5px] font-medium text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-300">
                            <Loader2 className="h-2.5 w-2.5 animate-spin" />
                            {t('执行中', 'Running')}
                          </span>
                        )}
                        {isTurnError && (
                          <span className="inline-flex items-center rounded-full bg-red-50 px-1.5 py-0.5 text-[10.5px] font-medium text-red-600 dark:bg-red-500/15 dark:text-red-300">
                            {runStatus === 'canceled' ? t('已取消', 'Canceled') : t('失败', 'Failed')}
                          </span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-2.5 font-mono text-[11px] tabular-nums text-zinc-500 dark:text-zinc-400">
                        <span>{t('{n} 步', '{n} steps', { n: sec.items.length })}</span>
                        {!!run?.duration_ms && <span>{formatDuration(run.duration_ms)}</span>}
                        {turnTokens > 0 && <span className="hidden sm:inline">{formatTokens(turnTokens)} tok</span>}
                        {(run?.estimated_cost ?? 0) > 0 && (
                          <span className="font-medium text-amber-700 dark:text-amber-300">
                            {formatCost(run?.estimated_cost, run?.cost_currency)}
                          </span>
                        )}
                      </div>
                    </div>
                    <div className="px-3 py-1.5">
                      <div className="relative">
                        <div aria-hidden="true" className="pointer-events-none absolute top-3 bottom-3 left-[7.5px] w-px bg-zinc-200/85 dark:bg-zinc-800" />
                        <div className="space-y-0.5">
                          {sec.items.map((item) => (
                            <TrajectoryRow
                              key={item.id}
                              item={item}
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
                    </div>
                  </section>
                </div>
              );
            })}

            {showLiveTurn && liveTurn && (
              <div className={sections.length > 0 ? 'space-y-3.5' : ''}>
                {sections.length > 0 && (
                  <div className="flex items-center gap-3 px-1">
                    <div className="h-px flex-1 border-t border-dashed border-indigo-200/95 dark:border-indigo-500/35" />
                    <span className="font-mono text-[10px] font-medium tracking-wider text-indigo-600 uppercase dark:text-indigo-400">
                      {t('新会话轮次', 'Next Turn')}
                    </span>
                    <div className="h-px flex-1 border-t border-dashed border-indigo-200/95 dark:border-indigo-500/35" />
                  </div>
                )}
                <section
                  ref={liveCardRef}
                  aria-label={t('第 {n} 轮对话', 'Turn {n}', { n: liveTurnNumber })}
                  className="overflow-hidden rounded-xl border border-indigo-300/80 bg-white ring-1 ring-indigo-500/10 dark:border-indigo-500/40 dark:bg-[#12151E]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-indigo-100/90 bg-indigo-50/55 px-3.5 py-2 dark:border-indigo-500/20 dark:bg-indigo-950/25">
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                          liveTurn.error && !liveTurn.streaming
                            ? 'bg-red-500'
                            : liveTurn.streaming
                              ? 'animate-pulse bg-indigo-500'
                              : 'bg-emerald-500'
                        }`}
                      />
                      <span className="font-mono text-[11.5px] font-semibold text-zinc-900 dark:text-zinc-100">
                        {t('第 {n} 轮对话', 'Turn {n}', { n: liveTurnNumber })}
                      </span>
                      {liveTurn.startedAt && (
                        <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                          {formatTime(liveTurn.startedAt, lang)}
                        </span>
                      )}
                      {liveTurn.streaming && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-indigo-100/80 px-2 py-0.5 text-[10.5px] font-medium text-indigo-700 dark:bg-indigo-500/20 dark:text-indigo-300">
                          <Loader2 className="h-2.5 w-2.5 animate-spin" />
                          <span>{liveTurn.statusLabel || t('实时执行中…', 'Streaming...')}</span>
                          {liveTurn.elapsedSec && <span className="font-mono tabular-nums">{liveTurn.elapsedSec}s</span>}
                        </span>
                      )}
                      {liveTurn.runner && (
                        <span className="rounded bg-zinc-100 px-1.5 py-0.5 font-mono text-[10.5px] text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">
                          {liveTurn.runner}
                        </span>
                      )}
                    </div>
                    <div className="flex items-center gap-2 font-mono text-[11px] tabular-nums text-zinc-500 dark:text-zinc-400">
                      <span>{t('{n} 步', '{n} steps', { n: 1 + pairedLiveSteps.length + (liveTurn.content ? 1 : 0) })}</span>
                      {liveElapsedMs > 0 && <span>{formatDuration(liveElapsedMs)}</span>}
                    </div>
                  </div>

                  <div className="px-3 py-2">
                    <div className="relative space-y-1">
                      <div aria-hidden="true" className="pointer-events-none absolute top-3 bottom-3 left-[7.5px] w-px bg-indigo-200/80 dark:bg-indigo-500/25" />

                      {/* User Input */}
                      <div className="flex items-start gap-2.5 py-1">
                        <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
                          <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                        </span>
                        <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${KIND_STYLE.input.pill}`}>
                          {kindLabel('input', lang)}
                        </span>
                        <span className="min-w-0 flex-1 whitespace-pre-wrap break-words text-[13px] font-medium leading-5 text-zinc-900 dark:text-zinc-100">
                          {liveTurn.prompt || t('无输入内容', 'Empty prompt')}
                        </span>
                      </div>

                      {/* Live Progress Messages (visible normal assistant bubbles before/between tool calls) */}
                      {(liveTurn.messages ?? [])
                        .filter((pm) => pm && pm.kind === 'progress' && pm.content?.trim())
                        .map((pm) => (
                          <div key={pm.id || pm.content} className="pt-1">
                            <div className="flex items-start gap-2.5">
                              <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
                                <span className="h-1.5 w-1.5 rounded-full bg-indigo-500" />
                              </span>
                              <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${KIND_STYLE.assistant.pill}`}>
                                {kindLabel('assistant', lang)}
                              </span>
                              <div className="min-w-0 flex-1 rounded-lg border border-zinc-200/80 bg-[#F7F8FB] px-3.5 py-2 text-[13px] dark:border-zinc-800 dark:bg-[#0D1017]">
                                <MarkdownView content={pm.content} onCopy={onCopy} />
                              </div>
                            </div>
                          </div>
                        ))}

                      {/* Live Paired Steps */}
                      {pairedLiveSteps.map((st) => {
                        const isTool = st.kind === 'tool';
                        const isErr = isTool && st.exitCode !== undefined && st.exitCode !== 0;
                        const pillStyle = isErr ? KIND_STYLE.error : isTool ? KIND_STYLE.tool : KIND_STYLE.thinking;
                        const isLiveThinking = st.kind === 'thinking' && st.running;
                        const open = isLiveThinking || Boolean(liveStepOpen[st.key]);
                        const inPrev = singleLinePreview(st.input, 120);
                        const outPrev = singleLinePreview(st.output, 150);
                        const hasDetails = Boolean(st.input || st.output);
                        return (
                          <div key={st.key} className="group">
                            <button
                              type="button"
                              onClick={() => setLiveStepOpen((prev) => ({ ...prev, [st.key]: !prev[st.key] }))}
                              className="flex w-full items-center gap-2.5 rounded-md py-1 pr-2 text-left transition hover:bg-zinc-50/90 dark:hover:bg-zinc-900/70"
                            >
                              <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
                                <span className={`h-1.5 w-1.5 rounded-full ${pillStyle.dot} ${st.running ? 'animate-pulse scale-125' : ''}`} />
                              </span>
                              <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${pillStyle.pill}`}>
                                {isTool ? kindLabel('tool', lang) : kindLabel('thinking', lang)}
                              </span>
                              <span className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-[12.5px] leading-5">
                                {isTool ? (
                                  <>
                                    <span className="shrink-0 font-semibold text-zinc-900 dark:text-zinc-100" title={st.tool}>{toolDisplayName(st.tool, lang)}</span>
                                    {inPrev && <span className="min-w-0 max-w-[46%] truncate font-mono text-[12px] text-zinc-500 dark:text-zinc-400">{inPrev}</span>}
                                    {outPrev && (
                                      <>
                                        <span className="shrink-0 text-zinc-300 dark:text-zinc-600">→</span>
                                        <span className={`min-w-0 flex-1 truncate font-mono text-[12px] ${isErr ? 'text-red-600 dark:text-red-400' : 'text-zinc-500 dark:text-zinc-400'}`}>{outPrev}</span>
                                      </>
                                    )}
                                  </>
                                ) : (
                                  <span className="min-w-0 flex-1 truncate text-zinc-600 dark:text-zinc-300">
                                    {singleLinePreview(st.output || st.summary, 180) || t('思考中…', 'Thinking...')}
                                  </span>
                                )}
                              </span>
                              <span className="flex shrink-0 items-center gap-1.5 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                                {st.running && <Loader2 className="h-3 w-3 animate-spin text-indigo-500" />}
                                {st.exitCode !== undefined && st.exitCode !== 0 && (
                                  <span className="rounded bg-red-50 px-1.5 py-0.5 text-red-600 dark:bg-red-500/15 dark:text-red-300">exit {st.exitCode}</span>
                                )}
                                {!!st.durationMs && <span>{formatDuration(st.durationMs)}</span>}
                                {hasDetails && (open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5 opacity-50 group-hover:opacity-100" />)}
                              </span>
                            </button>
                            {open && hasDetails && (
                              <div className="my-1.5 mr-2 ml-7 space-y-2">
                                {st.input && (
                                  <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-md bg-[#F7F8FB] p-2.5 font-mono text-[11.5px] leading-relaxed text-zinc-800 ring-1 ring-zinc-200/80 dark:bg-[#0D1017] dark:text-zinc-200 dark:ring-zinc-800">
                                    {formatPrettyPayload(st.input)}
                                  </pre>
                                )}
                                {st.output && (
                                  <pre className={`max-h-44 overflow-auto whitespace-pre-wrap break-words rounded-md bg-[#F7F8FB] p-2.5 font-mono text-[11.5px] leading-relaxed ring-1 dark:bg-[#0D1017] ${
                                    isErr
                                      ? 'text-red-700 ring-red-200/80 dark:text-red-300 dark:ring-red-500/30'
                                      : 'text-zinc-700 ring-zinc-200/80 dark:text-zinc-300 dark:ring-zinc-800'
                                  }`}>
                                    {formatPrettyPayload(st.output)}
                                    {isLiveThinking && (
                                      <span className="ml-1 inline-block h-3 w-1 animate-pulse rounded-xs bg-violet-500 align-middle" />
                                    )}
                                  </pre>
                                )}
                              </div>
                            )}
                          </div>
                        );
                      })}

                      {/* Live Response Stream */}
                      {liveTurn.content ? (
                        <div className="pt-1">
                          <div className="flex items-start gap-2.5">
                            <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
                              <span className={`h-1.5 w-1.5 rounded-full bg-indigo-500 ${liveTurn.streaming ? 'animate-pulse scale-125' : ''}`} />
                            </span>
                            <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${KIND_STYLE.assistant.pill}`}>
                              {kindLabel('assistant', lang)}
                            </span>
                            <div className="min-w-0 flex-1 rounded-lg border border-zinc-200/85 bg-[#F7F8FB] px-3.5 py-2.5 dark:border-zinc-800 dark:bg-[#0D1017]">
                              <MarkdownView content={liveTurn.content} onCopy={onCopy} />
                              {liveTurn.streaming && (
                                <span className="mt-1 inline-block h-3.5 w-1.5 animate-pulse rounded-xs bg-indigo-500 align-middle" />
                              )}
                            </div>
                          </div>
                        </div>
                      ) : liveTurn.streaming && pairedLiveSteps.every((st) => !st.running) ? (
                        <div className="flex items-center gap-2.5 py-1.5 text-xs text-indigo-600 dark:text-indigo-400">
                          <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
                            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-indigo-500" />
                          </span>
                          <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${KIND_STYLE.assistant.pill}`}>
                            {kindLabel('assistant', lang)}
                          </span>
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          <span>{liveTurn.statusLabel || t('正在生成回复…', 'Generating response...')}</span>
                        </div>
                      ) : null}

                      {/* Live Artifacts */}
                      {liveTurn.artifacts.length > 0 && (
                        <div className="flex flex-wrap items-center gap-2 pt-1 pl-7">
                          {liveTurn.artifacts.map((art) => (
                            <button
                              key={art.key || art.filename}
                              type="button"
                              onClick={() => onPreviewArtifact?.({ key: art.key, filename: art.filename, downloadPath: art.download_path })}
                              className="inline-flex items-center gap-1.5 rounded-md border border-cyan-200/80 bg-cyan-50/70 px-2.5 py-1 text-xs font-medium text-cyan-800 transition hover:bg-cyan-100 dark:border-cyan-500/30 dark:bg-cyan-500/15 dark:text-cyan-200"
                            >
                              <Package className="h-3.5 w-3.5" />
                              <span className="font-mono text-[11.5px]">{art.filename}</span>
                              {art.size ? <span className="font-mono text-[10.5px] opacity-75">{formatBytes(art.size)}</span> : null}
                            </button>
                          ))}
                        </div>
                      )}

                      {/* Live Error */}
                      {liveTurn.error && (
                        <div className="flex items-start gap-2.5 pt-1">
                          <span className="relative z-10 flex h-5 w-4 shrink-0 items-center justify-center">
                            <span className="h-1.5 w-1.5 rounded-full bg-red-500" />
                          </span>
                          <span className={`inline-flex min-w-[44px] shrink-0 items-center justify-center rounded px-1.5 py-0.5 text-[11px] leading-4 font-medium ${KIND_STYLE.error.pill}`}>
                            {kindLabel('error', lang)}
                          </span>
                          <div className="min-w-0 flex-1 rounded-md border border-red-200/80 bg-red-50/70 px-3 py-2 font-mono text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/30 dark:text-red-300">
                            {liveTurn.error}
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                </section>
              </div>
            )}
          </div>
        )}
      </div>
      {showJumpBottom && (
        <button
          type="button"
          onClick={() => scrollStreamToBottom(true)}
          className="absolute right-6 bottom-4 z-20 inline-flex items-center gap-1.5 rounded-full border border-indigo-200/90 bg-white/95 px-3 py-1.5 text-xs font-medium text-indigo-700 shadow-md backdrop-blur transition hover:border-indigo-400 hover:bg-indigo-50 dark:border-indigo-500/40 dark:bg-[#161923]/95 dark:text-indigo-300"
        >
          <ArrowDown className="h-3.5 w-3.5" />
          <span>{t('回到实时轨迹', 'Jump to Live Turn')}</span>
        </button>
      )}
      </div>
    </div>
  );
}
