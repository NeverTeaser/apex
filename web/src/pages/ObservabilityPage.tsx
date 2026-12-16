import { Activity } from 'lucide-react';
import { ObservabilityPanel } from '../components/ObservabilityPanel';
import { useI18n } from '../lib/i18n';

interface ObservabilityPageProps {
  onOpenAgent: (taskName: string) => void;
  onOpenApplication: (agentID: string) => void;
  onOpenSessions: (task?: string, sessionID?: string) => void;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}

export function ObservabilityPage(props: ObservabilityPageProps) {
  const { t } = useI18n();
  return (
    <div className="h-full overflow-y-auto p-6">
      <div className="mx-auto max-w-7xl space-y-5">
        <div>
          <h1 className="flex items-center gap-2 text-lg font-bold tracking-tight text-slate-900 dark:text-zinc-100">
            <Activity className="h-5 w-5 text-blue-600 dark:text-blue-400" />{t('运行观测与成本', 'Observability & Cost')}
          </h1>
          <p className="mt-0.5 text-xs text-slate-500 dark:text-zinc-400">{t('查看 Agent 启动、会话创建、调用链路、Token 消耗与费用。', 'Monitor Agent startups, session creation, call traces, token usage, and costs.')}</p>
        </div>
        <ObservabilityPanel {...props} />
      </div>
    </div>
  );
}
