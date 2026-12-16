import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { AlertTriangle, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Btn } from './ui';

export interface ConfirmOptions {
  title: string;
  description?: string;
  target?: string;
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
}

type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;
const ConfirmContext = createContext<ConfirmFn | null>(null);

export function ConfirmProvider({ children }: { children: React.ReactNode }) {
  const { t } = useI18n();
  const [state, setState] = useState<ConfirmOptions | null>(null);
  const resolverRef = useRef<((ok: boolean) => void) | null>(null);

  const settle = useCallback((ok: boolean) => {
    const r = resolverRef.current;
    resolverRef.current = null;
    setState(null);
    if (r) r(ok);
  }, []);

  const confirm = useCallback<ConfirmFn>((options) => {
    if (resolverRef.current) { resolverRef.current(false); resolverRef.current = null; }
    setState(options);
    return new Promise<boolean>((resolve) => { resolverRef.current = resolve; });
  }, []);

  useEffect(() => {
    if (!state) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.preventDefault(); settle(false); } };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [state, settle]);

  const isDanger = state?.danger !== false;

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      {state && (
        <div className="fixed inset-0 z-[60] grid place-items-center bg-slate-950/45 p-5 backdrop-blur-xs" onClick={() => settle(false)}>
          <div role="alertdialog" aria-modal="true" onClick={(e) => e.stopPropagation()}
            className="w-full max-w-md overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-zinc-900">
            <div className="flex items-start justify-between gap-3 px-5 pt-5 pb-3">
              <div className="flex items-start gap-3">
                <div className={`mt-0.5 grid h-9 w-9 shrink-0 place-items-center rounded-xl border ${
                  isDanger ? 'border-red-200 bg-red-50 text-red-600 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-400'
                    : 'border-blue-200 bg-blue-50 text-blue-600 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-400'
                }`}><AlertTriangle className="h-4 w-4" /></div>
                <div className="min-w-0">
                  <h3 className="text-[14.5px] font-semibold text-slate-900 dark:text-zinc-100">{state.title}</h3>
                  {state.target && (
                    <div className="mt-1.5 inline-block max-w-full truncate rounded-md border border-slate-200 bg-slate-50 px-2 py-0.5 font-mono text-xs text-slate-700 dark:border-zinc-700 dark:bg-zinc-950 dark:text-zinc-300">
                      {state.target}
                    </div>
                  )}
                  {state.description && <p className="mt-2 text-xs leading-relaxed text-slate-500 dark:text-zinc-400">{state.description}</p>}
                </div>
              </div>
              <Btn variant="ghost" size="icon" onClick={() => settle(false)}><X className="h-4 w-4" /></Btn>
            </div>
            <div className="mt-2 flex items-center justify-end gap-2 border-t border-slate-200 bg-slate-50 px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/60">
              <Btn onClick={() => settle(false)}>{state.cancelText || t('取消', 'Cancel')}</Btn>
              <Btn variant={isDanger ? 'dangerSolid' : 'primary'} autoFocus onClick={() => settle(true)}>{state.confirmText || t('确认删除', 'Confirm Delete')}</Btn>
            </div>
          </div>
        </div>
      )}
    </ConfirmContext.Provider>
  );
}

export function useConfirm(): ConfirmFn {
  const fn = useContext(ConfirmContext);
  if (!fn) throw new Error('useConfirm must be used within ConfirmProvider');
  return fn;
}
