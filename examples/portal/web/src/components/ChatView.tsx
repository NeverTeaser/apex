import { useEffect, useRef, useState } from 'react';
import { Activity, ChevronDown, ChevronRight, Pencil, Plus, Send, Sparkles, Square, Trash2 } from 'lucide-react';
import { portalAPI } from '../lib/api';
import type { Assistant, ChatMessage, ChatStep, SessionSummary } from '../types';
import { TraceModal } from './TraceModal';
import { ArtifactLinks, cx, RunMetaBar } from './ui';

const TOOLS: Record<string, string> = {
  read_file: '查阅文档', grep_search: '检索资料', find_files: '浏览文件列表', read_skill: '加载专业规范',
  hub_call_agent: '协同其他专家助手', hub_list_agents: '查找可协同助手', hub_board_post: '同步团队进展', hub_board_read: '查看团队消息',
};
const toolLabel = (t?: string) => !t ? '执行辅助能力' : t.startsWith('mcp__') ? `调用外部能力：${t.split('__').pop()}` : TOOLS[t] || `调用工具：${t}`;

export function ChatView({ assistant, initialSessionID, onEdit, onDelete, onOpenObservability }: {
  assistant: Assistant; initialSessionID?: string; onEdit?: (a: Assistant) => void; onDelete?: (a: Assistant) => void; onOpenObservability?: (id: string) => void;
}) {
  const [sessionID, setSessionID] = useState(initialSessionID || 'default');
  const [sessions, setSessions] = useState<SessionSummary[]>([]);
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [activeRunID, setActiveRunID] = useState<string | null>(null);
  const [traceRunID, setTraceRunID] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const abortRef = useRef<AbortController | null>(null), endRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    setSessionID(initialSessionID || 'default'); setMessages([]);
    let alive = true;
    portalAPI.listSessions(assistant.id).then((r) => alive && setSessions(r.sessions || [])).catch(() => {});
    return () => { alive = false; };
  }, [assistant.id, initialSessionID]);
  useEffect(() => {
    let alive = true;
    portalAPI.getMessages(assistant.id, sessionID).then((res) => alive && setMessages((res.messages || []).map((m: any, i: number): ChatMessage => ({
      ...m, id: `hist-${i}-${m.timestamp || ''}`, role: m.role === 'user' ? 'user' : 'assistant', content: m.content || '',
      steps: [
        ...(m.steps || []).map((st: any): ChatStep => ({ kind: st.kind === 'thinking' ? 'thinking' : st.kind === 'artifact' ? 'artifact' : 'tool_call', label: st.kind === 'thinking' ? '思考过程' : toolLabel(st.tool), content: st.content || st.input || '' })),
        ...(m.artifacts || []).filter((a: any) => a?.key).map((a: any): ChatStep => ({ kind: 'artifact', label: a.filename || '生成文件', artifactKey: a.key, filename: a.filename || 'download' })),
      ],
    })))).catch(() => alive && setMessages([]));
    return () => { alive = false; };
  }, [assistant.id, sessionID]);
  useEffect(() => { endRef.current?.scrollIntoView({ behavior: 'smooth' }); }, [messages]);

  const sendMessage = async (override?: string) => {
    const content = (override ?? input).trim();
    if (!content || sending) return;
    if (!override) setInput('');
    const botID = `a-${Date.now() + 1}`, ctrl = new AbortController();
    setMessages((p) => [...p, { id: `u-${Date.now()}`, role: 'user', content }, { id: botID, role: 'assistant', content: '', steps: [], streaming: true }]);
    setSending(true); setActiveRunID(null); abortRef.current = ctrl;
    const updBot = (fn: (m: ChatMessage) => ChatMessage) => setMessages((p) => p.map((m) => (m.id === botID ? fn(m) : m)));
    try {
      await portalAPI.streamChat(assistant.id, sessionID, content, (ev, data) => {
        if (ev === 'run_started' && data.run_id) { setActiveRunID(data.run_id); updBot((m) => ({ ...m, run_id: data.run_id })); return; }
        updBot((m) => {
          const steps = [...(m.steps || [])];
          if (ev === 'status') steps.push({ kind: 'thinking', label: '助手状态', content: data.message || '正在准备环境...' });
          else if (ev === 'thinking') { const last = steps[steps.length - 1]; if (last?.kind === 'thinking') steps[steps.length - 1] = { ...last, content: (last.content || '') + (data.content || '') }; else steps.push({ kind: 'thinking', label: '深度思考', content: data.content || '' }); }
          else if (ev === 'tool_call') steps.push({ kind: 'tool_call', label: toolLabel(data.tool), content: data.tool_input || '' });
          else if (ev === 'artifact' && data.artifact?.key) steps.push({ kind: 'artifact', label: data.artifact.filename || '生成文件', artifactKey: data.artifact.key, filename: data.artifact.filename || 'download' });
          else if (ev === 'delta') return { ...m, steps, content: m.content + (data.content || '') };
          else if (ev === 'error') return { ...m, steps, error: data.error || '生成中断', streaming: false };
          else if (ev === 'done') return { ...m, steps, streaming: false };
          return { ...m, steps };
        });
      }, ctrl.signal);
    } catch (err) { if ((err as Error).name !== 'AbortError') updBot((m) => ({ ...m, error: (err as Error).message, streaming: false })); }
    finally {
      updBot((m) => ({ ...m, streaming: false })); setSending(false); setActiveRunID(null); abortRef.current = null;
      portalAPI.listSessions(assistant.id).then((r) => setSessions(r.sessions || [])).catch(() => {});
    }
  };
  const starters = assistant.suggested_prompts?.length ? assistant.suggested_prompts : ['介绍一下你可以帮我做什么？', '帮我梳理一份工作计划框架'];

  return (
    <div className="flex h-full flex-col">
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-slate-200/80 bg-white/80 px-6 py-3.5 backdrop-blur-sm dark:border-zinc-800 dark:bg-zinc-900/80">
        <div className="flex min-w-0 items-center gap-3">
          <div className={`${cx.grad} h-9 w-9`}><Sparkles className="h-4 w-4" /></div>
          <div className="min-w-0">
            <div className="flex items-center gap-2"><h1 className="truncate text-sm font-semibold">{assistant.name}</h1>
              <span className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium ${assistant.online ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300' : 'bg-slate-100 text-slate-500 dark:bg-zinc-800 dark:text-zinc-400'}`}>
                <span className={`h-1.5 w-1.5 rounded-full ${assistant.online ? 'bg-emerald-500' : 'bg-slate-400'}`} />{assistant.online ? '在线' : '按需唤醒'}
              </span></div>
            {assistant.description && <p className="truncate text-xs text-slate-500 dark:text-zinc-400">{assistant.description}</p>}
          </div>
        </div>
        <div className="flex items-center gap-2">
          <select value={sessionID} onChange={(e) => setSessionID(e.target.value)} className={`${cx.select} max-w-[160px]`}>
            <option value="default">默认对话</option>
            {sessions.filter((s) => s.session_id !== 'default').map((s) => <option key={s.session_id} value={s.session_id}>{s.title || (s.last_message ? `${s.last_message.slice(0, 16)}${s.last_message.length > 16 ? '…' : ''}` : s.session_id)}</option>)}
            {sessionID !== 'default' && !sessions.some((s) => s.session_id === sessionID) && <option value={sessionID}>新对话</option>}
          </select>
          <button type="button" onClick={() => { setSessionID(`chat-${Date.now().toString(36)}`); setMessages([]); }} className={cx.ghost}><Plus className="h-3.5 w-3.5" />新对话</button>
          {onOpenObservability && <button type="button" onClick={() => onOpenObservability(assistant.id)} title="查看该助手的使用观测与调用链路" className={`${cx.icon} hover:bg-blue-50 hover:text-blue-600 dark:hover:bg-blue-500/15`}><Activity className="h-3.5 w-3.5" /></button>}
          {assistant.can_edit && onEdit && <button type="button" onClick={() => onEdit(assistant)} title="编辑助手" className={cx.icon}><Pencil className="h-3.5 w-3.5" /></button>}
          {assistant.can_edit && onDelete && <button type="button" onClick={() => onDelete(assistant)} title="删除助手" className={`${cx.icon} hover:bg-red-50 hover:text-red-600`}><Trash2 className="h-3.5 w-3.5" /></button>}
        </div>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-8">
        <div className="mx-auto max-w-3xl space-y-5">
          {!messages.length ? (
            <div className={`${cx.card} mt-10 rounded-3xl p-8 text-center shadow-xs`}>
              <div className={`${cx.grad} mx-auto mb-4 h-14 w-14 rounded-2xl shadow-md`}><Sparkles className="h-7 w-7" /></div>
              <h2 className="text-lg font-semibold">{assistant.name}</h2>
              <p className="mx-auto mt-2 max-w-md text-sm text-slate-500 dark:text-zinc-400">{assistant.welcome_message || assistant.description || '你好！直接输入你的问题，或点击下方推荐问题开始体验。'}</p>
              <div className="mt-6 flex flex-wrap justify-center gap-2">
                {starters.map((p) => <button key={p} type="button" onClick={() => sendMessage(p)} className="rounded-2xl border border-slate-200 bg-slate-50/80 px-4 py-2 text-left text-xs font-medium text-slate-700 transition hover:border-blue-300 hover:bg-blue-50/70 hover:text-blue-700 dark:border-zinc-700 dark:bg-zinc-800/70 dark:text-zinc-200 dark:hover:border-blue-500/40">{p}</button>)}
              </div>
            </div>
          ) : messages.map((msg) => {
            const isUser = msg.role === 'user', isOpen = Boolean(expanded[msg.id]);
            const artifacts = (msg.steps || []).filter((s) => s.kind === 'artifact' && s.artifactKey).map((s) => ({ key: s.artifactKey!, filename: s.filename || s.label }));
            const traceSteps = (msg.steps || []).filter((s) => s.kind !== 'artifact');
            return (
              <div key={msg.id} className={`flex ${isUser ? 'justify-end' : 'justify-start'}`}>
                <div className={`max-w-[85%] rounded-2xl px-4 py-3 text-sm leading-relaxed ${isUser ? 'bg-blue-600 text-white shadow-xs' : `${cx.card} text-slate-800 shadow-2xs dark:text-zinc-100`}`}>
                  {!isUser && traceSteps.length > 0 && (
                    <div className="mb-2.5">
                      <button type="button" onClick={() => setExpanded((p) => ({ ...p, [msg.id]: !p[msg.id] }))} className="inline-flex items-center gap-1 rounded-lg bg-slate-100 px-2.5 py-1 text-[11px] font-medium text-slate-600 hover:bg-slate-200/70 dark:bg-zinc-800 dark:text-zinc-300">
                        {isOpen ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}思考与执行过程（{traceSteps.length} 步）
                      </button>
                      {isOpen && <div className="mt-2 space-y-1.5 rounded-xl bg-slate-50 p-2.5 text-xs text-slate-600 dark:bg-zinc-950 dark:text-zinc-400">
                        {traceSteps.map((st, idx) => <div key={idx} className="border-l-2 border-blue-400/60 pl-2"><div className="font-medium text-slate-700 dark:text-zinc-200">{st.label}</div>{st.content && <div className="mt-0.5 line-clamp-4 whitespace-pre-wrap text-[11px] opacity-85">{st.content}</div>}</div>)}
                      </div>}
                    </div>
                  )}
                  <div className="whitespace-pre-wrap break-words">{msg.content || (msg.streaming ? '正在思考中...' : '')}</div>
                  {msg.error && <div className="mt-2 rounded-lg bg-red-50 px-2.5 py-1.5 text-xs text-red-600 dark:bg-red-950/60 dark:text-red-300">{msg.error}</div>}
                  <ArtifactLinks items={artifacts} />
                  {!isUser && !msg.streaming && msg.run_id && <RunMetaBar msg={msg} onTrace={setTraceRunID} />}
                </div>
              </div>
            );
          })}
          <div ref={endRef} />
        </div>
      </div>
      <div className="shrink-0 border-t border-slate-200/80 bg-white/90 px-4 py-3.5 backdrop-blur-sm sm:px-8 dark:border-zinc-800 dark:bg-zinc-900/90">
        <div className="mx-auto flex max-w-3xl items-end gap-2.5 rounded-2xl border border-slate-200 bg-slate-50/70 p-2 shadow-2xs focus-within:border-blue-500 focus-within:bg-white dark:border-zinc-700 dark:bg-zinc-950">
          <textarea rows={1} value={input} onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); sendMessage(); } }}
            placeholder={`给「${assistant.name}」发消息，Enter 发送，Shift + Enter 换行`} className="max-h-40 min-h-[38px] flex-1 resize-none bg-transparent px-2 py-1.5 text-sm outline-none" />
          {sending ? <button type="button" onClick={() => { if (activeRunID) portalAPI.cancelRun(activeRunID).catch(() => {}); abortRef.current?.abort(); }} className="inline-flex h-9 items-center gap-1.5 rounded-xl bg-red-500 px-3.5 text-xs font-semibold text-white hover:bg-red-600"><Square className="h-3 w-3 fill-current" />停止</button>
            : <button type="button" disabled={!input.trim()} onClick={() => sendMessage()} className={`${cx.btn} h-9 px-4 disabled:opacity-40`}><Send className="h-3.5 w-3.5" />发送</button>}
        </div>
      </div>
      <TraceModal runID={traceRunID} onClose={() => setTraceRunID(null)} />
    </div>
  );
}
