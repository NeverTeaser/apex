import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ArrowDown, Code2, GitBranch, MessageSquare, MessageSquarePlus, PanelRight, Pause, Play, RefreshCw, RotateCcw, Search, Send, Square, Trash2, X } from 'lucide-react';
import { InlineApprovalBar } from '../components/ApprovalBanner';
import { InstancePicker } from '../components/InstancePicker';
import { MessageBubble } from '../components/MessageBubble';
import { SessionTraceList } from '../components/SessionTiming';
import { TraceDrawer, formatCost, formatDuration, formatTokens } from '../components/TraceDrawer';
import { Badge, Btn, CLS, Tabs } from '../components/ui';
import { artifactDownloadURL, hubAPI, isSystemWorkspace } from '../lib/api';
import { formatBytes, formatTime, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, ArtifactInfo, BridgeSSEEvent, AgentRunRecord, TaskSessionSummary, ToolApproval, TranscriptMessage } from '../types/api';

export function DebugPage({
  tasks, selectedTask, initialSession, canManage = true, onSelectTask, onSessionChange, onRefreshTasks, onOpenIntegrate, onPreviewArtifact,
  onTaskAction, onRecreateTask, onDeleteTask, onCopy, onNotify,
}: {
  tasks: AXTask[]; selectedTask: string | null; initialSession?: string; canManage?: boolean;
  onSelectTask: (name: string) => void; onSessionChange?: (sid: string) => void;
  onRefreshTasks: () => void; onOpenIntegrate: (taskName: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onTaskAction: (name: string, action: 'suspend' | 'resume') => void;
  onRecreateTask: (task: AXTask) => void; onDeleteTask: (name: string) => void;
  onCopy: (text: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [sessions, setSessions] = useState<TaskSessionSummary[]>([{ session_id: 'default', message_count: 0 }]);
  const [activeSession, setActiveSession] = useState(() => initialSession || 'default');
  const initialSessionRef = useRef(initialSession || '');
  const onSessionChangeRef = useRef(onSessionChange);
  onSessionChangeRef.current = onSessionChange;
  const [messages, setMessages] = useState<TranscriptMessage[]>([]);
  const [taskArtifacts, setTaskArtifacts] = useState<ArtifactInfo[]>([]);
  const [sessionRuns, setSessionRuns] = useState<AgentRunRecord[]>([]);
  const [centerTab, setCenterTab] = useState<'chat' | 'traces'>('chat');
  const [traceRunID, setTraceRunID] = useState<string | null>(null);
  const [input, setInput] = useState('');
  const [streaming, setStreaming] = useState(false);
  const [progress, setProgress] = useState<{ label: string; startedAt: number } | null>(null);
  const [elapsedSec, setElapsedSec] = useState('0.0');
  const [showInspector, setShowInspector] = useState(true);
  const [showScrollBottom, setShowScrollBottom] = useState(false);
  const [sessionSearch, setSessionSearch] = useState('');
  const [pendingApprovals, setPendingApprovals] = useState<ToolApproval[]>([]);

  const scrollRef = useRef<HTMLDivElement>(null);
  const autoFollowRef = useRef(true), lastScrollTopRef = useRef(0), programmaticScrollRef = useRef(false), scrollRafRef = useRef<number | null>(null);
  const abortRef = useRef<AbortController | null>(null), loadSeqRef = useRef(0), streamStartedAtRef = useRef(0);
  const activeRunIDRef = useRef<string | null>(null), userAbortedRef = useRef(false);
  const imeComposingRef = useRef(false), imeEndedAtRef = useRef(0);
  const activeTask = tasks.find((item) => item.metadata.name === selectedTask);

  const scrollToBottom = useCallback((smooth = false) => {
    if (scrollRafRef.current !== null) cancelAnimationFrame(scrollRafRef.current);
    scrollRafRef.current = requestAnimationFrame(() => {
      scrollRafRef.current = null;
      const el = scrollRef.current;
      if (!el) return;
      programmaticScrollRef.current = true;
      if (smooth) el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' }); else el.scrollTop = el.scrollHeight;
      lastScrollTopRef.current = el.scrollTop;
      requestAnimationFrame(() => { programmaticScrollRef.current = false; });
    });
  }, []);

  const pauseFollow = () => { autoFollowRef.current = false; setShowScrollBottom(true); };
  const handleScroll = useCallback(() => {
    const el = scrollRef.current;
    if (!el || programmaticScrollRef.current) return;
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (el.scrollTop < lastScrollTopRef.current - 2 && dist > 36) pauseFollow();
    else if (dist <= 36) { autoFollowRef.current = true; setShowScrollBottom(false); }
    else if (!autoFollowRef.current) setShowScrollBottom(true);
    lastScrollTopRef.current = el.scrollTop;
  }, []);

  useEffect(() => () => { abortRef.current?.abort(); if (scrollRafRef.current !== null) cancelAnimationFrame(scrollRafRef.current); }, []);
  useEffect(() => { if (!selectedTask && tasks.length > 0) onSelectTask(tasks[0].metadata.name); }, [selectedTask, tasks, onSelectTask]);
  useEffect(() => {
    if (!streaming) return;
    const id = setInterval(() => { if (streamStartedAtRef.current > 0) setElapsedSec(((Date.now() - streamStartedAtRef.current) / 1000).toFixed(1)); }, 500);
    return () => clearInterval(id);
  }, [streaming]);
  useEffect(() => { if (autoFollowRef.current) scrollToBottom(false); }, [messages, progress?.label, scrollToBottom]);

  const consumeStream = async (
    startedAt: number, initialLabel: string, taskName: string, sid: string,
    exec: (onEvent: (evType: string, ev: BridgeSSEEvent) => void, signal: AbortSignal) => Promise<void>, isAttach = false,
  ) => {
    streamStartedAtRef.current = startedAt; autoFollowRef.current = true;
    setShowScrollBottom(false); setElapsedSec(((Date.now() - startedAt) / 1000).toFixed(1));
    setStreaming(true); setProgress({ label: initialLabel, startedAt });
    const ac = new AbortController(); abortRef.current = ac;
    let thinkChars = 0, pendingDelta = '', pendingThink = '', pendingLabel = '', pendingRunner = '', rafId: number | null = null;

    const mutateAssistant = (fn: (m: TranscriptMessage) => void) => setMessages((prev) => {
      if (!prev.length) return prev;
      const next = [...prev], last = { ...next[next.length - 1], steps: [...(next[next.length - 1].steps ?? [])], artifacts: [...(next[next.length - 1].artifacts ?? [])] };
      fn(last); next[next.length - 1] = last; return next;
    });
    const flush = () => {
      if (rafId !== null) { cancelAnimationFrame(rafId); rafId = null; }
      const d = pendingDelta, th = pendingThink, lbl = pendingLabel, rnr = pendingRunner;
      pendingDelta = pendingThink = pendingLabel = pendingRunner = '';
      if (lbl) setProgress({ label: lbl, startedAt });
      if (d || th || rnr) mutateAssistant((m) => {
        if (rnr) m.runner = rnr;
        if (th) {
          const steps = m.steps!;
          if (steps.length && steps[steps.length - 1].kind === 'thinking') steps[steps.length - 1] = { ...steps[steps.length - 1], content: (steps[steps.length - 1].content || '') + th };
          else steps.push({ kind: 'thinking', content: th });
        }
        if (d) m.content += d;
      });
    };
    const schedule = () => { if (rafId === null) rafId = requestAnimationFrame(flush); };

    try {
      await exec((evType, ev) => {
        if (ev.runner) pendingRunner = runnerDisplayName(ev.runner, lang);
        if (evType === 'run_started') { const rid = ev.run_id || ev.req_id; if (rid) activeRunIDRef.current = rid; }
        else if (evType === 'status') { pendingLabel = ev.message || ev.content || t('唤醒中', 'Waking up'); schedule(); }
        else if (evType === 'thinking') { const c = ev.content || ''; thinkChars += c.length; pendingThink += c; pendingLabel = t('思考中 ({chars} 字)', 'Thinking ({chars} chars)', { chars: thinkChars }); schedule(); }
        else if (evType === 'delta') { pendingDelta += ev.content || ''; pendingLabel = t('输出中', 'Generating'); schedule(); }
        else if (evType === 'tool_call') { flush(); setProgress({ label: t('执行 {tool}', 'Running {tool}', { tool: ev.tool || 'tool' }), startedAt }); mutateAssistant((m) => m.steps!.push({ kind: 'tool_call', tool: ev.tool, input: ev.tool_input || '' })); }
        else if (evType === 'approval_req' && ev.approval_id) {
          flush();
          setProgress({ label: t('等待人工审批：{tool}', 'Awaiting approval: {tool}', { tool: ev.tool || 'tool' }), startedAt });
          const nowISO = new Date().toISOString();
          const item: ToolApproval = {
            id: ev.approval_id,
            run_id: ev.run_id || ev.req_id || activeRunIDRef.current || '',
            atespace: '',
            task_name: ev.task || taskName,
            tool_name: ev.tool || 'tool',
            tool_input: ev.tool_input || '',
            status: 'pending',
            created_at: nowISO,
            expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
          };
          setPendingApprovals((prev) => (prev.some((x) => x.id === item.id) ? prev : [...prev, item]));
          onRefreshTasks();
        }
        else if (evType === 'tool_result') {
          flush();
          setProgress({ label: t('处理中', 'Processing'), startedAt });
          if (ev.tool) setPendingApprovals((prev) => prev.filter((x) => x.tool_name !== ev.tool));
          mutateAssistant((m) => m.steps!.push({ kind: 'tool_result', tool: ev.tool, content: ev.content || '', exit_code: ev.exit_code ?? 0 }));
        }
        else if (evType === 'artifact' && ev.artifact) { flush(); if (!isAttach) setProgress({ label: t('已保存产物', 'Artifact saved'), startedAt }); mutateAssistant((m) => m.artifacts!.push(ev.artifact!)); setTaskArtifacts((p) => [ev.artifact!, ...p.filter((a) => a.key !== ev.artifact!.key)]); }
        else if (evType === 'error') { flush(); mutateAssistant((m) => { m.content += t('\n\n**执行出错**：{err}', '\n\n**Execution Error**: {err}', { err: ev.error || t('未知错误', 'Unknown error') }); }); }
        else if (evType === 'done') flush();
      }, ac.signal);
      flush();
    } catch (err) {
      flush();
      const stillCurrent = abortRef.current === ac;
      if (!isAttach && stillCurrent) {
        if ((err as Error).name === 'AbortError') onNotify(t('已停止接收', 'Stream stopped'), 'ok');
        else { mutateAssistant((m) => { m.content += t('\n\n**请求异常**：{err}', '\n\n**Request Error**: {err}', { err: (err as Error).message }); }); onNotify(t('调试请求失败: {err}', 'Debug request failed: {err}', { err: (err as Error).message }), 'err'); }
      }
    } finally {
      flush();
      if (abortRef.current === ac) {
        abortRef.current = null; activeRunIDRef.current = null; setStreaming(false); setProgress(null); setPendingApprovals([]);
        if (!isAttach || !userAbortedRef.current) { onRefreshTasks(); void loadTaskState(taskName, sid); }
      }
    }
  };

  const loadTaskState = async (name: string, sid: string) => {
    const reqSeq = ++loadSeqRef.current;
    try {
      const [sessRes, msgRes, artRes, runRes] = await Promise.all([
        hubAPI.listTaskSessions(name).catch(() => ({ sessions: [{ session_id: 'default', message_count: 0 }] })),
        hubAPI.getMessages(name, sid).catch(() => ({ messages: [] as TranscriptMessage[], active_run: undefined })),
        hubAPI.listArtifacts(name).catch(() => ({ artifacts: [] })),
        hubAPI.listRuns({ task: name, session_id: sid, limit: 50 }).catch(() => ({ runs: [] as AgentRunRecord[], total: 0 })),
      ]);
      if (reqSeq !== loadSeqRef.current) return;
      setSessionRuns(runRes.runs || []);
      const fetched = sessRes.sessions?.length ? sessRes.sessions : [{ session_id: 'default', message_count: 0 }];
      setSessions((prev) => {
        const byID = new Map<string, TaskSessionSummary>(fetched.map((s) => [s.session_id, s]));
        prev.forEach((s) => { if (!byID.has(s.session_id)) byID.set(s.session_id, s); });
        if (!byID.has(sid)) byID.set(sid, { session_id: sid, message_count: 0 });
        return [...byID.values()];
      });
      const baseMsgs = msgRes.messages || [];
      setTaskArtifacts(artRes.artifacts || []);
      const ar = msgRes.active_run;
      if (ar && !abortRef.current && !userAbortedRef.current) {
        const startedAt = ar.created_at ? new Date(ar.created_at).getTime() : Date.now();
        setMessages([...baseMsgs, { role: 'user', content: ar.prompt, timestamp: ar.created_at }, { role: 'assistant', runner: ar.turn?.runner ? runnerDisplayName(ar.turn.runner, lang) : 'Agent', content: ar.turn?.content || '', steps: ar.turn?.steps || [], artifacts: ar.turn?.artifacts || [], timestamp: ar.turn?.timestamp || ar.created_at }]);
        activeRunIDRef.current = ar.id;
        void hubAPI.listApprovals({ status: 'pending', run_id: ar.id, limit: 20 })
          .then((r) => { if (reqSeq === loadSeqRef.current) setPendingApprovals(r.approvals || []); })
          .catch(() => { /* ignore */ });
        void consumeStream(startedAt, t('已恢复连接，同步执行流中...', 'Reconnected, syncing stream...'), name, sid, (cb, sig) => hubAPI.streamRun(ar.id, ar.last_seq || 0, cb, sig), true);
      } else { setMessages(baseMsgs); setPendingApprovals([]); }
    } catch { /* ignore */ }
  };

  // BUG-30: synchronous state reset & stream abort on agent switch
  useEffect(() => {
    const prevAC = abortRef.current; abortRef.current = null; prevAC?.abort();
    activeRunIDRef.current = null; userAbortedRef.current = false; setStreaming(false); setProgress(null);
    setSessions([]); setMessages([]); setSessionRuns([]); setSessionSearch(''); setTraceRunID(null); setPendingApprovals([]);
    const restoredSid = initialSessionRef.current;
    initialSessionRef.current = '';
    const nextSid = restoredSid || 'default';
    if (nextSid === 'default') setActiveSession('default');
    else setActiveSession(nextSid);
    onSessionChangeRef.current?.(nextSid);
    autoFollowRef.current = true; setShowScrollBottom(false);
    if (!selectedTask) { setSessions([{ session_id: 'default', message_count: 0 }]); setMessages([]); setTaskArtifacts([]); return; }
    void loadTaskState(selectedTask, nextSid);
  }, [selectedTask]);

  // Sync external URL session changes (e.g. browser Back/Forward) without breaking BUG-30 agent-switch reset
  useEffect(() => {
    const target = initialSession || 'default';
    if (!selectedTask || target === activeSession) return;
    detachActiveStream();
    setActiveSession(target);
    void loadTaskState(selectedTask, target);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialSession]);

  const detachActiveStream = () => {
    const prevAC = abortRef.current;
    abortRef.current = null;
    prevAC?.abort();
    activeRunIDRef.current = null;
    setStreaming(false);
    setProgress(null);
    setPendingApprovals([]);
  };

  const handleSelectSession = (sid: string) => {
    if (!selectedTask || sid === activeSession) return;
    detachActiveStream();
    userAbortedRef.current = false; autoFollowRef.current = true; setShowScrollBottom(false);
    setActiveSession(sid); onSessionChange?.(sid); setMessages([]); void loadTaskState(selectedTask, sid);
  };
  const handleNewSession = async () => {
    if (!selectedTask) return;
    detachActiveStream();
    try {
      const c = await hubAPI.createTaskSession(selectedTask);
      setSessions((p) => [c, ...p.filter((s) => s.session_id !== c.session_id)]);
      setActiveSession(c.session_id); onSessionChange?.(c.session_id); setMessages([]); onNotify(t('已新建会话：{sid}', 'Created session: {sid}', { sid: c.session_id }), 'ok');
    } catch (err) { onNotify(t('新建会话失败: {err}', 'Failed to create session: {err}', { err: (err as Error).message }), 'err'); }
  };
  const handleDeleteSession = async (sid: string) => {
    if (!selectedTask || sid === 'default' || (streaming && sid === activeSession)) return;
    try {
      await hubAPI.deleteTaskSession(selectedTask, sid);
      setSessions((p) => p.filter((s) => s.session_id !== sid));
      if (activeSession === sid) { setActiveSession('default'); onSessionChange?.('default'); void loadTaskState(selectedTask, 'default'); }
      onNotify(t('已删除会话 {sid}', 'Deleted session {sid}', { sid }), 'ok');
    } catch (err) { onNotify(t('删除会话失败: {err}', 'Failed to delete session: {err}', { err: (err as Error).message }), 'err'); }
  };
  const handleStopStream = () => {
    userAbortedRef.current = true;
    const rid = activeRunIDRef.current; activeRunIDRef.current = null;
    if (rid) void hubAPI.cancelRun(rid).catch(() => undefined);
    abortRef.current?.abort(); abortRef.current = null;
  };
  const handleSend = async (overrideText?: string) => {
    const text = (overrideText ?? input).trim();
    if (!selectedTask || !text || streaming) return;
    userAbortedRef.current = false;
    if (!overrideText) setInput('');
    setMessages((p) => [...p, { role: 'user', content: text }, { role: 'assistant', runner: activeTask ? runnerDisplayName(getTaskRunner(activeTask), lang) : 'Agent', content: '', steps: [], artifacts: [] }]);
    await consumeStream(Date.now(), t('连接中', 'Connecting'), selectedTask, activeSession, (cb, sig) => hubAPI.streamChat(selectedTask, text, cb, sig, activeSession));
  };

  const filteredSessions = useMemo(() => {
    const q = sessionSearch.trim().toLowerCase();
    if (!q) return sessions;
    return sessions.filter((s) => `${s.session_id} ${s.last_message || ''}`.toLowerCase().includes(q));
  }, [sessions, sessionSearch]);

  const activeTaskStatus = activeTask ? getTaskStatusInfo(activeTask, lang) : null;

  return (
    <div className="flex h-full overflow-hidden">
      <div className="flex w-[264px] shrink-0 flex-col border-r border-slate-200 bg-white dark:border-zinc-800 dark:bg-zinc-950">
        <div className="shrink-0 space-y-2 border-b border-slate-200 p-3 dark:border-zinc-800">
          <div className="flex items-center justify-between gap-1.5">
            <span className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wide text-slate-500 dark:text-zinc-400">
              {activeTaskStatus && <span className={`h-2 w-2 shrink-0 rounded-full ${activeTaskStatus.tone === 'ok' ? 'bg-emerald-500' : 'bg-amber-500'}`} />}
              {t('当前实例', 'Instance')}
            </span>
            <Btn variant="ghost" size="icon" title={t('刷新实例与会话', 'Refresh instances & sessions')} onClick={() => { onRefreshTasks(); if (selectedTask) void loadTaskState(selectedTask, activeSession); }}><RefreshCw className="h-3.5 w-3.5" /></Btn>
          </div>
          {!tasks.length ? (
            <div className="rounded-lg border border-dashed border-slate-200 px-2.5 py-2 text-center text-xs text-slate-400 dark:border-zinc-800">{t('暂无实例', 'No instances')}</div>
          ) : (
            <InstancePicker tasks={tasks} value={selectedTask || ''} onChange={(name) => { if (name) onSelectTask(name); }} />
          )}
          {selectedTask && (
            <div className="flex items-center gap-1.5 pt-0.5">
              <Btn variant="emeraldSoft" size="xs" onClick={() => void handleNewSession()} className="w-full justify-center">
                <MessageSquarePlus className="h-3.5 w-3.5" /> {t('新建会话', 'New Session')}
              </Btn>
            </div>
          )}
          {selectedTask && (sessions.length > 5 || sessionSearch) && (
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
              <input
                value={sessionSearch}
                onChange={(e) => setSessionSearch(e.target.value)}
                placeholder={t('筛选会话...', 'Filter sessions...')}
                className={`${CLS.input} py-1 pl-8 text-[11.5px]`}
              />
            </div>
          )}
        </div>

        <div className="flex items-center justify-between px-3.5 pt-2.5 pb-1 text-[11px] font-medium text-slate-400 dark:text-zinc-500">
          <span>{t('会话列表', 'Sessions')}</span>
          <span className="font-mono">{sessions.length}</span>
        </div>

        <div className="flex-1 space-y-1 overflow-y-auto px-2 pb-3">
          {!selectedTask ? (
            <div className="py-10 text-center text-xs text-slate-400">{t('请先选择实例', 'Select an instance first')}</div>
          ) : !filteredSessions.length ? (
            <div className="py-10 text-center text-xs text-slate-400">{t('无匹配会话', 'No matching sessions')}</div>
          ) : filteredSessions.map((s) => {
            const active = s.session_id === activeSession;
            return (
              <div
                key={s.session_id}
                className={`group relative flex items-start gap-1 rounded-lg border transition ${active ? 'border-blue-200 bg-blue-50/85 dark:border-blue-500/35 dark:bg-blue-500/15' : 'border-transparent hover:bg-slate-100/90 dark:hover:bg-zinc-900'}`}
              >
                <button
                  type="button"
                  onClick={() => handleSelectSession(s.session_id)}
                  className="flex min-w-0 flex-1 flex-col gap-1 px-2.5 py-2 text-left"
                >
                  <div className="flex items-center justify-between gap-1.5">
                    <span className={`flex min-w-0 items-center gap-1.5 font-mono text-xs ${active ? 'font-semibold text-blue-700 dark:text-blue-300' : 'font-medium text-slate-700 dark:text-zinc-200'}`}>
                      <MessageSquare className="h-3.5 w-3.5 shrink-0 opacity-70" />
                      <span className="truncate" title={s.session_id}>{s.session_id}</span>
                    </span>
                    <div className="flex shrink-0 items-center gap-1">
                      {s.session_id === 'default' && <span className="rounded bg-slate-200/80 px-1.5 py-0.2 text-[9.5px] font-medium text-slate-600 dark:bg-zinc-800 dark:text-zinc-400">{t('默认', 'Default')}</span>}
                      {s.message_count > 0 && <span className={`rounded px-1.5 py-0.2 font-mono text-[10px] ${active ? 'bg-blue-200/70 text-blue-800 dark:bg-blue-500/30 dark:text-blue-200' : 'bg-slate-200/70 text-slate-600 dark:bg-zinc-800 dark:text-zinc-400'}`}>{s.message_count}</span>}
                    </div>
                  </div>
                  {s.last_message && (
                    <div className="line-clamp-1 text-[11px] text-slate-500 dark:text-zinc-400" title={s.last_message}>{s.last_message}</div>
                  )}
                  {s.last_updated_at && (
                    <div className="font-mono text-[10px] text-slate-400 dark:text-zinc-500">{formatTime(s.last_updated_at, lang)}</div>
                  )}
                </button>
                {s.session_id !== 'default' && (
                  <button
                    type="button"
                    disabled={streaming && active}
                    onClick={(e) => { e.stopPropagation(); void handleDeleteSession(s.session_id); }}
                    title={t('删除该会话', 'Delete session')}
                    className="mt-2 mr-1.5 rounded p-1 text-slate-400 opacity-0 transition group-hover:opacity-100 hover:bg-red-50 hover:text-red-500 focus:opacity-100 disabled:opacity-30 dark:hover:bg-red-500/15"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
            );
          })}
        </div>
      </div>

      <div className="flex min-w-0 flex-1 flex-col bg-slate-50 dark:bg-zinc-950">
        <div className="flex h-14 shrink-0 items-center justify-between gap-3 border-b border-slate-200 bg-white px-4 dark:border-zinc-800 dark:bg-zinc-950">
          <div className="flex min-w-0 items-center gap-2.5">
            <span className="truncate text-sm font-semibold">{selectedTask || t('未选择实例', 'No instance selected')}</span>
            {activeTask && <Badge tone="blue">{runnerDisplayName(getTaskRunner(activeTask), lang)}</Badge>}
            {selectedTask && <Badge mono>{activeSession}</Badge>}
            {selectedTask && (
              <Tabs
                className="shrink-0 flex-nowrap"
                value={centerTab}
                onChange={setCenterTab}
                items={[
                  { id: 'chat', label: t('对话', 'Chat'), icon: MessageSquare },
                  { id: 'traces', label: t('链路', 'Traces'), icon: GitBranch, badge: sessionRuns.length || undefined },
                ]}
              />
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            <Btn variant="soft" size="xs" disabled={!selectedTask} onClick={() => selectedTask && onOpenIntegrate(selectedTask)}><Code2 className="h-3.5 w-3.5" /> API</Btn>
            {activeTask && !activeTask.bridge?.online && (
              <Btn size="xs" onClick={() => selectedTask && onTaskAction(selectedTask, 'resume')}><Play className="h-3 w-3 text-emerald-600" /> {t('唤醒', 'Resume')}</Btn>
            )}
            {activeTask && (!String(activeTask.status?.state ?? '').includes('SUSPENDED') || activeTask.bridge?.online) && (
              <Btn size="xs" onClick={() => selectedTask && onTaskAction(selectedTask, 'suspend')}><Pause className="h-3 w-3 text-amber-600" /> {t('休眠', 'Suspend')}</Btn>
            )}
            <Btn variant="ghost" size="icon" disabled={!selectedTask} title={t('清空当前会话记录', 'Clear current session')} onClick={async () => { if (!selectedTask) return; setMessages([]); try { await hubAPI.clearMessages(selectedTask, activeSession); void loadTaskState(selectedTask, activeSession); } catch { /* ignore */ } }}><Trash2 className="h-3.5 w-3.5" /></Btn>
            <Btn variant="ghost" size="icon" title={t('展开/收起右侧栏', 'Toggle inspector')} onClick={() => setShowInspector((s) => !s)}><PanelRight className="h-4 w-4" /></Btn>
          </div>
        </div>

        {centerTab === 'chat' ? (
          <>
            <div className="relative min-h-0 flex-1 overflow-hidden">
              <div ref={scrollRef} onScroll={handleScroll} onWheel={(e) => { const el = scrollRef.current; if (e.deltaY < 0 && el && el.scrollHeight > el.clientHeight + 20) pauseFollow(); }} onTouchMove={() => { const el = scrollRef.current; if (el && el.scrollHeight - el.scrollTop - el.clientHeight > 36) pauseFollow(); }} className="h-full overflow-y-auto px-5 py-5">
                <div className="mx-auto flex max-w-3xl flex-col gap-4">
                  {!messages.length ? <div className="py-20 text-center text-xs text-slate-400">{selectedTask ? t('{task} · 暂无对话记录', '{task} · No messages yet', { task: selectedTask }) : t('选择实例开始调试', 'Select an instance to start debugging')}</div>
                    : messages.map((m, idx) => (
                      <div key={idx}>
                        <MessageBubble message={m} isStreamingLast={streaming && idx === messages.length - 1} progressLabel={streaming && idx === messages.length - 1 ? progress?.label : undefined} elapsedSec={streaming && idx === messages.length - 1 ? elapsedSec : undefined} onCopy={onCopy} onPreviewArtifact={onPreviewArtifact} />
                        {m.role === 'assistant' && (m.run_id || m.model || m.duration_ms) && !(streaming && idx === messages.length - 1) && (
                          <div className="mt-1 ml-7 flex flex-wrap items-center gap-2.5 text-[11px] text-slate-500 dark:text-zinc-400">
                            {m.model && <span>{m.model}</span>}
                            {!!m.duration_ms && <span>{t('耗时 {dur}', 'Duration {dur}', { dur: formatDuration(m.duration_ms) })}</span>}
                            {!!m.first_token_ms && <span>{t('首响 {dur}', 'TTFT {dur}', { dur: formatDuration(m.first_token_ms) })}</span>}
                            {!!(m.input_tokens || m.output_tokens) && <span>{formatTokens((m.input_tokens || 0) + (m.output_tokens || 0))} tokens</span>}
                            {!!m.estimated_cost && <span>{formatCost(m.estimated_cost, m.cost_currency)}</span>}
                            {m.run_id && (
                              <button type="button" onClick={() => setTraceRunID(m.run_id!)} className="inline-flex items-center gap-1 text-blue-600 hover:underline dark:text-blue-400">
                                <GitBranch className="h-3 w-3" /> {t('查看链路', 'View Trace')}
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    ))}
                </div>
              </div>
              {showScrollBottom && (
                <button type="button" onClick={() => { autoFollowRef.current = true; setShowScrollBottom(false); scrollToBottom(true); }} className="absolute bottom-3 left-1/2 z-10 inline-flex -translate-x-1/2 items-center gap-1.5 rounded-full border border-slate-200 bg-white/95 px-3 py-1.5 text-xs font-medium text-slate-700 shadow-md backdrop-blur-xs hover:border-blue-300 hover:text-blue-600 dark:border-zinc-700 dark:bg-zinc-900/95 dark:text-zinc-200">
                  <ArrowDown className="h-3.5 w-3.5" />{t('回到底部', 'Scroll to bottom')}
                </button>
              )}
            </div>

            {/* Inline HITL approvals when active run pauses for human review */}
            {pendingApprovals.length > 0 && (
              <div className="shrink-0 px-5 pt-2">
                <div className="mx-auto max-w-3xl">
                  <InlineApprovalBar
                    approvals={pendingApprovals}
                    canDecide={canManage}
                    onDecided={(updated) => {
                      setPendingApprovals((prev) => prev.filter((x) => x.id !== updated.id));
                      onRefreshTasks();
                    }}
                    onNotify={onNotify}
                  />
                </div>
              </div>
            )}

            {/* Composer with BUG-08 IME composition guard */}
            <div className="shrink-0 px-5 pt-2 pb-4">
              <div className="mx-auto max-w-3xl rounded-xl border border-slate-300 bg-white p-2.5 shadow-xs focus-within:border-blue-500 focus-within:ring-2 focus-within:ring-blue-500/15 dark:border-zinc-700 dark:bg-zinc-900">
                <textarea rows={2} value={input} onChange={(e) => setInput(e.target.value)} placeholder={t('输入消息...', 'Type a message...')} className="w-full resize-none bg-transparent px-1 text-[13.5px] outline-none"
                  onCompositionStart={() => { imeComposingRef.current = true; }}
                  onCompositionEnd={() => { imeComposingRef.current = false; imeEndedAtRef.current = Date.now(); }}
                  onKeyDown={(e) => {
                    const isIME = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229 || e.key === 'Process' || imeComposingRef.current || Date.now() - imeEndedAtRef.current < 100;
                    if (e.key === 'Enter' && !e.shiftKey && !isIME) { e.preventDefault(); void handleSend(); }
                  }}
                />
                <div className="mt-1.5 flex items-center justify-end gap-2">
                  {streaming && <Btn variant="danger" onClick={handleStopStream}><Square className="h-3 w-3 fill-current" /> {t('停止', 'Stop')}</Btn>}
                  <Btn variant="primary" disabled={!selectedTask || streaming || !input.trim()} onClick={() => void handleSend()}><Send className="h-3.5 w-3.5" /> {t('发送', 'Send')}</Btn>
                </div>
              </div>
            </div>
          </>
        ) : (
          <SessionTraceList
            sessionID={activeSession}
            runs={sessionRuns}
            onRefresh={() => { if (selectedTask) void loadTaskState(selectedTask, activeSession); }}
            onSelectRun={setTraceRunID}
          />
        )}
      </div>

      {showInspector && (
        <div className="flex w-[296px] shrink-0 flex-col border-l border-slate-200 bg-white dark:border-zinc-800 dark:bg-zinc-950">
          <div className="flex h-14 shrink-0 items-center justify-between border-b border-slate-200 px-4 dark:border-zinc-800">
            <span className="text-xs font-semibold text-slate-700 dark:text-zinc-200">{t('详情', 'Details')}</span>
            <Btn variant="ghost" size="icon" onClick={() => selectedTask && void loadTaskState(selectedTask, activeSession)}><RefreshCw className="h-3.5 w-3.5" /></Btn>
          </div>
          <div className="flex-1 space-y-4 overflow-y-auto p-3.5">
            <div className={`${CLS.subcard} p-3`}>
              <div className="mb-2.5 flex items-center justify-between text-xs font-semibold text-slate-600 dark:text-zinc-300"><span>{t('产物', 'Artifacts')}</span><Badge tone="blue">{taskArtifacts.length}</Badge></div>
              {!taskArtifacts.length ? <div className="py-3 text-center text-xs text-slate-400">{t('暂无产物', 'No artifacts')}</div> : (
                <div className="space-y-2">
                  {taskArtifacts.map((a) => (
                    <div key={a.key} className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 bg-white p-2 dark:border-zinc-800 dark:bg-zinc-950">
                      <div className="min-w-0">
                        <div className="truncate text-xs font-medium" title={a.filename}>{a.filename}</div>
                        <div className="text-[10.5px] text-slate-400">{formatBytes(a.size)} · {formatTime(a.last_modified, lang)}</div>
                      </div>
                      <div className="flex shrink-0 gap-1">
                        <Btn size="xs" onClick={() => onPreviewArtifact({ key: a.key, filename: a.filename, downloadPath: a.download_path })}>{t('预览', 'Preview')}</Btn>
                        <a href={artifactDownloadURL(a.download_path)} download className="rounded-lg bg-blue-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-blue-700">{t('下载', 'Download')}</a>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
            {activeTask && (
              <div className={`${CLS.subcard} p-3 text-xs`}>
                <div className="mb-2.5 font-semibold text-slate-600 dark:text-zinc-300">{t('实例信息', 'Instance Info')}</div>
                <dl className="space-y-2">
                  {[
                    [t('状态', 'Status'), getTaskStatusInfo(activeTask, lang).label], ['Runner', getTaskRunner(activeTask)], [t('模型', 'Model'), getTaskEnv(activeTask, 'AI_MODEL')],
                    [t('联网搜索', 'Web Search'), getTaskEnv(activeTask, 'AI_WEB_SEARCH') === 'true' ? t('已开启（AI 网关）', 'Enabled (AI Gateway)') : t('未开启', 'Disabled')],
                    [t('网关', 'Gateway'), activeTask.spec?.gateway?.name || '-'],
                    [t('工作区', 'Workspace'), isSystemWorkspace(activeTask.spec?.workspace?.name) ? t('默认', 'Default') : activeTask.spec?.workspace?.name || t('默认', 'Default')],
                  ].map(([k, v]) => <div key={k} className="flex items-center justify-between gap-2"><dt className="shrink-0 text-slate-400">{k}</dt><dd className="truncate font-mono text-[11.5px]" title={v}>{v}</dd></div>)}
                </dl>
                <div className="mt-3 flex items-center justify-end gap-2 border-t border-slate-200 pt-2.5 dark:border-zinc-800">
                  <Btn size="xs" onClick={() => onRecreateTask(activeTask)}><RotateCcw className="h-3 w-3" /> {t('重新创建', 'Recreate')}</Btn>
                  <Btn variant="danger" size="xs" onClick={() => onDeleteTask(activeTask.metadata.name)}>{t('删除实例', 'Delete')}</Btn>
                </div>
              </div>
            )}
          </div>
        </div>
      )}
      <TraceDrawer runID={traceRunID} onClose={() => setTraceRunID(null)} onCopy={onCopy} onOpenAgent={(taskName) => { setTraceRunID(null); onSelectTask(taskName); }} />
    </div>
  );
}
