import { Download, Eye, Loader2, Package, RefreshCw } from 'lucide-react';
import { artifactDownloadURL } from '../lib/api';
import { formatBytes, formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { ArtifactInfo } from '../types/api';
import { Btn } from './ui';

export function SessionArtifactsTab({
  artifacts, loading, available, onRefresh, onPreviewArtifact,
}: {
  artifacts: ArtifactInfo[];
  loading: boolean;
  available: boolean;
  onRefresh: () => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
}) {
  const { lang, t } = useI18n();

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-slate-50/60 dark:bg-zinc-950/50">
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-slate-200/80 bg-white/90 px-6 py-2.5 text-xs dark:border-zinc-800 dark:bg-zinc-950/70">
        <span className="font-semibold text-slate-700 dark:text-zinc-200">
          {t('产物列表 · {n}', 'Artifacts · {n}', { n: artifacts.length })}
        </span>
        {available && (
          <Btn size="xs" disabled={loading} onClick={onRefresh}>
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
          </Btn>
        )}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-6">
        <div className="w-full">
          {loading && !artifacts.length ? (
            <div className="flex items-center justify-center gap-2 py-16 text-xs text-slate-400">
              <Loader2 className="h-4 w-4 animate-spin" />
              <span>{t('正在加载产物…', 'Loading artifacts...')}</span>
            </div>
          ) : !artifacts.length ? (
            <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-slate-200 bg-white py-16 text-center text-xs text-slate-400 dark:border-zinc-800 dark:bg-zinc-900">
              <Package className="h-6 w-6 text-slate-300 dark:text-zinc-600" />
              <span>{t('当前实例暂无产物文件', 'No artifacts generated for this instance yet')}</span>
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
              {artifacts.map((a) => (
                <div
                  key={a.key}
                  className="flex flex-col justify-between gap-3 rounded-xl border border-slate-200 bg-white p-4 dark:border-zinc-800 dark:bg-zinc-900"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex items-center gap-2">
                      <Package className="h-4 w-4 shrink-0 text-emerald-500" />
                      <span className="truncate text-xs font-semibold text-slate-800 dark:text-zinc-100" title={a.filename}>
                        {a.filename}
                      </span>
                    </div>
                    <div className="font-mono text-[11px] text-slate-400">
                      {formatBytes(a.size)} · {formatTime(a.last_modified, lang)}
                    </div>
                  </div>
                  <div className="flex items-center justify-end gap-2 border-t border-slate-100 pt-2.5 dark:border-zinc-800">
                    <Btn size="xs" onClick={() => onPreviewArtifact({ key: a.key, filename: a.filename, downloadPath: a.download_path })}>
                      <Eye className="h-3 w-3" /> {t('预览', 'Preview')}
                    </Btn>
                    <a
                      href={artifactDownloadURL(a.download_path)}
                      download
                      className="inline-flex items-center gap-1 rounded-lg bg-blue-600 px-2.5 py-1 text-[11px] font-medium text-white transition hover:bg-blue-700"
                    >
                      <Download className="h-3 w-3" /> {t('下载', 'Download')}
                    </a>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
