import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronsUpDown, Search, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';

export interface SelectOption<V extends string = string> {
  value: V;
  label: ReactNode;
  searchText?: string;
  description?: ReactNode;
  badge?: ReactNode;
  disabled?: boolean;
}

export interface SelectProps<V extends string = string> {
  id?: string;
  value: V;
  onChange: (value: V) => void;
  options: readonly SelectOption<V>[];
  placeholder?: string;
  disabled?: boolean;
  searchable?: boolean;
  searchPlaceholder?: string;
  emptyText?: string;
  size?: 'xs' | 'sm';
  variant?: 'default' | 'pill';
  placement?: 'auto' | 'top' | 'bottom';
  menuMinWidth?: number;
  align?: 'left' | 'right';
  leading?: ReactNode;
  renderTriggerLabel?: (selected: SelectOption<V> | null) => ReactNode;
  className?: string;
  triggerClassName?: string;
  ariaLabel?: string;
  ariaDescribedBy?: string;
  ariaInvalid?: boolean;
  mono?: boolean;
}

function optionText(opt: SelectOption): string {
  if (opt.searchText) return opt.searchText;
  const parts: string[] = [];
  if (typeof opt.label === 'string' || typeof opt.label === 'number') parts.push(String(opt.label));
  if (typeof opt.description === 'string' || typeof opt.description === 'number') parts.push(String(opt.description));
  parts.push(String(opt.value));
  return parts.join(' ');
}

export function Select<V extends string = string>({
  id,
  value,
  onChange,
  options,
  placeholder,
  disabled = false,
  searchable,
  searchPlaceholder,
  emptyText,
  size = 'sm',
  variant = 'default',
  placement = 'auto',
  menuMinWidth,
  align = 'left',
  leading,
  renderTriggerLabel,
  className = '',
  triggerClassName = '',
  ariaLabel,
  ariaDescribedBy,
  ariaInvalid = false,
  mono = false,
}: SelectProps<V>) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const [activeIdx, setActiveIdx] = useState(-1);
  const [menuPos, setMenuPos] = useState<{ top: number; left: number; width: number; maxListHeight: number } | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  const showSearch = searchable ?? options.length >= 10;

  const selectedOption = useMemo(
    () => options.find((o) => o.value === value) ?? null,
    [options, value],
  );

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return options;
    return options.filter((o) => optionText(o).toLowerCase().includes(q));
  }, [options, search]);

  useLayoutEffect(() => {
    if (!open) {
      setMenuPos(null);
      return;
    }
    const update = () => {
      const rect = rootRef.current?.getBoundingClientRect();
      if (!rect) return;
      const minW = menuMinWidth ?? Math.min(240, Math.max(rect.width, 152));
      const width = Math.min(window.innerWidth - 16, Math.max(rect.width, minW));
      const rawLeft = align === 'right' ? rect.right - width : rect.left;
      const left = Math.max(8, Math.min(rawLeft, window.innerWidth - width - 8));
      const searchHeight = showSearch ? 46 : 0;
      const measuredH = menuRef.current?.offsetHeight;
      const estMenuHeight = measuredH ?? Math.min(264 + searchHeight + 12, filtered.length * 36 + searchHeight + 16);
      const spaceBelow = window.innerHeight - rect.bottom - 10;
      const spaceAbove = rect.top - 10;
      const placeAbove = placement === 'top'
        ? spaceAbove >= 120 || spaceAbove >= spaceBelow
        : placement === 'bottom'
          ? false
          : spaceBelow < Math.min(estMenuHeight, 200) && spaceAbove > spaceBelow;
      const avail = Math.max(120, placeAbove ? spaceAbove : spaceBelow);
      const maxListHeight = Math.min(264, Math.max(96, avail - searchHeight - 12));
      const finalMenuH = Math.min(estMenuHeight, maxListHeight + searchHeight + 12);
      const top = placeAbove
        ? Math.max(8, rect.top - finalMenuH - 6)
        : Math.min(window.innerHeight - 48, rect.bottom + 6);
      setMenuPos({ top, left, width, maxListHeight });
    };
    update();
    const raf = requestAnimationFrame(update);
    window.addEventListener('resize', update);
    window.addEventListener('scroll', update, true);
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener('resize', update);
      window.removeEventListener('scroll', update, true);
    };
  }, [open, align, placement, menuMinWidth, showSearch, filtered.length]);

  useEffect(() => {
    if (!open) return;
    if (showSearch) {
      requestAnimationFrame(() => inputRef.current?.focus());
    }
    const idx = filtered.findIndex((o) => o.value === value && !o.disabled);
    setActiveIdx(idx >= 0 ? idx : filtered.findIndex((o) => !o.disabled));
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (rootRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setOpen(false);
      setSearch('');
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        setSearch('');
        triggerRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey, true);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey, true);
    };
  }, [open, showSearch]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!open) return;
    if (activeIdx >= filtered.length || (activeIdx >= 0 && filtered[activeIdx]?.disabled)) {
      setActiveIdx(filtered.findIndex((o) => !o.disabled));
    }
  }, [filtered, open, activeIdx]);

  const commit = (opt: SelectOption<V>) => {
    if (opt.disabled) return;
    onChange(opt.value);
    setOpen(false);
    setSearch('');
  };

  const moveHighlight = (delta: 1 | -1) => {
    if (!filtered.length) return;
    const len = filtered.length;
    let next = activeIdx < 0 ? (delta > 0 ? 0 : len - 1) : (activeIdx + delta + len) % len;
    for (let i = 0; i < len; i++) {
      if (!filtered[next]?.disabled) {
        setActiveIdx(next);
        return;
      }
      next = (next + delta + len) % len;
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (!open) { setOpen(true); setSearch(''); }
      else moveHighlight(1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) { setOpen(true); setSearch(''); }
      else moveHighlight(-1);
    } else if (e.key === 'Enter' && open) {
      e.preventDefault();
      if (activeIdx >= 0 && filtered[activeIdx] && !filtered[activeIdx].disabled) {
        commit(filtered[activeIdx]);
      }
    }
  };

  const isPill = variant === 'pill';
  const sizeCls = size === 'xs'
    ? 'h-7 rounded-md px-2.5 text-xs'
    : 'min-h-[34px] rounded-md px-3 py-1.5 text-[13px]';

  const triggerText = renderTriggerLabel
    ? renderTriggerLabel(selectedOption)
    : selectedOption
      ? selectedOption.label
      : (placeholder ?? t('请选择...', 'Select...'));

  const invalidCls = ariaInvalid
    ? 'border-red-400 focus:border-red-500 focus:ring-red-500/20 dark:border-red-500/70'
    : 'border-zinc-200/95 hover:border-zinc-300 focus:border-indigo-500/70 focus:ring-indigo-500/20 dark:border-zinc-800 dark:hover:border-zinc-700 dark:focus:border-indigo-400/70';

  return (
    <div ref={rootRef} className={`relative ${isPill ? 'inline-block' : ''} ${className}`}>
      <button
        id={id}
        ref={triggerRef}
        type="button"
        disabled={disabled}
        aria-label={ariaLabel}
        aria-describedby={ariaDescribedBy}
        aria-invalid={ariaInvalid || undefined}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => { if (!disabled) { setOpen((o) => !o); setSearch(''); } }}
        onKeyDown={handleKeyDown}
        className={isPill
          ? `inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-left text-xs font-medium transition-colors focus:ring-2 focus:ring-indigo-500/20 focus:outline-none disabled:cursor-not-allowed disabled:opacity-55 ${open ? 'border-indigo-500/70 ring-2 ring-indigo-500/15 dark:border-indigo-400/70' : ''} ${mono ? 'font-mono' : ''} ${triggerClassName}`
          : `flex w-full items-center justify-between gap-2 border bg-white text-left transition-colors focus:ring-2 focus:outline-none disabled:cursor-not-allowed disabled:bg-zinc-100 disabled:text-zinc-500 disabled:opacity-70 dark:bg-[#161923] dark:text-zinc-100 dark:disabled:bg-zinc-900/60 dark:disabled:text-zinc-400 ${sizeCls} ${invalidCls} ${open ? 'border-indigo-500/70 ring-2 ring-indigo-500/15 dark:border-indigo-400/70' : ''} ${mono ? 'font-mono' : ''} ${triggerClassName}`
        }
      >
        {leading}
        <span className={isPill
          ? 'min-w-0 truncate'
          : `min-w-0 flex-1 truncate ${selectedOption ? 'text-zinc-900 dark:text-zinc-100' : 'text-zinc-500 dark:text-zinc-400'}`
        }>
          {triggerText}
        </span>
        <ChevronsUpDown className={`${isPill ? 'h-3 w-3 opacity-70' : 'h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400'} shrink-0`} />
      </button>

      {open && menuPos && createPortal(
        <div
          ref={menuRef}
          style={{ position: 'fixed', top: menuPos.top, left: menuPos.left, width: menuPos.width }}
          className="apex-popover-in z-[70] overflow-hidden rounded-lg border border-zinc-200/90 bg-white p-1.5 shadow-[0_14px_36px_-10px_rgba(15,23,42,0.16)] ring-1 ring-black/[0.04] dark:border-zinc-800 dark:bg-[#171B26] dark:ring-white/[0.05]"
        >
          {showSearch && (
            <div className="mb-1.5 border-b border-zinc-100 px-1 pt-0.5 pb-1.5 dark:border-zinc-800">
              <div className="relative">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-zinc-500 dark:text-zinc-400" />
                <input
                  ref={inputRef}
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  onKeyDown={handleKeyDown}
                  placeholder={searchPlaceholder ?? t('搜索选项...', 'Search options...')}
                  className="w-full rounded-md border border-zinc-200 bg-[#F7F8FB] py-1.5 pr-6 pl-8 text-xs text-zinc-900 placeholder:text-zinc-500 outline-none focus:border-indigo-500/70 focus:bg-white dark:border-zinc-700/80 dark:bg-[#0D1017] dark:text-zinc-100 dark:placeholder:text-zinc-400 dark:focus:border-indigo-400/70"
                />
                {search && (
                  <button type="button" aria-label={t('清空搜索', 'Clear search')} onClick={() => setSearch('')} className="absolute top-1/2 right-2 -translate-y-1/2 text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-100">
                    <X className="h-3 w-3" />
                  </button>
                )}
              </div>
            </div>
          )}
          <div role="listbox" style={{ maxHeight: menuPos.maxListHeight }} className="sidebar-scroll space-y-0.5 overflow-y-auto">
            {filtered.length === 0 ? (
              <div className="py-5 text-center text-xs text-zinc-500 dark:text-zinc-400">
                {emptyText ?? t('暂无匹配选项', 'No matching options')}
              </div>
            ) : filtered.map((opt, idx) => {
              const selected = opt.value === value;
              const highlighted = idx === activeIdx;
              return (
                <button
                  key={`${opt.value}-${idx}`}
                  type="button"
                  role="option"
                  disabled={opt.disabled}
                  aria-selected={selected}
                  onMouseEnter={() => { if (!opt.disabled) setActiveIdx(idx); }}
                  onClick={() => commit(opt)}
                  className={`flex w-full items-center justify-between gap-2 rounded-md px-2.5 py-1.5 text-left text-[12.5px] transition-colors ${
                    opt.disabled
                      ? 'cursor-not-allowed text-zinc-400 opacity-50 dark:text-zinc-500'
                      : selected
                        ? 'bg-indigo-50/85 font-medium text-indigo-950 dark:bg-indigo-500/15 dark:text-indigo-100'
                        : highlighted
                          ? 'bg-zinc-100 text-zinc-950 dark:bg-zinc-800/80 dark:text-zinc-50'
                          : 'text-zinc-700 hover:bg-zinc-100/80 dark:text-zinc-300 dark:hover:bg-zinc-800/70'
                  }`}
                >
                  <div className="min-w-0 flex-1">
                    <div className={`flex items-center gap-1.5 ${mono ? 'font-mono' : ''}`}>
                      <span className="truncate">{opt.label}</span>
                      {opt.badge}
                    </div>
                    {opt.description && (
                      <div className="mt-0.5 truncate text-[11.5px] font-normal text-zinc-500 dark:text-zinc-400">
                        {opt.description}
                      </div>
                    )}
                  </div>
                  {selected && <Check className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />}
                </button>
              );
            })}
          </div>
        </div>,
        document.body,
      )}
    </div>
  );
}
