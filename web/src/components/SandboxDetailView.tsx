import { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertTriangle, ArrowLeft, Check, Eye, FileText, FolderOpen, HardDrive,
  Loader2, Play, Plus, RefreshCw, Save, Share2, Terminal, Trash2, X,
} from 'lucide-react';
import { useConfirm } from './ConfirmDialog';
import { Badge, Btn, CLS, EmptyState, Field, Modal, PageHeader, Tabs } from './ui';
import { hubAPI } from '../lib/api';
import { formatBytes, formatDuration, formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type {
  ArtifactInfo, SandboxExecutionItem, SandboxInstanceDetail, StorageEntryItem,
} from '../types/api';

export type SandboxDetailTab = 'overview' | 'files' | 'debug';

interface DebugLogEntry {
  id: string;
  command: string;
  workdir: string;
  exitCode: number;
  durationMs: number;
  output: string;
  at: string;
}

const QUICK_DEBUG_COMMANDS = [
  'ls -la /workspace',
  'ps aux',
  'df -h',
  'env',
  'tail -n 50 /tmp/code-interpreter.log',
];

function kindBadge(kind: string, t: (zh: string, en: string) => string): { label: string; tone: 'emerald' | 'indigo' | 'amber' | 'red' | 'slate' } {
  switch (kind) {
    case 'standalone_recovery': return { label: t('待恢复', 'Recovery'), tone: 'red' };
    case 'standalone_active': return { label: t('独立运行', 'Active'), tone: 'emerald' };
    case 'standalone_warm': return { label: t('预热缓存', 'Warm'), tone: 'indigo' };
    case 'standalone': return { label: t('独立沙箱', 'Standalone'), tone: 'slate' };
    case 'agent_shared': return { label: t('Agent 持久', 'Agent Shared'), tone: 'indigo' };
    case 'agent_session': return { label: t('会话沙箱', 'Session'), tone: 'amber' };
    case 'warm_pool': return { label: t('预热池', 'Warm Pool'), tone: 'slate' };
    default: return { label: kind || t('沙箱', 'Sandbox'), tone: 'slate' };
  }
}

function statusTone(status: string): 'emerald' | 'red' | 'amber' | 'indigo' | 'slate' {
  switch (status) {
    case 'succeeded':
    case 'committed':
      return 'emerald';
    case 'failed':
    case 'timed_out':
    case 'unknown':
      return 'red';
    case 'running':
    case 'queued':
      return 'indigo';
    case 'canceled':
    case 'skipped':
      return 'amber';
    default:
      return 'slate';
  }
}

function execDurationMs(ex?: SandboxExecutionItem | null): number {
  if (!ex) return 0;
  if (ex.duration_ms && ex.duration_ms > 0) return ex.duration_ms;
  const start = ex.started_at || ex.created_at;
  if (!start || !ex.finished_at) return 0;
  const diff = new Date(ex.finished_at).getTime() - new Date(start).getTime();
  return diff > 0 ? diff : 0;
}

function formatIdle(sec?: number): string {
  if (!sec || sec <= 0) return '0s';
  if (sec < 60) return `${sec}s`;
  if (sec < 3600) return `${Math.floor(sec / 60)}m ${sec % 60}s`;
  return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`;
}

export function SandboxDetailView({
  taskName,
  initialTab = 'overview',
  onTabChange,
  canManage,
  onBack,
  onDestroyed,
  onPreviewArtifact,
  onNotify,
}: {
  taskName: string;
  initialTab?: SandboxDetailTab;
  onTabChange?: (tab: SandboxDetailTab) => void;
  canManage: boolean;
  onBack: () => void;
  onDestroyed: () => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [tab, setTabState] = useState<SandboxDetailTab>(initialTab);
  const setTab = useCallback((next: SandboxDetailTab) => {
    setTabState(next);
    onTabChange?.(next);
  }, [onTabChange]);
  const [detail, setDetail] = useState<SandboxInstanceDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectedExec, setSelectedExec] = useState<SandboxExecutionItem | null>(null);

  // Storage files state
  const [entries, setEntries] = useState<StorageEntryItem[]>([]);
  const [fileVersion, setFileVersion] = useState(0);
  const [fileTotalBytes, setFileTotalBytes] = useState(0);
  const [filesLoading, setFilesLoading] = useState(false);
  const [selectedPath, setSelectedPath] = useState('');
  const [editorContent, setEditorContent] = useState('');
  const [editorBinary, setEditorBinary] = useState(false);
  const [editorLoading, setEditorLoading] = useState(false);
  const [savingFile, setSavingFile] = useState(false);
  const [newFileModal, setNewFileModal] = useState(false);
  const [newFilePath, setNewFilePath] = useState('');
  const [newFileBody, setNewFileBody] = useState('');

  // Internal debug console state
  const [debugCmd, setDebugCmd] = useState('ls -la /workspace');
  const [debugWorkdir, setDebugWorkdir] = useState('');
  const [debugTimeout, setDebugTimeout] = useState('30');
  const [debugRunning, setDebugRunning] = useState(false);
  const [debugLogs, setDebugLogs] = useState<DebugLogEntry[]>([]);

  const detailReqRef = useRef(0);
  const filesReqRef = useRef(0);
  const fileReqRef = useRef(0);

  useEffect(() => { setTabState(initialTab); }, [initialTab, taskName]);
  useEffect(() => {
    fileReqRef.current += 1;
    filesReqRef.current += 1;
    setSelectedPath('');
    setEditorContent('');
    setEditorBinary(false);
    setEntries([]);
    setDebugLogs([]);
  }, [taskName]);

  const loadDetail = useCallback(async () => {
    const reqID = ++detailReqRef.current;
    setLoading(true);
    setError('');
    try {
      const res = await hubAPI.getSandboxInstance(taskName);
      if (reqID !== detailReqRef.current) return;
      setDetail(res);
      setSelectedExec((prev) => {
        if (!prev) return res.executions?.[0] || null;
        return res.executions?.find((x) => x.exec_id === prev.exec_id) || res.executions?.[0] || null;
      });
    } catch (err) {
      if (reqID !== detailReqRef.current) return;
      setError((err as Error).message);
    } finally {
      if (reqID === detailReqRef.current) setLoading(false);
    }
  }, [taskName]);

  useEffect(() => { void loadDetail(); }, [loadDetail]);

  const storageID = detail?.storage_space?.storage_id || detail?.instance?.storage_id || '';
  const storageKey = detail?.storage_space?.storage_key || detail?.instance?.storage_key || '';

  const loadFiles = useCallback(async (id: string, key: string) => {
    const reqID = ++filesReqRef.current;
    if (!id && !key) {
      setEntries([]);
      setFileVersion(0);
      setFileTotalBytes(0);
      return;
    }
    setFilesLoading(true);
    try {
      const res = await hubAPI.listStorageFiles({
        ...(id ? { storage_id: id } : {}),
        ...(key ? { storage_key: key } : {}),
        limit: 500,
      });
      if (reqID !== filesReqRef.current) return;
      setEntries(res.entries || []);
      setFileVersion(res.version || 0);
      setFileTotalBytes(res.total_bytes || 0);
    } catch (err) {
      if (reqID !== filesReqRef.current) return;
      onNotify(t('加载持久化文件失败：{err}', 'Failed to load files: {err}', { err: (err as Error).message }), 'err');
    } finally {
      if (reqID === filesReqRef.current) setFilesLoading(false);
    }
  }, [onNotify, t]);

  useEffect(() => {
    if (tab === 'files' && (storageID || storageKey)) {
      void loadFiles(storageID, storageKey);
    }
  }, [tab, storageID, storageKey, loadFiles]);

  const handleOpenFile = useCallback(async (path: string) => {
    if (!storageID && !storageKey) return;
    const reqID = ++fileReqRef.current;
    setSelectedPath(path);
    setEditorBinary(false);
    setEditorLoading(true);
    try {
      const res = await hubAPI.readStorageFile({
        ...(storageID ? { storage_id: storageID } : {}),
        ...(storageKey ? { storage_key: storageKey } : {}),
        path,
      });
      if (reqID !== fileReqRef.current) return;
      setEditorBinary(res.encoding === 'base64');
      setEditorContent(res.content ?? '');
    } catch (err) {
      if (reqID !== fileReqRef.current) return;
      setEditorContent('');
      setEditorBinary(false);
      onNotify(t('读取文件失败：{err}', 'Read file failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      if (reqID === fileReqRef.current) setEditorLoading(false);
    }
  }, [storageID, storageKey, onNotify, t]);

  const handleSaveFile = useCallback(async () => {
    if ((!storageID && !storageKey) || !selectedPath || savingFile || editorBinary) return;
    setSavingFile(true);
    try {
      const res = await hubAPI.writeStorageFile({
        ...(storageID ? { storage_id: storageID } : {}),
        ...(storageKey ? { storage_key: storageKey } : {}),
        path: selectedPath,
        content: editorContent,
      });
      onNotify(t('已保存 {path} · v{ver}', 'Saved {path} · v{ver}', { path: res.path, ver: res.version }), 'ok');
      await Promise.all([loadFiles(storageID, storageKey), loadDetail()]);
    } catch (err) {
      onNotify(t('保存失败：{err}', 'Save failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingFile(false);
    }
  }, [storageID, storageKey, selectedPath, editorContent, editorBinary, savingFile, onNotify, t, loadFiles, loadDetail]);

  const handleCreateFile = useCallback(async () => {
    if ((!storageID && !storageKey) || !newFilePath.trim() || savingFile) return;
    setSavingFile(true);
    try {
      const res = await hubAPI.writeStorageFile({
        ...(storageID ? { storage_id: storageID } : {}),
        ...(storageKey ? { storage_key: storageKey } : {}),
        path: newFilePath.trim(),
        content: newFileBody,
      });
      setNewFileModal(false);
      setNewFilePath('');
      setNewFileBody('');
      fileReqRef.current += 1;
      setSelectedPath(res.path);
      setEditorBinary(false);
      setEditorContent(newFileBody);
      onNotify(t('已写入 {path} · v{ver}', 'Created {path} · v{ver}', { path: res.path, ver: res.version }), 'ok');
      await Promise.all([loadFiles(storageID, storageKey), loadDetail()]);
    } catch (err) {
      onNotify(t('写入失败：{err}', 'Write failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingFile(false);
    }
  }, [storageID, storageKey, newFilePath, newFileBody, savingFile, onNotify, t, loadFiles, loadDetail]);

  const handleDeleteFile = useCallback(async (path: string) => {
    if (!storageID && !storageKey) return;
    const ok = await confirm({
      title: t('删除文件', 'Delete File'),
      target: path,
      description: t('确认从 {key} 删除 {path}？操作会生成新版本。', 'Delete {path} from {key}? This creates a new version.', { key: storageKey || storageID, path }),
      confirmText: t('删除', 'Delete'),
      danger: true,
    });
    if (!ok) return;
    try {
      const res = await hubAPI.deleteStorageFile({
        ...(storageID ? { storage_id: storageID } : {}),
        ...(storageKey ? { storage_key: storageKey } : {}),
        path,
      });
      if (selectedPath === path) {
        fileReqRef.current += 1;
        setSelectedPath('');
        setEditorContent('');
        setEditorBinary(false);
      }
      onNotify(t('已删除 {path} · v{ver}', 'Deleted {path} · v{ver}', { path, ver: res.version }), 'ok');
      await Promise.all([loadFiles(storageID, storageKey), loadDetail()]);
    } catch (err) {
      onNotify(t('删除失败：{err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [storageID, storageKey, selectedPath, confirm, onNotify, t, loadFiles, loadDetail]);

  const handlePublishFile = useCallback(async (path: string) => {
    if (!storageID && !storageKey) return;
    try {
      const art: ArtifactInfo = await hubAPI.publishStorageFile({
        ...(storageID ? { storage_id: storageID } : {}),
        ...(storageKey ? { storage_key: storageKey } : {}),
        path,
      });
      onNotify(t('已发布产物 {name}', 'Published artifact {name}', { name: art.filename }), 'ok');
      onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path });
    } catch (err) {
      onNotify(t('发布失败：{err}', 'Publish failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [storageID, storageKey, onNotify, onPreviewArtifact, t]);

  const handleRunDebug = useCallback(async (overrideCmd?: string) => {
    const raw = (overrideCmd ?? debugCmd).trim();
    if (!raw || debugRunning) return;
    setDebugRunning(true);
    try {
      const parsedTimeout = Number.parseInt(debugTimeout, 10);
      const timeoutVal = Number.isNaN(parsedTimeout) ? 30 : Math.max(5, Math.min(120, parsedTimeout));
      const res = await hubAPI.debugSandboxInstance({
        task_name: taskName,
        command: ['sh', '-c', raw],
        ...(debugWorkdir.trim() ? { workdir: debugWorkdir.trim() } : {}),
        timeout_seconds: timeoutVal,
      });
      setDebugLogs((prev) => [{
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
        command: raw,
        workdir: debugWorkdir.trim() || '.',
        exitCode: res.exit_code,
        durationMs: res.duration_ms,
        output: res.output || '',
        at: new Date().toISOString(),
      }, ...prev]);
    } catch (err) {
      onNotify(t('调试执行失败：{err}', 'Debug exec failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setDebugRunning(false);
    }
  }, [debugCmd, debugRunning, debugTimeout, debugWorkdir, taskName, onNotify, t]);

  const handleDestroy = useCallback(async () => {
    const ok = await confirm({
      title: t('回收销毁沙箱实例', 'Destroy Sandbox Instance'),
      target: taskName,
      description: t('确认立即销毁该沙箱 Pod 并清理关联的预热与恢复绑定？已提交到持久化空间的版本数据不会丢失。', 'Destroy this sandbox pod and clear warm or recovery bindings? Committed storage versions are preserved.'),
      confirmText: t('确认回收', 'Destroy'),
      danger: true,
    });
    if (!ok) return;
    try {
      await hubAPI.destroySandboxInstance(taskName);
      onNotify(t('已回收沙箱实例 {name}', 'Destroyed sandbox {name}', { name: taskName }), 'ok');
      onDestroyed();
    } catch (err) {
      onNotify(t('回收失败：{err}', 'Destroy failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [confirm, taskName, onNotify, onDestroyed, t]);

  const inst = detail?.instance;
  const kb = inst ? kindBadge(inst.kind, t) : null;

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <PageHeader
        back={(
          <Btn variant="ghost" size="xs" onClick={onBack}>
            <ArrowLeft className="h-3.5 w-3.5" /> {t('沙箱列表', 'Sandboxes')}
          </Btn>
        )}
        icon={(
          <span className={`block h-2.5 w-2.5 rounded-full ${inst?.online ? 'animate-pulse bg-emerald-500' : 'bg-zinc-400 dark:bg-zinc-600'}`} />
        )}
        title={taskName}
        badge={inst && (
          <>
            {kb && <Badge tone={kb.tone}>{kb.label}</Badge>}
            <Badge tone={inst.online ? 'emerald' : 'slate'}>{inst.online ? t('在线', 'Online') : t('离线', 'Offline')}</Badge>
            {inst.storage_key && <Badge mono>{inst.storage_key}</Badge>}
            {inst.agent_name && <Badge tone="indigo">{inst.agent_name}</Badge>}
          </>
        )}
        tabs={(
          <Tabs
            variant="underline"
            value={tab}
            onChange={(next) => setTab(next as SandboxDetailTab)}
            items={[
              { id: 'overview', label: t('实例详情', 'Overview'), icon: HardDrive },
              { id: 'files', label: t('持久化文件', 'Files'), badge: detail?.storage_space?.file_count || undefined, icon: FolderOpen },
              { id: 'debug', label: t('内部调试', 'Internal Debug'), icon: Terminal },
            ]}
          />
        )}
        actions={(
          <div className="flex items-center gap-2">
            <Btn size="sm" onClick={() => void loadDetail()} disabled={loading}>
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
            </Btn>
            {canManage && (
              <Btn size="sm" variant="danger" onClick={() => void handleDestroy()}>
                <Trash2 className="h-3.5 w-3.5" /> {t('回收实例', 'Destroy')}
              </Btn>
            )}
          </div>
        )}
      />

      <div className="min-h-0 flex-1 overflow-y-auto p-6">
        {loading && !detail ? (
          <div className="flex items-center justify-center gap-2 py-16 text-xs text-zinc-500">
            <Loader2 className="h-4 w-4 animate-spin" /> {t('加载沙箱实例详情...', 'Loading sandbox instance...')}
          </div>
        ) : error && !detail ? (
          <div className="mx-auto max-w-lg rounded-xl border border-red-200 bg-red-50 p-5 text-center text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-300">
            <p>{error}</p>
            <Btn size="xs" className="mt-3" onClick={onBack}>{t('返回沙箱列表', 'Back to Sandboxes')}</Btn>
          </div>
        ) : inst && tab === 'overview' ? (
          <div className="mx-auto max-w-[1360px] space-y-5">
            {inst.recovery_state && (
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-red-200 bg-red-50/90 px-4 py-3 text-xs text-red-800 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-200">
                <div className="flex items-center gap-2">
                  <AlertTriangle className="h-4 w-4 shrink-0 text-red-500" />
                  <span>{t('实例处于恢复隔离状态：{st} · {err}', 'Instance is quarantined: {st} · {err}', { st: inst.recovery_state, err: inst.recovery_error || '-' })}</span>
                </div>
                {inst.online && canManage && (
                  <Btn size="xs" onClick={() => setTab('debug')}>
                    <Terminal className="h-3.5 w-3.5" /> {t('进入内部调试排查', 'Inspect in Debug')}
                  </Btn>
                )}
              </div>
            )}

            <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 lg:col-span-7 dark:border-zinc-800 dark:bg-[#151822]">
                <h2 className="mb-3.5 text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('运行状态与规格', 'Runtime & Spec')}</h2>
                <dl className="grid grid-cols-1 gap-x-6 gap-y-2.5 text-xs sm:grid-cols-2">
                  <div><dt className="text-zinc-400">{t('实例名称', 'Task Name')}</dt><dd className="mt-0.5 font-mono font-medium text-zinc-900 dark:text-zinc-100">{inst.task_name}</dd></div>
                  <div><dt className="text-zinc-400">{t('AX 状态', 'AX State')}</dt><dd className="mt-0.5 font-mono text-zinc-800 dark:text-zinc-200">{inst.state || '-'}</dd></div>
                  <div><dt className="text-zinc-400">{t('运行模板', 'Template')}</dt><dd className="mt-0.5 font-mono text-zinc-800 dark:text-zinc-200">{inst.template || '-'}</dd></div>
                  <div><dt className="text-zinc-400">{t('资源规格', 'Resources')}</dt><dd className="mt-0.5 font-mono text-zinc-800 dark:text-zinc-200">{inst.cpu || '-'} / {inst.memory || '-'}</dd></div>
                  <div className="sm:col-span-2"><dt className="text-zinc-400">{t('容器镜像', 'Image')}</dt><dd className="mt-0.5 break-all font-mono text-[11.5px] text-zinc-800 dark:text-zinc-200">{inst.image || '-'}</dd></div>
                  <div><dt className="text-zinc-400">{t('出网网关', 'Gateway')}</dt><dd className="mt-0.5 font-mono text-zinc-800 dark:text-zinc-200">{inst.gateway_name || '-'}</dd></div>
                  <div><dt className="text-zinc-400">{t('空闲时长', 'Idle Time')}</dt><dd className="mt-0.5 font-mono text-zinc-800 dark:text-zinc-200">{inst.active_run ? t('活跃执行中', 'Active run') : formatIdle(inst.idle_seconds)}</dd></div>
                  <div><dt className="text-zinc-400">{t('创建时间', 'Created At')}</dt><dd className="mt-0.5 font-mono text-zinc-700 dark:text-zinc-300">{formatTime(inst.created_at)}</dd></div>
                  <div><dt className="text-zinc-400">{t('最近活跃', 'Last Used')}</dt><dd className="mt-0.5 font-mono text-zinc-700 dark:text-zinc-300">{formatTime(inst.last_used_at)}</dd></div>
                </dl>
              </div>

              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 lg:col-span-5 dark:border-zinc-800 dark:bg-[#151822]">
                <div className="mb-3.5 flex items-center justify-between gap-2">
                  <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('绑定归属', 'Binding')}</h2>
                  {storageKey && (
                    <Btn size="xs" onClick={() => setTab('files')}>
                      <FolderOpen className="h-3.5 w-3.5" /> {t('查看文件', 'Browse Files')}
                    </Btn>
                  )}
                </div>
                {detail?.storage_space ? (
                  <dl className="space-y-2.5 text-xs">
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('存储标识', 'Storage Key')}</dt><dd className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{detail.storage_space.storage_key}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('最新版本', 'Head Version')}</dt><dd className="font-mono">v{detail.storage_space.head_version}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('沙箱同步版本', 'Warm Version')}</dt><dd className="font-mono">v{detail.storage_space.warm_version || 0}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('文件数与容量', 'Files & Size')}</dt><dd className="font-mono">{detail.storage_space.file_count} · {formatBytes(detail.storage_space.total_bytes)}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('写锁状态', 'Write Lock')}</dt><dd className="font-mono">{detail.storage_space.writer_owner || t('空闲', 'Unlocked')}</dd></div>
                  </dl>
                ) : inst.agent_name ? (
                  <dl className="space-y-2.5 text-xs">
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('所属 Agent', 'Agent')}</dt><dd className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{inst.agent_name}</dd></div>
                    {inst.session_id && <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('绑定会话', 'Session ID')}</dt><dd className="font-mono">{inst.session_id}</dd></div>}
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('沙箱用途', 'Role')}</dt><dd>{inst.session_id ? t('会话专属隔离环境', 'Session-scoped lazy sandbox') : t('Agent 共享持久环境', 'Agent shared lazy sandbox')}</dd></div>
                  </dl>
                ) : (
                  <p className="py-6 text-xs text-zinc-400">{t('当前实例未绑定持久化存储空间或特定 Agent。', 'This instance is not bound to a persistent storage space or Agent.')}</p>
                )}
              </div>
            </div>

            <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 lg:col-span-5 dark:border-zinc-800 dark:bg-[#151822]">
                <h2 className="mb-3 text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('关联执行记录', 'Related Executions')}</h2>
                {!detail?.executions?.length ? (
                  <p className="py-6 text-xs text-zinc-400">{t('暂无关联命令执行记录', 'No related executions yet')}</p>
                ) : (
                  <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {detail.executions.map((ex) => (
                      <button
                        key={ex.exec_id}
                        type="button"
                        onClick={() => setSelectedExec(ex)}
                        className={`flex w-full items-center justify-between gap-2 py-2.5 text-left text-xs transition hover:bg-zinc-50 dark:hover:bg-zinc-800/40 ${selectedExec?.exec_id === ex.exec_id ? 'bg-indigo-50/50 dark:bg-indigo-500/10' : ''}`}
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{ex.exec_id}</span>
                            <Badge tone={statusTone(ex.status)}>{ex.status}</Badge>
                            {ex.commit_status && <Badge tone={statusTone(ex.commit_status)}>{ex.commit_status}</Badge>}
                          </div>
                          <div className="mt-0.5 truncate font-mono text-[11px] text-zinc-500">{(ex.command || []).join(' ')}</div>
                        </div>
                        <div className="shrink-0 text-right font-mono text-[11px] text-zinc-400">
                          {execDurationMs(ex) > 0 && (
                            <div className="text-zinc-600 dark:text-zinc-300">{formatDuration(execDurationMs(ex))}</div>
                          )}
                          <div>{formatTime(ex.created_at)}</div>
                        </div>
                      </button>
                    ))}
                  </div>
                )}
              </div>

              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 lg:col-span-7 dark:border-zinc-800 dark:bg-[#151822]">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('执行输出详情', 'Execution Output')}</h2>
                  {selectedExec && (
                    <div className="flex items-center gap-1.5">
                      <Badge mono>{selectedExec.exec_id}</Badge>
                      {selectedExec.exit_code !== undefined && selectedExec.exit_code !== null && <Badge mono>exit {selectedExec.exit_code}</Badge>}
                      {execDurationMs(selectedExec) > 0 && <Badge mono>{formatDuration(execDurationMs(selectedExec))}</Badge>}
                    </div>
                  )}
                </div>
                {!selectedExec ? (
                  <p className="py-8 text-center text-xs text-zinc-400">{t('从左侧选择一条执行记录查看输出与产物', 'Select an execution on the left to inspect output')}</p>
                ) : (
                  <div className="space-y-3">
                    {(selectedExec.error || selectedExec.commit_error) && (
                      <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-300">
                        {selectedExec.error || selectedExec.commit_error}
                      </div>
                    )}
                    <pre className="max-h-72 overflow-auto rounded-lg bg-zinc-950 p-3.5 font-mono text-xs text-zinc-100 whitespace-pre-wrap">
                      {selectedExec.output || t('无标准输出', 'No output')}
                    </pre>
                    {selectedExec.artifacts && selectedExec.artifacts.length > 0 && (
                      <div className="flex flex-wrap gap-2">
                        {selectedExec.artifacts.map((art) => (
                          <button
                            key={art.key}
                            type="button"
                            onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })}
                            className="inline-flex items-center gap-1.5 rounded-md border border-zinc-200 px-2.5 py-1 text-xs hover:bg-zinc-50 dark:border-zinc-700 dark:hover:bg-zinc-800"
                          >
                            <FileText className="h-3.5 w-3.5 text-indigo-500" />
                            <span>{art.filename}</span>
                            <span className="text-zinc-400">{formatBytes(art.size)}</span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
            </div>
          </div>
        ) : inst && tab === 'files' ? (
          <div className="mx-auto max-w-[1360px] space-y-4">
            {!storageKey ? (
              <EmptyState
                icon={<FolderOpen className="h-6 w-6" />}
                title={t('该实例未绑定持久化文件空间', 'No persistent storage space bound')}
                desc={t('临时沙箱或 Agent 懒沙箱的工作区文件可直接进入内部调试终端查看。', 'Inspect ephemeral or Agent workspace files directly in Internal Debug.')}
                action={inst.online && canManage ? (
                  <Btn variant="primary" size="sm" onClick={() => setTab('debug')}>
                    <Terminal className="h-3.5 w-3.5" /> {t('打开内部调试', 'Open Internal Debug')}
                  </Btn>
                ) : undefined}
              />
            ) : (
              <>
                <div className="rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                  <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <FolderOpen className="h-4 w-4 text-indigo-500" />
                      <span className="font-mono text-sm font-semibold text-zinc-900 dark:text-zinc-100">{storageKey}</span>
                      {detail.storage_space?.end_user_id && <Badge mono tone="indigo">{detail.storage_space.end_user_id}</Badge>}
                      <Badge mono>v{fileVersion}</Badge>
                      <Badge tone="slate">{formatBytes(fileTotalBytes)}</Badge>
                    </div>
                    <div className="flex items-center gap-2">
                      <Btn size="xs" variant="primary" onClick={() => setNewFileModal(true)}>
                        <Plus className="h-3.5 w-3.5" /> {t('新建文件', 'New File')}
                      </Btn>
                      <Btn size="xs" onClick={() => void loadFiles(storageID, storageKey)} disabled={filesLoading}>
                        <RefreshCw className={`h-3.5 w-3.5 ${filesLoading ? 'animate-spin' : ''}`} />
                      </Btn>
                    </div>
                  </div>
                  {entries.length === 0 ? (
                    <p className="py-8 text-center text-xs text-zinc-400">{t('该存储空间暂无文件', 'No files in this storage space')}</p>
                  ) : (
                    <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                      {entries.map((entry) => (
                        <div key={entry.path} className="flex items-center justify-between gap-3 py-2 text-xs">
                          <button type="button" onClick={() => void handleOpenFile(entry.path)} className="flex min-w-0 flex-1 items-center gap-2 text-left hover:text-indigo-600 dark:hover:text-indigo-400">
                            <FileText className="h-3.5 w-3.5 shrink-0 text-zinc-400" />
                            <span className="truncate font-mono">{entry.path}</span>
                            <span className="shrink-0 text-[11px] text-zinc-400">{formatBytes(entry.size)}</span>
                          </button>
                          <div className="flex shrink-0 items-center gap-1">
                            <Btn size="xs" variant="ghost" onClick={() => void handleOpenFile(entry.path)} title={t('查看与编辑', 'View and edit')}><Eye className="h-3.5 w-3.5" /></Btn>
                            <Btn size="xs" variant="ghost" onClick={() => void handlePublishFile(entry.path)} title={t('发布为产物', 'Publish as artifact')}><Share2 className="h-3.5 w-3.5" /></Btn>
                            <Btn size="xs" variant="ghost" onClick={() => void handleDeleteFile(entry.path)} title={t('删除', 'Delete')}><Trash2 className="h-3.5 w-3.5 text-red-500" /></Btn>
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
                {selectedPath && (
                  <div className="rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                    <div className="mb-3 flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-mono text-xs font-semibold text-zinc-900 dark:text-zinc-100">{selectedPath}</span>
                        {editorBinary && <Badge tone="amber">{t('二进制只读', 'Binary Read-only')}</Badge>}
                      </div>
                      <div className="flex items-center gap-2">
                        <Btn size="xs" variant="primary" onClick={() => void handleSaveFile()} disabled={savingFile || editorLoading || editorBinary}>
                          <Save className="h-3.5 w-3.5" /> {savingFile ? t('提交中...', 'Saving...') : t('保存新版本', 'Save New Version')}
                        </Btn>
                        <Btn size="xs" variant="ghost" onClick={() => { fileReqRef.current += 1; setSelectedPath(''); setEditorBinary(false); }}><X className="h-3.5 w-3.5" /></Btn>
                      </div>
                    </div>
                    {editorLoading ? (
                      <div className="flex items-center gap-2 py-6 text-xs text-zinc-400"><Loader2 className="h-4 w-4 animate-spin" /> {t('加载中...', 'Loading...')}</div>
                    ) : editorBinary ? (
                      <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2.5 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-200">
                        {t('该文件为二进制内容，不支持在线文本编辑。请点击发布为产物后下载查看。', 'This file is binary and cannot be edited as text here. Publish it as an artifact to download.')}
                      </div>
                    ) : (
                      <textarea rows={12} value={editorContent} onChange={(e) => setEditorContent(e.target.value)} className={`${CLS.textarea} font-mono text-xs`} />
                    )}
                  </div>
                )}
              </>
            )}
          </div>
        ) : inst && tab === 'debug' ? (
          <div className="mx-auto max-w-[1360px] space-y-4">
            {!canManage ? (
              <div className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-200">
                {t('当前账号仅具只读权限，无法在容器内执行调试命令。', 'Developer or admin role is required to run internal debug commands.')}
              </div>
            ) : !inst.online ? (
              <div className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-200">
                {t('该沙箱实例当前未在线，无法下发内部调试命令。请点击刷新确认状态或直接回收。', 'This sandbox instance is offline and cannot accept debug commands.')}
              </div>
            ) : (
              <div className="space-y-3 rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-sm font-semibold text-zinc-900 dark:text-zinc-100">
                    <Terminal className="h-4 w-4 text-indigo-500" />
                    <span>{t('容器内部调试终端', 'Internal Container Debug')}</span>
                    <Badge mono>{taskName}</Badge>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {QUICK_DEBUG_COMMANDS.map((cmd) => (
                      <button
                        key={cmd}
                        type="button"
                        disabled={debugRunning}
                        onClick={() => { setDebugCmd(cmd); void handleRunDebug(cmd); }}
                        className="rounded-md border border-zinc-200 bg-[#F7F8FB] px-2 py-0.5 font-mono text-[11px] text-zinc-700 transition hover:border-indigo-400 hover:text-indigo-600 dark:border-zinc-700 dark:bg-[#0D1017] dark:text-zinc-300 dark:hover:border-indigo-500 dark:hover:text-indigo-300"
                      >
                        {cmd}
                      </button>
                    ))}
                  </div>
                </div>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-12">
                  <div className="sm:col-span-7">
                    <Field label={t('调试命令', 'Shell Command')}>
                      <input
                        value={debugCmd}
                        onChange={(e) => setDebugCmd(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && !e.shiftKey) {
                            e.preventDefault();
                            void handleRunDebug();
                          }
                        }}
                        placeholder="ls -la /workspace"
                        className={`${CLS.input} font-mono text-xs`}
                      />
                    </Field>
                  </div>
                  <div className="sm:col-span-3">
                    <Field label={t('工作目录', 'Workdir')}>
                      <input value={debugWorkdir} onChange={(e) => setDebugWorkdir(e.target.value)} placeholder="." className={`${CLS.input} font-mono text-xs`} />
                    </Field>
                  </div>
                  <div className="sm:col-span-2">
                    <Field label={t('超时秒数', 'Timeout')}>
                      <input type="number" min={5} max={120} value={debugTimeout} onChange={(e) => setDebugTimeout(e.target.value)} className={CLS.input} />
                    </Field>
                  </div>
                </div>
                <div className="flex items-center justify-between gap-2 pt-1">
                  <span className="text-[11px] text-zinc-400">
                    {t('直接在该在线沙箱容器中执行命令，不会自动提交持久化版本，已屏蔽控制面凭据。', 'Runs directly in this online sandbox without committing storage versions; bridge secrets are stripped.')}
                  </span>
                  <div className="flex items-center gap-2">
                    {debugLogs.length > 0 && (
                      <Btn size="sm" variant="ghost" onClick={() => setDebugLogs([])}>{t('清空记录', 'Clear')}</Btn>
                    )}
                    <Btn size="sm" variant="primary" disabled={debugRunning || !debugCmd.trim()} onClick={() => void handleRunDebug()}>
                      {debugRunning ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}
                      {debugRunning ? t('执行中...', 'Running...') : t('执行调试', 'Run')}
                    </Btn>
                  </div>
                </div>
              </div>
            )}

            <div className="space-y-3">
              {debugLogs.length === 0 ? (
                <div className="rounded-xl border border-dashed border-zinc-200 bg-white/70 py-12 text-center text-xs text-zinc-400 dark:border-zinc-800 dark:bg-[#151822]/60">
                  {t('输入命令或点击上方快捷诊断命令，实时检查容器内进程、日志与工作区文件。', 'Enter a command or click a preset above to inspect processes, logs, and workspace files live.')}
                </div>
              ) : (
                debugLogs.map((entry) => (
                  <div key={entry.id} className="overflow-hidden rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800 dark:bg-[#151822]">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-100 px-4 py-2 text-xs dark:border-zinc-800">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="font-mono font-semibold text-indigo-600 dark:text-indigo-400">$ {entry.command}</span>
                        <span className="font-mono text-[11px] text-zinc-400">{entry.workdir}</span>
                      </div>
                      <div className="flex items-center gap-1.5">
                        <Badge tone={entry.exitCode === 0 ? 'emerald' : 'red'} mono>exit {entry.exitCode}</Badge>
                        <Badge mono>{formatDuration(entry.durationMs)}</Badge>
                        <span className="font-mono text-[11px] text-zinc-400">{formatTime(entry.at)}</span>
                      </div>
                    </div>
                    <pre className="max-h-80 overflow-auto bg-zinc-950 p-3.5 font-mono text-xs text-zinc-100 whitespace-pre-wrap">
                      {entry.output || t('无标准输出', 'No output')}
                    </pre>
                  </div>
                ))
              )}
            </div>
          </div>
        ) : null}
      </div>

      <Modal
        open={newFileModal}
        title={t('新建文件', 'New File')}
        onClose={() => setNewFileModal(false)}
        footer={(
          <div className="flex justify-end gap-2">
            <Btn onClick={() => setNewFileModal(false)}>{t('取消', 'Cancel')}</Btn>
            <Btn variant="primary" onClick={() => void handleCreateFile()} disabled={savingFile}>
              <Check className="h-3.5 w-3.5" /> {t('保存并提交', 'Save & Commit')}
            </Btn>
          </div>
        )}
      >
        <div className="space-y-3">
          <Field label={t('文件路径', 'File Path')}>
            <input value={newFilePath} onChange={(e) => setNewFilePath(e.target.value)} placeholder="scripts/main.py" className={`${CLS.input} font-mono text-xs`} />
          </Field>
          <Field label={t('文件内容', 'Content')}>
            <textarea rows={8} value={newFileBody} onChange={(e) => setNewFileBody(e.target.value)} className={`${CLS.textarea} font-mono text-xs`} />
          </Field>
        </div>
      </Modal>
    </div>
  );
}
