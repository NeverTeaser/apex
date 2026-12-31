import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity, Box, Check, Clock, Code2, Cpu, Eye, FileText, FolderOpen, HardDrive, Loader2,
  Pencil, Play, Plus, RefreshCw, Save, Server, Share2, SlidersHorizontal, Square, Terminal, Trash2, X,
} from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { SandboxDetailView, type SandboxDetailTab } from '../components/SandboxDetailView';
import { Badge, Btn, CLS, EmptyState, Field, GatewaySelect, Modal, PageHeader, SearchInput, Select, Tabs } from '../components/ui';
import { hubAPI } from '../lib/api';
import { formatBytes, formatDuration, formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type {
  AXGateway, ArtifactInfo, SandboxExecutionItem, SandboxInstanceItem, SandboxPolicy,
  SandboxTemplateItem, StorageEntryItem, StorageSpaceItem,
} from '../types/api';

export type SandboxPageTab = 'instances' | 'execute' | 'files' | 'templates';

function statusBadgeTone(status: string): 'emerald' | 'red' | 'amber' | 'indigo' | 'slate' {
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

function instanceKindMeta(kind: string, t: (zh: string, en: string) => string): { label: string; tone: 'emerald' | 'indigo' | 'amber' | 'red' | 'slate' } {
  switch (kind) {
    case 'standalone_recovery': return { label: t('异常待恢复', 'Recovery'), tone: 'red' };
    case 'standalone_active': return { label: t('独立运行', 'Active'), tone: 'emerald' };
    case 'standalone_warm': return { label: t('预热缓存', 'Warm'), tone: 'indigo' };
    case 'standalone': return { label: t('独立沙箱', 'Standalone'), tone: 'slate' };
    case 'agent_shared': return { label: t('Agent 持久', 'Agent Shared'), tone: 'indigo' };
    case 'agent_session': return { label: t('会话沙箱', 'Session'), tone: 'amber' };
    case 'warm_pool': return { label: t('预热池', 'Warm Pool'), tone: 'slate' };
    default: return { label: kind || t('沙箱', 'Sandbox'), tone: 'slate' };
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

export function SandboxesPage({
  gateways,
  defaultGateway,
  canManage,
  isAdmin,
  tab: controlledTab,
  onTabChange,
  selectedInstance: controlledInstance,
  onSelectedInstanceChange,
  onSwitchToRuntimes,
  onSwitchToEnvProfiles,
  onPreviewArtifact,
  onNotify,
}: {
  gateways: AXGateway[];
  defaultGateway: string;
  canManage: boolean;
  isAdmin: boolean;
  tab?: SandboxPageTab;
  onTabChange?: (tab: SandboxPageTab) => void;
  selectedInstance?: { taskName: string; tab: SandboxDetailTab } | null;
  onSelectedInstanceChange?: (next: { taskName: string; tab: SandboxDetailTab } | null) => void;
  onSwitchToRuntimes?: () => void;
  onSwitchToEnvProfiles?: () => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [innerTab, setInnerTab] = useState<SandboxPageTab>(controlledTab || 'instances');
  const [innerInstance, setInnerInstance] = useState<{ taskName: string; tab: SandboxDetailTab } | null>(controlledInstance ?? null);
  const tab = controlledTab ?? innerTab;
  const setTab = useCallback((next: SandboxPageTab) => {
    setInnerTab(next);
    onTabChange?.(next);
  }, [onTabChange]);
  const selectedInstance = controlledInstance !== undefined ? controlledInstance : innerInstance;
  const setSelectedInstance = useCallback((next: { taskName: string; tab: SandboxDetailTab } | null) => {
    setInnerInstance(next);
    onSelectedInstanceChange?.(next);
  }, [onSelectedInstanceChange]);

  // Shared lists
  const [instances, setInstances] = useState<SandboxInstanceItem[]>([]);
  const [templates, setTemplates] = useState<SandboxTemplateItem[]>([]);
  const [executions, setExecutions] = useState<SandboxExecutionItem[]>([]);
  const [spaces, setSpaces] = useState<StorageSpaceItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [autoRefresh, setAutoRefresh] = useState(false);

  // Instance list filters
  const [instQuery, setInstQuery] = useState('');
  const [instKind, setInstKind] = useState<'all' | 'standalone' | 'warm' | 'recovery' | 'agent'>('all');

  // Execute tab state
  const [execTemplate, setExecTemplate] = useState('default');
  const [execCommand, setExecCommand] = useState('python3 -c "print(\'hello from sandbox\')"');
  const [execStorageKey, setExecStorageKey] = useState('');
  const [execStorageMode, setExecStorageMode] = useState<'read_write' | 'read_only'>('read_write');
  const [execCommitPolicy, setExecCommitPolicy] = useState<'on_success' | 'always'>('on_success');
  const [execMountPaths, setExecMountPaths] = useState('');
  const [execTimeout, setExecTimeout] = useState('60');
  const [execWait, setExecWait] = useState('30');
  const [running, setRunning] = useState(false);
  const [activeExec, setActiveExec] = useState<SandboxExecutionItem | null>(null);

  // Persistent Files tab state
  const [selectedSpaceID, setSelectedSpaceID] = useState('');
  const [selectedKey, setSelectedKey] = useState('');
  const [newSpaceKey, setNewSpaceKey] = useState('');
  const [fileVersion, setFileVersion] = useState(0);
  const [fileEntries, setFileEntries] = useState<StorageEntryItem[]>([]);
  const [fileTotalBytes, setFileTotalBytes] = useState(0);
  const [filesLoading, setFilesLoading] = useState(false);
  const [selectedPath, setSelectedPath] = useState('');
  const [editorContent, setEditorContent] = useState('');
  const [editorBinary, setEditorBinary] = useState(false);
  const [editorLoading, setEditorLoading] = useState(false);
  const [savingFile, setSavingFile] = useState(false);
  const [newFileModalOpen, setNewFileModalOpen] = useState(false);
  const [newFilePath, setNewFilePath] = useState('');
  const [newFileBody, setNewFileBody] = useState('');

  const selectedKeyRef = useRef('');
  selectedKeyRef.current = selectedKey;
  const listReqRef = useRef(0);
  const fileReqRef = useRef(0);

  // Templates tab modal state
  const [tplModalOpen, setTplModalOpen] = useState(false);
  const [editingTplName, setEditingTplName] = useState('');
  const [tplForm, setTplForm] = useState({
    name: '', description: '', image: '', cpu: '1000m', memory: '1Gi',
    gateway_name: defaultGateway, env_profile_ids: [] as string[], startup_script: '', default_timeout_sec: '60', max_timeout_sec: '600', warm_pool_size: '0', is_shared: false,
  });
  const [savingTpl, setSavingTpl] = useState(false);

  // Idle reclamation & warm pool policy state
  const [policy, setPolicy] = useState<SandboxPolicy | null>(null);
  const [policyModalOpen, setPolicyModalOpen] = useState(false);
  const [policyForm, setPolicyForm] = useState({
    ephemeral_idle_seconds: '1800',
    persistent_idle_seconds: '1800',
    storage_warm_idle_seconds: '180',
    default_warm_pool_size: '2',
  });
  const [savingPolicy, setSavingPolicy] = useState(false);

  const refreshCore = useCallback(async () => {
    setLoading(true);
    try {
      const [instRes, tplRes, execRes, spRes, polRes] = await Promise.all([
        hubAPI.listSandboxInstances().catch(() => ({ instances: [] })),
        hubAPI.listSandboxTemplates().catch(() => ({ items: [] })),
        hubAPI.listSandboxExecutions(40).catch(() => ({ executions: [] })),
        hubAPI.listStorageSpaces(60).catch(() => ({ spaces: [] })),
        hubAPI.getSandboxPolicy().catch(() => null),
      ]);
      setInstances(instRes.instances || []);
      setTemplates(tplRes.items || []);
      if (polRes) setPolicy(polRes);
      const execList = execRes.executions || [];
      setExecutions(execList);
      setActiveExec((prev) => {
        if (!prev) return execList[0] || null;
        return execList.find((e) => e.exec_id === prev.exec_id) || prev;
      });
      const spList = spRes.spaces || [];
      setSpaces(spList);
      if (!selectedKeyRef.current && spList[0]) {
        setSelectedSpaceID(spList[0].storage_id);
        setSelectedKey(spList[0].storage_key);
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void refreshCore(); }, [refreshCore]);

  useEffect(() => {
    if (!autoRefresh || selectedInstance) return;
    const timer = window.setInterval(() => { void refreshCore(); }, 5000);
    return () => window.clearInterval(timer);
  }, [autoRefresh, selectedInstance, refreshCore]);

  // Auto-poll active execution while queued or running so async runs update live.
  const activeExecID = activeExec?.exec_id || '';
  const activeExecStatus = activeExec?.status || '';
  useEffect(() => {
    if (!activeExecID || (activeExecStatus !== 'queued' && activeExecStatus !== 'running')) return;
    let alive = true;
    const timer = window.setInterval(async () => {
      try {
        const next = await hubAPI.getSandboxStatus(activeExecID);
        if (!alive) return;
        setActiveExec(next);
        if (next.status !== 'queued' && next.status !== 'running') {
          void refreshCore();
        }
      } catch { /* ignore transient poll error */ }
    }, 1500);
    return () => { alive = false; window.clearInterval(timer); };
  }, [activeExecID, activeExecStatus, refreshCore]);

  const loadStorageEntries = useCallback(async (id: string, key: string) => {
    const reqID = ++listReqRef.current;
    const cleanID = id.trim();
    const cleanKey = key.trim();
    if (!cleanID && !cleanKey) {
      setFileEntries([]);
      setFileVersion(0);
      setFileTotalBytes(0);
      return;
    }
    setFilesLoading(true);
    try {
      const res = await hubAPI.listStorageFiles({
        ...(cleanID ? { storage_id: cleanID } : {}),
        ...(cleanKey ? { storage_key: cleanKey } : {}),
        limit: 500,
      });
      if (reqID !== listReqRef.current) return;
      setFileEntries(res.entries || []);
      setFileVersion(res.version || 0);
      setFileTotalBytes(res.total_bytes || 0);
    } catch (err) {
      if (reqID !== listReqRef.current) return;
      onNotify(t('读取文件列表失败：{err}', 'Failed to list files: {err}', { err: (err as Error).message }), 'err');
    } finally {
      if (reqID === listReqRef.current) setFilesLoading(false);
    }
  }, [onNotify, t]);

  useEffect(() => {
    if (tab === 'files' && (selectedSpaceID || selectedKey) && !selectedInstance) {
      void loadStorageEntries(selectedSpaceID, selectedKey);
    }
  }, [tab, selectedSpaceID, selectedKey, selectedInstance, loadStorageEntries]);

  const handleDestroyInstance = useCallback(async (taskName: string) => {
    const ok = await confirm({
      title: t('回收销毁沙箱实例', 'Destroy Sandbox Instance'),
      target: taskName,
      description: t('确认立即销毁该沙箱 Pod 并清理关联的预热与恢复绑定？已提交的版本文件不会丢失。', 'Destroy this sandbox pod and clear warm or recovery bindings? Committed files are preserved.'),
      confirmText: t('确认回收', 'Destroy'),
      danger: true,
    });
    if (!ok) return;
    try {
      await hubAPI.destroySandboxInstance(taskName);
      onNotify(t('已回收沙箱实例 {name}', 'Destroyed sandbox {name}', { name: taskName }), 'ok');
      await refreshCore();
    } catch (err) {
      onNotify(t('回收失败：{err}', 'Destroy failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [confirm, onNotify, refreshCore, t]);

  const handleOpenFile = useCallback(async (filePath: string) => {
    if (!selectedSpaceID && !selectedKey) return;
    const reqID = ++fileReqRef.current;
    setSelectedPath(filePath);
    setEditorBinary(false);
    setEditorLoading(true);
    try {
      const res = await hubAPI.readStorageFile({
        ...(selectedSpaceID ? { storage_id: selectedSpaceID } : {}),
        ...(selectedKey ? { storage_key: selectedKey } : {}),
        path: filePath,
      });
      if (reqID !== fileReqRef.current) return;
      setEditorBinary(res.encoding === 'base64');
      setEditorContent(res.content ?? '');
    } catch (err) {
      if (reqID !== fileReqRef.current) return;
      setEditorContent('');
      setEditorBinary(false);
      onNotify(t('读取文件失败：{err}', 'Failed to read file: {err}', { err: (err as Error).message }), 'err');
    } finally {
      if (reqID === fileReqRef.current) setEditorLoading(false);
    }
  }, [selectedSpaceID, selectedKey, onNotify, t]);

  const handleSaveFile = useCallback(async () => {
    if ((!selectedSpaceID && !selectedKey) || !selectedPath || savingFile || editorBinary) return;
    setSavingFile(true);
    try {
      const res = await hubAPI.writeStorageFile({
        ...(selectedSpaceID ? { storage_id: selectedSpaceID } : {}),
        ...(selectedKey ? { storage_key: selectedKey } : {}),
        path: selectedPath,
        content: editorContent,
      });
      onNotify(t('已保存 {path} · v{ver}', 'Saved {path} · v{ver}', { path: res.path, ver: res.version }), 'ok');
      await Promise.all([loadStorageEntries(selectedSpaceID, selectedKey), refreshCore()]);
    } catch (err) {
      onNotify(t('保存失败：{err}', 'Save failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingFile(false);
    }
  }, [selectedSpaceID, selectedKey, selectedPath, editorContent, editorBinary, savingFile, onNotify, t, loadStorageEntries, refreshCore]);

  const handleCreateFile = useCallback(async () => {
    const key = (selectedKey || newSpaceKey).trim();
    const rel = newFilePath.trim();
    if ((!selectedSpaceID && !key) || !rel) {
      onNotify(t('请填写存储标识与文件路径', 'Storage key and file path are required'), 'err');
      return;
    }
    setSavingFile(true);
    try {
      const res = await hubAPI.writeStorageFile({
        ...(selectedSpaceID ? { storage_id: selectedSpaceID } : {}),
        ...(key ? { storage_key: key } : {}),
        path: rel,
        content: newFileBody,
      });
      setNewFileModalOpen(false);
      setNewFilePath('');
      setNewFileBody('');
      if (key) setSelectedKey(key);
      fileReqRef.current += 1;
      setSelectedPath(res.path);
      setEditorBinary(false);
      setEditorContent(newFileBody);
      onNotify(t('已写入 {path} · v{ver}', 'Created {path} · v{ver}', { path: res.path, ver: res.version }), 'ok');
      await Promise.all([loadStorageEntries(selectedSpaceID, key), refreshCore()]);
    } catch (err) {
      onNotify(t('写入失败：{err}', 'Write failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingFile(false);
    }
  }, [selectedSpaceID, selectedKey, newSpaceKey, newFilePath, newFileBody, onNotify, t, loadStorageEntries, refreshCore]);

  const handleDeleteFile = useCallback(async (filePath: string) => {
    if (!selectedSpaceID && !selectedKey) return;
    const ok = await confirm({
      title: t('删除文件', 'Delete File'),
      target: filePath,
      description: t('确认从 {key} 删除 {path}？操作会生成新版本。', 'Delete {path} from {key}? This creates a new version.', { key: selectedKey || selectedSpaceID, path: filePath }),
      confirmText: t('删除', 'Delete'),
      danger: true,
    });
    if (!ok) return;
    try {
      const res = await hubAPI.deleteStorageFile({
        ...(selectedSpaceID ? { storage_id: selectedSpaceID } : {}),
        ...(selectedKey ? { storage_key: selectedKey } : {}),
        path: filePath,
      });
      if (selectedPath === filePath) {
        fileReqRef.current += 1;
        setSelectedPath('');
        setEditorContent('');
        setEditorBinary(false);
      }
      onNotify(t('已删除 {path} · v{ver}', 'Deleted {path} · v{ver}', { path: filePath, ver: res.version }), 'ok');
      await Promise.all([loadStorageEntries(selectedSpaceID, selectedKey), refreshCore()]);
    } catch (err) {
      onNotify(t('删除失败：{err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [selectedSpaceID, selectedKey, selectedPath, confirm, onNotify, t, loadStorageEntries, refreshCore]);

  const handlePublishFile = useCallback(async (filePath: string) => {
    if (!selectedSpaceID && !selectedKey) return;
    try {
      const art: ArtifactInfo = await hubAPI.publishStorageFile({
        ...(selectedSpaceID ? { storage_id: selectedSpaceID } : {}),
        ...(selectedKey ? { storage_key: selectedKey } : {}),
        path: filePath,
      });
      onNotify(t('已发布产物 {name}', 'Published artifact {name}', { name: art.filename }), 'ok');
      onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path });
    } catch (err) {
      onNotify(t('发布失败：{err}', 'Publish failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [selectedSpaceID, selectedKey, onNotify, onPreviewArtifact, t]);

  const handleRunExec = useCallback(async () => {
    const cmdText = execCommand.trim();
    if (!cmdText || running) return;
    setRunning(true);
    try {
      const mountList = execMountPaths.split(',').map((s) => s.trim()).filter(Boolean);
      const parsedTimeout = Number.parseInt(execTimeout, 10);
      const timeoutVal = Number.isNaN(parsedTimeout) ? 60 : Math.max(5, Math.min(600, parsedTimeout));
      const parsedWait = Number.parseInt(execWait, 10);
      const waitVal = Number.isNaN(parsedWait) ? 30 : Math.max(0, Math.min(120, parsedWait));
      const res = await hubAPI.execSandbox({
        template: execTemplate || 'default',
        command: ['sh', '-c', cmdText],
        timeout_seconds: timeoutVal,
        wait_seconds: waitVal,
        ...(execStorageKey.trim() ? {
          storage_key: execStorageKey.trim(),
          storage_mode: execStorageMode,
          commit_policy: execCommitPolicy,
          ...(mountList.length ? { mount_paths: mountList } : {}),
        } : {}),
      });
      setActiveExec(res);
      await refreshCore();
      if (res.status === 'succeeded') {
        onNotify(t('命令执行完成', 'Execution succeeded'), 'ok');
      } else if (res.status === 'running' || res.status === 'queued') {
        onNotify(t('命令已转入后台异步运行，页面将自动刷新状态', 'Execution is running asynchronously and will auto-refresh'), 'ok');
      } else {
        onNotify(t('执行状态：{st}', 'Execution status: {st}', { st: res.status }), 'err');
      }
    } catch (err) {
      onNotify(t('执行请求失败：{err}', 'Execution request failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setRunning(false);
    }
  }, [execCommand, execTemplate, execStorageKey, execStorageMode, execCommitPolicy, execMountPaths, execTimeout, execWait, running, refreshCore, onNotify, t]);

  const handleCancelExec = useCallback(async (execID: string) => {
    try {
      const res = await hubAPI.cancelSandboxExec(execID);
      setActiveExec(res);
      await refreshCore();
      onNotify(t('已请求取消执行', 'Cancellation requested'), 'ok');
    } catch (err) {
      onNotify(t('取消失败：{err}', 'Cancel failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [refreshCore, onNotify, t]);

  const openEditTemplate = useCallback((tpl?: SandboxTemplateItem) => {
    if (tpl) {
      setEditingTplName(tpl.name);
      setTplForm({
        name: tpl.name,
        description: tpl.description || '',
        image: tpl.image || tpl.resolved_image || '',
        cpu: tpl.cpu || '1000m',
        memory: tpl.memory || '1Gi',
        gateway_name: tpl.gateway_name || defaultGateway,
        env_profile_ids: Array.isArray(tpl.env_profile_ids) ? [...tpl.env_profile_ids] : [],
        startup_script: tpl.startup_script || '',
        default_timeout_sec: String(tpl.default_timeout_sec || 60),
        max_timeout_sec: String(tpl.max_timeout_sec || 600),
        warm_pool_size: String(tpl.warm_pool_size || 0),
        is_shared: Boolean(tpl.is_shared),
      });
    } else {
      setEditingTplName('');
      setTplForm({
        name: '', description: '', image: '', cpu: '1000m', memory: '1Gi',
        gateway_name: defaultGateway, env_profile_ids: [], startup_script: '', default_timeout_sec: '60', max_timeout_sec: '600', warm_pool_size: '0', is_shared: false,
      });
    }
    setTplModalOpen(true);
  }, [defaultGateway]);

  const handleSaveTemplate = useCallback(async () => {
    if (!tplForm.name.trim() || savingTpl) return;
    setSavingTpl(true);
    try {
      const parsedWarm = Number.parseInt(tplForm.warm_pool_size, 10);
      await hubAPI.upsertSandboxTemplate({
        name: tplForm.name.trim(),
        description: tplForm.description.trim(),
        image: tplForm.image.trim(),
        cpu: tplForm.cpu.trim(),
        memory: tplForm.memory.trim(),
        gateway_name: tplForm.gateway_name.trim(),
        env_profile_ids: tplForm.env_profile_ids,
        startup_script: tplForm.startup_script.trim(),
        default_timeout_sec: Number.parseInt(tplForm.default_timeout_sec, 10) || 60,
        max_timeout_sec: Number.parseInt(tplForm.max_timeout_sec, 10) || 600,
        warm_pool_size: Number.isNaN(parsedWarm) ? 0 : Math.max(0, Math.min(16, parsedWarm)),
        is_shared: tplForm.is_shared,
      });
      setTplModalOpen(false);
      onNotify(t('运行模板已保存', 'Template saved'), 'ok');
      await refreshCore();
    } catch (err) {
      onNotify(t('保存模板失败：{err}', 'Save template failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingTpl(false);
    }
  }, [tplForm, savingTpl, onNotify, t, refreshCore]);

  const openPolicyModal = useCallback(() => {
    const cur = policy;
    setPolicyForm({
      ephemeral_idle_seconds: String(cur?.ephemeral_idle_seconds ?? 1800),
      persistent_idle_seconds: String(cur?.persistent_idle_seconds ?? 1800),
      storage_warm_idle_seconds: String(cur?.storage_warm_idle_seconds ?? 180),
      default_warm_pool_size: String(cur?.default_warm_pool_size ?? 0),
    });
    setPolicyModalOpen(true);
  }, [policy]);

  const handleSavePolicy = useCallback(async () => {
    if (savingPolicy) return;
    const ephem = Number.parseInt(policyForm.ephemeral_idle_seconds, 10);
    const persist = Number.parseInt(policyForm.persistent_idle_seconds, 10);
    const warm = Number.parseInt(policyForm.storage_warm_idle_seconds, 10);
    const pool = Number.parseInt(policyForm.default_warm_pool_size, 10);
    if (Number.isNaN(ephem) || Number.isNaN(persist) || Number.isNaN(warm) || Number.isNaN(pool)) {
      onNotify(t('请输入有效的整数配置', 'Please enter valid integer values'), 'err');
      return;
    }
    if (ephem < 30 || ephem > 86400) {
      onNotify(t('临时会话沙箱空闲销毁秒数需在 30 到 86400 之间', 'Ephemeral idle seconds must be between 30 and 86400'), 'err');
      return;
    }
    if (persist < 30 || persist > 604800) {
      onNotify(t('共享与持久沙箱空闲休眠秒数需在 30 到 604800 之间', 'Persistent idle seconds must be between 30 and 604800'), 'err');
      return;
    }
    if (warm < 15 || warm > 86400) {
      onNotify(t('独立沙箱热缓存回收秒数需在 15 到 86400 之间', 'Storage warm idle seconds must be between 15 and 86400'), 'err');
      return;
    }
    if (pool < 0 || pool > 16) {
      onNotify(t('默认预热池实例数需在 0 到 16 之间', 'Default warm pool size must be between 0 and 16'), 'err');
      return;
    }
    setSavingPolicy(true);
    try {
      const saved = await hubAPI.updateSandboxPolicy({
        ephemeral_idle_seconds: ephem,
        persistent_idle_seconds: persist,
        storage_warm_idle_seconds: warm,
        default_warm_pool_size: pool,
      });
      setPolicy(saved);
      setPolicyModalOpen(false);
      onNotify(t('回收与预热策略已更新并立即生效', 'Idle and warm pool policy saved'), 'ok');
      void refreshCore();
    } catch (err) {
      onNotify(t('保存策略失败：{err}', 'Save policy failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingPolicy(false);
    }
  }, [policyForm, savingPolicy, onNotify, t, refreshCore]);

  const handleResetPolicy = useCallback(async () => {
    if (savingPolicy) return;
    setSavingPolicy(true);
    try {
      const saved = await hubAPI.updateSandboxPolicy({ reset: true });
      setPolicy(saved);
      setPolicyForm({
        ephemeral_idle_seconds: String(saved.ephemeral_idle_seconds),
        persistent_idle_seconds: String(saved.persistent_idle_seconds),
        storage_warm_idle_seconds: String(saved.storage_warm_idle_seconds),
        default_warm_pool_size: String(saved.default_warm_pool_size),
      });
      setPolicyModalOpen(false);
      onNotify(t('已恢复为平台默认策略', 'Reset to default policy'), 'ok');
      void refreshCore();
    } catch (err) {
      onNotify(t('恢复默认失败：{err}', 'Reset policy failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingPolicy(false);
    }
  }, [savingPolicy, onNotify, t, refreshCore]);

  const handleDeleteTemplate = useCallback(async (name: string) => {
    const ok = await confirm({
      title: t('删除运行模板', 'Delete Template'),
      target: name,
      description: t('确认删除沙箱运行模板「{name}」？', 'Delete sandbox template "{name}"?', { name }),
      confirmText: t('删除', 'Delete'),
      danger: true,
    });
    if (!ok) return;
    try {
      await hubAPI.deleteSandboxTemplate(name);
      onNotify(t('已删除模板 {name}', 'Deleted template {name}', { name }), 'ok');
      await refreshCore();
    } catch (err) {
      onNotify(t('删除模板失败：{err}', 'Delete template failed: {err}', { err: (err as Error).message }), 'err');
    }
  }, [confirm, onNotify, t, refreshCore]);

  const templateOptions = useMemo(() => [
    { value: 'default', label: t('默认运行环境', 'Default Runtime') },
    ...templates.map((tpl) => ({ value: tpl.name, label: tpl.name })),
  ], [templates, t]);

  const stats = useMemo(() => {
    let online = 0;
    let active = 0;
    let warm = 0;
    let recovery = 0;
    for (const item of instances) {
      if (item.online) online++;
      if (item.active_run || item.exec_status === 'running' || item.exec_status === 'queued') active++;
      if (item.kind === 'standalone_warm' || item.kind === 'warm_pool') warm++;
      if (item.recovery_state) recovery++;
    }
    return { online, active, warm, recovery };
  }, [instances]);

  const filteredInstances = useMemo(() => {
    const q = instQuery.trim().toLowerCase();
    return instances.filter((it) => {
      const kind = String(it.kind ?? '');
      if (instKind === 'standalone' && !kind.startsWith('standalone')) return false;
      if (instKind === 'warm' && kind !== 'standalone_warm' && kind !== 'warm_pool') return false;
      if (instKind === 'recovery' && !it.recovery_state) return false;
      if (instKind === 'agent' && !kind.startsWith('agent')) return false;
      if (!q) return true;
      return `${it.task_name} ${it.storage_key || ''} ${it.agent_name || ''} ${it.session_id || ''} ${it.template || ''} ${it.image || ''} ${it.exec_id || ''}`.toLowerCase().includes(q);
    });
  }, [instances, instKind, instQuery]);

  if (selectedInstance) {
    return (
      <SandboxDetailView
        taskName={selectedInstance.taskName}
        initialTab={selectedInstance.tab}
        onTabChange={(nextTab) => setSelectedInstance({ taskName: selectedInstance.taskName, tab: nextTab })}
        canManage={canManage}
        onBack={() => { setSelectedInstance(null); void refreshCore(); }}
        onDestroyed={() => { setSelectedInstance(null); void refreshCore(); }}
        onPreviewArtifact={onPreviewArtifact}
        onNotify={onNotify}
      />
    );
  }

  const sandboxSubTabs = [
    { id: 'instances' as const, label: t('实例列表', 'Instances'), badge: instances.length || undefined, icon: Server },
    { id: 'execute' as const, label: t('命令执行', 'Execute'), badge: executions.length || undefined, icon: Play },
    { id: 'files' as const, label: t('持久化文件', 'Persistent Files'), badge: spaces.length || undefined, icon: HardDrive },
    { id: 'templates' as const, label: t('运行模板', 'Templates'), badge: templates.length || undefined, icon: Box },
  ];

  const hasUnifiedNav = Boolean(onSwitchToRuntimes);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        title={hasUnifiedNav ? t('运行时与沙箱', 'Runtimes & Sandboxes') : t('通用沙箱', 'Sandboxes')}
        tabs={hasUnifiedNav ? (
          <Tabs
            variant="underline"
            value="sandboxes"
            onChange={(next) => {
              if (next === 'runtimes') onSwitchToRuntimes?.();
              else if (next === 'env-profiles') onSwitchToEnvProfiles?.();
            }}
            items={[
              { id: 'runtimes', label: t('Agent 运行时', 'Agent Runtimes'), icon: Cpu },
              ...(onSwitchToEnvProfiles ? [{ id: 'env-profiles', label: t('环境变量', 'Env Profiles'), icon: SlidersHorizontal }] : []),
              { id: 'sandboxes', label: t('通用沙箱', 'Sandboxes'), badge: instances.length || undefined, icon: Terminal },
            ]}
          />
        ) : (
          <Tabs
            variant="underline"
            value={tab}
            onChange={(next) => setTab(next as SandboxPageTab)}
            items={sandboxSubTabs}
          />
        )}
        actions={(
          <div className="flex items-center gap-2">
            {tab === 'instances' && (
              <Btn size="sm" variant={autoRefresh ? 'soft' : 'secondary'} onClick={() => setAutoRefresh((v) => !v)}>
                <Activity className={`h-3.5 w-3.5 ${autoRefresh ? 'text-emerald-600 dark:text-emerald-400' : ''}`} />
                {autoRefresh ? t('自动刷新中', 'Auto Refresh On') : t('自动刷新', 'Auto Refresh')}
              </Btn>
            )}
            {tab === 'instances' && (
              <Btn size="sm" variant="primary" onClick={() => setTab('execute')}>
                <Play className="h-3.5 w-3.5" /> {t('运行命令', 'Run Command')}
              </Btn>
            )}
            {tab === 'templates' && canManage && (
              <Btn size="sm" variant="primary" onClick={() => openEditTemplate()}>
                <Plus className="h-3.5 w-3.5" /> {t('新建模板', 'New Template')}
              </Btn>
            )}
            {canManage && (
              <Btn size="sm" onClick={openPolicyModal}>
                <Clock className="h-3.5 w-3.5" /> {t('回收策略', 'Idle Policy')}
              </Btn>
            )}
            <Btn size="sm" onClick={() => void refreshCore()} disabled={loading}>
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
            </Btn>
          </div>
        )}
      />

      {hasUnifiedNav && (
        <div className="shrink-0 border-b border-zinc-200/80 bg-white px-5 py-2.5 sm:px-7 dark:border-zinc-800/80 dark:bg-[#11141D]">
          <Tabs value={tab} onChange={(next) => setTab(next as SandboxPageTab)} items={sandboxSubTabs} />
        </div>
      )}

      {tab === 'instances' && (
        <div className="min-h-0 flex-1 overflow-y-auto bg-[#F7F8FB] p-6 dark:bg-[#0D1017]">
          <div className="mx-auto max-w-[1440px] space-y-5">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
              {[
                { label: t('在线实例', 'Online'), val: stats.online, tone: 'text-emerald-600 dark:text-emerald-400' },
                { label: t('活跃执行', 'Active'), val: stats.active, tone: 'text-indigo-600 dark:text-indigo-400' },
                { label: t('预热缓存', 'Warm'), val: stats.warm, tone: 'text-sky-600 dark:text-sky-400' },
                { label: t('异常待恢复', 'Recovery'), val: stats.recovery, tone: stats.recovery > 0 ? 'text-red-600 dark:text-red-400' : 'text-zinc-500' },
                { label: t('持久化空间', 'Spaces'), val: spaces.length, tone: 'text-zinc-900 dark:text-zinc-100' },
                { label: t('运行模板', 'Templates'), val: templates.length, tone: 'text-zinc-900 dark:text-zinc-100' },
              ].map((card) => (
                <div key={card.label} className="rounded-xl border border-zinc-200/85 bg-white px-4 py-3 dark:border-zinc-800 dark:bg-[#151822]">
                  <div className="text-[11px] font-medium text-zinc-500 dark:text-zinc-400">{card.label}</div>
                  <div className={`mt-1 font-mono text-xl font-semibold tabular-nums ${card.tone}`}>{card.val}</div>
                </div>
              ))}
            </div>

            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2.5">
                <SearchInput
                  value={instQuery}
                  onChange={setInstQuery}
                  placeholder={t('搜索实例名、storage_key、Agent、模板或镜像', 'Search instance, storage_key, Agent, template, or image')}
                  className="w-80 max-w-full"
                />
                <Tabs
                  value={instKind}
                  onChange={(v) => setInstKind(v as typeof instKind)}
                  items={[
                    { id: 'all', label: t('全部', 'All'), badge: instances.length || '' },
                    { id: 'standalone', label: t('独立沙箱', 'Standalone') },
                    { id: 'warm', label: t('预热缓存', 'Warm') },
                    { id: 'recovery', label: t('异常待恢复', 'Recovery'), badge: stats.recovery || '' },
                    { id: 'agent', label: t('Agent 沙箱', 'Agent') },
                  ]}
                />
              </div>
            </div>

            {filteredInstances.length === 0 ? (
              <div className="rounded-xl border border-zinc-200/85 bg-white p-10 dark:border-zinc-800 dark:bg-[#151822]">
                <EmptyState
                  icon={<Server className="h-6 w-6" />}
                  title={instances.length === 0 ? t('当前没有运行中的沙箱实例', 'No active sandbox instances') : t('未找到匹配的沙箱实例', 'No matching sandbox instances')}
                  desc={t('沙箱按需拉起并在空闲后自动回收。可在命令执行页选择运行模板发起任务，实例创建后会在此实时展示。', 'Sandboxes boot on demand and reap after idle timeout. Run a command with any template to see live instances here.')}
                  action={(
                    <Btn variant="primary" size="sm" onClick={() => setTab('execute')}>
                      <Play className="h-3.5 w-3.5" /> {t('发起命令执行', 'Run Command')}
                    </Btn>
                  )}
                />
              </div>
            ) : (
              <div className="overflow-x-auto rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800 dark:bg-[#151822]">
                <table className="w-full min-w-[880px] text-left text-xs">
                  <thead className="border-b border-zinc-200/80 bg-[#F7F8FB] text-[11px] font-medium text-zinc-500 dark:border-zinc-800 dark:bg-[#10131B] dark:text-zinc-400">
                    <tr>
                      <th className="px-4 py-2.5">{t('沙箱实例', 'Sandbox Instance')}</th>
                      <th className="px-4 py-2.5">{t('绑定归属', 'Binding')}</th>
                      <th className="px-4 py-2.5">{t('模板与规格', 'Template & Spec')}</th>
                      <th className="px-4 py-2.5">{t('状态与空闲', 'Status & Idle')}</th>
                      <th className="px-4 py-2.5 text-right">{t('操作', 'Actions')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {filteredInstances.map((it) => {
                      const km = instanceKindMeta(it.kind, t);
                      return (
                        <tr key={it.task_name} className="transition hover:bg-zinc-50/70 dark:hover:bg-zinc-800/35">
                          <td className="px-4 py-3">
                            <button
                              type="button"
                              onClick={() => setSelectedInstance({ taskName: it.task_name, tab: 'overview' })}
                              className="group flex flex-col items-start gap-1 text-left"
                            >
                              <span className="flex items-center gap-2">
                                <span className={`h-2 w-2 rounded-full ${it.online ? 'animate-pulse bg-emerald-500' : 'bg-zinc-300 dark:bg-zinc-600'}`} />
                                <span className="font-mono font-semibold text-zinc-900 group-hover:text-indigo-600 dark:text-zinc-100 dark:group-hover:text-indigo-400">{it.task_name}</span>
                                <Badge tone={km.tone}>{km.label}</Badge>
                              </span>
                              {it.exec_id && (
                                <span className="pl-4 font-mono text-[11px] text-zinc-400">{it.exec_id} · {it.exec_status}</span>
                              )}
                            </button>
                          </td>
                          <td className="px-4 py-3">
                            {it.storage_key ? (
                              <div className="space-y-0.5">
                                <div className="font-mono font-medium text-zinc-800 dark:text-zinc-200">{it.storage_key}</div>
                                <div className="font-mono text-[11px] text-zinc-400">v{it.head_version || 0} · warm v{it.warm_version || 0}</div>
                              </div>
                            ) : it.agent_name ? (
                              <div className="space-y-0.5">
                                <div className="font-medium text-zinc-800 dark:text-zinc-200">{it.agent_name}</div>
                                {it.session_id && <div className="font-mono text-[11px] text-zinc-400">{it.session_id}</div>}
                              </div>
                            ) : (
                              <span className="text-zinc-400">{t('临时沙箱', 'Ephemeral')}</span>
                            )}
                          </td>
                          <td className="max-w-[280px] px-4 py-3">
                            <div className="flex items-center gap-1.5">
                              {it.template && <Badge mono>{it.template}</Badge>}
                              <span className="font-mono text-[11px] text-zinc-500">{it.cpu || '-'} / {it.memory || '-'}</span>
                            </div>
                            {it.image && (
                              <div className="mt-0.5 truncate font-mono text-[11px] text-zinc-400" title={it.image}>{it.image}</div>
                            )}
                          </td>
                          <td className="px-4 py-3">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge tone={it.online ? 'emerald' : 'slate'}>{it.online ? t('在线', 'Online') : t('离线', 'Offline')}</Badge>
                              {it.recovery_state && <Badge tone="red">{it.recovery_state}</Badge>}
                            </div>
                            <div className="mt-0.5 font-mono text-[11px] text-zinc-400">
                              {it.active_run ? t('运行中', 'Running') : `${t('空闲', 'Idle')} ${formatIdle(it.idle_seconds)}`}
                            </div>
                          </td>
                          <td className="px-4 py-3 text-right">
                            <div className="flex items-center justify-end gap-1.5">
                              <Btn size="xs" variant="soft" onClick={() => setSelectedInstance({ taskName: it.task_name, tab: 'overview' })}>
                                <Eye className="h-3 w-3" /> {t('详情', 'Detail')}
                              </Btn>
                              {canManage && it.online && (
                                <Btn size="xs" onClick={() => setSelectedInstance({ taskName: it.task_name, tab: 'debug' })}>
                                  <Terminal className="h-3 w-3" /> {t('调试', 'Debug')}
                                </Btn>
                              )}
                              {canManage && (
                                <Btn size="xs" variant="ghost" onClick={() => void handleDestroyInstance(it.task_name)} title={t('回收销毁', 'Destroy')}>
                                  <Trash2 className="h-3.5 w-3.5 text-red-500" />
                                </Btn>
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>
      )}

      {tab === 'execute' && (
        <div className="min-h-0 flex-1 overflow-y-auto bg-[#F7F8FB] p-6 dark:bg-[#0D1017]">
          <div className="grid grid-cols-1 gap-5 xl:grid-cols-12">
            <div className="space-y-4 rounded-xl border border-zinc-200/85 bg-white p-5 xl:col-span-5 dark:border-zinc-800 dark:bg-[#151822]">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-zinc-900 dark:text-zinc-100">
                <Code2 className="h-4 w-4 text-indigo-500" />
                {t('执行配置', 'Execution Config')}
              </h2>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label={t('运行模板', 'Template')}>
                  <Select value={execTemplate} onChange={setExecTemplate} options={templateOptions} />
                </Field>
                <Field label={t('存储空间标识', 'Storage Key')}>
                  <input
                    list="sandbox-storage-keys"
                    value={execStorageKey}
                    onChange={(e) => setExecStorageKey(e.target.value)}
                    placeholder={t('留空表示临时计算', 'Leave blank for ephemeral run')}
                    className={`${CLS.input} font-mono text-xs`}
                  />
                  <datalist id="sandbox-storage-keys">
                    {spaces.map((sp) => <option key={sp.storage_id} value={sp.storage_key} />)}
                  </datalist>
                </Field>
              </div>
              {execStorageKey.trim() !== '' && (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field label={t('读写模式', 'Storage Mode')}>
                    <Select
                      value={execStorageMode}
                      onChange={(v) => setExecStorageMode(v as 'read_write' | 'read_only')}
                      options={[
                        { value: 'read_write', label: t('读写并提交', 'Read & Write') },
                        { value: 'read_only', label: t('只读并发', 'Read Only') },
                      ]}
                    />
                  </Field>
                  <Field label={t('提交策略', 'Commit Policy')}>
                    <Select
                      value={execCommitPolicy}
                      onChange={(v) => setExecCommitPolicy(v as 'on_success' | 'always')}
                      options={[
                        { value: 'on_success', label: t('成功时提交', 'On Success') },
                        { value: 'always', label: t('总是提交', 'Always') },
                      ]}
                    />
                  </Field>
                  <div className="sm:col-span-2">
                    <Field label={t('子目录同步白名单', 'Mount Paths')}>
                      <input
                        value={execMountPaths}
                        onChange={(e) => setExecMountPaths(e.target.value)}
                        placeholder={t('可选，多个路径用英文逗号分隔', 'Optional comma-separated subpaths')}
                        className={`${CLS.input} font-mono text-xs`}
                      />
                    </Field>
                  </div>
                </div>
              )}
              <Field label={t('执行命令', 'Command')}>
                <textarea
                  rows={4}
                  value={execCommand}
                  onChange={(e) => setExecCommand(e.target.value)}
                  className={`${CLS.textarea} font-mono text-xs`}
                />
              </Field>
              <div className="grid grid-cols-2 gap-3">
                <Field label={t('超时秒数', 'Timeout Seconds')}>
                  <input type="number" min={5} max={600} value={execTimeout} onChange={(e) => setExecTimeout(e.target.value)} className={CLS.input} />
                </Field>
                <Field label={t('同步等待秒数，0 为异步', 'Wait Seconds, 0 for Async')}>
                  <input type="number" min={0} max={120} value={execWait} onChange={(e) => setExecWait(e.target.value)} className={CLS.input} />
                </Field>
              </div>
              <div className="flex items-center justify-end gap-2 pt-1">
                {activeExec && (activeExec.status === 'running' || activeExec.status === 'queued') && (
                  <Btn size="sm" variant="danger" onClick={() => void handleCancelExec(activeExec.exec_id)}>
                    <Square className="h-3.5 w-3.5" /> {t('取消执行', 'Cancel')}
                  </Btn>
                )}
                <Btn size="sm" variant="primary" onClick={() => void handleRunExec()} disabled={running || !execCommand.trim()}>
                  {running ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}
                  {running ? t('执行中...', 'Running...') : t('运行命令', 'Run Command')}
                </Btn>
              </div>
            </div>

            <div className="space-y-4 xl:col-span-7">
              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Terminal className="h-4 w-4 text-indigo-500" />
                    <span className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('执行输出', 'Execution Output')}</span>
                    {activeExec && <Badge mono>{activeExec.exec_id}</Badge>}
                  </div>
                  {activeExec && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge tone={statusBadgeTone(activeExec.status)}>{activeExec.status}</Badge>
                      {activeExec.exit_code !== undefined && activeExec.exit_code !== null && (
                        <Badge mono>exit {activeExec.exit_code}</Badge>
                      )}
                      {execDurationMs(activeExec) > 0 && (
                        <Badge mono>{formatDuration(execDurationMs(activeExec))}</Badge>
                      )}
                      {activeExec.commit_status && (
                        <Badge tone={statusBadgeTone(activeExec.commit_status)}>
                          {activeExec.commit_status}{activeExec.committed_version ? ` · v${activeExec.committed_version}` : ''}
                        </Badge>
                      )}
                    </div>
                  )}
                </div>
                {!activeExec ? (
                  <p className="py-10 text-center text-xs text-zinc-400">{t('运行一条命令或从下方历史记录中选择查看输出', 'Run a command or select a record below')}</p>
                ) : (
                  <div className="space-y-3">
                    {(activeExec.error || activeExec.commit_error) && (
                      <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-300">
                        {activeExec.error || activeExec.commit_error}
                      </div>
                    )}
                    <pre className="max-h-72 overflow-auto rounded-lg bg-zinc-950 p-3.5 font-mono text-xs text-zinc-100 whitespace-pre-wrap">
                      {activeExec.output || t('无标准输出', 'No output')}
                    </pre>
                    {activeExec.artifacts && activeExec.artifacts.length > 0 && (
                      <div className="flex flex-wrap gap-2">
                        {activeExec.artifacts.map((art) => (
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

              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                <h3 className="mb-3 text-xs font-semibold uppercase tracking-wide text-zinc-500 dark:text-zinc-400">
                  {t('最近执行记录', 'Recent Executions')}
                </h3>
                {executions.length === 0 ? (
                  <p className="py-4 text-xs text-zinc-400">{t('暂无执行记录', 'No executions yet')}</p>
                ) : (
                  <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {executions.map((ex) => (
                      <button
                        key={ex.exec_id}
                        type="button"
                        onClick={() => setActiveExec(ex)}
                        className={`flex w-full items-center justify-between gap-3 py-2.5 text-left text-xs transition hover:bg-zinc-50 dark:hover:bg-zinc-800/40 ${activeExec?.exec_id === ex.exec_id ? 'bg-indigo-50/50 dark:bg-indigo-500/10' : ''}`}
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{ex.exec_id}</span>
                            <Badge tone={statusBadgeTone(ex.status)}>{ex.status}</Badge>
                            {ex.template && <Badge mono>{ex.template}</Badge>}
                            {ex.storage_key && <Badge mono>{ex.storage_key}</Badge>}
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
            </div>
          </div>
        </div>
      )}

      {tab === 'files' && (
        <div className="min-h-0 flex-1 overflow-y-auto bg-[#F7F8FB] p-6 dark:bg-[#0D1017]">
          <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
            <div className="space-y-3 rounded-xl border border-zinc-200/85 bg-white p-4 lg:col-span-3 dark:border-zinc-800 dark:bg-[#151822]">
              <div className="flex items-center justify-between">
                <h2 className="text-xs font-semibold text-zinc-700 dark:text-zinc-200">{t('存储空间', 'Storage Spaces')}</h2>
                <Badge mono>{spaces.length}</Badge>
              </div>
              <div className="flex gap-1.5">
                <input
                  value={newSpaceKey}
                  onChange={(e) => setNewSpaceKey(e.target.value)}
                  placeholder={t('输入 storage_key', 'Enter storage_key')}
                  className={`${CLS.input} font-mono text-xs`}
                />
                <Btn
                  size="sm"
                  onClick={() => {
                    const k = newSpaceKey.trim();
                    if (!k) return;
                    fileReqRef.current += 1;
                    setSelectedSpaceID('');
                    setSelectedKey(k);
                    setSelectedPath('');
                    setEditorContent('');
                    setEditorBinary(false);
                    setNewSpaceKey('');
                  }}
                >
                  {t('打开', 'Open')}
                </Btn>
              </div>
              <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {spaces.map((sp) => (
                  <button
                    key={sp.storage_id}
                    type="button"
                    onClick={() => { fileReqRef.current += 1; setSelectedSpaceID(sp.storage_id); setSelectedKey(sp.storage_key); setSelectedPath(''); setEditorContent(''); setEditorBinary(false); }}
                    className={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition ${(selectedSpaceID ? selectedSpaceID === sp.storage_id : selectedKey === sp.storage_key) ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300' : 'hover:bg-zinc-50 dark:hover:bg-zinc-800/60'}`}
                  >
                    <div className="min-w-0">
                      <div className="truncate font-mono font-medium">{sp.storage_key}</div>
                      {sp.end_user_id && <div className="truncate font-mono text-[10.5px] text-indigo-500/80 dark:text-indigo-400/80">{sp.end_user_id}</div>}
                      <div className="text-[11px] text-zinc-400">v{sp.head_version} · {sp.file_count} {t('文件', 'files')} · {formatBytes(sp.total_bytes)}</div>
                    </div>
                    {sp.recovery_state && <Badge tone="red">{sp.recovery_state}</Badge>}
                  </button>
                ))}
              </div>
            </div>

            <div className="space-y-4 lg:col-span-9">
              <div className="rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <FolderOpen className="h-4 w-4 text-indigo-500" />
                    <span className="font-mono text-sm font-semibold text-zinc-900 dark:text-zinc-100">{selectedKey || t('未选择空间', 'No space selected')}</span>
                    {selectedKey && <Badge mono>v{fileVersion}</Badge>}
                    {selectedKey && <Badge tone="slate">{formatBytes(fileTotalBytes)}</Badge>}
                  </div>
                  <div className="flex items-center gap-2">
                    {selectedKey && (
                      <Btn size="xs" variant="primary" onClick={() => setNewFileModalOpen(true)}>
                        <Plus className="h-3.5 w-3.5" /> {t('新建文件', 'New File')}
                      </Btn>
                    )}
                    {selectedKey && (
                      <Btn size="xs" onClick={() => void loadStorageEntries(selectedSpaceID, selectedKey)} disabled={filesLoading}>
                        <RefreshCw className={`h-3.5 w-3.5 ${filesLoading ? 'animate-spin' : ''}`} />
                      </Btn>
                    )}
                  </div>
                </div>

                {!selectedKey ? (
                  <EmptyState icon={<HardDrive className="h-6 w-6" />} title={t('选择或输入一个 storage_key', 'Select or enter a storage_key')} desc={t('支持离线浏览、读写与版本提交，无需启动沙箱。', 'Browse, edit, and commit versioned files offline without booting a sandbox.')} />
                ) : fileEntries.length === 0 ? (
                  <EmptyState icon={<FileText className="h-6 w-6" />} title={t('该空间暂无文件', 'No files in this space')} desc={t('点击右上角新建文件，或在命令执行页传入该 storage_key 生成文件。', 'Create a file above or run a command targeting this storage_key.')} />
                ) : (
                  <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {fileEntries.map((entry) => (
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
                    <textarea
                      rows={12}
                      value={editorContent}
                      onChange={(e) => setEditorContent(e.target.value)}
                      className={`${CLS.textarea} font-mono text-xs`}
                    />
                  )}
                </div>
              )}
            </div>
          </div>
        </div>
      )}

      {tab === 'templates' && (
        <div className="min-h-0 flex-1 overflow-y-auto bg-[#F7F8FB] p-6 dark:bg-[#0D1017]">
          {templates.length === 0 ? (
            <EmptyState
              icon={<Box className="h-6 w-6" />}
              title={t('暂无自定义运行模板', 'No sandbox templates yet')}
              desc={t('由管理员预登记镜像、资源规格与出网网关后，外部调用只需传模板名即可执行。', 'Register container images, resource limits, and egress gateways so callers run by template name.')}
            />
          ) : (
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
              {templates.map((tpl) => (
                <div key={tpl.id} className="space-y-3 rounded-xl border border-zinc-200/85 bg-white p-5 dark:border-zinc-800 dark:bg-[#151822]">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="truncate font-mono text-sm font-semibold text-zinc-900 dark:text-zinc-100">{tpl.name}</span>
                        {tpl.is_shared && <Badge tone="indigo">{t('共享', 'Shared')}</Badge>}
                      </div>
                      {tpl.description && <p className="mt-1 text-xs text-zinc-500">{tpl.description}</p>}
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Btn size="xs" variant="soft" onClick={() => { setExecTemplate(tpl.name); setTab('execute'); }}>
                        <Play className="h-3 w-3" /> {t('使用', 'Use')}
                      </Btn>
                      {canManage && (!tpl.is_shared || isAdmin) && (
                        <Btn size="xs" variant="ghost" onClick={() => openEditTemplate(tpl)} title={t('编辑模板', 'Edit template')}>
                          <Pencil className="h-3.5 w-3.5" />
                        </Btn>
                      )}
                      {canManage && (!tpl.is_shared || isAdmin) && (
                        <Btn size="xs" variant="ghost" onClick={() => void handleDeleteTemplate(tpl.name)} title={t('删除模板', 'Delete template')}>
                          <Trash2 className="h-3.5 w-3.5 text-red-500" />
                        </Btn>
                      )}
                    </div>
                  </div>
                  <dl className="space-y-1.5 text-xs text-zinc-600 dark:text-zinc-300">
                    <div className="flex justify-between gap-2"><dt className="shrink-0 text-zinc-400">{t('镜像', 'Image')}</dt><dd className="truncate font-mono" title={tpl.resolved_image || tpl.image}>{tpl.resolved_image || tpl.image || t('默认', 'Default')}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('规格', 'Resources')}</dt><dd className="font-mono">{tpl.cpu || '-'} / {tpl.memory || '-'}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('出网网关', 'Gateway')}</dt><dd className="font-mono">{tpl.gateway_name || defaultGateway}</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('超时上限', 'Timeout')}</dt><dd className="font-mono">{tpl.default_timeout_sec}s / {tpl.max_timeout_sec}s</dd></div>
                    <div className="flex justify-between gap-2"><dt className="text-zinc-400">{t('预热池', 'Warm Pool')}</dt><dd className="font-mono">{tpl.warm_pool_size || 0}</dd></div>
                    {tpl.startup_script && (
                      <div className="pt-1">
                        <dt className="text-zinc-400">{t('启动脚本', 'Startup Script')}</dt>
                        <dd className="mt-1 truncate rounded bg-zinc-100 px-2 py-1 font-mono text-[11px] text-zinc-700 dark:bg-zinc-900 dark:text-zinc-300" title={tpl.startup_script}>{tpl.startup_script}</dd>
                      </div>
                    )}
                  </dl>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      <Modal
        open={newFileModalOpen}
        title={t('新建文件', 'New File')}
        onClose={() => setNewFileModalOpen(false)}
        footer={(
          <div className="flex justify-end gap-2">
            <Btn onClick={() => setNewFileModalOpen(false)}>{t('取消', 'Cancel')}</Btn>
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

      <Modal
        open={tplModalOpen}
        title={editingTplName ? t('编辑沙箱运行模板', 'Edit Sandbox Template') : t('新建沙箱运行模板', 'New Sandbox Template')}
        onClose={() => setTplModalOpen(false)}
        footer={(
          <div className="flex justify-end gap-2">
            <Btn onClick={() => setTplModalOpen(false)}>{t('取消', 'Cancel')}</Btn>
            <Btn variant="primary" onClick={() => void handleSaveTemplate()} disabled={savingTpl || !tplForm.name.trim()}>
              {savingTpl ? t('保存中...', 'Saving...') : t('保存模板', 'Save Template')}
            </Btn>
          </div>
        )}
      >
        <div className="space-y-3">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('模板名称', 'Template Name')}>
              <input value={tplForm.name} disabled={Boolean(editingTplName)} onChange={(e) => setTplForm((p) => ({ ...p, name: e.target.value }))} placeholder="base" className={`${CLS.input} font-mono text-xs`} />
            </Field>
            <Field label={t('出网网关', 'Egress Gateway')}>
              <GatewaySelect gateways={gateways} fallback={defaultGateway} value={tplForm.gateway_name} onChange={(v) => setTplForm((p) => ({ ...p, gateway_name: v }))} />
            </Field>
          </div>
          <Field label={t('容器镜像', 'Container Image')}>
            <input value={tplForm.image} onChange={(e) => setTplForm((p) => ({ ...p, image: e.target.value }))} placeholder="python:3.12-slim" className={`${CLS.input} font-mono text-xs`} />
          </Field>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
            <Field label="CPU"><input value={tplForm.cpu} onChange={(e) => setTplForm((p) => ({ ...p, cpu: e.target.value }))} className={CLS.input} /></Field>
            <Field label={t('内存', 'Memory')}><input value={tplForm.memory} onChange={(e) => setTplForm((p) => ({ ...p, memory: e.target.value }))} className={CLS.input} /></Field>
            <Field label={t('预热池', 'Warm Pool')}><input type="number" min={0} max={16} value={tplForm.warm_pool_size} onChange={(e) => setTplForm((p) => ({ ...p, warm_pool_size: e.target.value }))} className={CLS.input} /></Field>
            <Field label={t('默认超时', 'Default Timeout')}><input type="number" value={tplForm.default_timeout_sec} onChange={(e) => setTplForm((p) => ({ ...p, default_timeout_sec: e.target.value }))} className={CLS.input} /></Field>
            <Field label={t('最大超时', 'Max Timeout')}><input type="number" value={tplForm.max_timeout_sec} onChange={(e) => setTplForm((p) => ({ ...p, max_timeout_sec: e.target.value }))} className={CLS.input} /></Field>
          </div>
          <Field label={t('说明', 'Description')}>
            <input value={tplForm.description} onChange={(e) => setTplForm((p) => ({ ...p, description: e.target.value }))} className={CLS.input} />
          </Field>
          <Field label={t('初始化脚本', 'Startup Script')}>
            <textarea rows={3} value={tplForm.startup_script} onChange={(e) => setTplForm((p) => ({ ...p, startup_script: e.target.value }))} className={`${CLS.textarea} font-mono text-xs`} />
          </Field>
          {isAdmin && (
            <label className="flex items-center gap-2 text-xs text-zinc-700 dark:text-zinc-300">
              <input type="checkbox" checked={tplForm.is_shared} onChange={(e) => setTplForm((p) => ({ ...p, is_shared: e.target.checked }))} />
              {t('全平台租户共享可见', 'Share across all tenants')}
            </label>
          )}
        </div>
      </Modal>

      <Modal
        open={policyModalOpen}
        title={t('沙箱回收与预热策略', 'Sandbox Idle & Warm Pool Policy')}
        onClose={() => setPolicyModalOpen(false)}
        footer={(
          <div className="flex w-full items-center justify-between gap-2">
            <div>
              {policy?.custom_configured && (
                <Btn variant="ghost" onClick={() => void handleResetPolicy()} disabled={savingPolicy}>
                  {t('恢复默认', 'Reset Defaults')}
                </Btn>
              )}
            </div>
            <div className="flex items-center gap-2">
              <Btn onClick={() => setPolicyModalOpen(false)}>{t('取消', 'Cancel')}</Btn>
              <Btn variant="primary" onClick={() => void handleSavePolicy()} disabled={savingPolicy}>
                <Save className="h-3.5 w-3.5" /> {savingPolicy ? t('保存中...', 'Saving...') : t('保存策略', 'Save Policy')}
              </Btn>
            </div>
          </div>
        )}
      >
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('临时会话沙箱空闲销毁秒数', 'Ephemeral Session Idle Seconds')}>
              <input
                type="number"
                min={30}
                max={86400}
                value={policyForm.ephemeral_idle_seconds}
                onChange={(e) => setPolicyForm((p) => ({ ...p, ephemeral_idle_seconds: e.target.value }))}
                className={`${CLS.input} font-mono text-xs`}
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                {t('适用于 sbe-* 沙箱，范围 30–86400 秒，默认 {v} 秒', 'Applies to sbe-* sandboxes, 30–86400s, default {v}s', { v: policy?.defaults?.ephemeral_idle_seconds ?? 1800 })}
              </p>
            </Field>
            <Field label={t('共享与持久沙箱空闲休眠秒数', 'Persistent Sandbox Idle Seconds')}>
              <input
                type="number"
                min={30}
                max={604800}
                value={policyForm.persistent_idle_seconds}
                onChange={(e) => setPolicyForm((p) => ({ ...p, persistent_idle_seconds: e.target.value }))}
                className={`${CLS.input} font-mono text-xs`}
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                {t('适用于 sb-* 与 sbp-* 沙箱，范围 30–604800 秒，默认 {v} 秒', 'Applies to sb-* and sbp-* sandboxes, 30–604800s, default {v}s', { v: policy?.defaults?.persistent_idle_seconds ?? 1800 })}
              </p>
            </Field>
            <Field label={t('独立沙箱热缓存回收秒数', 'Storage Warm Idle Seconds')}>
              <input
                type="number"
                min={15}
                max={86400}
                value={policyForm.storage_warm_idle_seconds}
                onChange={(e) => setPolicyForm((p) => ({ ...p, storage_warm_idle_seconds: e.target.value }))}
                className={`${CLS.input} font-mono text-xs`}
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                {t('适用于带 storage_key 的 sbx-* 热实例，范围 15–86400 秒，默认 {v} 秒', 'Applies to storage_key sbx-* warm instances, 15–86400s, default {v}s', { v: policy?.defaults?.storage_warm_idle_seconds ?? 180 })}
              </p>
            </Field>
            <Field label={t('默认预热池实例数', 'Default Warm Pool Size')}>
              <input
                type="number"
                min={0}
                max={16}
                value={policyForm.default_warm_pool_size}
                onChange={(e) => setPolicyForm((p) => ({ ...p, default_warm_pool_size: e.target.value }))}
                className={`${CLS.input} font-mono text-xs`}
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                {t('控制 default 模板预热池，范围 0–16，设为 0 关闭，默认 {v}', 'Controls default template warm pool, 0–16, 0 disables, default {v}', { v: policy?.defaults?.default_warm_pool_size ?? 2 })}
              </p>
            </Field>
          </div>
          <p className="rounded-lg border border-zinc-200/80 bg-zinc-50 px-3 py-2 text-[11.5px] text-zinc-600 dark:border-zinc-800 dark:bg-zinc-900/50 dark:text-zinc-400">
            {t('策略按当前租户保存，无需重启服务，巡检任务将在 30 秒内按新阈值生效。自定义模板的预热池请在运行模板卡片中单独调整。', 'Saved per tenant without restart. The reaper picks up new thresholds within 30s. Configure custom template warm pools in Templates.')}
          </p>
        </div>
      </Modal>
    </div>
  );
}
