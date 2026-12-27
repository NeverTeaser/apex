import { useState } from 'react';
import { ArrowLeft, Ban, Box, Code2, Coins, Globe, Network, Pause, Pencil, Play, Send, ShieldCheck, Trash2, Wrench } from 'lucide-react';
import { ObservabilityPanel } from '../components/ObservabilityPanel';
import { ActionMenu, Badge, Btn, PageHeader, type ActionMenuItem } from '../components/ui';
import { isSystemWorkspace } from '../lib/api';
import { formatTime, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, ModelConfig } from '../types/api';

export function AgentDetailPage({
  taskName, tasks, models, onBack, onOpenSessions, onOpenDebug, onOpenIntegrate, onFilterArtifacts,
  onTaskAction, onRecreateTask, onDeleteTask, onOpenAgent, onAnalyzeTrace, onCopy, onNotify,
}: {
  taskName: string; tasks: AXTask[]; models: ModelConfig[]; onBack: () => void;
  onOpenSessions: (task?: string, sessionID?: string) => void; onOpenDebug: (taskName: string) => void;
  onOpenIntegrate: (taskName: string) => void; onFilterArtifacts: (taskName: string) => void;
  onTaskAction: (taskName: string, action: 'suspend' | 'resume') => Promise<void>;
  onRecreateTask: (task: AXTask) => void; onDeleteTask: (taskName: string) => void;
  onOpenAgent: (taskName: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
  onCopy: (text: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [actionRevision, setActionRevision] = useState(0);
  const task = tasks.find((item) => item.metadata.name === taskName) || null;
  const st = task ? getTaskStatusInfo(task, lang) : null;
  const runner = task ? getTaskRunner(task) : '';
  const modelID = task ? getTaskEnv(task, 'AI_MODEL') : '';
  const modelCfgID = task ? getTaskEnv(task, 'AI_MODEL_CONFIG_ID') : '';
  const webSearchOn = task ? getTaskEnv(task, 'AI_WEB_SEARCH') === 'true' : false;
  const collabOn = Boolean(task && (getTaskEnv(task, 'AX_ENABLE_COLLAB') === '1' || task.metadata.labels?.collab === 'enabled'));
  const rawAllow = task ? [getTaskEnv(task, 'AX_COLLAB_ALLOWED_AGENTS'), getTaskEnv(task, 'AX_ALLOWED_COLLAB_AGENTS')].find((v) => v && v !== '-') || '' : '';
  const collabAllowed = rawAllow ? rawAllow.split(',').map((s) => s.trim()).filter((s) => s && s !== '*') : [];
  const presetLabels: Record<string, string> = {
    none: t('无内置工具', 'No Built-in Tools'),
    readonly: t('仅只读工具', 'Read-Only Tools'),
    files: t('文件读写工具', 'File Read/Write Tools'),
    custom: t('自定义工具集', 'Custom Toolset'),
  };
  const toolLabel = task ? presetLabels[getTaskEnv(task, 'AX_TOOL_PRESET')] || '' : '';
  const rawApproval = task ? getTaskEnv(task, 'AX_APPROVAL_TOOLS') : '';
  const rawPerms = task ? getTaskEnv(task, 'AX_TOOL_PERMISSIONS') : '';
  const askSet = new Set<string>(rawApproval && rawApproval !== '-' ? rawApproval.split(',').map((s) => s.trim()).filter(Boolean) : []);
  const denySet = new Set<string>();
  if (rawPerms && rawPerms !== '-') {
    try {
      const parsed = JSON.parse(rawPerms) as Record<string, string>;
      for (const [k, v] of Object.entries(parsed || {})) {
        const act = String(v ?? '').toLowerCase();
        if (act === 'ask') { askSet.add(k); denySet.delete(k); }
        else if (act === 'deny') { denySet.add(k); askSet.delete(k); }
        else if (act === 'allow') { askSet.delete(k); denySet.delete(k); }
      }
    } catch { /* ignore */ }
  }
  const approvalTools = [...askSet];
  const deniedTools = [...denySet];
  const matchedModel = models.find((m) => m.id === modelCfgID) || models.find((m) => m.model_id === modelID || m.name === modelID);
  const isSuspended = Boolean(task && (task.status?.state || '').includes('SUSPENDED'));
  const isHarness = task?.execution_mode === 'harness';
  const showPowerControl = Boolean(task && (!isHarness || String(task.sandbox_state ?? task.status?.sandbox_state ?? '').toLowerCase() === 'running'));
  const hasPolicies = webSearchOn || collabOn || Boolean(toolLabel) || approvalTools.length > 0 || deniedTools.length > 0;

  const moreActions: ActionMenuItem[] = task ? [
    {
      id: 'api',
      label: t('API / A2A 接入', 'API / A2A'),
      icon: <Code2 className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />,
      onSelect: () => onOpenIntegrate(taskName),
    },
    {
      id: 'artifacts',
      label: task.artifact_count ? t('运行产物 · {n}', 'Artifacts · {n}', { n: task.artifact_count }) : t('运行产物', 'Artifacts'),
      icon: <Box className="h-3.5 w-3.5" />,
      onSelect: () => onFilterArtifacts(taskName),
    },
    ...(showPowerControl ? [{
      id: 'power',
      label: isSuspended ? t('唤醒实例', 'Resume') : isHarness ? t('释放环境', 'Release Env') : t('休眠实例', 'Suspend'),
      icon: isSuspended ? <Play className="h-3.5 w-3.5 text-emerald-600" /> : <Pause className="h-3.5 w-3.5 text-amber-600" />,
      onSelect: () => { void onTaskAction(taskName, isSuspended ? 'resume' : 'suspend').then(() => setActionRevision((v) => v + 1)); },
    }] : []),
    {
      id: 'delete',
      label: t('删除 Agent', 'Delete Agent'),
      icon: <Trash2 className="h-3.5 w-3.5" />,
      danger: true,
      onSelect: () => onDeleteTask(taskName),
    },
  ] : [];

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        back={(
          <Btn variant="ghost" size="xs" onClick={onBack} aria-label={t('返回 Agent', 'Back to Agents')}>
            <ArrowLeft className="h-3.5 w-3.5" />{t('返回', 'Back')}
          </Btn>
        )}
        title={taskName}
        badge={(
          <>
            {task?.metadata.id && <Badge mono>{task.metadata.id}</Badge>}
            {st ? (
              <Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>
                <span className={`h-1.5 w-1.5 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : st.tone === 'warn' ? 'bg-amber-500' : 'bg-zinc-400'}`} />
                {st.label}
              </Badge>
            ) : <Badge tone="red">{t('已删除', 'Deleted')}</Badge>}
            {runner && <Badge tone="indigo">{runnerDisplayName(runner, lang)}</Badge>}
          </>
        )}
        actions={task ? (
          <>
            <Btn variant="primary" onClick={() => onOpenDebug(taskName)}><Send className="h-3.5 w-3.5" />{t('发送消息', 'Send Message')}</Btn>
            <Btn onClick={() => onRecreateTask(task)}><Pencil className="h-3.5 w-3.5" />{t('编辑配置', 'Edit Config')}</Btn>
            <ActionMenu items={moreActions} size="sm" label={t('更多操作', 'More actions')} />
          </>
        ) : undefined}
      />

      <div className="flex-1 overflow-y-auto bg-[#F7F8FB] px-5 py-6 sm:px-7 dark:bg-[#0D1017]">
        <div className="w-full space-y-5">
          {task && (
            <div className="flex flex-wrap items-center gap-x-6 gap-y-2.5 rounded-lg border border-zinc-200/85 bg-white px-4 py-3 text-xs dark:border-zinc-800/90 dark:bg-[#151822]">
              <div className="flex items-center gap-2">
                <span className="text-zinc-500 dark:text-zinc-400">{t('模型', 'Model')}</span>
                <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100" title={modelID || '-'}>{modelID || '—'}</span>
                {matchedModel && ((matchedModel.input_price_per_1m ?? 0) > 0 || (matchedModel.output_price_per_1m ?? 0) > 0) && (
                  <span className="inline-flex items-center gap-1 rounded-sm bg-amber-50 px-1.5 py-0.2 font-mono text-[11px] text-amber-800 dark:bg-amber-500/15 dark:text-amber-300">
                    <Coins className="h-3 w-3 shrink-0" />
                    {matchedModel.price_currency === 'USD' ? '$' : '¥'}{matchedModel.input_price_per_1m ?? 0}/{matchedModel.output_price_per_1m ?? 0} per 1M
                  </span>
                )}
              </div>
              <span aria-hidden="true" className="hidden h-3.5 w-px bg-zinc-200 sm:block dark:bg-zinc-800" />
              <div className="flex items-center gap-2">
                <span className="text-zinc-500 dark:text-zinc-400">{t('网关', 'Gateway')}</span>
                <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">{task.spec?.gateway?.name || '—'}</span>
              </div>
              <span aria-hidden="true" className="hidden h-3.5 w-px bg-zinc-200 sm:block dark:bg-zinc-800" />
              <div className="flex items-center gap-2">
                <span className="text-zinc-500 dark:text-zinc-400">{t('工作环境', 'Env')}</span>
                <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                  {!isSystemWorkspace(task.spec?.workspace?.name) && task.spec?.workspace?.name ? task.spec.workspace.name : t('默认环境', 'Default')}
                </span>
              </div>
              <span aria-hidden="true" className="hidden h-3.5 w-px bg-zinc-200 sm:block dark:bg-zinc-800" />
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-zinc-500 dark:text-zinc-400">{t('策略', 'Policy')}</span>
                {!hasPolicies ? (
                  <Badge tone="slate">{t('标准默认', 'Standard')}</Badge>
                ) : (
                  <>
                    {webSearchOn && <Badge tone="indigo"><Globe className="h-3 w-3" />{t('联网搜索', 'Web Search')}</Badge>}
                    {collabOn && (
                      <Badge tone="violet" title={collabAllowed.length ? t('允许协作的 Agent: {agents}', 'Allowed collab agents: {agents}', { agents: collabAllowed.join(', ') }) : t('允许协作同租户下全部 Agent', 'Allowed to collaborate with all agents in tenant')}>
                        <Network className="h-3 w-3" />
                        {collabAllowed.length ? t('团队 · {count}', 'Team · {count}', { count: collabAllowed.length }) : t('团队', 'Team')}
                      </Badge>
                    )}
                    {toolLabel && <Badge tone="slate"><Wrench className="h-3 w-3" />{toolLabel}</Badge>}
                    {approvalTools.length > 0 && (
                      <Badge tone="amber" title={approvalTools.join(', ')}>
                        <ShieldCheck className="h-3 w-3" />
                        {approvalTools.includes('*') ? t('审批 · 全部', 'Ask · All') : t('审批 · {tools}', 'Ask · {tools}', { tools: approvalTools.join(', ') })}
                      </Badge>
                    )}
                    {deniedTools.length > 0 && (
                      <Badge tone="red" title={deniedTools.join(', ')}>
                        <Ban className="h-3 w-3" />
                        {t('拒绝 · {tools}', 'Deny · {tools}', { tools: deniedTools.join(', ') })}
                      </Badge>
                    )}
                  </>
                )}
              </div>
              <div className="ml-auto font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400">
                {task.metadata.createTime ? formatTime(task.metadata.createTime, lang) : '—'}
              </div>
            </div>
          )}

          <ObservabilityPanel actionRevision={actionRevision} taskName={taskName} onOpenAgent={onOpenAgent} onOpenSessions={onOpenSessions} onAnalyzeTrace={onAnalyzeTrace} onCopy={onCopy} onNotify={onNotify} />
        </div>
      </div>
    </div>
  );
}
