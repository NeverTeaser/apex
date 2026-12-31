import { isSystemWorkspace } from './api';
import { getTaskEnv, getTaskRunner } from './format';
import type {
  AXTask, MCPBinding, MCPServerItem, ModelConfig, SkillItem, TemplateSkill, ToolPermissionAction,
} from '../types/api';

export const RESOURCE_TIERS = [
  { id: 'lite', cpu: '500m', memory: '1Gi', hint: '0.5C / 1Gi' },
  { id: 'standard', cpu: '1', memory: '2Gi', hint: '1C / 2Gi' },
  { id: 'pro', cpu: '2', memory: '4Gi', hint: '2C / 4Gi' },
  { id: 'large', cpu: '4', memory: '8Gi', hint: '4C / 8Gi' },
] as const;

export const matchTier = (cpu: string, mem: string) =>
  RESOURCE_TIERS.find((t) => t.cpu === cpu.trim() && t.memory === mem.trim())?.id ?? 'custom';

export const ALL_TOOLS: string[] = ['read', 'write', 'edit', 'glob', 'grep', 'bash', 'publish_artifact'];
export type ToolPreset = 'full' | 'files' | 'readonly' | 'none' | 'custom';

export const TOOL_PRESET_DEFS: { id: ToolPreset; tools: string[] }[] = [
  { id: 'full', tools: ALL_TOOLS },
  { id: 'files', tools: ['read', 'write', 'edit', 'glob', 'grep', 'publish_artifact'] },
  { id: 'readonly', tools: ['read', 'glob', 'grep'] },
  { id: 'none', tools: [] },
  { id: 'custom', tools: [] },
];

const TOOL_ALIASES: Record<string, string> = {
  read: 'read', read_file: 'read', write: 'write', write_file: 'write', edit: 'edit', edit_file: 'edit',
  glob: 'glob', find: 'glob', ls: 'glob', find_files: 'glob', grep: 'grep', grep_search: 'grep',
  bash: 'bash', shell: 'bash', run_shell: 'bash', publish_artifact: 'publish_artifact',
};

export function matchToolPreset(selected: string[]): ToolPreset {
  const uniq = [...new Set(selected)].sort();
  if (!uniq.length) return 'none';
  for (const p of TOOL_PRESET_DEFS) {
    if (p.id === 'custom') continue;
    const s = [...p.tools].sort();
    if (s.length === uniq.length && s.every((v, i) => v === uniq[i])) return p.id;
  }
  return 'custom';
}

const envVal = (t: AXTask, k: string) => {
  const v = getTaskEnv(t, k);
  return v && v !== '-' ? v : '';
};

const parseJSON = <T,>(raw: string, fallback: T): T => {
  try { return raw ? (JSON.parse(raw) as T) : fallback; } catch { return fallback; }
};

export const PERMISSION_TOOL_CHOICES = [
  'run_shell', 'write_file', 'edit_file', 'publish_artifact', 'read_file', 'list_files', 'grep_search', 'mcp_*',
] as const;

export interface CustomPermRule {
  pattern: string;
  action: ToolPermissionAction;
}

export interface AgentForm {
  runner: string; name: string; cliCmd: string; modelConfigID: string; gateway: string;
  workspace: string; workspacePath: string; cpuLimit: string; memoryLimit: string; resourceTier: string;
  model: string; reasoningEffort: string; webSearch: boolean; systemPrompt: string;
  toolPreset: ToolPreset; enabledTools: string[];
  toolPermissions: Record<string, ToolPermissionAction>; customPermRules: CustomPermRule[];
  extraEnvText: string; showAdvancedEnv: boolean; selectedEnvProfileIDs: string[];
  selectedLibSkillIDs: string[]; selectedMemoryIDs: string[]; skillSearch: string; showInlineSkill: boolean;
  selectedMCPBindings: Record<string, string[]>; showCustomMCPJSON: boolean; mcpJSON: string;
  skillName: string; skillContent: string; extraSkills: TemplateSkill[];
  enableCollab: boolean; collabScope: 'all' | 'selected'; collabAllowedAgents: string[];
}

export const makeDefaultForm = (gw: string, model: string, cpuLimit: string, memoryLimit: string): AgentForm => ({
  runner: 'builtin-react', name: '', cliCmd: '', modelConfigID: '', gateway: gw, workspace: '', workspacePath: '/workspace',
  cpuLimit, memoryLimit, resourceTier: matchTier(cpuLimit, memoryLimit), model, reasoningEffort: '', webSearch: false, systemPrompt: '',
  toolPreset: 'full', enabledTools: ALL_TOOLS, toolPermissions: {}, customPermRules: [],
  extraEnvText: '', showAdvancedEnv: false, selectedEnvProfileIDs: [],
  selectedLibSkillIDs: [], selectedMemoryIDs: [], skillSearch: '', showInlineSkill: false, selectedMCPBindings: {}, showCustomMCPJSON: false,
  mcpJSON: '', skillName: '', skillContent: '', extraSkills: [], enableCollab: false, collabScope: 'all', collabAllowedAgents: [],
});

function normalizePermAction(v: string): ToolPermissionAction | null {
  const s = v.trim().toLowerCase();
  if (s === 'allow') return 'allow';
  if (s === 'ask' || s === 'approve' || s === 'approval') return 'ask';
  if (s === 'deny' || s === 'reject' || s === 'block') return 'deny';
  return null;
}

export function parsePermissionHydration(
  rawPerms: string,
  rawLegacyApproval: string,
): Pick<AgentForm, 'toolPermissions' | 'customPermRules'> {
  const merged: Record<string, ToolPermissionAction> = {};
  for (const item of rawLegacyApproval.split(',').map((s) => s.trim()).filter(Boolean)) {
    const key = item === 'bash' || item === 'execute' ? 'run_shell' : item;
    merged[key] = 'ask';
  }
  const parsed = parseJSON<Record<string, string>>(rawPerms, {});
  for (const [k, v] of Object.entries(parsed || {})) {
    const act = normalizePermAction(String(v ?? ''));
    const key = k.trim();
    if (key && act) merged[key] = act;
  }
  const known = new Set<string>(PERMISSION_TOOL_CHOICES);
  const toolPermissions: Record<string, ToolPermissionAction> = {};
  const customPermRules: CustomPermRule[] = [];
  for (const [k, act] of Object.entries(merged)) {
    if (known.has(k)) toolPermissions[k] = act;
    else customPermRules.push({ pattern: k, action: act });
  }
  return { toolPermissions, customPermRules };
}

export function buildEffectiveToolPermissions(
  f: Pick<AgentForm, 'toolPermissions' | 'customPermRules'>,
): Record<string, ToolPermissionAction> {
  const out: Record<string, ToolPermissionAction> = {};
  for (const [k, act] of Object.entries(f.toolPermissions)) {
    if (act === 'ask' || act === 'deny') out[k] = act;
  }
  for (const r of f.customPermRules) {
    const pat = r.pattern.trim();
    if (pat) out[pat] = r.action;
  }
  return out;
}

export function hydrateTaskBase(
  task: AXTask,
  models: ModelConfig[],
  d: { gw: string; model: string; cpu: string; mem: string },
): AgentForm {
  const tModel = envVal(task, 'AI_MODEL'), tURL = envVal(task, 'AI_BASE_URL');
  const tProto = envVal(task, 'AI_API_PROTOCOL'), tMCID = envVal(task, 'AI_MODEL_CONFIG_ID');
  const mc = (tMCID && models.find((m) => m.id === tMCID))
    || models.find((m) => m.model_id === tModel && m.base_url === tURL && (!tProto || m.api_protocol === tProto))
    || models.find((m) => m.model_id === tModel)
    || models.find((m) => m.is_default)
    || models[0];
  const rawWS = task.spec?.workspace?.name || '';
  const cpu = envVal(task, 'AX_CPU_LIMIT') || d.cpu;
  const mem = envVal(task, 'AX_MEMORY_LIMIT') || d.mem;
  const tp = envVal(task, 'AX_TOOL_PRESET'), tm = envVal(task, 'AX_TOOL_MODE'), et = envVal(task, 'AX_ENABLED_TOOLS');
  let toolPreset: ToolPreset = 'full', enabledTools = ALL_TOOLS;
  if (tp === 'none' || tm === 'none') { toolPreset = 'none'; enabledTools = []; }
  else if (tp === 'readonly' || tp === 'files') {
    toolPreset = tp;
    enabledTools = [...(TOOL_PRESET_DEFS.find((p) => p.id === tp)?.tools || [])];
  } else if (et) {
    enabledTools = [...new Set(et.split(',').map((s) => TOOL_ALIASES[s.trim().toLowerCase()] || '').filter(Boolean))];
    toolPreset = matchToolPreset(enabledTools);
  }
  const managed = new Set(envVal(task, 'AX_MANAGED_ENV_KEYS').split(',').map((s) => s.trim()).filter(Boolean));
  const customEnv = (task.spec?.env || [])
    .filter((e) => e.name && !/^(AX_|AI_|AGENT_)/.test(e.name) && e.name !== 'OPENAI_API_KEY' && e.name !== 'ANTHROPIC_API_KEY' && !managed.has(e.name))
    .map((e) => `${e.name}=${e.value}`);
  const allowedCollab = (envVal(task, 'AX_COLLAB_ALLOWED_AGENTS') || envVal(task, 'AX_ALLOWED_COLLAB_AGENTS'))
    .split(',').map((s) => s.trim()).filter((s) => s && s !== '*' && s !== task.metadata.name);

  return {
    ...makeDefaultForm(d.gw, d.model, cpu, mem),
    runner: getTaskRunner(task) || 'builtin-react',
    name: task.metadata.name,
    cliCmd: envVal(task, 'AGENT_CLI_CMD'),
    workspace: isSystemWorkspace(rawWS) ? '' : rawWS,
    workspacePath: task.spec?.workspace?.path || '/workspace',
    modelConfigID: mc?.id || '',
    model: mc?.model_id || tModel || d.model,
    reasoningEffort: envVal(task, 'AI_REASONING_EFFORT'),
    webSearch: envVal(task, 'AI_WEB_SEARCH') === 'true',
    gateway: task.spec?.gateway?.name || mc?.gateway_name || d.gw,
    systemPrompt: envVal(task, 'AGENT_SYSTEM_PROMPT'),
    toolPreset,
    enabledTools,
    ...parsePermissionHydration(envVal(task, 'AX_TOOL_PERMISSIONS'), envVal(task, 'AX_APPROVAL_TOOLS')),
    extraEnvText: customEnv.join('\n'),
    showAdvancedEnv: customEnv.length > 0,
    selectedEnvProfileIDs: envVal(task, 'AX_ENV_PROFILE_IDS').split(',').map((s) => s.trim()).filter(Boolean),
    selectedMemoryIDs: envVal(task, 'AX_MEMORY_IDS').split(',').map((s) => s.trim()).filter(Boolean),
    enableCollab: envVal(task, 'AX_ENABLE_COLLAB') === '1' || task.metadata.labels?.collab === 'enabled',
    collabAllowedAgents: allowedCollab,
    collabScope: allowedCollab.length > 0 ? 'selected' : 'all',
  };
}

export function hydrateTaskCaps(
  task: AXTask,
  skills: SkillItem[],
  mcps: MCPServerItem[],
): Partial<AgentForm> {
  const parsedSkills = parseJSON<TemplateSkill[]>(envVal(task, 'AX_SKILLS_JSON'), []);
  const rawSkillIDs = envVal(task, 'AX_SKILL_IDS');
  const matchedIDs = new Set<string>(), matchedSlugs = new Set<string>();
  const addSkill = (hit?: SkillItem) => {
    if (hit) { matchedIDs.add(hit.id); matchedSlugs.add(hit.slug.toLowerCase()); }
  };
  if (rawSkillIDs) {
    rawSkillIDs.split(',').map((s) => s.trim()).filter(Boolean)
      .forEach((id) => addSkill(skills.find((sk) => sk.id === id)));
  } else {
    parsedSkills.forEach((ps) => addSkill(skills.find((sk) => sk.slug.toLowerCase() === ps.name.trim().toLowerCase())));
  }
  const inlineOnly = parsedSkills.filter((ps) => !matchedSlugs.has(ps.name.trim().toLowerCase()));

  const rawObj = parseJSON<Record<string, unknown>>(envVal(task, 'AX_MCP_JSON'), {});
  const inner = (rawObj?.mcpServers && typeof rawObj.mcpServers === 'object' ? rawObj.mcpServers : rawObj) as Record<string, Record<string, unknown>>;
  const bindings: Record<string, string[]> = {}, matchedMCPSlugs = new Set<string>();
  const rawBindings = parseJSON<MCPBinding[]>(envVal(task, 'AX_MCP_BINDINGS_JSON'), []);
  if (rawBindings.length) {
    rawBindings.forEach((b) => {
      const hit = mcps.find((m) => m.id === b?.mcp_id);
      if (hit) {
        bindings[hit.id] = Array.isArray(b.allowed_tools) ? b.allowed_tools : [];
        matchedMCPSlugs.add(hit.slug);
      }
    });
  } else {
    Object.entries(inner || {}).forEach(([slug, cfg]) => {
      const hit = mcps.find((m) => m.slug === slug);
      if (hit) {
        bindings[hit.id] = Array.isArray(cfg?.allowed_tools)
          ? (cfg.allowed_tools as unknown[]).filter((x): x is string => typeof x === 'string')
          : [];
        matchedMCPSlugs.add(slug);
      }
    });
  }
  const customMCP = Object.fromEntries(Object.entries(inner || {}).filter(([slug]) => !matchedMCPSlugs.has(slug)));
  const hasCustomMCP = Object.keys(customMCP).length > 0;
  return {
    selectedLibSkillIDs: [...matchedIDs],
    skillName: inlineOnly[0]?.name || '',
    skillContent: inlineOnly[0]?.content || '',
    extraSkills: inlineOnly.slice(1),
    showInlineSkill: inlineOnly.length > 0,
    selectedMCPBindings: bindings,
    mcpJSON: hasCustomMCP ? JSON.stringify({ mcpServers: customMCP }, null, 2) : '',
    showCustomMCPJSON: hasCustomMCP,
  };
}
