import { useState } from 'react';
import { Box, FolderGit2 } from 'lucide-react';
import { Tabs } from '../components/ui';
import { useI18n } from '../lib/i18n';
import type { AXGateway, AXTask, AXWorkspace, ArtifactInfo } from '../types/api';
import { ArtifactsPage } from './ArtifactsPage';
import { WorkspacesPage } from './WorkspacesPage';

export type StorageTab = 'workspaces' | 'artifacts';

export function StoragePage({
  tab: controlledTab,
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
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const [innerTab, setInnerTab] = useState<StorageTab>('workspaces');
  const tab = controlledTab ?? innerTab;
  const setTab = (next: StorageTab) => {
    setInnerTab(next);
    onTabChange?.(next);
  };

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className="shrink-0 border-b border-slate-200 bg-white px-7 pt-4 dark:border-zinc-800 dark:bg-zinc-950">
        <h1 className="text-[17px] font-semibold tracking-tight">{t('文件与存储', 'Files & Storage')}</h1>
        <Tabs
          variant="underline"
          value={tab}
          onChange={setTab}
          items={[
            { id: 'workspaces', label: t('工作区', 'Workspaces'), badge: workspaces.length, icon: FolderGit2 },
            { id: 'artifacts', label: t('运行产物', 'Run Artifacts'), badge: artifacts.length, icon: Box },
          ]}
        />
      </header>

      {tab === 'workspaces' ? (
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
      ) : (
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
          onCopy={onCopy}
        />
      )}
    </div>
  );
}
