import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle, ArrowRight, Bot, CheckCircle2, Loader2, Plus, Send,
  Sparkles, Square, Trash2, Wrench,
} from 'lucide-react';
import { hubAPI } from '../lib/api';
import { runnerDisplayName, toolDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type {
  CopilotAgentProposal, CopilotContext, CopilotMode, CopilotTeamProposal, ModelConfig, TranscriptStep,
} from '../types/api';
import { MarkdownView } from './MarkdownView';
import { TeamProposalCard } from './TeamProposalCard';
import { Badge, Btn, CLS, Drawer, Select } from './ui';

interface CopilotTurn {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  steps?: TranscriptStep[];
  proposals?: CopilotAgentProposal[];
  teamProposals?: CopilotTeamProposal[];
  error?: string;
}

export interface CopilotLaunchOptions {
  mode?: CopilotMode;
  context?: CopilotContext;
  autoPrompt?: string;
  nonce?: number;
}

function AgentProposalCard({
  proposal,
  onCreated,
  onOpenAgent,
  onNotify,
}: {
  proposal: CopilotAgentProposal;
  onCreated: (name: string) => void;
  onOpenAgent: (name: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [name, setName] = useState(proposal.request.name || '');
  const [creating, setCreating] = useState(false);
  const [createdName, setCreatedName] = useState('');
  const [errMsg, setErrMsg] = useState('');

  const handleCreate = async () => {
    const cleanName = name.trim().toLowerCase();
    if (!cleanName) {
      setErrMsg(t('请填写 Agent 名称', 'Agent name is required'));
      return;
    }
    setCreating(true);
    setErrMsg('');
    try {
      const rawPreset = (proposal.request.tool_preset || '').trim().toLowerCase();
      const toolPreset = rawPreset === 'all' ? 'full' : proposal.request.tool_preset;
      await hubAPI.createTask({ ...proposal.request, name: cleanName, tool_preset: toolPreset });
      setCreatedName(cleanName);
      onCreated(cleanName);
      onNotify(t('已创建智能体 {name}', 'Created agent {name}', { name: cleanName }), 'ok');
    } catch (err) {
      setErrMsg((err as Error).message || t('创建失败', 'Creation failed'));
    } finally {
      setCreating(false);
    }
  };

  return (
    <div className="overflow-hidden rounded-xl border border-indigo-200/85 bg-indigo-50/40 dark:border-indigo-500/30 dark:bg-indigo-500/8">
      <div className="flex items-center justify-between gap-2 border-b border-indigo-200/70 bg-white/90 px-3.5 py-2.5 dark:border-indigo-500/20 dark:bg-[#151822]">
        <span className="inline-flex items-center gap-2 text-xs font-semibold text-zinc-900 dark:text-zinc-100">
          <Bot className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />
          {t('智能体创建方案', 'Agent Creation Proposal')}
        </span>
        {createdName ? (
          <Badge tone="emerald"><CheckCircle2 className="h-3 w-3" /> {t('已创建', 'Created')}</Badge>
        ) : (
          <Badge tone="indigo">{t('待确认', 'Ready to Create')}</Badge>
        )}
      </div>

      <div className="space-y-3 p-3.5 text-xs">
        {proposal.summary && (
          <p className="text-zinc-600 dark:text-zinc-300">{proposal.summary}</p>
        )}

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('Agent 名称', 'Agent Name')}</div>
            <input
              value={name}
              disabled={creating || Boolean(createdName)}
              onChange={(e) => setName(e.target.value)}
              className={`${CLS.input} h-8 font-mono text-xs`}
            />
          </div>
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('绑定模型', 'Model')}</div>
            <div className="flex h-8 items-center rounded-md border border-zinc-200/90 bg-white px-2.5 font-medium text-zinc-700 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-200">
              <span className="truncate">{proposal.model_name || proposal.request.model || t('默认模型', 'Default Model')}</span>
            </div>
          </div>
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('运行时与网关', 'Runtime & Gateway')}</div>
            <div className="truncate font-mono text-zinc-700 dark:text-zinc-200">
              {runnerDisplayName(proposal.request.runner, lang)} · {proposal.request.gateway_name || 'default'}
            </div>
          </div>
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('工作环境与推理', 'Environment & Reasoning')}</div>
            <div className="truncate text-zinc-700 dark:text-zinc-200">
              {proposal.request.workspace_name || t('默认环境', 'Default Env')} · {proposal.request.reasoning_effort || t('模型默认', 'Model Default')}
            </div>
          </div>
        </div>

        {proposal.request.goal && (
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('职责描述', 'Description')}</div>
            <div className="rounded-lg border border-zinc-200/80 bg-white px-2.5 py-2 text-zinc-700 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-300">
              {proposal.request.goal}
            </div>
          </div>
        )}

        {((proposal.skill_names?.length ?? 0) > 0 || (proposal.mcp_names?.length ?? 0) > 0 || proposal.request.enable_collab) && (
          <div className="flex flex-wrap items-center gap-1.5">
            {(proposal.skill_names ?? []).map((s) => <Badge key={s} tone="emerald">Skill · {s}</Badge>)}
            {(proposal.mcp_names ?? []).map((m) => <Badge key={m} tone="indigo">{t('连接器', 'Connector')} · {m}</Badge>)}
            {proposal.request.enable_collab && <Badge tone="violet">{t('已开启 Agent 团队', 'Agent Team')}</Badge>}
            {proposal.request.web_search && <Badge tone="indigo">{t('联网搜索', 'Web Search')}</Badge>}
          </div>
        )}

        {proposal.request.system_prompt && (
          <details className="rounded-lg border border-zinc-200/80 bg-white dark:border-zinc-800 dark:bg-[#161923]">
            <summary className="cursor-pointer px-2.5 py-1.5 text-[11px] font-medium text-zinc-600 select-none dark:text-zinc-300">
              {t('查看系统提示词', 'View System Prompt')}
            </summary>
            <pre className="max-h-40 overflow-auto border-t border-zinc-100 p-2.5 whitespace-pre-wrap break-words font-mono text-[11px] text-zinc-700 dark:border-zinc-800 dark:text-zinc-300">
              {proposal.request.system_prompt}
            </pre>
          </details>
        )}

        {(proposal.warnings?.length ?? 0) > 0 && (
          <div className="space-y-1 rounded-lg border border-amber-200 bg-amber-50/80 px-2.5 py-2 text-[11px] text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-300">
            {proposal.warnings!.map((w, i) => <div key={i}>• {w}</div>)}
          </div>
        )}

        {errMsg && (
          <div className="flex items-center gap-1.5 rounded-lg border border-red-200 bg-red-50 px-2.5 py-2 text-[11px] text-red-700 dark:border-red-500/30 dark:bg-red-950/30 dark:text-red-300">
            <AlertCircle className="h-3.5 w-3.5 shrink-0" />
            <span>{errMsg}</span>
          </div>
        )}

        <div className="flex items-center justify-end gap-2 pt-1">
          {createdName ? (
            <Btn variant="primary" size="xs" onClick={() => onOpenAgent(createdName)}>
              {t('打开 Agent', 'Open Agent')} <ArrowRight className="h-3 w-3" />
            </Btn>
          ) : (
            <Btn variant="primary" size="xs" disabled={creating} onClick={() => void handleCreate()}>
              {creating ? <Loader2 className="h-3 w-3 animate-spin" /> : <Plus className="h-3 w-3" />}
              {creating ? t('创建中...', 'Creating...') : t('确认创建', 'Confirm Create')}
            </Btn>
          )}
        </div>
      </div>
    </div>
  );
}

export function PlatformCopilotDrawer({
  open,
  brandName = 'Apex',
  activeTenant,
  models,
  canManage,
  launch,
  onClose,
  onAgentCreated,
  onOpenAgent,
  onTeamCreated,
  onOpenTeam,
  onCopy,
  onNotify,
}: {
  open: boolean;
  brandName?: string;
  activeTenant: string;
  models: ModelConfig[];
  canManage: boolean;
  launch: CopilotLaunchOptions | null;
  onClose: () => void;
  onAgentCreated: (name: string) => void;
  onOpenAgent: (name: string) => void;
  onTeamCreated?: (teamID: string) => void;
  onOpenTeam?: (teamID: string) => void;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [turns, setTurns] = useState<CopilotTurn[]>([]);
  const [draft, setDraft] = useState('');
  const [modelID, setModelID] = useState('');
  const [context, setContext] = useState<CopilotContext | undefined>(undefined);
  const [mode, setMode] = useState<CopilotMode>('general');
  const [streaming, setStreaming] = useState(false);
  const [statusLabel, setStatusLabel] = useState('');
  const abortRef = useRef<AbortController | null>(null);
  const handledNonceRef = useRef<number>(0);
  const scrollBoxRef = useRef<HTMLDivElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  const stickBottomRef = useRef(true);

  const modelOptions = useMemo(() => [
    { value: '', label: t('默认模型', 'Default Model') },
    ...models.map((m) => ({ value: m.id, label: m.name || m.model_id, description: m.model_id })),
  ], [models, t]);

  useEffect(() => () => { abortRef.current?.abort(); }, []);

  useEffect(() => {
    const el = scrollBoxRef.current;
    if (el && stickBottomRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [turns.length, turns.at(-1)?.content, turns.at(-1)?.steps?.length, turns.at(-1)?.proposals?.length, turns.at(-1)?.teamProposals?.length]);

  const sendMessage = useCallback(async (text: string, opts?: { mode?: CopilotMode; context?: CopilotContext; reset?: boolean }) => {
    const clean = text.trim();
    if (!clean) return;
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;

    const effMode = opts?.mode ?? mode;
    const effContext = opts?.context !== undefined ? opts.context : context;
    const baseTurns = opts?.reset ? [] : turns;
    const userTurn: CopilotTurn = { id: `u-${Date.now()}`, role: 'user', content: clean };
    const assistantID = `a-${Date.now() + 1}`;
    let curAssistant: CopilotTurn = { id: assistantID, role: 'assistant', content: '', steps: [], proposals: [], teamProposals: [] };
    const nextHistory = [...baseTurns, userTurn];
    setTurns([...nextHistory, curAssistant]);
    setDraft('');
    setStreaming(true);
    setStatusLabel(t('正在分析…', 'Analyzing...'));
    window.requestAnimationFrame(() => composerRef.current?.focus({ preventScroll: true }));

    const apiMessages = nextHistory.map((m) => ({ role: m.role, content: m.content }));
    try {
      await hubAPI.streamCopilot(
        {
          messages: apiMessages,
          ...(modelID ? { model_config_id: modelID } : {}),
          mode: effMode,
          ...(effContext && (effContext.run_id || effContext.session_id || effContext.task_name) ? { context: effContext } : {}),
        },
        (evType, ev) => {
          if (evType === 'thinking') {
            const steps = [...(curAssistant.steps ?? [])];
            const chunk = ev.content || '';
            if (steps.length && steps[steps.length - 1].kind === 'thinking') {
              steps[steps.length - 1] = { ...steps[steps.length - 1], content: (steps[steps.length - 1].content || '') + chunk };
            } else {
              steps.push({ kind: 'thinking', step: ev.step, content: chunk });
            }
            curAssistant = { ...curAssistant, steps };
            setStatusLabel(t('思考中…', 'Thinking...'));
            setTurns([...nextHistory, curAssistant]);
          } else if (evType === 'tool_call') {
            const steps = [...(curAssistant.steps ?? []), { kind: 'tool_call' as const, step: ev.step, tool: ev.tool, summary: ev.summary, input: ev.tool_input || '' }];
            curAssistant = { ...curAssistant, steps };
            setStatusLabel(ev.summary || t('查询平台数据…', 'Inspecting platform data...'));
            setTurns([...nextHistory, curAssistant]);
          } else if (evType === 'tool_result') {
            const steps = [...(curAssistant.steps ?? []), { kind: 'tool_result' as const, step: ev.step, tool: ev.tool, summary: ev.summary, content: ev.content || '', exit_code: ev.exit_code ?? 0, duration_ms: ev.duration_ms }];
            curAssistant = { ...curAssistant, steps };
            setTurns([...nextHistory, curAssistant]);
          } else if (evType === 'copilot_proposal' && ev.meta?.proposal) {
            const prop = ev.meta.proposal as CopilotAgentProposal;
            curAssistant = { ...curAssistant, proposals: [...(curAssistant.proposals ?? []), prop] };
            setTurns([...nextHistory, curAssistant]);
          } else if (evType === 'copilot_team_proposal' && ev.meta?.team_proposal) {
            const tprop = ev.meta.team_proposal as CopilotTeamProposal;
            curAssistant = { ...curAssistant, teamProposals: [...(curAssistant.teamProposals ?? []), tprop] };
            setTurns([...nextHistory, curAssistant]);
          } else if (evType === 'delta') {
            setStatusLabel(t('正在生成建议…', 'Writing response...'));
            curAssistant = { ...curAssistant, content: curAssistant.content + (ev.content || '') };
            setTurns([...nextHistory, curAssistant]);
          } else if (evType === 'error') {
            curAssistant = { ...curAssistant, error: ev.error || t('执行失败', 'Execution failed') };
            setTurns([...nextHistory, curAssistant]);
          }
        },
        ac.signal,
      );
    } catch (err) {
      if (!ac.signal.aborted) {
        curAssistant = { ...curAssistant, error: (err as Error).message || t('请求失败', 'Request failed') };
        setTurns([...nextHistory, curAssistant]);
      }
    } finally {
      if (abortRef.current === ac) {
        abortRef.current = null;
        setStreaming(false);
        setStatusLabel('');
      }
    }
  }, [context, mode, modelID, t, turns]);

  useEffect(() => {
    if (!open || !launch?.nonce || launch.nonce === handledNonceRef.current) return;
    handledNonceRef.current = launch.nonce;
    const nextMode = launch.mode || 'general';
    setMode(nextMode);
    setContext(launch.context);
    if (launch.autoPrompt) {
      void sendMessage(launch.autoPrompt, { mode: nextMode, context: launch.context, reset: false });
    }
  }, [open, launch, sendMessage]);

  const handleStop = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
    setStatusLabel('');
  };

  const handleClear = () => {
    handleStop();
    setTurns([]);
    setContext(undefined);
    setMode('general');
  };

  const starters = useMemo(() => [
    {
      label: t('排查最近失败调用', 'Diagnose recent failures'),
      prompt: t('请查询当前租户最近失败或异常的调用链路，逐条分析失败原因并给出修复建议。', 'List recent failed runs in this tenant, diagnose root causes, and suggest fixes.'),
      mode: 'trace_analysis' as CopilotMode,
    },
    {
      label: t('分析耗时最长的链路', 'Analyze slowest trace'),
      prompt: t('请找出当前租户最近耗时最长的调用，拆解沙箱启动、模型推理和工具执行耗时瓶颈。', 'Find the slowest recent run in this tenant and break down sandbox boot, LLM, and tool latency.'),
      mode: 'trace_analysis' as CopilotMode,
    },
    ...(canManage ? [
      {
        label: t('对话创建新智能体', 'Create an Agent'),
        prompt: t('帮我规划并创建一个新智能体，先告诉我当前租户有哪些可用的模型、技能和工作环境。', 'Help me create a new Agent. First inspect available models, skills, and environments in this tenant.'),
        mode: 'create_agent' as CopilotMode,
      },
      {
        label: t('对话创建 Agent 团队', 'Create an Agent Team'),
        prompt: t('帮我规划并创建一个多 Agent 协作团队，先告诉我当前租户可用的模型、技能和工作环境，并引导我确定专家分工。', 'Help me design and create an Agent Team. First inspect available models, skills, and environments in this tenant.'),
        mode: 'create_team' as CopilotMode,
      },
    ] : []),
  ], [canManage, t]);

  return (
    <Drawer
      open={open}
      width="max-w-2xl"
      bodyClassName="flex min-h-0 flex-1 flex-col overflow-hidden px-5 py-4"
      onClose={onClose}
      title={
        <>
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-indigo-50 text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-400">
            <Sparkles className="h-3.5 w-3.5" />
          </span>
          <span>
            {/[\u4e00-\u9fff]$/.test(brandName.trim())
              ? t('{brand}助手', '{brand} Assistant', { brand: brandName })
              : t('{brand} 助手', '{brand} Assistant', { brand: brandName })}
          </span>
          <Badge mono>{activeTenant}</Badge>
        </>
      }
      subtitle={t('轨迹诊断与 Agent 配置助手', 'Trajectory diagnosis & Agent assistant')}
      headerExtra={
        <div className="flex items-center gap-2">
          {models.length > 0 && (
            <Select
              size="xs"
              searchable={false}
              align="right"
              className="w-36"
              value={modelID}
              onChange={setModelID}
              options={modelOptions}
            />
          )}
          {turns.length > 0 && (
            <Btn size="xs" variant="ghost" aria-label={t('清空对话', 'Clear conversation')} title={t('清空对话', 'Clear conversation')} onClick={handleClear}>
              <Trash2 className="h-3.5 w-3.5" />
            </Btn>
          )}
        </div>
      }
    >
      <div className="flex min-h-0 flex-1 flex-col">
        {context && (context.run_id || context.task_name || context.session_id) && (
          <div className="mb-3 flex flex-wrap items-center gap-1.5 rounded-lg border border-indigo-200/80 bg-indigo-50/60 px-3 py-2 text-[11px] text-indigo-800 dark:border-indigo-500/30 dark:bg-indigo-500/10 dark:text-indigo-200">
            <span className="font-medium">{t('分析上下文', 'Context')}</span>
            {context.task_name && <Badge mono>{context.task_name}</Badge>}
            {context.run_id && <Badge mono>{context.run_id}</Badge>}
            {context.session_id && <Badge mono>{context.session_id}</Badge>}
          </div>
        )}

        <div
          ref={scrollBoxRef}
          onScroll={() => {
            const el = scrollBoxRef.current;
            if (el) stickBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 72;
          }}
          className="min-h-0 flex-1 space-y-4 overflow-y-auto pb-4"
        >
          {!turns.length ? (
            <div className="flex flex-col items-center justify-center gap-4 py-10 text-center">
              <div className="flex h-11 w-11 items-center justify-center rounded-xl border border-indigo-200/80 bg-indigo-50 text-indigo-600 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-400">
                <Sparkles className="h-5 w-5" />
              </div>
              <div className="max-w-md space-y-1">
                <h3 className="text-[14px] font-semibold text-zinc-950 dark:text-zinc-50">
                  {t('运行轨迹诊断与智能体构建', 'Trajectory Diagnosis & Agent Builder')}
                </h3>
                <p className="text-xs leading-relaxed text-zinc-500 dark:text-zinc-400">
                  {t('直接读取当前租户的运行轨迹、网关规则、模型与技能配置，支持根因分析并生成可确认的智能体方案。', 'Reads trajectories, gateway rules, models, and skills in the active tenant to diagnose issues and draft confirmed Agent specs.')}
                </p>
              </div>
              <div className="flex flex-wrap justify-center gap-2">
                {starters.map((s) => (
                  <button
                    key={s.label}
                    type="button"
                    onClick={() => void sendMessage(s.prompt, { mode: s.mode })}
                    className="rounded-lg border border-zinc-200/90 bg-white px-3 py-2 text-xs font-medium text-zinc-700 transition hover:border-indigo-300 hover:bg-indigo-50/50 hover:text-indigo-700 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-200 dark:hover:border-indigo-500/40 dark:hover:text-indigo-300"
                  >
                    {s.label}
                  </button>
                ))}
              </div>
            </div>
          ) : (
            turns.map((m, idx) => (
              <div key={m.id} className={m.role === 'user' ? 'flex justify-end' : 'space-y-2'}>
                {m.role === 'user' ? (
                  <div className="max-w-[85%] rounded-xl rounded-br-sm border border-indigo-200/75 bg-indigo-50/80 px-3.5 py-2 text-[13px] leading-relaxed whitespace-pre-wrap break-words text-zinc-950 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-zinc-50">
                    {m.content}
                  </div>
                ) : (
                  <div className="space-y-2.5 rounded-xl border border-zinc-200/85 bg-white p-3.5 dark:border-zinc-800/90 dark:bg-[#151822]">
                    {(m.steps?.length ?? 0) > 0 && (
                      <details className="rounded-lg border border-zinc-200/80 bg-[#F7F8FB] dark:border-zinc-800 dark:bg-[#12151E]">
                        <summary className="flex cursor-pointer items-center justify-between gap-2 px-3 py-1.5 text-[11.5px] font-medium text-zinc-600 select-none dark:text-zinc-300">
                          <span className="inline-flex items-center gap-1.5">
                            <Wrench className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
                            {t('已执行 {n} 步诊断查询', '{n} diagnostic steps', { n: m.steps!.filter((x) => x.kind === 'tool_call').length || m.steps!.length })}
                          </span>
                        </summary>
                        <div className="space-y-1.5 border-t border-zinc-200/80 p-2.5 dark:border-zinc-800">
                          {m.steps!.map((st, sIdx) => (
                            <div key={sIdx} className="flex items-center justify-between gap-2 text-[11px] text-zinc-600 dark:text-zinc-400">
                              <span className="truncate font-medium">
                                {st.kind === 'thinking' ? t('思考过程', 'Thinking') : st.summary || toolDisplayName(st.tool, lang)}
                              </span>
                              {st.kind === 'tool_result' && (
                                <Badge tone={(st.exit_code ?? 0) === 0 ? 'emerald' : 'amber'}>
                                  {(st.exit_code ?? 0) === 0 ? t('完成', 'Done') : t('异常', 'Error')}
                                </Badge>
                              )}
                            </div>
                          ))}
                        </div>
                      </details>
                    )}

                    {m.content && <MarkdownView content={m.content} onCopy={onCopy} />}

                    {(m.proposals ?? []).map((prop) => (
                      <AgentProposalCard
                        key={prop.proposal_id}
                        proposal={prop}
                        onCreated={onAgentCreated}
                        onOpenAgent={(name) => { onClose(); onOpenAgent(name); }}
                        onNotify={onNotify}
                      />
                    ))}

                    {(m.teamProposals ?? []).map((tprop) => (
                      <TeamProposalCard
                        key={tprop.proposal_id}
                        proposal={tprop}
                        onCreated={(id) => onTeamCreated?.(id)}
                        onOpenTeam={(id) => { onClose(); onOpenTeam?.(id); }}
                        onNotify={onNotify}
                      />
                    ))}

                    {m.error && (
                      <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/30 dark:text-red-300">
                        {m.error}
                      </div>
                    )}

                    {streaming && idx === turns.length - 1 && statusLabel && (
                      <div className="inline-flex items-center gap-2 rounded-md border border-indigo-200/80 bg-indigo-50/80 px-2.5 py-1 text-[11px] font-medium text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300">
                        <Loader2 className="h-3 w-3 animate-spin" />
                        <span>{statusLabel}</span>
                      </div>
                    )}
                  </div>
                )}
              </div>
            ))
          )}
        </div>

        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!streaming && draft.trim()) void sendMessage(draft);
          }}
          className="mt-2 flex shrink-0 items-end gap-2 border-t border-zinc-200/80 pt-3 dark:border-zinc-800"
        >
          <textarea
            ref={composerRef}
            rows={2}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                if (!streaming && draft.trim()) void sendMessage(draft);
              }
            }}
            placeholder={streaming ? (statusLabel || t('正在分析…', 'Analyzing...')) : t('输入问题，例如分析某条运行轨迹耗时，或描述想创建的智能体', 'Ask to diagnose a trajectory or describe an Agent to create')}
            className={`${CLS.input} min-h-[44px] flex-1 resize-none py-2 text-[13px]`}
          />
          {streaming ? (
            <Btn variant="danger" onClick={handleStop}>
              <Square className="h-3.5 w-3.5" /> {t('停止', 'Stop')}
            </Btn>
          ) : (
            <Btn type="submit" variant="primary" disabled={!draft.trim()}>
              <Send className="h-3.5 w-3.5" /> {t('发送', 'Send')}
            </Btn>
          )}
        </form>
      </div>
    </Drawer>
  );
}
