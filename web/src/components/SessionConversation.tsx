import { useCallback, useEffect, useRef, useState, type ClipboardEvent, type DragEvent } from 'react';
import {
  ArrowDown, Bot, Brain, ChevronDown, ChevronUp, Code2, Cpu, FileText, GitBranch, Loader2,
  MessageSquare, Minimize2, Package, PanelRightClose, PanelRightOpen, Paperclip, Pause, Play, Send, Square, Terminal, Trash2, X,
} from 'lucide-react';
import { InlineApprovalBar } from './ApprovalBanner';
import { useConfirm } from './ConfirmDialog';
import { MessageBubble } from './MessageBubble';
import { SessionAgentTab } from './SessionAgentTab';
import { SessionArtifactsTab } from './SessionArtifactsTab';
import { SessionResourcesTab } from './SessionResourcesTab';
import { SessionTracesTab } from './SessionTracesTab';
import { formatCost, formatDuration, formatTokens } from './TraceDrawer';
import { Badge, Btn, Select, Tabs } from './ui';
import { hubAPI, isSystemWorkspace } from '../lib/api';
import { formatBytes, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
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
  onTabChange: (tab: SessionDetailTab) => void;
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
  session, activeTask, available, canManage, revision, activeTab, onTabChange, focusChatTick = 0,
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
  const [inspectorOpen, setInspectorOpen] = useState(true);
  const [showJumpBottom, setShowJumpBottom] = useState(false);
  const [pendingAttachments, setPendingAttachments] = useState<PendingAttachment[]>([]);
  const [draggingOver, setDraggingOver] = useState(false);

  const abortRef = useRef<AbortController | null>(null);
  const activeRunIDRef = useRef<string | null>(null);
  const loadSeqRef = useRef(0);
  const userAbortedRef = useRef(false);
  const chatScrollRef = useRef<HTMLDivElement>(null);
  const chatContentRef = useRef<HTMLDivElement>(null);
  const stickBottomRef = useRef(true);
  const termScrollRef = useRef<HTMLDivElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const pendingAttsRef = useRef<PendingAttachment[]>([]);
  const imeComposingRef = useRef(false), imeEndedAtRef = useRef(0);
  const readOnly = !available;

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
    activeRunIDRef.current = null;
    userAbortedRef.current = false;
    setMessages([]);
    setRuns([]);
    setSelectedRunID(null);
    setTerminalEntries([]);
    setTerminalOpen(false);
    setPendingApprovals([]);
    setSending(false);
    setRunning(false);
    setStatus('');
    setSendError('');
    setShowJumpBottom(false);
    setDraggingOver(false);
    revokeAttachmentURLs(pendingAttsRef.current);
    setPendingAttachments([]);
    stickBottomRef.current = true;
    setEffort(session.reasoning_effort || '');
  }, [task, sid, revokeAttachmentURLs]);

  useEffect(() => { setEffort(session.reasoning_effort || ''); }, [session.reasoning_effort]);
  useEffect(() => () => { abortRef.current?.abort(); revokeAttachmentURLs(pendingAttsRef.current); }, [revokeAttachmentURLs]);

  useEffect(() => {
    if (activeTab === 'chat') {
      const id = window.requestAnimationFrame(() => composerRef.current?.focus({ preventScroll: true }));
      return () => window.cancelAnimationFrame(id);
    }
  }, [activeTab, focusChatTick]);

  useEffect(() => {
    if (!startedAt || !(sending || running)) { setElapsedSec(''); return; }
    const tick = () => setElapsedSec(String(Math.max(0, Math.floor((Date.now() - startedAt) / 1000))));
    tick(); const id = window.setInterval(tick, 1000); return () => clearInterval(id);
  }, [startedAt, sending, running]);

  useEffect(() => {
    if (sending) return;
    let alive = true, timer: number | undefined;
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
          setStartedAt(Date.parse(active.created_at));
          void hubAPI.listApprovals({ status: 'pending', run_id: active.id, limit: 20 })
            .then((ap) => { if (alive && reqSeq === loadSeqRef.current) setPendingApprovals(ap.approvals || []); })
            .catch(() => { /* ignore */ });
          timer = window.setTimeout(load, 2500);
        } else {
          activeRunIDRef.current = null;
          setPendingApprovals([]);
        }
      } catch (err) {
        if (alive && reqSeq === loadSeqRef.current) setError((err as Error).message);
      } finally {
        if (alive && reqSeq === loadSeqRef.current) setLoading(false);
      }
    };
    setError(''); void load();
    return () => { alive = false; clearTimeout(timer); };
  }, [task, sid, available, revision, sending]);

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

  const scrollChatToBottom = useCallback((force = false) => {
    const el = chatScrollRef.current;
    if (!el) return;
    if (force) {
      stickBottomRef.current = true;
      setShowJumpBottom(false);
    }
    if (force || stickBottomRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, []);

  const handleChatScroll = useCallback(() => {
    const el = chatScrollRef.current;
    if (!el) return;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    const nearBottom = distance < 72;
    stickBottomRef.current = nearBottom;
    const canScroll = el.scrollHeight - el.clientHeight > 120;
    setShowJumpBottom(!nearBottom && canScroll);
  }, []);

  useEffect(() => {
    if (activeTab !== 'chat') return;
    stickBottomRef.current = true;
    setShowJumpBottom(false);
    const id = window.requestAnimationFrame(() => scrollChatToBottom(true));
    return () => window.cancelAnimationFrame(id);
  }, [activeTab, task, sid, scrollChatToBottom]);

  useEffect(() => {
    if (activeTab !== 'chat') return;
    scrollChatToBottom(false);
  }, [activeTab, messages.length, sending, messages.at(-1)?.content, messages.at(-1)?.steps?.length, scrollChatToBottom]);

  useEffect(() => {
    if (activeTab !== 'chat') return;
    const contentEl = chatContentRef.current;
    if (!contentEl || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      if (stickBottomRef.current) {
        scrollChatToBottom(false);
      } else {
        handleChatScroll();
      }
    });
    observer.observe(contentEl);
    return () => observer.disconnect();
  }, [activeTab, scrollChatToBottom, handleChatScroll]);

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
    setStartedAt(Date.now()); setSending(true); setDraft(''); setPendingAttachments([]); setStatus(t('正在执行…', 'Running...')); setSendError('');
    stickBottomRef.current = true;
    setShowJumpBottom(false);
    const history: TranscriptMessage[] = [...messages, { role: 'user', content: text, artifacts: sentArtifacts.length ? sentArtifacts : undefined }];
    let turn: TranscriptMessage = { role: 'assistant', content: '', steps: [], artifacts: [] }, failure = '';
    setMessages([...history, turn]);
    const stepPrefix = (step?: number, label?: string) => (step && label ? t('第 {s} 步 · {l}', 'Step {s} · {l}', { s: step, l: label }) : label || '');
    try {
      await hubAPI.streamChat(task, text, (type, ev) => {
        if (ev.runner) {
          const nextRunner = runnerDisplayName(ev.runner, lang);
          if (turn.runner !== nextRunner) {
            turn = { ...turn, runner: nextRunner };
            setMessages([...history, turn]);
          }
        }
        if (type === 'error') failure = ev.error || t('执行失败', 'Execution failed');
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
            setStatus(stepPrefix(ev.step, ev.summary || ev.message || ev.content || t('正在准备…', 'Preparing...')));
          }
          onRefresh();
        }
        if (type === 'run_started') {
          const rid = ev.run_id || ev.req_id;
          if (rid) activeRunIDRef.current = rid;
          setStatus(t('正在执行…', 'Running...'));
          void loadRuns();
          onRefresh();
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
          setStatus(stepPrefix(ev.step, t('思考中…', 'Thinking...')));
          setMessages([...history, turn]);
        }
        if (type === 'tool_call') {
          const steps = [...(turn.steps ?? [])];
          const pre = turn.content.trim();
          if (pre) {
            steps.push({ kind: 'thinking', step: ev.step, summary: t('步骤说明 · {n} 字', 'Step note · {n} chars', { n: pre.length }), content: pre });
          }
          steps.push({ kind: 'tool_call' as const, step: ev.step, tool: ev.tool, summary: ev.summary, input: ev.tool_input || '' });
          turn = { ...turn, content: pre ? '' : turn.content, steps };
          setStatus(stepPrefix(ev.step, ev.summary || t('调用 {tool}', 'Calling {tool}', { tool: ev.tool || '' })));
          setMessages([...history, turn]);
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
          setStatus(stepPrefix(ev.step, ev.summary || t('处理中…', 'Processing...')));
          setMessages([...history, turn]);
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
          setTaskArtifacts((p) => [nextArt, ...p.filter((a) => a.key !== nextArt.key)]);
        }
        if (type === 'approval_req' && ev.approval_id) {
          setStatus(ev.summary || t('等待人工审批：{tool}', 'Awaiting approval: {tool}', { tool: ev.tool || 'tool' }));
          const nowISO = new Date().toISOString();
          const item: ToolApproval = {
            id: ev.approval_id,
            run_id: ev.run_id || ev.req_id || activeRunIDRef.current || '',
            atespace: '',
            task_name: ev.task || task,
            tool_name: ev.tool || 'tool',
            tool_input: ev.tool_input || '',
            status: 'pending',
            created_at: nowISO,
            expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
          };
          setPendingApprovals((prev) => (prev.some((x) => x.id === item.id) ? prev : [...prev, item]));
          onApprovalsChanged?.();
        }
        if (type === 'delta') { setStatus(stepPrefix(ev.step, t('正在回复…', 'Responding...'))); turn = { ...turn, content: turn.content + (ev.content || '') }; setMessages([...history, turn]); }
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
        } else {
          revokeAttachmentURLs(prevPending);
        }
        if (!ac.signal.aborted || !userAbortedRef.current) {
          onRefresh();
          onRefreshTasks?.();
        }
      }
    }
  };

  const isHarness = activeTask?.execution_mode === 'harness';
  const canResume = Boolean(activeTask && !isHarness && !activeTask.bridge?.online);
  const canSuspend = Boolean(
    activeTask
    && (!String(activeTask.status?.state ?? '').includes('SUSPENDED') || activeTask.bridge?.online)
    && (!isHarness || String(activeTask.sandbox_state ?? activeTask.status?.sandbox_state ?? '').toLowerCase() === 'running'),
  );

  const inspectRunTrace = useCallback((runID: string) => {
    setSelectedRunID(runID);
    onTabChange('traces');
  }, [onTabChange]);

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-200/80 bg-white px-7 py-2 text-[11.5px] text-slate-500 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-400">
        <div className="flex flex-wrap items-center gap-3 tabular-nums">
          <Tabs
            value={activeTab}
            onChange={onTabChange}
            items={[
              { id: 'traces', label: t('链路与事件', 'Traces & Events'), icon: GitBranch, badge: runs.length || session.run_count || undefined },
              { id: 'chat', label: t('对话', 'Chat'), icon: MessageSquare, badge: session.message_count || undefined },
              { id: 'agent', label: t('智能体', 'Agent'), icon: Bot },
              { id: 'artifacts', label: t('产物', 'Artifacts'), icon: Package, badge: taskArtifacts.length || undefined },
              { id: 'resources', label: t('资源与环境', 'Resources & Env'), icon: Cpu },
            ]}
          />
          <span className="hidden xl:inline">{t('{n} 次调用', '{n} runs', { n: session.run_count })}</span>
          <span className="hidden xl:inline">{formatTokens(session.total_tokens)} tokens</span>
          <span className="hidden xl:inline">{formatCost(session.estimated_cost, session.cost_currency)}</span>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {!readOnly && onOpenIntegrate && (
            <Btn variant="soft" size="xs" onClick={() => onOpenIntegrate(task)}><Code2 className="h-3.5 w-3.5" /> API</Btn>
          )}
          {!readOnly && activeTask?.execution_mode === 'harness' && (
            <Btn
              size="xs"
              disabled={sending || running || compacting || messages.length < 4}
              title={t('压缩较早对话为结构化摘要，保留近期上下文', 'Compact earlier turns into a structured summary')}
              onClick={() => void handleCompact()}
            >
              <Minimize2 className="h-3 w-3 text-blue-600 dark:text-blue-400" /> {compacting ? t('压缩中…', 'Compacting...') : t('压缩上下文', 'Compact')}
            </Btn>
          )}
          {!readOnly && canResume && onTaskAction && (
            <Btn size="xs" onClick={() => onTaskAction(task, 'resume')}><Play className="h-3 w-3 text-emerald-600" /> {t('唤醒', 'Resume')}</Btn>
          )}
          {!readOnly && canSuspend && onTaskAction && (
            <Btn size="xs" onClick={() => onTaskAction(task, 'suspend')}>
              <Pause className="h-3 w-3 text-amber-600" /> {isHarness ? t('释放环境', 'Release Env') : t('休眠', 'Suspend')}
            </Btn>
          )}
          {!readOnly && activeTab === 'chat' && (
            <Btn variant="ghost" size="icon" disabled={sending || running || !messages.length} aria-label={t('清空当前会话记录', 'Clear current session')} title={t('清空当前会话记录', 'Clear current session')} onClick={() => void handleClearMessages()}>
              <Trash2 className="h-3.5 w-3.5" />
            </Btn>
          )}
          {activeTab === 'chat' && (
            <Btn
              variant="ghost"
              size="icon"
              className="hidden xl:inline-flex"
              aria-pressed={inspectorOpen}
              aria-label={inspectorOpen ? t('收起上下文面板', 'Hide context panel') : t('展开上下文面板', 'Show context panel')}
              title={inspectorOpen ? t('收起上下文面板', 'Hide context panel') : t('展开上下文面板', 'Show context panel')}
              onClick={() => setInspectorOpen((v) => !v)}
            >
              {inspectorOpen ? <PanelRightClose className="h-3.5 w-3.5" /> : <PanelRightOpen className="h-3.5 w-3.5" />}
            </Btn>
          )}
        </div>
      </div>

      {activeTab === 'traces' && (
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
          readOnly={readOnly}
        />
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

      {activeTab === 'chat' && (
        <div className="flex min-h-0 flex-1 overflow-hidden">
          <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
            <div
              ref={chatScrollRef}
              onScroll={handleChatScroll}
              className="min-h-0 flex-1 overflow-y-auto bg-white px-7 py-5 dark:bg-zinc-950/50"
            >
              <div ref={chatContentRef} className="space-y-4">
                {loading ? (
                  <div className="flex items-center justify-center gap-2 py-14 text-xs text-slate-400">
                    <Loader2 className="h-4 w-4 animate-spin" />
                    <span>{t('正在加载消息…', 'Loading messages...')}</span>
                  </div>
                ) : !messages.length && (
                  <p className="my-12 text-center text-xs text-slate-500">{readOnly ? t('暂无消息', 'No messages') : t('发送第一条消息开始会话', 'Send your first message to start the session')}</p>
                )}
                {messages.map((m, i) => (
                  <div key={i} className="mx-auto w-full max-w-[1040px]">
                    <MessageBubble message={m} isStreamingLast={(sending || running) && i === messages.length - 1} elapsedSec={elapsedSec} progressLabel={status || t('执行中', 'Running')} onCopy={onCopy} onPreviewArtifact={onPreviewArtifact} onInspectTrace={inspectRunTrace} />
                    {m.role === 'assistant' && (
                      <div className="mt-1 ml-7 flex flex-wrap items-center gap-2.5 text-[11px] text-slate-500">
                        <span>{m.model}</span>
                        {!!m.duration_ms && <span>{t('调用耗时 {dur}', 'Duration {dur}', { dur: formatDuration(m.duration_ms) })}</span>}
                        {!!m.first_token_ms && <span>{t('首响 {dur}', 'TTFT {dur}', { dur: formatDuration(m.first_token_ms) })}</span>}
                        {!!(m.input_tokens || m.output_tokens) && <span>{formatTokens((m.input_tokens || 0) + (m.output_tokens || 0))} tokens</span>}
                        {!!m.estimated_cost && <span>{formatCost(m.estimated_cost, m.cost_currency)}</span>}
                        {m.run_id && (
                          <button type="button" className="inline-flex items-center gap-1 text-blue-600 hover:underline dark:text-blue-400" onClick={() => inspectRunTrace(m.run_id!)}>
                            <GitBranch className="h-3 w-3" /> {t('查看链路', 'View Trace')}
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            </div>
            {showJumpBottom && (
              <button
                type="button"
                onClick={() => scrollChatToBottom(true)}
                className="absolute bottom-3 left-1/2 z-10 inline-flex -translate-x-1/2 items-center gap-1.5 rounded-full border border-slate-200/90 bg-white/95 px-3 py-1.5 text-xs font-medium text-slate-700 shadow-md backdrop-blur transition hover:border-blue-300 hover:text-blue-600 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 dark:border-zinc-700 dark:bg-zinc-900/95 dark:text-zinc-200 dark:hover:border-blue-500/50 dark:hover:text-blue-400"
              >
                <ArrowDown className="h-3.5 w-3.5" />
                <span>{t('回到底部', 'Scroll to bottom')}</span>
              </button>
            )}
          </div>

          {terminalEntries.length > 0 && terminalOpen && (
            <div className="shrink-0 border-t border-slate-200 bg-slate-950 px-7 py-2.5 dark:border-zinc-800">
              <div className="mx-auto w-full max-w-[1040px]">
                <div className="mb-1.5 flex items-center justify-between text-[11px] text-slate-400">
                  <span className="inline-flex items-center gap-1.5 font-medium text-slate-200">
                    <Terminal className="h-3.5 w-3.5 text-blue-400" />
                    {t('命令输出流', 'Command Output Stream')}
                  </span>
                  <div className="flex items-center gap-3">
                    <button type="button" onClick={() => setTerminalEntries([])} className="hover:text-slate-200">{t('清空', 'Clear')}</button>
                    <button type="button" onClick={() => setTerminalOpen(false)} className="hover:text-slate-200">{t('收起', 'Hide')}</button>
                  </div>
                </div>
                <div ref={termScrollRef} className="max-h-44 overflow-auto font-mono text-[11.5px] leading-relaxed text-slate-100">
                  {terminalEntries.map((item) => (
                    <div key={item.id} className={`whitespace-pre-wrap break-all ${item.kind === 'cmd' ? 'mt-1.5 font-semibold text-blue-300' : item.kind === 'stderr' ? 'text-amber-300' : item.kind === 'exit' ? 'mb-1 text-[10.5px] text-slate-400' : 'text-slate-100'}`}>
                      {item.text}
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}

          {pendingApprovals.length > 0 && (
            <div className="shrink-0 border-t border-amber-200/70 bg-amber-50/40 px-7 py-2.5 dark:border-amber-500/25 dark:bg-amber-950/20">
              <div className="mx-auto w-full max-w-[1040px]">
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
          {(error || sendError) && <p role="alert" className="shrink-0 border-t border-red-200/70 bg-red-50/70 px-6 py-2 text-xs text-red-600 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-400">{error || sendError}</p>}
          {readOnly ? (
            <p className="shrink-0 border-t border-slate-200 bg-white px-6 py-3 text-center text-xs text-slate-500 dark:border-zinc-800 dark:bg-zinc-950">{t('实例当前不可用，仅供查阅', 'Instance unavailable, read-only')}</p>
          ) : (
            <div className="shrink-0 border-t border-slate-200 bg-white px-7 py-3 dark:border-zinc-800 dark:bg-zinc-950">
              <div className="mx-auto w-full max-w-[1040px]">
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
                  className={`rounded-2xl border bg-white shadow-xs transition focus-within:border-blue-500 focus-within:ring-2 focus-within:ring-blue-500/15 dark:bg-zinc-900 dark:focus-within:border-blue-500 ${draggingOver ? 'border-blue-500 ring-2 ring-blue-500/20' : 'border-slate-200/90 dark:border-zinc-700/90'}`}
                >
                  {pendingAttachments.length > 0 && (
                    <div className="flex flex-wrap items-center gap-2 border-b border-slate-100 px-3 pt-2.5 pb-2 dark:border-zinc-800">
                      {pendingAttachments.map((att) => (
                        <div
                          key={att.id}
                          className={`group relative flex items-center gap-2 rounded-xl border px-2 py-1.5 text-xs ${att.error ? 'border-red-300 bg-red-50/70 text-red-700 dark:border-red-500/40 dark:bg-red-950/30 dark:text-red-300' : 'border-slate-200 bg-slate-50/90 text-slate-700 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-200'}`}
                        >
                          {att.isImage && att.previewURL ? (
                            <img src={att.previewURL} alt={att.filename} className="h-9 w-9 shrink-0 rounded-lg object-cover" />
                          ) : (
                            <span className="grid h-9 w-9 shrink-0 place-items-center rounded-lg bg-red-50 text-red-600 dark:bg-red-500/15 dark:text-red-400">
                              <FileText className="h-4 w-4" />
                            </span>
                          )}
                          <div className="min-w-0 max-w-[160px]">
                            <div className="truncate font-medium">{att.filename}</div>
                            <div className="flex items-center gap-1 text-[10.5px] text-slate-400 dark:text-zinc-400">
                              {att.uploading ? (
                                <>
                                  <Loader2 className="h-3 w-3 animate-spin text-blue-500" />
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
                            className="grid h-5 w-5 shrink-0 place-items-center rounded-full text-slate-400 transition hover:bg-slate-200 hover:text-slate-700 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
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
                    placeholder={sending || running ? t('当前会话执行中…', 'Session is running...') : t('输入消息，支持粘贴或拖拽图片与 PDF，Enter 发送', 'Type a message, paste or drop images/PDFs, Enter to send')}
                    className="block w-full resize-none bg-transparent px-3.5 pt-3 pb-1.5 text-sm leading-relaxed text-slate-900 placeholder:text-slate-400 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60 dark:text-zinc-100 dark:placeholder:text-zinc-500"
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
                        className="inline-flex items-center gap-1.5 rounded-full border border-slate-200/90 bg-slate-50/90 px-2.5 py-1 text-[11.5px] font-medium text-slate-600 shadow-2xs transition hover:border-blue-300 hover:bg-white hover:text-blue-600 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 disabled:cursor-not-allowed disabled:opacity-50 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-300 dark:hover:border-zinc-600"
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
                        leading={<Brain className={`h-3.5 w-3.5 shrink-0 ${effort ? 'text-blue-600 dark:text-blue-400' : 'text-slate-400 dark:text-zinc-400'}`} />}
                        renderTriggerLabel={(opt) => (
                          <span className="inline-flex items-center gap-1">
                            <span className={effort ? 'text-blue-600/80 dark:text-blue-300/80' : 'text-slate-400 dark:text-zinc-400'}>{t('思考', 'Reasoning')}</span>
                            <span className="font-medium">{opt?.label ?? t('跟随配置', 'Inherit')}</span>
                          </span>
                        )}
                        triggerClassName={effort
                          ? 'border-blue-200 bg-blue-50/80 text-blue-700 hover:border-blue-300 hover:bg-blue-50 dark:border-blue-500/35 dark:bg-blue-500/15 dark:text-blue-300'
                          : 'border-slate-200/90 bg-slate-50/90 text-slate-700 hover:border-blue-300 hover:bg-white hover:text-blue-700 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-200 dark:hover:border-zinc-600'}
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
                          className="inline-flex items-center gap-1.5 rounded-full border border-slate-200/90 bg-slate-50/90 px-2.5 py-1 text-[11.5px] font-medium text-slate-600 shadow-2xs transition hover:border-blue-300 hover:bg-white hover:text-blue-600 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-300"
                        >
                          <Terminal className="h-3 w-3" />
                          <span>{t('命令输出 · {n}', 'Command Output · {n}', { n: terminalEntries.length })}</span>
                          {terminalOpen ? <ChevronDown className="h-3 w-3" /> : <ChevronUp className="h-3 w-3" />}
                        </button>
                      )}
                    </div>
                    <div className="flex items-center gap-1.5">
                      {sending || running ? (
                        <Btn variant="danger" size="xs" className="rounded-md px-3 py-1.5 text-xs" onClick={handleStop}>
                          <Square className="h-3 w-3 fill-current" /> {t('停止', 'Stop')}
                        </Btn>
                      ) : (
                        <Btn variant="primary" size="xs" className="rounded-md px-3 py-1.5 text-xs" disabled={(!draft.trim() && !readyAttachments.length) || hasUploadingAttachments || loading} onClick={() => void send()}>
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

          {inspectorOpen && (
          <aside aria-label={t('会话上下文面板', 'Session Context')} className="sidebar-scroll hidden w-[320px] shrink-0 flex-col gap-4 overflow-y-auto border-l border-slate-200/85 bg-[#f7f8fa] p-4 xl:flex 2xl:w-[360px] dark:border-zinc-800 dark:bg-zinc-950">
            <section className="space-y-2">
              <h2 className="text-[11px] font-semibold tracking-wide text-slate-600 dark:text-zinc-400">
                {t('实时指标', 'Live Telemetry')}
              </h2>
              <div className="grid grid-cols-2 gap-2 font-mono">
                <div className="rounded-lg border border-slate-200/90 bg-white px-2.5 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
                  <div className="text-[11px] text-slate-500 dark:text-zinc-400">{t('调用', 'Runs')}</div>
                  <div className="mt-0.5 text-xs font-semibold text-slate-900 dark:text-zinc-100">{runs.length || session.run_count}</div>
                </div>
                <div className="rounded-lg border border-slate-200/90 bg-white px-2.5 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
                  <div className="text-[11px] text-slate-500 dark:text-zinc-400">{t('消息', 'Messages')}</div>
                  <div className="mt-0.5 text-xs font-semibold text-slate-900 dark:text-zinc-100">{messages.length || session.message_count}</div>
                </div>
                <div className="rounded-lg border border-slate-200/90 bg-white px-2.5 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
                  <div className="text-[11px] text-slate-500 dark:text-zinc-400">Token</div>
                  <div className="mt-0.5 text-xs font-semibold text-slate-900 dark:text-zinc-100">{formatTokens(session.total_tokens)}</div>
                </div>
                <div className="rounded-lg border border-slate-200/90 bg-white px-2.5 py-2 dark:border-zinc-800 dark:bg-zinc-900/60">
                  <div className="text-[11px] text-slate-500 dark:text-zinc-400">{t('费用', 'Cost')}</div>
                  <div className="mt-0.5 text-xs font-semibold text-amber-700 dark:text-amber-300">{formatCost(session.estimated_cost, session.cost_currency)}</div>
                </div>
              </div>
              {(session.avg_duration_ms > 0 || session.avg_first_token_ms > 0) && (
                <div className="flex items-center justify-between rounded-lg border border-slate-200/90 bg-white px-2.5 py-1.5 font-mono text-[11px] text-slate-600 dark:border-zinc-800 dark:bg-zinc-900/40 dark:text-zinc-400">
                  <span>{t('均耗时', 'Avg')} {formatDuration(session.avg_duration_ms)}</span>
                  {session.avg_first_token_ms > 0 && <span>TTFT {formatDuration(session.avg_first_token_ms)}</span>}
                </div>
              )}
            </section>

            <section className="space-y-2 border-t border-slate-200 pt-3.5 dark:border-zinc-800">
              <div className="flex items-center justify-between">
                <h2 className="text-[11px] font-semibold tracking-wide text-slate-600 dark:text-zinc-400">
                  {t('实例与上下文', 'Agent & Context')}
                </h2>
                {available && onOpenAgent && (
                  <button type="button" onClick={() => onOpenAgent(task)} className="text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400">
                    {t('详情', 'Details')}
                  </button>
                )}
              </div>
              <dl className="space-y-1.5 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <dt className="shrink-0 text-slate-500 dark:text-zinc-400">Agent</dt>
                  <dd className="flex min-w-0 items-center gap-1.5">
                    <span className="truncate font-mono font-medium text-slate-800 dark:text-zinc-100" title={task}>{task}</span>
                    {activeTask && (() => {
                      const st = getTaskStatusInfo(activeTask, lang);
                      return <Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>;
                    })()}
                  </dd>
                </div>
                {activeTask && (
                  <>
                    <div className="flex items-center justify-between gap-2">
                      <dt className="shrink-0 text-slate-500 dark:text-zinc-400">{t('模型', 'Model')}</dt>
                      <dd className="truncate font-mono text-slate-700 dark:text-zinc-200" title={getTaskEnv(activeTask, 'AI_MODEL')}>
                        {getTaskEnv(activeTask, 'AI_MODEL') || '—'}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <dt className="shrink-0 text-slate-500 dark:text-zinc-400">{t('运行时', 'Runtime')}</dt>
                      <dd className="truncate text-slate-700 dark:text-zinc-200">{runnerDisplayName(getTaskRunner(activeTask), lang)}</dd>
                    </div>
                    {!isSystemWorkspace(activeTask.spec?.workspace?.name) && activeTask.spec?.workspace?.name && (
                      <div className="flex items-center justify-between gap-2">
                        <dt className="shrink-0 text-slate-500 dark:text-zinc-400">{t('工作环境', 'Environment')}</dt>
                        <dd className="truncate font-mono text-slate-700 dark:text-zinc-200" title={activeTask.spec.workspace.name}>{activeTask.spec.workspace.name}</dd>
                      </div>
                    )}
                  </>
                )}
              </dl>
              {(session.memory_ids?.length ?? 0) > 0 && (
                <div className="flex flex-wrap gap-1 pt-1">
                  {session.memory_ids?.map((mid) => {
                    const mem = memories.find((item) => item.id === mid);
                    return (
                      <button key={mid} type="button" onClick={() => { if (mem && onPreviewMemory) onPreviewMemory(mem); }}>
                        <Badge tone="violet"><Brain className="h-2.5 w-2.5" /> {mem?.name || mid}</Badge>
                      </button>
                    );
                  })}
                </div>
              )}
            </section>

            <section className="space-y-2 border-t border-slate-200 pt-3.5 dark:border-zinc-800">
              <div className="flex items-center justify-between">
                <h2 className="text-[11px] font-semibold tracking-wide text-slate-600 dark:text-zinc-400">
                  {t('最近调用链路', 'Recent Traces')}
                </h2>
                {runs.length > 0 && (
                  <button type="button" onClick={() => onTabChange('traces')} className="text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400">
                    {t('全部 · {n}', 'All · {n}', { n: runs.length })}
                  </button>
                )}
              </div>
              {!runs.length ? (
                <p className="text-[11px] text-slate-500 dark:text-zinc-400">{t('暂无调用记录', 'No runs yet')}</p>
              ) : (
                <div className="space-y-1.5">
                  {runs.slice(0, 5).map((r) => (
                    <button
                      key={r.id}
                      type="button"
                      onClick={() => inspectRunTrace(r.id)}
                      className="flex w-full flex-col gap-1 rounded-lg border border-slate-200/90 bg-white px-2.5 py-2 text-left transition hover:border-blue-300 hover:bg-blue-50/40 dark:border-zinc-800 dark:bg-zinc-900/50 dark:hover:border-blue-500/40"
                    >
                      <div className="flex items-center justify-between gap-2 text-[11px]">
                        <span className="flex min-w-0 items-center gap-1.5 font-medium text-slate-800 dark:text-zinc-100">
                          <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${r.status === 'failed' ? 'bg-red-500' : r.status === 'running' ? 'animate-pulse bg-blue-500' : 'bg-emerald-500'}`} />
                          <span className="truncate">{r.prompt || r.id}</span>
                        </span>
                        <span className="shrink-0 font-mono text-slate-500 dark:text-zinc-400">{formatDuration(r.duration_ms)}</span>
                      </div>
                    </button>
                  ))}
                </div>
              )}
            </section>

            {taskArtifacts.length > 0 && (
              <section className="space-y-2 border-t border-slate-200 pt-3.5 dark:border-zinc-800">
                <div className="flex items-center justify-between">
                  <h2 className="text-[11px] font-semibold tracking-wide text-slate-600 dark:text-zinc-400">
                    {t('关联产物', 'Artifacts')}
                  </h2>
                  <button type="button" onClick={() => onTabChange('artifacts')} className="text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400">
                    {t('全部 · {n}', 'All · {n}', { n: taskArtifacts.length })}
                  </button>
                </div>
                <div className="space-y-1">
                  {taskArtifacts.slice(0, 4).map((art) => (
                    <button
                      key={art.key}
                      type="button"
                      onClick={() => onPreviewArtifact({ key: art.key, filename: art.filename, downloadPath: art.download_path })}
                      className="flex w-full items-center justify-between gap-2 rounded-lg border border-slate-200/90 bg-white px-2.5 py-1.5 text-left text-xs transition hover:border-blue-300 hover:bg-slate-50 dark:border-zinc-800 dark:bg-zinc-900/50 dark:hover:border-blue-500/40 dark:hover:bg-zinc-900"
                    >
                      <span className="flex min-w-0 items-center gap-1.5 text-slate-700 dark:text-zinc-200">
                        <Package className="h-3.5 w-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />
                        <span className="truncate font-mono text-[11px]">{art.filename}</span>
                      </span>
                      <span className="shrink-0 font-mono text-[11px] text-slate-500 dark:text-zinc-400">{formatBytes(art.size)}</span>
                    </button>
                  ))}
                </div>
              </section>
            )}
          </aside>
          )}
        </div>
      )}
    </div>
  );
}
