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

const RUNNER_NAMES_ZH: Record<string, string> = { 'builtin-react': '默认运行时', 'smart-agent': 'Agent 编排', omp: 'OMP', pi: 'Pi', acp: 'ACP', 'cli-json': 'CLI' };
const RUNNER_NAMES_EN: Record<string, string> = { 'builtin-react': 'Default Runtime', 'smart-agent': 'Orchestrated', omp: 'OMP', pi: 'Pi', acp: 'ACP', 'cli-json': 'CLI' };
export const runnerDisplayName = (r?: string, lang: Lang = getLang()): string => {
  const map = lang === 'en' ? RUNNER_NAMES_EN : RUNNER_NAMES_ZH;
  return (r && map[r]) || r || 'Agent';
};

const TOOL_NAMES: Record<string, readonly [string, string]> = {
  run_shell: ['终端执行', 'Shell'],
  bash: ['终端执行', 'Shell'],
  shell: ['终端执行', 'Shell'],
  shell_job: ['后台任务', 'Background Job'],
  read_file: ['文件读取', 'Read File'],
  read: ['文件读取', 'Read File'],
  write_file: ['文件写入', 'Write File'],
  write: ['文件写入', 'Write File'],
  edit_file: ['文件编辑', 'Edit File'],
  edit: ['文件编辑', 'Edit File'],
  find_files: ['文件查找', 'Find Files'],
  list_files: ['目录浏览', 'List Files'],
  glob: ['文件查找', 'Find Files'],
  find: ['文件查找', 'Find Files'],
  ls: ['目录浏览', 'List Files'],
  grep_search: ['内容搜索', 'Search Content'],
  grep: ['内容搜索', 'Search Content'],
  publish_artifact: ['产物发布', 'Publish Artifact'],
  read_skill: ['读取技能', 'Read Skill'],
  read_memory: ['读取记忆', 'Read Memory'],
  web_search: ['联网搜索', 'Web Search'],
  web_fetch: ['网页读取', 'Web Fetch'],
  todo: ['任务清单', 'Todo'],
  hub_call_agent: ['调用子智能体', 'Call Sub-Agent'],
  hub_check_run: ['查询子任务', 'Check Sub-Run'],
  hub_list_agents: ['发现协作智能体', 'List Agents'],
  hub_board_post: ['同步协作板', 'Post Board'],
  hub_board_read: ['读取协作板', 'Read Board'],
  hub_fetch_artifact: ['拉取协作产物', 'Fetch Artifact'],
  swarm_post: ['发送蜂群消息', 'Swarm Post'],
  swarm_read: ['读取蜂群消息', 'Swarm Read'],
  swarm_status: ['查询蜂群状态', 'Swarm Status'],
  swarm_spawn: ['创建蜂群成员', 'Swarm Spawn'],
  swarm_kill: ['终止蜂群成员', 'Swarm Kill'],
  platform_list_agents: ['查询智能体列表', 'List Agents'],
  platform_get_agent_config: ['查看智能体配置', 'Get Agent Config'],
  platform_list_runs: ['查询运行记录', 'List Runs'],
  platform_get_run_trace: ['查看运行轨迹', 'Get Run Trace'],
  platform_get_session_messages: ['查看会话消息', 'Get Session Messages'],
  platform_list_resources: ['查询平台资源', 'List Resources'],
  platform_get_lifecycle: ['查看生命周期', 'Get Lifecycle'],
};

export function toolDisplayName(name?: string, lang: Lang = getLang()): string {
  const raw = String(name ?? '').trim();
  if (!raw) return lang === 'en' ? 'Tool' : '工具';
  const pair = TOOL_NAMES[raw.toLowerCase()];
  if (pair) return lang === 'en' ? pair[1] : pair[0];
  return raw;
}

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
  if (sb === 'running') return { label: lang === 'en' ? 'Env Active' : '环境活跃', tone: 'blue' };
  if (sb === 'suspended') return { label: lang === 'en' ? 'Env Suspended' : '环境休眠', tone: 'slate' };
  return null;
}
