import { useState } from 'react';
import { ArrowLeft, Ban, Box, Code2, Coins, Globe, Network, Pause, Pencil, Play, ShieldCheck, Terminal, Trash2, Wrench } from 'lucide-react';
import { ObservabilityPanel } from '../components/ObservabilityPanel';
import { Badge, Btn, CLS } from '../components/ui';
import { isSystemWorkspace } from '../lib/api';
import { formatTime, getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, ModelConfig } from '../types/api';

export function AgentDetailPage({
  taskName, tasks, models, onBack, onOpenSessions, onOpenDebug, onOpenIntegrate, onFilterArtifacts,
  onTaskAction, onRecreateTask, onDeleteTask, onOpenAgent, onCopy, onNotify,
}: {
  taskName: string; tasks: AXTask[]; models: ModelConfig[]; onBack: () => void;
  onOpenSessions: (task?: string, sessionID?: string) => void; onOpenDebug: (taskName: string) => void;
  onOpenIntegrate: (taskName: string) => void; onFilterArtifacts: (taskName: string) => void;
  onTaskAction: (taskName: string, action: 'suspend' | 'resume') => Promise<void>;
  onRecreateTask: (task: AXTask) => void; onDeleteTask: (taskName: string) => void;
  onOpenAgent: (taskName: string) => void; onCopy: (text: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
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

  return (
    <div className="h-full overflow-y-auto p-6">
      <div className="mx-auto max-w-7xl space-y-5">
        <div className={`${CLS.card} rounded-2xl p-5`}>
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="min-w-0 space-y-2">
              <button type="button" onClick={onBack} className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-500 hover:text-slate-900 dark:text-zinc-400 dark:hover:text-zinc-100">
                <ArrowLeft className="h-3.5 w-3.5" />{t('返回 Agent 实例', 'Back to Agent Instances')}
              </button>
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-xl font-bold tracking-tight">{taskName}</h1>
                {st ? (
                  <Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>
                    <span className={`h-1.5 w-1.5 rounded-full ${st.tone === 'ok' ? 'bg-emerald-500' : st.tone === 'warn' ? 'bg-amber-500' : 'bg-slate-400'}`} />
                    {st.label}
                  </Badge>
                ) : <Badge>{t('历史实例（已删除）', 'Historical Instance (Deleted)')}</Badge>}
                {runner && <Badge>{runnerDisplayName(runner, lang)}</Badge>}
                {webSearchOn && <Badge tone="blue"><Globe className="h-3 w-3" /> {t('联网搜索', 'Web Search')}</Badge>}
                {collabOn && <Badge tone="indigo" title={collabAllowed.length ? t('允许协作的 Agent: {agents}', 'Allowed collab agents: {agents}', { agents: collabAllowed.join(', ') }) : t('允许协作同租户下全部 Agent', 'Allowed to collaborate with all agents in tenant')}><Network className="h-3 w-3" />{collabAllowed.length ? t('多 Agent 协作 · {count}', 'Multi-Agent Collab · {count}', { count: collabAllowed.length }) : t('多 Agent 协作', 'Multi-Agent Collab')}</Badge>}
                {toolLabel && <Badge tone="amber"><Wrench className="h-3 w-3" />{toolLabel}</Badge>}
                {approvalTools.length > 0 && (
                  <Badge tone="amber" title={approvalTools.join(', ')}>
                    <ShieldCheck className="h-3 w-3" />
                    {approvalTools.includes('*') ? t('审批 · 全部执行', 'Ask · All Mutating') : t('审批 · {tools}', 'Ask · {tools}', { tools: approvalTools.join(', ') })}
                  </Badge>
                )}
                {deniedTools.length > 0 && (
                  <Badge tone="red" title={deniedTools.join(', ')}>
                    <Ban className="h-3 w-3" />
                    {t('拒绝 · {tools}', 'Deny · {tools}', { tools: deniedTools.join(', ') })}
                  </Badge>
                )}
              </div>
              {task && (
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-500">
                  {modelID && <span>{t('模型:', 'Model:')} <span className="font-mono text-slate-700 dark:text-zinc-300">{modelID}</span></span>}
                  {matchedModel && ((matchedModel.input_price_per_1m ?? 0) > 0 || (matchedModel.output_price_per_1m ?? 0) > 0) && (
                    <span className="inline-flex items-center gap-1 font-mono text-amber-700 dark:text-amber-300"><Coins className="h-3 w-3" />{matchedModel.price_currency === 'USD' ? '$' : '¥'}{matchedModel.input_price_per_1m ?? 0} / {matchedModel.output_price_per_1m ?? 0} per 1M</span>
                  )}
                  {task.spec?.gateway?.name && <span>{t('网关:', 'Gateway:')} <span className="font-mono text-slate-700 dark:text-zinc-300">{task.spec.gateway.name}</span></span>}
                  {!isSystemWorkspace(task.spec?.workspace?.name) && task.spec?.workspace?.name && <span>{t('工作区:', 'Workspace:')} <span className="font-mono text-slate-700 dark:text-zinc-300">{task.spec.workspace.name}</span></span>}
                  {task.metadata.createTime && <span>{t('创建于 {time}', 'Created {time}', { time: formatTime(task.metadata.createTime, lang) })}</span>}
                </div>
              )}
            </div>
            {task && (
              <div className="flex flex-wrap items-center gap-2">
                <Btn variant="primary" onClick={() => onOpenDebug(taskName)}><Terminal className="h-3.5 w-3.5" />{t('进入调试台', 'Debug Console')}</Btn>
                <Btn onClick={() => onOpenIntegrate(taskName)}><Code2 className="h-3.5 w-3.5" />{t('API / A2A 接入', 'API / A2A')}</Btn>
                <Btn onClick={() => onFilterArtifacts(taskName)}><Box className="h-3.5 w-3.5" />{t('产物', 'Artifacts')}{task.artifact_count ? ` (${task.artifact_count})` : ''}</Btn>
                <Btn title={isSuspended ? t('唤醒实例', 'Resume instance') : t('休眠实例', 'Suspend instance')} onClick={async () => { await onTaskAction(taskName, isSuspended ? 'resume' : 'suspend'); setActionRevision((v) => v + 1); }}>
                  {isSuspended ? <Play className="h-3.5 w-3.5 text-emerald-600" /> : <Pause className="h-3.5 w-3.5 text-amber-600" />}
                  {isSuspended ? t('唤醒', 'Resume') : t('休眠', 'Suspend')}
                </Btn>
                <Btn title={t('编辑 Agent 实例配置', 'Edit agent instance config')} onClick={() => onRecreateTask(task)}><Pencil className="h-3.5 w-3.5" />{t('编辑配置', 'Edit Config')}</Btn>
                <Btn variant="danger" size="icon" title={t('删除实例', 'Delete instance')} onClick={() => onDeleteTask(taskName)}><Trash2 className="h-3.5 w-3.5" /></Btn>
              </div>
            )}
          </div>
        </div>
        <ObservabilityPanel actionRevision={actionRevision} taskName={taskName} onOpenAgent={onOpenAgent} onOpenSessions={onOpenSessions} onCopy={onCopy} onNotify={onNotify} />
      </div>
    </div>
  );
}
