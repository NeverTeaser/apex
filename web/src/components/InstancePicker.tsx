import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronsUpDown, Search, X } from 'lucide-react';
import { getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask } from '../types/api';
import { CLS } from './ui';

export function InstancePicker({
  tasks, value, onChange, allowAll = false, allLabel, customLabel, placeholder, disabled = false, className = '',
}: {
  tasks: AXTask[];
  value: string;
  onChange: (next: string) => void;
  allowAll?: boolean;
  allLabel?: string;
  customLabel?: string;
  placeholder?: string;
  disabled?: boolean;
  className?: string;
}) {
  const { lang, t } = useI18n();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const [menuPos, setMenuPos] = useState<{ top: number; left: number; width: number } | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useLayoutEffect(() => {
    if (!open) { setMenuPos(null); return; }
    const update = () => {
      const rect = rootRef.current?.getBoundingClientRect();
      if (!rect) return;
      const width = Math.max(rect.width, 240);
      const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
      const estHeight = 320;
      const spaceBelow = window.innerHeight - rect.bottom;
      const top = spaceBelow < 200 && rect.top > spaceBelow
        ? Math.max(8, rect.top - estHeight - 6)
        : rect.bottom + 6;
      setMenuPos({ top, left, width });
    };
    update();
    window.addEventListener('resize', update);
    window.addEventListener('scroll', update, true);
    return () => {
      window.removeEventListener('resize', update);
      window.removeEventListener('scroll', update, true);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    requestAnimationFrame(() => inputRef.current?.focus());
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (rootRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false); };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDown); document.removeEventListener('keydown', onKey); };
  }, [open]);

  const activeTask = useMemo(() => tasks.find((tk) => tk.metadata.name === value), [tasks, value]);
  const activeStatus = activeTask ? getTaskStatusInfo(activeTask, lang) : null;

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return tasks;
    return tasks.filter((tk) => {
      const name = String(tk.metadata?.name ?? '');
      const runner = runnerDisplayName(getTaskRunner(tk), lang);
      const st = getTaskStatusInfo(tk, lang).label;
      return `${name} ${runner} ${st}`.toLowerCase().includes(q);
    });
  }, [tasks, search, lang]);

  const labelText = customLabel || value || (allowAll ? (allLabel || t('全部 Agent', 'All Agents')) : (placeholder || t('选择 Agent', 'Select Agent')));

  return (
    <div ref={rootRef} className={`relative ${className}`}>
      <button
        type="button"
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => { if (!disabled) { setOpen((o) => !o); setSearch(''); } }}
        className="flex h-7 w-full items-center justify-between gap-2 rounded-md border border-zinc-200 bg-white px-2.5 text-left text-xs font-medium text-zinc-700 transition hover:border-zinc-300 focus:border-indigo-500/70 focus:ring-2 focus:ring-indigo-500/20 focus:outline-none disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-100 dark:hover:border-zinc-700"
      >
        <span className="flex min-w-0 items-center gap-1.5">
          {activeStatus && <span className={`h-2 w-2 shrink-0 rounded-full ${activeStatus.tone === 'ok' ? 'bg-emerald-500' : 'bg-amber-500'}`} />}
          <span className="truncate">{labelText}</span>
        </span>
        <span className="flex shrink-0 items-center gap-1 text-[11px] text-zinc-500 dark:text-zinc-400">
          {activeTask && <span className="max-w-[72px] truncate">{runnerDisplayName(getTaskRunner(activeTask), lang)}</span>}
          <ChevronsUpDown className="h-3.5 w-3.5" />
        </span>
      </button>

      {open && menuPos && createPortal(
        <div
          ref={menuRef}
          style={{ position: 'fixed', top: menuPos.top, left: menuPos.left, width: menuPos.width }}
          className="z-[60] overflow-hidden rounded-xl border border-zinc-200 bg-white shadow-lg dark:border-zinc-700 dark:bg-[#151822]"
        >
          <div className="border-b border-zinc-100 p-2 dark:border-zinc-800">
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-zinc-400" />
              <input
                ref={inputRef}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && filtered.length > 0) {
                    e.preventDefault();
                    onChange(filtered[0].metadata.name);
                    setOpen(false);
                    setSearch('');
                  }
                }}
                placeholder={t('搜索 Agent 名称、运行时或状态', 'Search Agent name, runtime, or status')}
                className={`${CLS.input} py-1 pr-7 pl-8 text-[11.5px]`}
              />
              {search && (
                <button type="button" onClick={() => setSearch('')} className="absolute top-1/2 right-2 -translate-y-1/2 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200">
                  <X className="h-3 w-3" />
                </button>
              )}
            </div>
          </div>
          <div role="listbox" className="max-h-64 overflow-y-auto p-1">
            {allowAll && !search.trim() && (
              <button
                type="button"
                role="option"
                aria-selected={!value && !customLabel}
                onClick={() => { onChange(''); setOpen(false); setSearch(''); }}
                className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${!value && !customLabel ? 'bg-indigo-50 font-semibold text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300' : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-200 dark:hover:bg-zinc-800'}`}
              >
                <span>{allLabel || t('全部 Agent', 'All Agents')}</span>
                {!value && !customLabel && <Check className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />}
              </button>
            )}
            {!filtered.length ? (
              <div className="py-6 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('未找到匹配的 Agent', 'No matching agents')}</div>
            ) : filtered.map((task) => {
              const name = task.metadata.name, st = getTaskStatusInfo(task, lang), isCur = name === value && !customLabel;
              return (
                <button
                  key={name}
                  type="button"
                  role="option"
                  aria-selected={isCur}
                  onClick={() => { onChange(name); setOpen(false); setSearch(''); }}
                  className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left transition ${isCur ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300' : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-200 dark:hover:bg-zinc-800'}`}
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className={`h-2 w-2 shrink-0 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : 'bg-amber-500'}`} />
                      <span className="truncate text-xs font-semibold">{name}</span>
                    </div>
                    <div className="mt-0.5 flex items-center gap-1.5 pl-3.5 text-[11px] text-zinc-500 dark:text-zinc-400">
                      <span className="truncate">{runnerDisplayName(getTaskRunner(task), lang)}</span>
                      <span>·</span>
                      <span className="shrink-0">{st.label}</span>
                    </div>
                  </div>
                  {isCur && <Check className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />}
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
