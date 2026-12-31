import type { AgentRunRecord, TraceRunNode, TraceSpan } from '../types/api';
import { formatDuration, toolDisplayName } from './format';
import type { Lang } from './i18n';

export type TrajectoryLane = 'input' | 'model' | 'tool';

export type TrajectoryKind =
  | 'input'
  | 'thinking'
  | 'assistant'
  | 'tool'
  | 'compaction'
  | 'context'
  | 'subcall'
  | 'artifact'
  | 'sandbox'
  | 'webhook'
  | 'error';

export interface TrajectoryItem {
  id: string;
  runId: string;
  turnIndex?: number;
  kind: TrajectoryKind;
  lane: TrajectoryLane;
  subKind?: 'thinking' | 'llm_step' | 'response' | 'live';
  status: 'ok' | 'error' | 'running';
  name?: string;
  preview: string;
  inputPreview?: string;
  outputPreview?: string;
  input?: string;
  output?: string;
  timestamp?: string;
  durationMs: number;
  inputTokens?: number;
  outputTokens?: number;
  exitCode?: number;
  step?: number;
  model?: string;
  downloadPath?: string;
  sizeBytes?: number;
  run?: AgentRunRecord;
  children?: TrajectoryItem[];
  searchText: string;
}

export interface TrajectoryStats {
  totalDurationMs: number;
  turns: number;
  calls: number;
  subCalls: number;
  totalTokens: number;
  estimatedCost: number;
  costCurrency: string;
}

export function singleLinePreview(raw?: string, maxChars = 220): string {
  const s = String(raw ?? '').replace(/\s+/g, ' ').trim();
  if (!s) return '';
  return s.length > maxChars ? `${s.slice(0, maxChars - 1)}…` : s;
}

export function formatPrettyPayload(raw?: string): string {
  const text = String(raw ?? '').trim();
  if (!text) return '';
  if ((text.startsWith('{') && text.endsWith('}')) || (text.startsWith('[') && text.endsWith(']'))) {
    try {
      return JSON.stringify(JSON.parse(text), null, 2);
    } catch {
      return text;
    }
  }
  return text;
}

function metaNumber(meta: Record<string, unknown> | undefined, key: string): number {
  const val = meta?.[key];
  return typeof val === 'number' && Number.isFinite(val) ? val : 0;
}

function metaString(meta: Record<string, unknown> | undefined, key: string): string {
  const val = meta?.[key];
  return typeof val === 'string' ? val : '';
}

function toEpochMs(iso?: string): number {
  if (!iso) return 0;
  const ms = Date.parse(iso);
  return Number.isFinite(ms) ? ms : 0;
}

function localizeStepLabel(sp: TraceSpan, lang: Lang): string {
  const toolCalls = metaNumber(sp.meta, 'tool_calls');
  if (toolCalls > 0) {
    return lang === 'en'
      ? `Decided to invoke ${toolCalls} tool${toolCalls === 1 ? '' : 's'}`
      : `决策调用 ${toolCalls} 个工具`;
  }
  const raw = String(sp.name ?? '').trim();
  if (raw) return raw;
  return lang === 'en' ? 'Model reasoning step' : '模型推理步骤';
}

function contextCheckpointText(summary: string, lang: Lang): string {
  const lead = lang === 'en'
    ? 'Automatically generated checkpoint condensing earlier turns to free up context.'
    : '已加载压缩检查点，后续轮次基于精简后的上下文背景继续执行。';
  const snippet = singleLinePreview(summary, 140);
  return snippet ? `${lead} ${snippet}` : lead;
}

function makeSearchText(parts: Array<string | number | undefined>): string {
  return parts
    .filter((p) => p !== undefined && p !== null && p !== '')
    .map((p) => String(p))
    .join(' ')
    .toLowerCase();
}

function makeCompactionPair(idBase: string, runId: string, summary: string, timestamp: string | undefined, durationMs: number, lang: Lang): TrajectoryItem[] {
  const cleanSummary = String(summary || '').trim();
  const compactPreview = singleLinePreview(cleanSummary) || (lang === 'en' ? 'Earlier context compacted into summary' : '较早上下文已压缩为摘要');
  const ctxPreview = contextCheckpointText(cleanSummary, lang);
  return [
    {
      id: `${idBase}:compaction`,
      runId,
      kind: 'compaction',
      lane: 'input',
      status: 'ok',
      preview: compactPreview,
      output: cleanSummary || compactPreview,
      timestamp,
      durationMs,
      searchText: makeSearchText(['compaction', '已压缩', cleanSummary, compactPreview]),
    },
    {
      id: `${idBase}:context`,
      runId,
      kind: 'context',
      lane: 'input',
      status: 'ok',
      preview: ctxPreview,
      output: cleanSummary ? `${lang === 'en' ? 'Checkpoint Context' : '检查点上下文'}\n\n${cleanSummary}` : ctxPreview,
      timestamp,
      durationMs: 0,
      searchText: makeSearchText(['context', '上下文', ctxPreview, cleanSummary]),
    },
  ];
}

function buildSubCallItem(child: TraceRunNode, lang: Lang): TrajectoryItem {
  const r = child.run;
  const childItems = buildRunItems(child, 0, lang, false);
  const inPrev = singleLinePreview(r?.prompt, 120);
  const outPrev = singleLinePreview(r?.error_message || r?.content, 140);
  const status: TrajectoryItem['status'] = r?.status === 'failed' || r?.status === 'canceled'
    ? 'error'
    : r?.status === 'running'
      ? 'running'
      : 'ok';
  const taskName = String(r?.task_name || 'sub-agent');
  return {
    id: `subcall:${r?.id || Math.random().toString(36).slice(2)}`,
    runId: r?.id || '',
    kind: 'subcall',
    lane: 'model',
    status,
    name: taskName,
    preview: inPrev || outPrev || taskName,
    inputPreview: inPrev,
    outputPreview: outPrev,
    input: r?.prompt || '',
    output: r?.error_message || r?.content || '',
    timestamp: r?.created_at,
    durationMs: r?.duration_ms || 0,
    inputTokens: r?.input_tokens || 0,
    outputTokens: r?.output_tokens || 0,
    model: r?.model,
    run: r,
    children: childItems,
    searchText: makeSearchText([
      'subcall', '子调用', taskName, r?.id, r?.model, r?.prompt, r?.content, r?.error_message,
      ...childItems.map((c) => c.searchText),
    ]),
  };
}

function buildRunItems(node: TraceRunNode, turnIndex: number, lang: Lang, includeInputRow: boolean): TrajectoryItem[] {
  const r = node?.run;
  if (!r) return [];
  const items: TrajectoryItem[] = [];

  if (includeInputRow) {
    const promptText = String(r.prompt ?? '');
    items.push({
      id: `run:${r.id}:input`,
      runId: r.id,
      turnIndex,
      kind: 'input',
      lane: 'input',
      status: r.status === 'failed' ? 'error' : r.status === 'running' ? 'running' : 'ok',
      preview: singleLinePreview(promptText) || (lang === 'en' ? 'Empty prompt' : '无输入内容'),
      input: promptText,
      timestamp: r.created_at,
      durationMs: 0,
      model: r.model,
      run: r,
      searchText: makeSearchText(['input', 'user', '用户', '输入', r.id, r.task_name, r.model, r.caller_name, promptText]),
    });
  }

  const spans = Array.isArray(node.spans) ? node.spans : [];
  const sortedChildren = (Array.isArray(node.children) ? [...node.children] : [])
    .filter((c) => Boolean(c?.run))
    .sort((a, b) => toEpochMs(a.run.created_at) - toEpochMs(b.run.created_at));
  let childCursor = 0;

  const flushChildrenBefore = (cutoffMs: number) => {
    while (childCursor < sortedChildren.length) {
      const cMs = toEpochMs(sortedChildren[childCursor].run.created_at);
      if (cutoffMs > 0 && cMs > cutoffMs) break;
      items.push(buildSubCallItem(sortedChildren[childCursor], lang));
      childCursor++;
    }
  };

  let sawResponse = false;
  let sawError = false;
  let maxSpanEndMs = 0;
  const seenArtifactKeys = new Set<string>();
  const artItemIdx = new Map<string, number>();

  for (let i = 0; i < spans.length; i++) {
    const sp = spans[i];
    if (!sp) continue;
    const spEndMs = (sp.offset_ms || 0) + (sp.duration_ms || 0);
    if (spEndMs > maxSpanEndMs) maxSpanEndMs = spEndMs;
    const spKind = String(sp.kind ?? '');
    const spStatus: TrajectoryItem['status'] = sp.status === 'error' || spKind === 'error'
      ? 'error'
      : sp.status === 'running'
        ? 'running'
        : 'ok';
    const inTok = metaNumber(sp.meta, 'input_tokens');
    const outTok = metaNumber(sp.meta, 'output_tokens');
    const model = metaString(sp.meta, 'model') || r.model;

    if (spKind === 'queue') {
      continue;
    }

    if (spKind === 'thinking') {
      const thinkOut = String(sp.output ?? '').trim();
      const preview = singleLinePreview(thinkOut) || (lang === 'en' ? 'Model thinking' : '模型思考');
      items.push({
        id: sp.id || `run:${r.id}:think:${i}`,
        runId: r.id,
        kind: 'thinking',
        lane: 'model',
        subKind: 'thinking',
        status: spStatus,
        preview,
        output: thinkOut || String(sp.name ?? ''),
        timestamp: sp.start_at,
        durationMs: sp.duration_ms || 0,
        inputTokens: inTok || undefined,
        outputTokens: outTok || undefined,
        step: sp.step,
        model,
        searchText: makeSearchText(['thinking', '思考', '推理', sp.name, thinkOut, model]),
      });
    } else if (spKind === 'llm_step') {
      const outText = String(sp.output ?? '').trim();
      const prev = items[items.length - 1];
      if (!outText && prev && prev.runId === r.id && prev.kind === 'thinking' && (prev.step === sp.step || !sp.step)) {
        prev.durationMs = (prev.durationMs || 0) + (sp.duration_ms || 0);
        if (inTok > 0) prev.inputTokens = (prev.inputTokens || 0) + inTok;
        if (outTok > 0) prev.outputTokens = (prev.outputTokens || 0) + outTok;
        if (spStatus === 'error') prev.status = 'error';
      } else {
        const isProgress = metaString(sp.meta, 'message_kind') === 'progress' && Boolean(outText);
        const preview = singleLinePreview(outText) || localizeStepLabel(sp, lang);
        items.push({
          id: sp.id || `run:${r.id}:llm:${i}`,
          runId: r.id,
          kind: 'assistant',
          lane: 'model',
          subKind: isProgress ? 'response' : 'llm_step',
          status: spStatus,
          preview,
          output: outText || preview,
          timestamp: sp.start_at,
          durationMs: sp.duration_ms || 0,
          inputTokens: inTok || undefined,
          outputTokens: outTok || undefined,
          step: sp.step,
          model,
          searchText: makeSearchText(['assistant', 'agent', '助手', preview, outText, sp.name, model]),
        });
      }
    } else if (spKind === 'response') {
      if (metaString(sp.meta, 'message_kind') !== 'progress') {
        sawResponse = true;
      }
      const respOut = String(sp.output ?? '').trim() || String(r.content ?? '').trim();
      const preview = singleLinePreview(respOut) || String(sp.name ?? '');
      items.push({
        id: sp.id || `run:${r.id}:resp:${i}`,
        runId: r.id,
        kind: 'assistant',
        lane: 'model',
        subKind: 'response',
        status: spStatus,
        preview,
        output: respOut,
        timestamp: sp.start_at,
        durationMs: sp.duration_ms || 0,
        inputTokens: inTok || undefined,
        outputTokens: outTok || undefined,
        step: sp.step,
        model,
        searchText: makeSearchText(['assistant', 'agent', 'response', '助手', respOut, model]),
      });
    } else if (spKind === 'tool_call') {
      const toolName = String(sp.name || 'tool');
      const rawIn = String(sp.input ?? '');
      const rawOut = String(sp.output ?? '');
      const inPrev = singleLinePreview(rawIn, 120);
      const outPrev = singleLinePreview(rawOut, 150);
      items.push({
        id: sp.id || `run:${r.id}:tool:${i}`,
        runId: r.id,
        kind: 'tool',
        lane: 'tool',
        status: spStatus,
        name: toolName,
        preview: inPrev || outPrev || toolName,
        inputPreview: inPrev,
        outputPreview: outPrev,
        input: rawIn,
        output: rawOut,
        timestamp: sp.start_at,
        durationMs: sp.duration_ms || 0,
        exitCode: sp.exit_code,
        step: sp.step,
        searchText: makeSearchText(['tool', '工具', toolName, toolDisplayName(toolName, lang), rawIn, rawOut, sp.exit_code]),
      });
    } else if (spKind === 'compaction') {
      const summary = String(sp.output ?? '').trim() || String(sp.name ?? '').trim();
      items.push(...makeCompactionPair(sp.id || `run:${r.id}:cmp:${i}`, r.id, summary, sp.start_at, sp.duration_ms || 0, lang));
    } else if (spKind === 'sandbox_boot') {
      const sbTask = metaString(sp.meta, 'sandbox_task');
      const preview = singleLinePreview(sp.name) || (lang === 'en' ? 'Prepare sandbox environment' : '准备执行环境');
      items.push({
        id: sp.id || `run:${r.id}:boot:${i}`,
        runId: r.id,
        kind: 'sandbox',
        lane: 'tool',
        status: spStatus,
        name: sbTask || undefined,
        preview,
        output: sbTask ? `${preview}\n${sbTask}` : preview,
        timestamp: sp.start_at,
        durationMs: sp.duration_ms || 0,
        step: sp.step,
        searchText: makeSearchText(['sandbox', '沙箱', preview, sbTask]),
      });
    } else if (spKind === 'artifact') {
      const rawName = String(sp.name ?? '').replace(/^产出文件:\s*/, '').trim() || String(sp.output ?? '');
      const key = String(sp.output ?? '').trim();
      const downloadPath = metaString(sp.meta, 'download_path');
      const sizeBytes = metaNumber(sp.meta, 'size');
      const dedupKey = key || downloadPath || rawName;
      if (key) seenArtifactKeys.add(key);
      if (rawName) seenArtifactKeys.add(rawName);
      const existingIdx = dedupKey ? artItemIdx.get(dedupKey) : undefined;
      if (existingIdx !== undefined && items[existingIdx]) {
        items[existingIdx].sizeBytes = sizeBytes || items[existingIdx].sizeBytes;
        items[existingIdx].downloadPath = downloadPath || items[existingIdx].downloadPath;
        items[existingIdx].timestamp = sp.start_at || items[existingIdx].timestamp;
      } else {
        if (dedupKey) artItemIdx.set(dedupKey, items.length);
        items.push({
          id: sp.id || `run:${r.id}:art:${i}`,
          runId: r.id,
          kind: 'artifact',
          lane: 'tool',
          status: spStatus,
          name: rawName,
          preview: rawName,
          output: key,
          timestamp: sp.start_at,
          durationMs: sp.duration_ms || 0,
          downloadPath: downloadPath || undefined,
          sizeBytes: sizeBytes || undefined,
          searchText: makeSearchText(['artifact', '产物', rawName, key]),
        });
      }
    } else if (spKind === 'webhook') {
      const url = String(sp.input ?? '');
      const out = String(sp.output ?? '');
      items.push({
        id: sp.id || `run:${r.id}:wh:${i}`,
        runId: r.id,
        kind: 'webhook',
        lane: 'tool',
        status: spStatus,
        name: String(sp.name || 'webhook'),
        preview: singleLinePreview(url || out),
        inputPreview: singleLinePreview(url, 100),
        outputPreview: singleLinePreview(out, 100),
        input: url,
        output: out,
        timestamp: sp.start_at,
        durationMs: sp.duration_ms || 0,
        searchText: makeSearchText(['webhook', '回调', sp.name, url, out]),
      });
    } else if (spKind === 'error') {
      sawError = true;
      const errOut = String(sp.output ?? '').trim() || String(r.error_message ?? '').trim() || String(sp.name ?? '');
      items.push({
        id: sp.id || `run:${r.id}:err:${i}`,
        runId: r.id,
        kind: 'error',
        lane: 'model',
        status: 'error',
        preview: singleLinePreview(errOut),
        output: errOut,
        timestamp: sp.start_at,
        durationMs: sp.duration_ms || 0,
        step: sp.step,
        searchText: makeSearchText(['error', '异常', errOut]),
      });
    }

    const nextSpanStart = i + 1 < spans.length ? toEpochMs(spans[i + 1]?.start_at) : 0;
    if (nextSpanStart > 0) {
      flushChildrenBefore(nextSpanStart);
    }
  }

  flushChildrenBefore(0);

  if (!sawResponse && r.content && r.content.trim()) {
    const resp = r.content.trim();
    const inferredDur = (r.duration_ms ?? 0) > maxSpanEndMs ? (r.duration_ms ?? 0) - maxSpanEndMs : 0;
    items.push({
      id: `run:${r.id}:final-resp`,
      runId: r.id,
      kind: 'assistant',
      lane: 'model',
      subKind: 'response',
      status: r.status === 'failed' ? 'error' : 'ok',
      preview: singleLinePreview(resp),
      output: resp,
      timestamp: r.finished_at || r.created_at,
      durationMs: inferredDur,
      model: r.model,
      searchText: makeSearchText(['assistant', 'agent', 'response', '助手', resp]),
    });
  }

  if (Array.isArray(r.artifacts)) {
    for (const art of r.artifacts) {
      if (!art) continue;
      const dedupKey = art.key || art.filename;
      if (dedupKey && (seenArtifactKeys.has(art.key) || seenArtifactKeys.has(art.filename))) continue;
      if (art.key) seenArtifactKeys.add(art.key);
      items.push({
        id: `run:${r.id}:art:${art.key || art.filename}`,
        runId: r.id,
        kind: 'artifact',
        lane: 'tool',
        status: 'ok',
        name: art.filename,
        preview: art.filename,
        output: art.key,
        timestamp: r.finished_at || r.created_at,
        durationMs: 0,
        downloadPath: art.download_path,
        sizeBytes: art.size,
        searchText: makeSearchText(['artifact', '产物', art.filename, art.key]),
      });
    }
  }

  if (!sawError && r.error_message && r.error_message.trim()) {
    const err = r.error_message.trim();
    items.push({
      id: `run:${r.id}:final-err`,
      runId: r.id,
      kind: 'error',
      lane: 'model',
      status: 'error',
      preview: singleLinePreview(err),
      output: err,
      timestamp: r.finished_at || r.created_at,
      durationMs: 0,
      searchText: makeSearchText(['error', '异常', err]),
    });
  }

  if (r.status === 'running' && !items.some((it) => it.kind !== 'input' && it.status === 'running')) {
    const liveMsg = String(r.step_summary || r.current_step || '').trim() || (lang === 'en' ? 'Processing...' : '正在执行…');
    items.push({
      id: `run:${r.id}:live`,
      runId: r.id,
      kind: 'assistant',
      lane: 'model',
      subKind: 'live',
      status: 'running',
      preview: liveMsg,
      output: liveMsg,
      timestamp: new Date().toISOString(),
      durationMs: 0,
      model: r.model,
      searchText: makeSearchText(['running', '助手', liveMsg]),
    });
  }

  return items;
}

export function buildTrajectoryItems(opts: {
  runs: TraceRunNode[];
  compactionSummary?: string;
  compactedBefore?: string;
  lang: Lang;
}): TrajectoryItem[] {
  const { runs, compactionSummary, compactedBefore, lang } = opts;
  const safeRuns = Array.isArray(runs) ? runs.filter((n) => Boolean(n?.run)) : [];
  const all: TrajectoryItem[] = [];

  for (let i = 0; i < safeRuns.length; i++) {
    all.push(...buildRunItems(safeRuns[i], i + 1, lang, true));
  }

  const hasCompaction = all.some((it) => it.kind === 'compaction');
  const trimmedSummary = String(compactionSummary ?? '').trim();
  if (!hasCompaction && trimmedSummary) {
    const pair = makeCompactionPair('session-compaction', safeRuns[0]?.run?.id || 'session', trimmedSummary, compactedBefore, 0, lang);
    const cutoffMs = toEpochMs(compactedBefore);
    let insertIdx = all.length;
    if (cutoffMs > 0) {
      const idx = all.findIndex((it) => it.kind === 'input' && toEpochMs(it.timestamp) > cutoffMs);
      if (idx >= 0) insertIdx = idx;
    } else if (safeRuns.length > 1) {
      const lastInputIdx = all.map((it) => it.kind).lastIndexOf('input');
      if (lastInputIdx > 0) insertIdx = lastInputIdx;
    }
    all.splice(insertIdx, 0, ...pair);
  }

  return all;
}

function countNodeMetrics(node: TraceRunNode): { toolCalls: number; subCalls: number; tokens: number; cost: number; durationMs: number; currency: string } {
  const r = node?.run;
  let toolCalls = 0;
  let subCalls = 0;
  let tokens = (r?.input_tokens ?? 0) + (r?.output_tokens ?? 0);
  let cost = r?.estimated_cost ?? 0;
  const durationMs = r?.duration_ms ?? 0;
  let currency = r?.cost_currency || '';

  const spanTools = (Array.isArray(node?.spans) ? node.spans : []).filter((s) => s?.kind === 'tool_call').length;
  toolCalls += Math.max(spanTools, r?.tool_call_count ?? 0);

  for (const child of Array.isArray(node?.children) ? node.children : []) {
    subCalls += 1;
    const sub = countNodeMetrics(child);
    toolCalls += sub.toolCalls;
    subCalls += sub.subCalls;
    tokens += sub.tokens;
    cost += sub.cost;
    if (!currency && sub.currency) currency = sub.currency;
  }

  return { toolCalls, subCalls, tokens, cost, durationMs, currency };
}

export function computeTrajectoryStats(runs: TraceRunNode[], overrides?: Partial<TrajectoryStats>): TrajectoryStats {
  const safeRuns = Array.isArray(runs) ? runs.filter((n) => Boolean(n?.run)) : [];
  let totalDurationMs = 0;
  let calls = 0;
  let subCalls = 0;
  let totalTokens = 0;
  let estimatedCost = 0;
  let costCurrency = '';

  for (const node of safeRuns) {
    const m = countNodeMetrics(node);
    totalDurationMs += m.durationMs;
    calls += m.toolCalls;
    subCalls += m.subCalls;
    totalTokens += m.tokens;
    estimatedCost += m.cost;
    if (!costCurrency && m.currency) costCurrency = m.currency;
  }

  return {
    totalDurationMs: overrides?.totalDurationMs ?? totalDurationMs,
    turns: overrides?.turns ?? safeRuns.length,
    calls: overrides?.calls ?? calls,
    subCalls: overrides?.subCalls ?? subCalls,
    totalTokens: overrides?.totalTokens ?? totalTokens,
    estimatedCost: overrides?.estimatedCost ?? estimatedCost,
    costCurrency: overrides?.costCurrency || costCurrency || 'USD',
  };
}

export interface SwimlaneTick {
  leftPx: number;
  label: string;
  align: 'left' | 'center' | 'right';
}

export interface SwimlaneLayout {
  widths: number[];
  gapPx: number;
  totalWidth: number;
  totalTimedMs: number;
  ticks: SwimlaneTick[];
}

function isMilestoneItem(item: TrajectoryItem): boolean {
  return (
    item.kind === 'input'
    || item.kind === 'compaction'
    || item.kind === 'context'
    || item.kind === 'artifact'
    || (item.durationMs || 0) <= 0
  );
}

export function computeSwimlaneLayout(items: TrajectoryItem[], viewportWidth: number, zoom = 1): SwimlaneLayout {
  const gapPx = 2;
  const n = items.length;
  if (n === 0) {
    return { widths: [], gapPx, totalWidth: 0, totalTimedMs: 0, ticks: [] };
  }

  const safeZoom = Math.max(0.25, Math.min(16, zoom || 1));
  const safeViewport = Math.max(240, viewportWidth || 720);
  const milestonePx = Math.round(Math.max(6, Math.min(12, 8 * Math.sqrt(safeZoom))));
  const minTimedPx = Math.round(Math.max(4, Math.min(10, 5 * Math.sqrt(safeZoom))));

  const widths = new Array<number>(n).fill(milestonePx);
  const timedIndices: number[] = [];
  let totalTimedMs = 0;

  for (let i = 0; i < n; i++) {
    if (!isMilestoneItem(items[i])) {
      timedIndices.push(i);
      totalTimedMs += Math.max(1, items[i].durationMs);
    }
  }

  const totalGaps = Math.max(0, n - 1) * gapPx;
  const milestoneCount = n - timedIndices.length;
  const milestoneTotalPx = milestoneCount * milestonePx;

  if (timedIndices.length > 0 && totalTimedMs > 0) {
    const targetTrack = safeViewport * safeZoom;
    const rawBudget = targetTrack - totalGaps - milestoneTotalPx;
    const floorBudget = timedIndices.length * (minTimedPx + 6 * Math.max(safeZoom, 0.5));
    const effectiveBudget = Math.max(rawBudget, floorBudget);

    // Water-filling linear allocation: unclamped steps are strictly proportional to durationMs.
    const remaining = new Set<number>(timedIndices);
    let remBudget = effectiveBudget;
    let remDur = totalTimedMs;

    while (remaining.size > 0 && remDur > 0) {
      const pxPerMs = remBudget / remDur;
      let clampedAny = false;
      for (const idx of Array.from(remaining)) {
        const dur = Math.max(1, items[idx].durationMs);
        if (dur * pxPerMs < minTimedPx) {
          widths[idx] = minTimedPx;
          remaining.delete(idx);
          remBudget -= minTimedPx;
          remDur -= dur;
          clampedAny = true;
        }
      }
      if (!clampedAny) break;
    }

    if (remaining.size > 0 && remDur > 0) {
      const pxPerMs = Math.max(0, remBudget) / remDur;
      for (const idx of remaining) {
        const dur = Math.max(1, items[idx].durationMs);
        widths[idx] = Math.max(minTimedPx, Math.round(dur * pxPerMs * 10) / 10);
      }
    }
  }

  // Compute cumulative time/x segments for an accurate duration ruler.
  const segments: Array<{ x0: number; x1: number; t0: number; t1: number }> = [];
  let x = 0;
  let t = 0;
  for (let i = 0; i < n; i++) {
    const w = widths[i];
    const dur = isMilestoneItem(items[i]) ? 0 : Math.max(1, items[i].durationMs);
    segments.push({ x0: x, x1: x + w, t0: t, t1: t + dur });
    x += w + (i < n - 1 ? gapPx : 0);
    t += dur;
  }
  const totalWidth = Math.max(0, Math.round(x));

  const ticks: SwimlaneTick[] = [];
  if (totalTimedMs > 0 && totalWidth >= 120) {
    const desiredSteps = Math.max(2, Math.min(10, Math.round(totalWidth / 150)));
    const lookupX = (targetMs: number): number => {
      for (const seg of segments) {
        if (seg.t1 > seg.t0 && targetMs >= seg.t0 && targetMs <= seg.t1) {
          const ratio = (targetMs - seg.t0) / (seg.t1 - seg.t0);
          return seg.x0 + ratio * (seg.x1 - seg.x0);
        }
      }
      return targetMs <= 0 ? 0 : totalWidth;
    };

    ticks.push({ leftPx: 0, label: '0ms', align: 'left' });
    let lastPx = 0;
    for (let k = 1; k < desiredSteps; k++) {
      const ms = (totalTimedMs * k) / desiredSteps;
      const px = Math.round(lookupX(ms));
      if (px - lastPx >= 64 && totalWidth - px >= 64) {
        ticks.push({ leftPx: px, label: formatDuration(ms), align: 'center' });
        lastPx = px;
      }
    }
    ticks.push({ leftPx: totalWidth, label: formatDuration(totalTimedMs), align: 'right' });
  }

  return { widths, gapPx, totalWidth, totalTimedMs, ticks };
}
