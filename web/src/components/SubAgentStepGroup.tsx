import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle, Bot, CheckCircle2, ChevronDown, ChevronRight, Clock,
  Download, Eye, FileText, GitBranch, Loader2, Network, Users,
} from 'lucide-react';
import { artifactDownloadURL, hubAPI } from '../lib/api';
import { formatBytes, toolDisplayName } from '../lib/format';
import { useI18n, type Lang, type TranslateFn } from '../lib/i18n';
import type { AgentRunRecord, ArtifactInfo, TranscriptStep } from '../types/api';
import { MarkdownView } from './MarkdownView';
import { Badge, Btn, type Tone } from './ui';

export interface SubAgentDelegation {
  id: string;
  target: string;
  workerTask?: string;
  template?: string;
  runID?: string;
  prompt: string;
  async: boolean;
  status: 'running' | 'completed' | 'failed';
  content: string;
  error?: string;
  durationMs?: number;
  lastStep?: string;
  checkCount: number;
  artifacts: ArtifactInfo[];
  rawCall?: string;
  rawResult?: string;
}

export type TurnStepBlock =
  | { kind: 'step'; step: TranscriptStep; index: number }
  | { kind: 'collab_util'; id: string; tool: string; call?: TranscriptStep; result?: TranscriptStep }
  | { kind: 'subagents'; id: string; items: SubAgentDelegation[] };

const COLLAB_UTIL_TOOLS = new Set(['hub_list_agents', 'hub_board_post', 'hub_board_read', 'hub_fetch_artifact']);

function safeParseObj(raw?: string): Record<string, unknown> | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed.startsWith('{')) return null;
  try {
    const parsed = JSON.parse(trimmed);
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

function asStr(v: unknown): string {
  return typeof v === 'string' ? v.trim() : '';
}

function asNum(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

function asArtifacts(v: unknown): ArtifactInfo[] {
  if (!Array.isArray(v)) return [];
  return v.filter((x): x is ArtifactInfo => Boolean(x && typeof x === 'object' && typeof (x as ArtifactInfo).filename === 'string'));
}

function formatDur(ms?: number): string {
  if (!ms || ms <= 0) return '';
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`;
}

export function groupTurnSteps(steps: TranscriptStep[]): TurnStepBlock[] {
  const blocks: TurnStepBlock[] = [];
  const byRunID = new Map<string, SubAgentDelegation>();
  const pendingCalls: SubAgentDelegation[] = [];
  const pendingUtilByTool = new Map<string, Extract<TurnStepBlock, { kind: 'collab_util' }>>();
  const pendingCheckRunIDs: string[] = [];

  const ensureSubagentBlock = (idx: number): SubAgentDelegation[] => {
    const last = blocks[blocks.length - 1];
    if (last && last.kind === 'subagents') return last.items;
    const next: Extract<TurnStepBlock, { kind: 'subagents' }> = { kind: 'subagents', id: `subgrp-${idx}`, items: [] };
    blocks.push(next);
    return next.items;
  };

  const applyResultToItem = (item: SubAgentDelegation, st: TranscriptStep, isCheck: boolean) => {
    const parsed = safeParseObj(st.content);
    const exitCode = st.exit_code ?? 0;
    if (isCheck) item.checkCount += 1;
    item.rawResult = st.content || item.rawResult;
    if (parsed) {
      const rid = asStr(parsed.run_id);
      if (rid) {
        item.runID = rid;
        byRunID.set(rid, item);
      }
      const targetName = asStr(parsed.target_agent_name) || asStr(parsed.worker_task) || asStr(parsed.target_agent_id);
      if (targetName) item.target = targetName;
      if (asStr(parsed.worker_task)) item.workerTask = asStr(parsed.worker_task);
      if (asStr(parsed.template)) item.template = asStr(parsed.template);
      if (asStr(parsed.last_step)) item.lastStep = asStr(parsed.last_step);
      const dur = asNum(parsed.duration_ms) ?? (asNum(parsed.elapsed_seconds) ? (asNum(parsed.elapsed_seconds)! * 1000) : undefined) ?? st.duration_ms;
      if (dur && dur > 0) item.durationMs = dur;
      const content = asStr(parsed.content);
      if (content) item.content = content;
      const errText = asStr(parsed.error);
      if (errText) item.error = errText;
      const arts = asArtifacts(parsed.artifacts);
      if (arts.length) item.artifacts = arts;

      const status = asStr(parsed.status).toLowerCase();
      if (exitCode !== 0 || status === 'failed' || status === 'canceled' || status === 'error') {
        item.status = 'failed';
        if (!item.error) item.error = asStr(parsed.content) || st.content || 'Sub-agent execution failed';
      } else if (status === 'running' || status === 'queued' || status === 'pending') {
        item.status = 'running';
      } else {
        item.status = 'completed';
      }
      return;
    }
    if (st.duration_ms && st.duration_ms > 0) item.durationMs = st.duration_ms;
    if (exitCode !== 0) {
      item.status = 'failed';
      item.error = st.content || 'Sub-agent execution failed';
    } else {
      item.status = 'completed';
      if (st.content) item.content = st.content;
    }
  };

  for (let i = 0; i < steps.length; i++) {
    const st = steps[i];
    const tool = (st.tool || '').trim();

    if (tool === 'hub_call_agent') {
      if (st.kind === 'tool_call') {
        const args = safeParseObj(st.input);
        const target = asStr(args?.target_agent_id) || asStr(args?.task_name) || asStr(args?.target_template) || 'sub-agent';
        const item: SubAgentDelegation = {
          id: `sub-${i}`,
          target,
          template: asStr(args?.target_template) || undefined,
          runID: asStr(st.child_run_id) || undefined,
          prompt: asStr(args?.prompt),
          async: Boolean(args?.async),
          status: 'running',
          content: '',
          checkCount: 0,
          artifacts: [],
          rawCall: st.input,
        };
        if (item.runID) byRunID.set(item.runID, item);
        ensureSubagentBlock(i).push(item);
        pendingCalls.push(item);
        continue;
      }
      if (st.kind === 'tool_result') {
        const parsed = safeParseObj(st.content);
        const rid = asStr(parsed?.run_id);
        const resTarget = asStr(parsed?.worker_task) || asStr(parsed?.target_agent_id) || asStr(parsed?.target_agent_name) || asStr(parsed?.template);
        let item = rid ? byRunID.get(rid) : undefined;
        if (!item && resTarget) {
          const idx = pendingCalls.findIndex((c) => c.target === resTarget || c.template === resTarget);
          if (idx >= 0) item = pendingCalls.splice(idx, 1)[0];
        }
        if (!item) item = pendingCalls.shift();
        if (!item) {
          item = {
            id: `sub-${i}`,
            target: asStr(parsed?.target_agent_name) || asStr(parsed?.worker_task) || 'sub-agent',
            prompt: '',
            async: false,
            status: 'completed',
            content: '',
            checkCount: 0,
            artifacts: [],
          };
          ensureSubagentBlock(i).push(item);
        }
        applyResultToItem(item, st, false);
        continue;
      }
    }

    if (tool === 'hub_check_run') {
      if (st.kind === 'tool_call') {
        const args = safeParseObj(st.input);
        const qRid = asStr(args?.run_id);
        if (qRid) pendingCheckRunIDs.push(qRid);
        if ((qRid && byRunID.has(qRid)) || byRunID.size > 0) {
          continue;
        }
      }
      if (st.kind === 'tool_result') {
        const parsed = safeParseObj(st.content);
        const queuedRid = pendingCheckRunIDs.shift() || '';
        const rid = asStr(parsed?.run_id) || queuedRid;
        const matched = rid ? byRunID.get(rid) : undefined;
        if (matched) {
          applyResultToItem(matched, st, true);
          continue;
        }
      }
    }

    if (COLLAB_UTIL_TOOLS.has(tool)) {
      if (st.kind === 'tool_call') {
        const block: Extract<TurnStepBlock, { kind: 'collab_util' }> = { kind: 'collab_util', id: `cu-${i}`, tool, call: st };
        blocks.push(block);
        pendingUtilByTool.set(tool, block);
        continue;
      }
      if (st.kind === 'tool_result') {
        const open = pendingUtilByTool.get(tool);
        if (open && !open.result) {
          open.result = st;
          pendingUtilByTool.delete(tool);
          continue;
        }
        blocks.push({ kind: 'collab_util', id: `cu-${i}`, tool, result: st });
        continue;
      }
    }

    blocks.push({ kind: 'step', step: st, index: i });
  }

  return blocks;
}

const MAX_CHILD_RUN_CACHE = 128;
const childRunCache = new Map<string, AgentRunRecord>();

function cacheChildRun(runID: string, run: AgentRunRecord) {
  if (childRunCache.size >= MAX_CHILD_RUN_CACHE) {
    const oldest = childRunCache.keys().next().value;
    if (oldest) childRunCache.delete(oldest);
  }
  childRunCache.set(runID, run);
}

function stepMeta(st: TranscriptStep, lang: Lang, t: TranslateFn): { tone: Tone; tag: string; title: string; right: string; raw: string } {
  const raw = (st.kind === 'tool_call' ? st.input : st.content) || '';
  const dur = formatDur(st.duration_ms);
  const toolLabel = toolDisplayName(st.tool, lang);
  if (st.kind === 'thinking') return { tone: 'violet', tag: t('思考', 'Think'), title: st.summary || t('思考过程', 'Thinking'), right: t('{n} 字', '{n} chars', { n: raw.length }), raw };
  const isWebSearch = st.tool === 'web_search';
  if (st.kind === 'tool_call') {
    if (isWebSearch) {
      let query = '';
      try { query = String((JSON.parse(raw) as { query?: string }).query || ''); } catch { /* raw text */ }
      return { tone: 'indigo', tag: t('联网搜索', 'Web Search'), title: st.summary || (query ? t('搜索：{q}', 'Search: {q}', { q: query }) : t('联网搜索', 'Web Search')), right: t('查询', 'Query'), raw };
    }
    return { tone: 'blue', tag: t('工具', 'Tool'), title: st.summary || t('调用 {tool}', 'Call {tool}', { tool: toolLabel }), right: t('参数', 'Args'), raw };
  }
  const ok = (st.exit_code ?? 0) === 0;
  if (isWebSearch) {
    const srcCount = raw ? raw.split('\n').filter((l) => /^\[\d+\]\s/.test(l)).length : 0;
    return { tone: ok ? 'emerald' : 'amber', tag: ok ? t('搜索结果', 'Sources') : t('异常', 'Error'), title: st.summary || (srcCount > 0 ? t('联网搜索返回 {n} 条来源', 'Web search returned {n} sources', { n: srcCount }) : t('联网搜索结果', 'Web Search Result')), right: ok ? (dur || (srcCount > 0 ? `${srcCount}` : 'ok')) : `exit ${st.exit_code ?? 0}`, raw };
  }
  return { tone: ok ? 'emerald' : 'amber', tag: ok ? t('完成', 'Done') : t('异常', 'Error'), title: st.summary || t('{tool} 结果', '{tool} Result', { tool: toolLabel }), right: dur ? `${dur} · exit ${st.exit_code ?? 0}` : `exit ${st.exit_code ?? 0}`, raw };
}

export function TranscriptStepRow({
  step: st,
  embedded = false,
}: {
  step: TranscriptStep;
  embedded?: boolean;
}) {
  const { lang, t } = useI18n();
  const { tone, tag, title, right, raw } = stepMeta(st, lang, t);
  const body = raw.length > 24000
    ? `${raw.slice(0, 24000)}\n\n${t('... 已截断，仅显示前 24,000 字符', '... truncated, showing first 24,000 characters')}`
    : raw;
  return (
    <details
      className={`overflow-hidden rounded-lg bg-zinc-50 dark:bg-[#0D1017] ${
        embedded ? '' : 'border border-zinc-200 dark:border-zinc-800'
      }`}
    >
      <summary className="flex cursor-pointer list-none items-center justify-between gap-2 px-3 py-2 text-xs select-none hover:bg-zinc-100 dark:hover:bg-zinc-900">
        <span className="flex min-w-0 items-center gap-2 truncate">
          {st.step ? <span className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">#{st.step}</span> : null}
          <Badge tone={tone}>{tag}</Badge>
          <span className="truncate font-medium text-zinc-700 dark:text-zinc-200">{title}</span>
        </span>
        <span className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{right}</span>
      </summary>
      {body && (
        <pre
          className={`max-h-60 overflow-auto border-t p-3 font-mono text-xs whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-zinc-700 dark:border-zinc-800 dark:text-zinc-300 ${
            embedded
              ? 'border-zinc-200 bg-zinc-50 dark:bg-[#0D1017]'
              : 'border-zinc-200 bg-white dark:bg-[#0D1017]'
          }`}
        >
          {body}
        </pre>
      )}
    </details>
  );
}

interface LiveSubAgentState {
  content: string;
  currentStep: string;
  steps: TranscriptStep[];
  artifacts: ArtifactInfo[];
  error: string;
  done: boolean;
}

function SubAgentItemRow({
  item,
  single = false,
  depth = 0,
  onCopy,
  onPreviewArtifact,
  onInspectTrace,
}: {
  item: SubAgentDelegation;
  single?: boolean;
  depth?: number;
  onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onInspectTrace?: (runID: string) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [promptExpanded, setPromptExpanded] = useState(false);
  const userToggledRef = useRef(false);
  const liveOutputRef = useRef<HTMLDivElement>(null);
  const liveOutputStickRef = useRef(true);
  const [loadedRun, setLoadedRun] = useState<AgentRunRecord | null>(() => (item.runID ? childRunCache.get(item.runID) ?? null : null));
  const [loadingRun, setLoadingRun] = useState(false);
  const [live, setLive] = useState<LiveSubAgentState>({
    content: '',
    currentStep: '',
    steps: [],
    artifacts: [],
    error: '',
    done: false,
  });

  const liveRunID = item.status === 'running' ? item.runID : undefined;
  useEffect(() => {
    if (!liveRunID) return;
    const ac = new AbortController();
    liveOutputStickRef.current = true;
    setLive({ content: '', currentStep: '', steps: [], artifacts: [], error: '', done: false });

    void hubAPI.streamRun(liveRunID, 0, (type, ev) => {
      if (type === 'thinking') {
        const chunk = ev.content || '';
        setLive((prev) => {
          const steps = [...prev.steps];
          if (steps.length && steps[steps.length - 1].kind === 'thinking' && (!ev.step || steps[steps.length - 1].step === ev.step)) {
            steps[steps.length - 1] = { ...steps[steps.length - 1], content: (steps[steps.length - 1].content || '') + chunk };
          } else {
            steps.push({ kind: 'thinking', step: ev.step, summary: ev.summary, content: chunk });
          }
          return { ...prev, steps, currentStep: t('思考中…', 'Thinking...') };
        });
        return;
      }
      if (type === 'tool_call') {
        setLive((prev) => {
          const steps = [...prev.steps];
          const pre = prev.content.trim();
          if (pre) {
            steps.push({ kind: 'thinking', step: ev.step, summary: t('步骤说明 · {n} 字', 'Step note · {n} chars', { n: pre.length }), content: pre });
          }
          steps.push({ kind: 'tool_call', step: ev.step, tool: ev.tool, summary: ev.summary, input: ev.tool_input || '' });
          return {
            ...prev,
            content: pre ? '' : prev.content,
            steps,
            currentStep: ev.summary || t('调用 {tool}', 'Calling {tool}', { tool: toolDisplayName(ev.tool) }),
          };
        });
        return;
      }
      if (type === 'tool_result') {
        setLive((prev) => ({
          ...prev,
          steps: [
            ...prev.steps,
            {
              kind: 'tool_result',
              step: ev.step,
              tool: ev.tool,
              summary: ev.summary,
              content: ev.content || '',
              exit_code: ev.exit_code ?? 0,
              duration_ms: ev.duration_ms,
            },
          ],
          currentStep: ev.summary || prev.currentStep,
        }));
        return;
      }
      if (type === 'artifact' && ev.artifact) {
        const nextArt = ev.artifact;
        setLive((prev) => {
          const idx = prev.artifacts.findIndex((a) => (nextArt.key && a.key === nextArt.key) || (!nextArt.key && nextArt.download_path && a.download_path === nextArt.download_path));
          const artifacts = idx >= 0 ? prev.artifacts.map((a, i) => (i === idx ? nextArt : a)) : [...prev.artifacts, nextArt];
          return { ...prev, artifacts };
        });
        return;
      }
      if (type === 'status') {
        if (ev.phase === 'subagent_start') {
          const childRunID = typeof ev.meta?.child_run_id === 'string' ? ev.meta.child_run_id.trim() : '';
          const workerTask = typeof ev.meta?.worker_task === 'string' ? ev.meta.worker_task.trim() : '';
          const targetName = typeof ev.meta?.target_agent_name === 'string' ? ev.meta.target_agent_name.trim() : '';
          const targetID = typeof ev.meta?.target_agent_id === 'string' ? ev.meta.target_agent_id.trim() : '';
          const tpl = typeof ev.meta?.template === 'string' ? ev.meta.template.trim() : '';
          if (childRunID) {
            setLive((prev) => {
              const steps = [...prev.steps];
              let matchIdx = -1;
              for (let i = steps.length - 1; i >= 0; i--) {
                const st = steps[i];
                if (st.kind !== 'tool_call' || st.tool !== 'hub_call_agent' || st.child_run_id) continue;
                const rawIn = st.input || '';
                if ((workerTask && rawIn.includes(workerTask)) || (targetID && rawIn.includes(targetID)) || (targetName && rawIn.includes(targetName)) || (tpl && rawIn.includes(tpl))) {
                  matchIdx = i;
                  break;
                }
                if (matchIdx < 0) matchIdx = i;
              }
              if (matchIdx < 0) return prev;
              steps[matchIdx] = { ...steps[matchIdx], child_run_id: childRunID };
              return { ...prev, steps };
            });
          }
        }
        if (ev.phase !== 'llm_step') {
          const msg = ev.summary || ev.message || ev.content || '';
          if (msg) setLive((prev) => ({ ...prev, currentStep: msg }));
        }
        return;
      }
      if (type === 'delta') {
        const chunk = ev.content || '';
        if (!chunk) return;
        setLive((prev) => ({
          ...prev,
          content: prev.content + chunk,
          currentStep: t('正在输出…', 'Responding...'),
        }));
        if (!userToggledRef.current) setOpen(true);
        return;
      }
      if (type === 'error') {
        setLive((prev) => ({ ...prev, error: ev.error || t('执行失败', 'Execution failed'), done: true }));
        return;
      }
      if (type === 'done') {
        setLive((prev) => ({ ...prev, done: true, currentStep: '' }));
      }
    }, ac.signal).catch(() => { /* ignore abort or disconnect */ });

    return () => { ac.abort(); };
  }, [liveRunID, t]);

  useEffect(() => {
    const el = liveOutputRef.current;
    if (open && el && liveOutputStickRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [open, live.content]);

  const effectiveError = item.error || live.error || loadedRun?.error_message || '';
  const effectiveStatus = item.status === 'running' && live.done ? (effectiveError ? 'failed' : 'completed') : item.status;

  useEffect(() => {
    if (!open || !item.runID || effectiveStatus === 'running') return;
    const cached = childRunCache.get(item.runID);
    if (cached) {
      setLoadedRun(cached);
      return;
    }
    let alive = true;
    setLoadingRun(true);
    hubAPI.getRun(item.runID)
      .then((run) => {
        if (!alive || !run) return;
        cacheChildRun(item.runID!, run);
        setLoadedRun(run);
      })
      .catch(() => { /* fallback to parent result summary */ })
      .finally(() => { if (alive) setLoadingRun(false); });
    return () => { alive = false; };
  }, [open, item.runID, effectiveStatus]);

  const effectiveSteps = useMemo(() => {
    if (loadedRun?.steps?.length) return loadedRun.steps;
    return live.steps;
  }, [loadedRun?.steps, live.steps]);
  const stepBlocks = useMemo(() => groupTurnSteps(effectiveSteps), [effectiveSteps]);
  const effectiveContent = item.content || loadedRun?.content || live.content;
  const effectiveArtifacts = item.artifacts.length
    ? item.artifacts
    : (loadedRun?.artifacts?.length ? loadedRun.artifacts : live.artifacts);
  const activeStep = effectiveStatus === 'running' ? (live.currentStep || item.lastStep || '') : '';
  const dur = formatDur(item.durationMs || loadedRun?.duration_ms);
  const isLongPrompt = item.prompt.length > 140 || item.prompt.includes('\n');

  return (
    <div className="min-w-0">
      <div
        className={`flex items-start justify-between gap-2 transition ${
          single
            ? 'px-3 py-2 hover:bg-zinc-100/80 dark:hover:bg-zinc-900'
            : 'px-3.5 py-2.5 hover:bg-zinc-50/70 dark:hover:bg-zinc-800/40'
        }`}
      >
        <button
          type="button"
          onClick={() => { userToggledRef.current = true; setOpen((v) => !v); }}
          className="flex min-w-0 flex-1 items-start gap-2 rounded-md text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40"
        >
          <span className="mt-0.5 text-zinc-400 dark:text-zinc-500">
            {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
          </span>
          {!single && <Bot className="mt-0.5 h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />}
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              {single && <Badge tone="indigo">{t('子智能体', 'Sub-Agent')}</Badge>}
              <span className="truncate font-semibold text-zinc-900 dark:text-zinc-100">{item.target}</span>
              {item.template && item.template !== item.target && <Badge mono>{item.template}</Badge>}
              <Badge tone={effectiveStatus === 'completed' ? 'emerald' : effectiveStatus === 'failed' ? 'red' : 'indigo'}>
                {effectiveStatus === 'running' && <Loader2 className="h-2.5 w-2.5 animate-spin" />}
                {effectiveStatus === 'completed'
                  ? t('已完成', 'Done')
                  : effectiveStatus === 'failed'
                    ? t('失败', 'Failed')
                    : t('执行中', 'Running')}
              </Badge>
              {item.checkCount > 0 && (
                <span className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('轮询 {n} 次', '{n} checks', { n: item.checkCount })}</span>
              )}
            </div>
            {!open && item.prompt && (
              <div className="mt-0.5 truncate text-[11.5px] text-zinc-500 dark:text-zinc-400">{item.prompt}</div>
            )}
            {!open && activeStep && (
              <div className="mt-0.5 truncate text-[11px] text-indigo-600 dark:text-indigo-400">{activeStep}</div>
            )}
          </div>
        </button>

        <div className="flex shrink-0 items-center gap-1.5">
          {dur && (
            <span className="inline-flex items-center gap-1 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
              <Clock className="h-3 w-3" /> {dur}
            </span>
          )}
          {item.runID && onInspectTrace && (
            <Btn size="xs" variant="ghost" onClick={() => onInspectTrace(item.runID!)}>
              <GitBranch className="h-3 w-3" /> {t('轨迹', 'Trace')}
            </Btn>
          )}
        </div>
      </div>

      {open && (
        <div
          className="space-y-2.5 border-t border-zinc-200 bg-white px-3.5 py-3 text-xs dark:border-zinc-800 dark:bg-[#151822]"
        >
          {item.prompt && (
            <div className="space-y-1">
              <div className="flex items-center justify-between gap-2 text-[11px] font-medium text-zinc-500 dark:text-zinc-400">
                <span>{t('委派任务', 'Delegated Task')}</span>
                {isLongPrompt && (
                  <button
                    type="button"
                    onClick={() => setPromptExpanded((v) => !v)}
                    className="rounded px-1 text-[11px] font-medium text-indigo-600 hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:text-indigo-400"
                  >
                    {promptExpanded ? t('收起', 'Collapse') : t('展开全部', 'Expand')}
                  </button>
                )}
              </div>
              <div
                className={`rounded-lg bg-zinc-50 px-3 py-2 whitespace-pre-wrap break-words text-zinc-700 dark:bg-[#0D1017] dark:text-zinc-300 ${
                  promptExpanded ? 'max-h-48 overflow-y-auto' : 'line-clamp-2'
                }`}
              >
                {item.prompt}
              </div>
            </div>
          )}

          {loadingRun && !stepBlocks.length && (
            <div className="inline-flex items-center gap-1.5 text-[11px] text-zinc-500 dark:text-zinc-400">
              <Loader2 className="h-3 w-3 animate-spin" />
              <span>{t('正在加载执行步骤…', 'Loading execution steps...')}</span>
            </div>
          )}

          {stepBlocks.length > 0 && (
            <div className="space-y-2">
              {stepBlocks.map((blk) => {
                if (blk.kind === 'subagents') {
                  if (depth >= 4) {
                    return blk.items.map((sub) => (
                      <TranscriptStepRow
                        key={sub.id}
                        embedded
                        step={{ kind: 'tool_result', tool: 'hub_call_agent', summary: sub.target, content: sub.content || sub.error || '', duration_ms: sub.durationMs, exit_code: sub.status === 'failed' ? 1 : 0 }}
                      />
                    ));
                  }
                  return (
                    <SubAgentDelegationCard
                      key={blk.id}
                      items={blk.items}
                      embedded
                      depth={depth + 1}
                      onCopy={onCopy}
                      onPreviewArtifact={onPreviewArtifact}
                      onInspectTrace={onInspectTrace}
                    />
                  );
                }
                if (blk.kind === 'collab_util') {
                  return <CollabUtilStepRow key={blk.id} tool={blk.tool} call={blk.call} result={blk.result} embedded />;
                }
                return <TranscriptStepRow key={`sub-st-${blk.index}`} step={blk.step} embedded />;
              })}
            </div>
          )}

          {effectiveStatus === 'running' && activeStep && (
            <div className="inline-flex items-center gap-1.5 text-[11px] text-indigo-600 dark:text-indigo-400">
              <Loader2 className="h-3 w-3 animate-spin" />
              <span>{activeStep}</span>
            </div>
          )}

          {effectiveError && (
            <div className="rounded-lg bg-red-50 px-3 py-2 text-red-700 dark:bg-red-950/30 dark:text-red-300">
              {effectiveError}
            </div>
          )}

          {effectiveContent && (
            <div
              ref={liveOutputRef}
              onScroll={() => {
                const el = liveOutputRef.current;
                if (el) liveOutputStickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48;
              }}
              className={effectiveStatus === 'running' ? 'max-h-80 overflow-y-auto pt-0.5' : 'pt-0.5'}
            >
              <MarkdownView content={effectiveContent} onCopy={onCopy} />
            </div>
          )}

          {effectiveArtifacts.length > 0 && (
            <div className="space-y-1.5">
              {effectiveArtifacts.map((a) => (
                <div key={a.key || a.filename} className="flex items-center justify-between gap-2 rounded-lg border border-indigo-200/80 bg-indigo-50/70 px-3 py-2 dark:border-indigo-500/30 dark:bg-indigo-500/10">
                  <span className="flex min-w-0 items-center gap-2">
                    <FileText className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />
                    <span className="truncate font-medium text-zinc-800 dark:text-zinc-100">{a.filename}</span>
                    <span className="text-[11px] text-zinc-500 dark:text-zinc-400">{formatBytes(a.size)}</span>
                  </span>
                  <span className="flex shrink-0 items-center gap-1.5">
                    <Btn size="xs" onClick={() => onPreviewArtifact({ key: a.key, filename: a.filename, downloadPath: a.download_path })}><Eye className="h-3 w-3" /> {t('预览', 'Preview')}</Btn>
                    <a href={artifactDownloadURL(a.download_path)} download className="inline-flex items-center gap-1 rounded-md border border-indigo-200/80 bg-white px-2.5 py-1 text-xs font-medium text-indigo-700 hover:bg-indigo-50 dark:border-indigo-500/30 dark:bg-[#151822] dark:text-indigo-300 dark:hover:bg-indigo-500/20">
                      <Download className="h-3 w-3" /> {t('下载', 'Download')}
                    </a>
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function SubAgentDelegationCard({
  items,
  embedded = false,
  depth = 0,
  onCopy,
  onPreviewArtifact,
  onInspectTrace,
}: {
  items: SubAgentDelegation[];
  embedded?: boolean;
  depth?: number;
  onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onInspectTrace?: (runID: string) => void;
}) {
  const { t } = useI18n();
  const [groupOpen, setGroupOpen] = useState(true);

  if (items.length === 1) {
    return (
      <div
        className={`overflow-hidden rounded-lg bg-zinc-50 dark:bg-[#0D1017] ${
          embedded ? '' : 'border border-zinc-200 dark:border-zinc-800'
        }`}
      >
        <SubAgentItemRow
          item={items[0]}
          single
          depth={depth}
          onCopy={onCopy}
          onPreviewArtifact={onPreviewArtifact}
          onInspectTrace={onInspectTrace}
        />
      </div>
    );
  }

  const completedCnt = items.filter((x) => x.status === 'completed').length;
  const failedCnt = items.filter((x) => x.status === 'failed').length;
  const runningCnt = items.filter((x) => x.status === 'running').length;

  return (
    <div
      className={`overflow-hidden rounded-lg bg-zinc-50 dark:bg-[#0D1017] ${
        embedded ? '' : 'border border-zinc-200 dark:border-zinc-800'
      }`}
    >
      <button
        type="button"
        onClick={() => setGroupOpen((v) => !v)}
        className="flex w-full flex-wrap items-center justify-between gap-2 px-3 py-2 text-left text-xs transition hover:bg-zinc-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-500/40 dark:hover:bg-zinc-900"
      >
        <span className="inline-flex items-center gap-2 font-medium text-zinc-800 dark:text-zinc-100">
          {groupOpen ? <ChevronDown className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" /> : <ChevronRight className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />}
          <Network className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
          <span>{t('子智能体委派', 'Sub-Agent Delegations')}</span>
          <Badge mono>{items.length}</Badge>
        </span>
        <span className="flex flex-wrap items-center gap-1.5">
          {runningCnt > 0 && (
            <Badge tone="indigo">
              <Loader2 className="h-3 w-3 animate-spin" /> {t('执行中 {n}', '{n} running', { n: runningCnt })}
            </Badge>
          )}
          {completedCnt > 0 && (
            <Badge tone="emerald">
              <CheckCircle2 className="h-3 w-3" /> {t('已完成 {done}/{all}', '{done}/{all} done', { done: completedCnt, all: items.length })}
            </Badge>
          )}
          {failedCnt > 0 && (
            <Badge tone="red">
              <AlertCircle className="h-3 w-3" /> {t('失败 {n}', '{n} failed', { n: failedCnt })}
            </Badge>
          )}
        </span>
      </button>

      {groupOpen && (
        <div className="divide-y divide-zinc-200 border-t border-zinc-200 bg-white dark:divide-zinc-800 dark:border-zinc-800 dark:bg-[#151822]">
          {items.map((item) => (
            <SubAgentItemRow
              key={item.id}
              item={item}
              depth={depth}
              onCopy={onCopy}
              onPreviewArtifact={onPreviewArtifact}
              onInspectTrace={onInspectTrace}
            />
          ))}
        </div>
      )}
    </div>
  );
}

export function CollabUtilStepRow({ tool, call, result, embedded = false }: { tool: string; call?: TranscriptStep; result?: TranscriptStep; embedded?: boolean }) {
  const { t } = useI18n();
  const labelMap: Record<string, string> = {
    hub_list_agents: t('发现协作智能体', 'Discover collaborator agents'),
    hub_board_post: t('同步消息到团队协作板', 'Post update to team board'),
    hub_board_read: t('读取团队协作板', 'Read team board'),
    hub_fetch_artifact: t('拉取协作产物', 'Fetch shared artifact'),
  };
  const ok = !result || (result.exit_code ?? 0) === 0;
  const dur = formatDur(result?.duration_ms);
  const raw = [call?.input && `Input:\n${call.input}`, result?.content && `Output:\n${result.content}`].filter(Boolean).join('\n\n');
  return (
    <details
      className={`overflow-hidden rounded-lg bg-zinc-50 dark:bg-[#0D1017] ${
        embedded ? '' : 'border border-zinc-200 dark:border-zinc-800'
      }`}
    >
      <summary className="flex cursor-pointer list-none items-center justify-between gap-2 px-3 py-2 text-xs select-none hover:bg-zinc-100 dark:hover:bg-zinc-900">
        <span className="flex min-w-0 items-center gap-2 truncate">
          <Users className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
          <Badge tone={result ? (ok ? 'emerald' : 'amber') : 'indigo'}>{t('协作', 'Collab')}</Badge>
          <span className="truncate font-medium text-zinc-700 dark:text-zinc-200">{call?.summary || labelMap[tool] || tool}</span>
        </span>
        <span className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
          {result ? (dur || (ok ? 'ok' : `exit ${result.exit_code ?? 1}`)) : t('执行中', 'running')}
        </span>
      </summary>
      {raw && (
        <pre
          className={`max-h-52 overflow-auto border-t p-3 font-mono text-[11px] whitespace-pre-wrap break-words text-zinc-700 dark:border-zinc-800 dark:text-zinc-300 ${
            embedded
              ? 'border-zinc-200 bg-zinc-50 dark:bg-[#0D1017]'
              : 'border-zinc-200 bg-white dark:bg-[#0D1017]'
          }`}
        >
          {raw.length > 16000 ? `${raw.slice(0, 16000)}\n...` : raw}
        </pre>
      )}
    </details>
  );
}
