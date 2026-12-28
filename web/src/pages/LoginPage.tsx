import { useState } from 'react';
import {
  AlertCircle, ArrowRight, BookOpen, Eye, EyeOff,
  Languages, Loader2, Lock, Moon, Sun, User as UserIcon,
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

  return (
    <div className="flex min-h-screen w-screen overflow-hidden bg-white text-zinc-900 dark:bg-[#12151E] dark:text-zinc-100">
      {/* Left Architectural Obsidian Brand Panel */}
      <section
        className="relative hidden flex-1 flex-col justify-center overflow-hidden bg-[#090B10] px-14 py-12 text-zinc-100 lg:flex xl:px-20"
        style={{
          backgroundImage: 'radial-gradient(640px circle at 18% 46%, rgba(99, 102, 241, 0.14), transparent 62%)',
        }}
      >
        <BrandMark className="pointer-events-none absolute -right-24 -bottom-24 h-[400px] w-auto text-white/[0.03]" />

        <div className="relative z-10 max-w-md">
          <BrandMark className="h-9 w-auto text-white" />
          <h2 className="mt-7 text-[36px] leading-[1.12] font-semibold tracking-[-0.03em] text-white">
            {brandName}
          </h2>
          <p className="mt-3 text-[15px] leading-relaxed text-[#A5ACBC]">
            {t('智能体执行平台', 'Agent Execution Platform')}
          </p>
        </div>
      </section>

      {/* Right Sign-In Column */}
      <section className="relative flex min-h-screen w-full shrink-0 flex-col border-l border-zinc-200/80 bg-white px-6 py-6 sm:px-10 lg:w-[460px] xl:w-[500px] dark:border-white/[0.08] dark:bg-[#12151E]">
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

        <div className="mx-auto flex w-full max-w-[348px] flex-1 flex-col justify-center pb-10">
          <h1 className="mb-7 text-[24px] leading-tight font-semibold tracking-[-0.025em] text-zinc-950 dark:text-zinc-50">
            {t('登录控制台', 'Sign in')}
          </h1>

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
                  <span>{t('登录', 'Sign in')}</span>
                  <ArrowRight className="h-4 w-4 transition-transform duration-150 group-hover:translate-x-0.5" />
                </>
              )}
            </button>
          </form>
        </div>
      </section>
    </div>
  );
}
