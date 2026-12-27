import { cloneElement, isValidElement, useEffect, useId, useLayoutEffect, useRef, useState, type ButtonHTMLAttributes, type ReactElement, type ReactNode, type RefObject } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown, ChevronLeft, ChevronRight, Copy, KeyRound, Loader2, MoreHorizontal, Plus, Search, Trash2, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { AXGateway } from '../types/api';
import { Select, type SelectOption, type SelectProps } from './Select';

export { Select, type SelectOption, type SelectProps };

const FOCUSABLE_SELECTOR = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export function useDialogA11y(open: boolean, dialogRef: RefObject<HTMLElement | null>, onClose: () => void) {
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    if (!open) return;
    const prevFocused = document.activeElement as HTMLElement | null;
    const raf = window.requestAnimationFrame(() => {
      const container = dialogRef.current;
      if (!container) return;
      if (document.activeElement && container.contains(document.activeElement)) return;
      const first = container.querySelector<HTMLElement>(FOCUSABLE_SELECTOR);
      (first ?? container).focus({ preventScroll: true });
    });

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        onCloseRef.current();
        return;
      }
      if (e.key !== 'Tab') return;
      const container = dialogRef.current;
      if (!container) return;
      const focusables = Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR))
        .filter((el) => el.offsetParent !== null || el === document.activeElement);
      if (!focusables.length) {
        e.preventDefault();
        container.focus();
        return;
      }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const active = document.activeElement as HTMLElement | null;
      if (e.shiftKey) {
        if (!active || active === first || !container.contains(active)) {
          e.preventDefault();
          last.focus();
        }
      } else if (!active || active === last || !container.contains(active)) {
        e.preventDefault();
        first.focus();
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.cancelAnimationFrame(raf);
      window.removeEventListener('keydown', onKeyDown);
      if (prevFocused && typeof prevFocused.focus === 'function' && document.contains(prevFocused)) {
        window.requestAnimationFrame(() => prevFocused.focus({ preventScroll: true }));
      }
    };
  }, [open, dialogRef]);
}

export const CLS = {
  input: 'w-full rounded-lg border border-zinc-200 bg-white px-2.5 py-1.5 text-xs text-zinc-950 placeholder:text-zinc-400 outline-none transition-colors hover:border-zinc-300 focus:border-zinc-900 focus:ring-2 focus:ring-zinc-900/10 disabled:bg-zinc-100 disabled:text-zinc-500 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-100 dark:placeholder:text-zinc-500 dark:hover:border-zinc-700 dark:focus:border-zinc-400 dark:focus:ring-zinc-100/10 dark:disabled:bg-zinc-900/60 dark:disabled:text-zinc-500',
  select: 'w-full rounded-lg border border-zinc-200 bg-white px-2.5 py-1.5 text-xs outline-none transition-colors hover:border-zinc-300 focus:border-zinc-900 focus:ring-2 focus:ring-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-900 dark:focus:border-zinc-400',
  textarea: 'w-full rounded-lg border border-zinc-200 bg-white p-2.5 text-xs leading-relaxed text-zinc-950 placeholder:text-zinc-400 outline-none transition-colors hover:border-zinc-300 focus:border-zinc-900 focus:ring-2 focus:ring-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-100 dark:placeholder:text-zinc-500 dark:focus:border-zinc-400 dark:focus:ring-zinc-100/10',
  card: 'rounded-xl border border-zinc-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.03)] dark:border-zinc-800 dark:bg-zinc-900/60 dark:shadow-none',
  subcard: 'rounded-xl border border-zinc-200/80 bg-[#fafafa] p-4 dark:border-zinc-800 dark:bg-zinc-950/70',
  header: 'shrink-0 border-b border-zinc-200/80 bg-white px-7 py-3.5 dark:border-zinc-800 dark:bg-zinc-950',
  label: 'mb-1 block text-xs font-medium text-zinc-600 dark:text-zinc-300',
  checkbox: 'h-3.5 w-3.5 shrink-0 rounded-[4px] border-zinc-300 accent-zinc-900 dark:border-zinc-700 dark:accent-zinc-100',
  th: 'px-3.5 py-2.5 text-left text-[11.5px] font-medium text-zinc-500 dark:text-zinc-400',
  tr: 'hover:bg-zinc-50/80 dark:hover:bg-zinc-800/40',
} as const;

export function PageHeader({
  title, icon, subtitle, badge, back, actions, tabs, className = '',
}: {
  title: ReactNode; icon?: ReactNode; subtitle?: ReactNode; badge?: ReactNode;
  back?: ReactNode; actions?: ReactNode; tabs?: ReactNode; className?: string;
}) {
  return (
    <header className={`shrink-0 border-b border-zinc-200/80 bg-white px-7 dark:border-zinc-800/90 dark:bg-[#09090b] ${tabs ? 'pt-3 pb-0' : ''} ${className}`}>
      <div className={`flex flex-wrap items-center justify-between gap-3 ${tabs ? 'min-h-8' : 'min-h-13 py-2'}`}>
        <div className="flex min-w-0 items-center gap-2.5">
          {back}
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              {icon && <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{icon}</span>}
              <h1 className="truncate text-[15px] font-semibold tracking-[-0.015em] text-zinc-950 dark:text-zinc-100">{title}</h1>
              {badge}
            </div>
            {subtitle && <p className="mt-0.5 truncate text-xs text-zinc-500 dark:text-zinc-400">{subtitle}</p>}
          </div>
        </div>
        {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
      </div>
      {tabs}
    </header>
  );
}

export const toggleItem = <T,>(arr: T[], v: T): T[] => (arr.includes(v) ? arr.filter((x) => x !== v) : [...arr, v]);
export type Tone = 'slate' | 'blue' | 'emerald' | 'amber' | 'red' | 'violet' | 'indigo';

const BADGE_TONES: Record<Tone, string> = {
  slate: 'border-zinc-200 bg-zinc-50 text-zinc-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300',
  blue: 'border-zinc-200 bg-white text-zinc-700 dark:border-zinc-700/80 dark:bg-zinc-900 dark:text-zinc-200',
  emerald: 'border-emerald-200/80 bg-emerald-50/60 text-emerald-700 dark:border-emerald-500/25 dark:bg-emerald-500/10 dark:text-emerald-400',
  amber: 'border-amber-200/80 bg-amber-50/60 text-amber-700 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-400',
  red: 'border-red-200/80 bg-red-50/60 text-red-700 dark:border-red-500/25 dark:bg-red-500/10 dark:text-red-400',
  violet: 'border-zinc-200 bg-zinc-100/70 text-zinc-700 dark:border-zinc-700/80 dark:bg-zinc-800/80 dark:text-zinc-200',
  indigo: 'border-zinc-200 bg-zinc-100/70 text-zinc-700 dark:border-zinc-700/80 dark:bg-zinc-800/80 dark:text-zinc-200',
};

export const Badge = ({ tone = 'slate', size = 'sm', mono, className = '', title, children }: { tone?: Tone; size?: 'sm' | 'md'; mono?: boolean; className?: string; title?: string; children: ReactNode }) => (
  <span title={title} className={`inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-1.5 py-0.5 leading-4 font-medium ${size === 'md' ? 'text-xs' : 'text-[11px]'} ${BADGE_TONES[tone]} ${mono ? 'font-mono' : ''} ${className}`}>{children}</span>
);

const BTN_VARIANTS = {
  primary: 'bg-zinc-950 text-white hover:bg-zinc-800 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white',
  secondary: 'border border-zinc-200 bg-white text-zinc-700 hover:border-zinc-300 hover:bg-zinc-50 hover:text-zinc-950 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-zinc-700 dark:hover:bg-zinc-800',
  ghost: 'text-zinc-600 hover:bg-zinc-100 hover:text-zinc-950 dark:text-zinc-400 dark:hover:bg-zinc-800/80 dark:hover:text-zinc-100',
  soft: 'border border-zinc-200 bg-zinc-50 text-zinc-800 hover:border-zinc-300 hover:bg-zinc-100 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-zinc-700 dark:hover:bg-zinc-800',
  emerald: 'bg-emerald-700 text-white hover:bg-emerald-800 dark:bg-emerald-600 dark:hover:bg-emerald-500',
  emeraldSoft: 'border border-emerald-200/80 bg-emerald-50/60 text-emerald-700 hover:bg-emerald-100/70 dark:border-emerald-500/25 dark:bg-emerald-500/10 dark:text-emerald-400',
  amberSoft: 'border border-amber-200/80 bg-amber-50/60 text-amber-700 hover:bg-amber-100/70 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-400',
  violet: 'bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white',
  danger: 'border border-red-200/80 bg-red-50/50 text-red-700 hover:bg-red-100/70 dark:border-red-500/25 dark:bg-red-500/10 dark:text-red-400',
  dangerSolid: 'bg-red-600 text-white hover:bg-red-700',
} as const;
const BTN_SIZES = { xs: 'min-h-6 rounded-md px-2 py-1 text-[11.5px] leading-4', sm: 'min-h-8 rounded-lg px-3 py-1.5 text-xs', icon: 'min-h-7 min-w-7 rounded-md p-1.5 text-xs' } as const;

export const Btn = ({ variant = 'secondary', size = 'sm', className = '', type = 'button', ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: keyof typeof BTN_VARIANTS; size?: keyof typeof BTN_SIZES }) => (
  <button type={type} {...rest} className={`inline-flex shrink-0 items-center justify-center gap-1.5 font-medium transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 focus-visible:ring-offset-1 disabled:pointer-events-none disabled:opacity-45 dark:focus-visible:ring-zinc-100/25 dark:focus-visible:ring-offset-zinc-950 ${BTN_VARIANTS[variant]} ${BTN_SIZES[size]} ${className}`} />
);

export interface ActionMenuItem {
  id: string;
  label: string;
  icon?: ReactNode;
  danger?: boolean;
  disabled?: boolean;
  onSelect: () => void;
}

export function ActionMenu({ items, label, align = 'right', size = 'icon' }: {
  items: ActionMenuItem[]; label?: string; align?: 'left' | 'right'; size?: 'xs' | 'sm' | 'icon';
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);

  const visibleItems = items.filter(Boolean);

  useLayoutEffect(() => {
    if (!open || !triggerRef.current) return;
    const update = () => {
      const rect = triggerRef.current?.getBoundingClientRect();
      if (!rect) return;
      const menuW = 188;
      const estimatedH = Math.min(320, visibleItems.length * 36 + 16);
      const spaceBelow = window.innerHeight - rect.bottom - 8;
      const top = spaceBelow >= estimatedH || spaceBelow >= rect.top
        ? rect.bottom + 4
        : Math.max(8, rect.top - estimatedH - 4);
      const rawLeft = align === 'right' ? rect.right - menuW : rect.left;
      const left = Math.max(8, Math.min(rawLeft, window.innerWidth - menuW - 8));
      setPos({ top, left });
    };
    update();
    window.addEventListener('resize', update);
    window.addEventListener('scroll', update, true);
    return () => {
      window.removeEventListener('resize', update);
      window.removeEventListener('scroll', update, true);
    };
  }, [open, align, visibleItems.length]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  if (!visibleItems.length) return null;
  const normalItems = visibleItems.filter((it) => !it.danger);
  const dangerItems = visibleItems.filter((it) => it.danger);

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        aria-label={label || t('更多操作', 'More actions')}
        aria-haspopup="menu"
        aria-expanded={open}
        title={label || t('更多操作', 'More actions')}
        onClick={(e) => { e.stopPropagation(); setOpen((v) => !v); }}
        className={`inline-flex shrink-0 items-center justify-center gap-1 rounded-md border border-zinc-200 bg-white font-medium text-zinc-600 transition-colors duration-150 hover:border-zinc-300 hover:bg-zinc-50 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-zinc-700 dark:hover:bg-zinc-800 ${BTN_SIZES[size]}`}
      >
        <MoreHorizontal className="h-3.5 w-3.5" />
      </button>
      {open && pos && createPortal(
        <div
          ref={menuRef}
          role="menu"
          onClick={(e) => e.stopPropagation()}
          style={{ position: 'fixed', top: pos.top, left: pos.left, width: 188 }}
          className="apex-popover-in z-[75] overflow-hidden rounded-lg border border-zinc-200 bg-white p-1 shadow-[0_12px_32px_-8px_rgba(0,0,0,0.14)] ring-1 ring-black/5 dark:border-zinc-800 dark:bg-zinc-900 dark:ring-black/40"
        >
          {normalItems.map((it) => (
            <button
              key={it.id}
              type="button"
              role="menuitem"
              disabled={it.disabled}
              onClick={() => { setOpen(false); it.onSelect(); }}
              className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs font-medium text-zinc-700 transition-colors hover:bg-zinc-100 hover:text-zinc-950 focus-visible:bg-zinc-100 focus-visible:outline-none disabled:opacity-50 dark:text-zinc-200 dark:hover:bg-zinc-800 dark:focus-visible:bg-zinc-800"
            >
              {it.icon && <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{it.icon}</span>}
              <span className="truncate">{it.label}</span>
            </button>
          ))}
          {normalItems.length > 0 && dangerItems.length > 0 && (
            <div className="my-1 border-t border-zinc-100 dark:border-zinc-800" />
          )}
          {dangerItems.map((it) => (
            <button
              key={it.id}
              type="button"
              role="menuitem"
              disabled={it.disabled}
              onClick={() => { setOpen(false); it.onSelect(); }}
              className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs font-medium text-red-600 transition-colors hover:bg-red-50 focus-visible:bg-red-50 focus-visible:outline-none disabled:opacity-50 dark:text-red-400 dark:hover:bg-red-500/15 dark:focus-visible:bg-red-500/15"
            >
              {it.icon && <span className="shrink-0">{it.icon}</span>}
              <span className="truncate">{it.label}</span>
            </button>
          ))}
        </div>,
        document.body,
      )}
    </>
  );
}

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

export function Pager({ page, totalPages, total, hasMore, loading, pageSize, pageSizes, onPage, onPageSize, className = '' }: {
  page: number; totalPages?: number; total?: number; hasMore?: boolean; loading?: boolean; pageSize?: number; pageSizes?: number[];
  onPage: (next: number) => void; onPageSize?: (sz: number) => void; className?: string;
}) {
  const { t, isEn } = useI18n();
  const nextDisabled = loading || (totalPages !== undefined ? page + 1 >= totalPages : !hasMore);
  return (
    <div className={`flex flex-wrap items-center justify-between gap-2 text-xs text-slate-600 dark:text-zinc-400 ${className}`}>
      <div className="flex items-center gap-3">
        <span>
          {total !== undefined && (isEn ? <><strong className="font-semibold text-slate-700 dark:text-zinc-200">{total}</strong> total · </> : <>共 <strong className="font-semibold text-slate-700 dark:text-zinc-200">{total}</strong> 条 · </>)}
          {totalPages !== undefined
            ? t('第 {p} / {total} 页', 'Page {p} / {total}', { p: page + 1, total: Math.max(1, totalPages) })
            : t('第 {p} 页', 'Page {p}', { p: page + 1 })}
        </span>
        {pageSizes && onPageSize && pageSize && (
          <Select
            size="xs"
            searchable={false}
            menuMinWidth={104}
            ariaLabel={t('每页条数', 'Items per page')}
            value={String(pageSize)}
            onChange={(v) => onPageSize(Number(v))}
            className="w-[104px]"
            options={pageSizes.map((sz) => ({ value: String(sz), label: t('{sz} 条/页', '{sz} / page', { sz }) }))}
          />
        )}
      </div>
      <div className="flex items-center gap-1.5">
        <Btn size="xs" disabled={loading || page <= 0} onClick={() => onPage(page - 1)}><ChevronLeft className="h-3.5 w-3.5" /> {t('上一页', 'Prev')}</Btn>
        <Btn size="xs" disabled={nextDisabled} onClick={() => onPage(page + 1)}>{t('下一页', 'Next')} <ChevronRight className="h-3.5 w-3.5" /></Btn>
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
  const { t } = useI18n();
  const titleId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);
  useDialogA11y(open, dialogRef, onClose);
  if (!open) return null;
  return (
    <div className="apex-backdrop-in fixed inset-0 z-50 grid place-items-center bg-black/45 p-5 backdrop-blur-[2px]" onClick={closeOnBackdrop ? onClose : undefined}>
      <div ref={dialogRef} tabIndex={-1} role="dialog" aria-modal="true" aria-labelledby={titleId} onClick={(e) => e.stopPropagation()} className={`apex-modal-in flex max-h-[88vh] w-full flex-col overflow-hidden rounded-xl border border-zinc-200 bg-white shadow-[0_24px_60px_-12px_rgba(0,0,0,0.24)] outline-none dark:border-zinc-800 dark:bg-zinc-900 ${wide ? MODAL_WIDTHS['3xl'] : MODAL_WIDTHS[size]} ${dialogClassName}`}>
        <div className="shrink-0 border-b border-zinc-200 bg-white dark:border-zinc-800 dark:bg-zinc-900">
          <div className={`flex items-center justify-between gap-3 px-5 ${headerBottom ? 'pt-3.5 pb-0' : 'py-3.5'}`}>
            <div className="flex min-w-0 items-center gap-3"><h3 id={titleId} className="truncate text-[14.5px] font-semibold tracking-[-0.01em] text-zinc-950 dark:text-zinc-100">{title}</h3>{headerExtra}</div>
            <Btn variant="ghost" size="icon" aria-label={t('关闭', 'Close')} onClick={onClose}><X className="h-4 w-4" /></Btn>
          </div>
          {headerBottom && <div className="px-5">{headerBottom}</div>}
        </div>
        <div ref={bodyRef} className="flex-1 overflow-x-hidden overflow-y-auto px-5 py-4">{children}</div>
        {footer && <div className="flex shrink-0 items-center justify-end gap-2 border-t border-zinc-200 bg-[#fafafa] px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/60">{footer}</div>}
      </div>
    </div>
  );
}

export function Drawer({ open, title, subtitle, width = 'max-w-2xl', bodyClassName, onClose, headerExtra, footer, children }: {
  open: boolean; title: ReactNode; subtitle?: ReactNode; width?: string; bodyClassName?: string;
  onClose: () => void; headerExtra?: ReactNode; footer?: ReactNode; children: ReactNode;
}) {
  const { t } = useI18n();
  const titleId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);
  useDialogA11y(open, dialogRef, onClose);
  if (!open) return null;
  return (
    <div className="apex-backdrop-in fixed inset-0 z-50 flex justify-end bg-black/45 backdrop-blur-[2px]" onClick={onClose}>
      <div ref={dialogRef} tabIndex={-1} role="dialog" aria-modal="true" aria-labelledby={titleId} onClick={(e) => e.stopPropagation()} className={`apex-drawer-in flex h-full w-full flex-col border-l border-zinc-200 bg-white shadow-2xl outline-none dark:border-zinc-800 dark:bg-zinc-900 ${width}`}>
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-zinc-200 px-5 py-3.5 dark:border-zinc-800">
          <div className="min-w-0">
            <div id={titleId} className="flex items-center gap-2 truncate text-[14.5px] font-semibold tracking-[-0.01em] text-zinc-950 dark:text-zinc-100">{title}</div>
            {subtitle && <div className="mt-0.5 truncate text-xs text-zinc-500 dark:text-zinc-400">{subtitle}</div>}
          </div>
          <div className="flex shrink-0 items-center gap-2">{headerExtra}<Btn variant="ghost" size="icon" aria-label={t('关闭', 'Close')} onClick={onClose}><X className="h-4 w-4" /></Btn></div>
        </div>
        <div className={bodyClassName ?? 'flex-1 overflow-x-hidden overflow-y-auto px-5 py-4'}>{children}</div>
        {footer && <div className="flex shrink-0 items-center justify-end gap-2 border-t border-zinc-200 bg-[#fafafa] px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/60">{footer}</div>}
      </div>
    </div>
  );
}

export function Field({ label, hint, extra, htmlFor, className = '', children }: { label: ReactNode; hint?: ReactNode; extra?: ReactNode; htmlFor?: string; className?: string; children: ReactNode }) {
  const autoId = useId();
  const hintId = `${autoId}-hint`;
  let boundFor = htmlFor;
  let content = children;
  if (!boundFor && isValidElement(children)) {
    const child = children as ReactElement<{ id?: string; 'aria-describedby'?: string }>;
    if (typeof child.type === 'string' && (child.type === 'input' || child.type === 'textarea' || child.type === 'select')) {
      const targetId = child.props.id || autoId;
      boundFor = targetId;
      const nextDescribedBy = hint ? [child.props['aria-describedby'], hintId].filter(Boolean).join(' ') : child.props['aria-describedby'];
      content = cloneElement(child, { id: targetId, ...(nextDescribedBy ? { 'aria-describedby': nextDescribedBy } : {}) });
    }
  }
  return (
    <div className={`min-w-0 ${className}`}>
      <div className="mb-1 flex items-center justify-between gap-2"><label htmlFor={boundFor} className="block text-xs font-medium text-slate-600 dark:text-zinc-300">{label}</label>{extra}</div>
      {content}
      {hint && <p id={hintId} className="mt-1 text-[11px] text-slate-500 dark:text-zinc-400">{hint}</p>}
    </div>
  );
}

export const SectionCard = ({ title, icon, extra, subtle = true, className = '', children }: { title?: ReactNode; icon?: ReactNode; extra?: ReactNode; subtle?: boolean; className?: string; children: ReactNode }) => (
  <div className={`space-y-3 ${subtle ? CLS.subcard : `${CLS.card} p-4`} ${className}`}>
    {(title || extra) && <div className="flex flex-wrap items-center justify-between gap-2"><div className="flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-zinc-100">{icon}<span>{title}</span></div>{extra}</div>}
    {children}
  </div>
);

export interface TabItem<K extends string = string> { id: K; label: string; badge?: string | number; icon?: React.ComponentType<{ className?: string }> }

export function Tabs<K extends string>({ items, value, onChange, variant = 'pill', nowrap = false, centered = false, className = '' }: {
  items: readonly TabItem<K>[]; value: K; onChange: (v: K) => void; variant?: 'pill' | 'underline' | 'bar'; nowrap?: boolean; centered?: boolean; className?: string;
}) {
  const underline = variant === 'underline', bar = variant === 'bar';
  return (
    <nav role="tablist" className={underline ? `mt-3 -mb-px flex ${nowrap ? 'flex-nowrap overflow-x-auto' : 'flex-wrap'} items-center ${centered ? 'w-full justify-center gap-7' : 'gap-5'} ${className}` : `inline-flex ${nowrap ? 'flex-nowrap overflow-x-auto' : 'flex-wrap'} items-center border border-zinc-200 bg-zinc-100/75 text-xs dark:border-zinc-800 dark:bg-zinc-900 ${bar ? 'flex w-full gap-1 rounded-lg p-1' : 'gap-0.5 rounded-md p-0.5'} ${className}`}>
      {items.map((t) => {
        const active = value === t.id, Icon = t.icon;
        const cls = underline
          ? `inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap border-b-[1.5px] pb-2.5 text-[12.5px] font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 ${active ? 'border-zinc-950 text-zinc-950 dark:border-zinc-100 dark:text-zinc-100' : 'border-transparent text-zinc-500 hover:border-zinc-300 hover:text-zinc-900 dark:text-zinc-400 dark:hover:border-zinc-700 dark:hover:text-zinc-200'}`
          : `inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 ${bar ? 'min-h-7 rounded-md px-3 py-1' : 'min-h-6 rounded-[5px] px-2.5 py-1'} ${active ? 'bg-white text-zinc-950 shadow-2xs ring-1 ring-zinc-200/80 dark:bg-zinc-800 dark:text-zinc-50 dark:ring-zinc-700/80' : 'text-zinc-600 hover:text-zinc-950 dark:text-zinc-400 dark:hover:text-zinc-100'}`;
        return (
          <button key={t.id} type="button" role="tab" aria-selected={active} onClick={() => onChange(t.id)} className={cls}>
            {Icon && <Icon className="h-3.5 w-3.5" />}<span>{t.label}</span>
            {t.badge !== undefined && t.badge !== '' && <span className={`rounded-[4px] px-1.5 py-0.2 font-mono text-[10.5px] ${active ? 'bg-zinc-100 text-zinc-800 dark:bg-zinc-700 dark:text-zinc-200' : 'bg-zinc-200/70 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400'}`}>{t.badge}</span>}
          </button>
        );
      })}
    </nav>
  );
}

export function CheckCard({ checked, onClick, title, code, desc, meta, radio, className = '' }: {
  checked: boolean; onClick: () => void; title: ReactNode; code?: string; desc?: ReactNode;
  meta?: ReactNode; accent?: 'blue' | 'violet'; radio?: boolean; className?: string;
}) {
  const on = 'border-zinc-900 bg-zinc-50/90 ring-1 ring-zinc-900 dark:border-zinc-200 dark:bg-zinc-800/70 dark:ring-zinc-200';
  const box = 'border-zinc-900 bg-zinc-900 text-white dark:border-zinc-100 dark:bg-zinc-100 dark:text-zinc-950';
  return (
    <button type="button" aria-pressed={checked} onClick={onClick} className={`flex items-start justify-between gap-2.5 rounded-lg border p-2.5 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 ${checked ? on : 'border-zinc-200 bg-white hover:border-zinc-300 dark:border-zinc-800 dark:bg-zinc-900 dark:hover:border-zinc-700'} ${className}`}>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5"><span className="truncate text-xs font-semibold text-zinc-950 dark:text-zinc-100">{title}</span>{code && <code className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{code}</code>}{meta}</div>
        {desc && <p className="mt-0.5 line-clamp-2 text-[11px] leading-relaxed text-zinc-500 dark:text-zinc-400">{desc}</p>}
      </div>
      <span className={`mt-0.5 grid h-4 w-4 shrink-0 place-items-center border ${radio ? 'rounded-full' : 'rounded-[4px]'} ${checked ? box : 'border-zinc-300 bg-white dark:border-zinc-700 dark:bg-zinc-950'}`}>{checked && <Check className="h-2.5 w-2.5" />}</span>
    </button>
  );
}

export const ToggleChip = ({ active, onClick, label, title, className = '' }: { active: boolean; onClick: () => void; label: ReactNode; accent?: 'blue' | 'violet'; title?: string; className?: string }) => (
  <button type="button" aria-pressed={active} title={title} onClick={onClick} className={`min-h-6 rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 ${active ? 'border-zinc-900 bg-zinc-900 text-white dark:border-zinc-100 dark:bg-zinc-100 dark:text-zinc-950' : 'border-zinc-200 bg-white text-zinc-700 hover:border-zinc-300 hover:bg-zinc-50 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-zinc-700'} ${className}`}>{label}</button>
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
          <input value={row.key} onChange={(e) => update(idx, { key: e.target.value })} placeholder={keyPlaceholder} aria-label={keyPlaceholder} className={`${CLS.input} font-mono`} />
          <input type={row.secret ? 'password' : 'text'} value={row.value} onChange={(e) => update(idx, { value: e.target.value })} placeholder={row.secret && row.hasValue ? t('已保存，留空保持不变', 'Saved, leave blank to keep') : valPlaceholder} aria-label={valPlaceholder} className={`${CLS.input} font-mono`} />
          {secretToggle && (
            <button type="button" aria-pressed={Boolean(row.secret)} title={t('开启后接口与界面自动脱敏隐藏', 'Automatically masked in API and UI when enabled')} onClick={() => update(idx, { secret: !row.secret })} className={`inline-flex min-h-7 items-center gap-1 rounded-lg border px-2 py-1.5 text-[11px] font-medium transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/45 ${row.secret ? 'border-amber-300 bg-amber-50 text-amber-700 dark:border-amber-500/40 dark:bg-amber-500/15 dark:text-amber-300' : 'border-slate-200 bg-white text-slate-600 dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-400'}`}>
              <KeyRound className="h-3 w-3" /> {t('敏感', 'Secret')}
            </button>
          )}
          <Btn variant="ghost" size="icon" aria-label={t('删除此项', 'Remove row')} onClick={() => remove(idx)} className="hover:bg-red-50 hover:text-red-600"><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ))}
      <Btn size="xs" onClick={() => onChange([...rows, { key: '', value: '', secret: false, hasValue: false }])}><Plus className="h-3 w-3" /> {addLabel || t('添加一项', 'Add Row')}</Btn>
    </div>
  );
}

export function CodeBox({ code, title, lang, onCopy, headerExtra, className = '' }: { code: string; title?: ReactNode; lang?: string; onCopy?: (text: string) => void; headerExtra?: ReactNode; className?: string }) {
  const { t } = useI18n();
  return (
    <div className={`min-w-0 max-w-full overflow-hidden rounded-lg border border-zinc-200 bg-[#fafafa] dark:border-zinc-800 dark:bg-zinc-950 ${className}`}>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-200 bg-zinc-100/70 px-3 py-1.5 text-xs dark:border-zinc-800 dark:bg-zinc-900">
        <div className="flex min-w-0 flex-wrap items-center gap-2 font-mono text-[11px] text-zinc-600 dark:text-zinc-300">
          {title && <span className="truncate font-semibold text-zinc-900 dark:text-zinc-100">{title}</span>}
          {lang && <span className="text-zinc-500 dark:text-zinc-400">{lang}</span>}{headerExtra}
        </div>
        {onCopy && <Btn variant="secondary" size="xs" className="shrink-0" onClick={() => onCopy(code)}><Copy className="h-3 w-3" /> {t('复制', 'Copy')}</Btn>}
      </div>
      <pre className="max-w-full overflow-x-auto p-3.5 font-mono text-[12px] leading-relaxed text-zinc-900 dark:text-zinc-100"><code>{code}</code></pre>
    </div>
  );
}

export function SearchInput({ value, onChange, placeholder, ariaLabel, className = 'w-56' }: { value: string; onChange: (v: string) => void; placeholder?: string; ariaLabel?: string; className?: string }) {
  const { t } = useI18n();
  const ph = placeholder ?? t('搜索...', 'Search...');
  return (
    <div className={`relative ${className}`}>
      <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-zinc-400 dark:text-zinc-500" />
      <input value={value} onChange={(e) => onChange(e.target.value)} placeholder={ph} aria-label={ariaLabel ?? ph} className={`${CLS.input} pl-8`} />
    </div>
  );
}

export const StatCard = ({ label, value, sub, icon, className = '' }: { label: string; value: ReactNode; sub?: ReactNode; icon?: ReactNode; className?: string }) => (
  <div className={`rounded-xl border border-zinc-200/90 bg-white px-5 py-4 shadow-[0_1px_2px_rgba(9,9,11,0.03)] transition-colors hover:border-zinc-300/90 dark:border-zinc-800 dark:bg-zinc-900/60 dark:shadow-none dark:hover:border-zinc-700/80 ${className}`}>
    <div className="flex items-center justify-between gap-2 text-xs font-medium text-zinc-500 dark:text-zinc-400"><span>{label}</span>{icon}</div>
    <div className="mt-2 font-mono text-2xl leading-7 font-semibold tracking-tight text-zinc-950 dark:text-zinc-50">{value}</div>
    {sub && <div className="mt-1.5 truncate text-[11.5px] text-zinc-500 dark:text-zinc-400">{sub}</div>}
  </div>
);

export const EmptyState = ({ icon, title, desc, action, compact = false }: { icon?: ReactNode; title: string; desc?: ReactNode; action?: ReactNode; compact?: boolean }) => (
  <div className={`flex w-full flex-col items-center justify-center px-6 text-center ${compact ? 'rounded-lg py-10' : 'rounded-xl border border-dashed border-zinc-200/90 bg-[#fafafa] py-14 dark:border-zinc-800 dark:bg-zinc-900/40'}`}>
    <h2 className="flex items-center justify-center gap-2 text-sm font-semibold text-zinc-900 dark:text-zinc-100">
      {icon && <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{icon}</span>}
      <span>{title}</span>
    </h2>
    {desc && <p className="mt-1.5 max-w-md text-xs leading-relaxed text-zinc-500 dark:text-zinc-400">{desc}</p>}
    {action && <div className="mt-4 flex flex-wrap justify-center gap-2">{action}</div>}
  </div>
);

export function CardSkeletonGrid({ count = 6, cols = 'md:grid-cols-2 lg:grid-cols-3' }: { count?: number; cols?: string }) {
  return (
    <div aria-hidden="true" className={`grid grid-cols-1 gap-3 ${cols}`}>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className={`${CLS.card} space-y-3 p-4`}>
          <div className="flex items-center justify-between gap-2">
            <div className="h-4 w-2/5 animate-pulse rounded bg-slate-200/80 dark:bg-zinc-800" />
            <div className="h-4 w-14 animate-pulse rounded bg-slate-200/70 dark:bg-zinc-800" />
          </div>
          <div className="h-3 w-4/5 animate-pulse rounded bg-slate-100 dark:bg-zinc-800/70" />
          <div className="h-3 w-3/5 animate-pulse rounded bg-slate-100 dark:bg-zinc-800/70" />
        </div>
      ))}
    </div>
  );
}

export const AdvancedSection = ({ open, onToggle, label, children }: { open: boolean; onToggle: () => void; label: string; children: ReactNode }) => (
  <div className="border-t border-slate-100 pt-2.5 dark:border-zinc-800">
    <button type="button" aria-expanded={open} onClick={onToggle} className="inline-flex items-center gap-1.5 rounded-md text-xs font-medium text-slate-600 transition hover:text-slate-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/45 dark:text-zinc-400 dark:hover:text-zinc-200">
      {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
      <span>{label}</span>
    </button>
    {open && <div className="mt-3 space-y-3">{children}</div>}
  </div>
);

export function Spinner({ label, className = 'py-14' }: { label?: string; className?: string }) {
  const { t } = useI18n();
  return <div role="status" className={`flex items-center justify-center gap-2 text-xs text-slate-500 dark:text-zinc-400 ${className}`}><Loader2 className="h-4 w-4 animate-spin" /><span>{label ?? t('加载中...', 'Loading...')}</span></div>;
}
