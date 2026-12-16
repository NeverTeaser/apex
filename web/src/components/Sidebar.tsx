import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity, Blocks, Box, Brain, Check, ChevronsUpDown, ExternalLink, FileCode2, FolderGit2, KeyRound,
  Languages, Layers, LayoutGrid, LogOut, MessagesSquare, Moon, Network, Package, Puzzle,
  Server, Settings, ShieldCheck, SlidersHorizontal, Sun, Terminal,
} from 'lucide-react';
import logoImg from '../assets/logo.svg';
import { APP_HOME } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { Tenant, User } from '../types/api';

export type NavView =
  | 'sessions' | 'approvals' | 'memories' | 'capabilities' | 'hub' | 'agent-detail' | 'collab' | 'workspaces'
  | 'debug' | 'observability' | 'resources' | 'artifacts' | 'platform' | 'runtimes' | 'env-profiles'
  | 'apidocs' | 'sdk' | 'auth';

interface SidebarProps {
  activeView: NavView;
  onSelectView: (view: NavView) => void;
  theme: 'light' | 'dark';
  onToggleTheme: () => void;
  taskCount: number;
  teamCount: number;
  pendingApprovalCount?: number;
  workspaceCount: number;
  artifactCount: number;
  runtimeCount: number;
  currentUser: User | null;
  tenants: Tenant[];
  activeTenant: string;
  onSelectTenant: (slug: string) => void;
  onLogout: () => void;
  brandName?: string;
}

export function Sidebar({
  activeView, onSelectView, theme, onToggleTheme,
  taskCount, teamCount, pendingApprovalCount = 0, workspaceCount, artifactCount, runtimeCount,
  currentUser, tenants, activeTenant, onSelectTenant, onLogout, brandName = 'Apex',
}: SidebarProps) {
  const { lang, toggleLang, t } = useI18n();
  const [tenantMenuOpen, setTenantMenuOpen] = useState(false);
  const tenantMenuRef = useRef<HTMLDivElement>(null);
  const navScrollRef = useRef<HTMLDivElement>(null);
  const scrollHideTimerRef = useRef<number | null>(null);
  const [scrollHints, setScrollHints] = useState<{ top: boolean; bottom: boolean }>({ top: false, bottom: false });
  const roleLabel = (role?: string) => (role === 'admin' ? t('管理员', 'Admin') : role === 'caller' ? t('仅调用', 'Caller') : t('开发者', 'Developer'));

  const updateScrollHints = useCallback(() => {
    const el = navScrollRef.current;
    if (!el) return;
    const top = el.scrollTop > 2;
    const bottom = el.scrollTop + el.clientHeight < el.scrollHeight - 2;
    setScrollHints((prev) => (prev.top === top && prev.bottom === bottom ? prev : { top, bottom }));
  }, []);

  const handleNavScroll = useCallback(() => {
    const el = navScrollRef.current;
    if (!el) return;
    updateScrollHints();
    el.classList.add('is-scrolling');
    if (scrollHideTimerRef.current !== null) window.clearTimeout(scrollHideTimerRef.current);
    scrollHideTimerRef.current = window.setTimeout(() => {
      el.classList.remove('is-scrolling');
      scrollHideTimerRef.current = null;
    }, 650);
  }, [updateScrollHints]);

  useEffect(() => {
    const el = navScrollRef.current;
    if (!el) return;
    updateScrollHints();
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(updateScrollHints) : null;
    ro?.observe(el);
    window.addEventListener('resize', updateScrollHints);
    return () => {
      ro?.disconnect();
      window.removeEventListener('resize', updateScrollHints);
      if (scrollHideTimerRef.current !== null) window.clearTimeout(scrollHideTimerRef.current);
    };
  }, [updateScrollHints, currentUser?.role, tenants.length]);

  useEffect(() => {
    const el = navScrollRef.current;
    if (!el) return;
    const activeBtn = el.querySelector<HTMLElement>('button[data-active="true"]');
    activeBtn?.scrollIntoView({ block: 'nearest' });
    updateScrollHints();
  }, [activeView, updateScrollHints]);

  useEffect(() => {
    if (!tenantMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (tenantMenuRef.current && !tenantMenuRef.current.contains(e.target as Node)) setTenantMenuOpen(false);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setTenantMenuOpen(false); };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDown); document.removeEventListener('keydown', onKey); };
  }, [tenantMenuOpen]);

  const navGroups = useMemo<Array<{ title: string; items: Array<{ id: NavView; label: string; icon: typeof LayoutGrid; count?: number; alert?: boolean }> }>>(() => [
    {
      title: t('工作台', 'Workspace'),
      items: [
        { id: 'hub', label: t('Agent 实例', 'Agent Instances'), icon: LayoutGrid, count: taskCount },
        { id: 'sessions', label: t('会话', 'Sessions'), icon: MessagesSquare },
        { id: 'collab', label: t('多 Agent 协作', 'Multi-Agent Teams'), icon: Network, count: teamCount },
        { id: 'debug', label: t('调试 Playground', 'Debug Playground'), icon: Terminal },
        { id: 'approvals', label: t('人工审批', 'Approvals'), icon: ShieldCheck, count: pendingApprovalCount, alert: pendingApprovalCount > 0 },
      ],
    },
    {
      title: t('能力与数据', 'Capabilities & Data'),
      items: [
        { id: 'workspaces', label: t('工作区', 'Workspaces'), icon: FolderGit2, count: workspaceCount },
        { id: 'artifacts', label: t('产物存储', 'Artifacts'), icon: Box, count: artifactCount },
        { id: 'capabilities', label: t('MCP 与技能', 'MCP & Skills'), icon: Blocks },
        { id: 'memories', label: t('记忆', 'Memories'), icon: Brain },
        { id: 'env-profiles', label: t('环境变量', 'Env Profiles'), icon: SlidersHorizontal },
      ],
    },
    {
      title: t('引擎与网络', 'Engines & Network'),
      items: [
        { id: 'platform', label: t('模型与出网网关', 'Models & Gateways'), icon: Settings },
        { id: 'runtimes', label: t('运行时', 'Runtimes'), icon: Puzzle, count: runtimeCount },
      ],
    },
    {
      title: t('观测与接入', 'Observability & Access'),
      items: [
        { id: 'observability', label: t('运行观测与成本', 'Observability & Cost'), icon: Activity },
        { id: 'apidocs', label: t('API / A2A 文档', 'API & A2A Docs'), icon: FileCode2 },
        { id: 'sdk', label: t('SDK 集成', 'SDK Integration'), icon: Package },
        { id: 'auth', label: t('租户与密钥', 'Tenants & Keys'), icon: KeyRound },
        ...(currentUser?.role === 'admin' ? [{ id: 'resources' as NavView, label: t('系统资源', 'System Resources'), icon: Server }] : []),
      ],
    },
  ], [t, taskCount, teamCount, pendingApprovalCount, workspaceCount, artifactCount, runtimeCount, currentUser?.role]);

  const currentTenantObj = tenants.find((t) => t.slug === activeTenant) || tenants[0] || null;

  return (
    <aside className="flex h-full w-[232px] shrink-0 flex-col bg-transparent px-3 pt-3 pb-2.5 select-none">
      <div className="flex shrink-0 items-center px-1.5">
        <div className="flex min-w-0 items-center gap-2.5">
          <img src={logoImg} alt={brandName} className="h-8 w-8 shrink-0 object-contain" />
          <div className="min-w-0 leading-tight">
            <div className="truncate text-[15px] font-bold tracking-tight text-slate-900 dark:text-zinc-100">{brandName}</div>
            <div className="font-mono text-[9.5px] font-medium tracking-wider text-blue-600 uppercase dark:text-blue-400">Agent Execution</div>
          </div>
        </div>
      </div>

      {tenants.length > 0 && (
        <div ref={tenantMenuRef} className="relative mt-3 shrink-0">
          <button type="button" onClick={() => setTenantMenuOpen((v) => !v)} aria-label={t('切换租户空间', 'Switch tenant workspace')} aria-expanded={tenantMenuOpen}
            className="flex h-9 w-full items-center justify-between gap-2 rounded-lg border border-slate-200/80 bg-white/80 px-2.5 text-left transition hover:border-slate-300 hover:bg-white dark:border-zinc-800 dark:bg-zinc-900/75 dark:hover:border-zinc-700 dark:hover:bg-zinc-900">
            <span className="flex min-w-0 items-center gap-2">
              <span className="grid h-5 w-5 shrink-0 place-items-center rounded-md bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-400">
                <Layers className="h-3 w-3" />
              </span>
              <span className="truncate text-[12.5px] font-semibold text-slate-800 dark:text-zinc-100">{currentTenantObj?.name || activeTenant}</span>
              <span className="shrink-0 font-mono text-[10.5px] text-slate-400 dark:text-zinc-500">{currentTenantObj?.slug || activeTenant}</span>
            </span>
            <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 text-slate-400" />
          </button>

          {tenantMenuOpen && (
            <div className="absolute top-full right-0 left-0 z-40 mt-1.5 overflow-hidden rounded-xl border border-slate-200/90 bg-white p-1 shadow-lg ring-1 ring-slate-900/5 dark:border-zinc-800 dark:bg-zinc-900 dark:ring-black/30">
              <div className="px-2 py-1 text-[10.5px] font-medium text-slate-400 dark:text-zinc-500">{t('切换租户空间', 'Switch Tenant')}</div>
              <div className="sidebar-scroll max-h-56 space-y-0.5 overflow-y-auto">
                {tenants.map((t) => {
                  const selected = t.slug === activeTenant;
                  return (
                    <button key={t.id} type="button" onClick={() => { setTenantMenuOpen(false); if (!selected) onSelectTenant(t.slug); }}
                      className={`flex w-full items-center justify-between gap-2 rounded-lg px-2 py-1.5 text-left text-xs transition ${
                        selected ? 'bg-blue-50/80 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300'
                          : 'text-slate-700 hover:bg-slate-100 dark:text-zinc-200 dark:hover:bg-zinc-800'
                      }`}>
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate font-medium">{t.name}</span>
                          <span className="rounded bg-slate-100 px-1 py-0.2 text-[9.5px] font-normal text-slate-500 dark:bg-zinc-800 dark:text-zinc-400">
                            {roleLabel(t.member_role)}
                          </span>
                        </div>
                        <div className="truncate font-mono text-[10.5px] text-slate-400 dark:text-zinc-500">{t.slug}</div>
                      </div>
                      {selected && <Check className="h-3.5 w-3.5 shrink-0 text-blue-600 dark:text-blue-400" />}
                    </button>
                  );
                })}
              </div>
              <div className="mt-1 border-t border-slate-100 pt-1 dark:border-zinc-800">
                <button type="button" onClick={() => { setTenantMenuOpen(false); onSelectView('auth'); }}
                  className="flex w-full items-center justify-between rounded-lg px-2 py-1.5 text-[11.5px] font-medium text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100">
                  <span>{t('管理空间与成员', 'Manage Tenants & Members')}</span><span className="text-[10px]">→</span>
                </button>
              </div>
            </div>
          )}
        </div>
      )}

      <div className="relative mt-3 min-h-0 flex-1">
        <div
          aria-hidden="true"
          className={`pointer-events-none absolute -inset-x-1 top-0 z-10 h-5 bg-gradient-to-b from-slate-100 via-slate-100/80 to-transparent transition-opacity duration-150 dark:from-zinc-950 dark:via-zinc-950/80 ${
            scrollHints.top ? 'opacity-100' : 'opacity-0'
          }`}
        />
        <div
          ref={navScrollRef}
          onScroll={handleNavScroll}
          className="sidebar-scroll -mr-2.5 -ml-1 h-full space-y-3 overflow-y-auto py-0.5 pr-1.5 pl-1"
        >
          {navGroups.map((group) => (
            <div key={group.title}>
              <div className="px-2.5 pb-1 text-[10.5px] font-semibold tracking-wider text-slate-400 uppercase dark:text-zinc-500">{group.title}</div>
              <nav className="space-y-0.5">
                {group.items.map(({ id, label, icon: Icon, count, alert }) => {
                  const active = activeView === id || (id === 'hub' && activeView === 'agent-detail');
                  if (id === 'sdk') {
                    const sdkHref = `${APP_HOME}?view=sdk&standalone=1${activeTenant && activeTenant !== 'default' ? `&tenant=${encodeURIComponent(activeTenant)}` : ''}`;
                    return (
                      <a key={id} href={sdkHref} target="_blank" rel="noopener noreferrer"
                        className="group flex w-full items-center justify-between rounded-lg px-2.5 py-[5px] text-[13px] font-medium text-slate-600 transition hover:bg-slate-200/55 hover:text-slate-900 dark:text-zinc-400 dark:hover:bg-zinc-900/75 dark:hover:text-zinc-100">
                        <span className="flex min-w-0 items-center gap-2.5">
                          <Icon className="h-4 w-4 shrink-0 text-slate-400 transition group-hover:text-slate-600 dark:text-zinc-500 dark:group-hover:text-zinc-300" />
                          <span className="truncate">{label}</span>
                        </span>
                        <ExternalLink className="h-3 w-3 shrink-0 text-slate-400 opacity-70 transition group-hover:opacity-100 dark:text-zinc-500" />
                      </a>
                    );
                  }
                  return (
                    <button key={id} type="button" data-active={active ? 'true' : undefined} onClick={() => onSelectView(id)}
                      className={`group flex w-full items-center justify-between rounded-lg px-2.5 py-[5px] text-[13px] font-medium transition ${
                        active ? 'bg-white text-slate-900 shadow-2xs ring-1 ring-slate-200/80 dark:bg-zinc-900 dark:text-zinc-100 dark:ring-zinc-800'
                          : 'text-slate-600 hover:bg-slate-200/55 hover:text-slate-900 dark:text-zinc-400 dark:hover:bg-zinc-900/75 dark:hover:text-zinc-100'
                      }`}>
                      <span className="flex min-w-0 items-center gap-2.5">
                        <Icon className={`h-4 w-4 shrink-0 transition ${active ? 'text-blue-600 dark:text-blue-400' : 'text-slate-400 group-hover:text-slate-600 dark:text-zinc-500 dark:group-hover:text-zinc-300'}`} />
                        <span className="truncate">{label}</span>
                      </span>
                      {count !== undefined && count > 0 && (
                        <span className={`rounded-md px-1.5 py-0.5 font-mono text-[10.5px] font-medium tabular-nums ${
                          alert ? 'bg-amber-500/15 font-semibold text-amber-700 dark:bg-amber-500/25 dark:text-amber-300'
                            : active ? 'bg-blue-50 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300'
                              : 'text-slate-400 group-hover:text-slate-600 dark:text-zinc-500 dark:group-hover:text-zinc-300'
                        }`}>{count}</span>
                      )}
                    </button>
                  );
                })}
              </nav>
            </div>
          ))}
        </div>
        <div
          aria-hidden="true"
          className={`pointer-events-none absolute -inset-x-1 bottom-0 z-10 h-5 bg-gradient-to-t from-slate-100 via-slate-100/80 to-transparent transition-opacity duration-150 dark:from-zinc-950 dark:via-zinc-950/80 ${
            scrollHints.bottom ? 'opacity-100' : 'opacity-0'
          }`}
        />
      </div>

      <div className="mt-2 shrink-0 space-y-2 border-t border-slate-200/75 pt-2.5 dark:border-zinc-800/80">
        <div className="flex items-center justify-between px-1 text-[11px] text-slate-500 dark:text-zinc-400">
          <button type="button" onClick={toggleLang} title={t('Switch to English', '切换为中文')}
            className="inline-flex items-center gap-1.5 rounded-md px-1.5 py-1 transition hover:bg-slate-200/55 hover:text-slate-800 dark:hover:bg-zinc-900/80 dark:hover:text-zinc-100">
            <Languages className="h-3.5 w-3.5 shrink-0" />
            <span>{lang === 'en' ? '中文' : 'English'}</span>
          </button>
          <button type="button" onClick={onToggleTheme} title={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
            className="inline-flex items-center gap-1.5 rounded-md px-1.5 py-1 transition hover:bg-slate-200/55 hover:text-slate-800 dark:hover:bg-zinc-900/80 dark:hover:text-zinc-100">
            {theme === 'dark' ? <Sun className="h-3.5 w-3.5 shrink-0 text-amber-500" /> : <Moon className="h-3.5 w-3.5 shrink-0" />}
            <span>{theme === 'dark' ? t('亮色', 'Light') : t('深色', 'Dark')}</span>
          </button>
        </div>

        {currentUser && (
          <div className="flex items-center justify-between gap-1.5 px-1">
            <button type="button" onClick={() => onSelectView('auth')} title={t('账号与 API Key 管理', 'Account & API Keys')}
              className="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg px-1.5 py-1 text-left transition hover:bg-slate-200/55 dark:hover:bg-zinc-900/80">
              <span className="grid h-7 w-7 shrink-0 place-items-center rounded-full border border-slate-200 bg-slate-100 text-[11px] font-semibold text-slate-700 uppercase dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200">
                {(currentUser.display_name || currentUser.username).slice(0, 1)}
              </span>
              <div className="min-w-0 leading-tight">
                <div className="truncate text-[12.5px] font-semibold text-slate-800 dark:text-zinc-100">{currentUser.display_name || currentUser.username}</div>
                <div className="truncate text-[10.5px] text-slate-400 dark:text-zinc-500">{currentUser.role === 'admin' ? t('管理员', 'Admin') : t('成员', 'Member')} · @{currentUser.username}</div>
              </div>
            </button>
            <button type="button" onClick={onLogout} title={t('退出登录', 'Sign out')}
              className="grid h-7 w-7 shrink-0 place-items-center rounded-lg text-slate-400 transition hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400">
              <LogOut className="h-3.5 w-3.5" />
            </button>
          </div>
        )}
      </div>
    </aside>
  );
}
