import { useEffect, useRef, type ButtonHTMLAttributes, type ReactNode, type RefObject } from 'react';
import { Check, ChevronLeft, ChevronRight, Copy, KeyRound, Loader2, Plus, Search, Trash2, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { AXGateway } from '../types/api';
import { Select, type SelectOption, type SelectProps } from './Select';

export { Select, type SelectOption, type SelectProps };

export const CLS = {
  input: 'w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/15 disabled:bg-slate-100 disabled:text-slate-500 dark:border-zinc-700 dark:bg-zinc-950 dark:disabled:bg-zinc-900/60 dark:disabled:text-zinc-500',
  select: 'w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/15 dark:border-zinc-700 dark:bg-zinc-900',
  textarea: 'w-full rounded-lg border border-slate-300 bg-white p-2.5 text-xs leading-relaxed outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/15 dark:border-zinc-700 dark:bg-zinc-950',
  card: 'rounded-xl border border-slate-200 bg-white shadow-xs dark:border-zinc-800 dark:bg-zinc-900',
  subcard: 'rounded-xl border border-slate-200 bg-slate-50/70 p-4 dark:border-zinc-800 dark:bg-zinc-950/60',
  header: 'shrink-0 border-b border-slate-200 bg-white px-7 py-4 dark:border-zinc-800 dark:bg-zinc-950',
  label: 'mb-1 block text-xs font-medium text-slate-600 dark:text-zinc-400',
  checkbox: 'h-4 w-4 shrink-0 rounded border-slate-300 accent-blue-600',
  th: 'px-3.5 py-2.5 text-left text-[11px] font-medium text-slate-500 dark:text-zinc-400',
  tr: 'hover:bg-slate-50/70 dark:hover:bg-zinc-800/40',
} as const;

export const toggleItem = <T,>(arr: T[], v: T): T[] => (arr.includes(v) ? arr.filter((x) => x !== v) : [...arr, v]);
export type Tone = 'slate' | 'blue' | 'emerald' | 'amber' | 'red' | 'violet' | 'indigo';

const BADGE_TONES: Record<Tone, string> = {
  slate: 'border-slate-200 bg-slate-100 text-slate-600 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-300',
  blue: 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300',
  emerald: 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300',
  amber: 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300',
  red: 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-300',
  violet: 'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300',
  indigo: 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300',
};

export const Badge = ({ tone = 'slate', mono, className = '', title, children }: { tone?: Tone; mono?: boolean; className?: string; title?: string; children: ReactNode }) => (
  <span title={title} className={`inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-full border px-2 py-0.5 text-[10.5px] font-medium ${BADGE_TONES[tone]} ${mono ? 'font-mono' : ''} ${className}`}>{children}</span>
);

const BTN_VARIANTS = {
  primary: 'bg-blue-600 text-white hover:bg-blue-700 shadow-xs',
  secondary: 'border border-slate-300 bg-white text-slate-700 hover:bg-slate-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800',
  ghost: 'text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100',
  soft: 'border border-blue-200 bg-blue-50 text-blue-700 hover:bg-blue-100 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300',
  emerald: 'bg-emerald-600 text-white hover:bg-emerald-700 shadow-xs',
  emeraldSoft: 'border border-emerald-200 bg-emerald-50 text-emerald-700 hover:bg-emerald-100 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300',
  amberSoft: 'border border-amber-200 bg-amber-50 text-amber-700 hover:bg-amber-100 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300',
  violet: 'bg-violet-600 text-white hover:bg-violet-700',
  danger: 'border border-red-200 bg-red-50 text-red-600 hover:bg-red-100 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-400',
  dangerSolid: 'bg-red-600 text-white hover:bg-red-700 shadow-xs',
} as const;
const BTN_SIZES = { xs: 'px-2.5 py-1 text-[11px]', sm: 'px-3 py-1.5 text-xs', icon: 'p-1.5 text-xs' } as const;

export const Btn = ({ variant = 'secondary', size = 'sm', className = '', type = 'button', ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: keyof typeof BTN_VARIANTS; size?: keyof typeof BTN_SIZES }) => (
  <button type={type} {...rest} className={`inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg font-medium transition disabled:opacity-50 ${BTN_VARIANTS[variant]} ${BTN_SIZES[size]} ${className}`} />
);

export const Checkbox = ({ checked, onChange, label, title, disabled = false, className = '' }: { checked: boolean; onChange: (v: boolean) => void; label: ReactNode; title?: string; disabled?: boolean; className?: string }) => (
  <label title={title} className={`flex items-center gap-1.5 text-xs ${disabled ? 'cursor-not-allowed opacity-55' : 'cursor-pointer'} ${className}`}>
    <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} className={CLS.checkbox} />{label}
  </label>
);

export const GatewaySelect = ({ value, onChange, gateways, fallback, className = '' }: { value: string; onChange: (v: string) => void; gateways: AXGateway[]; fallback: string; className?: string }) => (
  <Select
    value={value}
    onChange={onChange}
    className={className}
    mono
    options={(gateways.length ? gateways : [{ metadata: { name: fallback } }]).map((g) => ({ value: g.metadata.name, label: g.metadata.name }))}
  />
);

export function Pager({ page, totalPages, total, loading, pageSize, pageSizes, onPage, onPageSize, className = '' }: {
  page: number; totalPages: number; total?: number; loading?: boolean; pageSize?: number; pageSizes?: number[];
  onPage: (next: number) => void; onPageSize?: (sz: number) => void; className?: string;
}) {
  const { t, isEn } = useI18n();
  return (
    <div className={`flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500 dark:text-zinc-400 ${className}`}>
      <div className="flex items-center gap-3">
        <span>
          {total !== undefined && (isEn ? <><strong className="font-semibold text-slate-700 dark:text-zinc-200">{total}</strong> total · </> : <>共 <strong className="font-semibold text-slate-700 dark:text-zinc-200">{total}</strong> 条 · </>)}
          {t('第 {p} / {total} 页', 'Page {p} / {total}', { p: page + 1, total: Math.max(1, totalPages) })}
        </span>
        {pageSizes && onPageSize && pageSize && (
          <Select
            size="xs"
            searchable={false}
            menuMinWidth={112}
            ariaLabel={t('每页条数', 'Items per page')}
            value={String(pageSize)}
            onChange={(v) => onPageSize(Number(v))}
            className="w-[96px]"
            options={pageSizes.map((sz) => ({ value: String(sz), label: t('{sz} 条/页', '{sz} / page', { sz }) }))}
          />
        )}
      </div>
      <div className="flex items-center gap-1.5">
        <Btn size="xs" disabled={loading || page <= 0} onClick={() => onPage(page - 1)}><ChevronLeft className="h-3.5 w-3.5" /> {t('上一页', 'Prev')}</Btn>
        <Btn size="xs" disabled={loading || page + 1 >= totalPages} onClick={() => onPage(page + 1)}>{t('下一页', 'Next')} <ChevronRight className="h-3.5 w-3.5" /></Btn>
      </div>
    </div>
  );
}

const MODAL_WIDTHS = { md: 'max-w-md', lg: 'max-w-lg', xl: 'max-w-xl', '2xl': 'max-w-2xl', '3xl': 'max-w-3xl' } as const;

export function Modal({ open, title, size = 'xl', wide, closeOnBackdrop = false, onClose, headerExtra, headerBottom, footer, bodyRef, dialogClassName = '', children }: {
  open: boolean; title: ReactNode; size?: keyof typeof MODAL_WIDTHS; wide?: boolean; closeOnBackdrop?: boolean;
  onClose: () => void; headerExtra?: ReactNode; headerBottom?: ReactNode; footer?: ReactNode;
  bodyRef?: RefObject<HTMLDivElement | null>; dialogClassName?: string; children: ReactNode;
}) {
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        onCloseRef.current();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-50 grid place-items-center bg-slate-950/45 p-5 backdrop-blur-xs" onClick={closeOnBackdrop ? onClose : undefined}>
      <div role="dialog" aria-modal="true" onClick={(e) => e.stopPropagation()} className={`flex max-h-[88vh] w-full flex-col overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-zinc-900 ${wide ? MODAL_WIDTHS['3xl'] : MODAL_WIDTHS[size]} ${dialogClassName}`}>
        <div className="shrink-0 border-b border-slate-200 bg-white dark:border-zinc-800 dark:bg-zinc-900">
          <div className={`flex items-center justify-between gap-3 px-5 ${headerBottom ? 'pt-3.5 pb-0' : 'py-3.5'}`}>
            <div className="flex min-w-0 items-center gap-3"><h3 className="truncate text-[15px] font-semibold text-slate-900 dark:text-zinc-100">{title}</h3>{headerExtra}</div>
            <Btn variant="ghost" size="icon" onClick={onClose}><X className="h-4 w-4" /></Btn>
          </div>
          {headerBottom && <div className="px-5">{headerBottom}</div>}
        </div>
        <div ref={bodyRef} className="flex-1 overflow-x-hidden overflow-y-auto px-5 py-4">{children}</div>
        {footer && <div className="flex shrink-0 items-center justify-end gap-2 border-t border-slate-200 bg-slate-50 px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/50">{footer}</div>}
      </div>
    </div>
  );
}

export function Drawer({ open, title, subtitle, width = 'max-w-2xl', onClose, headerExtra, footer, children }: {
  open: boolean; title: ReactNode; subtitle?: ReactNode; width?: string;
  onClose: () => void; headerExtra?: ReactNode; footer?: ReactNode; children: ReactNode;
}) {
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        onCloseRef.current();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-slate-950/45 backdrop-blur-xs" onClick={onClose}>
      <div role="dialog" aria-modal="true" onClick={(e) => e.stopPropagation()} className={`flex h-full w-full flex-col border-l border-slate-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-zinc-900 ${width}`}>
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-slate-200 px-5 py-3.5 dark:border-zinc-800">
          <div className="min-w-0">
            <div className="flex items-center gap-2 truncate text-[15px] font-semibold text-slate-900 dark:text-zinc-100">{title}</div>
            {subtitle && <div className="mt-0.5 truncate text-xs text-slate-500 dark:text-zinc-400">{subtitle}</div>}
          </div>
          <div className="flex shrink-0 items-center gap-2">{headerExtra}<Btn variant="ghost" size="icon" onClick={onClose}><X className="h-4 w-4" /></Btn></div>
        </div>
        <div className="flex-1 overflow-x-hidden overflow-y-auto px-5 py-4">{children}</div>
        {footer && <div className="flex shrink-0 items-center justify-end gap-2 border-t border-slate-200 bg-slate-50 px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/50">{footer}</div>}
      </div>
    </div>
  );
}

export const Field = ({ label, hint, extra, className = '', children }: { label: ReactNode; hint?: ReactNode; extra?: ReactNode; className?: string; children: ReactNode }) => (
  <div className={`min-w-0 ${className}`}>
    <div className="mb-1 flex items-center justify-between gap-2"><label className="block text-xs font-medium text-slate-600 dark:text-zinc-400">{label}</label>{extra}</div>
    {children}
    {hint && <p className="mt-1 text-[11px] text-slate-400 dark:text-zinc-500">{hint}</p>}
  </div>
);

export const SectionCard = ({ title, icon, extra, subtle = true, className = '', children }: { title?: ReactNode; icon?: ReactNode; extra?: ReactNode; subtle?: boolean; className?: string; children: ReactNode }) => (
  <div className={`space-y-3 ${subtle ? CLS.subcard : `${CLS.card} p-4`} ${className}`}>
    {(title || extra) && <div className="flex flex-wrap items-center justify-between gap-2"><div className="flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-zinc-100">{icon}<span>{title}</span></div>{extra}</div>}
    {children}
  </div>
);

export interface TabItem<K extends string = string> { id: K; label: string; badge?: string | number; icon?: React.ComponentType<{ className?: string }> }

export function Tabs<K extends string>({ items, value, onChange, variant = 'pill', nowrap = false, stretch = false, className = '' }: {
  items: readonly TabItem<K>[]; value: K; onChange: (v: K) => void; variant?: 'pill' | 'underline' | 'bar'; nowrap?: boolean; stretch?: boolean; className?: string;
}) {
  const underline = variant === 'underline', bar = variant === 'bar';
  return (
    <nav className={underline ? `mt-3 -mb-px flex ${nowrap ? 'flex-nowrap overflow-x-auto' : 'flex-wrap'} items-center ${stretch ? 'w-full gap-1' : 'gap-5'} ${className}` : `inline-flex ${nowrap ? 'flex-nowrap overflow-x-auto' : 'flex-wrap'} items-center border border-slate-200 bg-slate-100/90 text-xs dark:border-zinc-800 dark:bg-zinc-950 ${bar ? 'flex w-full gap-1 rounded-xl p-1' : 'gap-0.5 rounded-lg p-0.5'} ${className}`}>
      {items.map((t) => {
        const active = value === t.id, Icon = t.icon;
        const cls = underline
          ? `inline-flex ${stretch ? 'min-w-fit flex-1 justify-center px-2' : 'shrink-0'} items-center gap-1.5 whitespace-nowrap border-b-2 pb-2.5 text-[13px] font-medium transition ${active ? 'border-blue-600 text-blue-600 dark:border-blue-400 dark:text-blue-400' : 'border-transparent text-slate-500 hover:border-slate-300 hover:text-slate-800 dark:text-zinc-400 dark:hover:border-zinc-700 dark:hover:text-zinc-200'}`
          : `inline-flex ${stretch ? 'min-w-fit flex-1 justify-center' : 'shrink-0'} items-center gap-1.5 whitespace-nowrap font-medium transition ${bar ? 'rounded-lg px-3 py-1.5' : 'rounded-md px-2.5 py-1'} ${active ? (bar ? 'bg-white text-blue-600 shadow-xs dark:bg-zinc-800 dark:text-blue-400' : 'bg-white text-slate-900 shadow-xs dark:bg-zinc-800 dark:text-zinc-100') : 'text-slate-500 hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200'}`;
        return (
          <button key={t.id} type="button" onClick={() => onChange(t.id)} className={cls}>
            {Icon && <Icon className="h-3.5 w-3.5" />}<span>{t.label}</span>
            {t.badge !== undefined && t.badge !== '' && <span className={`rounded-full px-1.5 py-0.2 font-mono ${underline ? 'text-[11px]' : 'text-[10px]'} ${active ? 'bg-blue-50 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300' : 'bg-slate-200/80 text-slate-600 dark:bg-zinc-800 dark:text-zinc-300'}`}>{t.badge}</span>}
          </button>
        );
      })}
    </nav>
  );
}

export function CheckCard({ checked, onClick, title, code, desc, meta, accent = 'blue', radio, className = '' }: {
  checked: boolean; onClick: () => void; title: ReactNode; code?: string; desc?: ReactNode;
  meta?: ReactNode; accent?: 'blue' | 'violet'; radio?: boolean; className?: string;
}) {
  const on = accent === 'violet' ? 'border-violet-600 bg-violet-50/70 ring-1 ring-violet-600 dark:border-violet-500 dark:bg-violet-500/15' : 'border-blue-600 bg-blue-50/80 ring-1 ring-blue-600 dark:border-blue-500 dark:bg-blue-500/15';
  const box = accent === 'violet' ? 'border-violet-600 bg-violet-600 text-white' : 'border-blue-600 bg-blue-600 text-white';
  return (
    <button type="button" onClick={onClick} className={`flex items-start justify-between gap-2.5 rounded-xl border p-2.5 text-left transition ${checked ? on : 'border-slate-200 bg-white hover:border-slate-300 dark:border-zinc-700 dark:bg-zinc-900 dark:hover:border-zinc-600'} ${className}`}>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5"><span className="truncate text-xs font-semibold text-slate-900 dark:text-zinc-100">{title}</span>{code && <code className="shrink-0 font-mono text-[10px] text-slate-400">{code}</code>}{meta}</div>
        {desc && <p className="mt-0.5 line-clamp-2 text-[11px] leading-relaxed text-slate-500 dark:text-zinc-400">{desc}</p>}
      </div>
      <span className={`mt-0.5 grid h-4 w-4 shrink-0 place-items-center border ${radio ? 'rounded-full' : 'rounded'} ${checked ? box : 'border-slate-300 bg-white dark:border-zinc-600 dark:bg-zinc-950'}`}>{checked && <Check className="h-2.5 w-2.5" />}</span>
    </button>
  );
}

export const ToggleChip = ({ active, onClick, label, accent = 'blue', title, className = '' }: { active: boolean; onClick: () => void; label: ReactNode; accent?: 'blue' | 'violet'; title?: string; className?: string }) => (
  <button type="button" title={title} onClick={onClick} className={`rounded-lg border px-2.5 py-1 text-[11px] font-medium transition ${active ? (accent === 'violet' ? 'border-violet-600 bg-violet-600 text-white' : 'border-blue-600 bg-blue-600 text-white') : 'border-slate-200 bg-white text-slate-600 hover:bg-slate-50 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300'} ${className}`}>{label}</button>
);

export interface KVRow { key: string; value: string; secret?: boolean; hasValue?: boolean }

export function KVEditor({ rows, onChange, keyPlaceholder = 'KEY', valPlaceholder = 'VALUE', secretToggle, addLabel }: {
  rows: KVRow[]; onChange: (next: KVRow[]) => void; keyPlaceholder?: string; valPlaceholder?: string; secretToggle?: boolean; addLabel?: string;
}) {
  const { t } = useI18n();
  const update = (i: number, p: Partial<KVRow>) => onChange(rows.map((r, idx) => (idx === i ? { ...r, ...p } : r)));
  const remove = (i: number) => onChange(rows.length <= 1 ? [{ key: '', value: '', secret: false, hasValue: false }] : rows.filter((_, idx) => idx !== i));
  return (
    <div className="space-y-2">
      {rows.map((row, idx) => (
        <div key={idx} className={`grid items-center gap-2 ${secretToggle ? 'grid-cols-[1fr_1.3fr_auto_auto]' : 'grid-cols-[1fr_1.3fr_auto]'}`}>
          <input value={row.key} onChange={(e) => update(idx, { key: e.target.value })} placeholder={keyPlaceholder} className={`${CLS.input} font-mono`} />
          <input type={row.secret ? 'password' : 'text'} value={row.value} onChange={(e) => update(idx, { value: e.target.value })} placeholder={row.secret && row.hasValue ? t('已保存，留空保持不变', 'Saved, leave blank to keep') : valPlaceholder} className={`${CLS.input} font-mono`} />
          {secretToggle && (
            <button type="button" title={t('开启后接口与界面自动脱敏隐藏', 'Automatically masked in API and UI when enabled')} onClick={() => update(idx, { secret: !row.secret })} className={`inline-flex items-center gap-1 rounded-lg border px-2 py-1.5 text-[11px] font-medium transition ${row.secret ? 'border-amber-300 bg-amber-50 text-amber-700 dark:border-amber-500/40 dark:bg-amber-500/15 dark:text-amber-300' : 'border-slate-200 bg-white text-slate-500 dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-400'}`}>
              <KeyRound className="h-3 w-3" /> {t('敏感', 'Secret')}
            </button>
          )}
          <Btn variant="ghost" size="icon" onClick={() => remove(idx)} className="hover:bg-red-50 hover:text-red-600"><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ))}
      <Btn size="xs" onClick={() => onChange([...rows, { key: '', value: '', secret: false, hasValue: false }])}><Plus className="h-3 w-3" /> {addLabel || t('添加一项', 'Add Row')}</Btn>
    </div>
  );
}

export function CodeBox({ code, title, lang, onCopy, headerExtra, className = '' }: { code: string; title?: ReactNode; lang?: string; onCopy?: (text: string) => void; headerExtra?: ReactNode; className?: string }) {
  const { t } = useI18n();
  return (
    <div className={`min-w-0 max-w-full overflow-hidden rounded-xl border border-slate-200 bg-slate-50 dark:border-zinc-800 dark:bg-zinc-950 ${className}`}>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 bg-slate-100/80 px-3 py-1.5 text-xs dark:border-zinc-800 dark:bg-zinc-900">
        <div className="flex min-w-0 flex-wrap items-center gap-2 font-mono text-[11px] text-slate-600 dark:text-zinc-300">
          {title && <span className="truncate font-sans font-semibold text-slate-800 dark:text-zinc-100">{title}</span>}
          {lang && <span className="text-slate-400">{lang}</span>}{headerExtra}
        </div>
        {onCopy && <Btn variant="primary" size="xs" className="shrink-0" onClick={() => onCopy(code)}><Copy className="h-3 w-3" /> {t('复制代码', 'Copy')}</Btn>}
      </div>
      <pre className="max-w-full overflow-x-auto p-3.5 font-mono text-[12px] leading-relaxed text-slate-900 dark:text-zinc-100"><code>{code}</code></pre>
    </div>
  );
}

export function SearchInput({ value, onChange, placeholder, className = 'w-56' }: { value: string; onChange: (v: string) => void; placeholder?: string; className?: string }) {
  const { t } = useI18n();
  return (
    <div className={`relative ${className}`}>
      <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
      <input value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder ?? t('搜索...', 'Search...')} className={`${CLS.input} pl-8`} />
    </div>
  );
}

export const StatCard = ({ label, value, sub, icon, className = '' }: { label: string; value: ReactNode; sub?: ReactNode; icon?: ReactNode; className?: string }) => (
  <div className={`${CLS.card} p-3.5 ${className}`}>
    <div className="flex items-center justify-between gap-2 text-[11px] text-slate-500 dark:text-zinc-400"><span>{label}</span>{icon}</div>
    <div className="mt-1 font-mono text-lg font-bold tracking-tight text-slate-900 dark:text-zinc-100">{value}</div>
    {sub && <div className="mt-0.5 truncate text-[11px] text-slate-400 dark:text-zinc-500">{sub}</div>}
  </div>
);

export const EmptyState = ({ icon, title, desc, action }: { icon?: ReactNode; title: string; desc?: ReactNode; action?: ReactNode }) => (
  <div className="flex w-full flex-col items-center justify-center rounded-2xl border border-dashed border-slate-200 bg-white px-6 py-16 text-center dark:border-zinc-800 dark:bg-zinc-900/60">
    {icon && <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-300">{icon}</div>}
    <h3 className="mt-3 text-sm font-semibold text-slate-900 dark:text-zinc-100">{title}</h3>
    {desc && <p className="mt-1.5 max-w-md text-xs leading-relaxed text-slate-500 dark:text-zinc-400">{desc}</p>}
    {action && <div className="mt-4 flex justify-center">{action}</div>}
  </div>
);

export function Spinner({ label, className = 'py-14' }: { label?: string; className?: string }) {
  const { t } = useI18n();
  return <div className={`flex items-center justify-center gap-2 text-xs text-slate-400 ${className}`}><Loader2 className="h-4 w-4 animate-spin" /><span>{label ?? t('加载中...', 'Loading...')}</span></div>;
}
