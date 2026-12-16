import { Copy, Terminal } from 'lucide-react';
import { useI18n } from '../lib/i18n';

export function DocsCode({ title, lang, code, onCopy }: {
  title?: string; lang?: string; code: string; onCopy: (code: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-slate-800 bg-[#121c2e] text-slate-100 shadow-xs dark:border-zinc-700 dark:bg-[#10141e]">
      <div className="flex items-center justify-between gap-3 border-b border-white/10 bg-white/5 px-4 py-2 text-xs">
        <div className="flex min-w-0 items-center gap-2">
          <Terminal className="h-4 w-4 shrink-0 text-sky-300" />
          <span className="truncate font-medium">{title || lang}</span>
        </div>
        <button type="button" className="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-[11px] text-slate-300 transition hover:bg-white/10 hover:text-white"
          onClick={() => onCopy(code)}><Copy size={13} />{t('复制', 'Copy')}</button>
      </div>
      <pre className="max-h-[52vh] overflow-auto p-4 font-mono text-[12px] leading-6 whitespace-pre-wrap [overflow-wrap:anywhere]"><code>{code}</code></pre>
    </div>
  );
}
