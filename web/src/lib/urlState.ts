import type { NavView } from '../components/Sidebar';

export const VALID_VIEWS: ReadonlySet<NavView> = new Set([
  'sessions', 'approvals', 'memories', 'capabilities', 'hub', 'agent-detail', 'collab', 'workspaces',
  'debug', 'observability', 'resources', 'artifacts', 'platform', 'runtimes', 'env-profiles', 'apidocs', 'sdk', 'auth',
]);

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
  const rawView = sp.get('view') as NavView | null;
  const task = sp.get('task')?.trim() || fallbackTask || '';
  let view: NavView = fallbackView;
  if (rawView && VALID_VIEWS.has(rawView)) {
    view = rawView;
  }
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
    tab: sp.get('tab')?.trim() || undefined,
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
    case 'artifacts':
      if (state.filter) sp.set('filter', state.filter);
      break;
    case 'capabilities':
      if (state.tab) sp.set('tab', state.tab);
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
