import { useCallback, useEffect, useRef, useState, type ClipboardEvent, type DragEvent } from 'react';
import {
  Brain, ChevronDown, ChevronUp, FileText, Loader2,
  Minimize2, Paperclip, Send, Square, Terminal, Trash2, X,
} from 'lucide-react';
import { InlineApprovalBar } from './ApprovalBanner';
import { useConfirm } from './ConfirmDialog';
import { SessionAgentTab } from './SessionAgentTab';
import { SessionArtifactsTab } from './SessionArtifactsTab';
import { SessionResourcesTab } from './SessionResourcesTab';
import { SessionTracesTab } from './SessionTracesTab';
import type { LiveTrajectoryTurn } from './TrajectoryView';
import { Btn, Select } from './ui';
import { hubAPI } from '../lib/api';
import { formatBytes, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { SessionDetailTab } from '../lib/urlState';
import type {
  AXTask, AXWorkspace, AgentRunRecord, ArtifactInfo, AttachmentInput, EnvProfile, GlobalSessionSummary,
  MCPServerItem, MemoryItem, ModelConfig, SkillItem, ToolApproval, TranscriptMessage,
} from '../types/api';

const MAX_ATTACHMENTS = 8;
const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
const MAX_PDF_BYTES = 20 * 1024 * 1024;
const ACCEPT_ATTACHMENTS = 'image/png,image/jpeg,image/webp,image/gif,application/pdf';

interface PendingAttachment {
  id: string;
  filename: string;
  size: number;
  mimeType: string;
  isImage: boolean;
  previewURL?: string;
  artifact?: ArtifactInfo;
  uploading: boolean;
  error?: string;
}

function classifyUploadFile(file: File): { ok: boolean; isImage: boolean; mimeType: string; maxBytes: number } {
  const ct = (file.type || '').toLowerCase();
  const name = (file.name || '').toLowerCase();
  if (ct === 'application/pdf' || name.endsWith('.pdf')) {
    return { ok: true, isImage: false, mimeType: 'application/pdf', maxBytes: MAX_PDF_BYTES };
  }
  if (['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(ct) || /\.(png|jpe?g|webp|gif)$/.test(name)) {
    const fallback = name.endsWith('.png') ? 'image/png' : name.endsWith('.webp') ? 'image/webp' : name.endsWith('.gif') ? 'image/gif' : 'image/jpeg';
    return { ok: true, isImage: true, mimeType: ct || fallback, maxBytes: MAX_IMAGE_BYTES };
  }
  return { ok: false, isImage: false, mimeType: ct, maxBytes: MAX_IMAGE_BYTES };
}

interface TerminalEntry {
  id: string;
  kind: 'cmd' | 'stdout' | 'stderr' | 'exit';
  text: string;
  ts: string;
}

interface SessionConversationProps {
  session: GlobalSessionSummary;
  activeTask?: AXTask;
  available: boolean;
  canManage: boolean;
  revision: number;
  activeTab: SessionDetailTab;
  composerOpen?: boolean;
  onComposerOpenChange?: (open: boolean) => void;
  focusChatTick?: number;
  workspaces: AXWorkspace[];
  models: ModelConfig[];
  memories: MemoryItem[];
  envProfiles: EnvProfile[];
  skills: SkillItem[];
  mcpServers: MCPServerItem[];
  onPreviewMemory?: (m: MemoryItem) => void;
  onOpenAgent?: (taskName: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
  onOpenChat?: () => void;
  onRefresh: () => void;
  onRefreshTasks?: () => void;
  onOpenIntegrate?: (taskName: string) => void;
  onTaskAction?: (name: string, action: 'suspend' | 'resume') => void;
  onApprovalsChanged?: () => void;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
}

export function SessionConversation({
  session, activeTask, available, canManage, revision, activeTab,
  composerOpen = false, onComposerOpenChange, focusChatTick = 0,
  workspaces, models, memories, envProfiles, skills, mcpServers,
  onPreviewMemory, onOpenAgent, onAnalyzeTrace, onOpenChat,
  onRefresh, onRefreshTasks, onOpenIntegrate, onTaskAction,
  onApprovalsChanged, onCopy, onNotify, onPreviewArtifact,
}: SessionConversationProps) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const { task_name: task, session_id: sid } = session;
  const [messages, setMessages] = useState<TranscriptMessage[]>([]), [draft, setDraft] = useState('');
  const [effort, setEffort] = useState(session.reasoning_effort || '');
  const [runs, setRuns] = useState<AgentRunRecord[]>([]), [runsLoading, setRunsLoading] = useState(false);
  const [selectedRunID, setSelectedRunID] = useState<string | null>(null);
  const [loading, setLoading] = useState(true), [error, setError] = useState(''), [sendError, setSendError] = useState('');
  const [running, setRunning] = useState(false), [sending, setSending] = useState(false), [status, setStatus] = useState('');
  const [startedAt, setStartedAt] = useState(0), [elapsedSec, setElapsedSec] = useState('');
  const [pendingApprovals, setPendingApprovals] = useState<ToolApproval[]>([]);
  const [compacting, setCompacting] = useState(false);
  const [taskArtifacts, setTaskArtifacts] = useState<ArtifactInfo[]>([]);
  const [artifactsLoading, setArtifactsLoading] = useState(false);
  const [terminalEntries, setTerminalEntries] = useState<TerminalEntry[]>([]);
  const [terminalOpen, setTerminalOpen] = useState(false);
  const [pendingAttachments, setPendingAttachments] = useState<PendingAttachment[]>([]);
  const [draggingOver, setDraggingOver] = useState(false);
  const [liveSyncTick, setLiveSyncTick] = useState(0);
  const [liveTurn, setLiveTurn] = useState<LiveTrajectoryTurn | null>(null);
  const [followRun, setFollowRun] = useState<{
    id: string;
    prompt: string;
    createdAt: string;
    lastSeq: number;
    turn: TranscriptMessage;
  } | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const followAbortRef = useRef<AbortController | null>(null);
  const activeRunIDRef = useRef<string | null>(null);
  const loadSeqRef = useRef(0);
  const userAbortedRef = useRef(false);
  const prevRunningRef = useRef(false);
  const termScrollRef = useRef<HTMLDivElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const pendingAttsRef = useRef<PendingAttachment[]>([]);
  const imeComposingRef = useRef(false), imeEndedAtRef = useRef(0);
  const readOnly = !available;
  const showUnified = activeTab === 'traces' || activeTab === 'chat';
  const showComposer = Boolean(composerOpen || sending || running);

  pendingAttsRef.current = pendingAttachments;

  const revokeAttachmentURLs = useCallback((items: PendingAttachment[]) => {
    for (const item of items) {
      if (item.previewURL) URL.revokeObjectURL(item.previewURL);
    }
  }, []);

  // BUG-30: synchronous state reset & stream abort on session/agent switch
  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    followAbortRef.current?.abort();
    followAbortRef.current = null;
    activeRunIDRef.current = null;
    userAbortedRef.current = false;
    prevRunningRef.current = false;
    setMessages([]);
    setRuns([]);
    setSelectedRunID(null);
    setLiveTurn(null);
    setFollowRun(null);
    setTerminalEntries([]);
    setTerminalOpen(false);
    setPendingApprovals([]);
    setSending(false);
    setRunning(false);
    setStatus('');
    setSendError('');
    setDraggingOver(false);
    revokeAttachmentURLs(pendingAttsRef.current);
    setPendingAttachments([]);
    setEffort(session.reasoning_effort || '');
  }, [task, sid, revokeAttachmentURLs]);

  useEffect(() => {
    if (running && !prevRunningRef.current && onComposerOpenChange) {
      onComposerOpenChange(true);
    }
    prevRunningRef.current = running;
  }, [running, onComposerOpenChange]);

  useEffect(() => { setEffort(session.reasoning_effort || ''); }, [session.reasoning_effort]);
  useEffect(() => () => { abortRef.current?.abort(); followAbortRef.current?.abort(); revokeAttachmentURLs(pendingAttsRef.current); }, [revokeAttachmentURLs]);

  useEffect(() => {
    if (showUnified && showComposer) {
      const id = window.requestAnimationFrame(() => composerRef.current?.focus({ preventScroll: true }));
      return () => window.cancelAnimationFrame(id);
    }
  }, [showUnified, showComposer, focusChatTick]);

  useEffect(() => {
    if (!startedAt || !(sending || running)) { setElapsedSec(''); return; }
    const tick = () => setElapsedSec(String(Math.max(0, Math.floor((Date.now() - startedAt) / 1000))));
    tick(); const id = window.setInterval(tick, 1000); return () => clearInterval(id);
  }, [startedAt, sending, running]);

  useEffect(() => {
    if (!elapsedSec) return;
    setLiveTurn((prev) => (prev && prev.streaming ? { ...prev, elapsedSec } : prev));
  }, [elapsedSec]);

  useEffect(() => {
    if (sending) {
      setFollowRun(null);
      return;
    }
    let alive = true;
    const reqSeq = ++loadSeqRef.current;
    const load = async () => {
      try {
        const [res, artRes] = await Promise.all([
          hubAPI.getMessages(task, sid),
          available ? hubAPI.listArtifacts(task).catch(() => ({ artifacts: [] as ArtifactInfo[] })) : Promise.resolve(null),
        ]);
        if (!alive || reqSeq !== loadSeqRef.current) return;
        if (artRes) setTaskArtifacts(artRes.artifacts || []);
        const active = 'active_run' in res && res.active_run, rows = res.messages || [];
        setMessages(active ? [...rows, { role: 'user', content: active.prompt }, active.turn] : rows);
        setRunning(Boolean(active));
        if (active) {
          activeRunIDRef.current = active.id;
          setStartedAt(Date.parse(active.created_at) || Date.now());
          setFollowRun((prev) => (prev && prev.id === active.id ? prev : {
            id: active.id,
            prompt: active.prompt || '',
            createdAt: active.created_at || new Date().toISOString(),
            lastSeq: typeof active.last_seq === 'number' && active.last_seq > 0 ? active.last_seq : 0,
            turn: active.turn || { role: 'assistant', content: '', steps: [], artifacts: [] },
          }));
          void hubAPI.listApprovals({ status: 'pending', run_id: active.id, limit: 20 })
            .then((ap) => { if (alive && reqSeq === loadSeqRef.current) setPendingApprovals(ap.approvals || []); })
            .catch(() => { /* ignore */ });
        } else {
          activeRunIDRef.current = null;
          setFollowRun(null);
          setPendingApprovals([]);
          setLiveTurn((prev) => (prev && !prev.streaming && !prev.error ? null : prev));
        }
      } catch (err) {
        if (alive && reqSeq === loadSeqRef.current) setError((err as Error).message);
      } finally {
        if (alive && reqSeq === loadSeqRef.current) setLoading(false);
      }
    };
    setError(''); void load();
    return () => { alive = false; };
  }, [task, sid, available, revision, sending]);

  // Subscribe directly to live SSE events for an active run discovered on load/poll (immune to revision ticks).
  useEffect(() => {
    if (sending || !followRun) return;
    let alive = true;
    followAbortRef.current?.abort();
    const fac = new AbortController();
    followAbortRef.current = fac;
    const startedMs = Date.parse(followRun.createdAt) || Date.now();
    let followSteps = [...(followRun.turn?.steps || [])];
    let followContent = followRun.turn?.content || '';
    let followArtifacts = [...(followRun.turn?.artifacts || [])];
    let followRunner = followRun.turn?.runner;
    let followStatus = t('正在执行…', 'Running...');
    let followErr = '';
    const syncFollow = (streaming = true) => {
      if (!alive || fac.signal.aborted) return;
      setLiveTurn({
        runId: followRun.id,
        prompt: followRun.prompt,
        startedAt: followRun.createdAt,
        statusLabel: followStatus,
        elapsedSec: String(Math.max(0, Math.floor((Date.now() - startedMs) / 1000))),
        runner: followRunner,
        steps: followSteps,
        content: followContent,
        artifacts: followArtifacts,
        error: followErr || undefined,
        streaming,
      });
    };
    syncFollow(true);
    void hubAPI.streamRun(followRun.id, followRun.lastSeq, (type, ev) => {
      if (!alive || fac.signal.aborted) return;
      if (ev.runner) followRunner = runnerDisplayName(ev.runner, lang);
      if (type === 'status' && ev.phase !== 'llm_step') {
        followStatus = ev.summary || ev.message || ev.content || followStatus;
        setStatus(followStatus);
        syncFollow(true);
      } else if (type === 'thinking') {
        const chunk = ev.content || '';
        const next = [...followSteps];
        if (next.length && next[next.length - 1].kind === 'thinking' && (!ev.step || next[next.length - 1].step === ev.step)) {
          next[next.length - 1] = { ...next[next.length - 1], content: (next[next.length - 1].content || '') + chunk };
        } else {
          next.push({ kind: 'thinking', step: ev.step, content: chunk });
        }
        followSteps = next;
        followStatus = t('思考中…', 'Thinking...');
        setStatus(followStatus);
        syncFollow(true);
      } else if (type === 'tool_call') {
        const pre = followContent.trim();
        const next = [...followSteps];
        if (pre) next.push({ kind: 'thinking', step: ev.step, content: pre });
        next.push({ kind: 'tool_call', step: ev.step, tool: ev.tool, summary: ev.summary, input: ev.tool_input || '' });
        followSteps = next;
        if (pre) followContent = '';
        followStatus = ev.summary || t('调用 {tool}', 'Calling {tool}', { tool: ev.tool || '' });
        setStatus(followStatus);
        syncFollow(true);
      } else if (type === 'tool_result') {
        if (ev.tool) setPendingApprovals((prev) => prev.filter((x) => x.tool_name !== ev.tool));
        followSteps = [...followSteps, { kind: 'tool_result', step: ev.step, tool: ev.tool, summary: ev.summary, content: ev.content || '', exit_code: ev.exit_code ?? 0, duration_ms: ev.duration_ms }];
        followStatus = ev.summary || t('处理中…', 'Processing...');
        setStatus(followStatus);
        syncFollow(true);
      } else if (type === 'artifact' && ev.artifact) {
        const art = ev.artifact;
        followArtifacts = [...followArtifacts.filter((a) => a.key !== art.key), art];
        setTaskArtifacts((p) => [art, ...p.filter((a) => a.key !== art.key)]);
        syncFollow(true);
      } else if (type === 'delta') {
        followContent += ev.content || '';
        followStatus = t('正在回复…', 'Responding...');
        setStatus(followStatus);
        syncFollow(true);
      } else if (type === 'error') {
        followErr = ev.error || t('执行失败', 'Execution failed');
        syncFollow(false);
      } else if (type === 'done') {
        syncFollow(false);
      }
    }, fac.signal).then(() => {
      if (!alive || fac.signal.aborted) return;
      setFollowRun(null);
      setRunning(false);
      setStatus('');
      syncFollow(false);
      setLiveSyncTick((n) => n + 1);
      onRefresh();
    }).catch(() => {
      if (!alive || fac.signal.aborted) return;
      setFollowRun(null);
    });
    return () => {
      alive = false;
      fac.abort();
      if (followAbortRef.current === fac) followAbortRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [followRun?.id, sending, task, sid]);

  const loadRuns = useCallback(async () => {
    setRunsLoading(true);
    try {
      const res = await hubAPI.listRuns({ task, session_id: sid, root_only: true, limit: 50 });
      setRuns(res.runs || []);
    } catch { /* ignore */ } finally { setRunsLoading(false); }
  }, [task, sid]);

  const loadArtifacts = useCallback(async () => {
    if (!available) return;
    setArtifactsLoading(true);
    try {
      const res = await hubAPI.listArtifacts(task);
      setTaskArtifacts(res.artifacts || []);
    } catch { /* ignore */ } finally { setArtifactsLoading(false); }
  }, [task, available]);

  useEffect(() => {
    void loadRuns();
    if (!sending && !running) return;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      void loadRuns();
    }, 4000);
    return () => { window.clearInterval(timer); };
  }, [loadRuns, revision, sending, running]);

  useEffect(() => {
    if (terminalOpen && termScrollRef.current) {
      termScrollRef.current.scrollTop = termScrollRef.current.scrollHeight;
    }
  }, [terminalEntries.length, terminalOpen]);

  const handleStop = () => {
    userAbortedRef.current = true;
    const rid = activeRunIDRef.current;
    activeRunIDRef.current = null;
    if (rid) void hubAPI.cancelRun(rid).catch(() => undefined);
    abortRef.current?.abort();
    abortRef.current = null;
    followAbortRef.current?.abort();
    followAbortRef.current = null;
    setFollowRun(null);
  };

  const handleClearMessages = async () => {
    if (readOnly || sending || running || !messages.length) return;
    const ok = await confirm({
      title: t('清空会话记录', 'Clear Session History'),
      target: `${task} · ${sid}`,
      description: t('将永久清空当前会话中的 {n} 条消息记录，此操作不可撤销。', 'Permanently clears {n} messages in this session. This cannot be undone.', { n: messages.length }),
      confirmText: t('确认清空', 'Clear Messages'),
    });
    if (!ok) return;
    setMessages([]);
    setTerminalEntries([]);
    setTerminalOpen(false);
    try {
      await hubAPI.clearMessages(task, sid);
      onNotify(t('已清空会话消息', 'Session messages cleared'), 'ok');
      onRefresh();
    } catch (err) {
      onNotify(t('清空失败: {err}', 'Clear failed: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const handleCompact = async () => {
    if (compacting || sending || running) return;
    setCompacting(true);
    try {
      const res = await hubAPI.compactSession(task, sid, 2);
      onNotify(res.message || (res.compacted ? t('上下文已压缩', 'Context compacted') : t('当前会话较短，暂无需压缩', 'Session is short; no compaction needed')), 'ok');
    } catch (err) {
      onNotify(String(err instanceof Error ? err.message : err), 'err');
    } finally {
      setCompacting(false);
    }
  };

  const handleAddFiles = useCallback(async (fileList: FileList | File[]) => {
    const files = Array.from(fileList);
    if (!files.length || readOnly || sending || running || loading) return;
    const slots = MAX_ATTACHMENTS - pendingAttsRef.current.length;
    if (slots <= 0) {
      onNotify(t('单轮最多上传 {n} 个附件', 'Up to {n} attachments per turn', { n: MAX_ATTACHMENTS }), 'err');
      return;
    }
    const accepted = files.slice(0, slots);
    if (files.length > slots) {
      onNotify(t('单轮最多上传 {n} 个附件，已截取前 {k} 个', 'Up to {n} attachments per turn; kept first {k}', { n: MAX_ATTACHMENTS, k: slots }), 'err');
    }
    for (const file of accepted) {
      const info = classifyUploadFile(file);
      if (!info.ok) {
        onNotify(t('仅支持 PNG、JPEG、WebP、GIF 图片与 PDF 文档', 'Only PNG, JPEG, WebP, GIF images and PDF files are supported'), 'err');
        continue;
      }
      if (file.size <= 0) continue;
      if (file.size > info.maxBytes) {
        onNotify(t('{name} 超过 {mb} MiB 上限', '{name} exceeds the {mb} MiB limit', { name: file.name, mb: info.maxBytes >> 20 }), 'err');
        continue;
      }
      const id = `att-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
      const previewURL = info.isImage ? URL.createObjectURL(file) : undefined;
      const entry: PendingAttachment = {
        id,
        filename: file.name || (info.isImage ? 'image.png' : 'document.pdf'),
        size: file.size,
        mimeType: info.mimeType,
        isImage: info.isImage,
        previewURL,
        uploading: true,
      };
      setPendingAttachments((prev) => [...prev, entry]);
      void hubAPI.uploadInputFile(file, task)
        .then((artifact) => {
          setPendingAttachments((prev) => prev.map((it) => (it.id === id ? { ...it, artifact, uploading: false } : it)));
        })
        .catch((err) => {
          const msg = (err as Error).message || t('上传失败', 'Upload failed');
          setPendingAttachments((prev) => prev.map((it) => (it.id === id ? { ...it, uploading: false, error: msg } : it)));
          onNotify(t('附件上传失败: {err}', 'Attachment upload failed: {err}', { err: msg }), 'err');
        });
    }
  }, [readOnly, sending, running, loading, task, onNotify, t]);

  const handleRemoveAttachment = useCallback((id: string) => {
    setPendingAttachments((prev) => {
      const target = prev.find((it) => it.id === id);
      if (target?.previewURL) URL.revokeObjectURL(target.previewURL);
      return prev.filter((it) => it.id !== id);
    });
  }, []);

  const handleComposerPaste = useCallback((e: ClipboardEvent<HTMLTextAreaElement>) => {
    const pastedFiles = Array.from(e.clipboardData?.files ?? []);
    if (!pastedFiles.length) return;
    const supported = pastedFiles.filter((f) => classifyUploadFile(f).ok);
    if (!supported.length) return;
    e.preventDefault();
    void handleAddFiles(supported);
  }, [handleAddFiles]);

  const handleComposerDragOver = useCallback((e: DragEvent<HTMLDivElement>) => {
    if (readOnly || sending || running || loading) return;
    if (!Array.from(e.dataTransfer.types).includes('Files')) return;
    e.preventDefault();
    setDraggingOver(true);
  }, [readOnly, sending, running, loading]);

  const handleComposerDrop = useCallback((e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDraggingOver(false);
    if (e.dataTransfer.files?.length) {
      void handleAddFiles(e.dataTransfer.files);
    }
  }, [handleAddFiles]);

  const readyAttachments = pendingAttachments.filter((a) => a.artifact && !a.uploading && !a.error);
  const hasUploadingAttachments = pendingAttachments.some((a) => a.uploading);

  const send = async () => {
    const text = draft.trim();
    const sentItems = pendingAttachments.filter((a) => a.artifact && !a.uploading && !a.error);
    if ((!text && !sentItems.length) || hasUploadingAttachments || readOnly || running || abortRef.current || loading) return;
    const ac = new AbortController();
    abortRef.current = ac;
    userAbortedRef.current = false;
    const prevPending = pendingAttachments;
    const attachmentsPayload: AttachmentInput[] = sentItems.map((a) => ({
      artifact_key: a.artifact!.key,
      mime_type: a.artifact!.content_type || a.mimeType,
      filename: a.filename,
    }));
    const sentArtifacts: ArtifactInfo[] = sentItems.map((a) => a.artifact!);
    const nowISO = new Date().toISOString();
    const initialStatus = t('正在执行…', 'Running...');
    onComposerOpenChange?.(true);
    setStartedAt(Date.now()); setSending(true); setDraft(''); setPendingAttachments([]); setStatus(initialStatus); setSendError('');
    const history: TranscriptMessage[] = [...messages, { role: 'user', content: text, artifacts: sentArtifacts.length ? sentArtifacts : undefined }];
    let turn: TranscriptMessage = { role: 'assistant', content: '', steps: [], artifacts: [] }, failure = '';
    let liveRunID = '';
    let liveStatus = initialStatus;
    const syncLive = (streaming = true) => {
      setLiveTurn({
        runId: liveRunID || undefined,
        prompt: text,
        startedAt: nowISO,
        statusLabel: liveStatus,
        elapsedSec: String(Math.max(0, Math.floor((Date.now() - Date.parse(nowISO)) / 1000))),
        runner: turn.runner,
        steps: turn.steps ?? [],
        content: turn.content,
        artifacts: turn.artifacts ?? [],
        error: failure || undefined,
        streaming,
      });
    };
    setMessages([...history, turn]);
    syncLive(true);
    const stepPrefix = (step?: number, label?: string) => (step && label ? t('第 {s} 步 · {l}', 'Step {s} · {l}', { s: step, l: label }) : label || '');
    try {
      await hubAPI.streamChat(task, text, (type, ev) => {
        if (ev.runner) {
          const nextRunner = runnerDisplayName(ev.runner, lang);
          if (turn.runner !== nextRunner) {
            turn = { ...turn, runner: nextRunner };
            setMessages([...history, turn]);
            syncLive(true);
          }
        }
        if (type === 'error') {
          failure = ev.error || t('执行失败', 'Execution failed');
          syncLive(true);
        }
        if (type === 'status') {
          if (ev.phase === 'subagent_start') {
            const childRunID = typeof ev.meta?.child_run_id === 'string' ? ev.meta.child_run_id.trim() : '';
            const workerTask = typeof ev.meta?.worker_task === 'string' ? ev.meta.worker_task.trim() : '';
            const targetName = typeof ev.meta?.target_agent_name === 'string' ? ev.meta.target_agent_name.trim() : '';
            const targetID = typeof ev.meta?.target_agent_id === 'string' ? ev.meta.target_agent_id.trim() : '';
            const tpl = typeof ev.meta?.template === 'string' ? ev.meta.template.trim() : '';
            if (childRunID) {
              const steps = [...(turn.steps ?? [])];
              let matchIdx = -1;
              for (let i = steps.length - 1; i >= 0; i--) {
                const st = steps[i];
                if (st.kind !== 'tool_call' || st.tool !== 'hub_call_agent' || st.child_run_id) continue;
                const rawIn = st.input || '';
                if ((workerTask && rawIn.includes(workerTask)) || (targetID && rawIn.includes(targetID)) || (targetName && rawIn.includes(targetName)) || (tpl && rawIn.includes(tpl))) {
                  matchIdx = i;
                  break;
                }
                if (matchIdx < 0) matchIdx = i;
              }
              if (matchIdx >= 0) {
                steps[matchIdx] = { ...steps[matchIdx], child_run_id: childRunID };
                turn = { ...turn, steps };
                setMessages([...history, turn]);
              }
            }
          }
          if (ev.phase !== 'llm_step') {
            liveStatus = stepPrefix(ev.step, ev.summary || ev.message || ev.content || t('正在准备…', 'Preparing...'));
            setStatus(liveStatus);
            syncLive(true);
          }
        }
        if (type === 'run_started') {
          const rid = ev.run_id || ev.req_id;
          if (rid) {
            activeRunIDRef.current = rid;
            liveRunID = rid;
          }
          liveStatus = t('正在执行…', 'Running...');
          setStatus(liveStatus);
          syncLive(true);
        }
        if (type === 'thinking') {
          const chunk = ev.content || '';
          const steps = [...(turn.steps ?? [])];
          if (steps.length && steps[steps.length - 1].kind === 'thinking' && (!ev.step || steps[steps.length - 1].step === ev.step)) {
            steps[steps.length - 1] = { ...steps[steps.length - 1], content: (steps[steps.length - 1].content || '') + chunk };
          } else {
            steps.push({ kind: 'thinking', step: ev.step, content: chunk });
          }
          turn = { ...turn, steps };
          liveStatus = stepPrefix(ev.step, t('思考中…', 'Thinking...'));
          setStatus(liveStatus);
          setMessages([...history, turn]);
          syncLive(true);
        }
        if (type === 'tool_call') {
          const steps = [...(turn.steps ?? [])];
          const pre = turn.content.trim();
          if (pre) {
            steps.push({ kind: 'thinking', step: ev.step, summary: t('步骤说明 · {n} 字', 'Step note · {n} chars', { n: pre.length }), content: pre });
          }
          steps.push({ kind: 'tool_call' as const, step: ev.step, tool: ev.tool, summary: ev.summary, input: ev.tool_input || '' });
          turn = { ...turn, content: pre ? '' : turn.content, steps };
          liveStatus = stepPrefix(ev.step, ev.summary || t('调用 {tool}', 'Calling {tool}', { tool: ev.tool || '' }));
          setStatus(liveStatus);
          setMessages([...history, turn]);
          syncLive(true);
          if (ev.tool === 'run_shell') {
            let cmdText = ev.tool_input || '';
            try { const parsed = JSON.parse(cmdText) as { command?: string }; if (parsed.command) cmdText = parsed.command; } catch { /* raw */ }
            setTerminalEntries((prev) => [...prev.slice(-300), { id: `cmd-${Date.now()}-${Math.random()}`, kind: 'cmd', text: `$ ${cmdText}`, ts: new Date().toISOString() }]);
          }
        }
        if (type === 'tool_output' && ev.content) {
          const streamKind = ev.meta?.stream === 'stderr' ? 'stderr' : 'stdout';
          setTerminalEntries((prev) => [...prev.slice(-300), { id: `out-${Date.now()}-${Math.random()}`, kind: streamKind, text: ev.content!, ts: new Date().toISOString() }]);
        }
        if (type === 'tool_result') {
          if (ev.tool) setPendingApprovals((prev) => prev.filter((x) => x.tool_name !== ev.tool));
          const steps = [...(turn.steps ?? []), { kind: 'tool_result' as const, step: ev.step, tool: ev.tool, summary: ev.summary, content: ev.content || '', exit_code: ev.exit_code ?? 0, duration_ms: ev.duration_ms }];
          turn = { ...turn, steps };
          liveStatus = stepPrefix(ev.step, ev.summary || t('处理中…', 'Processing...'));
          setStatus(liveStatus);
          setMessages([...history, turn]);
          syncLive(true);
          setLiveSyncTick((n) => n + 1);
          if (ev.tool === 'run_shell') {
            setTerminalEntries((prev) => [...prev.slice(-300), { id: `exit-${Date.now()}-${Math.random()}`, kind: 'exit', text: `[exit ${ev.exit_code ?? 0}]`, ts: new Date().toISOString() }]);
          }
        }
        if (type === 'artifact' && ev.artifact) {
          const prev = turn.artifacts ?? [];
          const nextArt = ev.artifact;
          const idx = prev.findIndex((a) => (nextArt.key && a.key === nextArt.key) || (!nextArt.key && nextArt.download_path && a.download_path === nextArt.download_path));
          const artifacts = idx >= 0 ? prev.map((a, i) => (i === idx ? nextArt : a)) : [...prev, nextArt];
          turn = { ...turn, artifacts };
          setMessages([...history, turn]);
          syncLive(true);
          setTaskArtifacts((p) => [nextArt, ...p.filter((a) => a.key !== nextArt.key)]);
          setLiveSyncTick((n) => n + 1);
        }
        if (type === 'approval_req' && ev.approval_id) {
          liveStatus = ev.summary || t('等待人工审批：{tool}', 'Awaiting approval: {tool}', { tool: ev.tool || 'tool' });
          setStatus(liveStatus);
          syncLive(true);
          const item: ToolApproval = {
            id: ev.approval_id,
            run_id: ev.run_id || ev.req_id || activeRunIDRef.current || '',
            atespace: '',
            task_name: ev.task || task,
            tool_name: ev.tool || 'tool',
            tool_input: ev.tool_input || '',
            status: 'pending',
            created_at: new Date().toISOString(),
            expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
          };
          setPendingApprovals((prev) => (prev.some((x) => x.id === item.id) ? prev : [...prev, item]));
          onApprovalsChanged?.();
        }
        if (type === 'delta') {
          liveStatus = stepPrefix(ev.step, t('正在回复…', 'Responding...'));
          setStatus(liveStatus);
          turn = { ...turn, content: turn.content + (ev.content || '') };
          setMessages([...history, turn]);
          syncLive(true);
        }
      }, ac.signal, sid, (effort || attachmentsPayload.length) ? { ...(effort ? { reasoning_effort: effort } : {}), ...(attachmentsPayload.length ? { attachments: attachmentsPayload } : {}) } : undefined);
    } catch (err) { if (!ac.signal.aborted) failure = (err as Error).message; }
    finally {
      if (abortRef.current === ac) {
        abortRef.current = null;
        activeRunIDRef.current = null;
        setSending(false);
        setStatus('');
        setPendingApprovals([]);
        if (failure) {
          setDraft(text);
          setPendingAttachments(prevPending);
          setSendError(failure);
          syncLive(false);
        } else {
          revokeAttachmentURLs(prevPending);
          if (ac.signal.aborted && userAbortedRef.current && !turn.content && !(turn.steps?.length)) {
            setLiveTurn(null);
          } else {
            syncLive(false);
          }
        }
        if (!ac.signal.aborted || !userAbortedRef.current) {
          void loadRuns();
          setLiveSyncTick((n) => n + 1);
          onRefresh();
          onRefreshTasks?.();
        }
      }
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      {showUnified && (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
            <SessionTracesTab
              session={session}
              runs={runs}
              loading={runsLoading}
              selectedRunID={selectedRunID}
              onSelectRun={setSelectedRunID}
              onRefresh={() => void loadRuns()}
              onOpenChat={onOpenChat}
              onOpenAgent={onOpenAgent}
              onAnalyzeTrace={onAnalyzeTrace}
              onCopy={onCopy}
              onPreviewArtifact={onPreviewArtifact}
              readOnly={readOnly}
              composerOpen={showComposer}
              externalLive={sending || running}
              liveSyncTick={liveSyncTick}
              liveTurn={liveTurn}
            />
          </div>

          {showComposer && (
            <div className="shrink-0">
              {terminalEntries.length > 0 && terminalOpen && (
                <div className="border-t border-zinc-200 bg-[#0C0E14] px-5 py-2.5 sm:px-7 dark:border-zinc-800">
                  <div className="mx-auto w-full max-w-[960px]">
                    <div className="mb-1.5 flex items-center justify-between text-[11px] text-zinc-400">
                      <span className="inline-flex items-center gap-1.5 font-medium text-zinc-200">
                        <Terminal className="h-3.5 w-3.5 text-indigo-400" />
                        {t('命令输出流', 'Command Output Stream')}
                      </span>
                      <div className="flex items-center gap-3">
                        <button type="button" onClick={() => setTerminalEntries([])} className="hover:text-zinc-100">{t('清空', 'Clear')}</button>
                        <button type="button" onClick={() => setTerminalOpen(false)} className="hover:text-zinc-100">{t('收起', 'Hide')}</button>
                      </div>
                    </div>
                    <div ref={termScrollRef} className="max-h-40 overflow-auto font-mono text-[11.5px] leading-relaxed text-zinc-100">
                      {terminalEntries.map((item) => (
                        <div key={item.id} className={`whitespace-pre-wrap break-all ${item.kind === 'cmd' ? 'mt-1.5 font-semibold text-indigo-300' : item.kind === 'stderr' ? 'text-amber-300' : item.kind === 'exit' ? 'mb-1 text-[11px] text-zinc-400' : 'text-zinc-100'}`}>
                          {item.text}
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              )}

              {pendingApprovals.length > 0 && (
                <div className="border-t border-amber-200/70 bg-amber-50/40 px-5 py-2.5 sm:px-7 dark:border-amber-500/25 dark:bg-amber-950/20">
                  <div className="mx-auto w-full max-w-[960px]">
                    <InlineApprovalBar
                      approvals={pendingApprovals}
                      canDecide={canManage}
                      onDecided={(updated) => {
                        setPendingApprovals((prev) => prev.filter((x) => x.id !== updated.id));
                        onApprovalsChanged?.();
                      }}
                      onNotify={onNotify}
                    />
                  </div>
                </div>
              )}

              {(error || sendError) && (
                <p role="alert" className="border-t border-red-200/70 bg-red-50/70 px-6 py-2 text-xs text-red-600 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-400">
                  {error || sendError}
                </p>
              )}

              {readOnly ? (
                <div className="flex items-center justify-between gap-3 border-t border-zinc-200 bg-white px-6 py-3 text-xs text-zinc-500 dark:border-zinc-800 dark:bg-[#12151E] dark:text-zinc-400">
                  <span>{t('实例当前不可用，无法发送新消息', 'Instance unavailable, cannot send messages')}</span>
                  {onComposerOpenChange && (
                    <button
                      type="button"
                      onClick={() => onComposerOpenChange(false)}
                      className="text-xs font-medium text-zinc-600 hover:text-zinc-900 dark:text-zinc-400 dark:hover:text-zinc-100"
                    >
                      {t('收起', 'Close')}
                    </button>
                  )}
                </div>
              ) : (
                <div className="border-t border-zinc-200/90 bg-white px-5 py-3 sm:px-7 dark:border-zinc-800/90 dark:bg-[#12151E]">
                  <div className="mx-auto w-full max-w-[960px]">
                    <input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      accept={ACCEPT_ATTACHMENTS}
                      className="hidden"
                      onChange={(e) => {
                        if (e.target.files?.length) void handleAddFiles(e.target.files);
                        e.target.value = '';
                      }}
                    />
                    <div
                      onDragOver={handleComposerDragOver}
                      onDragLeave={() => setDraggingOver(false)}
                      onDrop={handleComposerDrop}
                      className={`rounded-xl border bg-white transition focus-within:border-indigo-500/70 focus-within:ring-2 focus-within:ring-indigo-500/15 dark:bg-[#161923] dark:focus-within:border-indigo-400/70 ${draggingOver ? 'border-indigo-500 ring-2 ring-indigo-500/20' : 'border-zinc-200/95 dark:border-zinc-800'}`}
                    >
                      {pendingAttachments.length > 0 && (
                        <div className="flex flex-wrap items-center gap-2 border-b border-zinc-100 px-3 pt-2.5 pb-2 dark:border-zinc-800">
                          {pendingAttachments.map((att) => (
                            <div
                              key={att.id}
                              className={`group relative flex items-center gap-2 rounded-lg border px-2 py-1.5 text-xs ${att.error ? 'border-red-300 bg-red-50/70 text-red-700 dark:border-red-500/40 dark:bg-red-950/30 dark:text-red-300' : 'border-zinc-200 bg-[#F7F8FB] text-zinc-700 dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-200'}`}
                            >
                              {att.isImage && att.previewURL ? (
                                <img src={att.previewURL} alt={att.filename} className="h-9 w-9 shrink-0 rounded-md object-cover" />
                              ) : (
                                <span className="grid h-9 w-9 shrink-0 place-items-center rounded-md bg-red-50 text-red-600 dark:bg-red-500/15 dark:text-red-400">
                                  <FileText className="h-4 w-4" />
                                </span>
                              )}
                              <div className="min-w-0 max-w-[160px]">
                                <div className="truncate font-medium">{att.filename}</div>
                                <div className="flex items-center gap-1 text-[11px] text-zinc-500 dark:text-zinc-400">
                                  {att.uploading ? (
                                    <>
                                      <Loader2 className="h-3 w-3 animate-spin text-indigo-500" />
                                      <span>{t('上传中…', 'Uploading...')}</span>
                                    </>
                                  ) : att.error ? (
                                    <span className="truncate text-red-600 dark:text-red-400">{t('上传失败', 'Failed')}</span>
                                  ) : (
                                    <span>{formatBytes(att.size)}</span>
                                  )}
                                </div>
                              </div>
                              <button
                                type="button"
                                onClick={() => handleRemoveAttachment(att.id)}
                                aria-label={t('移除附件', 'Remove attachment')}
                                className="grid h-5 w-5 shrink-0 place-items-center rounded-full text-zinc-500 transition hover:bg-zinc-200 hover:text-zinc-800 dark:text-zinc-400 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
                              >
                                <X className="h-3 w-3" />
                              </button>
                            </div>
                          ))}
                        </div>
                      )}
                      <textarea
                        ref={composerRef}
                        rows={2}
                        aria-label={t('会话消息', 'Session message')}
                        value={draft}
                        disabled={sending || running || loading}
                        placeholder={sending || running ? `${status || t('当前会话执行中…', 'Session is running...')}${elapsedSec ? ` · ${elapsedSec}s` : ''}` : t('输入消息，支持粘贴或拖拽图片与 PDF，Enter 发送', 'Type a message, paste or drop images/PDFs, Enter to send')}
                        className="block w-full resize-none bg-transparent px-3.5 pt-2.5 pb-1 text-[13.5px] leading-relaxed text-zinc-900 placeholder:text-zinc-500 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60 dark:text-zinc-100 dark:placeholder:text-zinc-400"
                        onChange={(e) => { setSendError(''); setDraft(e.target.value); }}
                        onPaste={handleComposerPaste}
                        onCompositionStart={() => { imeComposingRef.current = true; }}
                        onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
                        onKeyDown={(e) => {
                          const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                          if (e.key === 'Enter' && !e.shiftKey && !isIME) { e.preventDefault(); void send(); }
                        }}
                      />
                      <div className="flex flex-wrap items-center justify-between gap-2 px-2.5 pt-1 pb-2">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <button
                            type="button"
                            disabled={sending || running || loading || pendingAttachments.length >= MAX_ATTACHMENTS}
                            onClick={() => fileInputRef.current?.click()}
                            title={t('上传图片或 PDF', 'Upload image or PDF')}
                            aria-label={t('上传图片或 PDF', 'Upload image or PDF')}
                            className="inline-flex h-7 items-center gap-1.5 rounded-md border border-zinc-200/90 bg-[#F7F8FB] px-2.5 text-[11.5px] font-medium text-zinc-700 transition hover:border-indigo-300 hover:bg-white hover:text-indigo-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-300 dark:hover:border-indigo-500/40 dark:hover:text-indigo-300"
                          >
                            <Paperclip className="h-3.5 w-3.5" />
                            <span>{pendingAttachments.length > 0 ? t('附件 · {n}', 'Files · {n}', { n: pendingAttachments.length }) : t('附件', 'Attach')}</span>
                          </button>
                          <Select
                            variant="pill"
                            placement="top"
                            searchable={false}
                            menuMinWidth={196}
                            ariaLabel={t('思考强度', 'Reasoning Effort')}
                            value={effort}
                            disabled={sending || running}
                            onChange={setEffort}
                            leading={<Brain className={`h-3.5 w-3.5 shrink-0 ${effort ? 'text-indigo-600 dark:text-indigo-400' : 'text-zinc-500 dark:text-zinc-400'}`} />}
                            renderTriggerLabel={(opt) => (
                              <span className="inline-flex items-center gap-1">
                                <span className={effort ? 'text-indigo-600/85 dark:text-indigo-300/85' : 'text-zinc-500 dark:text-zinc-400'}>{t('思考', 'Reasoning')}</span>
                                <span className="font-medium">{opt?.label ?? t('跟随配置', 'Inherit')}</span>
                              </span>
                            )}
                            triggerClassName={effort
                              ? 'h-7 rounded-md border-indigo-200 bg-indigo-50/80 text-indigo-700 hover:border-indigo-300 hover:bg-indigo-50 dark:border-indigo-500/35 dark:bg-indigo-500/15 dark:text-indigo-300'
                              : 'h-7 rounded-md border-zinc-200/90 bg-[#F7F8FB] text-zinc-700 hover:border-indigo-300 hover:bg-white hover:text-indigo-700 dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-200 dark:hover:border-zinc-600'}
                            options={[
                              { value: '', label: t('跟随配置', 'Inherit'), description: t('使用模型或实例默认设置', 'Use model or agent default') },
                              { value: 'none', label: t('关闭', 'None'), description: t('直接回答，速度最快', 'Direct answer, fastest') },
                              { value: 'minimal', label: t('极低', 'Minimal') },
                              { value: 'low', label: t('低', 'Low') },
                              { value: 'medium', label: t('中', 'Medium') },
                              { value: 'high', label: t('高', 'High') },
                              { value: 'xhigh', label: t('极高', 'XHigh') },
                            ]}
                          />
                          {terminalEntries.length > 0 && (
                            <button
                              type="button"
                              onClick={() => setTerminalOpen((v) => !v)}
                              className="inline-flex h-7 items-center gap-1.5 rounded-md border border-zinc-200/90 bg-[#F7F8FB] px-2.5 text-[11.5px] font-medium text-zinc-700 transition hover:border-indigo-300 hover:bg-white hover:text-indigo-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-300"
                            >
                              <Terminal className="h-3 w-3" />
                              <span>{t('命令输出 · {n}', 'Command Output · {n}', { n: terminalEntries.length })}</span>
                              {terminalOpen ? <ChevronDown className="h-3 w-3" /> : <ChevronUp className="h-3 w-3" />}
                            </button>
                          )}
                          {activeTask?.execution_mode === 'harness' && messages.length >= 4 && (
                            <button
                              type="button"
                              disabled={sending || running || compacting}
                              title={t('压缩较早对话为结构化摘要，保留近期上下文', 'Compact earlier turns into a structured summary')}
                              onClick={() => void handleCompact()}
                              className="inline-flex h-7 items-center gap-1 rounded-md border border-zinc-200/90 bg-[#F7F8FB] px-2 text-[11.5px] font-medium text-zinc-600 transition hover:border-zinc-300 hover:bg-white hover:text-zinc-900 disabled:opacity-50 dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-300"
                            >
                              <Minimize2 className="h-3 w-3" />
                              <span>{compacting ? t('压缩中…', 'Compacting...') : t('压缩', 'Compact')}</span>
                            </button>
                          )}
                          {messages.length > 0 && (
                            <button
                              type="button"
                              disabled={sending || running}
                              aria-label={t('清空当前会话记录', 'Clear current session')}
                              title={t('清空当前会话记录', 'Clear current session')}
                              onClick={() => void handleClearMessages()}
                              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-zinc-500 transition hover:bg-red-50 hover:text-red-600 disabled:opacity-40 dark:text-zinc-400 dark:hover:bg-red-500/15 dark:hover:text-red-400"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          )}
                        </div>
                        <div className="flex items-center gap-1.5">
                          {onComposerOpenChange && !(sending || running) && (
                            <Btn variant="ghost" size="xs" onClick={() => onComposerOpenChange(false)}>
                              <ChevronDown className="h-3.5 w-3.5" /> {t('收起', 'Hide')}
                            </Btn>
                          )}
                          {sending || running ? (
                            <Btn variant="danger" size="xs" onClick={handleStop}>
                              <Square className="h-3 w-3 fill-current" /> {t('停止', 'Stop')}
                            </Btn>
                          ) : (
                            <Btn variant="accent" size="xs" disabled={(!draft.trim() && !readyAttachments.length) || hasUploadingAttachments || loading} onClick={() => void send()}>
                              <Send className="h-3.5 w-3.5" /> {t('发送', 'Send')}
                            </Btn>
                          )}
                        </div>
                      </div>
                    </div>
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {activeTab === 'agent' && (
        <SessionAgentTab
          session={session}
          activeTask={activeTask}
          available={available}
          readOnly={readOnly}
          models={models}
          skills={skills}
          mcpServers={mcpServers}
          onOpenAgent={onOpenAgent}
          onOpenIntegrate={onOpenIntegrate}
          onTaskAction={onTaskAction}
          onCopy={onCopy}
        />
      )}

      {activeTab === 'artifacts' && (
        <SessionArtifactsTab
          artifacts={taskArtifacts}
          loading={artifactsLoading}
          available={available}
          onRefresh={() => void loadArtifacts()}
          onPreviewArtifact={onPreviewArtifact}
        />
      )}

      {activeTab === 'resources' && (
        <SessionResourcesTab
          session={session}
          activeTask={activeTask}
          workspaces={workspaces}
          memories={memories}
          envProfiles={envProfiles}
          skills={skills}
          mcpServers={mcpServers}
          onPreviewMemory={onPreviewMemory}
        />
      )}
    </div>
  );
}
