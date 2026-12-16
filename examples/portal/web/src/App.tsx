import { useCallback, useEffect, useState } from 'react';
import { Activity, Compass, LogOut, MessageSquare, Moon, Plus, Search, Sparkles, Sun, Users } from 'lucide-react';
import { AssistantModal } from './components/AssistantModal';
import { ChatView } from './components/ChatView';
import { ObservabilityView } from './components/ObservabilityView';
import { TeamView } from './components/TeamView';
import { cx } from './components/ui';
import { portalAPI } from './lib/api';
import type { Assistant, ConsumerTeam, FriendlyCapability, PortalMeta, PortalUser } from './types';

type Tab = 'market' | 'chat' | 'teams' | 'observability';

export function App() {
  const [meta, setMeta] = useState<PortalMeta | null>(null);
  const [auth, setAuth] = useState<{ user: PortalUser | null; guest: boolean; ready: boolean }>({ user: null, guest: false, ready: false });
  const [theme, setTheme] = useState<'light' | 'dark'>(() => (localStorage.getItem('portal_theme') === 'dark' ? 'dark' : 'light'));
  const [nav, setNav] = useState<{ tab: Tab; activeID: string | null; sid?: string; obsID: string }>({ tab: 'market', activeID: null, obsID: '' });
  const [data, setData] = useState<{ assistants: Assistant[]; teams: ConsumerTeam[]; caps: FriendlyCapability[] }>({ assistants: [], teams: [], caps: [] });
  const [query, setQuery] = useState('');
  const [modal, setModal] = useState<{ open: boolean; editing: Assistant | null }>({ open: false, editing: null });
  const [login, setLogin] = useState({ username: '', displayName: '', err: '', loading: false });

  useEffect(() => { document.documentElement.classList.toggle('dark', theme === 'dark'); localStorage.setItem('portal_theme', theme); }, [theme]);
  const loadData = useCallback(async () => {
    const [aRes, tRes, cRes] = await Promise.allSettled([portalAPI.listAssistants(), portalAPI.listTeams(), portalAPI.listCapabilities()]);
    const assistants = aRes.status === 'fulfilled' ? aRes.value.assistants || [] : null;
    setData((d) => ({ assistants: assistants ?? d.assistants, teams: tRes.status === 'fulfilled' ? tRes.value.teams || [] : d.teams, caps: cRes.status === 'fulfilled' ? cRes.value.capabilities || [] : d.caps }));
    if (assistants) setNav((n) => ({ ...n, activeID: n.activeID && assistants.some((x) => x.id === n.activeID) ? n.activeID : assistants[0]?.id || null }));
  }, []);
  useEffect(() => {
    let alive = true;
    portalAPI.getMeta().then((m) => { if (alive) { setMeta(m); document.title = m.brand_name || 'Apex Portal Demo'; } }).catch(() => {});
    portalAPI.getMe().then((r) => alive && setAuth({ user: r.user, guest: Boolean(r.guest_mode), ready: true })).catch(() => alive && setAuth({ user: null, guest: false, ready: true }));
    return () => { alive = false; };
  }, []);
  useEffect(() => { if (auth.user) loadData(); }, [auth.user, loadData]);
  const doPortalLogin = async (username: string, displayName?: string) => {
    setLogin((p) => ({ ...p, loading: true, err: '' }));
    try { const r = await portalAPI.login(username.trim(), displayName?.trim()); setAuth({ user: r.user, guest: false, ready: true }); }
    catch (err) { setLogin((p) => ({ ...p, err: (err as Error).message })); } finally { setLogin((p) => ({ ...p, loading: false })); }
  };
  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    await doPortalLogin(login.username, login.displayName);
  };
  const openChat = (id: string, sid?: string) => setNav((n) => ({ ...n, tab: 'chat', activeID: id, sid }));
  const openObs = (obsID = '') => setNav((n) => ({ ...n, tab: 'observability', obsID }));
  const handleLogout = async () => { await portalAPI.logout().catch(() => {}); setAuth((a) => ({ ...a, user: null })); setData((d) => ({ ...d, assistants: [] })); setNav((n) => ({ ...n, activeID: null })); };
  const handleDelete = async (a: Assistant) => { if (!window.confirm(`确定删除助手「${a.name}」吗？`)) return; await portalAPI.deleteAssistant(a.id); await loadData(); setNav((n) => ({ ...n, tab: 'market' })); };
  const activeAssistant = data.assistants.find((a) => a.id === nav.activeID) || null, q = query.trim().toLowerCase(), brand = meta?.brand_name || 'Apex Portal Demo';
  const filtered = data.assistants.filter((a) => !q || a.name.toLowerCase().includes(q) || (a.description || '').toLowerCase().includes(q));

  if (!auth.ready) return <div className="grid h-screen w-screen place-items-center text-xs text-slate-500">正在加载助手门户...</div>;
  if (!auth.user) return (
    <div className="flex min-h-screen items-center justify-center bg-gradient-to-br from-slate-100 via-blue-50/40 to-indigo-50/50 p-4 dark:from-zinc-950 dark:via-zinc-950 dark:to-zinc-900">
      <div className={`${cx.card} w-full max-w-sm rounded-3xl p-7 shadow-xl`}>
        <div className="mb-6 text-center">
          <div className={`${cx.grad} mx-auto mb-3 h-12 w-12 rounded-2xl shadow-md`}><Sparkles className="h-6 w-6" /></div>
          <h1 className="text-lg font-bold">{brand}</h1><p className="mt-1 text-xs text-slate-500 dark:text-zinc-400">{meta?.subtitle || '开箱即用的个人与团队 AI 助手'}</p>
        </div>
        {login.err && <div className="mb-4 rounded-xl bg-red-50 px-3 py-2 text-xs text-red-600 dark:bg-red-950/60 dark:text-red-300">{login.err}</div>}
        <form onSubmit={handleLogin} className="space-y-3.5">
          <input value={login.username} onChange={(e) => setLogin((p) => ({ ...p, username: e.target.value }))} placeholder="门户用户标识，如 zhangsan" autoFocus className={`${cx.input} bg-slate-50/60 px-3.5 py-2.5 focus:bg-white`} />
          <input value={login.displayName} onChange={(e) => setLogin((p) => ({ ...p, displayName: e.target.value }))} placeholder="显示昵称，可选" className={`${cx.input} bg-slate-50/60 px-3.5 py-2.5 focus:bg-white`} />
          <button type="submit" disabled={login.loading || !login.username.trim()} className={`${cx.btn} w-full py-2.5 text-sm`}>{login.loading ? '进入中...' : '以独立终端用户进入'}</button>
        </form>
        <div className="mt-5 border-t border-slate-100 pt-4 dark:border-zinc-800">
          <div className="mb-2 text-center text-[11px] text-slate-400">快速体验独立用户隔离</div>
          <div className="grid grid-cols-3 gap-2">
            {([['zhangsan', '张三'], ['lisi', '李四'], ['wangwu', '王五']] as const).map(([u, n]) => (
              <button key={u} type="button" disabled={login.loading} onClick={() => void doPortalLogin(u, n)}
                className="rounded-xl border border-slate-200 bg-slate-50 px-2 py-1.5 text-xs font-medium text-slate-700 transition hover:border-blue-400 hover:bg-blue-50 hover:text-blue-700 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200">{n}</button>
            ))}
          </div>
          <p className="mt-3 text-center text-[11px] text-slate-400">门户账号与 Apex 平台账号完全解耦，后端统一通过 API Key 与 X-End-User-Id 隔离会话</p>
        </div>
      </div>
    </div>
  );

  return (
    <div className="flex h-screen w-screen overflow-hidden bg-slate-100/80 text-slate-900 dark:bg-zinc-950 dark:text-zinc-100">
      <aside className="flex h-full w-[256px] shrink-0 flex-col border-r border-slate-200/80 bg-white/80 px-3 py-4 backdrop-blur-sm dark:border-zinc-800 dark:bg-zinc-900/80">
        <div className="flex items-center justify-between px-1.5">
          <div className="flex items-center gap-2.5"><span className={`${cx.grad} h-8 w-8`}><Sparkles className="h-4 w-4" /></span>
            <div className="leading-tight"><div className="text-sm font-bold">{brand}</div><div className="text-[10.5px] text-slate-400">AI 智能体门户</div></div></div>
          <button type="button" onClick={() => setTheme((t) => (t === 'dark' ? 'light' : 'dark'))} className="grid h-7 w-7 place-items-center rounded-lg text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-zinc-800">
            {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </button>
        </div>
        {meta?.can_manage && <button type="button" onClick={() => setModal({ open: true, editing: null })} className={`${cx.btn} mt-4 w-full`}><Plus className="h-3.5 w-3.5" />创建我的助手</button>}
        <nav className="mt-4 space-y-1">
          {([['market', '智能体广场', Compass, 0, () => setNav((n) => ({ ...n, tab: 'market' }))],
             ['teams', '专家团队协作', Users, data.teams.length, () => setNav((n) => ({ ...n, tab: 'teams' }))],
             ['observability', '使用观测与记录', Activity, 0, () => openObs('')]] as const).map(([id, label, Icon, badge, onClick]) => (
            <button key={id} type="button" onClick={onClick}
              className={`flex w-full items-center justify-between rounded-xl px-3 py-2 text-xs font-medium transition ${nav.tab === id ? 'bg-blue-50 text-blue-700 dark:bg-blue-500/15 dark:text-blue-300' : 'text-slate-600 hover:bg-slate-100 dark:text-zinc-400 dark:hover:bg-zinc-800/80'}`}>
              <span className="flex items-center gap-2.5"><Icon className="h-4 w-4" />{label}</span>
              {badge > 0 && <span className="rounded-md bg-slate-100 px-1.5 py-0.5 text-[10px] dark:bg-zinc-800">{badge}</span>}
            </button>
          ))}
        </nav>
        <div className="mt-5 px-2 text-[10.5px] font-semibold tracking-wider text-slate-400 uppercase">全部助手 · {data.assistants.length}</div>
        <div className="mt-1.5 min-h-0 flex-1 space-y-0.5 overflow-y-auto">
          {data.assistants.map((a) => (
            <button key={a.id} type="button" onClick={() => openChat(a.id)}
              className={`flex w-full items-center justify-between rounded-xl px-3 py-2 text-left text-xs transition ${nav.tab === 'chat' && nav.activeID === a.id ? 'bg-slate-900 font-semibold text-white dark:bg-white dark:text-zinc-900' : 'text-slate-700 hover:bg-slate-100 dark:text-zinc-300 dark:hover:bg-zinc-800/80'}`}>
              <span className="flex min-w-0 items-center gap-2"><MessageSquare className="h-3.5 w-3.5 shrink-0 opacity-70" /><span className="truncate">{a.name}</span></span>
              <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${a.online ? 'bg-emerald-400' : 'bg-slate-300'}`} />
            </button>
          ))}
          {!data.assistants.length && <div className="px-3 py-4 text-xs text-slate-400">当前空间暂无可用助手</div>}
        </div>
        <div className="mt-3 flex items-center justify-between border-t border-slate-200/75 pt-3 dark:border-zinc-800">
          <div className="flex min-w-0 items-center gap-2">
            <span className="grid h-7 w-7 shrink-0 place-items-center rounded-full bg-gradient-to-br from-blue-500 to-indigo-600 text-[11px] font-bold text-white uppercase">{(auth.user.display_name || auth.user.username).slice(0, 1)}</span>
            <div className="min-w-0 leading-tight"><div className="truncate text-xs font-semibold">{auth.user.display_name || auth.user.username}</div><div className="truncate text-[10.5px] text-slate-400">X-End-User-Id: {auth.user.id}</div></div>
          </div>
          <button type="button" onClick={handleLogout} title="切换门户用户" className="rounded-lg p-1.5 text-slate-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15"><LogOut className="h-3.5 w-3.5" /></button>
        </div>
      </aside>
      <main className="min-w-0 flex-1 overflow-hidden">
        {nav.tab === 'chat' && activeAssistant ? <ChatView assistant={activeAssistant} initialSessionID={nav.sid} onEdit={(a) => setModal({ open: true, editing: a })} onDelete={handleDelete} onOpenObservability={openObs} />
          : nav.tab === 'teams' ? <TeamView teams={data.teams} />
          : nav.tab === 'observability' ? <ObservabilityView assistants={data.assistants} initialAssistantID={nav.obsID} onOpenChat={openChat} />
          : (
          <div className="h-full overflow-y-auto px-6 py-8 sm:px-10">
            <div className="mx-auto max-w-5xl space-y-6">
              <div className="flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
                <div><h1 className="text-2xl font-bold tracking-tight">发现你的 AI 智能体助手</h1><p className="mt-1 text-sm text-slate-500 dark:text-zinc-400">{meta?.subtitle || '无需理解底层技术，选择场景助手即可直接问答、查知识库、生成文档报告'}</p></div>
                <div className="relative w-full sm:w-64"><Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-slate-400" />
                  <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索助手名称或用途..." className="w-full rounded-xl border border-slate-200 bg-white py-2 pr-3 pl-9 text-xs outline-none focus:border-blue-500 dark:border-zinc-800 dark:bg-zinc-900" /></div>
              </div>
              {!filtered.length ? (
                <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center dark:border-zinc-700 dark:bg-zinc-900">
                  <Sparkles className="mx-auto mb-3 h-8 w-8 text-blue-500" /><div className="text-sm font-semibold">还没有找到可用助手</div>
                  <p className="mt-1 text-xs text-slate-500">请先在 Apex 控制台为当前空间创建 Agent 实例</p>
                </div>
              ) : (
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
                  {filtered.map((a) => (
                    <div key={a.id} onClick={() => openChat(a.id)} className={`${cx.card} group flex cursor-pointer flex-col justify-between p-5 shadow-2xs transition hover:-translate-y-0.5 hover:border-blue-300 hover:shadow-md dark:hover:border-blue-500/40`}>
                      <div>
                        <div className="flex items-start justify-between gap-2">
                          <div className={`${cx.grad} h-10 w-10`}><Sparkles className="h-5 w-5" /></div>
                          <span className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${a.online ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300' : 'bg-slate-100 text-slate-500 dark:bg-zinc-800 dark:text-zinc-400'}`}>{a.online ? '在线' : '随时可用'}</span>
                        </div>
                        <h3 className="mt-3.5 text-sm font-semibold group-hover:text-blue-600 dark:group-hover:text-blue-400">{a.name}</h3>
                        <p className="mt-1 line-clamp-2 text-xs leading-relaxed text-slate-500 dark:text-zinc-400">{a.description || a.welcome_message || '全能对话与任务辅助助手'}</p>
                      </div>
                      <div className="mt-4 flex items-center justify-between border-t border-slate-100 pt-3 text-[11px] text-slate-400 dark:border-zinc-800">
                        <div className="flex items-center gap-2">{a.model_name && <span>{a.model_name}</span>}{(a.mcp_count || 0) > 0 && <span>· {a.mcp_count} 项知识库/扩展</span>}{(a.skill_count || 0) > 0 && <span>· {a.skill_count} 项规范</span>}</div>
                        <span className="font-medium text-blue-600 dark:text-blue-400">开始对话 →</span>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}
      </main>
      <AssistantModal open={modal.open} editing={modal.editing} capabilities={data.caps} onClose={() => setModal({ open: false, editing: null })}
        onSave={(p) => portalAPI.saveAssistant(p)} onSaved={(s) => { loadData().then(() => openChat(s.id)); }} />
    </div>
  );
}
