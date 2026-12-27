import { useState } from 'react';
import {
  AlertCircle, ArrowRight, BookOpen, Cpu, Eye, EyeOff, GitBranch,
  Languages, Loader2, Lock, Moon, ShieldCheck, Sun, User as UserIcon,
} from 'lucide-react';
import { BrandMark } from '../components/BrandMark';
import { hubAPI } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { User } from '../types/api';

interface LoginPageProps {
  brandName?: string;
  theme: 'light' | 'dark';
  onToggleTheme: () => void;
  onOpenDocs?: () => void;
  onLoggedIn: (user: User) => void;
}

export function LoginPage({ brandName = 'Apex', theme, onToggleTheme, onOpenDocs, onLoggedIn }: LoginPageProps) {
  const { lang, toggleLang, t } = useI18n();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [errorSeq, setErrorSeq] = useState(0);

  const triggerError = (msg: string) => {
    setError(msg);
    setErrorSeq((n) => n + 1);
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!username.trim() || !password) {
      triggerError(t('请输入用户名和密码', 'Please enter username and password'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      const res = await hubAPI.login(username.trim(), password);
      onLoggedIn(res.user);
    } catch (err) {
      triggerError((err as Error).message || t('登录失败，请检查账号或密码', 'Sign in failed, please check your credentials'));
    } finally {
      setSubmitting(false);
    }
  };

  const capabilities = [
    {
      icon: Cpu,
      tag: 'RUNTIME',
      title: t('隔离沙箱运行时', 'Isolated Sandbox Runtimes'),
      detail: t('内置 ReAct、OMP、Pi、ACP 与自定义 CLI-JSON 运行时，支持热快照秒级唤醒', 'Built-in ReAct, OMP, Pi, ACP, and CLI-JSON runtimes with warm snapshot wake'),
    },
    {
      icon: ShieldCheck,
      tag: 'EGRESS',
      title: t('出网网关与零密钥泄露', 'Policy Egress & Credential Isolation'),
      detail: t('统一域名白名单与凭证代注入，高危工具执行触发实时人工审批拦截', 'Domain allowlists, proxy credential injection, and real-time HITL tool approvals'),
    },
    {
      icon: GitBranch,
      tag: 'OBSERVE',
      title: t('三泳道轨迹与多智能体协同', '3-Lane Trajectories & Swarm Teams'),
      detail: t('逐帧追踪模型推理、工具调用与成本消耗，原生支持多 Agent 并行编排', 'Inspect reasoning, tool spans, and token cost per run alongside multi-agent swarms'),
    },
  ];

  return (
    <div className="flex min-h-screen w-screen overflow-hidden bg-white text-zinc-900 dark:bg-[#12151E] dark:text-zinc-100">
      {/* Left Architectural Obsidian Brand Panel */}
      <section
        className="relative hidden flex-1 flex-col justify-between overflow-hidden bg-[#090B10] p-12 text-zinc-100 lg:flex xl:p-16"
        style={{
          backgroundImage: 'radial-gradient(680px circle at 18% 16%, rgba(99, 102, 241, 0.16), transparent 62%), radial-gradient(520px circle at 86% 84%, rgba(79, 70, 229, 0.10), transparent 60%)',
        }}
      >
        <div className="relative z-10 flex items-center gap-2.5">
          <BrandMark className="h-[20px] w-auto shrink-0 text-white" />
          <span className="text-[15px] font-semibold tracking-[-0.02em] text-white">{brandName}</span>
        </div>

        <div className="relative z-10 my-auto max-w-xl space-y-8">
          <div className="space-y-3.5">
            <h2 className="text-[36px] leading-[1.12] font-semibold tracking-[-0.035em] text-white">
              {t('自主智能体的云端执行控制面', 'Cloud Execution Control Plane for Autonomous Agents')}
            </h2>
            <p className="max-w-lg text-[14.5px] leading-relaxed text-[#A5ACBC]">
              {t(
                '统一编排模型、隔离沙箱、连接器、记忆与多智能体团队，用工程级可观测性交付生产可用 AI Agent。',
                'Orchestrate models, isolated sandboxes, connectors, memories, and multi-agent teams with production-grade observability.',
              )}
            </p>
          </div>

          {/* Product-Native Architecture Panel */}
          <div className="overflow-hidden rounded-xl border border-white/[0.09] bg-[#11141E]/95">
            <div className="flex items-center justify-between border-b border-white/[0.07] px-4 py-2.5 font-mono text-[11.5px] text-[#9EA6B8]">
              <span className="flex items-center gap-2">
                <span className="h-2 w-2 rounded-full bg-emerald-400" />
                <span>control-plane.pipeline</span>
              </span>
              <span className="text-indigo-300">v1.0 · Ready</span>
            </div>
            <div className="divide-y divide-white/[0.06]">
              {capabilities.map((cap) => {
                const Icon = cap.icon;
                return (
                  <div key={cap.tag} className="flex items-start gap-3.5 px-4 py-3.5">
                    <div className="mt-0.5 grid h-8 w-8 shrink-0 place-items-center rounded-lg border border-indigo-400/20 bg-indigo-500/12 text-indigo-300">
                      <Icon className="h-4 w-4" />
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="text-[13.5px] font-medium text-zinc-100">{cap.title}</span>
                        <span className="rounded-sm border border-white/[0.08] bg-white/[0.04] px-1.5 py-0.2 font-mono text-[10.5px] text-[#A5ACBC]">
                          {cap.tag}
                        </span>
                      </div>
                      <p className="mt-0.5 text-[12.5px] leading-relaxed text-[#9EA6B8]">{cap.detail}</p>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        </div>

        <div className="relative z-10 flex items-center justify-between font-mono text-[11.5px] text-[#939BAC]">
          <span>Action JSON-RPC v1 · A2A v1.0 · OpenAI API</span>
          <span>Agent Control Plane</span>
        </div>
      </section>

      {/* Right Sign-In Column */}
      <section className="relative flex min-h-screen w-full shrink-0 flex-col justify-between border-l border-zinc-200/80 bg-white px-6 py-6 sm:px-10 lg:w-[460px] xl:w-[500px] dark:border-white/[0.08] dark:bg-[#12151E]">
        <div className="flex items-center justify-between lg:justify-end">
          <div className="flex items-center gap-2.5 lg:hidden">
            <BrandMark className="h-[18px] w-auto shrink-0 text-zinc-950 dark:text-zinc-50" />
            <span className="text-[15px] font-semibold tracking-[-0.02em] text-zinc-950 dark:text-zinc-50">{brandName}</span>
          </div>
          <div className="flex items-center gap-1">
            {onOpenDocs && (
              <button
                type="button"
                onClick={onOpenDocs}
                className="inline-flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-xs font-medium text-zinc-600 transition-colors hover:bg-zinc-100 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-300 dark:hover:bg-white/[0.06] dark:hover:text-zinc-50"
              >
                <BookOpen className="h-3.5 w-3.5" />
                <span>{t('开发者文档', 'Docs')}</span>
              </button>
            )}
            <button
              type="button"
              onClick={toggleLang}
              title={t('Switch to English', '切换为中文')}
              aria-label={t('Switch to English', '切换为中文')}
              className="inline-flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-xs font-medium text-zinc-600 transition-colors hover:bg-zinc-100 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-300 dark:hover:bg-white/[0.06] dark:hover:text-zinc-50"
            >
              <Languages className="h-3.5 w-3.5" />
              <span>{lang === 'en' ? '中文' : 'EN'}</span>
            </button>
            <button
              type="button"
              onClick={onToggleTheme}
              title={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
              aria-label={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
              className="grid h-8 w-8 shrink-0 place-items-center rounded-md text-zinc-600 transition-colors hover:bg-zinc-100 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-300 dark:hover:bg-white/[0.06] dark:hover:text-zinc-50"
            >
              {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
            </button>
          </div>
        </div>

        <div className="mx-auto my-auto w-full max-w-[348px] py-10">
          <div className="mb-8">
            <h1 className="text-[24px] leading-tight font-semibold tracking-[-0.025em] text-zinc-950 dark:text-zinc-50">
              {t('登录控制台', 'Sign in to console')}
            </h1>
            <p className="mt-2 text-[13.5px] text-zinc-500 dark:text-zinc-400">
              {t('输入工作区账号密码以继续访问', 'Enter your workspace credentials to continue')}
            </p>
          </div>

          <form onSubmit={handleSubmit} className="space-y-4">
            <div>
              <label htmlFor="login-username" className="mb-1.5 block text-[12.5px] font-medium text-zinc-700 dark:text-zinc-300">
                {t('用户名', 'Username')}
              </label>
              <div className="relative">
                <UserIcon className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-zinc-500 dark:text-zinc-400" />
                <input
                  id="login-username"
                  autoFocus
                  autoComplete="username"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder={t('请输入用户名', 'Enter your username')}
                  className="h-10 w-full rounded-md border border-zinc-200/95 bg-white pr-3 pl-9.5 text-[13.5px] text-zinc-950 outline-none transition-colors placeholder:text-zinc-500 hover:border-zinc-300 focus:border-indigo-500/75 focus:ring-2 focus:ring-indigo-500/20 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-100 dark:placeholder:text-zinc-400 dark:focus:border-indigo-400/75 dark:focus:ring-indigo-400/20"
                />
              </div>
            </div>

            <div>
              <label htmlFor="login-password" className="mb-1.5 block text-[12.5px] font-medium text-zinc-700 dark:text-zinc-300">
                {t('密码', 'Password')}
              </label>
              <div className="relative">
                <Lock className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-zinc-500 dark:text-zinc-400" />
                <input
                  id="login-password"
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="current-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={t('请输入密码', 'Enter your password')}
                  className="h-10 w-full rounded-md border border-zinc-200/95 bg-white pr-10 pl-9.5 text-[13.5px] text-zinc-950 outline-none transition-colors placeholder:text-zinc-500 hover:border-zinc-300 focus:border-indigo-500/75 focus:ring-2 focus:ring-indigo-500/20 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-100 dark:placeholder:text-zinc-400 dark:focus:border-indigo-400/75 dark:focus:ring-indigo-400/20"
                />
                <button
                  type="button"
                  onClick={() => setShowPassword((v) => !v)}
                  aria-label={showPassword ? t('隐藏密码', 'Hide password') : t('显示密码', 'Show password')}
                  className="absolute top-1/2 right-2 grid h-7 w-7 -translate-y-1/2 place-items-center rounded-md text-zinc-500 transition-colors hover:bg-zinc-100 hover:text-zinc-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/35 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                >
                  {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                </button>
              </div>
            </div>

            {error && (
              <div
                key={errorSeq}
                role="alert"
                className="login-shake flex items-start gap-2 rounded-lg border border-red-200 bg-red-50/85 px-3 py-2.5 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-300"
              >
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span className="leading-relaxed">{error}</span>
              </div>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="group mt-2 inline-flex h-10 w-full items-center justify-center gap-2 rounded-md bg-[#111318] px-4 text-[13.5px] font-medium text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.12)] transition-all duration-150 hover:bg-[#252836] active:scale-[0.99] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 focus-visible:ring-offset-1 disabled:cursor-not-allowed disabled:opacity-60 dark:bg-[#F3F4F8] dark:text-[#090B10] dark:shadow-none dark:hover:bg-white dark:focus-visible:ring-indigo-400/40 dark:focus-visible:ring-offset-[#12151E]"
            >
              {submitting ? (
                <>
                  <Loader2 className="h-4 w-4 animate-spin" />
                  <span>{t('登录中...', 'Signing in...')}</span>
                </>
              ) : (
                <>
                  <span>{t('登录', 'Sign In')}</span>
                  <ArrowRight className="h-4 w-4 transition-transform duration-150 group-hover:translate-x-0.5" />
                </>
              )}
            </button>
          </form>
        </div>

        <div className="flex items-center justify-between text-xs text-zinc-500 dark:text-zinc-400">
          <span>{t('受租户隔离与 RBAC 保护', 'Protected by tenant isolation & RBAC')}</span>
          <span className="font-mono">HTTPS / Bearer</span>
        </div>
      </section>
    </div>
  );
}
