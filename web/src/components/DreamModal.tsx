import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, CheckCircle2, Loader2, Sparkles, XCircle } from 'lucide-react';
import { MarkdownView } from './MarkdownView';
import { Badge, Btn, CLS, Field, Modal, SearchInput, Select, Tabs } from './ui';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, GlobalSessionSummary, MemoryDreamJob, MemoryItem, MemorySourceSession, ModelConfig } from '../types/api';

const EMPTY_SESSIONS: MemorySourceSession[] = [];
const EMPTY_TASKS: AXTask[] = [];
const DREAM_MAX_SESSIONS = 50;
const sessionKey = (s: Pick<MemorySourceSession, 'task_name' | 'session_id'>) => `${s.task_name}::${s.session_id}`;

export function DreamModal({
  open, tasks = EMPTY_TASKS, defaultAgent = '', models, memories, preselectedSessions = EMPTY_SESSIONS, initialJob = null, onClose, onSaved, onNotify,
}: {
  open: boolean;
  tasks?: AXTask[];
  defaultAgent?: string;
  models: ModelConfig[];
  memories: MemoryItem[];
  preselectedSessions?: MemorySourceSession[];
  initialJob?: MemoryDreamJob | null;
  onClose: () => void;
  onSaved: (mem?: MemoryItem) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const [allSessions, setAllSessions] = useState<GlobalSessionSummary[]>([]);
  const [agentSessions, setAgentSessions] = useState<GlobalSessionSummary[] | null>(null);
  const [loadingSessions, setLoadingSessions] = useState(false);
  const [agentFilter, setAgentFilter] = useState('');
  const [search, setSearch] = useState('');
  const [selected, setSelected] = useState<MemorySourceSession[]>([]);
  const [targetMemID, setTargetMemID] = useState('');
  const [modelID, setModelID] = useState('');
  const [template, setTemplate] = useState<'general' | 'preferences' | 'project' | 'sop'>('general');
  const [instruction, setInstruction] = useState('');
  const [memoryName, setMemoryName] = useState('');
  const [autoSave, setAutoSave] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [job, setJob] = useState<MemoryDreamJob | null>(null);
  const [resultTab, setResultTab] = useState<'preview' | 'edit' | 'diff'>('preview');
  const [draftName, setDraftName] = useState('');
  const [draftDesc, setDraftDesc] = useState('');
  const [draftSummary, setDraftSummary] = useState('');
  const [draftContent, setDraftContent] = useState('');
  const [draftInject, setDraftInject] = useState('');
  const [comparison, setComparison] = useState<{ jobID: string; memory: MemoryItem } | null>(null);
  const [loadingBase, setLoadingBase] = useState(false);
  const [savingResult, setSavingResult] = useState(false);

  const onSavedRef = useRef(onSaved);
  const onNotifyRef = useRef(onNotify);
  const preselectedRef = useRef(preselectedSessions);
  const modelsRef = useRef(models);
  onSavedRef.current = onSaved;
  onNotifyRef.current = onNotify;
  preselectedRef.current = preselectedSessions;
  modelsRef.current = models;

  const initialJobID = initialJob?.id || '';
  useEffect(() => {
    if (!open) return;
    let alive = true;
    setSearch('');
    setAgentFilter(defaultAgent || '');
    setAgentSessions(null);
    setSubmitting(false);
    setSavingResult(false);
    setDraftInject('');
    setComparison(null);
    setLoadingBase(false);
    if (initialJob) {
      setJob(initialJob);
      setSelected(initialJob.sessions || []);
      setTargetMemID(initialJob.target_memory_id || '');
      setDraftName(initialJob.result_name || initialJob.memory_name || '');
      setDraftDesc(initialJob.result_description || '');
      setDraftSummary(initialJob.result_summary || '');
      setDraftContent(initialJob.result_content || '');
      setResultTab(initialJob.previous_content ? 'diff' : 'preview');
      return;
    }
    setJob(null);
    setSelected(preselectedRef.current);
    setTargetMemID('');
    const curModels = modelsRef.current;
    const defModel = curModels.find((m) => m.is_default)?.id || curModels[0]?.id || '';
    setModelID(defModel);
    setTemplate('general');
    setInstruction('');
    setMemoryName('');
    setAutoSave(false);
    setLoadingSessions(true);
    hubAPI.listGlobalSessions({ limit: 120 })
      .then((res) => { if (alive) setAllSessions((res.sessions || []).filter((s) => (s.message_count || 0) > 0 || (s.run_count || 0) > 0)); })
      .catch(() => { if (alive) setAllSessions([]); })
      .finally(() => { if (alive) setLoadingSessions(false); });
    return () => { alive = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialJobID, defaultAgent]);

  // Fetch dedicated session list when filtering by a specific Agent so older sessions are not hidden by other Agents.
  useEffect(() => {
    if (!open || initialJobID || !agentFilter) {
      setAgentSessions(null);
      return;
    }
    let alive = true;
    setLoadingSessions(true);
    hubAPI.listGlobalSessions({ task: agentFilter, limit: 100 })
      .then((res) => {
        if (alive) setAgentSessions((res.sessions || []).filter((s) => (s.message_count || 0) > 0 || (s.run_count || 0) > 0));
      })
      .catch(() => { if (alive) setAgentSessions([]); })
      .finally(() => { if (alive) setLoadingSessions(false); });
    return () => { alive = false; };
  }, [open, initialJobID, agentFilter]);

  // Poll async PostgreSQL dream job while pending or running.
  const activeJobID = job?.id || '';
  const activeJobStatus = job?.status || '';
  useEffect(() => {
    if (!open || !activeJobID || !['pending', 'running'].includes(activeJobStatus)) return;
    let alive = true;
    const timer = window.setInterval(async () => {
      try {
        const next = await hubAPI.getDreamJob(activeJobID);
        if (!alive) return;
        setJob(next);
        if (next.status === 'completed') {
          setDraftName(next.result_name || next.memory_name || t('提炼记忆', 'Dreamed Memory'));
          setDraftDesc(next.result_description || '');
          setDraftSummary(next.result_summary || '');
          setDraftContent(next.result_content || '');
          setResultTab(next.previous_content ? 'diff' : 'preview');
          if (next.saved_memory_id) {
            onNotifyRef.current(t('Dreaming 完成并已自动保存记忆', 'Dreaming completed and auto-saved memory'), 'ok');
            onSavedRef.current();
          }
        } else if (next.status === 'failed') {
          onNotifyRef.current(t('Dreaming 提炼失败: {err}', 'Dreaming failed: {err}', { err: next.error_message || 'unknown' }), 'err');
        }
      } catch { /* ignore transient poll error */ }
    }, 1500);
    return () => { alive = false; window.clearInterval(timer); };
  }, [open, activeJobID, activeJobStatus, t]);

  const selectedKeys = useMemo(() => new Set(selected.map(sessionKey)), [selected]);
  const agentOptions = useMemo(() => {
    const counts = new Map<string, number>();
    for (const s of allSessions) counts.set(s.task_name, (counts.get(s.task_name) ?? 0) + 1);
    const names = new Set<string>([...counts.keys(), ...tasks.map((tk) => tk.metadata.name)]);
    if (agentFilter) names.add(agentFilter);
    const sorted = Array.from(names).sort((a, b) => (counts.get(b) ?? 0) - (counts.get(a) ?? 0) || a.localeCompare(b));
    return [
      { value: '', label: t('全部 Agent', 'All Agents') },
      ...sorted.map((name) => {
        const cnt = counts.get(name);
        return { value: name, label: cnt ? `${name} · ${cnt}` : name, searchText: name };
      }),
    ];
  }, [allSessions, tasks, agentFilter, t]);

  const activePool = useMemo(
    () => (agentFilter ? (agentSessions ?? allSessions.filter((s) => s.task_name === agentFilter)) : allSessions),
    [agentFilter, agentSessions, allSessions],
  );

  const filteredSessions = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return activePool;
    return activePool.filter((s) =>
      `${s.title || ''} ${s.task_name} ${s.session_id} ${s.last_prompt || ''} ${s.last_message || ''}`.toLowerCase().includes(q),
    );
  }, [activePool, search]);

  const allFilteredSelected = useMemo(
    () => filteredSessions.length > 0 && filteredSessions.every((s) => selectedKeys.has(sessionKey(s))),
    [filteredSessions, selectedKeys],
  );

  const toggleSelectFiltered = () => {
    if (!filteredSessions.length) return;
    if (allFilteredSelected) {
      const removeSet = new Set(filteredSessions.map(sessionKey));
      setSelected((prev) => prev.filter((x) => !removeSet.has(sessionKey(x))));
      return;
    }
    let truncated = false;
    setSelected((prev) => {
      const seen = new Set(prev.map(sessionKey));
      const next = [...prev];
      for (const s of filteredSessions) {
        const ref: MemorySourceSession = {
          atespace: s.atespace, task_name: s.task_name, session_id: s.session_id, title: s.title,
        };
        const k = sessionKey(ref);
        if (seen.has(k)) continue;
        if (next.length >= DREAM_MAX_SESSIONS) {
          truncated = true;
          break;
        }
        seen.add(k);
        next.push(ref);
      }
      return next;
    });
    if (truncated) {
      onNotify(t('已达单次上限 50 个会话，已自动保留最近 50 个', 'Reached the 50-session limit and kept the latest 50'), 'ok');
    }
  };

  const toggleSession = (s: GlobalSessionSummary) => {
    const ref: MemorySourceSession = {
      atespace: s.atespace, task_name: s.task_name, session_id: s.session_id, title: s.title,
    };
    const k = sessionKey(ref);
    setSelected((prev) => {
      if (prev.some((x) => sessionKey(x) === k)) return prev.filter((x) => sessionKey(x) !== k);
      if (prev.length >= DREAM_MAX_SESSIONS) {
        onNotify(t('单次 Dreaming 最多选择 50 个会话', 'Up to 50 sessions per Dreaming job'), 'err');
        return prev;
      }
      return [...prev, ref];
    });
  };

  const handleStartDream = async () => {
    if (!selected.length) return onNotify(t('请至少选择 1 个会话', 'Please select at least 1 session'), 'err');
    setSubmitting(true);
    try {
      const created = await hubAPI.createDreamJob({
        sessions: selected,
        target_memory_id: targetMemID || undefined,
        model_config_id: modelID || undefined,
        template,
        instruction: instruction.trim() || undefined,
        auto_save: autoSave,
        memory_name: memoryName.trim() || undefined,
      });
      setComparison(null);
      setDraftInject('');
      setJob(created);
      onNotify(t('已提交异步 Dreaming 任务 · {id}', 'Queued async Dreaming job · {id}', { id: created.id }), 'ok');
    } catch (err) {
      onNotify(t('提交 Dreaming 失败: {err}', 'Failed to start Dreaming: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSubmitting(false);
    }
  };

  const targetID = job?.target_memory_id;
  const mergeBase = comparison?.jobID === activeJobID ? comparison.memory : undefined;
  const expectedVersion = mergeBase?.version ?? job?.target_memory_version;
  const compareLatest = async () => {
    if (!targetID) return;
    setLoadingBase(true);
    try {
      const latest = await hubAPI.getMemory(targetID);
      setComparison({ jobID: activeJobID, memory: latest });
      setResultTab('diff');
    } catch {
      onNotify(t('读取最新版本失败，请另存副本。', 'Could not load the latest version. Save a copy instead.'), 'err');
    } finally {
      setLoadingBase(false);
    }
  };

  const handleSaveDraft = async (copy = false) => {
    const merging = Boolean(targetID && !copy);
    if (merging && !expectedVersion) return;
    if (!draftName.trim() || !draftContent.trim()) return onNotify(t('请填写记忆名称和内容', 'Name and content are required'), 'err');
    setSavingResult(true);
    try {
      const saved = await hubAPI.upsertMemory({
        id: merging ? targetID : undefined,
        name: draftName.trim(),
        description: draftDesc.trim(),
        summary: draftSummary.trim(),
        content: draftContent.trim(),
        category: merging ? undefined : job?.template || template,
        inject_mode: draftInject || undefined,
        source_sessions: job?.sessions || selected,
        change_note: job ? `dream:${job.id}` : 'dream',
        expected_version: merging ? expectedVersion : undefined,
      });
      onNotify(t('记忆「{name}」已保存 · v{v}', 'Memory "{name}" saved · v{v}', { name: saved.name, v: saved.version }), 'ok');
      onSaved(saved);
      onClose();
    } catch (err) {
      onNotify(t('保存记忆失败: {err}', 'Failed to save memory: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSavingResult(false);
    }
  };

  const isRunning = Boolean(job && ['pending', 'running'].includes(job.status));
  const isCompleted = job?.status === 'completed';
  const isFailed = job?.status === 'failed';

  const footer = !job ? (
    <>
      <Btn disabled={submitting} onClick={onClose}>{t('取消', 'Cancel')}</Btn>
      <Btn variant="primary" disabled={!selected.length || submitting} onClick={() => void handleStartDream()}>
        {submitting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Sparkles className="h-3.5 w-3.5" />}
        {t('开始 Dreaming · {n} 个会话', 'Start Dreaming · {n} sessions', { n: selected.length })}
      </Btn>
    </>
  ) : isRunning ? (
    <Btn onClick={onClose}>{t('后台继续运行', 'Run in Background')}</Btn>
  ) : isCompleted ? (
    <>
      <Btn disabled={savingResult} onClick={onClose}>{t('关闭', 'Close')}</Btn>
      {!job.saved_memory_id && targetID && (
        <>
          <Btn disabled={savingResult || loadingBase} onClick={() => void compareLatest()}>{t('对比最新版本', 'Compare latest')}</Btn>
          <Btn disabled={savingResult || loadingBase || !draftContent.trim()} onClick={() => void handleSaveDraft(true)}>{t('另存副本', 'Save a copy')}</Btn>
        </>
      )}
      {!job.saved_memory_id && (
        <Btn variant="primary" disabled={savingResult || loadingBase || !draftContent.trim() || Boolean(targetID && (!expectedVersion || (job.error_message && !mergeBase)))} onClick={() => void handleSaveDraft()}>
          {savingResult ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
          {job.target_memory_id ? t('确认更新 v{v}', 'Update v{v}', { v: expectedVersion ?? '?' }) : t('保存到记忆', 'Save to Memories')}
        </Btn>
      )}
    </>
  ) : (
    <>
      <Btn onClick={() => setJob(null)}>{t('重新配置', 'Reconfigure')}</Btn>
      <Btn onClick={onClose}>{t('关闭', 'Close')}</Btn>
    </>
  );

  return (
    <Modal open={open} size="2xl" title={t('Dreaming 提炼记忆', 'Dreaming')} onClose={onClose} footer={footer}>
      {!job ? (
        <div className="space-y-4">
          <div className="rounded-xl border border-violet-200/70 bg-violet-50/50 px-3.5 py-2.5 text-xs text-violet-900 dark:border-violet-500/25 dark:bg-violet-500/10 dark:text-violet-200">
            {t('选择历史会话后，后台将自动整理并提炼为结构化 Markdown 记忆，可按需挂载到任意会话。',
              'Select historical sessions to consolidate and distill into a structured Markdown memory for any session.')}
          </div>

          <Field label={t('选择历史会话 · {n}/50', 'Select Sessions · {n}/50', { n: selected.length })}>
            <div className="space-y-2">
              <div className="flex flex-wrap items-center gap-2">
                <div className="w-52 shrink-0">
                  <Select
                    ariaLabel={t('按 Agent 筛选', 'Filter by Agent')}
                    value={agentFilter}
                    onChange={setAgentFilter}
                    options={agentOptions}
                  />
                </div>
                <SearchInput value={search} onChange={setSearch} placeholder={t('搜索会话标题或消息内容', 'Search session title or message')} className="min-w-[180px] flex-1" />
                <Btn size="sm" disabled={loadingSessions || filteredSessions.length === 0} onClick={toggleSelectFiltered}>
                  <Check className="h-3.5 w-3.5" />
                  {allFilteredSelected
                    ? (agentFilter ? t('取消全选该 Agent', 'Deselect Agent') : t('取消全选当前', 'Deselect Listed'))
                    : (agentFilter ? t('全选该 Agent · {n}', 'Select All · {n}', { n: filteredSessions.length }) : t('全选当前 · {n}', 'Select Listed · {n}', { n: filteredSessions.length }))}
                </Btn>
                {selected.length > 0 && (
                  <Btn size="sm" variant="ghost" onClick={() => setSelected([])}>
                    {t('清空已选', 'Clear')}
                  </Btn>
                )}
              </div>
              <div className="max-h-52 space-y-1.5 overflow-y-auto rounded-xl border border-zinc-200 bg-[#F7F8FB] p-2 dark:border-zinc-800 dark:bg-[#0D1017]">
                {loadingSessions ? (
                  <div className="flex items-center justify-center gap-2 py-8 text-xs text-zinc-500 dark:text-zinc-400">
                    <Loader2 className="h-3.5 w-3.5 animate-spin text-indigo-500" /> {t('加载会话列表…', 'Loading sessions...')}
                  </div>
                ) : filteredSessions.length === 0 ? (
                  <p className="py-6 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('暂无包含对话记录的历史会话', 'No sessions with messages found')}</p>
                ) : (
                  filteredSessions.map((s) => {
                    const checked = selectedKeys.has(sessionKey(s));
                    return (
                      <button
                        key={sessionKey(s)}
                        type="button"
                        onClick={() => toggleSession(s)}
                        className={`flex w-full items-start gap-2.5 rounded-lg border px-3 py-2 text-left transition ${
                          checked
                            ? 'border-indigo-400 bg-indigo-50/80 dark:border-indigo-500/60 dark:bg-indigo-500/15'
                            : 'border-zinc-200/80 bg-white hover:border-zinc-300 dark:border-zinc-800 dark:bg-[#151822] dark:hover:border-zinc-700'
                        }`}
                      >
                        <span className={`mt-0.5 grid h-4 w-4 shrink-0 place-items-center rounded border ${checked ? 'border-indigo-600 bg-indigo-600 text-white' : 'border-zinc-300 dark:border-zinc-600'}`}>
                          {checked && <Check className="h-2.5 w-2.5" />}
                        </span>
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="truncate text-xs font-medium text-zinc-900 dark:text-zinc-100">{s.title || s.last_prompt || s.session_id}</span>
                            <Badge mono>{s.task_name}</Badge>
                            <span className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('{n} 条消息', '{n} msgs', { n: s.message_count })}</span>
                          </div>
                          {s.last_message && <p className="mt-0.5 truncate text-[11px] text-zinc-500 dark:text-zinc-400">{s.last_message}</p>}
                        </div>
                        <span className="shrink-0 text-[11px] text-zinc-500 dark:text-zinc-400">{formatTime(s.last_updated_at)}</span>
                      </button>
                    );
                  })
                )}
              </div>
            </div>
          </Field>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('输出目标', 'Target Memory')}>
              <Select
                value={targetMemID}
                onChange={setTargetMemID}
                options={[
                  { value: '', label: t('新建一份记忆文档', 'Create a new memory document') },
                  ...memories.map((m) => ({ value: m.id, label: t('增量融合到：{name} · v{v}', 'Merge into: {name} · v{v}', { name: m.name, v: m.version }) })),
                ]}
              />
            </Field>
            <Field label={t('提炼模型', 'Dreaming Model')}>
              <Select
                value={modelID}
                onChange={setModelID}
                options={[
                  { value: '', label: t('使用平台默认模型', 'Use platform default model') },
                  ...models.map((m) => ({ value: m.id, label: `${m.name} · ${m.model_id}`, searchText: `${m.name} ${m.model_id}` })),
                ]}
              />
            </Field>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('提炼视角模板', 'Consolidation Focus')}>
              <Select
                value={template}
                onChange={setTemplate}
                searchable={false}
                options={[
                  { value: 'general', label: t('通用经验与事实', 'General Knowledge & Facts') },
                  { value: 'preferences', label: t('用户偏好与约束', 'User Preferences & Constraints') },
                  { value: 'project', label: t('项目架构与代码规范', 'Project Architecture & Guidelines') },
                  { value: 'sop', label: t('操作流程与排障 SOP', 'Operations & Troubleshooting SOP') },
                ]}
              />
            </Field>
            <Field label={t('记忆标题', 'Memory Name')}>
              <input value={memoryName} onChange={(e) => setMemoryName(e.target.value)} placeholder={t('留空由模型自动命名', 'Auto-generated if empty')} className={CLS.input} />
            </Field>
          </div>

          <Field label={t('自定义提炼要求', 'Custom Instruction')}>
            <textarea rows={2} value={instruction} onChange={(e) => setInstruction(e.target.value)} placeholder={t('例如：重点保留接口约定和排障命令，忽略前端样式讨论', 'e.g. Keep API contracts and debug commands, ignore CSS tweaks')} className={CLS.input} />
          </Field>

          <label className="flex cursor-pointer items-center gap-2 text-xs text-zinc-600 dark:text-zinc-300">
            <input type="checkbox" checked={autoSave} onChange={(e) => setAutoSave(e.target.checked)} className="rounded border-zinc-300 accent-indigo-600 dark:border-zinc-600 dark:accent-indigo-400" />
            {t('提炼完成后自动保存', 'Auto-save when completed')}
          </label>
        </div>
      ) : isRunning ? (
        <div className="flex flex-col items-center justify-center gap-3 py-14 text-center">
          <Loader2 className="h-8 w-8 animate-spin text-indigo-500" />
          <div className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
            {job.status === 'pending' ? t('任务已进入异步队列，等待 Dreaming 执行…', 'Queued for async Dreaming...') : t('正在执行 Dreaming 提炼与记忆整合…', 'Dreaming and consolidating session memories...')}
          </div>
          <p className="max-w-md text-xs text-zinc-500 dark:text-zinc-400">
            {t('任务 ID：{id} · 已选 {n} 个会话。可以关闭弹窗，稍后在「Dreaming 任务记录」查看结果。',
              'Job ID: {id} · {n} sessions. You can close this dialog and inspect the result later under Dreaming Jobs.',
              { id: job.id, n: job.sessions?.length || 0 })}
          </p>
        </div>
      ) : isFailed ? (
        <div className="flex flex-col items-center justify-center gap-3 py-12 text-center">
          <XCircle className="h-8 w-8 text-red-500" />
          <div className="text-sm font-semibold text-red-600 dark:text-red-400">{t('Dreaming 提炼失败', 'Dreaming Failed')}</div>
          <p className="max-w-lg rounded-xl border border-red-200 bg-red-50 px-4 py-2.5 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/50 dark:text-red-300">{job.error_message}</p>
        </div>
      ) : (
        <div className="space-y-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-emerald-200/80 bg-emerald-50/70 px-3.5 py-2 text-xs text-emerald-800 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300">
            <span className="flex items-center gap-1.5 font-medium">
              <CheckCircle2 className="h-4 w-4" />
              {job.saved_memory_id
                ? t('Dreaming 提炼完成，已自动保存记忆 · {id}', 'Dreaming completed and saved memory · {id}', { id: job.saved_memory_id })
                : t('Dreaming 提炼完成，请确认或微调后保存。', 'Dreaming completed. Review or edit before saving.')}
            </span>
            {(job.input_tokens || job.output_tokens) ? (
              <span className="font-mono text-[11px] opacity-80">Tokens: {job.input_tokens || 0} in / {job.output_tokens || 0} out</span>
            ) : null}
          </div>

          {job.error_message && (
            <div className="rounded-xl border border-amber-200 bg-amber-50 px-3.5 py-2 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300">
              {job.error_message}
            </div>
          )}

          {!job.saved_memory_id && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Field label={t('记忆名称', 'Name')} className="sm:col-span-2">
                <input value={draftName} onChange={(e) => setDraftName(e.target.value)} className={CLS.input} />
              </Field>
              <Field label={t('注入方式', 'Inject Mode')}>
                <Select
                  value={draftInject}
                  onChange={setDraftInject}
                  searchable={false}
                  options={[
                    { value: '', label: targetID ? t('保留原设置', 'Keep existing mode') : t('使用默认设置', 'Use default mode') },
                    { value: 'auto', label: t('智能挂载', 'Auto') },
                    { value: 'inline', label: t('优先内联，超出预算按需读取', 'Prefer inline, load on demand above the limit') },
                    { value: 'on_demand', label: t('按需读取', 'On-demand') },
                  ]}
                />
              </Field>
            </div>
          )}

          <div className="flex items-center justify-between">
            <Tabs
              value={resultTab}
              onChange={setResultTab}
              items={[
                { id: 'preview', label: t('Markdown 预览', 'Preview') },
                ...(!job.saved_memory_id ? [{ id: 'edit' as const, label: t('编辑正文', 'Edit Markdown') }] : []),
                ...(job.previous_content || mergeBase ? [{ id: 'diff' as const, label: t('新旧对比', 'Compare Old vs New') }] : []),
              ]}
            />
          </div>

          {resultTab === 'preview' && (
            <div className="max-h-96 overflow-y-auto rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-[#0D1017]">
              <MarkdownView content={draftContent} />
            </div>
          )}
          {resultTab === 'edit' && (
            <textarea rows={14} value={draftContent} onChange={(e) => setDraftContent(e.target.value)} className={`${CLS.input} font-mono text-xs`} />
          )}
          {resultTab === 'diff' && (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div className="rounded-xl border border-zinc-200 bg-[#F7F8FB] p-3 dark:border-zinc-800 dark:bg-[#0D1017]">
                <div className="mb-2 text-[11px] font-semibold text-zinc-500 dark:text-zinc-400">{mergeBase ? t('最新版本 v{v}，请将需要保留的修改复制到草稿', 'Latest v{v}. Copy changes you want to keep into the draft.', { v: mergeBase.version }) : t('合并前', 'Before Merge')}</div>
                <pre className="max-h-80 overflow-y-auto font-mono text-[11.5px] whitespace-pre-wrap text-zinc-600 dark:text-zinc-400">{mergeBase?.content ?? job.previous_content}</pre>
              </div>
              <div className="rounded-xl border border-emerald-200 bg-emerald-50/40 p-3 dark:border-emerald-500/30 dark:bg-emerald-950/20">
                <div className="mb-2 text-[11px] font-semibold text-emerald-700 dark:text-emerald-300">{t('Dreaming 合并后', 'After Dreaming')}</div>
                <pre className="max-h-80 overflow-y-auto font-mono text-[11.5px] whitespace-pre-wrap text-zinc-800 dark:text-zinc-200">{draftContent}</pre>
              </div>
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}
