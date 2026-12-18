import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArtifactPreviewModal, CreateAgentModal, IntegrateModal,
  RegisterTemplateModal, SpecModal, TeamIntegrateModal,
} from './components/Modals';
import { useConfirm } from './components/ConfirmDialog';
import { Sidebar } from './components/Sidebar';
import { getActiveTenant, hubAPI, setActiveTenant } from './lib/api';
import { localizeTemplate, useI18n } from './lib/i18n';
import { normalizeNavView, readAppURLState, sidebarItemFor, writeAppURLState, type NavView, type SidebarItem } from './lib/urlState';
import { AgentDetailPage } from './pages/AgentDetailPage';
import { AgentHubPage } from './pages/AgentHubPage';
import { APIDocsPage, type DocSection } from './pages/APIDocsPage';
import { AuthManagePage } from './pages/AuthManagePage';
import { CapabilitiesPage } from './pages/CapabilitiesPage';
import { CollabPage } from './pages/CollabPage';
import { DebugPage } from './pages/DebugPage';
import { MemoriesPage } from './pages/MemoriesPage';
import { LoginPage } from './pages/LoginPage';
import { ObservabilityPage, type ObservabilityPageTab } from './pages/ObservabilityPage';
import { PlatformConfigPage, type PlatformTab } from './pages/PlatformConfigPage';
import { SystemResourcesPage } from './pages/SystemResourcesPage';
import { SDKPage } from './pages/SDKPage';
import { SessionsPage, type SessionScope } from './pages/SessionsPage';
import { StoragePage, type StorageTab } from './pages/StoragePage';
import { WebhooksPage } from './pages/WebhooksPage';
import type { AXGateway, AXTask, AXWorkspace, AgentTeam, ArtifactInfo, SystemInfo, Tenant, User } from './types/api';

interface Toast { id: number; msg: string; kind?: 'ok' | 'err' }
interface CreateModalState { open: boolean; preset?: string; presetWS?: string; lockRunner?: boolean; recreateTask?: AXTask | null }

const THEME_KEY = 'ax_agent_hub_theme';
const VIEW_KEY = 'apex_active_view';
const SELECTED_TASK_KEY = 'apex_selected_task';

const DOC_SECTIONS = new Set<DocSection>(['rpc', 'a2a', 'sdk', 'protocols', 'spec', 'openapi']);
const PLATFORM_TABS = new Set<PlatformTab>(['models', 'gw', 'runtimes', 'env-profiles']);
const OBS_TABS = new Set<ObservabilityPageTab>(['overview', 'lifecycle', 'traces']);

function readInitialURLState() {
  const savedTask = localStorage.getItem(SELECTED_TASK_KEY);
  const savedMapped = normalizeNavView(localStorage.getItem(VIEW_KEY));
  const fallbackView: NavView = savedMapped && savedMapped.view !== 'apidocs' && savedMapped.view !== 'sdk' && (savedMapped.view !== 'agent-detail' || Boolean(savedTask)) ? savedMapped.view : 'hub';
  const st = readAppURLState(fallbackView, savedTask);
  if (!new URLSearchParams(window.location.search).has('view') && !st.tab) {
    const savedTab = savedMapped?.tab ?? (st.view === 'platform' ? localStorage.getItem('apex_platform_tab') : null);
    if (savedTab) return { ...st, tab: savedTab };
  }
  return st;
}

export function App() {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const [initURL] = useState(readInitialURLState);
  const [authReady, setAuthReady] = useState(false);
  const [currentUser, setCurrentUser] = useState<User | null>(null);
  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [activeTenant, setActiveTenantState] = useState<string>(() => {
    if (initURL.tenant) { setActiveTenant(initURL.tenant); return initURL.tenant; }
    return getActiveTenant();
  });
  const [theme, setTheme] = useState<'light' | 'dark'>(() => (localStorage.getItem(THEME_KEY) === 'dark' ? 'dark' : 'light'));
  const [view, setView] = useState<NavView>(initURL.view);
  const [sysInfo, setSysInfo] = useState<SystemInfo | null>(null);
  const [brandName, setBrandName] = useState(() => (window as { __APEX_BRAND_NAME__?: string }).__APEX_BRAND_NAME__ || 'Apex');
  const [sessionScope, setSessionScope] = useState<SessionScope>(() => (
    initURL.view === 'sessions'
      ? { ...(initURL.task ? { task: initURL.task } : {}), ...(initURL.session ? { sessionID: initURL.session } : {}), ...(initURL.agent ? { agentID: initURL.agent } : {}) }
      : {}
  ));
  const [tasks, setTasks] = useState<AXTask[]>([]);
  const [teams, setTeams] = useState<AgentTeam[]>([]);
  const [gateways, setGateways] = useState<AXGateway[]>([]);
  const [workspaces, setWorkspaces] = useState<AXWorkspace[]>([]);
  const [artifacts, setArtifacts] = useState<ArtifactInfo[]>([]);
  const [artifactBucket, setArtifactBucket] = useState('ax-artifacts');
  const [storageTab, setStorageTab] = useState<StorageTab>(() => (initURL.view === 'storage' && initURL.tab === 'artifacts' ? 'artifacts' : 'workspaces'));
  const [artifactFilter, setArtifactFilter] = useState(() => (initURL.view === 'storage' && initURL.tab === 'artifacts' ? initURL.filter || '' : ''));
  const [platformTab, setPlatformTab] = useState<PlatformTab>(() => (
    initURL.view === 'platform' && initURL.tab && PLATFORM_TABS.has(initURL.tab as PlatformTab) ? initURL.tab as PlatformTab : 'models'
  ));
  const [obsTab, setObsTab] = useState<ObservabilityPageTab>(() => (
    initURL.view === 'observability' && initURL.tab && OBS_TABS.has(initURL.tab as ObservabilityPageTab) ? (initURL.tab as ObservabilityPageTab) : 'overview'
  ));
  const [selectedTask, setSelectedTask] = useState<string | null>(() => initURL.task || localStorage.getItem(SELECTED_TASK_KEY));
  const [debugSession, setDebugSession] = useState<string>(() => (initURL.view === 'debug' ? initURL.session || 'default' : 'default'));
  const [selectedTeamID, setSelectedTeamID] = useState<string>(() => (initURL.view === 'collab' ? initURL.team || '' : ''));
  const [collabSessionID, setCollabSessionID] = useState<string>(() => (initURL.view === 'collab' ? initURL.session || '' : ''));
  const [collabFlowTab, setCollabFlowTab] = useState<'topology' | 'timeline'>(() => (initURL.view === 'collab' && initURL.tab === 'timeline' ? 'timeline' : 'topology'));
  const [capInitialTab, setCapInitialTab] = useState<'skills' | 'mcps' | undefined>(() => (
    initURL.view === 'capabilities' && (initURL.tab === 'skills' || initURL.tab === 'mcps') ? initURL.tab : undefined
  ));
  const [docsSection, setDocsSection] = useState<DocSection>(() => {
    if (initURL.view === 'sdk') return 'sdk';
    if (initURL.view === 'apidocs' && initURL.tab && DOC_SECTIONS.has(initURL.tab as DocSection)) {
      return initURL.tab as DocSection;
    }
    return 'rpc';
  });
  const [createModal, setCreateModal] = useState<CreateModalState>({ open: false });
  const [integrateTask, setIntegrateTask] = useState<string | null>(null);
  const [integrateTeam, setIntegrateTeam] = useState<AgentTeam | null>(null);
  const [registerOpen, setRegisterOpen] = useState(false);
  const [specOpen, setSpecOpen] = useState(false);
  const [previewTarget, setPreviewTarget] = useState<{ key: string; filename: string; downloadPath: string } | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [guestDocsOpen, setGuestDocsOpen] = useState(() => {
    const raw = new URLSearchParams(window.location.search).get('view');
    return raw === 'apidocs' || raw === 'sdk';
  });
  const urlInitializedRef = useRef(false);
  const skipPushRef = useRef(false);

  const standaloneDocs = view === 'apidocs' && Boolean(initURL.standalone || (!currentUser && guestDocsOpen));
  const standaloneSDK = view === 'sdk' && Boolean(initURL.standalone || (!currentUser && guestDocsOpen));
  const isStandalone = standaloneDocs || standaloneSDK;

  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark');
    localStorage.setItem(THEME_KEY, theme);
  }, [theme]);
  useEffect(() => {
    if (!isStandalone && currentUser) localStorage.setItem(VIEW_KEY, view);
  }, [view, isStandalone, currentUser]);
  useEffect(() => {
    if (selectedTask) localStorage.setItem(SELECTED_TASK_KEY, selectedTask);
    else localStorage.removeItem(SELECTED_TASK_KEY);
  }, [selectedTask]);

  const tabs: Partial<Record<NavView, string>> = {
    capabilities: capInitialTab, collab: collabFlowTab, storage: storageTab,
    platform: platformTab, observability: obsTab, apidocs: docsSection,
  };
  const activeTab = tabs[view];

  // Synchronize current navigation & selection state into the URL query string
  useEffect(() => {
    const mode: 'push' | 'replace' = !urlInitializedRef.current || skipPushRef.current ? 'replace' : 'push';
    urlInitializedRef.current = true;
    skipPushRef.current = false;
    writeAppURLState({
      view,
      tenant: activeTenant,
      task: view === 'sessions' ? sessionScope.task : selectedTask || undefined,
      session: view === 'sessions' ? sessionScope.sessionID : view === 'debug' ? debugSession : view === 'collab' ? (selectedTeamID && collabSessionID ? collabSessionID : undefined) : undefined,
      team: view === 'collab' ? selectedTeamID || undefined : undefined,
      agent: view === 'sessions' ? sessionScope.agentID : undefined,
      filter: view === 'storage' && activeTab === 'artifacts' ? artifactFilter || undefined : undefined,
      tab: activeTab,
      standalone: (view === 'apidocs' || view === 'sdk') && initURL.standalone ? true : undefined,
    }, mode);
  }, [view, activeTenant, selectedTask, debugSession, selectedTeamID, collabSessionID, sessionScope, activeTab, artifactFilter, initURL.standalone]);

  // Support browser Back / Forward navigation
  useEffect(() => {
    const onPopState = () => {
      skipPushRef.current = true;
      const st = readAppURLState('hub', localStorage.getItem(SELECTED_TASK_KEY));
      setView(st.view);
      if (st.tenant && st.tenant !== activeTenant) {
        setActiveTenant(st.tenant);
        setActiveTenantState(st.tenant);
      }
      if (st.task !== undefined) setSelectedTask(st.task || null);
      if (st.view === 'debug') setDebugSession(st.session || 'default');
      if (st.view === 'collab') {
        setSelectedTeamID(st.team || '');
        setCollabSessionID(st.session || '');
        setCollabFlowTab(st.tab === 'timeline' ? 'timeline' : 'topology');
      }
      if (st.view === 'sessions') {
        setSessionScope({ ...(st.task ? { task: st.task } : {}), ...(st.session ? { sessionID: st.session } : {}), ...(st.agent ? { agentID: st.agent } : {}) });
      }
      if (st.view === 'storage') {
        setStorageTab(st.tab === 'artifacts' ? 'artifacts' : 'workspaces');
        setArtifactFilter(st.filter || '');
      }
      if (st.view === 'capabilities' && (st.tab === 'skills' || st.tab === 'mcps')) setCapInitialTab(st.tab);
      if (st.view === 'platform') setPlatformTab(st.tab && PLATFORM_TABS.has(st.tab as PlatformTab) ? (st.tab as PlatformTab) : 'models');
      if (st.view === 'observability') setObsTab(st.tab && OBS_TABS.has(st.tab as ObservabilityPageTab) ? (st.tab as ObservabilityPageTab) : 'overview');
      if (st.view === 'apidocs') setDocsSection(st.tab && DOC_SECTIONS.has(st.tab as DocSection) ? (st.tab as DocSection) : 'rpc');
      if (st.view === 'sdk') setDocsSection('sdk');
      setGuestDocsOpen(st.view === 'apidocs' || st.view === 'sdk');
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, [activeTenant]);

  const notify = useCallback((msg: string, kind?: 'ok' | 'err') => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, msg, kind }]);
    setTimeout(() => setToasts((prev) => prev.filter((t) => t.id !== id)), 3400);
  }, []);

  const copyText = useCallback((text: string) => {
    const fallback = () => {
      try {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.setAttribute('readonly', '');
        Object.assign(ta.style, { position: 'fixed', top: '0', left: '0', width: '1px', height: '1px', opacity: '0', pointerEvents: 'none' });
        document.body.appendChild(ta);
        ta.focus({ preventScroll: true });
        ta.select();
        ta.setSelectionRange(0, text.length);
        const ok = document.execCommand('copy');
        document.body.removeChild(ta);
        notify(ok ? t('已复制到剪贴板', 'Copied to clipboard') : t('复制失败，请手动选中复制', 'Copy failed, please copy manually'), ok ? 'ok' : 'err');
      } catch {
        notify(t('复制失败，请手动选中复制', 'Copy failed, please copy manually'), 'err');
      }
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(() => notify(t('已复制到剪贴板', 'Copied to clipboard'), 'ok')).catch(fallback);
    } else fallback();
  }, [notify, t]);

  const syncTenantsFromList = useCallback((list: Tenant[]) => {
    setTenants(list);
    if (!list.length) return;
    const saved = getActiveTenant();
    const match = list.find((t) => t.slug === saved) || list[0];
    if (match.slug !== saved) setActiveTenant(match.slug);
    setActiveTenantState(match.slug);
  }, []);

  const refreshAll = useCallback(async () => {
    const [tenantsRes, infoRes, tasksRes, teamsRes, gwRes, wsRes, artRes] = await Promise.allSettled([
      hubAPI.listTenants(), hubAPI.getInfo(), hubAPI.listTasks(), hubAPI.listTeams(),
      hubAPI.listGateways(), hubAPI.listWorkspaces(), hubAPI.listArtifacts(),
    ]);
    if (tenantsRes.status === 'fulfilled') syncTenantsFromList(tenantsRes.value.tenants || []);
    if (infoRes.status === 'fulfilled') setSysInfo(infoRes.value);
    if (tasksRes.status === 'fulfilled') setTasks(tasksRes.value.tasks || []);
    if (teamsRes.status === 'fulfilled') setTeams(teamsRes.value.teams || []);
    if (gwRes.status === 'fulfilled') setGateways(gwRes.value.gateways || []);
    if (wsRes.status === 'fulfilled') setWorkspaces(wsRes.value.workspaces || []);
    if (artRes.status === 'fulfilled') {
      setArtifacts(artRes.value.artifacts || []);
      if (artRes.value.bucket) setArtifactBucket(artRes.value.bucket);
    }
  }, [syncTenantsFromList]);

  const handleSelectTenant = useCallback((slug: string) => {
    if (!slug || slug === activeTenant) return;
    setActiveTenant(slug);
    setActiveTenantState(slug);
    setSelectedTask(null);
    setSelectedTeamID('');
    setDebugSession('default');
    setSessionScope({});
    setTasks([]); setTeams([]); setGateways([]); setWorkspaces([]); setArtifacts([]);
    notify(t('已切换至租户空间：{slug}', 'Switched to tenant: {slug}', { slug }), 'ok');
  }, [activeTenant, notify, t]);

  useEffect(() => {
    let active = true;
    Promise.allSettled([hubAPI.getPublicMeta(), hubAPI.getMe()])
      .then(([metaRes, meRes]) => {
        if (!active) return;
        if (metaRes.status === 'fulfilled' && metaRes.value?.brand_name) {
          setBrandName(metaRes.value.brand_name);
        }
        if (meRes.status === 'fulfilled') {
          setCurrentUser(meRes.value.user);
          if (meRes.value.brand_name) setBrandName(meRes.value.brand_name);
          if (meRes.value.tenants?.length) syncTenantsFromList(meRes.value.tenants);
        } else {
          setCurrentUser(null);
        }
      })
      .finally(() => { if (active) setAuthReady(true); });
    const onUnauthorized = () => setCurrentUser(null);
    window.addEventListener('apex:unauthorized', onUnauthorized);
    return () => { active = false; window.removeEventListener('apex:unauthorized', onUnauthorized); };
  }, [syncTenantsFromList]);

  const effectiveBrand = sysInfo?.brand_name || brandName || 'Apex';
  const defaultGateway = sysInfo?.default_gateway_name || 'platform-ai-gw';
  useEffect(() => {
    document.title = view === 'apidocs' || standaloneSDK
      ? `${t('开发者文档', 'Developer Docs')} · ${effectiveBrand}`
      : `${effectiveBrand} · Agent Execution`;
  }, [effectiveBrand, view, standaloneSDK, t]);
  useEffect(() => {
    if (!currentUser) return;
    refreshAll();
    const id = setInterval(refreshAll, 10000);
    return () => clearInterval(id);
  }, [currentUser, activeTenant, refreshAll]);

  const handleLogout = useCallback(async () => {
    try { await hubAPI.logout(); } catch { /* ignore */ }
    setCurrentUser(null);
    setView('hub');
  }, []);

  const handleTaskAction = useCallback(async (name: string, action: 'suspend' | 'resume') => {
    try {
      await (action === 'suspend' ? hubAPI.suspendTask(name) : hubAPI.resumeTask(name));
      notify(action === 'suspend' ? t('已休眠 {name}', 'Suspended {name}', { name }) : t('已请求唤醒 {name}', 'Waking {name}', { name }), 'ok');
      setTimeout(refreshAll, 1200);
    } catch (err) { notify(t('操作失败: {err}', 'Action failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [notify, refreshAll, t]);

  const handleDeleteTask = useCallback(async (name: string) => {
    const ok = await confirm({ title: t('删除实例', 'Delete Instance'), target: name, description: t('实例将被销毁，已有产物保留。', 'The instance will be destroyed; existing artifacts are preserved.'), confirmText: t('确认删除', 'Confirm Delete') });
    if (!ok) return;
    try {
      await hubAPI.deleteTask(name);
      if (selectedTask === name) setSelectedTask(null);
      notify(t('已删除 {name}', 'Deleted {name}', { name }), 'ok');
      refreshAll();
    } catch (err) { notify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [confirm, notify, refreshAll, selectedTask, t]);

  const handleDeleteArtifact = useCallback(async (key: string) => {
    const ok = await confirm({ title: t('删除产物', 'Delete Artifact'), target: key, description: t('删除后无法恢复。', 'This action cannot be undone.'), confirmText: t('删除', 'Delete') });
    if (!ok) return;
    try {
      await hubAPI.deleteArtifact(key);
      notify(t('产物已删除', 'Artifact deleted'), 'ok');
      refreshAll();
    } catch (err) { notify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [confirm, notify, refreshAll, t]);

  const openSessions = (scope: SessionScope = {}) => { setSessionScope(scope); setView('sessions'); };
  const openAgent = (name: string) => { setSelectedTask(name); setView('agent-detail'); };
  const openDebug = (name: string) => { setSelectedTask(name); setView('debug'); };
  const filterArtifacts = (name: string) => { setArtifactFilter(name); setStorageTab('artifacts'); setView('storage'); };
  const activeItem = sidebarItemFor(view, activeTab);
  const selectSidebarItem = useCallback((item: SidebarItem) => {
    switch (item) {
      case 'sessions':
        setSessionScope({});
        break;
      case 'workspaces':
      case 'artifacts':
        setStorageTab(item);
        setArtifactFilter('');
        return setView('storage');
      case 'platform':
      case 'runtimes':
      case 'env-profiles':
        setPlatformTab(item === 'platform' ? 'models' : item);
        return setView('platform');
      case 'observability':
        setObsTab('overview');
        break;
    }
    setView(item);
  }, []);
  const toggleTheme = () => setTheme((t) => (t === 'dark' ? 'light' : 'dark'));
  const openCreate = (opts: Omit<CreateModalState, 'open'> = {}) => setCreateModal({ open: true, ...opts });
  const closeCreate = () => setCreateModal({ open: false });
  const openRecreate = (task: AXTask) => openCreate({ recreateTask: task });
  const openDeployTemplate = (tplID: string) => openCreate({ preset: tplID, lockRunner: true });
  const navigateToTarget = (target: 'skills' | 'mcps' | 'env-profiles') => {
    if (target === 'env-profiles') {
      setPlatformTab('env-profiles');
      return setView('platform');
    }
    setCapInitialTab(target);
    setView('capabilities');
  };

  const templates = useMemo(() => (sysInfo?.templates ?? []).map((tpl) => localizeTemplate(tpl, lang)), [sysInfo?.templates, lang]);
  const models = sysInfo?.models ?? [];
  const isAdmin = currentUser?.role === 'admin';
  const tenantRole = tenants.find((t) => t.slug === activeTenant)?.member_role;
  useEffect(() => {
    if (view === 'resources' && currentUser && !isAdmin) {
      skipPushRef.current = true;
      setObsTab('overview');
      setView('observability');
    }
  }, [view, currentUser, isAdmin]);

  const toastOverlay = (
    <div className="fixed right-5 bottom-5 z-50 flex flex-col gap-2">
      {toasts.map((t) => (
        <div
          key={t.id}
          className={`rounded-lg border px-3.5 py-2.5 text-xs font-medium shadow-lg ${
            t.kind === 'ok' ? 'border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-500/30 dark:bg-emerald-950 dark:text-emerald-200'
              : t.kind === 'err' ? 'border-red-200 bg-red-50 text-red-800 dark:border-red-500/30 dark:bg-red-950 dark:text-red-200'
                : 'border-slate-200 bg-white text-slate-800 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100'
          }`}
        >
          {t.msg}
        </div>
      ))}
    </div>
  );

  if (!authReady) {
    return <div className="grid h-screen w-screen place-items-center bg-slate-100 text-xs text-slate-500 dark:bg-zinc-950 dark:text-zinc-400">{t('正在校验登录态...', 'Verifying session...')}</div>;
  }
  if (!currentUser) {
    if (guestDocsOpen && (view === 'apidocs' || view === 'sdk')) {
      return (
        <div className="flex h-screen w-screen overflow-hidden bg-slate-50 text-slate-900 dark:bg-zinc-950 dark:text-zinc-100">
          <main className="min-w-0 flex-1 overflow-hidden">
            {view === 'sdk' ? (
              <SDKPage tasks={[]} standalone brandName={effectiveBrand} onCopy={copyText} />
            ) : (
              <APIDocsPage
                tasks={[]}
                teams={[]}
                section={docsSection}
                onSectionChange={setDocsSection}
                standalone
                brandName={effectiveBrand}
                theme={theme}
                onToggleTheme={toggleTheme}
                defaultGateway={defaultGateway}
                defaultBaseURL={sysInfo?.default_ai_base_url || 'https://api.openai.com/v1'}
                onCopy={copyText}
              />
            )}
          </main>
          {toastOverlay}
        </div>
      );
    }
    return (
      <LoginPage
        brandName={effectiveBrand} theme={theme} onToggleTheme={toggleTheme}
        onOpenDocs={() => { setDocsSection('rpc'); setGuestDocsOpen(true); setView('apidocs'); }}
        onLoggedIn={(u) => { setGuestDocsOpen(false); setCurrentUser(u); notify(t('已登录：{name}', 'Signed in as {name}', { name: u.display_name || u.username }), 'ok'); }}
      />
    );
  }

  return (
    <div className="flex h-screen w-screen overflow-hidden bg-slate-100/90 text-slate-900 dark:bg-zinc-950 dark:text-zinc-100">
      {!isStandalone && (
        <Sidebar
          activeItem={activeItem} onSelectItem={selectSidebarItem}
          theme={theme} onToggleTheme={toggleTheme}
          currentUser={currentUser} tenants={tenants} activeTenant={activeTenant}
          onSelectTenant={handleSelectTenant} onLogout={handleLogout} brandName={effectiveBrand}
        />
      )}

      <div className={isStandalone ? 'flex min-w-0 flex-1' : 'flex min-w-0 flex-1 py-2.5 pr-2.5 pl-0'}>
        <main className={isStandalone ? 'min-w-0 flex-1 overflow-hidden bg-slate-50/60 dark:bg-zinc-900/60' : 'min-w-0 flex-1 overflow-hidden rounded-2xl border border-slate-200/90 bg-slate-50/60 shadow-xs dark:border-zinc-800 dark:bg-zinc-900/60'}>
          {view === 'sessions' && <SessionsPage key={activeTenant} tasks={tasks} workspaces={workspaces} models={models} canManage={isAdmin || ['admin', 'developer'].includes(tenantRole || '')} onPreviewArtifact={setPreviewTarget} scope={sessionScope} onScopeChange={setSessionScope} onOpenAgent={openAgent} onApprovalsChanged={refreshAll} onCopy={copyText} onNotify={notify} />}
          {view === 'memories' && <MemoriesPage key={activeTenant} models={models} isAdmin={isAdmin} canManage={isAdmin || ['admin', 'developer'].includes(tenantRole || '')} onNotify={notify} />}
          {view === 'capabilities' && <CapabilitiesPage gateways={gateways} defaultGateway={defaultGateway} initialTab={capInitialTab} onTabChange={setCapInitialTab} isAdmin={isAdmin} canManage={isAdmin || tenantRole !== 'caller'} onNotify={notify} />}
          {view === 'collab' && <CollabPage teams={teams} templates={templates} models={models} gateways={gateways} workspaces={workspaces} defaultGateway={defaultGateway} selectedTeamID={selectedTeamID} onSelectTeamID={(id) => { setSelectedTeamID(id); if (!id) setCollabSessionID(''); }} selectedSessionID={collabSessionID} onSelectSessionID={setCollabSessionID} flowTab={collabFlowTab} onFlowTabChange={setCollabFlowTab} isAdmin={isAdmin} onRefresh={refreshAll} onOpenDebug={openDebug} onOpenIntegrateTeam={setIntegrateTeam} onPreviewArtifact={setPreviewTarget} onNotify={notify} />}
          {view === 'hub' && <AgentHubPage tasks={tasks} templates={templates} gateways={gateways} artifactCount={artifacts.length} isAdmin={isAdmin} onRefresh={refreshAll} onOpenCreate={() => openCreate()} onOpenDetail={openAgent} onOpenIntegrate={setIntegrateTask} onOpenDebug={openDebug} onFilterArtifacts={filterArtifacts} onTaskAction={handleTaskAction} onRecreateTask={openRecreate} onDeleteTask={handleDeleteTask} />}
          {view === 'agent-detail' && selectedTask && (
            <AgentDetailPage
              key={`${activeTenant}:${selectedTask}`} taskName={selectedTask} tasks={tasks} models={models}
              onOpenSessions={(task, sessionID) => openSessions({ task: task || selectedTask, sessionID })}
              onBack={() => setView('hub')} onOpenDebug={openDebug} onOpenIntegrate={setIntegrateTask}
              onFilterArtifacts={filterArtifacts} onTaskAction={handleTaskAction} onRecreateTask={openRecreate}
              onDeleteTask={async (name) => { await handleDeleteTask(name); setView('hub'); }}
              onOpenAgent={openAgent} onCopy={copyText} onNotify={notify}
            />
          )}
          {view === 'webhooks' && (
            <WebhooksPage key={activeTenant} tasks={tasks} canManage={isAdmin || tenantRole === 'admin' || tenantRole === 'developer'} onNotify={notify} />
          )}
          {view === 'resources' && isAdmin && (
            <SystemResourcesPage key={activeTenant} activeTenant={activeTenant} sysInfo={sysInfo} onOpenAgent={openAgent} onRefreshAll={refreshAll} onNotify={notify} />
          )}
          {view === 'observability' && (
            <ObservabilityPage
              key={activeTenant}
              tab={obsTab}
              onTabChange={setObsTab}
              onOpenAgent={openAgent}
              onOpenSessions={(task, sessionID) => openSessions({ task, sessionID })}
              onOpenApplication={(agentID) => openSessions({ agentID })}
              onCopy={copyText}
              onNotify={notify}
            />
          )}
          {view === 'debug' && <DebugPage key={activeTenant} tasks={tasks} selectedTask={selectedTask} initialSession={debugSession} canManage={isAdmin || ['admin', 'developer'].includes(tenantRole || '')} onSelectTask={setSelectedTask} onSessionChange={setDebugSession} onRefreshTasks={refreshAll} onOpenIntegrate={setIntegrateTask} onPreviewArtifact={setPreviewTarget} onTaskAction={handleTaskAction} onRecreateTask={openRecreate} onDeleteTask={handleDeleteTask} onCopy={copyText} onNotify={notify} />}
          {view === 'storage' && (
            <StoragePage
              tab={storageTab}
              onTabChange={setStorageTab}
              gateways={gateways}
              workspaces={workspaces}
              artifacts={artifacts}
              tasks={tasks}
              bucket={artifactBucket}
              artifactFilter={artifactFilter}
              onArtifactFilterChange={setArtifactFilter}
              defaultGateway={defaultGateway}
              isAdmin={isAdmin}
              onRefresh={refreshAll}
              onDeployWorkspace={(wsName) => {
                const img = workspaces.find((w) => w.metadata.name === wsName)?.spec?.profile?.image || '';
                openCreate({ preset: img.includes('ax-omp-runner') ? 'omp' : img.includes('ax-pi-runner') ? 'pi' : 'builtin-react', presetWS: wsName });
              }}
              onOpenAgent={openAgent}
              onPreviewArtifact={setPreviewTarget}
              onDeleteArtifact={handleDeleteArtifact}
              onCopy={copyText}
              onNotify={notify}
            />
          )}
          {view === 'platform' && (
            <PlatformConfigPage
              models={models}
              gateways={gateways}
              templates={templates}
              sysInfo={sysInfo}
              currentUser={currentUser}
              tenantRole={tenantRole}
              tab={platformTab}
              onTabChange={setPlatformTab}
              onOpenRegister={() => setRegisterOpen(true)}
              onDeployTemplate={openDeployTemplate}
              onCopy={copyText}
              onRefresh={refreshAll}
              onNotify={notify}
            />
          )}
          {(view === 'apidocs' || (view === 'sdk' && !standaloneSDK)) && (
            <APIDocsPage
              tasks={tasks}
              teams={teams}
              section={docsSection}
              onSectionChange={setDocsSection}
              standalone={standaloneDocs}
              brandName={effectiveBrand}
              theme={theme}
              onToggleTheme={toggleTheme}
              defaultGateway={defaultGateway}
              defaultBaseURL={sysInfo?.default_ai_base_url || 'https://api.openai.com/v1'}
              onCopy={copyText}
            />
          )}
          {view === 'sdk' && standaloneSDK && <SDKPage tasks={tasks} standalone brandName={effectiveBrand} onCopy={copyText} />}
          {view === 'auth' && <AuthManagePage currentUser={currentUser} tenants={tenants} activeTenant={activeTenant} tasks={tasks} onSelectTenant={handleSelectTenant} onRefreshTenants={refreshAll} onCopy={copyText} onNotify={notify} />}
        </main>
      </div>

      <CreateAgentModal
        open={createModal.open} presetRunner={createModal.preset} presetWorkspace={createModal.presetWS}
        lockRunner={Boolean(createModal.lockRunner)} recreateTask={createModal.recreateTask ?? null}
        existingTasks={tasks} templates={templates} models={models} gateways={gateways} workspaces={workspaces}
        defaultGateway={defaultGateway} defaultModel={sysInfo?.default_model || 'gpt-4o-mini'}
        defaultBaseURL={sysInfo?.default_ai_base_url || 'https://api.openai.com/v1'}
        defaultTaskCPU={sysInfo?.default_task_cpu || '500m'} defaultTaskMemory={sysInfo?.default_task_memory || '1Gi'}
        onClose={closeCreate}
        onNavigate={(target) => { closeCreate(); navigateToTarget(target); }}
        onCreated={(name, recreated) => { closeCreate(); refreshAll(); if (!recreated) setIntegrateTask(name); }}
        onNotify={notify}
      />
      <IntegrateModal taskName={integrateTask} onClose={() => setIntegrateTask(null)} onOpenDebug={openDebug} onCopy={copyText} />
      <TeamIntegrateModal team={integrateTeam} onClose={() => setIntegrateTeam(null)} onCopy={copyText} />
      <RegisterTemplateModal open={registerOpen} onClose={() => setRegisterOpen(false)} onOpenSpec={() => setSpecOpen(true)} onNavigate={(t) => { setRegisterOpen(false); navigateToTarget(t); }} onRegistered={refreshAll} onNotify={notify} />
      <SpecModal open={specOpen} onClose={() => setSpecOpen(false)} onOpenRegister={() => setRegisterOpen(true)} onCopy={copyText} />
      <ArtifactPreviewModal target={previewTarget} onClose={() => setPreviewTarget(null)} onCopy={copyText} />

      {toastOverlay}
    </div>
  );
}
