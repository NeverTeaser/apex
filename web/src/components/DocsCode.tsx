import { Copy, Terminal } from 'lucide-react';
import { useI18n } from '../lib/i18n';

export function DocsCode({ title, lang, code, onCopy }: {
  title?: string; lang?: string; code: string; onCopy: (code: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-zinc-800/90 bg-[#0C0E14] text-zinc-100 dark:border-zinc-800 dark:bg-[#090B10]">
      <div className="flex items-center justify-between gap-3 border-b border-white/[0.08] bg-white/[0.03] px-4 py-2 text-xs">
        <div className="flex min-w-0 items-center gap-2">
          <Terminal className="h-3.5 w-3.5 shrink-0 text-indigo-400" />
          <span className="truncate font-mono text-[11.5px] font-medium text-zinc-200">{title || lang}</span>
        </div>
        <button type="button" className="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-[11px] font-medium text-zinc-300 transition hover:bg-white/[0.08] hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-400/50"
          onClick={() => onCopy(code)}><Copy size={13} />{t('复制', 'Copy')}</button>
      </div>
      <pre className="max-h-[52vh] overflow-auto p-4 font-mono text-[12px] leading-6 whitespace-pre-wrap [overflow-wrap:anywhere] text-zinc-100"><code>{code}</code></pre>
    </div>
  );
}
