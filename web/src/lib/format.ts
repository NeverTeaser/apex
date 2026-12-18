import type { AXTask } from '../types/api';
import { getLang, type Lang } from './i18n';

export const formatBytes = (n?: number): string =>
  n == null ? '-' : n < 1024 ? `${n} B` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(2)} MB`;

export function formatTime(s?: string, lang: Lang = getLang()): string {
  if (!s) return '-';
  try {
    return new Date(s).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN', {
      month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false,
    });
  } catch { return s; }
}

export const formatDuration = (ms?: number): string =>
  !ms || ms <= 0 ? '-' : ms < 1000 ? `${Math.round(ms)}ms` : ms < 60_000 ? `${(ms / 1000).toFixed(2)}s` : `${Math.floor(ms / 60_000)}m ${((ms % 60_000) / 1000).toFixed(1)}s`;

export const formatCost = (cost?: number, currency?: string): string => {
  const sym = currency === 'USD' ? '$' : '¥';
  return !cost || cost <= 0 ? `${sym}0.0000` : `${sym}${cost.toFixed(cost < 0.0001 ? 6 : 4)}`;
};

export const formatTokens = (n?: number): string =>
  !n || n <= 0 ? '0' : n >= 1_000_000 ? `${(n / 1_000_000).toFixed(2)}M` : n >= 10_000 ? `${(n / 1_000).toFixed(1)}k` : n.toLocaleString();

export const getTaskEnv = (task: AXTask | undefined, key: string): string => task?.spec?.env?.find((e) => e.name === key)?.value ?? '-';
export const getTaskRunner = (task: AXTask): string => task.metadata?.labels?.runner || task.bridge?.runner || 'custom';

const RUNNER_NAMES_ZH: Record<string, string> = { 'builtin-react': '默认运行时', 'smart-agent': '应用协作', omp: 'OMP', pi: 'Pi', acp: 'ACP', 'cli-json': 'CLI' };
const RUNNER_NAMES_EN: Record<string, string> = { 'builtin-react': 'Default Runtime', 'smart-agent': 'App Collab', omp: 'OMP', pi: 'Pi', acp: 'ACP', 'cli-json': 'CLI' };
export const runnerDisplayName = (r?: string, lang: Lang = getLang()): string => {
  const map = lang === 'en' ? RUNNER_NAMES_EN : RUNNER_NAMES_ZH;
  return (r && map[r]) || r || 'Agent';
};

export function getTaskStatusInfo(task: AXTask, lang: Lang = getLang()): { label: string; tone: 'ok' | 'warn' | 'muted'; pulse?: boolean } {
  const en = lang === 'en';
  if (task.execution_mode === 'harness') return { label: en ? 'Ready' : '就绪', tone: 'ok' };
  if (task.bridge?.online) return { label: en ? 'Online' : '在线', tone: 'ok' };
  const raw = String(task.status?.state ?? '').replace('TASK_STATE_', '');
  if (raw === 'SUSPENDED') return { label: en ? 'Suspended' : '休眠', tone: 'muted' };
  if (raw === 'WORKING') return { label: en ? 'Starting' : '启动中', tone: 'warn', pulse: true };
  return { label: raw || (en ? 'Ready' : '就绪'), tone: 'muted' };
}

export function getLazySandboxBadge(task: AXTask, lang: Lang = getLang()): { label: string; tone: 'blue' | 'slate' } | null {
  if (task.execution_mode !== 'harness') return null;
  const sb = String(task.sandbox_state ?? task.status?.sandbox_state ?? '').toLowerCase();
  if (sb === 'running') return { label: lang === 'en' ? 'Sandbox Active' : '沙箱活跃', tone: 'blue' };
  if (sb === 'suspended') return { label: lang === 'en' ? 'Sandbox Suspended' : '沙箱休眠', tone: 'slate' };
  return null;
}
