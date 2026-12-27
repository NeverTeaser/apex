import { useCallback, useEffect, useMemo, useState } from 'react';
import { ArrowDown, ArrowUp, Bell, CheckCircle2, Pencil, Plus, RefreshCw, Send, ShieldCheck, Trash2, XCircle, Zap } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, AXWorkspace, Webhook, WebhookDelivery } from '../types/api';
import { useConfirm } from '../components/ConfirmDialog';
import { TriggersPanel } from '../components/TriggersPanel';
import { Badge, Btn, CLS, EmptyState, Field, Modal, PageHeader, Select, Tabs, toggleItem } from '../components/ui';

const DEF_EVENTS = ['run.completed', 'run.failed', 'run.canceled', 'approval.requested'] as const;
const EMPTY_FORM = { id: undefined as string | undefined, name: '', taskName: '*', url: '', secret: '', events: [...DEF_EVENTS] as string[], enabled: true };

export function WebhooksPage({ tasks, workspaces = [], canManage, onCopy, onNotify }: {
  tasks: AXTask[]; workspaces?: AXWorkspace[]; canManage: boolean; onCopy?: (text: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const [activeTab, setActiveTab] = useState<'triggers' | 'outbound'>('triggers');
  const [webhooks, setWebhooks] = useState<Webhook[]>([]);
  const [deliveries, setDeliveries] = useState<WebhookDelivery[]>([]);
  const [deliverySortDesc, setDeliverySortDesc] = useState(true);
  const [loading, setLoading] = useState(false);
  const [testingID, setTestingID] = useState<string | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [f, setF] = useState(EMPTY_FORM);
  const [saving, setSaving] = useState(false);

  const eventOptions: ReadonlyArray<readonly [string, string]> = [
    ['run.completed', t('执行成功', 'Run Completed')],
    ['run.failed', t('执行失败', 'Run Failed')],
    ['run.canceled', t('任务取消', 'Run Canceled')],
    ['approval.requested', t('人工审批请求', 'Approval Requested')],
  ];
  const eventLabel = Object.fromEntries(eventOptions) as Record<string, string>;
  const deliveryEventLabel: Record<string, string> = {
    ...eventLabel,
    'webhook.ping': t('连通性测试', 'Test Ping'),
  };
  const sortedDeliveries = useMemo(() => {
    const parseTs = (iso?: string) => (iso ? Date.parse(iso) || 0 : 0);
    return [...deliveries].sort((a, b) => {
      const diff = parseTs(a.created_at) - parseTs(b.created_at);
      return deliverySortDesc ? -diff : diff;
    });
  }, [deliveries, deliverySortDesc]);

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [whRes, dlvRes] = await Promise.all([hubAPI.listWebhooks(), hubAPI.listWebhookDeliveries(50)]);
      const list = whRes.webhooks || [];
      setWebhooks(list);
      setDeliveries(dlvRes.deliveries || []);
    } catch (err) {
      onNotify(t('加载回调配置失败: {err}', 'Failed to load webhooks: {err}', { err: (err as Error).message }), 'err');
    } finally { setLoading(false); }
  }, [onNotify, t]);

  useEffect(() => { void loadAll(); }, [loadAll]);

  const openModal = (w?: Webhook) => {
    setF(w ? { id: w.id, name: w.name, taskName: w.task_name || '*', url: w.url, secret: '', events: w.events?.length ? w.events : [...DEF_EVENTS], enabled: w.enabled } : EMPTY_FORM);
    setModalOpen(true);
  };

  const handleSave = async () => {
    if (!f.name.trim() || !f.url.trim()) return onNotify(t('请填写回调名称与回调地址', 'Please enter a webhook name and URL'), 'err');
    if (!f.events.length) return onNotify(t('请至少选择一个触发事件', 'Please select at least one trigger event'), 'err');
    setSaving(true);
    try {
      await hubAPI.upsertWebhook({
        ...(f.id ? { id: f.id } : {}), name: f.name.trim(), task_name: f.taskName.trim() || '*', url: f.url.trim(),
        ...(f.secret.trim() || !f.id ? { secret: f.secret.trim() } : {}), events: f.events, enabled: f.enabled,
      });
      onNotify(f.id ? t('回调配置已更新', 'Webhook updated') : t('回调配置已创建', 'Webhook created'), 'ok');
      setModalOpen(false); void loadAll();
    } catch (err) { onNotify(t('保存失败: {err}', 'Failed to save: {err}', { err: (err as Error).message }), 'err'); }
    finally { setSaving(false); }
  };

  const toggleEnabled = async (w: Webhook) => {
    try {
      await hubAPI.upsertWebhook({ id: w.id, name: w.name, task_name: w.task_name, url: w.url, events: w.events, enabled: !w.enabled });
      onNotify(w.enabled ? t('已暂停回调「{name}」', 'Paused webhook "{name}"', { name: w.name }) : t('已启用回调「{name}」', 'Enabled webhook "{name}"', { name: w.name }), 'ok');
      void loadAll();
    } catch (err) { onNotify(t('切换状态失败: {err}', 'Failed to toggle status: {err}', { err: (err as Error).message }), 'err'); }
  };

  const handleTest = async (w: Webhook) => {
    setTestingID(w.id);
    try {
      const d = await hubAPI.testWebhook(w.id);
      onNotify(
        d.status === 'succeeded'
          ? t('测试推送成功：HTTP {status} · {ms}ms', 'Test delivery succeeded: HTTP {status} · {ms}ms', { status: d.http_status, ms: d.duration_ms })
          : t('测试推送失败：{err}', 'Test delivery failed: {err}', { err: d.error_message || `HTTP ${d.http_status}` }),
        d.status === 'succeeded' ? 'ok' : 'err',
      );
      void loadAll();
    } catch (err) { onNotify(t('测试推送失败: {err}', 'Test delivery failed: {err}', { err: (err as Error).message }), 'err'); }
    finally { setTestingID(null); }
  };

  const handleDelete = async (w: Webhook) => {
    if (!(await confirm({
      title: t('删除回调「{name}」？', 'Delete webhook "{name}"?', { name: w.name }),
      description: t('删除后该地址将不再接收任务完成通知。', 'This endpoint will no longer receive run notifications after deletion.'),
      confirmText: t('确认删除', 'Confirm Delete'),
      danger: true,
    }))) return;
    try { await hubAPI.deleteWebhook(w.id); onNotify(t('回调配置已删除', 'Webhook deleted'), 'ok'); void loadAll(); }
    catch (err) { onNotify(t('删除失败: {err}', 'Failed to delete: {err}', { err: (err as Error).message }), 'err'); }
  };

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <PageHeader
        title={t('自动化与回调', 'Automations & Webhooks')}
        icon={<Bell className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />}
        actions={activeTab === 'outbound' ? (
          <>
            <Btn disabled={loading} onClick={() => void loadAll()}><RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}</Btn>
            {canManage && webhooks.length > 0 && <Btn variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" /> {t('新增回调', 'Add Webhook')}</Btn>}
          </>
        ) : undefined}
        tabs={(
          <Tabs
            variant="underline"
            value={activeTab}
            onChange={setActiveTab}
            items={[
              { id: 'triggers', label: t('入站触发器', 'Triggers'), icon: Zap },
              { id: 'outbound', label: t('出站回调', 'Webhooks'), badge: webhooks.length || undefined, icon: Bell },
            ]}
          />
        )}
      />
      {activeTab === 'triggers' ? (
        <div className="flex-1 overflow-y-auto px-5 py-6 sm:px-7">
          <div className="mx-auto w-full max-w-[1440px]">
          <TriggersPanel
            tasks={tasks}
            workspaces={workspaces}
            canManage={canManage}
            onCopy={onCopy || ((txt) => { void navigator.clipboard?.writeText(txt); onNotify(t('已复制', 'Copied'), 'ok'); })}
            onNotify={onNotify}
          />
          </div>
        </div>
      ) : (
        <>
      <div className="flex-1 overflow-y-auto px-5 py-6 sm:px-7">
        <div className="mx-auto w-full max-w-[1440px] space-y-6">
        <div className="space-y-3">
          <div>
            <h2 className="text-[14px] font-semibold tracking-[-0.015em] text-zinc-950 dark:text-zinc-50">{t('事件订阅', 'Event subscriptions')}</h2>
            <p className="mt-1 text-xs leading-5 text-zinc-500 dark:text-zinc-400">
              {t('订阅运行结果和审批请求。单次异步调用可直接指定 ', 'Subscribe to run results and approval requests. For a single async run, set ')}
              <code className="font-mono">callback_url</code>
            </p>
          </div>

          {!webhooks.length ? (
            <EmptyState
              compact
              icon={<Bell className="h-5 w-5" />}
              title={t('当前租户暂无事件订阅', 'No event subscriptions yet')}
              desc={t('配置出站 Webhook，在任务完成、失败或需要人工审批时即时推送通知。', 'Add an outbound webhook to receive notifications on run completion, failure, or approval requests.')}
              action={canManage ? (
                <Btn variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" /> {t('新增回调', 'Add Webhook')}</Btn>
              ) : undefined}
            />
          ) : (
            <div className="space-y-2.5">
              {webhooks.map((w) => (
                <div key={w.id} className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-zinc-200/85 bg-white px-4 py-3.5 transition-colors hover:border-indigo-300/70 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40">
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-[14px] font-semibold text-zinc-950 dark:text-zinc-50">{w.name}</span>
                      <Badge tone={w.enabled ? 'emerald' : 'slate'}>{w.enabled ? t('已启用', 'Enabled') : t('已暂停', 'Paused')}</Badge>
                      <Badge tone="indigo" mono>{w.task_name === '*' ? t('全部 Agent', 'All Agents') : `Agent: ${w.task_name}`}</Badge>
                      {w.has_secret && <Badge tone="emerald"><ShieldCheck className="h-3 w-3" /> {t('HMAC 签名', 'HMAC Signed')}</Badge>}
                    </div>
                    <div className="truncate font-mono text-xs text-zinc-500 dark:text-zinc-400" title={w.url}>{w.url}</div>
                    <div className="flex flex-wrap gap-1.5 pt-0.5">
                      {(w.events || []).map((ev) => <Badge key={ev} title={ev}>{eventLabel[ev] || ev}</Badge>)}
                    </div>
                  </div>
                  {canManage && (
                    <div className="flex shrink-0 items-center gap-1">
                      <Btn variant="soft" size="xs" disabled={testingID === w.id} onClick={() => void handleTest(w)}><Send className="h-3 w-3" /> {testingID === w.id ? t('推送中...', 'Sending...') : t('测试', 'Test')}</Btn>
                      <Btn variant="ghost" size="xs" onClick={() => void toggleEnabled(w)}>{w.enabled ? t('暂停', 'Pause') : t('启用', 'Enable')}</Btn>
                      <Btn variant="ghost" size="icon" title={t('编辑', 'Edit')} onClick={() => openModal(w)}><Pencil className="h-3.5 w-3.5" /></Btn>
                      <Btn variant="ghost" size="icon" className="hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400" title={t('删除', 'Delete')} onClick={() => void handleDelete(w)}><Trash2 className="h-3.5 w-3.5" /></Btn>
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="space-y-3">
          <h2 className="text-[14px] font-semibold tracking-[-0.015em] text-zinc-950 dark:text-zinc-50">{t('最近投递日志', 'Recent Deliveries')}</h2>
          <div className="overflow-x-auto rounded-xl border border-zinc-200/85 bg-white dark:border-zinc-800/90 dark:bg-[#151822]">
            {!deliveries.length ? <div className="py-8 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('暂无投递记录', 'No delivery records yet')}</div> : (
              <table className="w-full text-left text-xs">
                <thead className="border-b border-zinc-200/80 bg-[#F7F8FB]/70 dark:border-zinc-800/80 dark:bg-[#12151E]/60">
                  <tr>
                    <th className={`${CLS.th} text-center`}>
                      <button
                        type="button"
                        onClick={() => setDeliverySortDesc((v) => !v)}
                        className="inline-flex items-center gap-1 hover:text-zinc-900 dark:hover:text-zinc-100"
                      >
                        {t('时间', 'Time')}
                        {deliverySortDesc ? <ArrowDown className="h-3 w-3" /> : <ArrowUp className="h-3 w-3" />}
                      </button>
                    </th>
                    <th className={`${CLS.th} text-center`}>{t('状态', 'Status')}</th>
                    <th className={`${CLS.th} text-center`}>{t('动作', 'Action')}</th>
                    <th className={CLS.th}>Agent</th>
                    <th className={CLS.th}>Run ID</th>
                    <th className={CLS.th}>{t('目标地址', 'Target URL')}</th>
                    <th className={`${CLS.th} text-center`}>HTTP</th>
                    <th className={`${CLS.th} text-center`}>{t('重试', 'Retries')}</th>
                    <th className={`${CLS.th} text-center`}>{t('耗时', 'Latency')}</th>
                    <th className={CLS.th}>{t('详情', 'Details')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/60">
                  {sortedDeliveries.map((d) => (
                    <tr key={d.id} className={CLS.tr}>
                      <td className="px-3.5 py-3 text-center whitespace-nowrap font-mono text-[11px] tabular-nums text-zinc-500 dark:text-zinc-400" title={d.created_at ? new Date(d.created_at).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN') : ''}>
                        {formatTime(d.created_at, lang)}
                      </td>
                      <td className="px-3.5 py-3 text-center whitespace-nowrap">
                        <Badge tone={d.status === 'succeeded' ? 'emerald' : 'red'}>
                          {d.status === 'succeeded' ? <><CheckCircle2 className="h-3 w-3" /> {t('成功', 'Succeeded')}</> : <><XCircle className="h-3 w-3" /> {t('失败', 'Failed')}</>}
                        </Badge>
                      </td>
                      <td className="px-3.5 py-3 text-center whitespace-nowrap text-xs font-medium text-zinc-800 dark:text-zinc-200" title={d.event}>{deliveryEventLabel[d.event] || d.event}</td>
                      <td className="px-3.5 py-3 whitespace-nowrap font-mono text-[11px] text-zinc-700 dark:text-zinc-300">{d.task_name || '—'}</td>
                      <td className="max-w-[160px] truncate px-3.5 py-3 font-mono text-[11px] text-zinc-500 dark:text-zinc-400" title={d.run_id || undefined}>{d.run_id || '—'}</td>
                      <td className="max-w-[240px] truncate px-3.5 py-3 font-mono text-[11px] text-zinc-500 dark:text-zinc-400" title={d.url}>{d.url}</td>
                      <td className="px-3.5 py-3 text-center whitespace-nowrap font-mono text-[11px] tabular-nums text-zinc-600 dark:text-zinc-300">{d.http_status || '—'}</td>
                      <td className="px-3.5 py-3 text-center whitespace-nowrap font-mono text-[11px] tabular-nums text-zinc-600 dark:text-zinc-300">{d.attempts}</td>
                      <td className="px-3.5 py-3 text-center whitespace-nowrap font-mono text-[11px] tabular-nums text-zinc-600 dark:text-zinc-300">{d.duration_ms}ms</td>
                      <td className="max-w-[220px] truncate px-3.5 py-3 font-mono text-[11px] text-zinc-500 dark:text-zinc-400" title={d.error_message || d.response_body}>{d.error_message || d.response_body || 'OK'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        </div>

        </div>
      </div>
      <Modal open={modalOpen} size="lg" title={f.id ? t('编辑回调通知', 'Edit Webhook') : t('新增回调通知', 'Add Webhook')} onClose={() => setModalOpen(false)} footer={<><Btn onClick={() => setModalOpen(false)}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={saving} onClick={() => void handleSave()}>{saving ? t('保存中...', 'Saving...') : t('保存配置', 'Save')}</Btn></>}>
        <div className="space-y-3.5">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('回调名称', 'Webhook Name')}><input value={f.name} onChange={(e) => setF((p) => ({ ...p, name: e.target.value }))} placeholder={t('例如：订单系统回调 / 飞书机器人', 'e.g. Order Service Hook / Slack Bot')} className={CLS.input} /></Field>
            <Field label={t('作用范围', 'Scope')}>
              <Select
                value={f.taskName}
                onChange={(taskName) => setF((p) => ({ ...p, taskName }))}
                options={[
                  { value: '*', label: t('当前租户全部 Agent', 'All Agents in Tenant') },
                  ...tasks.map((task) => ({
                    value: task.metadata.name,
                    label: t('仅 Agent: {name}', 'Agent only: {name}', { name: task.metadata.name }),
                    searchText: task.metadata.name,
                  })),
                ]}
              />
            </Field>
          </div>
          <Field label={t('回调 URL', 'Webhook URL')}><input value={f.url} onChange={(e) => setF((p) => ({ ...p, url: e.target.value }))} placeholder="https://your-service.example.com/webhooks/apex" className={`${CLS.input} font-mono`} /></Field>
          <Field label={t('签名密钥', 'Signing Secret')}><input type="password" value={f.secret} onChange={(e) => setF((p) => ({ ...p, secret: e.target.value }))} placeholder={f.id ? t('留空保持原有密钥不变', 'Leave blank to keep existing secret') : t('留空则不加签名头', 'Leave blank to skip signature header')} className={`${CLS.input} font-mono`} /></Field>
          <Field label={t('触发事件', 'Trigger Events')}>
            <div className="flex flex-wrap gap-3">
              {eventOptions.map(([id, label]) => (
                <label key={id} className="flex cursor-pointer items-center gap-1.5 text-xs">
                  <input type="checkbox" checked={f.events.includes(id)} onChange={() => setF((p) => ({ ...p, events: toggleItem(p.events, id) }))} className={CLS.checkbox} />
                  {label}
                </label>
              ))}
            </div>
          </Field>
          <label className="flex cursor-pointer items-center gap-2 text-xs">
            <input type="checkbox" checked={f.enabled} onChange={(e) => setF((p) => ({ ...p, enabled: e.target.checked }))} className={CLS.checkbox} />
            {t('保存后立即启用', 'Enable immediately after saving')}
          </label>
        </div>
      </Modal>
      </>
      )}
    </div>
  );
}
