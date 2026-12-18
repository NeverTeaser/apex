import { memo } from 'react';
import { Download, Eye, FileText } from 'lucide-react';
import { MarkdownView } from './MarkdownView';
import { Badge, Btn, type Tone } from './ui';
import { artifactDownloadURL } from '../lib/api';
import { formatBytes, runnerDisplayName } from '../lib/format';
import { useI18n, type TranslateFn } from '../lib/i18n';
import type { TranscriptMessage, TranscriptStep } from '../types/api';

interface MessageBubbleProps {
  message: TranscriptMessage;
  isStreamingLast: boolean;
  progressLabel?: string;
  elapsedSec?: string;
  onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
}

function stepMeta(st: TranscriptStep, t: TranslateFn): { tone: Tone; tag: string; title: string; right: string; raw: string } {
  const raw = (st.kind === 'tool_call' ? st.input : st.content) || '';
  if (st.kind === 'thinking') return { tone: 'violet', tag: t('思考', 'Think'), title: t('思考过程', 'Thinking'), right: t('{n} 字', '{n} chars', { n: raw.length }), raw };
  const isWebSearch = st.tool === 'web_search';
  if (st.kind === 'tool_call') {
    if (isWebSearch) {
      let query = '';
      try { query = String((JSON.parse(raw) as { query?: string }).query || ''); } catch { /* raw text */ }
      return { tone: 'indigo', tag: t('联网搜索', 'Web Search'), title: query ? t('搜索：{q}', 'Search: {q}', { q: query }) : t('联网搜索', 'Web Search'), right: t('查询', 'Query'), raw };
    }
    return { tone: 'blue', tag: t('工具', 'Tool'), title: t('调用 {tool}', 'Call {tool}', { tool: st.tool || '' }), right: t('参数', 'Args'), raw };
  }
  const ok = (st.exit_code ?? 0) === 0;
  if (isWebSearch) {
    const srcCount = raw ? raw.split('\n').filter((l) => /^\[\d+\]\s/.test(l)).length : 0;
    return { tone: ok ? 'emerald' : 'amber', tag: ok ? t('搜索结果', 'Sources') : t('异常', 'Error'), title: srcCount > 0 ? t('联网搜索返回 {n} 条来源', 'Web search returned {n} sources', { n: srcCount }) : t('联网搜索结果', 'Web Search Result'), right: ok ? (srcCount > 0 ? `${srcCount}` : 'ok') : `exit ${st.exit_code ?? 0}`, raw };
  }
  return { tone: ok ? 'emerald' : 'amber', tag: ok ? t('完成', 'Done') : t('异常', 'Error'), title: t('{tool} 结果', '{tool} Result', { tool: st.tool || '' }), right: `exit ${st.exit_code ?? 0}`, raw };
}

export const MessageBubble = memo(function MessageBubble({
  message: m, isStreamingLast, progressLabel, elapsedSec, onCopy, onPreviewArtifact,
}: MessageBubbleProps) {
  const { lang, t } = useI18n();
  if (m.role === 'user') {
    return (
      <div className="flex justify-end">
        <div className="max-w-[80%] rounded-2xl rounded-br-sm bg-blue-600 px-4 py-2.5 text-[13.5px] leading-relaxed whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-white shadow-xs">
          {m.content}
        </div>
      </div>
    );
  }
  return (
    <div className="space-y-1.5">
      <div className="flex items-center gap-2 text-xs text-slate-500 dark:text-zinc-400">
        <span className="grid h-5 w-5 place-items-center rounded bg-slate-900 text-[10px] font-bold text-white dark:bg-zinc-100 dark:text-zinc-950">AI</span>
        <span className="font-medium">{runnerDisplayName(m.runner, lang)}</span>
      </div>
      <div className="ml-7 min-w-0 space-y-2.5 rounded-xl border border-slate-200 bg-white p-4 shadow-xs dark:border-zinc-800 dark:bg-zinc-900">
        {(m.steps ?? []).map((st, sIdx) => {
          const { tone, tag, title, right, raw } = stepMeta(st, t);
          const body = raw.length > 24000 ? `${raw.slice(0, 24000)}\n\n${t('...（已截断，仅显示前 24,000 字符）', '...(truncated, showing first 24,000 characters)')}` : raw;
          return (
            <details key={sIdx} className="overflow-hidden rounded-lg border border-slate-200 bg-slate-50 dark:border-zinc-800 dark:bg-zinc-950">
              <summary className="flex cursor-pointer list-none items-center justify-between gap-2 px-3 py-2 text-xs select-none hover:bg-slate-100 dark:hover:bg-zinc-900">
                <span className="flex min-w-0 items-center gap-2 truncate">
                  <Badge tone={tone}>{tag}</Badge>
                  <span className="truncate font-medium text-slate-700 dark:text-zinc-200">{title}</span>
                </span>
                <span className="shrink-0 font-mono text-[11px] text-slate-400">{right}</span>
              </summary>
              <pre className="max-h-60 overflow-auto border-t border-slate-200 bg-white p-3 font-mono text-xs whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
                {body}
              </pre>
            </details>
          );
        })}

        {m.content && <MarkdownView content={m.content} onCopy={onCopy} />}

        {(m.artifacts ?? []).map((a) => (
          <div key={a.key} className="flex items-center justify-between gap-3 rounded-lg border border-blue-200 bg-blue-50/70 px-3 py-2 dark:border-blue-500/30 dark:bg-blue-500/10">
            <div className="flex min-w-0 items-center gap-2.5">
              <div className="grid h-8 w-8 shrink-0 place-items-center rounded-lg border border-blue-200 bg-white text-blue-600 dark:border-blue-500/30 dark:bg-zinc-900 dark:text-blue-400">
                <FileText className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="truncate text-xs font-semibold">{a.filename}</div>
                <div className="text-[11px] text-slate-500 dark:text-zinc-400">{formatBytes(a.size)}</div>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <Btn size="xs" onClick={() => onPreviewArtifact({ key: a.key, filename: a.filename, downloadPath: a.download_path })}><Eye className="h-3 w-3" /> {t('预览', 'Preview')}</Btn>
              <a href={artifactDownloadURL(a.download_path)} download className="inline-flex items-center gap-1 rounded-md bg-blue-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-blue-700">
                <Download className="h-3 w-3" /> {t('下载', 'Download')}
              </a>
            </div>
          </div>
        ))}

        {isStreamingLast && progressLabel && (
          <Badge tone="blue" title={progressLabel} className="max-w-full gap-2 overflow-hidden px-3 py-1 text-xs tabular-nums">
            <span className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-emerald-500" />
            <span className="min-w-0 truncate">{progressLabel}</span>
            {elapsedSec && <span className="shrink-0">· {elapsedSec}s</span>}
          </Badge>
        )}
      </div>
    </div>
  );
});
