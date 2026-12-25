import type { AXGateway, AXTask, AXWorkspace, ArtifactInfo } from '../types/api';
import { ArtifactsPage } from './ArtifactsPage';
import { WorkspacesPage } from './WorkspacesPage';

export type StorageTab = 'workspaces' | 'artifacts';

export function StoragePage({
  tab = 'workspaces',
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
  if (tab === 'artifacts') {
    return (
      <ArtifactsPage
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
    );
  }
  return (
    <WorkspacesPage
      gateways={gateways}
      workspaces={workspaces}
      defaultGateway={defaultGateway}
      isAdmin={isAdmin}
      onRefresh={onRefresh}
      onDeployWorkspace={onDeployWorkspace}
      onNotify={onNotify}
    />
  );
}
