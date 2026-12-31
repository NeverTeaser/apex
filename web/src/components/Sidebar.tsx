import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity, Bell, Bot, Brain, Check, ChevronDown, ChevronsUpDown, Cpu, ExternalLink, FileCode2,
  FolderGit2, KeyRound, LogOut, MessagesSquare, Moon, Network, Puzzle, Search, Server, ShieldAlert,
  Sparkles, Sun, Wrench, X,
} from 'lucide-react';
import { BrandMark } from './BrandMark';
import { APP_HOME } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { buildAppURLSearch, type SidebarItem } from '../lib/urlState';
import type { Tenant, User } from '../types/api';

const COLLAPSED_KEY = 'apex_sidebar_collapsed';

function readCollapsedGroups(): string[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(COLLAPSED_KEY) ?? '[]');
    return Array.isArray(value) ? value.filter((id) => typeof id === 'string') : [];
  } catch {
    return [];
  }
}

interface SidebarProps {
  activeItem: SidebarItem;
  onSelectItem: (view: SidebarItem) => void;
  theme: 'light' | 'dark';
  onToggleTheme: () => void;
  currentUser: User | null;
  tenants: Tenant[];
  activeTenant: string;
  onSelectTenant: (slug: string) => void;
  pendingApprovalCount?: number;
  onOpenApprovals?: () => void;
  onOpenCommandPalette?: () => void;
  onOpenCopilot?: () => void;
  onLogout: () => void;
  brandName?: string;
  mobileOpen?: boolean;
  onCloseMobile?: () => void;
}

interface NavEntry {
  id: SidebarItem;
  match?: readonly SidebarItem[];
  label: string;
  icon: typeof Bot;
}

export function Sidebar({
  activeItem, onSelectItem, theme, onToggleTheme,
  currentUser, tenants, activeTenant, onSelectTenant, pendingApprovalCount = 0, onOpenApprovals,
  onOpenCommandPalette, onOpenCopilot, onLogout, brandName = 'Apex',
  mobileOpen = false, onCloseMobile,
}: SidebarProps) {
  const { toggleLang, t } = useI18n();
  const [collapsed, setCollapsed] = useState(readCollapsedGroups);
  const toggleGroup = useCallback((id: string) => {
    setCollapsed((prev) => prev.includes(id) ? prev.filter((key) => key !== id) : [...prev, id]);
  }, []);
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

  useEffect(() => {
    try {
      localStorage.setItem(COLLAPSED_KEY, JSON.stringify(collapsed));
    } catch {
      // Keep toggles usable when browser storage is unavailable.
    }
    updateScrollHints();
  }, [collapsed, updateScrollHints]);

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
    const activeBtn = el.querySelector<HTMLElement>('[data-active="true"]');
    activeBtn?.scrollIntoView({ block: 'nearest' });
    updateScrollHints();
  }, [activeItem, updateScrollHints]);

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

  useEffect(() => {
    if (!mobileOpen) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onCloseMobile?.(); };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [mobileOpen, onCloseMobile]);

  const docsHref = useMemo(
    () => `${APP_HOME}${buildAppURLSearch({ view: 'apidocs', tenant: activeTenant, standalone: true })}`,
    [activeTenant],
  );

  const currentTenantObj = tenants.find((tn) => tn.slug === activeTenant) || tenants[0] || null;
  const isTenantAdmin = currentUser?.role === 'admin' || currentTenantObj?.member_role === 'admin';

  const navGroups = useMemo<Array<{ id: string; title: string; items: NavEntry[] }>>(() => [
    {
      id: 'work', title: t('工作台', 'Workbench'),
      items: [
        { id: 'hub', label: t('Agent', 'Agents'), icon: Bot },
        { id: 'sessions', label: t('会话', 'Sessions'), icon: MessagesSquare },
        { id: 'collab', label: t('Agent 团队', 'Agent Teams'), icon: Network },
        { id: 'observability', label: t('运行观测', 'Observability'), icon: Activity },
      ],
    },
    {
      id: 'build', title: t('构建与数据', 'Build & Data'),
      items: [
        { id: 'capabilities', label: t('连接器与技能', 'Connectors & Skills'), icon: Wrench },
        { id: 'memories', label: t('记忆', 'Memories'), icon: Brain },
        { id: 'workspaces', match: ['workspaces', 'artifacts'], label: t('环境与产物', 'Environments & Files'), icon: FolderGit2 },
      ],
    },
    {
      id: 'platform', title: t('平台治理', 'Platform'),
      items: [
        { id: 'platform', label: t('模型与网关', 'Models & Gateways'), icon: Cpu },
        { id: 'runtimes', match: ['runtimes', 'env-profiles', 'sandboxes'], label: isTenantAdmin ? t('运行时与沙箱', 'Runtimes & Sandboxes') : t('运行时与变量', 'Runtimes & Env'), icon: Puzzle },
        { id: 'webhooks', label: t('自动化与回调', 'Automations'), icon: Bell },
        ...(currentUser?.role === 'admin' ? [{ id: 'resources' as const, label: t('系统资源', 'System Resources'), icon: Server }] : []),
        { id: 'auth', label: t('租户与密钥', 'Tenants & Keys'), icon: KeyRound },
      ],
    },
  ], [t, currentUser?.role, isTenantAdmin]);

  const tenantName = currentTenantObj?.name || activeTenant;
  const tenantSlug = currentTenantObj?.slug || activeTenant;

  const isEntryActive = (entry: NavEntry) => (
    entry.match ? entry.match.includes(activeItem) : activeItem === entry.id
  );

  const selectAndClose = (id: SidebarItem) => {
    onSelectItem(id);
    onCloseMobile?.();
  };

  const brand = (
    <>
      <BrandMark className="h-[18px] w-auto shrink-0 text-zinc-950 dark:text-zinc-50" />
      <span className="min-w-0 flex-1 leading-tight">
        <span className="block truncate text-[14px] font-semibold tracking-[-0.02em] text-zinc-950 dark:text-zinc-50">{brandName}</span>
        {currentTenantObj && (
          <span className="mt-0.5 flex items-baseline gap-1.5 text-[11.5px] text-zinc-500 dark:text-zinc-400">
            <span className="truncate">{tenantName}</span>
            {tenantName !== tenantSlug && <span className="max-w-1/2 truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{tenantSlug}</span>}
          </span>
        )}
      </span>
    </>
  );

  const railContent = (
    <aside className="flex h-full w-[240px] shrink-0 flex-col bg-[#F2F3F7] select-none dark:bg-[#090B10]">
      <div className="flex h-14 shrink-0 items-center justify-between gap-1 px-3">
        {currentTenantObj ? (
          <div ref={tenantMenuRef} className="relative min-w-0 flex-1">
            <button type="button" onClick={() => setTenantMenuOpen((v) => !v)}
              aria-label={t('切换租户空间', 'Switch tenant workspace')} aria-expanded={tenantMenuOpen}
              title={tenantName === tenantSlug ? `${brandName} · ${tenantName}` : `${brandName} · ${tenantName} · ${tenantSlug}`}
              className="flex h-10 w-full items-center gap-2.5 rounded-lg px-2 text-left transition-colors hover:bg-white/80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 aria-expanded:bg-white dark:hover:bg-white/[0.06] dark:aria-expanded:bg-white/[0.08]">
              {brand}
              <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
            </button>

            {tenantMenuOpen && (
              <div className="apex-popover-in absolute top-full right-0 left-0 z-40 mt-1.5 overflow-hidden rounded-lg border border-zinc-200/90 bg-white p-1.5 shadow-[0_14px_36px_-10px_rgba(15,23,42,0.16)] dark:border-zinc-800 dark:bg-[#171B26]">
                <div className="px-2 py-1 text-[11.5px] font-medium text-zinc-500 dark:text-zinc-400">{t('切换租户空间', 'Switch Tenant')}</div>
                <div className="sidebar-scroll max-h-56 space-y-0.5 overflow-y-auto">
                  {tenants.map((tn) => {
                    const selected = tn.slug === activeTenant;
                    return (
                      <button key={tn.id} type="button" onClick={() => { setTenantMenuOpen(false); if (!selected) onSelectTenant(tn.slug); onCloseMobile?.(); }}
                        className={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 ${
                          selected ? 'bg-indigo-50/90 text-indigo-950 dark:bg-indigo-500/15 dark:text-indigo-100'
                            : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-300 dark:hover:bg-zinc-800/70'
                        }`}>
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate font-medium">{tn.name}</span>
                            <span className="rounded-sm border border-zinc-200 bg-white px-1 py-0.2 text-[11px] font-normal text-zinc-500 dark:border-zinc-700 dark:bg-[#12151E] dark:text-zinc-400">
                              {roleLabel(tn.member_role)}
                            </span>
                          </div>
                          <div className="truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{tn.slug}</div>
                        </div>
                        {selected && <Check className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />}
                      </button>
                    );
                  })}
                </div>
                <div className="mt-1 border-t border-zinc-100 pt-1 dark:border-zinc-800">
                  <button type="button" onClick={() => { setTenantMenuOpen(false); selectAndClose('auth'); }}
                    className="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-xs font-medium text-zinc-600 hover:bg-zinc-100 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-300 dark:hover:bg-zinc-800 dark:hover:text-zinc-100">
                    <span>{t('管理空间与成员', 'Manage Tenants & Members')}</span><span className="text-xs">→</span>
                  </button>
                </div>
              </div>
            )}
          </div>
        ) : (
          <div className="flex h-10 min-w-0 flex-1 items-center gap-2.5 px-2">{brand}</div>
        )}
        {mobileOpen && onCloseMobile && (
          <button
            type="button"
            onClick={onCloseMobile}
            aria-label={t('关闭导航菜单', 'Close navigation menu')}
            className="grid h-8 w-8 shrink-0 place-items-center rounded-md text-zinc-500 hover:bg-zinc-200/70 hover:text-zinc-900 lg:hidden dark:text-zinc-400 dark:hover:bg-white/10"
          >
            <X className="h-4 w-4" />
          </button>
        )}
      </div>

      <div className="flex min-h-0 flex-1 flex-col px-3 pt-1 pb-3">
        {onOpenCommandPalette && (
          <button
            type="button"
            onClick={() => { onCloseMobile?.(); onOpenCommandPalette(); }}
            aria-label={t('打开命令面板', 'Open command palette')}
            className="flex h-8 w-full shrink-0 items-center justify-between gap-2 rounded-md border border-zinc-200/90 bg-white px-2.5 text-[12.5px] text-zinc-500 transition-colors duration-150 hover:border-zinc-300 hover:text-zinc-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:border-zinc-800 dark:bg-[#12151E] dark:text-zinc-400 dark:hover:border-zinc-700 dark:hover:text-zinc-100"
          >
            <span className="flex min-w-0 items-center gap-2">
              <Search className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
              <span className="truncate">{t('快速跳转...', 'Quick jump...')}</span>
            </span>
            <kbd className="shrink-0 rounded-sm border border-zinc-200/90 bg-[#F7F8FB] px-1.5 py-0.2 font-mono text-[11px] leading-4 text-zinc-500 dark:border-zinc-700 dark:bg-[#171B26] dark:text-zinc-400">⌘K</kbd>
          </button>
        )}

        <div className="relative mt-3 min-h-0 flex-1">
          <div
            aria-hidden="true"
            className={`pointer-events-none absolute -inset-x-1 top-0 z-10 h-4 bg-gradient-to-b from-[#F2F3F7] via-[#F2F3F7]/85 to-transparent transition-opacity duration-150 dark:from-[#090B10] dark:via-[#090B10]/85 ${
              scrollHints.top ? 'opacity-100' : 'opacity-0'
            }`}
          />
          <div
            ref={navScrollRef}
            onScroll={handleNavScroll}
            className="sidebar-scroll -mr-2 -ml-1 flex h-full flex-col gap-4 overflow-y-auto py-0.5 pr-1.5 pl-1"
          >
            {navGroups.map((group) => {
              const folded = collapsed.includes(group.id);
              const containsActive = folded && group.items.some(isEntryActive);
              return (
                <div key={group.id} className="shrink-0">
                  <button
                    type="button"
                    aria-expanded={!folded}
                    aria-controls={`sidebar-${group.id}`}
                    data-active={containsActive || undefined}
                    onClick={() => toggleGroup(group.id)}
                    className={`group flex h-6 w-full items-center justify-between rounded-md px-2 text-[11.5px] font-medium tracking-[0.02em] transition-colors hover:bg-zinc-200/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:hover:bg-white/[0.06] ${
                      containsActive ? 'text-indigo-700 dark:text-indigo-300' : 'text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                    }`}
                  >
                    {group.title}
                    <ChevronDown aria-hidden="true" className={`h-3 w-3 transition group-hover:opacity-100 group-focus-visible:opacity-100 ${folded ? '-rotate-90' : 'opacity-65'}`} />
                  </button>
                  <nav id={`sidebar-${group.id}`} aria-label={group.title} hidden={folded} className="mt-1 space-y-0.5">
                    {group.items.map((entry) => {
                      const { id, label, icon: Icon } = entry;
                      const active = isEntryActive(entry);
                      return (
                        <button
                          key={id}
                          type="button"
                          aria-current={active ? 'page' : undefined}
                          data-active={active && !folded ? 'true' : undefined}
                          onClick={() => selectAndClose(id)}
                          className={`group relative flex h-8 w-full items-center justify-between rounded-md px-2.5 text-[13px] transition-all duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 ${
                            active
                              ? 'border border-zinc-200/85 bg-white font-medium text-zinc-950 dark:border-white/[0.08] dark:bg-[#171B26] dark:text-zinc-50'
                              : 'border border-transparent font-normal text-zinc-600 hover:bg-white/60 hover:text-zinc-950 dark:text-zinc-400 dark:hover:bg-white/[0.05] dark:hover:text-zinc-100'
                          }`}
                        >
                          {active && (
                            <span aria-hidden="true" className="absolute top-1.5 bottom-1.5 left-0.5 w-[2.5px] rounded-full bg-indigo-600 dark:bg-indigo-400" />
                          )}
                          <span className="flex min-w-0 items-center gap-2.5">
                            <Icon className={`h-4 w-4 shrink-0 transition-colors ${active ? 'text-indigo-600 dark:text-indigo-400' : 'text-zinc-500 group-hover:text-zinc-800 dark:text-zinc-400 dark:group-hover:text-zinc-200'}`} />
                            <span className="truncate">{label}</span>
                          </span>
                          {id === 'sessions' && pendingApprovalCount > 0 && (
                            <span className="shrink-0 rounded-sm border border-amber-200/90 bg-amber-50 px-1.5 py-0.2 font-mono text-[11px] font-medium text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300">
                              {pendingApprovalCount}
                            </span>
                          )}
                        </button>
                      );
                    })}
                  </nav>
                </div>
              );
            })}
          </div>
          <div
            aria-hidden="true"
            className={`pointer-events-none absolute -inset-x-1 bottom-0 z-10 h-4 bg-gradient-to-t from-[#F2F3F7] via-[#F2F3F7]/85 to-transparent transition-opacity duration-150 dark:from-[#090B10] dark:via-[#090B10]/85 ${
              scrollHints.bottom ? 'opacity-100' : 'opacity-0'
            }`}
          />
        </div>

        <div className="mt-2 shrink-0 space-y-1.5 border-t border-zinc-200/80 pt-2.5 dark:border-zinc-800/80">
          {pendingApprovalCount > 0 && onOpenApprovals && (
            <button
              type="button"
              onClick={() => { onCloseMobile?.(); onOpenApprovals(); }}
              className="flex h-8 w-full items-center justify-between gap-2 rounded-md border border-amber-200/90 bg-amber-50/90 px-2.5 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100/80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-amber-500/40 dark:border-amber-500/30 dark:bg-amber-500/12 dark:text-amber-300 dark:hover:bg-amber-500/20"
            >
              <span className="flex min-w-0 items-center gap-2">
                <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
                <span className="truncate">{t('待人工审批', 'Pending Approvals')}</span>
              </span>
              <span className="shrink-0 rounded-sm bg-amber-600 px-1.5 py-0.2 font-mono text-[11px] text-white">{pendingApprovalCount}</span>
            </button>
          )}
          {onOpenCopilot && (
            <button
              type="button"
              onClick={() => { onCloseMobile?.(); onOpenCopilot(); }}
              className="flex h-8 w-full items-center gap-2 rounded-md border border-indigo-200/80 bg-indigo-50/75 px-2.5 text-[12.5px] font-medium text-indigo-900 transition-colors hover:bg-indigo-100/75 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:border-indigo-500/30 dark:bg-indigo-500/12 dark:text-indigo-200 dark:hover:bg-indigo-500/20"
            >
              <Sparkles className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />
              <span className="truncate">
                {/[\u4e00-\u9fff]$/.test(brandName.trim())
                  ? t('{brand}助手', '{brand} Assistant', { brand: brandName })
                  : t('{brand} 助手', '{brand} Assistant', { brand: brandName })}
              </span>
            </button>
          )}
          <div className="flex items-center gap-0.5 text-zinc-600 dark:text-zinc-400">
            <a href={docsHref} target="_blank" rel="noopener noreferrer" title={t('开发者文档', 'Developer Docs')} aria-label={t('开发者文档', 'Developer Docs')}
              className={`flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md px-2 text-[12.5px] font-medium transition-colors hover:bg-white/75 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:hover:bg-white/[0.06] ${
                activeItem === 'apidocs' || activeItem === 'sdk' ? 'text-indigo-700 dark:text-indigo-300' : 'text-zinc-600 hover:text-zinc-950 dark:text-zinc-400 dark:hover:text-zinc-100'
              }`}>
              <FileCode2 className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate">{t('开发者文档', 'Docs')}</span>
              <ExternalLink className="h-3 w-3 shrink-0 opacity-60" />
            </a>
            <button type="button" onClick={toggleLang} title={t('Switch to English', '切换为中文')} aria-label={t('Switch to English', '切换为中文')}
              className="grid h-8 w-8 place-items-center rounded-md text-[11.5px] font-medium transition-colors hover:bg-white/75 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:hover:bg-white/[0.06] dark:hover:text-zinc-100">
              {t('EN', '中文')}
            </button>
            <button type="button" onClick={onToggleTheme} title={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')} aria-label={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
              className="grid h-8 w-8 place-items-center rounded-md transition-colors hover:bg-white/75 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:hover:bg-white/[0.06] dark:hover:text-zinc-100">
              {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
            </button>
          </div>

          {currentUser && (
            <div className="flex items-center justify-between gap-1.5">
              <button type="button" onClick={() => selectAndClose('auth')} title={`${currentUser.display_name || currentUser.username} · @${currentUser.username}`} aria-label={t('账号与 API Key 管理', 'Account & API Keys')}
                className="flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md px-1.5 text-left transition-colors hover:bg-white/75 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:hover:bg-white/[0.06]">
                <span className="grid h-6 w-6 shrink-0 place-items-center rounded-md border border-zinc-200/90 bg-white text-[11px] font-semibold text-zinc-800 uppercase dark:border-zinc-700 dark:bg-[#171B26] dark:text-zinc-200">
                  {(currentUser.display_name || currentUser.username).slice(0, 1)}
                </span>
                <span className="truncate text-[12.5px] font-medium text-zinc-900 dark:text-zinc-100">{currentUser.display_name || currentUser.username}</span>
                <span className="truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">@{currentUser.username}</span>
              </button>
              <button type="button" onClick={onLogout} title={t('退出登录', 'Sign out')} aria-label={t('退出登录', 'Sign out')}
                className="grid h-8 w-8 shrink-0 place-items-center rounded-md text-zinc-500 transition-colors hover:bg-red-50 hover:text-red-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-400 dark:hover:bg-red-500/15 dark:hover:text-red-400">
                <LogOut className="h-3.5 w-3.5" />
              </button>
            </div>
          )}
        </div>
      </div>
    </aside>
  );

  return (
    <>
      <div className="hidden h-full shrink-0 lg:flex">{railContent}</div>
      {mobileOpen && (
        <div className="apex-backdrop-in fixed inset-0 z-50 flex bg-zinc-950/45 backdrop-blur-[2px] lg:hidden" onClick={onCloseMobile}>
          <div className="apex-drawer-left-in h-full shadow-2xl" onClick={(e) => e.stopPropagation()}>
            {railContent}
          </div>
        </div>
      )}
    </>
  );
}
