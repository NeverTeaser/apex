import { Activity, BarChart3, GitBranch } from 'lucide-react';
import { ObservabilityPanel, type ObsTab } from '../components/ObservabilityPanel';
import { Tabs } from '../components/ui';
import { useI18n } from '../lib/i18n';

export type ObservabilityPageTab = ObsTab;

interface ObservabilityPageProps {
  tab: ObservabilityPageTab;
  onTabChange: (next: ObservabilityPageTab) => void;
  onOpenAgent: (taskName: string) => void;
  onOpenApplication: (agentID: string) => void;
  onOpenSessions: (task?: string, sessionID?: string) => void;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}

export function ObservabilityPage({
  tab,
  onTabChange: setTab,
  onOpenAgent,
  onOpenApplication,
  onOpenSessions,
  onCopy,
  onNotify,
}: ObservabilityPageProps) {
  const { t } = useI18n();
  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className="shrink-0 border-b border-slate-200 bg-white px-7 pt-4 dark:border-zinc-800 dark:bg-zinc-950">
        <h1 className="text-[17px] font-semibold tracking-tight">{t('运行观测', 'Observability')}</h1>
        <Tabs
          variant="underline"
          value={tab}
          onChange={setTab}
          items={[
            { id: 'overview', label: t('概览与费用', 'Overview & Cost'), icon: BarChart3 },
            { id: 'lifecycle', label: t('启动与会话', 'Startup & Sessions'), icon: Activity },
            { id: 'traces', label: t('调用链路', 'Traces'), icon: GitBranch },
          ]}
        />
      </header>

      <div className="flex-1 overflow-y-auto px-7 py-6">
        <div className="mx-auto max-w-7xl">
          <ObservabilityPanel
            activeTab={tab}
            onTabChange={setTab}
            hideTabBar
            onOpenAgent={onOpenAgent}
            onOpenApplication={onOpenApplication}
            onOpenSessions={onOpenSessions}
            onCopy={onCopy}
            onNotify={onNotify}
          />
        </div>
      </div>
    </div>
  );
}
