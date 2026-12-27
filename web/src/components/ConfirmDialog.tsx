import { createContext, useCallback, useContext, useId, useRef, useState } from 'react';
import { AlertTriangle, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Btn, CLS, useDialogA11y } from './ui';

export interface ConfirmOptions {
  title: string;
  description?: string;
  target?: string;
  targets?: string[];
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
  requireInput?: string;
}

type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;
const ConfirmContext = createContext<ConfirmFn | null>(null);

export function ConfirmProvider({ children }: { children: React.ReactNode }) {
  const { t } = useI18n();
  const [state, setState] = useState<ConfirmOptions | null>(null);
  const [typed, setTyped] = useState('');
  const resolverRef = useRef<((ok: boolean) => void) | null>(null);
  const dialogRef = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const descId = useId();
  const inputId = useId();

  const settle = useCallback((ok: boolean) => {
    const r = resolverRef.current;
    resolverRef.current = null;
    setState(null);
    setTyped('');
    if (r) r(ok);
  }, []);

  const confirm = useCallback<ConfirmFn>((options) => {
    if (resolverRef.current) { resolverRef.current(false); resolverRef.current = null; }
    setTyped('');
    setState(options);
    return new Promise<boolean>((resolve) => { resolverRef.current = resolve; });
  }, []);

  useDialogA11y(Boolean(state), dialogRef, () => settle(false));

  const isDanger = state?.danger !== false;
  const needsInput = Boolean(state?.requireInput);
  const confirmDisabled = needsInput && typed.trim() !== state?.requireInput;
  const targetItems = state?.targets?.filter(Boolean) ?? [];

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      {state && (
        <div className="apex-backdrop-in fixed inset-0 z-[60] grid place-items-center bg-zinc-950/45 p-5 backdrop-blur-[3px]" onClick={() => settle(false)}>
          <div
            ref={dialogRef}
            tabIndex={-1}
            role="alertdialog"
            aria-modal="true"
            aria-labelledby={titleId}
            aria-describedby={state.description ? descId : undefined}
            onClick={(e) => e.stopPropagation()}
            className="apex-modal-in w-full max-w-md overflow-hidden rounded-xl border border-zinc-200/90 bg-white shadow-[0_24px_60px_-12px_rgba(15,23,42,0.24)] outline-none dark:border-zinc-800 dark:bg-[#151822]"
          >
            <div className="flex items-start justify-between gap-3 px-5 pt-5 pb-3.5">
              <div className="flex min-w-0 flex-1 items-start gap-3">
                <div className={`mt-0.5 grid h-9 w-9 shrink-0 place-items-center rounded-lg border ${
                  isDanger ? 'border-red-200/80 bg-red-50/85 text-red-600 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-400'
                    : 'border-indigo-200/80 bg-indigo-50/85 text-indigo-600 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-400'
                }`}><AlertTriangle className="h-4 w-4" /></div>
                <div className="min-w-0 flex-1">
                  <h3 id={titleId} className="text-[15px] font-semibold tracking-[-0.015em] text-zinc-950 dark:text-zinc-50">{state.title}</h3>
                  {state.target && (
                    <div className="mt-1.5 inline-block max-w-full truncate rounded-sm border border-zinc-200/90 bg-[#F7F8FB] px-2 py-0.5 font-mono text-xs text-zinc-800 dark:border-zinc-800 dark:bg-[#0D1017] dark:text-zinc-200">
                      {state.target}
                    </div>
                  )}
                  {targetItems.length > 0 && (
                    <div className="mt-2 flex flex-wrap gap-1">
                      {targetItems.slice(0, 5).map((item) => (
                        <span key={item} className="max-w-full truncate rounded-sm border border-zinc-200/80 bg-[#F7F8FB] px-1.5 py-0.5 font-mono text-[11.5px] text-zinc-700 dark:border-zinc-800 dark:bg-[#0D1017] dark:text-zinc-300">
                          {item}
                        </span>
                      ))}
                      {targetItems.length > 5 && (
                        <span className="rounded-sm bg-zinc-100 px-1.5 py-0.5 font-mono text-[11.5px] text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">
                          +{targetItems.length - 5}
                        </span>
                      )}
                    </div>
                  )}
                  {state.description && <p id={descId} className="mt-2 text-[12.5px] leading-relaxed text-zinc-600 dark:text-zinc-400">{state.description}</p>}
                  {needsInput && (
                    <div className="mt-3 space-y-1.5">
                      <label htmlFor={inputId} className="block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                        {t('请输入 {val} 以确认操作', 'Type {val} to confirm', { val: state.requireInput! })}
                      </label>
                      <input
                        id={inputId}
                        value={typed}
                        onChange={(e) => setTyped(e.target.value)}
                        placeholder={state.requireInput}
                        className={`${CLS.input} font-mono`}
                      />
                    </div>
                  )}
                </div>
              </div>
              <Btn variant="ghost" size="icon" aria-label={t('关闭', 'Close')} onClick={() => settle(false)}><X className="h-4 w-4" /></Btn>
            </div>
            <div className="mt-2 flex items-center justify-end gap-2 border-t border-zinc-200/80 bg-[#F7F8FB] px-5 py-3 dark:border-zinc-800 dark:bg-[#10131B]">
              <Btn autoFocus={isDanger} onClick={() => settle(false)}>{state.cancelText || t('取消', 'Cancel')}</Btn>
              <Btn variant={isDanger ? 'dangerSolid' : 'primary'} autoFocus={!isDanger} disabled={confirmDisabled} onClick={() => settle(true)}>{state.confirmText || t('确认删除', 'Confirm Delete')}</Btn>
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
