import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  Activity, Bell, Bot, Box, Brain, Building2, Clock, Cpu, FileCode2, FolderGit2, KeyRound,
  Languages, MessagesSquare, Moon, Network, Plus, Puzzle, Search, Server, ShieldAlert,
  SlidersHorizontal, Sparkles, Sun, Terminal, Wrench,
} from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { SidebarItem } from '../lib/urlState';
import type { AXTask, Tenant } from '../types/api';
import { Badge, useDialogA11y } from './ui';

export const CMD_RECENTS_KEY = 'apex_cmd_recents';

export function recordRecentAgent(name: string) {
  if (!name) return;
  try {
    const raw = JSON.parse(localStorage.getItem(CMD_RECENTS_KEY) ?? '[]');
    const prev: string[] = Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : [];
    const next = [name, ...prev.filter((x) => x !== name)].slice(0, 5);
    localStorage.setItem(CMD_RECENTS_KEY, JSON.stringify(next));
  } catch {
    /* ignore storage errors */
  }
}

function readRecentAgents(): string[] {
  try {
    const raw = JSON.parse(localStorage.getItem(CMD_RECENTS_KEY) ?? '[]');
    return Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : [];
  } catch {
    return [];
  }
}

interface CommandItem {
  id: string;
  group: 'recent' | 'actions' | 'nav' | 'agents' | 'tenants';
  label: string;
  sub?: string;
  badge?: string;
  keywords: string;
  icon: ReactNode;
  onRun: () => void;
}

export function CommandPalette({
  open,
  onClose,
  isAdmin,
  tasks,
  tenants,
  activeTenant,
  pendingApprovalCount,
  theme,
  onSelectView,
  onOpenAgent,
  onOpenCreateAgent,
  onOpenNewSession,
  onOpenCopilot,
  onOpenApprovals,
  onSelectTenant,
  onToggleTheme,
}: {
  open: boolean;
  onClose: () => void;
  isAdmin: boolean;
  tasks: AXTask[];
  tenants: Tenant[];
  activeTenant: string;
  pendingApprovalCount: number;
  theme: 'light' | 'dark';
  onSelectView: (item: SidebarItem) => void;
  onOpenAgent: (name: string) => void;
  onOpenCreateAgent: () => void;
  onOpenNewSession: () => void;
  onOpenCopilot: () => void;
  onOpenApprovals: () => void;
  onSelectTenant: (slug: string) => void;
  onToggleTheme: () => void;
}) {
  const { lang, toggleLang, t } = useI18n();
  const [query, setQuery] = useState('');
  const [activeIdx, setActiveIdx] = useState(0);
  const [recentNames, setRecentNames] = useState<string[]>([]);
  const dialogRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  useDialogA11y(open, dialogRef, onClose);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setActiveIdx(0);
    setRecentNames(readRecentAgents());
    const raf = window.requestAnimationFrame(() => inputRef.current?.focus({ preventScroll: true }));
    return () => window.cancelAnimationFrame(raf);
  }, [open]);

  const items = useMemo<CommandItem[]>(() => {
    const taskMap = new Map(tasks.map((tk) => [tk.metadata.name, tk]));
    const recentItems: CommandItem[] = recentNames
      .filter((name) => taskMap.has(name))
      .slice(0, 5)
      .map((name) => {
        const tk = taskMap.get(name)!;
        return {
          id: `recent-${name}`,
          group: 'recent',
          label: name,
          sub: tk.metadata.id || undefined,
          badge: tk.bridge?.online ? t('在线', 'Online') : undefined,
          keywords: `recent ${name} ${tk.metadata.id || ''} 最近`,
          icon: <Clock className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />,
          onRun: () => onOpenAgent(name),
        };
      });

    const actions: CommandItem[] = [
      {
        id: 'act-new-agent',
        group: 'actions',
        label: t('新建 Agent', 'New Agent'),
        sub: t('创建或配置新的智能体实例', 'Create a new Agent instance'),
        keywords: 'new create agent instance 新建 创建 智能体',
        icon: <Plus className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />,
        onRun: onOpenCreateAgent,
      },
      {
        id: 'act-new-session',
        group: 'actions',
        label: t('进入会话中心', 'Open Sessions'),
        sub: t('查看运行中的会话或发起新对话', 'Browse sessions or start a chat'),
        keywords: 'session chat new 会话 对话',
        icon: <MessagesSquare className="h-4 w-4 text-zinc-600 dark:text-zinc-300" />,
        onRun: onOpenNewSession,
      },
      {
        id: 'act-copilot',
        group: 'actions',
        label: t('打开平台助手', 'Open Platform Assistant'),
        sub: t('AI 链路诊断与智能体配置辅助', 'AI trace diagnosis and setup'),
        keywords: 'ai copilot assistant diagnose 助手 诊断',
        icon: <Sparkles className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />,
        onRun: onOpenCopilot,
      },
      ...(pendingApprovalCount > 0 ? [{
        id: 'act-approvals',
        group: 'actions' as const,
        label: t('处理待人工审批', 'Review Pending Approvals'),
        badge: String(pendingApprovalCount),
        keywords: 'approval hitl pending 审批 人工',
        icon: <ShieldAlert className="h-4 w-4 text-amber-600 dark:text-amber-400" />,
        onRun: onOpenApprovals,
      }] : []),
      {
        id: 'act-theme',
        group: 'actions',
        label: theme === 'dark' ? t('切换到亮色模式', 'Switch to Light Mode') : t('切换到深色模式', 'Switch to Dark Mode'),
        keywords: 'theme dark light mode 主题 深色 亮色',
        icon: theme === 'dark' ? <Sun className="h-4 w-4 text-amber-500" /> : <Moon className="h-4 w-4 text-zinc-600 dark:text-zinc-300" />,
        onRun: onToggleTheme,
      },
      {
        id: 'act-lang',
        group: 'actions',
        label: lang === 'en' ? '切换为中文界面' : 'Switch to English UI',
        keywords: 'lang language zh en 语言 中文 英文',
        icon: <Languages className="h-4 w-4 text-zinc-600 dark:text-zinc-300" />,
        onRun: toggleLang,
      },
    ];

    const isTenantAdmin = isAdmin || tenants.find((tn) => tn.slug === activeTenant)?.member_role === 'admin';
    const navDefs: Array<{ id: SidebarItem; label: string; icon: ReactNode; kw: string }> = [
      { id: 'hub', label: t('Agent', 'Agents'), icon: <Bot className="h-4 w-4" />, kw: 'hub agents 列表' },
      { id: 'sessions', label: t('会话', 'Sessions'), icon: <MessagesSquare className="h-4 w-4" />, kw: 'sessions chat 会话' },
      { id: 'collab', label: t('Agent 团队', 'Agent Teams'), icon: <Network className="h-4 w-4" />, kw: 'collab team multi 团队 协作' },
      { id: 'observability', label: t('运行观测', 'Observability'), icon: <Activity className="h-4 w-4" />, kw: 'observability traces trajectories cost 观测 轨迹 费用' },
      { id: 'capabilities', label: t('连接器与技能', 'Connectors & Skills'), icon: <Wrench className="h-4 w-4" />, kw: 'connector mcp skill capabilities 连接器 技能 能力' },
      { id: 'memories', label: t('记忆', 'Memories'), icon: <Brain className="h-4 w-4" />, kw: 'memories dream 记忆' },
      { id: 'workspaces', label: t('工作环境', 'Environments'), icon: <FolderGit2 className="h-4 w-4" />, kw: 'workspaces environments 工作环境 工作区' },
      { id: 'artifacts', label: t('运行产物', 'Run Artifacts'), icon: <Box className="h-4 w-4" />, kw: 'artifacts files 产物' },
      { id: 'platform', label: t('模型与网关', 'Models & Gateways'), icon: <Cpu className="h-4 w-4" />, kw: 'models gateways platform 模型 网关' },
      { id: 'runtimes', label: t('Agent 运行时', 'Agent Runtimes'), icon: <Puzzle className="h-4 w-4" />, kw: 'runtimes templates acp omp pi 运行时 沙箱' },
      { id: 'env-profiles', label: t('环境变量', 'Env Profiles'), icon: <SlidersHorizontal className="h-4 w-4" />, kw: 'env profiles secrets 环境变量' },
      { id: 'webhooks', label: t('自动化与回调', 'Automations'), icon: <Bell className="h-4 w-4" />, kw: 'webhooks triggers automations 回调 触发器 自动化' },
      ...(isTenantAdmin ? [{ id: 'sandboxes' as const, label: t('通用沙箱', 'Sandboxes'), icon: <Terminal className="h-4 w-4" />, kw: 'sandboxes exec storage files 沙箱 持久化' }] : []),
      ...(isAdmin ? [{ id: 'resources' as const, label: t('系统资源', 'System Resources'), icon: <Server className="h-4 w-4" />, kw: 'resources cluster nodes pods 系统资源' }] : []),
      { id: 'auth', label: t('租户与密钥', 'Tenants & Keys'), icon: <KeyRound className="h-4 w-4" />, kw: 'auth tenants users keys 租户 密钥 用户' },
      { id: 'apidocs', label: t('开发者文档', 'Developer Docs'), icon: <FileCode2 className="h-4 w-4" />, kw: 'docs api rpc a2a sdk 文档' },
    ];
    const navItems: CommandItem[] = navDefs.map((n) => ({
      id: `nav-${n.id}`,
      group: 'nav',
      label: n.label,
      keywords: `${n.label} ${n.kw}`,
      icon: n.icon,
      onRun: () => onSelectView(n.id),
    }));

    const agentItems: CommandItem[] = tasks.map((task) => ({
      id: `agent-${task.metadata.name}`,
      group: 'agents',
      label: task.metadata.name,
      sub: task.metadata.id || undefined,
      badge: task.bridge?.online ? t('在线', 'Online') : undefined,
      keywords: `${task.metadata.name} ${task.metadata.id || ''} agent`,
      icon: <Bot className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />,
      onRun: () => onOpenAgent(task.metadata.name),
    }));

    const tenantItems: CommandItem[] = tenants
      .filter((tn) => tn.slug !== activeTenant)
      .map((tn) => ({
        id: `tenant-${tn.slug}`,
        group: 'tenants',
        label: t('切换空间 · {name}', 'Switch Tenant · {name}', { name: tn.name }),
        sub: tn.slug,
        keywords: `tenant space switch ${tn.name} ${tn.slug} 租户 切换`,
        icon: <Building2 className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />,
        onRun: () => onSelectTenant(tn.slug),
      }));

    return [...recentItems, ...actions, ...navItems, ...agentItems, ...tenantItems];
  }, [
    activeTenant, isAdmin, lang, onOpenAgent, onOpenApprovals, onOpenCopilot, onOpenCreateAgent,
    onOpenNewSession, onSelectTenant, onSelectView, onToggleTheme, pendingApprovalCount, recentNames, t, tasks,
    tenants, theme, toggleLang,
  ]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) {
      const rec = items.filter((it) => it.group === 'recent').slice(0, 5);
      const act = items.filter((it) => it.group === 'actions').slice(0, 6);
      const nav = items.filter((it) => it.group === 'nav').slice(0, 8);
      const ag = items.filter((it) => it.group === 'agents').slice(0, 6);
      const tn = items.filter((it) => it.group === 'tenants').slice(0, 4);
      return [...rec, ...act, ...nav, ...ag, ...tn];
    }
    return items.filter((it) => it.group !== 'recent' && `${it.label} ${it.sub || ''} ${it.keywords}`.toLowerCase().includes(q));
  }, [items, query]);

  useEffect(() => {
    setActiveIdx(0);
  }, [query]);

  useEffect(() => {
    const el = listRef.current?.querySelector<HTMLElement>(`[data-cmd-idx="${activeIdx}"]`);
    el?.scrollIntoView({ block: 'nearest' });
  }, [activeIdx]);

  if (!open) return null;

  const groupLabels: Record<CommandItem['group'], string> = {
    recent: t('最近访问', 'Recent'),
    actions: t('快捷操作', 'Quick Actions'),
    nav: t('页面导航', 'Navigation'),
    agents: t('Agent 实例', 'Agents'),
    tenants: t('切换租户空间', 'Switch Tenant'),
  };

  const orderedGroups: CommandItem['group'][] = ['recent', 'actions', 'nav', 'agents', 'tenants'];
  const grouped = orderedGroups
    .map((g) => ({ group: g, label: groupLabels[g], items: filtered.filter((it) => it.group === g) }))
    .filter((g) => g.items.length > 0);

  const flatOrder = grouped.flatMap((g) => g.items);

  const execute = (item?: CommandItem) => {
    if (!item) return;
    onClose();
    item.onRun();
  };

  return (
    <div className="apex-backdrop-in fixed inset-0 z-[70] flex items-start justify-center bg-zinc-950/45 px-4 pt-[12vh] backdrop-blur-[3px]" onClick={onClose}>
      <div
        ref={dialogRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={t('全局命令面板', 'Command Palette')}
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') {
            e.preventDefault();
            setActiveIdx((i) => (flatOrder.length ? (i + 1) % flatOrder.length : 0));
          } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            setActiveIdx((i) => (flatOrder.length ? (i - 1 + flatOrder.length) % flatOrder.length : 0));
          } else if (e.key === 'Enter') {
            e.preventDefault();
            execute(flatOrder[activeIdx]);
          }
        }}
        className="apex-modal-in flex max-h-[70vh] w-full max-w-xl flex-col overflow-hidden rounded-xl border border-zinc-200/90 bg-white shadow-[0_24px_60px_-12px_rgba(15,23,42,0.28)] outline-none dark:border-zinc-800 dark:bg-[#151822]"
      >
        <div className="flex items-center gap-2.5 border-b border-zinc-200/80 px-4 py-3.5 dark:border-zinc-800">
          <Search className="h-4 w-4 shrink-0 text-zinc-500 dark:text-zinc-400" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t('输入页面名称、Agent、租户或快捷指令...', 'Jump to page, Agent, tenant, or action...')}
            aria-label={t('搜索命令', 'Search commands')}
            className="w-full bg-transparent text-[13.5px] text-zinc-900 placeholder:text-zinc-500 outline-none dark:text-zinc-100 dark:placeholder:text-zinc-400"
          />
          <kbd className="shrink-0 rounded-sm border border-zinc-200 bg-[#F7F8FB] px-1.5 py-0.5 font-mono text-[11px] text-zinc-500 dark:border-zinc-700 dark:bg-[#1B1F2D] dark:text-zinc-400">ESC</kbd>
        </div>

        <div ref={listRef} className="sidebar-scroll flex-1 overflow-y-auto p-2">
          {!flatOrder.length ? (
            <div className="py-10 text-center text-[13px] text-zinc-500 dark:text-zinc-400">
              {t('没有匹配的指令或资源', 'No matching commands or resources')}
            </div>
          ) : (
            <div className="space-y-3">
              {grouped.map((section) => (
                <div key={section.group}>
                  <div className="px-2.5 pb-1 text-[11.5px] font-medium text-zinc-500 dark:text-zinc-400">
                    {section.label}
                  </div>
                  <div className="space-y-0.5">
                    {section.items.map((item) => {
                      const idx = flatOrder.indexOf(item);
                      const active = idx === activeIdx;
                      return (
                        <button
                          key={item.id}
                          type="button"
                          data-cmd-idx={idx}
                          onMouseEnter={() => setActiveIdx(idx)}
                          onClick={() => execute(item)}
                          className={`flex w-full items-center justify-between gap-3 rounded-md px-2.5 py-2 text-left text-[13px] transition-colors ${
                            active
                              ? 'bg-indigo-50/90 text-indigo-950 dark:bg-indigo-500/15 dark:text-indigo-50'
                              : 'text-zinc-700 hover:bg-zinc-100/80 dark:text-zinc-300 dark:hover:bg-zinc-800/70'
                          }`}
                        >
                          <span className="flex min-w-0 items-center gap-2.5">
                            <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{item.icon}</span>
                            <span className="min-w-0">
                              <span className="block truncate font-medium">{item.label}</span>
                              {item.sub && <span className="block truncate text-[11.5px] text-zinc-500 dark:text-zinc-400">{item.sub}</span>}
                            </span>
                          </span>
                          {item.badge && <Badge tone={item.group === 'agents' || item.group === 'recent' ? 'emerald' : 'slate'} mono>{item.badge}</Badge>}
                        </button>
                      );
                    })}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="flex items-center justify-between border-t border-zinc-200/80 bg-[#F7F8FB] px-4 py-2 text-[11.5px] text-zinc-500 dark:border-zinc-800 dark:bg-[#10131B] dark:text-zinc-400">
          <span>↑↓ {t('选择', 'Navigate')} · Enter {t('执行', 'Run')}</span>
          <span className="font-mono">⌘K / Ctrl+K</span>
        </div>
      </div>
    </div>
  );
}
