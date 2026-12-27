import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity, Bell, Bot, Box, Brain, Check, ChevronDown, ChevronsUpDown, Cpu, ExternalLink, FileCode2, FolderGit2, KeyRound,
  LogOut, MessagesSquare, Moon, Network,
  Puzzle, Search, Server, ShieldAlert, SlidersHorizontal, Sparkles, Sun, Wrench,
} from 'lucide-react';
import logoImg from '../assets/logo.svg';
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
}

export function Sidebar({
  activeItem, onSelectItem, theme, onToggleTheme,
  currentUser, tenants, activeTenant, onSelectTenant, pendingApprovalCount = 0, onOpenApprovals, onOpenCommandPalette, onOpenCopilot, onLogout, brandName = 'Apex',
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

  const docsHref = useMemo(
    () => `${APP_HOME}${buildAppURLSearch({ view: 'apidocs', tenant: activeTenant, standalone: true })}`,
    [activeTenant],
  );

  const navGroups = useMemo<Array<{ id: string; title: string; items: Array<{ id: SidebarItem; label: string; icon: typeof Bot }> }>>(() => [
    {
      id: 'work', title: t('工作台', 'Workbench'),
      items: [
        { id: 'hub', label: t('Agent', 'Agents'), icon: Bot },
        { id: 'sessions', label: t('会话', 'Sessions'), icon: MessagesSquare },
        { id: 'collab', label: t('Agent 团队', 'Agent Teams'), icon: Network },
      ],
    },
    {
      id: 'data', title: t('能力与数据', 'Capabilities & Data'),
      items: [
        { id: 'capabilities', label: t('连接器与技能', 'Connectors & Skills'), icon: Wrench },
        { id: 'memories', label: t('记忆', 'Memories'), icon: Brain },
        { id: 'workspaces', label: t('工作环境', 'Environments'), icon: FolderGit2 },
        { id: 'artifacts', label: t('运行产物', 'Run Artifacts'), icon: Box },
      ],
    },
    {
      id: 'config', title: t('运行配置', 'Runtime Config'),
      items: [
        { id: 'platform', label: t('模型与网关', 'Models & Gateways'), icon: Cpu },
        { id: 'runtimes', label: t('运行时', 'Runtimes'), icon: Puzzle },
        { id: 'env-profiles', label: t('环境变量', 'Env Profiles'), icon: SlidersHorizontal },
      ],
    },
    {
      id: 'management', title: t('观测与管理', 'Monitoring & Admin'),
      items: [
        { id: 'observability', label: t('运行观测', 'Observability'), icon: Activity },
        { id: 'webhooks', label: t('回调通知', 'Webhooks'), icon: Bell },
        ...(currentUser?.role === 'admin' ? [{ id: 'resources' as const, label: t('系统资源', 'System Resources'), icon: Server }] : []),
        { id: 'auth', label: t('租户与密钥', 'Tenants & Keys'), icon: KeyRound },
      ],
    },
  ], [t, currentUser?.role]);

  const currentTenantObj = tenants.find((t) => t.slug === activeTenant) || tenants[0] || null;

  const tenantName = currentTenantObj?.name || activeTenant;
  const tenantSlug = currentTenantObj?.slug || activeTenant;
  const brand = (
    <>
      <span className="grid h-7 w-7 shrink-0 place-items-center rounded-md bg-zinc-950 p-1.5 ring-1 ring-zinc-900/10 dark:bg-zinc-100 dark:ring-white/10">
        <img src={logoImg} alt="" className="h-full w-full object-contain brightness-0 invert dark:invert-0" />
      </span>
      <span className="min-w-0 flex-1 leading-tight">
        <span className="block truncate text-[13.5px] font-semibold tracking-[-0.02em] text-zinc-950 dark:text-zinc-100">{brandName}</span>
        {currentTenantObj && (
          <span className="mt-0.5 flex items-baseline gap-1.5 text-[11px] text-zinc-500 dark:text-zinc-400">
            <span className="truncate">{tenantName}</span>
            {tenantName !== tenantSlug && <span className="max-w-1/2 truncate font-mono text-[10.5px] text-zinc-400 dark:text-zinc-500">{tenantSlug}</span>}
          </span>
        )}
      </span>
    </>
  );

  return (
    <aside className="flex h-full w-[248px] shrink-0 flex-col bg-[#fafafa] select-none dark:bg-[#09090b]">
      <div className="flex h-13 shrink-0 items-center px-3">
        {currentTenantObj ? (
          <div ref={tenantMenuRef} className="relative w-full">
            <button type="button" onClick={() => setTenantMenuOpen((v) => !v)}
              aria-label={t('切换租户空间', 'Switch tenant workspace')} aria-expanded={tenantMenuOpen}
              title={tenantName === tenantSlug ? `${brandName} · ${tenantName}` : `${brandName} · ${tenantName} · ${tenantSlug}`}
              className="flex h-9 w-full items-center gap-2.5 rounded-md px-1.5 text-left transition-colors hover:bg-zinc-200/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 aria-expanded:bg-zinc-200/60 dark:hover:bg-zinc-900 dark:aria-expanded:bg-zinc-900">
              {brand}
              <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 text-zinc-400 dark:text-zinc-500" />
            </button>

            {tenantMenuOpen && (
              <div className="apex-popover-in absolute top-full right-0 left-0 z-40 mt-1.5 overflow-hidden rounded-lg border border-zinc-200 bg-white p-1 shadow-[0_12px_32px_-8px_rgba(0,0,0,0.14)] dark:border-zinc-800 dark:bg-zinc-900">
                <div className="px-2 py-1 text-[11px] font-medium text-zinc-500 dark:text-zinc-400">{t('切换租户空间', 'Switch Tenant')}</div>
                <div className="sidebar-scroll max-h-56 space-y-0.5 overflow-y-auto">
                  {tenants.map((t) => {
                    const selected = t.slug === activeTenant;
                    return (
                      <button key={t.id} type="button" onClick={() => { setTenantMenuOpen(false); if (!selected) onSelectTenant(t.slug); }}
                        className={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 ${
                          selected ? 'bg-zinc-100 text-zinc-950 dark:bg-zinc-800 dark:text-zinc-50'
                            : 'text-zinc-700 hover:bg-zinc-100/80 dark:text-zinc-300 dark:hover:bg-zinc-800/70'
                        }`}>
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate font-medium">{t.name}</span>
                            <span className="rounded-[4px] border border-zinc-200 bg-white px-1 py-0.2 text-[10.5px] font-normal text-zinc-500 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-400">
                              {roleLabel(t.member_role)}
                            </span>
                          </div>
                          <div className="truncate font-mono text-[10.5px] text-zinc-500 dark:text-zinc-400">{t.slug}</div>
                        </div>
                        {selected && <Check className="h-3.5 w-3.5 shrink-0 text-zinc-900 dark:text-zinc-100" />}
                      </button>
                    );
                  })}
                </div>
                <div className="mt-1 border-t border-zinc-100 pt-1 dark:border-zinc-800">
                  <button type="button" onClick={() => { setTenantMenuOpen(false); onSelectItem('auth'); }}
                    className="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-[11.5px] font-medium text-zinc-600 hover:bg-zinc-100 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:text-zinc-300 dark:hover:bg-zinc-800 dark:hover:text-zinc-100">
                    <span>{t('管理空间与成员', 'Manage Tenants & Members')}</span><span className="text-[11px]">→</span>
                  </button>
                </div>
              </div>
            )}
          </div>
        ) : (
          <div className="flex h-10 w-full items-center gap-2 px-1.5">{brand}</div>
        )}
      </div>

      <div className="flex min-h-0 flex-1 flex-col px-3 pt-1 pb-2">
      {onOpenCommandPalette && (
        <button
          type="button"
          onClick={onOpenCommandPalette}
          aria-label={t('打开命令面板', 'Open command palette')}
          className="flex h-7 w-full shrink-0 items-center justify-between gap-2 rounded-md border border-zinc-200 bg-white px-2.5 text-xs text-zinc-500 transition-colors duration-150 hover:border-zinc-300 hover:text-zinc-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-800 dark:bg-zinc-900/80 dark:text-zinc-400 dark:hover:border-zinc-700 dark:hover:text-zinc-100"
        >
          <span className="flex min-w-0 items-center gap-2">
            <Search className="h-3.5 w-3.5 shrink-0 text-zinc-400 dark:text-zinc-500" />
            <span className="truncate">{t('快速跳转...', 'Quick jump...')}</span>
          </span>
          <kbd className="shrink-0 rounded-[4px] border border-zinc-200 bg-zinc-50 px-1 py-0.2 font-mono text-[10px] leading-4 text-zinc-500 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-400">⌘K</kbd>
        </button>
      )}

      <div className="relative mt-2.5 min-h-0 flex-1">
        <div
          aria-hidden="true"
          className={`pointer-events-none absolute -inset-x-1 top-0 z-10 h-4 bg-gradient-to-b from-[#fafafa] via-[#fafafa]/85 to-transparent transition-opacity duration-150 dark:from-[#09090b] dark:via-[#09090b]/80 ${
            scrollHints.top ? 'opacity-100' : 'opacity-0'
          }`}
        />
        <div
          ref={navScrollRef}
          onScroll={handleNavScroll}
          className="sidebar-scroll -mr-2 -ml-1 flex h-full flex-col gap-[clamp(8px,calc((100vh-580px)/16),18px)] overflow-y-auto py-0.5 pr-1.5 pl-1"
        >
          {navGroups.map((group) => {
            const folded = collapsed.includes(group.id);
            const containsActive = folded && group.items.some(({ id }) => id === activeItem);
            return (
              <div key={group.id} className="shrink-0">
                <button
                  type="button"
                  aria-expanded={!folded}
                  aria-controls={`sidebar-${group.id}`}
                  data-active={containsActive || undefined}
                  onClick={() => toggleGroup(group.id)}
                  className={`group flex h-5 w-full items-center justify-between rounded-md px-2 text-[11px] font-medium tracking-[0.01em] transition-colors hover:bg-zinc-200/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:hover:bg-zinc-900/75 ${
                    containsActive ? 'text-zinc-950 dark:text-zinc-100' : 'text-zinc-500 hover:text-zinc-800 dark:text-zinc-500 dark:hover:text-zinc-300'
                  }`}
                >
                  {group.title}
                  <ChevronDown aria-hidden="true" className={`h-3 w-3 transition group-hover:opacity-100 group-focus-visible:opacity-100 ${folded ? '-rotate-90' : 'opacity-50'}`} />
                </button>
                <nav id={`sidebar-${group.id}`} aria-label={group.title} hidden={folded} className="mt-0.5 space-y-0.5">
                  {group.items.map(({ id, label, icon: Icon }) => {
                    const active = activeItem === id;
                    return (
                      <button key={id} type="button" aria-current={active ? 'page' : undefined} data-active={active && !folded ? 'true' : undefined} onClick={() => onSelectItem(id)}
                        className={`group flex h-[clamp(24px,calc((100vh-308px)/15.6),32px)] w-full items-center justify-between rounded-md px-2 text-[12.5px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 ${
                          active ? 'bg-zinc-200/75 font-medium text-zinc-950 dark:bg-zinc-800/85 dark:text-zinc-50'
                            : 'font-normal text-zinc-600 hover:bg-zinc-200/45 hover:text-zinc-950 dark:text-zinc-400 dark:hover:bg-zinc-900 dark:hover:text-zinc-100'
                        }`}>
                        <span className="flex min-w-0 items-center gap-2">
                          <Icon className={`h-3.5 w-3.5 shrink-0 transition-colors ${active ? 'text-zinc-950 dark:text-zinc-100' : 'text-zinc-400 group-hover:text-zinc-700 dark:text-zinc-500 dark:group-hover:text-zinc-300'}`} />
                          <span className="truncate">{label}</span>
                        </span>
                        {id === 'sessions' && pendingApprovalCount > 0 && (
                          <span className="shrink-0 rounded-[4px] border border-amber-200/80 bg-amber-50 px-1.5 py-0.2 font-mono text-[10.5px] font-medium text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300">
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
          className={`pointer-events-none absolute -inset-x-1 bottom-0 z-10 h-4 bg-gradient-to-t from-[#fafafa] via-[#fafafa]/85 to-transparent transition-opacity duration-150 dark:from-[#09090b] dark:via-[#09090b]/80 ${
            scrollHints.bottom ? 'opacity-100' : 'opacity-0'
          }`}
        />
      </div>

      <div className="mt-1.5 shrink-0 space-y-1 border-t border-zinc-200/80 pt-2 dark:border-zinc-800/80">
        {pendingApprovalCount > 0 && onOpenApprovals && (
          <button
            type="button"
            onClick={onOpenApprovals}
            className="flex h-7 w-full items-center justify-between gap-2 rounded-md border border-amber-200/90 bg-amber-50/70 px-2.5 text-[12px] font-medium text-amber-800 transition-colors hover:bg-amber-100/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-amber-500/40 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300 dark:hover:bg-amber-500/20"
          >
            <span className="flex min-w-0 items-center gap-2">
              <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
              <span className="truncate">{t('待人工审批', 'Pending Approvals')}</span>
            </span>
            <span className="shrink-0 rounded-[4px] bg-amber-600 px-1.5 py-0.2 font-mono text-[10.5px] text-white">{pendingApprovalCount}</span>
          </button>
        )}
        {onOpenCopilot && (
          <button
            type="button"
            onClick={onOpenCopilot}
            className="flex h-7 w-full items-center gap-2 rounded-md border border-zinc-200 bg-white px-2.5 text-[12px] font-medium text-zinc-700 transition-colors hover:border-zinc-300 hover:bg-zinc-50 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-zinc-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
          >
            <Sparkles className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
            <span className="truncate">
              {/[\u4e00-\u9fff]$/.test(brandName.trim())
                ? t('{brand}助手', '{brand} Assistant', { brand: brandName })
                : t('{brand} 助手', '{brand} Assistant', { brand: brandName })}
            </span>
          </button>
        )}
        <div className="flex items-center gap-0.5 text-zinc-600 dark:text-zinc-400">
          <a href={docsHref} target="_blank" rel="noopener noreferrer" title={t('开发者文档', 'Developer Docs')} aria-label={t('开发者文档', 'Developer Docs')}
            className={`flex h-7 min-w-0 flex-1 items-center gap-2 rounded-md px-2 text-[12px] font-medium transition-colors hover:bg-zinc-200/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:hover:bg-zinc-900 ${
              activeItem === 'apidocs' || activeItem === 'sdk' ? 'text-zinc-950 dark:text-zinc-100' : 'text-zinc-600 hover:text-zinc-950 dark:text-zinc-400 dark:hover:text-zinc-100'
            }`}>
            <FileCode2 className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">{t('开发者文档', 'Docs')}</span>
            <ExternalLink className="h-3 w-3 shrink-0 opacity-50" />
          </a>
          <button type="button" onClick={toggleLang} title={t('Switch to English', '切换为中文')} aria-label={t('Switch to English', '切换为中文')}
            className="grid h-7 w-7 place-items-center rounded-md text-[11px] font-medium transition-colors hover:bg-zinc-200/50 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:hover:bg-zinc-900 dark:hover:text-zinc-100">
            {t('EN', '中文')}
          </button>
          <button type="button" onClick={onToggleTheme} title={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')} aria-label={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
            className="grid h-7 w-7 place-items-center rounded-md transition-colors hover:bg-zinc-200/50 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:hover:bg-zinc-900 dark:hover:text-zinc-100">
            {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </button>
        </div>

        {currentUser && (
          <div className="flex items-center justify-between gap-1.5">
            <button type="button" onClick={() => onSelectItem('auth')} title={`${currentUser.display_name || currentUser.username} · @${currentUser.username}`} aria-label={t('账号与 API Key 管理', 'Account & API Keys')}
              className="flex h-7 min-w-0 flex-1 items-center gap-2 rounded-md px-1.5 text-left transition-colors hover:bg-zinc-200/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:hover:bg-zinc-900/80">
              <span className="grid h-5 w-5 shrink-0 place-items-center rounded-[5px] border border-zinc-200 bg-white text-[10px] font-semibold text-zinc-700 uppercase dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200">
                {(currentUser.display_name || currentUser.username).slice(0, 1)}
              </span>
              <span className="truncate text-[12px] font-medium text-zinc-800 dark:text-zinc-200">{currentUser.display_name || currentUser.username}</span>
              <span className="truncate font-mono text-[10.5px] text-zinc-500 dark:text-zinc-500">@{currentUser.username}</span>
            </button>
            <button type="button" onClick={onLogout} title={t('退出登录', 'Sign out')} aria-label={t('退出登录', 'Sign out')}
              className="grid h-7 w-7 shrink-0 place-items-center rounded-md text-zinc-500 transition-colors hover:bg-red-50 hover:text-red-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:text-zinc-400 dark:hover:bg-red-500/15 dark:hover:text-red-400">
              <LogOut className="h-3.5 w-3.5" />
            </button>
          </div>
        )}
      </div>
      </div>
    </aside>
  );
}
