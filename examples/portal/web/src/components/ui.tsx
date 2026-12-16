import { useEffect, type ReactNode } from 'react';
import { Box, Download, FileText, GitBranch, Loader2, Search, Wrench, X } from 'lucide-react';
import { portalAPI } from '../lib/api';

export const cx = {
  card: 'rounded-2xl border border-slate-200/90 bg-white dark:border-zinc-800 dark:bg-zinc-900',
  input: 'w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm outline-none focus:border-blue-500 dark:border-zinc-700 dark:bg-zinc-950',
  select: 'rounded-xl border border-slate-200 bg-white px-2.5 py-1.5 text-xs text-slate-700 outline-none focus:border-blue-500 dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-200',
  btn: 'inline-flex items-center justify-center gap-1.5 rounded-xl bg-blue-600 px-3.5 py-2 text-xs font-semibold text-white shadow-xs transition hover:bg-blue-700 disabled:opacity-50',
  ghost: 'inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-40 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800',
  icon: 'rounded-xl border border-slate-200 p-1.5 text-slate-500 hover:bg-slate-50 hover:text-slate-800 dark:border-zinc-700 dark:text-zinc-400 dark:hover:bg-zinc-800',
  err: 'rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/60 dark:text-red-300',
  pre: 'overflow-auto whitespace-pre-wrap break-words rounded-lg bg-white p-2.5 text-xs text-slate-800 ring-1 ring-slate-200/70 dark:bg-zinc-900 dark:text-zinc-200 dark:ring-zinc-800',
  grad: 'grid shrink-0 place-items-center rounded-xl bg-gradient-to-br from-blue-500 to-indigo-600 text-white shadow-xs',
  row: 'cursor-pointer transition hover:bg-slate-50 dark:hover:bg-zinc-800/40',
  thead: 'bg-slate-50/80 text-[11px] text-slate-500 dark:bg-zinc-950/60 dark:text-zinc-400',
  div: 'divide-y divide-slate-100 dark:divide-zinc-800/80',
};
export const formatDuration = (ms?: number) => !ms || ms <= 0 ? '-' : ms < 1000 ? `${Math.round(ms)}ms` : ms < 60_000 ? `${(ms / 1000).toFixed(2)}s` : `${Math.floor(ms / 60_000)}m ${((ms % 60_000) / 1000).toFixed(1)}s`;
export const formatCost = (c?: number, cur?: string) => { const s = cur === 'USD' ? '$' : '¥'; return !c || c <= 0 ? `${s}0.0000` : `${s}${c.toFixed(c < 1e-4 ? 6 : 4)}`; };
export const formatTokens = (n?: number) => !n || n <= 0 ? '0' : n >= 1e6 ? `${(n / 1e6).toFixed(2)}M` : n >= 1e4 ? `${(n / 1e3).toFixed(1)}k` : n.toLocaleString();
export const formatTime = (iso?: string) => {
  if (!iso) return '-';
  const d = new Date(iso), p = (v: number) => String(v).padStart(2, '0');
  return Number.isNaN(d.getTime()) ? iso : `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
};
const mkMeta = (t: Record<string, [string, string]>, fb: [string, string]) => (k?: string) => { const [label, cls] = t[k || ''] || fb; return { label, cls }; };
export const sourceMeta = mkMeta({
  api_invoke: ['接口调用', 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300'],
  a2a: ['A2A 协作', 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300'],
  team: ['专家团队', 'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300'],
  collab: ['助手协同', 'border-purple-200 bg-purple-50 text-purple-700 dark:border-purple-500/30 dark:bg-purple-500/15 dark:text-purple-300'],
}, ['门户对话', 'border-slate-200 bg-slate-100 text-slate-700 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-300']);
export const statusMeta = mkMeta({
  completed: ['成功', 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300'],
  failed: ['失败', 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-300'],
  canceled: ['已取消', 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300'],
}, ['执行中', 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300']);

export const Badge = ({ label, cls, size = 'text-[10.5px]' }: { label: string; cls: string; size?: string }) => <span className={`inline-flex rounded-full border px-2 py-0.5 font-medium ${size} ${cls}`}>{label}</span>;
export const Field = ({ label, children, className = '' }: { label: string; children: ReactNode; className?: string }) => <div className={className}><label className="mb-1 block text-xs font-medium text-slate-600 dark:text-zinc-300">{label}</label>{children}</div>;
export const Loading = ({ text, cls = 'h-40 text-xs text-slate-400' }: { text: string; cls?: string }) => <div className={`flex items-center justify-center gap-2 ${cls}`}><Loader2 className="h-4 w-4 animate-spin" />{text}</div>;
export const SearchBox = ({ value, onChange, placeholder, className = '' }: { value: string; onChange: (v: string) => void; placeholder: string; className?: string }) => <div className={`relative ${className}`}><Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" /><input value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} className="w-full rounded-xl border border-slate-200 bg-slate-50 py-1.5 pr-3 pl-8 text-xs focus:border-blue-500 focus:bg-white focus:outline-none dark:border-zinc-700 dark:bg-zinc-950" /></div>;
export const StatCard = ({ label, value, icon, sub, valueCls = '' }: { label: string; value: string; icon: ReactNode; sub: ReactNode; valueCls?: string }) => <div className={`${cx.card} p-4 shadow-2xs`}><div className="flex items-center justify-between text-xs text-slate-500 dark:text-zinc-400"><span>{label}</span>{icon}</div><div className={`mt-2 font-mono text-2xl font-bold ${valueCls}`}>{value}</div><div className="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-slate-500 dark:text-zinc-400">{sub}</div></div>;
export function Overlay({ open, mode, onClose, icon, title, subtitle, footer, children }: { open: boolean; mode: 'modal' | 'drawer'; onClose: () => void; icon: ReactNode; title: string; subtitle: ReactNode; footer?: ReactNode; children: ReactNode }) {
  const d = mode === 'drawer';
  useEffect(() => { if (!open || !d) return; const f = (e: KeyboardEvent) => e.key === 'Escape' && onClose(); document.addEventListener('keydown', f); return () => document.removeEventListener('keydown', f); }, [open, d, onClose]);
  if (!open) return null;
  return (
    <div className={`fixed inset-0 z-50 flex ${d ? 'justify-end bg-slate-900/40 backdrop-blur-[1px]' : 'items-center justify-center bg-black/45 p-4 backdrop-blur-xs'}`} onClick={d ? onClose : undefined}>
      <div className={`flex flex-col overflow-hidden shadow-2xl ${d ? 'h-full w-full max-w-3xl bg-slate-50 dark:bg-zinc-950' : 'max-h-[90vh] w-full max-w-xl rounded-2xl border border-slate-200 bg-white dark:border-zinc-800 dark:bg-zinc-900'}`} onClick={(e) => e.stopPropagation()}>
        <div className="flex shrink-0 items-center justify-between border-b border-slate-200/80 bg-white px-5 py-3.5 dark:border-zinc-800 dark:bg-zinc-900">
          <div className="flex min-w-0 items-center gap-2.5">{icon}<div className="min-w-0"><h2 className="text-sm font-semibold">{title}</h2><div className="text-xs text-slate-500 dark:text-zinc-400">{subtitle}</div></div></div>
          <button type="button" onClick={onClose} className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800"><X className="h-4 w-4" /></button>
        </div>{children}{footer}
      </div>
    </div>
  );
}
export const ArtifactLinks = ({ items, compact }: { items: Array<{ key: string; filename: string; download_path?: string }>; compact?: boolean }) => !items.length ? null : (
  <div className={`flex flex-wrap items-center gap-2 ${compact ? '' : 'mt-3 border-t border-slate-100 pt-2.5 dark:border-zinc-800'}`}>
    {compact && <span className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">生成文件:</span>}
    {items.map((a, i) => <a key={`${a.key}-${i}`} href={a.download_path || portalAPI.artifactDownloadURL(a.key)} {...(compact ? { target: '_blank', rel: 'noreferrer' } : {})} className={compact ? 'inline-flex items-center gap-1 rounded-lg border border-emerald-200 bg-emerald-50 px-2.5 py-1 text-[11px] font-medium text-emerald-700 hover:bg-emerald-100 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300' : 'inline-flex items-center gap-1.5 rounded-xl border border-blue-200 bg-blue-50/70 px-3 py-1.5 text-xs font-medium text-blue-700 hover:bg-blue-100 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300'}>{compact ? <Box className="h-3 w-3" /> : <FileText className="h-3.5 w-3.5" />}<span>{a.filename}</span>{!compact && <Download className="h-3 w-3" />}</a>)}
  </div>
);
export const RunMetaBar = ({ msg, onTrace, toolCalls = 0 }: { msg: any; onTrace?: (id: string) => void; toolCalls?: number }) => {
  const tok = (msg.input_tokens ?? 0) + (msg.output_tokens ?? 0);
  return <div className="mt-2 flex flex-wrap items-center justify-between gap-2 border-t border-slate-200/70 pt-1.5 font-mono text-[10.5px] text-slate-400 dark:border-zinc-800 dark:text-zinc-400">
    <div className="flex flex-wrap items-center gap-2">{msg.model && <span>{msg.model}</span>}{(msg.duration_ms ?? 0) > 0 && <span>{formatDuration(msg.duration_ms)}</span>}{tok > 0 && <span>{formatTokens(tok)} tok</span>}{(msg.estimated_cost ?? 0) > 0 && <span className="text-amber-600 dark:text-amber-400">{formatCost(msg.estimated_cost, msg.cost_currency)}</span>}{toolCalls > 0 && <span className="inline-flex items-center gap-0.5"><Wrench className="h-2.5 w-2.5" />{toolCalls}</span>}</div>
    {msg.run_id && onTrace && <button type="button" onClick={() => onTrace(msg.run_id)} className="inline-flex items-center gap-1 font-sans text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400"><GitBranch className="h-3 w-3" />查看链路</button>}
  </div>;
};
