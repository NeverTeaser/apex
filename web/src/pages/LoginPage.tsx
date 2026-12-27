import { useCallback, useEffect, useRef, useState, type CSSProperties } from 'react';
import {
  AlertCircle,
  ArrowRight,
  BookOpen,
  Eye,
  EyeOff,
  Languages,
  Loader2,
  Lock,
  Moon,
  Sun,
  User as UserIcon,
} from 'lucide-react';
import logoImg from '../assets/logo.svg';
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

// All dot positions align strictly to the 32px SVG dot matrix: pos = index * 32 + 16
const GRID_STEP = 32;
const GRID_OFFSET = 16;
const TWINKLE_COUNT = 10;
const DOT_TONES = [
  'bg-zinc-300/70',
  'bg-zinc-400/60',
  'bg-white/60',
];

interface TwinkleDot {
  key: number;
  col: number;
  row: number;
  dur: string;
  delay: string;
  tone: string;
}

function makeRandomDot(cols: number, rows: number, key: number, initialDelay: boolean): TwinkleDot {
  const maxC = Math.max(4, cols);
  const maxR = Math.max(4, rows);
  return {
    key,
    col: Math.floor(Math.random() * maxC),
    row: Math.floor(Math.random() * maxR),
    dur: `${(2.8 + Math.random() * 3.2).toFixed(2)}s`,
    delay: initialDelay ? `${(Math.random() * 3.6).toFixed(2)}s` : `${(0.15 + Math.random() * 1.1).toFixed(2)}s`,
    tone: DOT_TONES[Math.floor(Math.random() * DOT_TONES.length)],
  };
}

export function LoginPage({ brandName = 'Apex', theme, onToggleTheme, onOpenDocs, onLoggedIn }: LoginPageProps) {
  const { lang, toggleLang, t } = useI18n();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [errorSeq, setErrorSeq] = useState(0);

  const panelRef = useRef<HTMLElement | null>(null);
  const gridBoundsRef = useRef({ cols: 26, rows: 28 });
  const nextKeyRef = useRef(TWINKLE_COUNT);
  const [dots, setDots] = useState<TwinkleDot[]>(() =>
    Array.from({ length: TWINKLE_COUNT }, (_, i) => makeRandomDot(26, 28, i, true)),
  );

  useEffect(() => {
    const syncBounds = () => {
      const el = panelRef.current;
      if (!el) return;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      const cols = Math.max(4, Math.floor((rect.width - GRID_OFFSET) / GRID_STEP));
      const rows = Math.max(4, Math.floor((rect.height - GRID_OFFSET) / GRID_STEP));
      gridBoundsRef.current = { cols, rows };
      setDots((prev) =>
        prev.map((d) =>
          d.col < cols && d.row < rows ? d : makeRandomDot(cols, rows, nextKeyRef.current++, true),
        ),
      );
    };
    syncBounds();
    window.addEventListener('resize', syncBounds);
    return () => window.removeEventListener('resize', syncBounds);
  }, []);

  const respawnDot = useCallback((idx: number) => {
    const { cols, rows } = gridBoundsRef.current;
    setDots((prev) => {
      const next = prev.slice();
      next[idx] = makeRandomDot(cols, rows, nextKeyRef.current++, false);
      return next;
    });
  }, []);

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
    <div className="flex min-h-screen w-screen overflow-hidden bg-white text-zinc-950 dark:bg-[#09090b] dark:text-zinc-100">
      {/* Left Deep Obsidian Canvas with Architectural Hairline Matrix */}
      <section
        ref={panelRef}
        className="relative hidden flex-1 flex-col justify-between overflow-hidden bg-[#09090b] p-12 text-white lg:flex xl:p-16"
      >
        <svg aria-hidden="true" className="pointer-events-none absolute inset-0 h-full w-full">
          <defs>
            <pattern id="login-dot-matrix" width={GRID_STEP} height={GRID_STEP} patternUnits="userSpaceOnUse">
              <circle cx="16" cy="16" r="1" fill="rgba(255,255,255,0.1)" />
            </pattern>
          </defs>
          <rect width="100%" height="100%" fill="url(#login-dot-matrix)" />
        </svg>

        <div aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-hidden">
          {dots.map((d, idx) => (
            <span
              key={d.key}
              onAnimationEnd={() => respawnDot(idx)}
              className={`login-dot-twinkle absolute h-[2.5px] w-[2.5px] rounded-full ${d.tone}`}
              style={{
                left: `${d.col * GRID_STEP + GRID_OFFSET}px`,
                top: `${d.row * GRID_STEP + GRID_OFFSET}px`,
                '--dur': d.dur,
                '--delay': d.delay,
              } as CSSProperties}
            />
          ))}
        </div>

        <div className="relative z-10 flex items-center gap-2.5 text-xs font-medium text-zinc-400">
          <span className="h-1.5 w-1.5 rounded-full bg-zinc-400" />
          <span className="font-mono tracking-tight">{brandName}</span>
        </div>

        <div className="relative z-10 my-auto max-w-md">
          <div className="login-fade-up inline-flex h-12 w-12 items-center justify-center rounded-lg border border-zinc-800 bg-zinc-900/90 p-2.5" style={{ animationDelay: '40ms' }}>
            <img
              src={logoImg}
              alt={brandName}
              className="h-full w-full object-contain brightness-0 invert opacity-95"
            />
          </div>
          <h2
            className="login-fade-up mt-6 text-3xl font-semibold tracking-[-0.03em] text-zinc-50"
            style={{ animationDelay: '100ms' }}
          >
            {brandName}
          </h2>
          <p
            className="login-fade-up mt-2.5 text-sm leading-relaxed text-zinc-400"
            style={{ animationDelay: '150ms' }}
          >
            {t('智能体执行与托管平台', 'Agent Execution Platform')}
          </p>
        </div>

        <div className="relative z-10 flex items-center justify-between font-mono text-[11px] text-zinc-500">
          <span>{brandName}</span>
          <span>Agent Control Plane</span>
        </div>
      </section>

      {/* Right Standalone Clean Column */}
      <section className="relative flex min-h-screen w-full shrink-0 flex-col justify-between border-l border-zinc-200 bg-white px-6 py-6 sm:px-10 lg:w-[440px] xl:w-[480px] dark:border-zinc-800 dark:bg-[#09090b]">
        <div className="flex items-center justify-between lg:justify-end">
          <div className="flex items-center gap-2 lg:hidden">
            <span className="grid h-7 w-7 place-items-center rounded-md bg-zinc-950 p-1.5 dark:bg-zinc-100">
              <img src={logoImg} alt={brandName} className="h-full w-full object-contain brightness-0 invert dark:invert-0" />
            </span>
            <span className="text-sm font-semibold tracking-tight">{brandName}</span>
          </div>
          <div className="flex items-center gap-1.5">
            {onOpenDocs && (
              <button
                type="button"
                onClick={onOpenDocs}
                className="inline-flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border border-zinc-200 bg-white px-2.5 text-xs font-medium text-zinc-600 transition-colors hover:border-zinc-300 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-zinc-700 dark:hover:text-zinc-100"
              >
                <BookOpen className="h-3.5 w-3.5" />
                <span>{t('文档', 'Docs')}</span>
              </button>
            )}
            <button
              type="button"
              onClick={toggleLang}
              title={t('Switch to English', '切换为中文')}
              aria-label={t('Switch to English', '切换为中文')}
              className="inline-flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border border-zinc-200 bg-white px-2.5 text-xs font-medium text-zinc-600 transition-colors hover:border-zinc-300 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-zinc-700 dark:hover:text-zinc-100"
            >
              <Languages className="h-3.5 w-3.5" />
              <span>{lang === 'en' ? '中文' : 'EN'}</span>
            </button>
            <button
              type="button"
              onClick={onToggleTheme}
              title={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
              aria-label={theme === 'dark' ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
              className="grid h-8 w-8 shrink-0 place-items-center rounded-md border border-zinc-200 bg-white text-zinc-600 transition-colors hover:border-zinc-300 hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-zinc-700 dark:hover:text-zinc-100"
            >
              {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
            </button>
          </div>
        </div>

        <div className="login-fade-up mx-auto my-auto w-full max-w-[320px] py-10" style={{ animationDelay: '60ms' }}>
          <div className="mb-7">
            <h1 className="text-xl font-semibold tracking-[-0.02em] text-zinc-950 dark:text-zinc-50">
              {t('登录控制台', 'Sign In')}
            </h1>
            <p className="mt-1.5 text-xs text-zinc-500 dark:text-zinc-400">
              {t('请输入账号密码继续使用', 'Enter your credentials to continue')}
            </p>
          </div>

          <form onSubmit={handleSubmit} className="space-y-4">
            <div>
              <label htmlFor="login-username" className="mb-1.5 block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                {t('用户名', 'Username')}
              </label>
              <div className="relative">
                <UserIcon className="pointer-events-none absolute top-1/2 left-3 h-3.5 w-3.5 -translate-y-1/2 text-zinc-400 dark:text-zinc-500" />
                <input
                  id="login-username"
                  autoFocus
                  autoComplete="username"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder={t('请输入用户名', 'Enter your username')}
                  className="w-full rounded-md border border-zinc-200 bg-white py-2 pr-3 pl-9 text-xs text-zinc-950 outline-none transition-colors placeholder:text-zinc-400 hover:border-zinc-300 focus:border-zinc-900 focus:ring-2 focus:ring-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-900/80 dark:text-zinc-100 dark:placeholder:text-zinc-500 dark:focus:border-zinc-400 dark:focus:ring-zinc-100/10"
                />
              </div>
            </div>

            <div>
              <label htmlFor="login-password" className="mb-1.5 block text-xs font-medium text-zinc-700 dark:text-zinc-300">
                {t('密码', 'Password')}
              </label>
              <div className="relative">
                <Lock className="pointer-events-none absolute top-1/2 left-3 h-3.5 w-3.5 -translate-y-1/2 text-zinc-400 dark:text-zinc-500" />
                <input
                  id="login-password"
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="current-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={t('请输入密码', 'Enter your password')}
                  className="w-full rounded-md border border-zinc-200 bg-white py-2 pr-9 pl-9 text-xs text-zinc-950 outline-none transition-colors placeholder:text-zinc-400 hover:border-zinc-300 focus:border-zinc-900 focus:ring-2 focus:ring-zinc-900/10 dark:border-zinc-800 dark:bg-zinc-900/80 dark:text-zinc-100 dark:placeholder:text-zinc-500 dark:focus:border-zinc-400 dark:focus:ring-zinc-100/10"
                />
                <button
                  type="button"
                  onClick={() => setShowPassword((v) => !v)}
                  aria-label={showPassword ? t('隐藏密码', 'Hide password') : t('显示密码', 'Show password')}
                  className="absolute top-1/2 right-2 grid h-6 w-6 -translate-y-1/2 place-items-center rounded text-zinc-400 transition-colors hover:bg-zinc-100 hover:text-zinc-800 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:text-zinc-500 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
                >
                  {showPassword ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                </button>
              </div>
            </div>

            {error && (
              <div
                key={errorSeq}
                role="alert"
                className="login-shake flex items-start gap-2 rounded-md border border-red-200 bg-red-50/70 px-3 py-2 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-950/40 dark:text-red-300"
              >
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span className="leading-relaxed">{error}</span>
              </div>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="group mt-2 inline-flex w-full items-center justify-center gap-2 rounded-md bg-zinc-950 px-4 py-2 text-xs font-medium text-white transition-colors duration-150 hover:bg-zinc-800 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/30 focus-visible:ring-offset-1 disabled:cursor-not-allowed disabled:opacity-60 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white dark:focus-visible:ring-zinc-100/30 dark:focus-visible:ring-offset-zinc-950"
            >
              {submitting ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  <span>{t('登录中...', 'Signing in...')}</span>
                </>
              ) : (
                <>
                  <span>{t('登录', 'Sign In')}</span>
                  <ArrowRight className="h-3.5 w-3.5 transition-transform duration-150 group-hover:translate-x-0.5" />
                </>
              )}
            </button>
          </form>
        </div>

        <div className="text-center font-mono text-[11px] text-zinc-400 dark:text-zinc-500">
          {brandName}
        </div>
      </section>
    </div>
  );
}
