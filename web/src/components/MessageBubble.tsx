import { memo, useEffect, useMemo, useState } from 'react';
import { Download, Eye, FileText, Image as ImageIcon } from 'lucide-react';
import { MarkdownView } from './MarkdownView';
import { CollabUtilStepRow, groupTurnSteps, SubAgentDelegationCard, TranscriptStepRow } from './SubAgentStepGroup';
import { Badge, Btn } from './ui';
import { artifactDownloadURL, hubAPI } from '../lib/api';
import { formatBytes, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { ArtifactInfo, TranscriptMessage } from '../types/api';

function isImageArtifact(a: ArtifactInfo): boolean {
  return Boolean(a.content_type?.startsWith('image/') || /\.(png|jpe?g|webp|gif)$/i.test(a.filename));
}

function AuthArtifactThumb({ artifactKey, alt, className }: { artifactKey: string; alt: string; className: string }) {
  const [src, setSrc] = useState('');
  useEffect(() => {
    if (!artifactKey) return;
    let alive = true;
    let url = '';
    hubAPI.fetchArtifactBlob(artifactKey)
      .then(({ blob }) => {
        if (!alive) return;
        url = URL.createObjectURL(blob);
        setSrc(url);
      })
      .catch(() => { /* fallback icon */ });
    return () => {
      alive = false;
      if (url) URL.revokeObjectURL(url);
    };
  }, [artifactKey]);
  if (!src) {
    return (
      <div className={`grid place-items-center bg-slate-100 text-slate-400 dark:bg-zinc-800 dark:text-zinc-500 ${className}`}>
        <ImageIcon className="h-4 w-4" />
      </div>
    );
  }
  return <img src={src} alt={alt} className={className} />;
}

interface MessageBubbleProps {
  message: TranscriptMessage;
  isStreamingLast: boolean;
  progressLabel?: string;
  elapsedSec?: string;
  onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onInspectTrace?: (runID: string) => void;
}

export const MessageBubble = memo(function MessageBubble({
  message: m, isStreamingLast, progressLabel, elapsedSec, onCopy, onPreviewArtifact, onInspectTrace,
}: MessageBubbleProps) {
  const { lang, t } = useI18n();
  const blocks = useMemo(() => groupTurnSteps(m.steps ?? []), [m.steps]);
  if (m.role === 'user') {
    const userArts = m.artifacts ?? [];
    const trimmed = m.content.trim();
    const showText = Boolean(trimmed) && !(userArts.length > 0 && /^\[附件(?::.*)?\]$/.test(trimmed));
    return (
      <div className="flex flex-col items-end gap-1.5">
        {userArts.length > 0 && (
          <div className="flex max-w-[80%] flex-wrap justify-end gap-2">
            {userArts.map((a, idx) => {
              const canPreview = Boolean(a.key);
              const handleOpen = () => {
                if (canPreview) onPreviewArtifact({ key: a.key, filename: a.filename, downloadPath: a.download_path });
              };
              if (isImageArtifact(a) && a.key) {
                return (
                  <button
                    key={a.key || idx}
                    type="button"
                    onClick={handleOpen}
                    title={a.filename}
                    className="group relative overflow-hidden rounded-xl border border-slate-200/90 bg-white shadow-xs transition hover:border-blue-400 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 dark:border-zinc-700 dark:bg-zinc-900"
                  >
                    <AuthArtifactThumb artifactKey={a.key} alt={a.filename} className="h-28 w-auto max-w-[220px] min-w-[72px] object-cover" />
                    <span className="absolute inset-x-0 bottom-0 truncate bg-black/55 px-2 py-0.5 text-left text-[10.5px] text-white opacity-0 transition group-hover:opacity-100">
                      {a.filename}
                    </span>
                  </button>
                );
              }
              return (
                <button
                  key={a.key || idx}
                  type="button"
                  onClick={handleOpen}
                  disabled={!canPreview}
                  className="inline-flex max-w-[260px] items-center gap-2 rounded-xl border border-slate-200/90 bg-white px-3 py-2 text-left text-xs text-slate-700 shadow-xs transition hover:border-blue-400 hover:text-blue-600 disabled:cursor-default dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-blue-500/50 dark:hover:text-blue-400"
                >
                  <span className="grid h-7 w-7 shrink-0 place-items-center rounded-lg bg-red-50 text-red-600 dark:bg-red-500/15 dark:text-red-400">
                    <FileText className="h-3.5 w-3.5" />
                  </span>
                  <span className="min-w-0">
                    <span className="block truncate font-medium">{a.filename}</span>
                    {a.size > 0 && <span className="block text-[10.5px] text-slate-400 dark:text-zinc-500">{formatBytes(a.size)}</span>}
                  </span>
                </button>
              );
            })}
          </div>
        )}
        {showText && (
          <div className="max-w-[80%] rounded-2xl rounded-br-sm bg-blue-600 px-4 py-2.5 text-[13.5px] leading-relaxed whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-white shadow-xs">
            {m.content}
          </div>
        )}
      </div>
    );
  }
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-2 text-xs text-slate-500 dark:text-zinc-400">
        <span className="grid h-5 w-5 place-items-center rounded bg-slate-900 text-[10px] font-bold text-white dark:bg-zinc-100 dark:text-zinc-950">AI</span>
        <span className="font-medium">{runnerDisplayName(m.runner, lang)}</span>
        {!isStreamingLast && m.step_summary && (m.steps?.length ?? 0) > 0 && (
          <span className="rounded-full bg-slate-100 px-2 py-0.5 text-[11px] text-slate-500 dark:bg-zinc-800 dark:text-zinc-400">{m.step_summary}</span>
        )}
      </div>
      <div className="ml-7 min-w-0 space-y-2.5 rounded-xl border border-slate-200 bg-white p-4 shadow-xs dark:border-zinc-800 dark:bg-zinc-900">
        {blocks.map((blk) => {
          if (blk.kind === 'subagents') {
            return (
              <SubAgentDelegationCard
                key={blk.id}
                items={blk.items}
                onCopy={onCopy}
                onPreviewArtifact={onPreviewArtifact}
                onInspectTrace={onInspectTrace}
              />
            );
          }
          if (blk.kind === 'collab_util') {
            return <CollabUtilStepRow key={blk.id} tool={blk.tool} call={blk.call} result={blk.result} />;
          }
          return <TranscriptStepRow key={`st-${blk.index}`} step={blk.step} />;
        })}

        {m.content && <MarkdownView content={m.content} onCopy={onCopy} />}

        {(() => {
          const seen = new Map<string, NonNullable<TranscriptMessage['artifacts']>[number]>();
          for (const a of m.artifacts ?? []) seen.set(a.key || a.download_path || a.filename, a);
          return Array.from(seen.values());
        })().map((a) => (
          <div key={a.key} className="flex items-center justify-between gap-3 rounded-lg border border-blue-200 bg-blue-50/70 px-3 py-2 dark:border-blue-500/30 dark:bg-blue-500/10">
            <div className="flex min-w-0 items-center gap-2.5">
              {isImageArtifact(a) && a.key ? (
                <AuthArtifactThumb artifactKey={a.key} alt={a.filename} className="h-8 w-8 shrink-0 rounded-lg border border-blue-200 object-cover dark:border-blue-500/30" />
              ) : (
                <div className="grid h-8 w-8 shrink-0 place-items-center rounded-lg border border-blue-200 bg-white text-blue-600 dark:border-blue-500/30 dark:bg-zinc-900 dark:text-blue-400">
                  <FileText className="h-4 w-4" />
                </div>
              )}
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
