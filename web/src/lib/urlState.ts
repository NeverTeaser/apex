export type NavView =
  | 'sessions' | 'memories' | 'capabilities' | 'hub' | 'agent-detail' | 'collab' | 'storage'
  | 'debug' | 'resources' | 'webhooks' | 'observability' | 'platform' | 'apidocs' | 'sdk' | 'auth';

export const VALID_VIEWS: ReadonlySet<NavView> = new Set([
  'sessions', 'memories', 'capabilities', 'hub', 'agent-detail', 'collab', 'storage',
  'debug', 'resources', 'webhooks', 'observability', 'platform', 'apidocs', 'sdk', 'auth',
]);

const TAB_LINKS = {
  workspaces: { view: 'storage', tab: 'workspaces' },
  artifacts: { view: 'storage', tab: 'artifacts' },
  runtimes: { view: 'platform', tab: 'runtimes' },
  'env-profiles': { view: 'platform', tab: 'env-profiles' },
} as const;

type TabLink = keyof typeof TAB_LINKS;
export type SidebarItem = Exclude<NavView, 'agent-detail' | 'storage'> | TabLink;

export function sidebarItemFor(view: NavView, tab?: string): SidebarItem {
  if (view === 'agent-detail') return 'hub';
  if (view === 'storage') return tab === 'artifacts' ? 'artifacts' : 'workspaces';
  if (view === 'platform' && (tab === 'runtimes' || tab === 'env-profiles')) return tab;
  return view;
}

export function normalizeNavView(raw?: string | null): { view: NavView; tab?: string } | null {
  if (!raw) return null;
  if (Object.hasOwn(TAB_LINKS, raw)) return TAB_LINKS[raw as TabLink];
  if (VALID_VIEWS.has(raw as NavView)) return { view: raw as NavView };
  return null;
}

export interface AppURLState {
  view: NavView;
  tenant?: string;
  task?: string;
  session?: string;
  team?: string;
  agent?: string;
  filter?: string;
  tab?: string;
  standalone?: boolean;
}

export function readAppURLState(fallbackView: NavView, fallbackTask: string | null): AppURLState {
  const sp = new URLSearchParams(window.location.search);
  const rawView = sp.get('view');
  const task = sp.get('task')?.trim() || fallbackTask || '';
  const mapped = normalizeNavView(rawView);
  let view: NavView = mapped ? mapped.view : fallbackView;
  const tab = sp.get('tab')?.trim() || mapped?.tab || undefined;
  if (view === 'observability' && tab === 'resources') view = 'resources';
  if (view === 'auth' && tab === 'webhooks') view = 'webhooks';
  if (view === 'agent-detail' && !task) {
    view = 'hub';
  }
  return {
    view,
    tenant: sp.get('tenant')?.trim() || undefined,
    task: sp.get('task')?.trim() || undefined,
    session: sp.get('session')?.trim() || undefined,
    team: sp.get('team')?.trim() || undefined,
    agent: sp.get('agent')?.trim() || undefined,
    filter: sp.get('filter')?.trim() || undefined,
    tab,
    standalone: sp.get('standalone') === '1',
  };
}

export function buildAppURLSearch(state: AppURLState): string {
  const sp = new URLSearchParams();
  sp.set('view', state.view);
  if (state.tenant && state.tenant !== 'default') {
    sp.set('tenant', state.tenant);
  }
  switch (state.view) {
    case 'debug':
      if (state.task) sp.set('task', state.task);
      if (state.session && state.session !== 'default') sp.set('session', state.session);
      break;
    case 'agent-detail':
      if (state.task) sp.set('task', state.task);
      break;
    case 'collab':
      if (state.team) sp.set('team', state.team);
      if (state.team && state.session) sp.set('session', state.session);
      if (state.team && state.tab && state.tab !== 'topology') sp.set('tab', state.tab);
      break;
    case 'sessions':
      if (state.task) sp.set('task', state.task);
      if (state.session) sp.set('session', state.session);
      if (state.agent) sp.set('agent', state.agent);
      break;
    case 'storage':
      if (state.tab && state.tab !== 'workspaces') sp.set('tab', state.tab);
      if (state.tab === 'artifacts' && state.filter) sp.set('filter', state.filter);
      break;
    case 'capabilities':
      if (state.tab) sp.set('tab', state.tab);
      break;
    case 'platform':
      if (state.tab && state.tab !== 'models') sp.set('tab', state.tab);
      break;
    case 'observability':
      if (state.tab && state.tab !== 'overview') sp.set('tab', state.tab);
      break;
    case 'apidocs':
      if (state.tab && state.tab !== 'rpc') sp.set('tab', state.tab);
      if (state.standalone) sp.set('standalone', '1');
      break;
    case 'sdk':
      if (state.standalone) sp.set('standalone', '1');
      break;
    default:
      break;
  }
  const q = sp.toString();
  return q ? `?${q}` : '';
}

export function writeAppURLState(state: AppURLState, mode: 'push' | 'replace' = 'replace'): void {
  const nextSearch = buildAppURLSearch(state);
  if (window.location.search === nextSearch) return;
  const nextURL = `${window.location.pathname}${nextSearch}${window.location.hash}`;
  if (mode === 'push') window.history.pushState(null, '', nextURL);
  else window.history.replaceState(null, '', nextURL);
}
