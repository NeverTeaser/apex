import { Activity, BarChart3, ExternalLink, GitBranch } from 'lucide-react';
import { ObservabilityPanel } from '../components/ObservabilityPanel';
import { Btn, PageHeader, Tabs } from '../components/ui';
import { useI18n } from '../lib/i18n';

export type ObservabilityPageTab = 'overview' | 'traces';

interface ObservabilityPageProps {
  tab: ObservabilityPageTab;
  onTabChange: (next: ObservabilityPageTab) => void;
  onOpenAgent: (taskName: string) => void;
  onOpenSessions: (task?: string, sessionID?: string) => void;
  onAnalyzeTrace?: (runID: string, taskName?: string, sessionID?: string) => void;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}

export function ObservabilityPage({
  tab,
  onTabChange: setTab,
  onOpenAgent,
  onOpenSessions,
  onAnalyzeTrace,
  onCopy,
  onNotify,
}: ObservabilityPageProps) {
  const { t } = useI18n();
  const safeTab: ObservabilityPageTab = tab === 'traces' ? 'traces' : 'overview';
  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        title={t('运行观测', 'Observability')}
        icon={<Activity className="h-4.5 w-4.5 text-blue-600 dark:text-blue-400" />}
        actions={(
          <Btn size="xs" onClick={() => onOpenSessions()}>
            <ExternalLink className="h-3.5 w-3.5" /> {t('前往会话中心', 'Open Sessions')}
          </Btn>
        )}
        tabs={(
          <Tabs
            variant="underline"
            value={safeTab}
            onChange={setTab}
            items={[
              { id: 'overview', label: t('概览与费用', 'Overview & Cost'), icon: BarChart3 },
              { id: 'traces', label: t('调用链路', 'Traces'), icon: GitBranch },
            ]}
          />
        )}
      />

      <div className="flex-1 overflow-y-auto px-7 py-6">
        <div className="w-full">
          <ObservabilityPanel
            activeTab={safeTab}
            onTabChange={(next) => setTab(next === 'traces' ? 'traces' : 'overview')}
            hideTabBar
            onOpenAgent={onOpenAgent}
            onOpenSessions={onOpenSessions}
            onAnalyzeTrace={onAnalyzeTrace}
            onCopy={onCopy}
            onNotify={onNotify}
          />
        </div>
      </div>
    </div>
  );
}
