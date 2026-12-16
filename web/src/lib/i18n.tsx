import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import type { AgentTemplate } from '../types/api';

export type Lang = 'zh' | 'en';

export const LANG_STORAGE_KEY = 'apex_lang';

let activeLang: Lang = 'zh';

export function detectInitialLang(): Lang {
  if (typeof window !== 'undefined') {
    const q = new URLSearchParams(window.location.search).get('lang')?.toLowerCase();
    if (q === 'en' || q === 'zh') return q;
    const saved = window.localStorage.getItem(LANG_STORAGE_KEY)?.toLowerCase();
    if (saved === 'en' || saved === 'zh') return saved;
    const nav = (window.navigator?.language || '').toLowerCase();
    if (nav && !nav.startsWith('zh')) return 'en';
  }
  return 'zh';
}

export function getLang(): Lang {
  return activeLang;
}

export function interpolate(template: string, vars?: Record<string, string | number>): string {
  if (!vars) return template;
  return template.replace(/\{(\w+)\}/g, (_, k: string) => (vars[k] !== undefined ? String(vars[k]) : `{${k}}`));
}

export type TranslateFn = (zh: string, en: string, vars?: Record<string, string | number>) => string;

interface I18nContextValue {
  lang: Lang;
  isEn: boolean;
  setLang: (next: Lang) => void;
  toggleLang: () => void;
  t: TranslateFn;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export function I18nProvider({ children, initialLang }: { children: ReactNode; initialLang?: Lang }) {
  const [lang, setLangState] = useState<Lang>(() => {
    const init = initialLang ?? detectInitialLang();
    activeLang = init;
    return init;
  });

  useEffect(() => {
    activeLang = lang;
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(LANG_STORAGE_KEY, lang);
    }
    if (typeof document !== 'undefined') {
      document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
    }
  }, [lang]);

  const setLang = useCallback((next: Lang) => {
    activeLang = next;
    setLangState(next);
  }, []);

  const toggleLang = useCallback(() => {
    setLangState((prev) => {
      const next: Lang = prev === 'en' ? 'zh' : 'en';
      activeLang = next;
      return next;
    });
  }, []);

  const t = useCallback<TranslateFn>((zh, en, vars) => interpolate(lang === 'en' ? en : zh, vars), [lang]);

  const value = useMemo<I18nContextValue>(
    () => ({ lang, isEn: lang === 'en', setLang, toggleLang, t }),
    [lang, setLang, toggleLang, t],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  if (!ctx) {
    return {
      lang: activeLang,
      isEn: activeLang === 'en',
      setLang: (next) => { activeLang = next; },
      toggleLang: () => { activeLang = activeLang === 'en' ? 'zh' : 'en'; },
      t: (zh, en, vars) => interpolate(activeLang === 'en' ? en : zh, vars),
    };
  }
  return ctx;
}

const EN_BUILTIN_TEMPLATES: Record<string, Partial<Pick<AgentTemplate, 'name' | 'badge' | 'description' | 'session'>>> = {
  'builtin-react': {
    name: 'Default Runtime',
    badge: 'Default',
    description: 'Built-in pure Go runtime with minimal memory footprint, supporting file tools, Skills, MCP, web search, and multi-agent collaboration.',
    session: 'Auto-persisted',
  },
  omp: {
    name: 'OMP',
    badge: 'Coding Agent',
    description: 'Preinstalled omp with MCP & Skills support (auto-enables warm ACP mode on v19+, seamlessly falls back to JSONL on older versions).',
    session: 'Auto-persisted',
  },
  pi: {
    name: 'Pi',
    badge: 'Coding Agent',
    description: 'Preinstalled pi-coding-agent + Node 22 with Skills support.',
    session: 'Auto-persisted',
  },
  acp: {
    name: 'ACP Agent',
    badge: 'Standard Protocol',
    description: 'Generic Agent Client Protocol (ACP v1) runtime hosting any ACP-compliant coding agent out of the box with warm sessions, suspend/resume, MCP proxy, Skills sync, and HITL approvals.',
    session: 'Auto-persisted',
  },
  'cli-json': {
    name: 'Custom CLI',
    badge: 'Custom',
    description: 'Host any custom CLI command or script emitting JSONL stdout events.',
    session: 'Auto-persisted',
  },
};

const EN_BADGE_MAP: Record<string, string> = {
  默认: 'Default',
  标准协议: 'Standard Protocol',
  自定义: 'Custom',
  自定义脚本: 'Custom Script',
  自定义镜像: 'Custom Image',
  '定制 OMP': 'Custom OMP',
  '定制 Pi': 'Custom Pi',
  '定制 ACP': 'Custom ACP',
};

const EN_SESSION_MAP: Record<string, string> = {
  自动持久化: 'Auto-persisted',
  '自动持久化（休眠可恢复）': 'Auto-persisted (resumable)',
  '自动持久化 (/workspace/.state/)': 'Auto-persisted (/workspace/.state/)',
};

export function localizeTemplate(tpl: AgentTemplate, lang: Lang = activeLang): AgentTemplate {
  if (lang !== 'en') return tpl;
  const builtin = EN_BUILTIN_TEMPLATES[tpl.id];
  if (builtin) return { ...tpl, ...builtin };
  return {
    ...tpl,
    badge: (tpl.badge && EN_BADGE_MAP[tpl.badge]) ?? tpl.badge,
    session: (tpl.session && EN_SESSION_MAP[tpl.session]) ?? tpl.session,
  };
}
