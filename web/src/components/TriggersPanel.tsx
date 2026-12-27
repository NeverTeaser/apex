import { useCallback, useEffect, useState } from 'react';
import { Clock, Copy, Pencil, Play, Plus, RefreshCw, Trash2, Webhook as WebhookIcon, Zap } from 'lucide-react';
import { hubAPI, isSystemWorkspace } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, AXWorkspace, AgentTrigger, TriggerDelivery } from '../types/api';
import { useConfirm } from './ConfirmDialog';
import { Badge, Btn, CLS, Field, Modal, Select } from './ui';

const EMPTY_FORM = {
  id: '' as string,
  name: '',
  kind: 'cron' as string,
  taskName: '',
  workspaceName: '',
  sessionPolicy: 'per_run' as string,
  fixedSessionID: '',
  cronExpr: '0 9 * * *',
  timezone: 'Asia/Shanghai',
  promptTemplate: '请执行定时巡检并输出简要报告。',
  secret: '',
  enabled: true,
};

export function TriggersPanel({ tasks, workspaces, canManage, onCopy, onNotify }: {
  tasks: AXTask[];
  workspaces: AXWorkspace[];
  canManage: boolean;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const [triggers, setTriggers] = useState<AgentTrigger[]>([]);
  const [deliveries, setDeliveries] = useState<TriggerDelivery[]>([]);
  const [loading, setLoading] = useState(false);
  const [firingID, setFiringID] = useState<string | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [f, setF] = useState(EMPTY_FORM);
  const [createdSecret, setCreatedSecret] = useState<{ name: string; hookURL: string; secret: string } | null>(null);

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [trRes, dlvRes] = await Promise.all([hubAPI.listTriggers(), hubAPI.listTriggerDeliveries(50)]);
      setTriggers(trRes.triggers || []);
      setDeliveries(dlvRes.deliveries || []);
    } catch (err) {
      onNotify(t('加载触发器失败: {err}', 'Failed to load triggers: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setLoading(false);
    }
  }, [onNotify, t]);

  useEffect(() => { void loadAll(); }, [loadAll]);

  const openModal = (item?: AgentTrigger) => {
    if (item) {
      setF({
        id: item.id,
        name: item.name,
        kind: item.kind,
        taskName: item.task_name,
        workspaceName: item.workspace_name || '',
        sessionPolicy: item.session_policy || 'per_run',
        fixedSessionID: item.fixed_session_id || '',
        cronExpr: item.cron_expr || '0 9 * * *',
        timezone: item.timezone || 'Asia/Shanghai',
        promptTemplate: item.prompt_template || '',
        secret: '',
        enabled: item.enabled,
      });
    } else {
      setF({ ...EMPTY_FORM, taskName: tasks[0]?.metadata.name || '' });
    }
    setModalOpen(true);
  };

  const handleSave = async () => {
    if (!f.name.trim() || !f.taskName.trim()) {
      return onNotify(t('请填写触发器名称和目标 Agent', 'Please enter trigger name and target Agent'), 'err');
    }
    setSaving(true);
    try {
      const saved = await hubAPI.upsertTrigger({
        ...(f.id ? { id: f.id } : {}),
        name: f.name.trim(),
        kind: f.kind,
        task_name: f.taskName.trim(),
        workspace_name: f.workspaceName.trim(),
        session_policy: f.sessionPolicy,
        fixed_session_id: f.fixedSessionID.trim(),
        cron_expr: f.kind === 'cron' ? f.cronExpr.trim() : '',
        timezone: f.timezone.trim() || 'UTC',
        prompt_template: f.promptTemplate.trim(),
        ...(f.secret.trim() ? { secret: f.secret.trim() } : {}),
        enabled: f.enabled,
      });
      if (saved.generated_secret) {
        setCreatedSecret({ name: saved.name, hookURL: fullHookURL(saved.hook_url), secret: saved.generated_secret });
      }
      onNotify(f.id ? t('触发器已更新', 'Trigger updated') : t('触发器已创建', 'Trigger created'), 'ok');
      setModalOpen(false);
      void loadAll();
    } catch (err) {
      onNotify(t('保存失败: {err}', 'Failed to save: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSaving(false);
    }
  };

  const handleFire = async (item: AgentTrigger) => {
    setFiringID(item.id);
    try {
      const res = await hubAPI.fireTrigger(item.id, 'manual.test');
      onNotify(t('已触发异步执行：{run}', 'Triggered async run: {run}', { run: res.run_id || res.delivery_id }), 'ok');
      void loadAll();
    } catch (err) {
      onNotify(t('触发失败: {err}', 'Fire failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setFiringID(null);
    }
  };

  const handleDelete = async (item: AgentTrigger) => {
    if (!(await confirm({
      title: t('删除触发器「{name}」？', 'Delete trigger "{name}"?', { name: item.name }),
      description: t('删除后定时调度和入站 Webhook 将立即停止。', 'Scheduled runs and inbound webhook callbacks will stop immediately.'),
      confirmText: t('确认删除', 'Delete'),
      danger: true,
    }))) return;
    try {
      await hubAPI.deleteTrigger(item.id);
      onNotify(t('触发器已删除', 'Trigger deleted'), 'ok');
      void loadAll();
    } catch (err) {
      onNotify(t('删除失败: {err}', 'Failed to delete: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const kindOptions = [
    { value: 'cron', label: t('定时 Cron 调度', 'Cron Schedule') },
    { value: 'webhook', label: t('通用 Webhook', 'Generic Webhook') },
    { value: 'github', label: 'GitHub Webhook' },
    { value: 'gitlab', label: 'GitLab Webhook' },
    { value: 'feishu', label: t('飞书事件回调', 'Feishu Bot Event') },
    { value: 'slack', label: 'Slack Event' },
    { value: 'dingtalk', label: t('钉钉事件回调', 'DingTalk Event') },
  ];

  const fullHookURL = (path?: string) => (path ? `${window.location.origin}/platform${path}` : '');

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="text-xs text-zinc-500 dark:text-zinc-400">
          {t('支持定时 Cron、GitHub/GitLab 事件和飞书/Slack 回调自动拉起 Agent 异步执行任务。', 'Trigger async Agent runs automatically from Cron schedules, Git events, webhooks, or IM channels.')}
        </div>
        <div className="flex items-center gap-2">
          <Btn disabled={loading} onClick={() => void loadAll()}><RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}</Btn>
          {canManage && <Btn variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" /> {t('新建触发器', 'New Trigger')}</Btn>}
        </div>
      </div>

      {createdSecret && (
        <div className="rounded-xl border border-amber-200 bg-amber-50/80 p-3.5 text-xs dark:border-amber-500/30 dark:bg-amber-950/30">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-semibold text-amber-900 dark:text-amber-200">
              {t('已为「{name}」自动生成验签密钥，请立即保存，关闭后不再显示。', 'Generated verification secret for "{name}". Save it now; it will not be shown again.', { name: createdSecret.name })}
            </span>
            <Btn size="xs" onClick={() => setCreatedSecret(null)}>{t('知道了', 'Dismiss')}</Btn>
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-2 font-mono text-[11px]">
            <code className="rounded bg-white px-2 py-1 text-zinc-800 dark:bg-[#0D1017] dark:text-zinc-100">{createdSecret.secret}</code>
            <Btn size="xs" variant="soft" onClick={() => onCopy(createdSecret.secret)}><Copy className="h-3 w-3" /> {t('复制密钥', 'Copy Secret')}</Btn>
            {createdSecret.hookURL && (
              <Btn size="xs" onClick={() => onCopy(createdSecret.hookURL)}><Copy className="h-3 w-3" /> {t('复制回调地址', 'Copy Hook URL')}</Btn>
            )}
          </div>
        </div>
      )}

      {!triggers.length ? (
        <div className="rounded-xl border border-dashed border-zinc-200 bg-white py-14 text-center text-xs text-zinc-500 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-400">
          {t('暂无入站触发器，点击右上角创建第一个定时或事件触发规则。', 'No inbound triggers yet. Click New Trigger to create a Cron or webhook automation.')}
        </div>
      ) : (
        <div className="divide-y divide-zinc-100 overflow-hidden rounded-xl border border-zinc-200/80 bg-white dark:divide-zinc-800/60 dark:border-zinc-800/80 dark:bg-[#151822]">
          {triggers.map((item) => (
            <div key={item.id} className="flex flex-col gap-3 px-5 py-4 transition-colors hover:bg-zinc-50/90 sm:flex-row sm:items-center sm:justify-between dark:hover:bg-zinc-800/35">
              <div className="min-w-0 flex-1 space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  {item.kind === 'cron' ? <Clock className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" /> : <Zap className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />}
                  <span className="truncate text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">{item.name}</span>
                  <Badge tone={item.enabled ? 'emerald' : 'slate'}>{item.enabled ? t('已启用', 'Enabled') : t('已暂停', 'Paused')}</Badge>
                  <Badge tone="slate" mono>{item.kind}</Badge>
                  <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                    Agent: {item.task_name}{item.workspace_name ? ` · ${item.workspace_name}` : ''} · {item.session_policy}
                  </span>
                </div>
                {item.kind === 'cron' ? (
                  <div className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                    {item.cron_expr} · {item.timezone || 'UTC'}
                    {item.next_run_at && <span className="ml-2 text-zinc-500 dark:text-zinc-400">→ {formatTime(item.next_run_at, lang)}</span>}
                  </div>
                ) : item.hook_url ? (
                  <div className="flex items-center gap-2 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
                    <span className="max-w-xl truncate">{fullHookURL(item.hook_url)}</span>
                    <button type="button" onClick={() => onCopy(fullHookURL(item.hook_url))} className="shrink-0 text-zinc-400 hover:text-zinc-800 dark:hover:text-zinc-200">
                      <Copy className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ) : null}
                {item.last_run_at && (
                  <div className="text-[11px] text-zinc-500 dark:text-zinc-400">
                    {t('最近执行', 'Last run')}: {formatTime(item.last_run_at, lang)} · <span className="font-mono">{item.last_status || '-'}</span>
                  </div>
                )}
              </div>
              {canManage && (
                <div className="flex shrink-0 items-center gap-1">
                  <Btn variant="ghost" size="xs" disabled={firingID === item.id} onClick={() => void handleFire(item)}>
                    <Play className="h-3 w-3" /> {firingID === item.id ? t('触发中...', 'Firing...') : t('立即试跑', 'Run Now')}
                  </Btn>
                  <Btn variant="ghost" size="xs" onClick={() => openModal(item)}><Pencil className="h-3 w-3" /> {t('编辑', 'Edit')}</Btn>
                  <Btn variant="ghost" size="icon" className="hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400" onClick={() => void handleDelete(item)}><Trash2 className="h-3.5 w-3.5" /></Btn>
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      <div className="space-y-3 rounded-xl border border-zinc-200/80 bg-white p-5 dark:border-zinc-800/80 dark:bg-[#151822]">
        <div className="flex items-center justify-between">
          <span className="flex items-center gap-1.5 text-[13.5px] font-semibold text-zinc-900 dark:text-zinc-100">
            <WebhookIcon className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" /> {t('最近触发记录', 'Recent Trigger Deliveries')}
          </span>
          <Badge>{deliveries.length}</Badge>
        </div>
        {!deliveries.length ? (
          <div className="py-8 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('暂无触发记录', 'No trigger deliveries yet')}</div>
        ) : (
          <div className="divide-y divide-zinc-100 border-t border-zinc-200/70 text-xs dark:divide-zinc-800/60 dark:border-zinc-800/80">
            {deliveries.slice(0, 20).map((d) => (
              <div key={d.id} className="flex flex-wrap items-center justify-between gap-2 py-2.5">
                <div className="flex min-w-0 items-center gap-2">
                  <Badge tone={d.status === 'triggered' ? 'emerald' : 'red'}>{d.status}</Badge>
                  <Badge mono>{d.kind}</Badge>
                  <span className="truncate font-mono text-[11px] text-zinc-700 dark:text-zinc-200">{d.event_summary || d.trigger_id}</span>
                  {d.run_id && <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{d.run_id}</span>}
                </div>
                <div className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{formatTime(d.created_at, lang)}</div>
              </div>
            ))}
          </div>
        )}
      </div>

      <Modal
        open={modalOpen}
        size="lg"
        title={f.id ? t('编辑触发器', 'Edit Trigger') : t('新建入站触发器', 'New Inbound Trigger')}
        onClose={() => setModalOpen(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Btn onClick={() => setModalOpen(false)}>{t('取消', 'Cancel')}</Btn>
            <Btn variant="primary" disabled={saving} onClick={() => void handleSave()}>{saving ? t('保存中...', 'Saving...') : t('保存', 'Save')}</Btn>
          </div>
        }
      >
        <div className="space-y-3">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('触发器名称', 'Trigger Name')}>
              <input value={f.name} onChange={(e) => setF((p) => ({ ...p, name: e.target.value }))} placeholder={t('例如：每日巡检 / PR 自动审查', 'e.g. Daily Check / PR Review')} className={CLS.input} />
            </Field>
            <Field label={t('触发类型', 'Trigger Kind')}>
              <Select value={f.kind} searchable={false} onChange={(kind) => setF((p) => ({ ...p, kind }))} options={kindOptions} />
            </Field>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('目标 Agent', 'Target Agent')}>
              <Select
                value={f.taskName}
                onChange={(taskName) => setF((p) => ({ ...p, taskName }))}
                options={tasks.map((tk) => ({ value: tk.metadata.name, label: tk.metadata.name }))}
              />
            </Field>
            <Field label={t('工作环境', 'Environment')}>
              <Select
                value={f.workspaceName}
                onChange={(workspaceName) => setF((p) => ({ ...p, workspaceName }))}
                options={[
                  { value: '', label: t('跟随 Agent 默认环境', 'Use Agent Default') },
                  ...workspaces.filter((w) => !isSystemWorkspace(w.metadata.name)).map((w) => ({ value: w.metadata.name, label: w.metadata.name })),
                ]}
              />
            </Field>
          </div>
          {f.kind === 'cron' ? (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('Cron 表达式', 'Cron Expression')}>
                <input value={f.cronExpr} onChange={(e) => setF((p) => ({ ...p, cronExpr: e.target.value }))} placeholder="0 9 * * * / @every 30m" className={`${CLS.input} font-mono`} />
              </Field>
              <Field label={t('时区', 'Timezone')}>
                <input value={f.timezone} onChange={(e) => setF((p) => ({ ...p, timezone: e.target.value }))} placeholder="Asia/Shanghai" className={`${CLS.input} font-mono`} />
              </Field>
            </div>
          ) : (
            <Field label={t('验签密钥', 'Verification Secret')}>
              <input type="password" value={f.secret} onChange={(e) => setF((p) => ({ ...p, secret: e.target.value }))} placeholder={f.id ? t('留空保持原密钥不变', 'Leave empty to keep existing secret') : t('留空自动生成随机密钥', 'Auto-generated if empty')} className={CLS.input} />
            </Field>
          )}
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('会话分配策略', 'Session Policy')}>
              <Select
                value={f.sessionPolicy}
                searchable={false}
                onChange={(sessionPolicy) => setF((p) => ({ ...p, sessionPolicy }))}
                options={[
                  { value: 'per_run', label: t('每次触发新建独立会话', 'New session per run') },
                  { value: 'per_thread', label: t('按 PR / 群聊线程复用会话', 'Reuse per PR / thread') },
                  { value: 'fixed', label: t('固定会话持续累积上下文', 'Fixed session') },
                ]}
              />
            </Field>
            {f.sessionPolicy === 'fixed' && (
              <Field label={t('固定会话 ID', 'Fixed Session ID')}>
                <input value={f.fixedSessionID} onChange={(e) => setF((p) => ({ ...p, fixedSessionID: e.target.value }))} placeholder="daily-ops" className={`${CLS.input} font-mono`} />
              </Field>
            )}
          </div>
          <Field label={t('任务提示词模板', 'Prompt Template')}>
            <textarea rows={4} value={f.promptTemplate} onChange={(e) => setF((p) => ({ ...p, promptTemplate: e.target.value }))} placeholder={t('支持 {{event}}、{{repo}}、{{branch}}、{{title}}、{{text}}、{{payload}}', 'Supports {{event}}, {{repo}}, {{branch}}, {{title}}, {{text}}, {{payload}}')} className={`${CLS.textarea} font-mono`} />
          </Field>
        </div>
      </Modal>
    </div>
  );
}
