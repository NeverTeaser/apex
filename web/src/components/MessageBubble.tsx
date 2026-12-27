import { memo, useEffect, useMemo, useState } from 'react';
import { ChevronDown, ChevronRight, Download, Eye, FileText, GitBranch, Image as ImageIcon, Package } from 'lucide-react';
import { MarkdownView } from './MarkdownView';
import { CollabUtilStepRow, groupTurnSteps, SubAgentDelegationCard, TranscriptStepRow, type TurnStepBlock } from './SubAgentStepGroup';
import { Badge, Btn } from './ui';
import { artifactDownloadURL, hubAPI } from '../lib/api';
import { formatBytes, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { ArtifactInfo, TranscriptMessage } from '../types/api';

const COLLAPSE_ARTIFACT_THRESHOLD = 3;
const COLLAPSE_STEP_THRESHOLD = 6;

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

function ArtifactRow({
  artifact: a,
  onPreviewArtifact,
}: {
  artifact: ArtifactInfo;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex items-center justify-between gap-3 rounded-lg border border-slate-200/90 bg-slate-50/75 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-950/70">
      <div className="flex min-w-0 items-center gap-2.5">
        {isImageArtifact(a) && a.key ? (
          <AuthArtifactThumb artifactKey={a.key} alt={a.filename} className="h-7 w-7 shrink-0 rounded-md border border-slate-200 object-cover dark:border-zinc-700" />
        ) : (
          <div className="grid h-7 w-7 shrink-0 place-items-center rounded-md border border-slate-200 bg-white text-slate-600 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300">
            <FileText className="h-3.5 w-3.5" />
          </div>
        )}
        <div className="min-w-0">
          <div className="truncate font-mono text-xs font-medium text-slate-800 dark:text-zinc-100" title={a.filename}>{a.filename}</div>
          {a.size > 0 && <div className="text-[11px] text-slate-400 dark:text-zinc-500">{formatBytes(a.size)}</div>}
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-1.5">
        <Btn size="xs" onClick={() => onPreviewArtifact({ key: a.key, filename: a.filename, downloadPath: a.download_path })}><Eye className="h-3 w-3" /> {t('预览', 'Preview')}</Btn>
        <a href={artifactDownloadURL(a.download_path)} download className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-white px-2 py-1 text-xs font-medium text-slate-700 transition hover:bg-slate-100 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800">
          <Download className="h-3 w-3" /> {t('下载', 'Download')}
        </a>
      </div>
    </div>
  );
}

function ArtifactListSection({
  artifacts,
  onPreviewArtifact,
}: {
  artifacts: ArtifactInfo[];
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);

  const totalBytes = useMemo(
    () => artifacts.reduce((acc, a) => acc + (a.size > 0 ? a.size : 0), 0),
    [artifacts],
  );

  if (!artifacts.length) return null;

  if (artifacts.length <= COLLAPSE_ARTIFACT_THRESHOLD) {
    return (
      <div className="space-y-1.5 pt-1">
        {artifacts.map((a) => (
          <ArtifactRow key={a.key || a.download_path || a.filename} artifact={a} onPreviewArtifact={onPreviewArtifact} />
        ))}
      </div>
    );
  }

  const previewNames = artifacts.slice(0, 2).map((a) => a.filename).join(', ');
  return (
    <div className="overflow-hidden rounded-xl border border-slate-200/90 bg-slate-50/70 dark:border-zinc-800 dark:bg-zinc-950/60">
      <button
        type="button"
        onClick={() => setExpanded((v) => !v)}
        className="flex w-full items-center gap-2 px-3 py-2 text-left text-xs transition hover:bg-slate-100/80 dark:hover:bg-zinc-900/70"
      >
        {expanded ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />}
        <Package className="h-3.5 w-3.5 shrink-0 text-slate-500 dark:text-zinc-400" />
        <span className="shrink-0 font-semibold text-slate-800 dark:text-zinc-100">
          {t('交付文件 · {n} 份', 'Deliverables · {n} files', { n: artifacts.length })}
        </span>
        {totalBytes > 0 && (
          <span className="shrink-0 font-mono text-[11px] text-slate-400">{formatBytes(totalBytes)}</span>
        )}
        {!expanded && (
          <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-slate-500 dark:text-zinc-400">
            {previewNames}
          </span>
        )}
        <span className="ml-auto shrink-0 text-[11px] font-medium text-zinc-600 dark:text-zinc-300">
          {expanded ? t('收起', 'Collapse') : t('展开全部', 'Show all')}
        </span>
      </button>
      {expanded && (
        <div className="max-h-72 space-y-1.5 overflow-y-auto border-t border-slate-200/80 p-2.5 dark:border-zinc-800">
          {artifacts.map((a) => (
            <ArtifactRow key={a.key || a.download_path || a.filename} artifact={a} onPreviewArtifact={onPreviewArtifact} />
          ))}
        </div>
      )}
    </div>
  );
}

function StepBlocksSection({
  blocks,
  isStreamingLast,
  onCopy,
  onPreviewArtifact,
  onInspectTrace,
}: {
  blocks: TurnStepBlock[];
  isStreamingLast: boolean;
  onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onInspectTrace?: (runID: string) => void;
}) {
  const { t } = useI18n();
  const [stepsExpanded, setStepsExpanded] = useState(false);

  const renderBlock = (blk: TurnStepBlock) => {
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
  };

  if (!blocks.length) return null;

  const nonSubagentCount = blocks.filter((b) => b.kind !== 'subagents').length;
  const shouldFoldCompleted = !isStreamingLast && nonSubagentCount > COLLAPSE_STEP_THRESHOLD;
  const shouldFoldLive = isStreamingLast && blocks.length > 10;

  if (shouldFoldCompleted) {
    const delegationBlocks = blocks.filter((b) => b.kind === 'subagents');
    const detailBlocks = blocks.filter((b) => b.kind !== 'subagents');
    return (
      <div className="space-y-2">
        {delegationBlocks.map(renderBlock)}
        <div className="overflow-hidden rounded-lg border border-slate-200/80 bg-slate-50/70 dark:border-zinc-800 dark:bg-zinc-950/60">
          <button
            type="button"
            onClick={() => setStepsExpanded((v) => !v)}
            className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs text-slate-600 transition hover:bg-slate-100/70 dark:text-zinc-300 dark:hover:bg-zinc-900/70"
          >
            {stepsExpanded ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />}
            <span className="font-medium">{t('执行过程 · {n} 步', 'Execution steps · {n}', { n: detailBlocks.length })}</span>
            <span className="ml-auto text-[11px] text-slate-400">{stepsExpanded ? t('收起', 'Collapse') : t('展开', 'Expand')}</span>
          </button>
          {stepsExpanded && (
            <div className="max-h-80 space-y-1.5 overflow-y-auto border-t border-slate-200/70 p-2.5 dark:border-zinc-800">
              {detailBlocks.map(renderBlock)}
            </div>
          )}
        </div>
      </div>
    );
  }

  if (shouldFoldLive && !stepsExpanded) {
    const earlierCount = blocks.length - 4;
    const recent = blocks.slice(-4);
    return (
      <div className="space-y-1.5">
        <button
          type="button"
          onClick={() => setStepsExpanded(true)}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1 text-[11.5px] text-slate-600 transition hover:bg-slate-100 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300 dark:hover:bg-zinc-800"
        >
          <ChevronRight className="h-3 w-3 text-slate-400" />
          {t('展开更早的 {n} 步执行过程', 'Show {n} earlier steps', { n: earlierCount })}
        </button>
        {recent.map(renderBlock)}
      </div>
    );
  }

  return <>{blocks.map(renderBlock)}</>;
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
  const uniqueArtifacts = useMemo(() => {
    const seen = new Map<string, ArtifactInfo>();
    for (const a of m.artifacts ?? []) {
      if (a && (a.key || a.download_path || a.filename)) {
        seen.set(a.key || a.download_path || a.filename, a);
      }
    }
    return Array.from(seen.values());
  }, [m.artifacts]);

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
                    className="group relative overflow-hidden rounded-lg border border-zinc-200 bg-white transition hover:border-zinc-400 focus:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-700 dark:bg-zinc-900 dark:hover:border-zinc-500"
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
                  className="inline-flex max-w-[260px] items-center gap-2 rounded-lg border border-zinc-200 bg-white px-3 py-2 text-left text-xs text-zinc-700 transition hover:border-zinc-400 hover:text-zinc-950 disabled:cursor-default dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:border-zinc-500 dark:hover:text-zinc-100"
                >
                  <span className="grid h-7 w-7 shrink-0 place-items-center rounded-md bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">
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
          <div className="max-w-[80%] rounded-xl rounded-br-sm bg-zinc-900 px-4 py-2.5 text-[13.5px] leading-relaxed whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-zinc-50 dark:bg-zinc-100 dark:text-zinc-950">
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
        {!isStreamingLast && m.run_id && onInspectTrace && (
          <button
            type="button"
            onClick={() => onInspectTrace(m.run_id!)}
            className="ml-auto inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
          >
            <GitBranch className="h-3 w-3" /> {t('轨迹', 'Trace')}
          </button>
        )}
      </div>
      <div className="ml-7 min-w-0 space-y-2.5 rounded-lg border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-zinc-900">
        <StepBlocksSection
          blocks={blocks}
          isStreamingLast={isStreamingLast}
          onCopy={onCopy}
          onPreviewArtifact={onPreviewArtifact}
          onInspectTrace={onInspectTrace}
        />

        {m.content && <MarkdownView content={m.content} onCopy={onCopy} />}

        {!isStreamingLast && (
          <ArtifactListSection artifacts={uniqueArtifacts} onPreviewArtifact={onPreviewArtifact} />
        )}

        {isStreamingLast && progressLabel && (
          <Badge tone="slate" title={progressLabel} className="max-w-full gap-2 overflow-hidden px-3 py-1 text-xs tabular-nums">
            <span className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-emerald-500" />
            <span className="min-w-0 truncate">{progressLabel}</span>
            {uniqueArtifacts.length > 0 && (
              <span className="shrink-0 opacity-80">· {t('已产出 {n} 份文件', '{n} files ready', { n: uniqueArtifacts.length })}</span>
            )}
            {elapsedSec && <span className="shrink-0">· {elapsedSec}s</span>}
          </Badge>
        )}
      </div>
    </div>
  );
});
