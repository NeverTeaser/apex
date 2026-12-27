import { Box, FolderGit2 } from 'lucide-react';
import { PageHeader, Tabs } from '../components/ui';
import { useI18n } from '../lib/i18n';
import type { AXGateway, AXTask, AXWorkspace, ArtifactInfo } from '../types/api';
import { ArtifactsPage } from './ArtifactsPage';
import { WorkspacesPage } from './WorkspacesPage';

export type StorageTab = 'workspaces' | 'artifacts';

export function StoragePage({
  tab = 'workspaces',
  onTabChange,
  gateways,
  workspaces,
  artifacts,
  tasks,
  bucket,
  artifactFilter,
  onArtifactFilterChange,
  defaultGateway,
  isAdmin,
  onRefresh,
  onDeployWorkspace,
  onOpenAgent,
  onPreviewArtifact,
  onDeleteArtifact,
  onBatchDeleteArtifacts,
  onCopy,
  onNotify,
}: {
  tab?: StorageTab;
  onTabChange?: (next: StorageTab) => void;
  gateways: AXGateway[];
  workspaces: AXWorkspace[];
  artifacts: ArtifactInfo[];
  tasks: AXTask[];
  bucket: string;
  artifactFilter: string;
  onArtifactFilterChange: (val: string) => void;
  defaultGateway: string;
  isAdmin: boolean;
  onRefresh: () => void;
  onDeployWorkspace: (wsName: string) => void;
  onOpenAgent: (name: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onDeleteArtifact: (key: string) => void;
  onBatchDeleteArtifacts?: (keys: string[]) => Promise<void>;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const safeTab: StorageTab = tab === 'artifacts' ? 'artifacts' : 'workspaces';

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        title={t('环境与产物', 'Environments & Files')}
        tabs={(
          <Tabs
            variant="underline"
            value={safeTab}
            onChange={(next) => onTabChange?.(next)}
            items={[
              { id: 'workspaces', label: t('工作环境', 'Environments'), badge: workspaces.length, icon: FolderGit2 },
              { id: 'artifacts', label: t('运行产物', 'Run Artifacts'), badge: artifacts.length, icon: Box },
            ]}
          />
        )}
      />
      {safeTab === 'artifacts' ? (
        <ArtifactsPage
          embedded
          artifacts={artifacts}
          tasks={tasks}
          bucket={bucket}
          filter={artifactFilter}
          onFilterChange={onArtifactFilterChange}
          onRefresh={onRefresh}
          onOpenAgent={onOpenAgent}
          onPreview={onPreviewArtifact}
          onDelete={onDeleteArtifact}
          onBatchDelete={onBatchDeleteArtifacts}
          onCopy={onCopy}
        />
      ) : (
        <WorkspacesPage
          embedded
          gateways={gateways}
          workspaces={workspaces}
          defaultGateway={defaultGateway}
          isAdmin={isAdmin}
          onRefresh={onRefresh}
          onDeployWorkspace={onDeployWorkspace}
          onNotify={onNotify}
        />
      )}
    </div>
  );
}
