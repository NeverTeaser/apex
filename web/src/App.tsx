import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertCircle, RefreshCw, ShieldAlert, X } from 'lucide-react';
import { InlineApprovalBar } from './components/ApprovalBanner';
import { CommandPalette, recordRecentAgent } from './components/CommandPalette';
import {
  ArtifactPreviewModal, IntegrateModal,
  RegisterTemplateModal, SpecModal, TeamIntegrateModal,
} from './components/Modals';
import { useConfirm } from './components/ConfirmDialog';
import { PlatformCopilotDrawer, type CopilotLaunchOptions } from './components/PlatformCopilotDrawer';
import { Sidebar } from './components/Sidebar';
import { Btn, MobileSidebarContext, Modal } from './components/ui';
import { APP_HOME, getActiveTenant, hubAPI, setActiveTenant } from './lib/api';
import { localizeTemplate, useI18n } from './lib/i18n';
import { buildAppURLSearch, normalizeNavView, normalizeSessionTab, readAppURLState, sidebarItemFor, writeAppURLState, type NavView, type SidebarItem } from './lib/urlState';
import { AgentDetailPage } from './pages/AgentDetailPage';
import { AgentEditorPage } from './pages/AgentEditorPage';
import { AgentHubPage } from './pages/AgentHubPage';
import { APIDocsPage, type DocSection } from './pages/APIDocsPage';
import { AuthManagePage } from './pages/AuthManagePage';
import { CapabilitiesPage } from './pages/CapabilitiesPage';
import { CollabPage } from './pages/CollabPage';
import { EnvProfilesPage } from './pages/EnvProfilesPage';
import { MemoriesPage } from './pages/MemoriesPage';
import { LoginPage } from './pages/LoginPage';
import { ObservabilityPage, type ObservabilityPageTab } from './pages/ObservabilityPage';
import { PlatformConfigPage, type PlatformTab } from './pages/PlatformConfigPage';
import { RuntimesPage } from './pages/RuntimesPage';
import type { SandboxDetailTab } from './components/SandboxDetailView';
import { SandboxesPage, type SandboxPageTab } from './pages/SandboxesPage';
import { SystemResourcesPage } from './pages/SystemResourcesPage';
import { SDKPage } from './pages/SDKPage';
import { SessionsPage, type SessionScope } from './pages/SessionsPage';
import { StoragePage, type StorageTab } from './pages/StoragePage';
import { WebhooksPage } from './pages/WebhooksPage';
import type { AXGateway, AXTask, AXWorkspace, AgentTeam, ArtifactInfo, SystemInfo, Tenant, ToolApproval, User } from './types/api';

interface Toast { id: number; msg: string; kind?: 'ok' | 'err' }
interface AgentEditorState {
  preset?: string;
  presetWS?: string;
  lockRunner?: boolean;
  recreateTask?: AXTask | null;
  editTaskName?: string;
  returnView?: NavView;
}

const THEME_KEY = 'ax_agent_hub_theme';
const VIEW_KEY = 'apex_active_view';
const SELECTED_TASK_KEY = 'apex_selected_task';

const DOC_SECTIONS = new Set<DocSection>(['rpc', 'a2a', 'sdk', 'protocols', 'skill', 'spec', 'openapi']);
const PLATFORM_TABS = new Set<PlatformTab>(['models', 'gw']);
const OBS_TABS = new Set<ObservabilityPageTab>(['overview', 'traces']);
const SANDBOX_TABS = new Set<SandboxPageTab>(['instances', 'execute', 'files', 'templates']);
const SANDBOX_DETAIL_TABS = new Set<SandboxDetailTab>(['overview', 'files', 'debug']);

function readInitialURLState() {
  const savedTask = localStorage.getItem(SELECTED_TASK_KEY);
  const savedMapped = normalizeNavView(localStorage.getItem(VIEW_KEY));
  const fallbackView: NavView = savedMapped && savedMapped.view !== 'apidocs' && savedMapped.view !== 'sdk' && savedMapped.view !== 'agent-create' && (savedMapped.view !== 'agent-detail' || Boolean(savedTask)) ? savedMapped.view : 'hub';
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
  const [tenantsLoaded, setTenantsLoaded] = useState(false);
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
      ? {
          ...(initURL.task ? { task: initURL.task } : {}),
          ...(initURL.session ? { sessionID: initURL.session } : {}),
          ...(initURL.session && normalizeSessionTab(initURL.tab) ? { tab: normalizeSessionTab(initURL.tab) } : {}),
        }
      : {}
  ));
  const [tasks, setTasks] = useState<AXTask[]>([]);
  const [teams, setTeams] = useState<AgentTeam[]>([]);
  const [gateways, setGateways] = useState<AXGateway[]>([]);
  const [workspaces, setWorkspaces] = useState<AXWorkspace[]>([]);
  const [artifacts, setArtifacts] = useState<ArtifactInfo[]>([]);
  const [pendingApprovals, setPendingApprovals] = useState<ToolApproval[]>([]);
  const [approvalsOpen, setApprovalsOpen] = useState(false);
  const [initialLoading, setInitialLoading] = useState(true);
  const [refreshError, setRefreshError] = useState('');
  const [artifactBucket, setArtifactBucket] = useState('ax-artifacts');
  const [storageTab, setStorageTab] = useState<StorageTab>(() => (initURL.view === 'storage' && initURL.tab === 'artifacts' ? 'artifacts' : 'workspaces'));
  const [artifactFilter, setArtifactFilter] = useState(() => (initURL.view === 'storage' && initURL.tab === 'artifacts' ? initURL.filter || '' : ''));
  const [platformTab, setPlatformTab] = useState<PlatformTab>(() => (
    initURL.view === 'platform' && initURL.tab && PLATFORM_TABS.has(initURL.tab as PlatformTab) ? initURL.tab as PlatformTab : 'models'
  ));
  const [obsTab, setObsTab] = useState<ObservabilityPageTab>(() => (
    initURL.view === 'observability' && initURL.tab && OBS_TABS.has(initURL.tab as ObservabilityPageTab) ? (initURL.tab as ObservabilityPageTab) : 'overview'
  ));
  const [sandboxTab, setSandboxTab] = useState<SandboxPageTab>(() => (
    initURL.view === 'sandboxes' && !initURL.task && initURL.tab && SANDBOX_TABS.has(initURL.tab as SandboxPageTab) ? (initURL.tab as SandboxPageTab) : 'instances'
  ));
  const [sandboxInstance, setSandboxInstance] = useState<{ taskName: string; tab: SandboxDetailTab } | null>(() => (
    initURL.view === 'sandboxes' && initURL.task
      ? {
          taskName: initURL.task,
          tab: initURL.tab && SANDBOX_DETAIL_TABS.has(initURL.tab as SandboxDetailTab) ? (initURL.tab as SandboxDetailTab) : 'overview',
        }
      : null
  ));
  const [selectedTask, setSelectedTask] = useState<string | null>(() => initURL.task || localStorage.getItem(SELECTED_TASK_KEY));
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
  const [editorState, setEditorState] = useState<AgentEditorState>(() => (
    initURL.view === 'agent-create' && initURL.task ? { editTaskName: initURL.task, returnView: 'hub' } : {}
  ));
  const [integrateTask, setIntegrateTask] = useState<string | null>(null);
  const [integrateTeam, setIntegrateTeam] = useState<AgentTeam | null>(null);
  const [registerOpen, setRegisterOpen] = useState(false);
  const [specOpen, setSpecOpen] = useState(false);
  const [previewTarget, setPreviewTarget] = useState<{ key: string; filename: string; downloadPath: string } | null>(null);
  const [copilotOpen, setCopilotOpen] = useState(false);
  const [copilotLaunch, setCopilotLaunch] = useState<CopilotLaunchOptions | null>(null);
  const [cmdOpen, setCmdOpen] = useState(false);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const dirtyGuardRef = useRef<(() => Promise<boolean>) | null>(null);
  const [guestDocsOpen, setGuestDocsOpen] = useState(() => {
    const raw = new URLSearchParams(window.location.search).get('view');
    return raw === 'apidocs' || raw === 'sdk';
  });
  const urlInitializedRef = useRef(false);
  const lastRouteKeyRef = useRef<string | null>(null);
  const poppedRouteKeyRef = useRef<string | null>(null);
  const forceReplaceRef = useRef(false);
  const refreshGenRef = useRef(0);

  const standaloneDocs = view === 'apidocs' && Boolean(initURL.standalone || (!currentUser && guestDocsOpen));
  const standaloneSDK = view === 'sdk' && Boolean(initURL.standalone || (!currentUser && guestDocsOpen));
  const isStandalone = standaloneDocs || standaloneSDK;

  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark');
    localStorage.setItem(THEME_KEY, theme);
  }, [theme]);
  useEffect(() => {
    if (!isStandalone && currentUser && view !== 'agent-create') localStorage.setItem(VIEW_KEY, view);
  }, [view, isStandalone, currentUser]);
  useEffect(() => {
    if (selectedTask) localStorage.setItem(SELECTED_TASK_KEY, selectedTask);
    else localStorage.removeItem(SELECTED_TASK_KEY);
  }, [selectedTask]);

  const tabs: Partial<Record<NavView, string>> = {
    sessions: sessionScope.sessionID && sessionScope.tab && sessionScope.tab !== 'traces' ? sessionScope.tab : undefined,
    capabilities: capInitialTab, collab: collabFlowTab, storage: storageTab,
    sandboxes: sandboxInstance ? sandboxInstance.tab : sandboxTab,
    platform: platformTab, observability: obsTab, apidocs: docsSection,
  };
  const activeTab = tabs[view];

  const editTargetName = editorState.recreateTask?.metadata.name || editorState.editTaskName || '';
  const primaryRouteKey = [
    view,
    activeTenant,
    view === 'agent-detail' ? (selectedTask || '') : view === 'agent-create' ? (editTargetName || 'new') : '',
    view === 'sessions' ? (sessionScope.sessionID ? `${sessionScope.task || ''}:${sessionScope.sessionID}` : '') : '',
    view === 'collab' ? `${selectedTeamID}:${collabSessionID}` : '',
    view === 'storage' ? storageTab : '',
    view === 'sandboxes' ? `${sandboxInstance?.taskName || ''}:${sandboxInstance ? sandboxInstance.tab : sandboxTab}` : '',
  ].join('|');

  // Synchronize current navigation & selection state into the URL query string
  useEffect(() => {
    const isPopped = poppedRouteKeyRef.current === primaryRouteKey;
    poppedRouteKeyRef.current = null;
    const forceReplace = forceReplaceRef.current;
    forceReplaceRef.current = false;
    const routeChanged = lastRouteKeyRef.current !== null && lastRouteKeyRef.current !== primaryRouteKey;
    const mode: 'push' | 'replace' = !urlInitializedRef.current || isPopped || forceReplace || !routeChanged ? 'replace' : 'push';
    urlInitializedRef.current = true;
    lastRouteKeyRef.current = primaryRouteKey;
    writeAppURLState({
      view,
      tenant: activeTenant,
      task: view === 'sessions'
        ? sessionScope.task
        : view === 'sandboxes'
          ? (sandboxInstance?.taskName || undefined)
          : view === 'agent-create'
            ? (editTargetName || undefined)
            : selectedTask || undefined,
      session: view === 'sessions' ? sessionScope.sessionID : view === 'collab' ? (selectedTeamID && collabSessionID ? collabSessionID : undefined) : undefined,
      team: view === 'collab' ? selectedTeamID || undefined : undefined,
      filter: view === 'storage' && activeTab === 'artifacts' ? artifactFilter || undefined : undefined,
      tab: activeTab,
      standalone: (view === 'apidocs' || view === 'sdk') && initURL.standalone ? true : undefined,
    }, mode);
  }, [primaryRouteKey, view, activeTenant, selectedTask, editTargetName, selectedTeamID, collabSessionID, sessionScope, sandboxInstance, activeTab, artifactFilter, initURL.standalone]);

  const resetTenantState = useCallback(() => {
    refreshGenRef.current += 1;
    setSelectedTask(null);
    setSelectedTeamID('');
    setCollabSessionID('');
    setSessionScope({});
    setSandboxInstance(null);
    setArtifactFilter('');
    setEditorState({});
    setIntegrateTask(null);
    setIntegrateTeam(null);
    setRegisterOpen(false);
    setPreviewTarget(null);
    setTasks([]);
    setTeams([]);
    setGateways([]);
    setWorkspaces([]);
    setArtifacts([]);
    setPendingApprovals([]);
    setApprovalsOpen(false);
    setInitialLoading(true);
    setRefreshError('');
    setSysInfo((prev) => (prev ? { ...prev, models: [], templates: prev.templates.filter((tpl) => tpl.builtin) } : prev));
  }, []);

  // Support browser Back / Forward navigation
  useEffect(() => {
    const onPopState = () => {
      const st = readAppURLState('hub', localStorage.getItem(SELECTED_TASK_KEY));
      const nextTenant = st.tenant || 'default';
      const nextStorageTab: StorageTab = st.tab === 'artifacts' ? 'artifacts' : 'workspaces';
      const nextSandboxTab: SandboxPageTab = !st.task && st.tab && SANDBOX_TABS.has(st.tab as SandboxPageTab) ? (st.tab as SandboxPageTab) : 'instances';
      const nextSandboxDetailTab: SandboxDetailTab = st.task && st.tab && SANDBOX_DETAIL_TABS.has(st.tab as SandboxDetailTab) ? (st.tab as SandboxDetailTab) : 'overview';
      poppedRouteKeyRef.current = [
        st.view,
        nextTenant,
        st.view === 'agent-detail' ? (st.task || '') : st.view === 'agent-create' ? (st.task || 'new') : '',
        st.view === 'sessions' ? (st.session ? `${st.task || ''}:${st.session}` : '') : '',
        st.view === 'collab' ? `${st.team || ''}:${st.session || ''}` : '',
        st.view === 'storage' ? nextStorageTab : '',
        st.view === 'sandboxes' ? `${st.task || ''}:${st.task ? nextSandboxDetailTab : nextSandboxTab}` : '',
      ].join('|');
      if (nextTenant !== activeTenant) {
        setActiveTenant(nextTenant);
        resetTenantState();
        setActiveTenantState(nextTenant);
      }
      setView(st.view);
      if (st.view === 'agent-create') {
        setEditorState(st.task ? { editTaskName: st.task, returnView: 'hub' } : { returnView: 'hub' });
      }
      if (st.task !== undefined && st.view !== 'agent-create' && st.view !== 'sandboxes') setSelectedTask(st.task || null);
      if (st.view === 'sandboxes') {
        if (st.task) {
          setSandboxInstance({ taskName: st.task, tab: nextSandboxDetailTab });
        } else {
          setSandboxInstance(null);
          setSandboxTab(nextSandboxTab);
        }
      } else {
        setSandboxInstance(null);
      }
      if (st.view === 'collab') {
        setSelectedTeamID(st.team || '');
        setCollabSessionID(st.session || '');
        setCollabFlowTab(st.tab === 'timeline' ? 'timeline' : 'topology');
      } else {
        setSelectedTeamID('');
        setCollabSessionID('');
      }
      if (st.view === 'sessions') {
        setSessionScope({
          ...(st.task ? { task: st.task } : {}),
          ...(st.session ? { sessionID: st.session } : {}),
          ...(st.session && normalizeSessionTab(st.tab) ? { tab: normalizeSessionTab(st.tab) } : {}),
        });
      } else {
        setSessionScope({});
      }
      if (st.view === 'storage') {
        setStorageTab(nextStorageTab);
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
  }, [activeTenant, resetTenantState]);

  const dismissToast = useCallback((id: number) => {
    setToasts((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const notify = useCallback((msg: string, kind?: 'ok' | 'err') => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, msg, kind }]);
    setTimeout(() => setToasts((prev) => prev.filter((item) => item.id !== id)), kind === 'err' ? 6000 : 3600);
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
    setTenantsLoaded(true);
    if (!list.length) return;
    const saved = getActiveTenant();
    const match = list.find((t) => t.slug === saved) || list[0];
    if (match.slug !== saved) {
      forceReplaceRef.current = true;
      setActiveTenant(match.slug);
    }
    setActiveTenantState(match.slug);
  }, []);

  const refreshAll = useCallback(async () => {
    const gen = ++refreshGenRef.current;
    const reqTenant = getActiveTenant();
    const [tenantsRes, infoRes, tasksRes, teamsRes, gwRes, wsRes, artRes, appRes] = await Promise.allSettled([
      hubAPI.listTenants(), hubAPI.getInfo(), hubAPI.listTasks(), hubAPI.listTeams(),
      hubAPI.listGateways(), hubAPI.listWorkspaces(), hubAPI.listArtifacts(),
      hubAPI.listApprovals({ status: 'pending', limit: 20 }),
    ]);
    if (gen !== refreshGenRef.current || reqTenant !== getActiveTenant()) return;
    setInitialLoading(false);
    if (tenantsRes.status === 'fulfilled') syncTenantsFromList(tenantsRes.value.tenants || []);
    else setTenantsLoaded(true);
    if (infoRes.status === 'fulfilled') setSysInfo(infoRes.value);
    if (tasksRes.status === 'fulfilled') setTasks(tasksRes.value.tasks || []);
    if (teamsRes.status === 'fulfilled') setTeams(teamsRes.value.teams || []);
    if (gwRes.status === 'fulfilled') setGateways(gwRes.value.gateways || []);
    if (wsRes.status === 'fulfilled') setWorkspaces(wsRes.value.workspaces || []);
    if (artRes.status === 'fulfilled') {
      setArtifacts(artRes.value.artifacts || []);
      if (artRes.value.bucket) setArtifactBucket(artRes.value.bucket);
    }
    if (appRes.status === 'fulfilled') {
      setPendingApprovals((appRes.value.approvals || []).filter((a) => String(a.status ?? 'pending') === 'pending'));
    }
    const coreFailure = tasksRes.status === 'rejected'
      ? tasksRes.reason
      : infoRes.status === 'rejected'
        ? infoRes.reason
        : null;
    if (coreFailure) {
      setRefreshError(coreFailure instanceof Error ? coreFailure.message : String(coreFailure));
    } else {
      setRefreshError('');
    }
  }, [syncTenantsFromList]);

  const handleSelectTenant = useCallback((slug: string) => {
    if (!slug || slug === activeTenant) return;
    const proceed = () => {
      setActiveTenant(slug);
      resetTenantState();
      setView((prev) => (prev === 'agent-detail' || prev === 'agent-create' ? 'hub' : prev));
      setActiveTenantState(slug);
      notify(t('已切换至租户空间：{slug}', 'Switched to tenant: {slug}', { slug }), 'ok');
    };
    const guard = dirtyGuardRef.current;
    if (guard) {
      void guard().then((ok) => { if (ok) proceed(); });
      return;
    }
    proceed();
  }, [activeTenant, resetTenantState, notify, t]);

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
          setTenantsLoaded(false);
        }
      })
      .finally(() => { if (active) setAuthReady(true); });
    const onUnauthorized = () => { setCurrentUser(null); setTenants([]); setTenantsLoaded(false); };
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
    if (!currentUser || isStandalone) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setCmdOpen((v) => !v);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [currentUser, isStandalone]);

  useEffect(() => {
    if (!currentUser) return;
    void refreshAll();
    const id = setInterval(() => {
      if (!document.hidden) void refreshAll();
    }, 10000);
    return () => clearInterval(id);
  }, [currentUser, activeTenant, refreshAll]);

  const handleLogout = useCallback(async () => {
    try { await hubAPI.logout(); } catch { /* ignore */ }
    setCurrentUser(null);
    setTenants([]);
    setTenantsLoaded(false);
    setView('hub');
  }, []);

  const handleTaskAction = useCallback(async (name: string, action: 'suspend' | 'resume') => {
    try {
      await (action === 'suspend' ? hubAPI.suspendTask(name) : hubAPI.resumeTask(name));
      notify(action === 'suspend' ? t('已休眠 {name}', 'Suspended {name}', { name }) : t('已请求唤醒 {name}', 'Waking {name}', { name }), 'ok');
      setTimeout(refreshAll, 1200);
    } catch (err) { notify(t('操作失败: {err}', 'Action failed: {err}', { err: (err as Error).message }), 'err'); }
  }, [notify, refreshAll, t]);

  const handleDeleteTask = useCallback(async (name: string): Promise<boolean> => {
    const ok = await confirm({ title: t('删除实例', 'Delete Instance'), target: name, description: t('实例将被销毁，已有产物保留。', 'The instance will be destroyed; existing artifacts are preserved.'), confirmText: t('确认删除', 'Confirm Delete') });
    if (!ok) return false;
    try {
      await hubAPI.deleteTask(name);
      if (selectedTask === name) setSelectedTask(null);
      notify(t('已删除 {name}', 'Deleted {name}', { name }), 'ok');
      void refreshAll();
      return true;
    } catch (err) {
      notify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err');
      return false;
    }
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

  const handleBatchTaskAction = useCallback(async (names: string[], action: 'suspend' | 'resume' | 'delete') => {
    if (!names.length) return;
    if (action === 'delete') {
      const ok = await confirm({
        title: t('批量删除实例', 'Delete Selected Instances'),
        target: t('{n} 个实例', '{n} instances', { n: names.length }),
        targets: names,
        description: t('所选实例将被销毁，已有产物保留。', 'Selected instances will be destroyed; existing artifacts are preserved.'),
        confirmText: t('确认删除', 'Confirm Delete'),
        requireInput: 'delete',
      });
      if (!ok) return;
    }
    const results = await Promise.allSettled(
      names.map((name) => (
        action === 'suspend'
          ? hubAPI.suspendTask(name)
          : action === 'resume'
            ? hubAPI.resumeTask(name)
            : hubAPI.deleteTask(name)
      )),
    );
    const okCount = results.filter((r) => r.status === 'fulfilled').length;
    const failCount = results.length - okCount;
    if (action === 'delete' && selectedTask && names.includes(selectedTask)) {
      setSelectedTask(null);
    }
    const label = action === 'suspend'
      ? t('休眠', 'suspended')
      : action === 'resume'
        ? t('唤醒', 'resumed')
        : t('删除', 'deleted');
    if (failCount === 0) {
      notify(t('已批量{action} {n} 个实例', 'Batch {action} {n} instances', { action: label, n: okCount }), 'ok');
    } else {
      notify(t('批量{action}完成：成功 {ok} 个，失败 {fail} 个', 'Batch {action}: {ok} succeeded, {fail} failed', { action: label, ok: okCount, fail: failCount }), okCount > 0 ? 'ok' : 'err');
    }
    setTimeout(refreshAll, action === 'delete' ? 300 : 1200);
  }, [confirm, notify, refreshAll, selectedTask, t]);

  const handleBatchDeleteArtifacts = useCallback(async (keys: string[]) => {
    if (!keys.length) return;
    const ok = await confirm({
      title: t('批量删除产物', 'Delete Selected Artifacts'),
      target: t('{n} 份产物', '{n} artifacts', { n: keys.length }),
      description: t('删除后无法恢复。', 'This action cannot be undone.'),
      confirmText: t('确认删除', 'Confirm Delete'),
    });
    if (!ok) return;
    const results = await Promise.allSettled(keys.map((key) => hubAPI.deleteArtifact(key)));
    const okCount = results.filter((r) => r.status === 'fulfilled').length;
    const failCount = results.length - okCount;
    if (failCount === 0) {
      notify(t('已删除 {n} 份产物', 'Deleted {n} artifacts', { n: okCount }), 'ok');
    } else {
      notify(t('批量删除完成：成功 {ok} 份，失败 {fail} 份', 'Batch delete: {ok} succeeded, {fail} failed', { ok: okCount, fail: failCount }), okCount > 0 ? 'ok' : 'err');
    }
    void refreshAll();
  }, [confirm, notify, refreshAll, t]);

  const openSessions = (scope: SessionScope = {}) => { setSessionScope(scope); setView('sessions'); };
  const openAgent = (name: string) => { recordRecentAgent(name); setSelectedTask(name); setView('agent-detail'); };
  const openDebug = (name: string, sessionID = 'default') => { recordRecentAgent(name); setSelectedTask(name); setSessionScope({ task: name, sessionID: sessionID || 'default', tab: 'chat' }); setView('sessions'); };
  const openCopilot = useCallback((opts?: Omit<CopilotLaunchOptions, 'nonce'>) => {
    setCopilotOpen(true);
    if (opts) setCopilotLaunch({ ...opts, nonce: Date.now() });
  }, []);
  const analyzeTraceWithCopilot = useCallback((runID: string, taskName?: string, sessionID?: string) => {
    openCopilot({
      mode: 'trace_analysis',
      context: { run_id: runID, ...(taskName ? { task_name: taskName } : {}), ...(sessionID ? { session_id: sessionID } : {}) },
      autoPrompt: t('请深度诊断调用链路 {id}，拆解各阶段耗时瓶颈、错误或异常原因，并给出具体优化建议。', 'Diagnose trace {id}, break down latency bottlenecks and errors, and suggest concrete fixes.', { id: runID }),
    });
  }, [openCopilot, t]);
  const openCopilotCreateAgent = useCallback(() => {
    openCopilot({
      mode: 'create_agent',
      autoPrompt: t('我想创建一个新的智能体，请先帮我查看当前租户可用的模型、技能和工作环境，并引导我确认配置。', 'I want to create a new Agent. Inspect available models, skills, and environments in this tenant and guide me through configuration.'),
    });
  }, [openCopilot, t]);
  const openCopilotCreateTeam = useCallback(() => {
    openCopilot({
      mode: 'create_team',
      autoPrompt: t('我想创建一个新的 Agent 团队，请先帮我查看当前租户可用的模型、技能和工作环境，并引导我设计专家角色分工。', 'I want to create a new Agent Team. Inspect available models, skills, and environments in this tenant and help design the specialist roster.'),
    });
  }, [openCopilot, t]);
  const openTeam = useCallback((teamID: string) => {
    setSelectedTeamID(teamID);
    setCollabSessionID('');
    setView('collab');
  }, []);
  const filterArtifacts = (name: string) => { setArtifactFilter(name); setStorageTab('artifacts'); setView('storage'); };
  const activeItem = sidebarItemFor(view, activeTab);
  const selectSidebarItem = useCallback((item: SidebarItem) => {
    const go = () => {
      switch (item) {
        case 'sessions':
          setSessionScope({});
          break;
        case 'collab':
          setSelectedTeamID('');
          setCollabSessionID('');
          break;
        case 'workspaces':
        case 'artifacts':
          setStorageTab(item);
          setArtifactFilter('');
          return setView('storage');
        case 'platform':
          setPlatformTab('models');
          return setView('platform');
        case 'observability':
          setObsTab('overview');
          break;
        case 'sandboxes':
          setSandboxInstance(null);
          break;
      }
      setView(item);
    };
    const guard = dirtyGuardRef.current;
    if (guard) {
      void guard().then((ok) => { if (ok) go(); });
      return;
    }
    go();
  }, []);
  const toggleTheme = () => setTheme((t) => (t === 'dark' ? 'light' : 'dark'));
  const openCreate = (opts: Omit<AgentEditorState, 'returnView'> = {}) => {
    const returnView: NavView = view === 'agent-create' ? (editorState.returnView || 'hub') : view;
    setEditorState({ ...opts, returnView });
    setView('agent-create');
  };
  const closeCreate = () => {
    const dest = editorState.returnView && editorState.returnView !== 'agent-create' ? editorState.returnView : 'hub';
    setEditorState({});
    setView(dest);
  };
  const openRecreate = (task: AXTask) => openCreate({ recreateTask: task, editTaskName: task.metadata.name });
  const openDeployTemplate = (tplID: string) => openCreate({ preset: tplID, lockRunner: true });
  const navigateToTarget = (target: 'skills' | 'mcps' | 'env-profiles' | 'memories') => {
    if (target === 'env-profiles') {
      return setView('env-profiles');
    }
    if (target === 'memories') {
      return setView('memories');
    }
    setCapInitialTab(target);
    setView('capabilities');
  };
  const openLibraryTargetInNewTab = useCallback((target: 'skills' | 'mcps' | 'env-profiles' | 'memories') => {
    const search = target === 'env-profiles'
      ? buildAppURLSearch({ view: 'env-profiles', tenant: activeTenant })
      : target === 'memories'
        ? buildAppURLSearch({ view: 'memories', tenant: activeTenant })
        : buildAppURLSearch({ view: 'capabilities', tenant: activeTenant, tab: target });
    const win = window.open(`${APP_HOME}${search}`, '_blank', 'noopener,noreferrer');
    if (!win) {
      closeCreate();
      navigateToTarget(target);
    }
  }, [activeTenant]);

  const templates = useMemo(() => (sysInfo?.templates ?? []).map((tpl) => localizeTemplate(tpl, lang)), [sysInfo?.templates, lang]);
  const models = sysInfo?.models ?? [];
  const isAdmin = currentUser?.role === 'admin';
  const tenantRole = tenants.find((t) => t.slug === activeTenant)?.member_role;
  const isTenantAdmin = Boolean(isAdmin || tenantRole === 'admin');
  useEffect(() => {
    if (view === 'resources' && currentUser && !isAdmin) {
      forceReplaceRef.current = true;
      setObsTab('overview');
      setView('observability');
    }
    if (view === 'sandboxes' && currentUser && !isAdmin && tenantsLoaded && !isTenantAdmin) {
      forceReplaceRef.current = true;
      setView('hub');
    }
  }, [view, currentUser, isAdmin, tenantsLoaded, isTenantAdmin]);

  const toastOverlay = (
    <div role="region" aria-label={t('系统通知', 'Notifications')} aria-live="polite" className="fixed right-5 bottom-5 z-50 flex max-w-md flex-col gap-2">
      {toasts.map((toast) => (
        <div
          key={toast.id}
          role={toast.kind === 'err' ? 'alert' : 'status'}
          className={`apex-toast-in flex items-start justify-between gap-2.5 rounded-lg border px-3.5 py-2.5 text-xs font-medium shadow-[0_12px_32px_-8px_rgba(0,0,0,0.12)] ${
            toast.kind === 'err'
              ? 'border-red-200 bg-red-50 text-red-800 dark:border-red-500/35 dark:bg-red-950/90 dark:text-red-200'
              : 'border-zinc-200/90 bg-white text-zinc-800 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100'
          }`}
        >
          <span className="flex items-start gap-2 leading-relaxed">
            {toast.kind === 'ok' && <span className="mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500" />}
            <span>{toast.msg}</span>
          </span>
          <button
            type="button"
            aria-label={t('关闭通知', 'Dismiss notification')}
            onClick={() => dismissToast(toast.id)}
            className="mt-0.5 shrink-0 rounded p-0.5 opacity-65 transition hover:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-400/50"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      ))}
    </div>
  );

  if (!authReady) {
    return <div className="grid h-screen w-screen place-items-center bg-[#F2F3F7] text-[13px] text-zinc-500 dark:bg-[#090B10] dark:text-zinc-400">{t('正在校验登录态...', 'Verifying session...')}</div>;
  }
  if (!currentUser) {
    if (guestDocsOpen && (view === 'apidocs' || view === 'sdk')) {
      const openSignIn = () => { setGuestDocsOpen(false); setView('hub'); };
      return (
        <div className="flex h-screen w-screen overflow-hidden bg-[#F7F8FB] text-zinc-900 dark:bg-[#0D1017] dark:text-zinc-100">
          <main className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
            {view === 'sdk' ? (
              <SDKPage tasks={[]} standalone brandName={effectiveBrand} onOpenSignIn={openSignIn} onCopy={copyText} />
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
                onOpenSignIn={openSignIn}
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
        onLoggedIn={(u) => { setGuestDocsOpen(false); setTenants([]); setTenantsLoaded(false); setInitialLoading(true); setCurrentUser(u); notify(t('已登录：{name}', 'Signed in as {name}', { name: u.display_name || u.username }), 'ok'); }}
      />
    );
  }

  return (
    <MobileSidebarContext.Provider value={!isStandalone ? () => setMobileNavOpen(true) : null}>
    <div className="flex h-screen w-screen overflow-hidden bg-[#F2F3F7] text-zinc-900 dark:bg-[#090B10] dark:text-zinc-100">
      {!isStandalone && (
        <Sidebar
          activeItem={activeItem} onSelectItem={selectSidebarItem}
          theme={theme} onToggleTheme={toggleTheme}
          currentUser={currentUser} tenants={tenants} activeTenant={activeTenant}
          onSelectTenant={handleSelectTenant}
          pendingApprovalCount={pendingApprovals.length}
          onOpenApprovals={() => setApprovalsOpen(true)}
          onOpenCommandPalette={() => setCmdOpen(true)}
          onOpenCopilot={() => openCopilot()} onLogout={handleLogout} brandName={effectiveBrand}
          mobileOpen={mobileNavOpen} onCloseMobile={() => setMobileNavOpen(false)}
        />
      )}

      <div className={isStandalone ? 'flex h-full min-h-0 min-w-0 flex-1 overflow-hidden' : 'flex h-full min-h-0 min-w-0 flex-1 overflow-hidden lg:py-2 lg:pr-2'}>
        <main key={activeTenant} className={isStandalone ? 'flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-white dark:bg-[#12151E]' : 'flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-white lg:rounded-xl lg:border lg:border-zinc-200/85 lg:shadow-[0_1px_3px_rgba(15,23,42,0.04)] dark:bg-[#12151E] dark:lg:border-white/[0.08]'}>
          {refreshError && !isStandalone && (
            <div role="alert" className="flex shrink-0 items-center justify-between gap-3 border-b border-red-200 bg-red-50 px-6 py-2 text-xs text-red-800 dark:border-red-500/30 dark:bg-red-950/60 dark:text-red-200">
              <div className="flex min-w-0 items-center gap-2">
                <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate">{t('核心数据同步失败：{err}', 'Failed to sync workspace data: {err}', { err: refreshError })}</span>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <Btn size="xs" variant="danger" onClick={() => void refreshAll()}><RefreshCw className="h-3 w-3" /> {t('重试', 'Retry')}</Btn>
                <Btn size="icon" variant="ghost" aria-label={t('关闭错误提示', 'Dismiss error')} onClick={() => setRefreshError('')}><X className="h-3.5 w-3.5" /></Btn>
              </div>
            </div>
          )}
          {view === 'sessions' && (
            <SessionsPage
              key={activeTenant}
              tasks={tasks}
              workspaces={workspaces}
              models={models}
              canManage={isAdmin || ['admin', 'developer'].includes(tenantRole || '')}
              onPreviewArtifact={setPreviewTarget}
              scope={sessionScope}
              onScopeChange={setSessionScope}
              onOpenAgent={openAgent}
              onAnalyzeTrace={analyzeTraceWithCopilot}
              onRefreshTasks={refreshAll}
              onOpenIntegrate={setIntegrateTask}
              onTaskAction={handleTaskAction}
              onApprovalsChanged={refreshAll}
              onCopy={copyText}
              onNotify={notify}
            />
          )}
          {view === 'memories' && <MemoriesPage key={activeTenant} tasks={tasks} models={models} isAdmin={isAdmin} canManage={isAdmin || ['admin', 'developer'].includes(tenantRole || '')} onNotify={notify} />}
          {view === 'sandboxes' && isTenantAdmin && (
            <SandboxesPage
              key={activeTenant}
              gateways={gateways}
              defaultGateway={defaultGateway}
              canManage={isTenantAdmin}
              isAdmin={Boolean(isAdmin)}
              tab={sandboxTab}
              onTabChange={setSandboxTab}
              selectedInstance={sandboxInstance}
              onSelectedInstanceChange={setSandboxInstance}
              onSwitchToRuntimes={() => setView('runtimes')}
              onSwitchToEnvProfiles={() => setView('env-profiles')}
              onPreviewArtifact={setPreviewTarget}
              onNotify={notify}
            />
          )}
          {view === 'capabilities' && <CapabilitiesPage gateways={gateways} defaultGateway={defaultGateway} initialTab={capInitialTab} onTabChange={setCapInitialTab} isAdmin={isAdmin} canManage={isAdmin || tenantRole !== 'caller'} onNotify={notify} />}
          {view === 'collab' && <CollabPage teams={teams} templates={templates} models={models} gateways={gateways} workspaces={workspaces} defaultGateway={defaultGateway} selectedTeamID={selectedTeamID} onSelectTeamID={(id) => { setSelectedTeamID(id); if (!id) setCollabSessionID(''); }} selectedSessionID={collabSessionID} onSelectSessionID={setCollabSessionID} flowTab={collabFlowTab} onFlowTabChange={setCollabFlowTab} isAdmin={isAdmin} onRefresh={refreshAll} onOpenCopilotCreateTeam={isAdmin || ['admin', 'developer'].includes(tenantRole || '') ? openCopilotCreateTeam : undefined} onOpenDebug={openDebug} onOpenIntegrateTeam={setIntegrateTeam} onPreviewArtifact={setPreviewTarget} onNotify={notify} />}
          {view === 'hub' && <AgentHubPage tasks={tasks} artifactCount={artifacts.length} loading={initialLoading} isAdmin={isAdmin} onRefresh={refreshAll} onOpenCreate={() => openCreate()} onOpenCopilotCreate={isAdmin || ['admin', 'developer'].includes(tenantRole || '') ? openCopilotCreateAgent : undefined} onOpenDetail={openAgent} onOpenIntegrate={setIntegrateTask} onOpenDebug={openDebug} onFilterArtifacts={filterArtifacts} onTaskAction={handleTaskAction} onBatchTaskAction={handleBatchTaskAction} onRecreateTask={openRecreate} onDeleteTask={handleDeleteTask} />}
          {view === 'agent-detail' && selectedTask && (
            <AgentDetailPage
              key={`${activeTenant}:${selectedTask}`} taskName={selectedTask} tasks={tasks} models={models}
              onOpenSessions={(task, sessionID) => openSessions({ task: task || selectedTask, sessionID })}
              onBack={() => setView('hub')} onOpenDebug={openDebug} onOpenIntegrate={setIntegrateTask}
              onFilterArtifacts={filterArtifacts} onTaskAction={handleTaskAction} onRecreateTask={openRecreate}
              onDeleteTask={async (name) => { const deleted = await handleDeleteTask(name); if (deleted) setView('hub'); }}
              onOpenAgent={openAgent} onAnalyzeTrace={analyzeTraceWithCopilot} onCopy={copyText} onNotify={notify}
            />
          )}
          {view === 'agent-create' && (
            <AgentEditorPage
              key={`${activeTenant}:${editTargetName || 'new'}`}
              presetRunner={editorState.preset}
              presetWorkspace={editorState.presetWS}
              lockRunner={Boolean(editorState.lockRunner)}
              recreateTask={editorState.recreateTask ?? null}
              editTaskName={editorState.editTaskName}
              loadingTasks={initialLoading}
              isDeveloper={isAdmin || ['admin', 'developer'].includes(tenantRole || '')}
              existingTasks={tasks}
              templates={templates}
              models={models}
              gateways={gateways}
              workspaces={workspaces}
              defaultGateway={defaultGateway}
              defaultModel={sysInfo?.default_model || 'gpt-4o-mini'}
              defaultTaskCPU={sysInfo?.default_task_cpu || '500m'}
              defaultTaskMemory={sysInfo?.default_task_memory || '1Gi'}
              registerDirtyGuard={(fn) => { dirtyGuardRef.current = fn; }}
              onBack={closeCreate}
              onNavigate={openLibraryTargetInNewTab}
              onCreated={(name) => {
                setEditorState({});
                void refreshAll();
                openAgent(name);
              }}
              onNotify={notify}
            />
          )}
          {view === 'webhooks' && (
            <WebhooksPage key={activeTenant} tasks={tasks} workspaces={workspaces} canManage={isAdmin || tenantRole === 'admin' || tenantRole === 'developer'} onCopy={copyText} onNotify={notify} />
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
              onAnalyzeTrace={analyzeTraceWithCopilot}
              onCopy={copyText}
              onNotify={notify}
            />
          )}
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
              onBatchDeleteArtifacts={handleBatchDeleteArtifacts}
              onCopy={copyText}
              onNotify={notify}
            />
          )}
          {view === 'platform' && (
            <PlatformConfigPage
              models={models}
              gateways={gateways}
              sysInfo={sysInfo}
              currentUser={currentUser}
              tenantRole={tenantRole}
              tab={platformTab}
              onTabChange={setPlatformTab}
              onRefresh={refreshAll}
              onNotify={notify}
            />
          )}
          {view === 'runtimes' && (
            <RuntimesPage
              key={activeTenant}
              templates={templates}
              onRefresh={refreshAll}
              onOpenRegister={() => setRegisterOpen(true)}
              onDeployTemplate={openDeployTemplate}
              onSwitchToEnvProfiles={() => setView('env-profiles')}
              onSwitchToSandboxes={isTenantAdmin ? () => setView('sandboxes') : undefined}
              onCopy={copyText}
              onNotify={notify}
            />
          )}
          {view === 'env-profiles' && (
            <EnvProfilesPage
              key={activeTenant}
              templates={templates}
              isAdmin={isAdmin}
              canManage={isAdmin || tenantRole === 'admin' || tenantRole === 'developer'}
              onSwitchToRuntimes={() => setView('runtimes')}
              onSwitchToSandboxes={isTenantAdmin ? () => setView('sandboxes') : undefined}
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
              onCopy={copyText}
            />
          )}
          {view === 'sdk' && standaloneSDK && <SDKPage tasks={tasks} standalone brandName={effectiveBrand} onCopy={copyText} />}
          {view === 'auth' && <AuthManagePage currentUser={currentUser} tenants={tenants} activeTenant={activeTenant} tasks={tasks} onSelectTenant={handleSelectTenant} onRefreshTenants={refreshAll} onCopy={copyText} onNotify={notify} />}
        </main>
      </div>

      <Modal
        open={approvalsOpen}
        size="2xl"
        title={
          <span className="inline-flex items-center gap-2">
            <ShieldAlert className="h-4 w-4 text-amber-600 dark:text-amber-400" />
            <span>{t('待人工审批 · {n}', 'Pending Approvals · {n}', { n: pendingApprovals.length })}</span>
          </span>
        }
        onClose={() => setApprovalsOpen(false)}
        footer={<Btn onClick={() => setApprovalsOpen(false)}>{t('关闭', 'Close')}</Btn>}
      >
        {pendingApprovals.length ? (
          <InlineApprovalBar
            approvals={pendingApprovals}
            canDecide={isAdmin || ['admin', 'developer'].includes(tenantRole || '')}
            showTaskContext
            onOpenTask={(taskName) => { setApprovalsOpen(false); openSessions({ task: taskName }); }}
            onDecided={(updated) => {
              setPendingApprovals((prev) => {
                const next = prev.filter((item) => item.id !== updated.id);
                if (!next.length) setApprovalsOpen(false);
                return next;
              });
              void refreshAll();
            }}
            onNotify={notify}
          />
        ) : (
          <p className="py-8 text-center text-xs text-zinc-500 dark:text-zinc-400">
            {t('当前暂无待审批操作', 'No pending approvals')}
          </p>
        )}
      </Modal>
      <IntegrateModal taskName={integrateTask} onClose={() => setIntegrateTask(null)} onOpenDebug={openDebug} onCopy={copyText} />
      <TeamIntegrateModal team={integrateTeam} onClose={() => setIntegrateTeam(null)} onCopy={copyText} />
      <RegisterTemplateModal key={activeTenant} open={registerOpen} onClose={() => setRegisterOpen(false)} onOpenSpec={() => setSpecOpen(true)} onNavigate={(t) => { setRegisterOpen(false); navigateToTarget(t); }} onRegistered={refreshAll} onNotify={notify} />
      <SpecModal open={specOpen} onClose={() => setSpecOpen(false)} onOpenRegister={() => setRegisterOpen(true)} onCopy={copyText} />
      <ArtifactPreviewModal target={previewTarget} onClose={() => setPreviewTarget(null)} onCopy={copyText} />
      <PlatformCopilotDrawer
        key={`copilot:${activeTenant}`}
        open={copilotOpen}
        brandName={effectiveBrand}
        activeTenant={activeTenant}
        models={models}
        canManage={isAdmin || ['admin', 'developer'].includes(tenantRole || '')}
        launch={copilotLaunch}
        onClose={() => setCopilotOpen(false)}
        onAgentCreated={() => { refreshAll(); }}
        onOpenAgent={openAgent}
        onTeamCreated={() => { refreshAll(); }}
        onOpenTeam={openTeam}
        onCopy={copyText}
        onNotify={notify}
      />
      <CommandPalette
        open={cmdOpen}
        onClose={() => setCmdOpen(false)}
        isAdmin={isAdmin}
        tasks={tasks}
        tenants={tenants}
        activeTenant={activeTenant}
        pendingApprovalCount={pendingApprovals.length}
        theme={theme}
        onSelectView={selectSidebarItem}
        onOpenAgent={openAgent}
        onOpenCreateAgent={() => openCreate()}
        onOpenNewSession={() => openSessions()}
        onOpenCopilot={() => openCopilot()}
        onOpenApprovals={() => setApprovalsOpen(true)}
        onSelectTenant={handleSelectTenant}
        onToggleTheme={toggleTheme}
      />

      {toastOverlay}
    </div>
    </MobileSidebarContext.Provider>
  );
}
