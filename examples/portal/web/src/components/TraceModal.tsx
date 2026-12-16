import { useEffect, useState } from 'react';
import { AlertCircle, Box, Brain, Check, ChevronDown, ChevronRight, Clock, Coins, Copy, GitBranch, MessageSquare, Sparkles, Wrench } from 'lucide-react';
import { portalAPI } from '../lib/api';
import type { PortalRunTraceDetail, PortalTraceRunNode, PortalTraceSpan } from '../types';
import { ArtifactLinks, Badge, cx, formatCost, formatDuration, formatTime, formatTokens, Loading, Overlay, sourceMeta, statusMeta } from './ui';

export { formatCost, formatDuration, formatTime, formatTokens, sourceMeta, statusMeta };

const SPAN_VIS: Record<string, [string, string, typeof Clock]> = {
  error: ['bg-red-500', 'text-red-600 dark:text-red-400', AlertCircle], queue: ['bg-slate-400 dark:bg-zinc-500', 'text-slate-500 dark:text-zinc-400', Clock],
  thinking: ['bg-violet-500', 'text-violet-600 dark:text-violet-400', Brain], tool_call: ['bg-amber-500', 'text-amber-600 dark:text-amber-400', Wrench],
  response: ['bg-blue-500', 'text-blue-600 dark:text-blue-400', Sparkles], artifact: ['bg-emerald-500', 'text-emerald-600 dark:text-emerald-400', Box],
};
const CopyBtn = ({ text, copied, onCopy, label, title }: { text: string; copied: string; onCopy: (t: string) => void; label?: string; title?: string }) => (
  <button type="button" onClick={() => onCopy(text)} title={title} className="inline-flex items-center gap-1 text-[10.5px] text-slate-400 hover:text-slate-700 dark:hover:text-zinc-200">
    {copied === text ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}{label}
  </button>
);

function TraceNodeCard({ node, depth, focusRunID, copied, onCopy, onOpenAssistant }: {
  node: PortalTraceRunNode; depth: number; focusRunID: string; copied: string; onCopy: (t: string) => void; onOpenAssistant?: (id: string) => void;
}) {
  const [expanded, setExpanded] = useState(true);
  const [openSpans, setOpenSpans] = useState<Record<string, boolean>>({});
  const [showIO, setShowIO] = useState(node.run.id === focusRunID || depth === 0);
  const r = node.run, spans = node.spans || [], tok = (r.input_tokens ?? 0) + (r.output_tokens ?? 0);
  const totalMs = Math.max(r.duration_ms || 0, ...spans.map((s) => (s.offset_ms || 0) + Math.max(s.duration_ms || 0, 1)), 1);

  return (
    <div className={depth > 0 ? 'ml-4 border-l-2 border-slate-200 pl-3.5 dark:border-zinc-800' : ''}>
      <div className={`rounded-2xl border transition ${r.id === focusRunID ? 'border-blue-300 bg-white shadow-xs dark:border-blue-500/40 dark:bg-zinc-900' : 'border-slate-200 bg-white dark:border-zinc-800 dark:bg-zinc-900/80'}`}>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 px-4 py-3 dark:border-zinc-800/80">
          <div className="flex min-w-0 items-center gap-2">
            <button type="button" onClick={() => setExpanded((v) => !v)} className="rounded-lg p-0.5 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800">
              {expanded ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
            </button>
            {r.assistant_id && onOpenAssistant ? <button type="button" onClick={() => onOpenAssistant(r.assistant_id!)} className="truncate text-[13px] font-semibold text-slate-900 hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400">{r.assistant_name}</button>
              : <span className="truncate text-[13px] font-semibold text-slate-900 dark:text-zinc-100">{r.assistant_name}</span>}
            <Badge {...sourceMeta(r.source)} /><Badge {...statusMeta(r.status)} />
            {r.model && <span className="hidden rounded-md bg-slate-100 px-1.5 py-0.5 font-mono text-[10.5px] text-slate-600 sm:inline dark:bg-zinc-800 dark:text-zinc-300">{r.model}</span>}
          </div>
          <div className="flex flex-wrap items-center gap-2.5 font-mono text-[11px] text-slate-500 dark:text-zinc-400">
            <span className="inline-flex items-center gap-1" title="总耗时"><Clock className="h-3 w-3" />{formatDuration(r.duration_ms)}</span>
            {(r.first_token_ms ?? 0) > 0 && <span title="首字延迟 (TTFT)" className="text-slate-400 dark:text-zinc-500">TTFT {formatDuration(r.first_token_ms)}</span>}
            {tok > 0 && <span>{formatTokens(tok)} tok</span>}
            {(r.estimated_cost ?? 0) > 0 && <span className="font-semibold text-amber-700 dark:text-amber-300">{formatCost(r.estimated_cost, r.cost_currency)}</span>}
          </div>
        </div>
        {expanded && (
          <div className="space-y-3 p-4">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11.5px] text-slate-500 dark:text-zinc-400">
              <span>记录 ID: <button type="button" onClick={() => onCopy(r.id)} className="font-mono text-slate-700 hover:text-blue-600 dark:text-zinc-300">{r.id}</button></span>
              <span>会话: <span className="font-mono text-slate-700 dark:text-zinc-300">{r.session_id || 'default'}</span></span>
              {r.caller_name && <span>发起人: <span className="font-medium text-slate-700 dark:text-zinc-300">{r.caller_name}</span></span>}
              <span>时间: {formatTime(r.created_at)}</span>
              {tok > 0 && <span>Token: <span className="font-mono">{formatTokens(r.input_tokens)} 入 / {formatTokens(r.output_tokens)} 出</span></span>}
            </div>
            <div className="rounded-xl border border-slate-200/80 bg-slate-50/70 dark:border-zinc-800 dark:bg-zinc-950/60">
              <button type="button" onClick={() => setShowIO((v) => !v)} className="flex w-full items-center justify-between px-3 py-2 text-left text-xs font-medium text-slate-700 dark:text-zinc-300">
                <span className="inline-flex items-center gap-1.5"><MessageSquare className="h-3.5 w-3.5 text-slate-400" />输入与回复内容</span>
                {showIO ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
              </button>
              {showIO && (
                <div className="space-y-2.5 border-t border-slate-200/80 p-3 dark:border-zinc-800">
                  <div><div className="mb-1 flex items-center justify-between text-[11px] font-medium text-slate-500 dark:text-zinc-400"><span>提问</span><CopyBtn text={r.prompt || ''} copied={copied} onCopy={onCopy} label="复制" /></div>
                    <pre className={`${cx.pre} max-h-36`}>{r.prompt || '(空)'}</pre></div>
                  {r.error_message && <div className={`${cx.err} p-2.5`}><span className="font-semibold">异常信息：</span>{r.error_message}</div>}
                  {r.content && <div><div className="mb-1 flex items-center justify-between text-[11px] font-medium text-slate-500 dark:text-zinc-400"><span>回复</span><CopyBtn text={r.content} copied={copied} onCopy={onCopy} label="复制" /></div>
                    <pre className={`${cx.pre} max-h-48`}>{r.content}</pre></div>}
                </div>
              )}
            </div>
            <div>
              <div className="mb-1.5 flex items-center justify-between text-[11px] font-semibold text-slate-500 dark:text-zinc-400">
                <span>执行步骤时间轴（{spans.length} 步）</span><span className="font-mono font-normal">0ms → {formatDuration(totalMs)}</span>
              </div>
              {!spans.length ? <div className="rounded-xl border border-dashed border-slate-200 px-3 py-4 text-center text-xs text-slate-400 dark:border-zinc-800 dark:text-zinc-500">暂无细粒度步骤记录</div> : (
                <div className={`${cx.div} rounded-xl border border-slate-200/90 dark:border-zinc-800`}>
                  {spans.map((sp: PortalTraceSpan) => {
                    const [bar, badge, Icon] = SPAN_VIS[sp.status === 'error' ? 'error' : sp.kind] || ['bg-slate-500', 'text-slate-600 dark:text-zinc-400', Clock];
                    const left = Math.min(96, Math.max(0, ((sp.offset_ms || 0) / totalMs) * 100));
                    const width = Math.max(1.5, Math.min(100 - left, (Math.max(sp.duration_ms || 1, 1) / totalMs) * 100));
                    const hasDetail = Boolean(sp.input || sp.output || sp.exit_code !== undefined), open = Boolean(openSpans[sp.id]);
                    return (
                      <div key={sp.id} className="text-xs">
                        <button type="button" disabled={!hasDetail} onClick={() => hasDetail && setOpenSpans((p) => ({ ...p, [sp.id]: !p[sp.id] }))}
                          className={`grid w-full grid-cols-12 items-center gap-2 px-3 py-2 text-left transition ${hasDetail ? 'hover:bg-slate-50 dark:hover:bg-zinc-800/40' : 'cursor-default'}`}>
                          <div className="col-span-5 flex min-w-0 items-center gap-1.5">
                            {hasDetail ? (open ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />) : <span className="w-3.5 shrink-0" />}
                            <Icon className={`h-3.5 w-3.5 shrink-0 ${badge}`} /><span className="truncate font-medium text-slate-800 dark:text-zinc-200" title={sp.name}>{sp.name}</span>
                          </div>
                          <div className="col-span-5"><div className="relative h-2.5 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-zinc-800"><div className={`absolute top-0 h-full rounded-full ${bar}`} style={{ left: `${left}%`, width: `${width}%` }} /></div></div>
                          <div className="col-span-2 text-right font-mono text-[11px] text-slate-500 dark:text-zinc-400">{formatDuration(sp.duration_ms)}</div>
                        </button>
                        {open && hasDetail && (
                          <div className="space-y-2 border-t border-slate-100 bg-slate-50/80 px-4 py-2.5 dark:border-zinc-800/80 dark:bg-zinc-950/70">
                            {sp.input && <div><div className="mb-0.5 text-[10.5px] font-medium text-slate-500 dark:text-zinc-400">输入参数</div><pre className={`${cx.pre} max-h-40 break-all p-2 font-mono text-[11px]`}>{sp.input}</pre></div>}
                            {sp.output && <div><div className="mb-0.5 text-[10.5px] font-medium text-slate-500 dark:text-zinc-400">返回结果</div><pre className={`${cx.pre} max-h-48 p-2 font-mono text-[11px]`}>{sp.output}</pre></div>}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
            <ArtifactLinks items={r.artifacts || []} compact />
          </div>
        )}
      </div>
      {expanded && Boolean(node.children?.length) && <div className="mt-3 space-y-3">{node.children!.map((c) => <TraceNodeCard key={c.run.id} node={c} depth={depth + 1} focusRunID={focusRunID} copied={copied} onCopy={onCopy} onOpenAssistant={onOpenAssistant} />)}</div>}
    </div>
  );
}

export function TraceModal({ runID, onClose, onOpenAssistant }: { runID: string | null; onClose: () => void; onOpenAssistant?: (id: string) => void }) {
  const [st, setSt] = useState<{ trace: PortalRunTraceDetail | null; loading: boolean; error: string | null }>({ trace: null, loading: false, error: null });
  const [copied, setCopied] = useState('');

  useEffect(() => {
    if (!runID) { setSt({ trace: null, loading: false, error: null }); return; }
    let alive = true; setSt((p) => ({ ...p, loading: true, error: null }));
    portalAPI.getRunTrace(runID)
      .then((trace) => alive && setSt({ trace, loading: false, error: null }))
      .catch((e) => alive && setSt({ trace: null, loading: false, error: (e as Error).message || '加载链路失败' }));
    return () => { alive = false; };
  }, [runID]);

  const copy = (t: string) => { navigator.clipboard?.writeText(t).catch(() => {}); setCopied(t); setTimeout(() => setCopied(''), 1500); };
  const { trace, loading, error } = st, tid = trace?.trace_id || runID || '';

  return (
    <Overlay open={Boolean(runID)} mode="drawer" onClose={onClose}
      icon={<div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-400"><GitBranch className="h-4 w-4" /></div>}
      title="执行链路追踪" subtitle={<div className="flex items-center gap-2 font-mono text-[11px]"><span className="truncate">Trace: {tid}</span><CopyBtn text={tid} copied={copied} onCopy={copy} title="复制 Trace ID" /></div>}>
      {trace && (
        <div className="grid shrink-0 grid-cols-4 gap-2 border-b border-slate-200 bg-white/80 px-5 py-2.5 dark:border-zinc-800 dark:bg-zinc-900/60">
          {[['总耗时', formatDuration(trace.total_duration_ms), ''], ['协同节点', `${trace.total_runs} 个助手`, ''],
            ['总 Token', formatTokens(trace.total_tokens), ''], ['预估费用', formatCost(trace.estimated_cost, trace.cost_currency), 'text-amber-700 dark:text-amber-300']].map(([k, v, cls]) => (
            <div key={k}><div className="flex items-center gap-1 text-[10.5px] text-slate-500 dark:text-zinc-400">{k === '预估费用' && <Coins className="h-3 w-3 text-amber-500" />}{k}</div><div className={`mt-0.5 font-mono text-sm font-semibold ${cls || 'text-slate-900 dark:text-zinc-100'}`}>{v}</div></div>
          ))}
        </div>
      )}
      <div className="flex-1 overflow-y-auto p-5">
        {loading ? <Loading text="正在加载执行链路..." cls="h-48 text-sm text-slate-500 dark:text-zinc-400" />
          : error ? <div className={`${cx.err} p-4 text-sm`}>{error}</div>
          : trace ? <TraceNodeCard node={trace.root} depth={0} focusRunID={trace.focus_run_id} copied={copied} onCopy={copy} onOpenAssistant={(aid) => { onClose(); onOpenAssistant?.(aid); }} /> : null}
      </div>
    </Overlay>
  );
}
