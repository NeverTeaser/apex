import { useEffect, useRef, useState, type ReactNode } from 'react';
import {
  ArrowUpRight, BookOpen, Check, ChevronDown, ChevronRight, Copy, Cpu,
  Download, FileText, Globe, HardDrive, Loader2, Network, Plug, ShieldCheck, SlidersHorizontal, Upload, Wrench, X,
} from 'lucide-react';
import { APP_BASE, FULL_RPC_BASE, artifactDownloadURL, getActiveTenant, hubAPI, isSystemWorkspace } from '../lib/api';
import { getTaskEnv, getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { localizeTemplate, useI18n, type TranslateFn } from '../lib/i18n';
import { buildAgentSnippet, buildTeamSnippet, type CodeLang } from '../lib/snippets';
import type {
  AXGateway, AXTask, AXWorkspace, AgentTeam, AgentTemplate, EnvProfile,
  MCPBinding, MCPServerItem, ModelConfig, SkillItem, TemplateSkill, ToolPermissionAction,
} from '../types/api';
import { useConfirm } from './ConfirmDialog';
import { MarkdownView } from './MarkdownView';
import { AdvancedSection, Badge, Btn, CheckCard, Checkbox, CLS, CodeBox, Field, GatewaySelect, Modal, SectionCard, Select, Spinner, Tabs, ToggleChip, toggleItem } from './ui';

const RESOURCE_TIERS = [
  { id: 'lite', cpu: '500m', memory: '1Gi', hint: '0.5C / 1Gi' },
  { id: 'standard', cpu: '1', memory: '2Gi', hint: '1C / 2Gi' },
  { id: 'pro', cpu: '2', memory: '4Gi', hint: '2C / 4Gi' },
  { id: 'large', cpu: '4', memory: '8Gi', hint: '4C / 8Gi' },
] as const;
const matchTier = (cpu: string, mem: string) => RESOURCE_TIERS.find((t) => t.cpu === cpu.trim() && t.memory === mem.trim())?.id ?? 'custom';

const ALL_TOOLS: string[] = ['read', 'write', 'edit', 'glob', 'grep', 'bash', 'publish_artifact'];
type ToolPreset = 'full' | 'files' | 'readonly' | 'none' | 'custom';
const TOOL_PRESET_DEFS: { id: ToolPreset; tools: string[] }[] = [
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

function matchToolPreset(selected: string[]): ToolPreset {
  const uniq = [...new Set(selected)].sort();
  if (!uniq.length) return 'none';
  for (const p of TOOL_PRESET_DEFS) {
    if (p.id === 'custom') continue;
    const s = [...p.tools].sort();
    if (s.length === uniq.length && s.every((v, i) => v === uniq[i])) return p.id;
  }
  return 'custom';
}

const envVal = (t: AXTask, k: string) => { const v = getTaskEnv(t, k); return v && v !== '-' ? v : ''; };
const parseJSON = <T,>(raw: string, fallback: T): T => { try { return raw ? (JSON.parse(raw) as T) : fallback; } catch { return fallback; } };

const PERMISSION_TOOL_CHOICES = ['run_shell', 'write_file', 'edit_file', 'publish_artifact', 'read_file', 'list_files', 'grep_search', 'mcp_*'] as const;
interface CustomPermRule { pattern: string; action: ToolPermissionAction }

interface AgentForm {
  runner: string; name: string; cliCmd: string; modelConfigID: string; gateway: string;
  workspace: string; workspacePath: string; cpuLimit: string; memoryLimit: string; resourceTier: string;
  model: string; reasoningEffort: string; webSearch: boolean; systemPrompt: string; toolPreset: ToolPreset; enabledTools: string[];
  toolPermissions: Record<string, ToolPermissionAction>; customPermRules: CustomPermRule[];
  extraEnvText: string; showAdvancedEnv: boolean; selectedEnvProfileIDs: string[];
  selectedLibSkillIDs: string[]; skillSearch: string; showInlineSkill: boolean;
  selectedMCPBindings: Record<string, string[]>; showCustomMCPJSON: boolean; mcpJSON: string;
  skillName: string; skillContent: string; extraSkills: TemplateSkill[];
  enableCollab: boolean; collabScope: 'all' | 'selected'; collabAllowedAgents: string[];
}

const makeDefaultForm = (gw: string, model: string, cpuLimit: string, memoryLimit: string): AgentForm => ({
  runner: 'builtin-react', name: '', cliCmd: '', modelConfigID: '', gateway: gw, workspace: '', workspacePath: '/workspace',
  cpuLimit, memoryLimit, resourceTier: matchTier(cpuLimit, memoryLimit), model, reasoningEffort: '', webSearch: false, systemPrompt: '',
  toolPreset: 'full', enabledTools: ALL_TOOLS, toolPermissions: {}, customPermRules: [],
  extraEnvText: '', showAdvancedEnv: false, selectedEnvProfileIDs: [],
  selectedLibSkillIDs: [], skillSearch: '', showInlineSkill: false, selectedMCPBindings: {}, showCustomMCPJSON: false,
  mcpJSON: '', skillName: '', skillContent: '', extraSkills: [], enableCollab: false, collabScope: 'all', collabAllowedAgents: [],
});

function normalizePermAction(v: string): ToolPermissionAction | null {
  const s = v.trim().toLowerCase();
  if (s === 'allow') return 'allow';
  if (s === 'ask' || s === 'approve' || s === 'approval') return 'ask';
  if (s === 'deny' || s === 'reject' || s === 'block') return 'deny';
  return null;
}

function parsePermissionHydration(rawPerms: string, rawLegacyApproval: string): Pick<AgentForm, 'toolPermissions' | 'customPermRules'> {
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

function buildEffectiveToolPermissions(f: Pick<AgentForm, 'toolPermissions' | 'customPermRules'>): Record<string, ToolPermissionAction> {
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

function hydrateTaskBase(task: AXTask, models: ModelConfig[], d: { gw: string; model: string; cpu: string; mem: string }): AgentForm {
  const tModel = envVal(task, 'AI_MODEL'), tURL = envVal(task, 'AI_BASE_URL'), tProto = envVal(task, 'AI_API_PROTOCOL'), tMCID = envVal(task, 'AI_MODEL_CONFIG_ID');
  const mc = (tMCID && models.find((m) => m.id === tMCID)) || models.find((m) => m.model_id === tModel && m.base_url === tURL && (!tProto || m.api_protocol === tProto)) || models.find((m) => m.model_id === tModel) || models.find((m) => m.is_default) || models[0];
  const rawWS = task.spec?.workspace?.name || '', cpu = envVal(task, 'AX_CPU_LIMIT') || d.cpu, mem = envVal(task, 'AX_MEMORY_LIMIT') || d.mem;
  const tp = envVal(task, 'AX_TOOL_PRESET'), tm = envVal(task, 'AX_TOOL_MODE'), et = envVal(task, 'AX_ENABLED_TOOLS');
  let toolPreset: ToolPreset = 'full', enabledTools = ALL_TOOLS;
  if (tp === 'none' || tm === 'none') { toolPreset = 'none'; enabledTools = []; }
  else if (tp === 'readonly' || tp === 'files') { toolPreset = tp; enabledTools = [...(TOOL_PRESET_DEFS.find((p) => p.id === tp)?.tools || [])]; }
  else if (et) { enabledTools = [...new Set(et.split(',').map((s) => TOOL_ALIASES[s.trim().toLowerCase()] || '').filter(Boolean))]; toolPreset = matchToolPreset(enabledTools); }
  const managed = new Set(envVal(task, 'AX_MANAGED_ENV_KEYS').split(',').map((s) => s.trim()).filter(Boolean));
  const customEnv = (task.spec?.env || []).filter((e) => e.name && !/^(AX_|AI_|AGENT_)/.test(e.name) && e.name !== 'OPENAI_API_KEY' && e.name !== 'ANTHROPIC_API_KEY' && !managed.has(e.name)).map((e) => `${e.name}=${e.value}`);
  const allowedCollab = (envVal(task, 'AX_COLLAB_ALLOWED_AGENTS') || envVal(task, 'AX_ALLOWED_COLLAB_AGENTS')).split(',').map((s) => s.trim()).filter((s) => s && s !== '*' && s !== task.metadata.name);
  return {
    ...makeDefaultForm(d.gw, d.model, cpu, mem),
    runner: getTaskRunner(task) || 'builtin-react', name: task.metadata.name, cliCmd: envVal(task, 'AGENT_CLI_CMD'),
    workspace: isSystemWorkspace(rawWS) ? '' : rawWS, workspacePath: task.spec?.workspace?.path || '/workspace',
    modelConfigID: mc?.id || '', model: mc?.model_id || tModel || d.model,
    reasoningEffort: envVal(task, 'AI_REASONING_EFFORT'),
    webSearch: envVal(task, 'AI_WEB_SEARCH') === 'true',
    gateway: task.spec?.gateway?.name || mc?.gateway_name || d.gw, systemPrompt: envVal(task, 'AGENT_SYSTEM_PROMPT'),
    toolPreset, enabledTools, ...parsePermissionHydration(envVal(task, 'AX_TOOL_PERMISSIONS'), envVal(task, 'AX_APPROVAL_TOOLS')), extraEnvText: customEnv.join('\n'), showAdvancedEnv: customEnv.length > 0,
    selectedEnvProfileIDs: envVal(task, 'AX_ENV_PROFILE_IDS').split(',').map((s) => s.trim()).filter(Boolean),
    enableCollab: envVal(task, 'AX_ENABLE_COLLAB') === '1' || task.metadata.labels?.collab === 'enabled',
    collabAllowedAgents: allowedCollab, collabScope: allowedCollab.length > 0 ? 'selected' : 'all',
  };
}

function hydrateTaskCaps(task: AXTask, skills: SkillItem[], mcps: MCPServerItem[]): Partial<AgentForm> {
  const parsedSkills = parseJSON<TemplateSkill[]>(envVal(task, 'AX_SKILLS_JSON'), []), rawSkillIDs = envVal(task, 'AX_SKILL_IDS');
  const matchedIDs = new Set<string>(), matchedSlugs = new Set<string>();
  const addSkill = (hit?: SkillItem) => { if (hit) { matchedIDs.add(hit.id); matchedSlugs.add(hit.slug.toLowerCase()); } };
  if (rawSkillIDs) rawSkillIDs.split(',').map((s) => s.trim()).filter(Boolean).forEach((id) => addSkill(skills.find((sk) => sk.id === id)));
  else parsedSkills.forEach((ps) => addSkill(skills.find((sk) => sk.slug.toLowerCase() === ps.name.trim().toLowerCase())));
  const inlineOnly = parsedSkills.filter((ps) => !matchedSlugs.has(ps.name.trim().toLowerCase()));

  const rawObj = parseJSON<Record<string, unknown>>(envVal(task, 'AX_MCP_JSON'), {});
  const inner = (rawObj?.mcpServers && typeof rawObj.mcpServers === 'object' ? rawObj.mcpServers : rawObj) as Record<string, Record<string, unknown>>;
  const bindings: Record<string, string[]> = {}, matchedMCPSlugs = new Set<string>();
  const rawBindings = parseJSON<MCPBinding[]>(envVal(task, 'AX_MCP_BINDINGS_JSON'), []);
  if (rawBindings.length) {
    rawBindings.forEach((b) => { const hit = mcps.find((m) => m.id === b?.mcp_id); if (hit) { bindings[hit.id] = Array.isArray(b.allowed_tools) ? b.allowed_tools : []; matchedMCPSlugs.add(hit.slug); } });
  } else {
    Object.entries(inner || {}).forEach(([slug, cfg]) => {
      const hit = mcps.find((m) => m.slug === slug);
      if (hit) { bindings[hit.id] = Array.isArray(cfg?.allowed_tools) ? (cfg.allowed_tools as unknown[]).filter((x): x is string => typeof x === 'string') : []; matchedMCPSlugs.add(slug); }
    });
  }
  const customMCP = Object.fromEntries(Object.entries(inner || {}).filter(([slug]) => !matchedMCPSlugs.has(slug)));
  const hasCustomMCP = Object.keys(customMCP).length > 0;
  return {
    selectedLibSkillIDs: [...matchedIDs], skillName: inlineOnly[0]?.name || '', skillContent: inlineOnly[0]?.content || '',
    extraSkills: inlineOnly.slice(1), showInlineSkill: inlineOnly.length > 0, selectedMCPBindings: bindings,
    mcpJSON: hasCustomMCP ? JSON.stringify({ mcpServers: customMCP }, null, 2) : '', showCustomMCPJSON: hasCustomMCP,
  };
}

const LibLink = ({ label, onClick }: { label: string; onClick: () => void }) => (
  <button type="button" onClick={onClick} className="inline-flex items-center gap-0.5 font-medium text-blue-600 hover:underline dark:text-blue-400">{label}<ArrowUpRight className="h-3 w-3" /></button>
);
const EmptyLibBanner = ({ text, btnLabel, variant = 'primary', onAction }: { text: string; btnLabel?: string; variant?: 'primary' | 'violet'; onAction?: () => void }) => (
  <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed border-slate-300 bg-white px-3.5 py-3 text-xs text-slate-500 dark:border-zinc-700 dark:bg-zinc-900">
    <span>{text}</span>{onAction && btnLabel && <Btn variant={variant} size="xs" onClick={onAction}>{btnLabel}<ArrowUpRight className="h-3 w-3" /></Btn>}
  </div>
);
const CollapsibleToggle = ({ open, onToggle, label, badge, children }: { open: boolean; onToggle: () => void; label: string; badge?: ReactNode; children: ReactNode }) => (
  <div className="border-t border-slate-200/80 pt-2 dark:border-zinc-800">
    <button type="button" onClick={onToggle} className="inline-flex items-center gap-1 text-[11px] font-medium text-slate-500 hover:text-slate-800 dark:text-zinc-400">
      {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}{label}{badge}
    </button>
    {open && <div className="mt-2 space-y-2">{children}</div>}
  </div>
);
const PickerActions = ({ hasItems, hasSelected, onAll, onClear, linkLabel, onLink }: { hasItems: boolean; hasSelected: boolean; onAll: () => void; onClear: () => void; linkLabel?: string; onLink?: () => void }) => {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-2.5 text-[11px]">
      {hasItems && <button type="button" onClick={onAll} className="text-blue-600 hover:underline dark:text-blue-400">{t('全选', 'Select All')}</button>}
      {hasSelected && <button type="button" onClick={onClear} className="text-slate-500 hover:underline">{t('清空', 'Clear')}</button>}
      {linkLabel && onLink && <LibLink label={linkLabel} onClick={onLink} />}
    </div>
  );
};

/* --- 1. Deploy / Recreate Agent Modal --- */
export function CreateAgentModal({
  open, presetRunner, presetWorkspace, lockRunner = false, recreateTask, isDeveloper = true, existingTasks = [],
  templates, models, gateways, workspaces, defaultGateway = 'platform-ai-gw',
  defaultModel, defaultTaskCPU = '2', defaultTaskMemory = '2Gi',
  onClose, onNavigate, onCreated, onNotify,
}: {
  open: boolean; presetRunner?: string; presetWorkspace?: string; lockRunner?: boolean;
  recreateTask?: AXTask | null; isDeveloper?: boolean; existingTasks?: AXTask[]; templates: AgentTemplate[];
  models: ModelConfig[]; gateways: AXGateway[]; workspaces: AXWorkspace[];
  defaultGateway?: string; defaultModel: string;
  defaultTaskCPU?: string; defaultTaskMemory?: string; onClose: () => void;
  onNavigate?: (target: 'skills' | 'mcps' | 'env-profiles') => void;
  onCreated: (name: string, recreated: boolean) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const [f, setF] = useState<AgentForm>(() => makeDefaultForm(defaultGateway, defaultModel, defaultTaskCPU, defaultTaskMemory));
  const [lib, setLib] = useState<{ skills: SkillItem[]; mcps: MCPServerItem[]; envs: EnvProfile[] }>({ skills: [], mcps: [], envs: [] });
  const [tab, setTab] = useState<'basic' | 'tools' | 'capabilities' | 'collab' | 'env'>('basic');
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [deploy, setDeploy] = useState({ active: false, pct: 0, sec: 0 });
  const [skillZipBusy, setSkillZipBusy] = useState(false);
  const skillZipInputRef = useRef<HTMLInputElement | null>(null);
  const modalBodyRef = useRef<HTMLDivElement | null>(null);
  const initialSnapshotRef = useRef<string>('');
  const wasOpenRef = useRef(false), abortRef = useRef<AbortController | null>(null), timerRef = useRef<number | null>(null), seqRef = useRef(0);
  const isRecreate = Boolean(recreateTask);
  const patch = (p: Partial<AgentForm> | ((prev: AgentForm) => Partial<AgentForm>)) => setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) }));
  const switchTab = (next: typeof tab) => {
    setTab(next);
    if (modalBodyRef.current) modalBodyRef.current.scrollTop = 0;
  };

  const cancelSubmit = () => {
    seqRef.current += 1; abortRef.current?.abort(); abortRef.current = null;
    if (timerRef.current !== null) { window.clearInterval(timerRef.current); timerRef.current = null; }
    setDeploy({ active: false, pct: 0, sec: 0 });
  };
  const isFormDirty = Boolean(initialSnapshotRef.current) && JSON.stringify(f) !== initialSnapshotRef.current;
  const handleClose = async () => {
    if (isFormDirty && !deploy.active) {
      const ok = await confirm({
        title: t('放弃未保存的配置', 'Discard Unsaved Changes'),
        description: t('关闭后当前填写的 Agent 配置将不会保存。', 'Your unsaved Agent configuration will be discarded.'),
        confirmText: t('放弃并关闭', 'Discard & Close'),
        cancelText: t('继续编辑', 'Keep Editing'),
        danger: true,
      });
      if (!ok) return;
    }
    cancelSubmit();
    onClose();
  };
  useEffect(() => () => cancelSubmit(), []);

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!open) { cancelSubmit(); initialSnapshotRef.current = ''; return; }
    if (!justOpened) return;
    cancelSubmit(); setTab('basic');
    Promise.all([hubAPI.listSkills().catch(() => ({ skills: [] })), hubAPI.listMCPServers().catch(() => ({ mcp_servers: [] })), hubAPI.listEnvProfiles().catch(() => ({ env_profiles: [] }))])
      .then(([skRes, mcpRes, envRes]) => {
        const skills = skRes.skills || [], mcps = (mcpRes.mcp_servers || []).filter((m) => m.enabled);
        setLib({ skills, mcps, envs: (envRes.env_profiles || []).filter((p) => p.enabled) });
        if (recreateTask) {
          const capPatch = hydrateTaskCaps(recreateTask, skills, mcps);
          setF((prev) => {
            const merged = { ...prev, ...capPatch };
            if (!initialSnapshotRef.current || JSON.stringify(prev) === initialSnapshotRef.current) {
              initialSnapshotRef.current = JSON.stringify(merged);
            }
            return merged;
          });
        }
      });
    if (recreateTask) {
      const hydrated = hydrateTaskBase(recreateTask, models, { gw: defaultGateway, model: defaultModel, cpu: defaultTaskCPU, mem: defaultTaskMemory });
      setF(hydrated);
      initialSnapshotRef.current = JSON.stringify(hydrated);
      setShowAdvanced(Boolean(hydrated.workspace) || hydrated.runner !== 'builtin-react');
      return;
    }
    const initRunner = presetRunner || 'builtin-react', defMC = models.find((m) => m.is_default) || models[0];
    const fallbackGW = gateways.some((g) => g.metadata.name === defaultGateway) ? defaultGateway : (gateways[0]?.metadata.name || defaultGateway);
    const initWS = presetWorkspace || '';
    const initWSObj = initWS ? workspaces.find((w) => w.metadata.name === initWS) : undefined;
    const initCPU = initWSObj?.spec?.profile?.resources?.limits?.cpu?.trim() || defaultTaskCPU;
    const initMem = initWSObj?.spec?.profile?.resources?.limits?.memory?.trim() || defaultTaskMemory;
    setShowAdvanced(Boolean(initWS) || (!lockRunner && initRunner !== 'builtin-react'));
    const nextForm: AgentForm = {
      ...makeDefaultForm(defMC?.gateway_name || fallbackGW, defMC?.model_id || defaultModel, initCPU, initMem),
      runner: initRunner, modelConfigID: defMC?.id || '', workspace: initWS,
      name: `${initRunner === 'builtin-react' ? 'agent' : initRunner.slice(0, 12)}-${Math.floor((Date.now() / 1000) % 10000)}`,
    };
    setF(nextForm);
    initialSnapshotRef.current = JSON.stringify(nextForm);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const localizedTemplates = templates.map((tpl) => localizeTemplate(tpl, lang));
  const defaultTpls = localizedTemplates.filter((tpl) => !tpl.developer_only);
  const devTpls = isDeveloper ? localizedTemplates.filter((tpl) => tpl.developer_only) : [];
  const allRuntimes = [...defaultTpls, ...devTpls];
  const activeTpl = localizedTemplates.find((tpl) => tpl.id === f.runner), baseRunner = activeTpl?.base_runner || f.runner;
  const supportsTools = ['builtin-react', 'omp', 'pi'].includes(baseRunner), supportsApproval = ['builtin-react', 'acp', 'omp'].includes(baseRunner), supportsSkills = ['builtin-react', 'omp', 'pi', 'acp'].includes(baseRunner), supportsMCP = ['builtin-react', 'omp', 'acp'].includes(baseRunner);
  const effectiveToolPerms = supportsApproval ? buildEffectiveToolPermissions(f) : {};
  const permRuleEntries = Object.entries(effectiveToolPerms);
  const askRuleCount = permRuleEntries.filter(([, a]) => a === 'ask').length;
  const denyRuleCount = permRuleEntries.filter(([, a]) => a === 'deny').length;

  const resourceTierItems = [
    { ...RESOURCE_TIERS[0], label: t('轻量', 'Lite') },
    { ...RESOURCE_TIERS[1], label: t('标准', 'Standard') },
    { ...RESOURCE_TIERS[2], label: t('高性能', 'Pro') },
    { ...RESOURCE_TIERS[3], label: t('大内存', 'Large') },
    { id: 'custom', label: t('自定义', 'Custom'), cpu: f.cpuLimit, memory: f.memoryLimit, hint: t('手动填写', 'Manual') },
  ];
  const toolRows: ReadonlyArray<{ id: string; builtinID?: string; label: string; desc: string }> = [
    { id: 'run_shell', builtinID: 'bash', label: t('终端执行', 'Shell Terminal'), desc: t('执行 Shell 命令与脚本', 'Run shell commands and scripts') },
    { id: 'write_file', builtinID: 'write', label: t('文件写入', 'Write File'), desc: t('新建或覆写环境内文件', 'Create or overwrite environment files') },
    { id: 'edit_file', builtinID: 'edit', label: t('精准编辑', 'Edit File'), desc: t('按上下文局部修改现有文件', 'Make targeted edits to existing files') },
    { id: 'publish_artifact', builtinID: 'publish_artifact', label: t('产物发布', 'Publish Artifact'), desc: t('将文件持久化至对象存储供下载', 'Persist files to object storage') },
    { id: 'read_file', builtinID: 'read', label: t('文件读取', 'Read File'), desc: t('读取环境内的代码与文档', 'Read code and docs in environment') },
    { id: 'list_files', builtinID: 'glob', label: t('目录浏览', 'List Files'), desc: t('列出目录并按通配符检索文件', 'List directories and match files') },
    { id: 'grep_search', builtinID: 'grep', label: t('内容搜索', 'Search Content'), desc: t('正则全文检索环境内文本', 'Regex search across environment files') },
    ...(supportsApproval ? [{ id: 'mcp_*', label: t('外部连接器工具', 'External Connector Tools'), desc: t('所有已挂载连接器工具的默认策略', 'Default policy for mounted connector tools') }] : []),
  ];
  const offToolCount = supportsTools ? ALL_TOOLS.length - f.enabledTools.length : 0;

  const toggleMCPTool = (mcp: MCPServerItem, toolName: string) => {
    const all = (mcp.cached_tools || []).map((tool) => tool.name);
    patch((prev) => {
      const cur = prev.selectedMCPBindings[mcp.id] ?? [];
      let next = cur.length === 0 ? all.filter((n) => n !== toolName) : toggleItem(cur, toolName);
      if (cur.length === 0 && !next.length) next = [toolName];
      if (all.length > 0 && next.length >= all.length) next = [];
      return { selectedMCPBindings: { ...prev.selectedMCPBindings, [mcp.id]: next } };
    });
  };

  const handleQuickUploadSkillZip = async (file: File | null) => {
    if (!file) return;
    setSkillZipBusy(true);
    try {
      const res = await hubAPI.uploadSkillZip(file, { is_shared: true });
      const added = res.skills || [];
      if (added.length) {
        setLib((prev) => {
          const byId = new Map(prev.skills.map((s) => [s.id, s]));
          added.forEach((s) => byId.set(s.id, s));
          return { ...prev, skills: [...byId.values()] };
        });
        patch((prev) => ({ selectedLibSkillIDs: [...new Set([...prev.selectedLibSkillIDs, ...added.map((s) => s.id)])] }));
        const totalFiles = Object.values(res.file_counts || {}).reduce((a, b) => a + b, 0);
        onNotify(
          added.length === 1
            ? t('已上传并挂载 Skill「{name}」，共 {files} 个文件', 'Uploaded & mounted Skill "{name}", {files} files', { name: added[0].name, files: totalFiles })
            : t('已上传并挂载 {count} 个 Skill，共 {files} 个文件', 'Uploaded & mounted {count} Skills, {files} files', { count: added.length, files: totalFiles }),
          'ok',
        );
      }
    } catch (err) {
      onNotify(t('上传 Skill ZIP 失败: {err}', 'Skill ZIP upload failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSkillZipBusy(false);
    }
  };

  const selectedMC = models.find((m) => m.id === f.modelConfigID);
  const modelSupportsWebSearch = selectedMC ? Boolean(selectedMC.web_search) : true;
  const effectiveWebSearch = modelSupportsWebSearch && f.webSearch;
  const selectedWS = f.workspace ? workspaces.find((w) => w.metadata.name === f.workspace) : undefined;
  const selectedWSCPU = selectedWS?.spec?.profile?.resources?.limits?.cpu?.trim() || '';
  const selectedWSMem = selectedWS?.spec?.profile?.resources?.limits?.memory?.trim() || '';
  const selectedWSImg = selectedWS?.spec?.profile?.image?.trim() || '';
  const builtinImages = new Set(templates.filter((tpl) => tpl.builtin && tpl.default_image).map((tpl) => tpl.default_image!.trim()));
  const runnerRequiresOwnImg = baseRunner === 'omp' || baseRunner === 'pi' || Boolean(activeTpl && !activeTpl.builtin && activeTpl.default_image);
  const runnerImgMismatch = Boolean(selectedWS && selectedWSImg && builtinImages.has(selectedWSImg) && runnerRequiresOwnImg && activeTpl?.default_image && activeTpl.default_image.trim() !== selectedWSImg);
  const curCPU = f.cpuLimit.trim() || defaultTaskCPU;
  const curMem = f.memoryLimit.trim() || defaultTaskMemory;
  const wsQuotaKnown = Boolean(selectedWS && selectedWSCPU && selectedWSMem);
  const wsQuotaMatches = wsQuotaKnown && curCPU === selectedWSCPU && curMem === selectedWSMem;
  const handleSelectWorkspace = (wsName: string) => {
    const ws = wsName ? workspaces.find((w) => w.metadata.name === wsName) : undefined;
    const nextCPU = ws?.spec?.profile?.resources?.limits?.cpu?.trim() || defaultTaskCPU;
    const nextMem = ws?.spec?.profile?.resources?.limits?.memory?.trim() || defaultTaskMemory;
    patch({ workspace: wsName, cpuLimit: nextCPU, memoryLimit: nextMem, resourceTier: matchTier(nextCPU, nextMem) });
  };

  const handleSubmit = async () => {
    if (!f.name.trim()) { setTab('basic'); onNotify(t('请输入 Agent 名称', 'Please enter an Agent name'), 'err'); return; }
    const cleanAllowed = f.collabAllowedAgents.filter((a) => a.trim() && a.trim() !== f.name.trim());
    if (f.enableCollab && f.collabScope === 'selected' && !cleanAllowed.length) { setTab('collab'); onNotify(t('请至少选择 1 个允许协作的 Agent，或切换为「允许全部」', 'Select at least 1 allowed Agent for collaboration, or switch to "Allow All"'), 'err'); return; }
    const inlineSkills = [...f.extraSkills, ...(f.skillName.trim() && f.skillContent.trim() ? [{ name: f.skillName, content: f.skillContent }] : [])]
      .map((s) => ({ name: s.name.trim(), content: s.content.trim() })).filter((s) => s.name && s.content);
    const mcpBindings: MCPBinding[] = Object.entries(f.selectedMCPBindings).map(([mcp_id, allowed_tools]) => ({ mcp_id, ...(allowed_tools.length ? { allowed_tools } : {}) }));
    const extraEnv = Object.fromEntries(f.extraEnvText.split('\n').filter((l) => l.includes('=')).map((l) => [l.slice(0, l.indexOf('=')).trim(), l.slice(l.indexOf('=') + 1).trim()]).filter(([k]) => k));
    cancelSubmit();
    const seq = ++seqRef.current, ctrl = new AbortController(), startTs = Date.now();
    abortRef.current = ctrl;
    setDeploy({ active: true, pct: 12, sec: 0 });
    timerRef.current = window.setInterval(() => {
      if (seqRef.current !== seq) return;
      const sec = (Date.now() - startTs) / 1000;
      setDeploy({ active: true, sec: Math.floor(sec), pct: Math.min(92, Math.round(12 + 80 * (1 - Math.exp(-sec / 10)))) });
    }, 350);
    try {
      await hubAPI.createTask({
        name: f.name.trim(), ...(isRecreate ? { overwrite: true } : {}), runner: f.runner, cli_command: f.cliCmd.trim(),
        model_config_id: f.modelConfigID, gateway_name: f.gateway, workspace_name: f.workspace.trim(),
        workspace_path: f.workspacePath.trim() || '/workspace', cpu_limit: f.cpuLimit.trim(), memory_limit: f.memoryLimit.trim(),
        model: f.model.trim(), reasoning_effort: f.reasoningEffort, web_search: effectiveWebSearch, system_prompt: f.systemPrompt.trim(), enable_collab: f.enableCollab,
        ...(supportsTools && f.toolPreset !== 'full' ? { tool_preset: f.toolPreset, ...(f.toolPreset === 'custom' ? { enabled_tools: f.enabledTools } : {}) } : {}),
        ...(permRuleEntries.length ? { tool_permissions: effectiveToolPerms } : {}),
        ...(f.enableCollab && f.collabScope === 'selected' && cleanAllowed.length ? { collab_allowed_agents: cleanAllowed } : {}),
        ...(f.selectedEnvProfileIDs.length ? { env_profile_ids: f.selectedEnvProfileIDs } : {}),
        ...(Object.keys(extraEnv).length ? { extra_env: extraEnv } : {}),
        ...(supportsMCP && mcpBindings.length ? { mcp_bindings: mcpBindings } : {}),
        ...(supportsMCP && f.mcpJSON.trim() ? { mcp_json: f.mcpJSON.trim() } : {}),
        ...(supportsSkills && f.selectedLibSkillIDs.length ? { skill_ids: f.selectedLibSkillIDs } : {}),
        ...(supportsSkills && inlineSkills.length ? { skills: inlineSkills } : {}),
      }, ctrl.signal);
      if (seqRef.current !== seq || ctrl.signal.aborted) return;
      setDeploy((d) => ({ ...d, pct: 100 }));
      onNotify(
        isRecreate
          ? t('Agent {name} 配置已更新', 'Updated Agent {name}', { name: f.name.trim() })
          : t('Agent {name} 创建成功', 'Created Agent {name}', { name: f.name.trim() }),
        'ok',
      );
      onCreated(f.name.trim(), isRecreate);
    } catch (err) {
      if (seqRef.current !== seq || ctrl.signal.aborted || (err as { name?: string })?.name === 'AbortError') return;
      onNotify(
        isRecreate
          ? t('更新失败: {err}', 'Update failed: {err}', { err: (err as Error).message })
          : t('部署失败: {err}', 'Deployment failed: {err}', { err: (err as Error).message }),
        'err',
      );
    } finally { if (seqRef.current === seq) cancelSubmit(); }
  };

  const matchProfile = (p: EnvProfile) => !p.target_runners?.length || p.target_runners.some((r) => r === '*' || r === f.runner || r === baseRunner);
  const autoEnvs = lib.envs.filter((p) => p.auto_inject && matchProfile(p)), pickEnvs = lib.envs.filter((p) => !p.auto_inject && matchProfile(p));
  const manualEnvCnt = f.extraEnvText.split('\n').filter((l) => l.indexOf('=') > 0 && l.slice(0, l.indexOf('=')).trim()).length;
  const skillsCnt = f.selectedLibSkillIDs.length + (f.skillName.trim() && f.skillContent.trim() ? 1 : 0) + f.extraSkills.length;
  const mcpSelectedCnt = Object.keys(f.selectedMCPBindings).length, qSkill = f.skillSearch.trim().toLowerCase();
  const filteredSkills = qSkill ? lib.skills.filter((s) => `${s.name} ${s.slug} ${s.description || ''}`.toLowerCase().includes(qSkill)) : lib.skills;
  const selfName = f.name.trim(), candTasks = existingTasks.filter((task) => task.metadata.name !== selfName), taskNames = new Set(candTasks.map((task) => task.metadata.name));
  const candTpls = localizedTemplates.filter((tpl) => tpl.id !== 'cli-json' && tpl.id !== 'acp' && !taskNames.has(tpl.id));
  const orphanAllowed = f.collabAllowedAgents.filter((id) => id !== selfName && !taskNames.has(id) && !candTpls.some((tpl) => tpl.id === id));

  return (
    <Modal open={open} wide onClose={handleClose} bodyRef={modalBodyRef} dialogClassName="h-[min(760px,88vh)]"
      title={
        isRecreate
          ? t('编辑 Agent · {name}', 'Edit Agent · {name}', { name: recreateTask?.metadata.name || '' })
          : lockRunner && activeTpl
            ? t('新建 Agent · {name}', 'New Agent · {name}', { name: activeTpl.name.split(' (')[0] })
            : t('新建 Agent', 'New Agent')
      }
      headerBottom={
        <Tabs variant="underline" nowrap centered value={tab} onChange={switchTab} items={[
          { id: 'basic', label: t('基础配置', 'Basic'), icon: Cpu },
          { id: 'tools', label: t('工具与权限', 'Tools & Policy'), icon: Wrench, badge: (askRuleCount + denyRuleCount + offToolCount) || '' },
          { id: 'capabilities', label: t('技能与连接器', 'Skills & Connectors'), icon: Plug, badge: ((supportsSkills ? skillsCnt : 0) + (supportsMCP ? mcpSelectedCnt + (f.mcpJSON.trim() ? 1 : 0) : 0)) || '' },
          { id: 'collab', label: t('Agent 团队', 'Agent Team'), icon: Network, badge: f.enableCollab ? (f.collabScope === 'selected' && f.collabAllowedAgents.length ? f.collabAllowedAgents.length : t('开', 'On')) : '' },
          { id: 'env', label: t('环境变量', 'Env Vars'), icon: SlidersHorizontal, badge: (autoEnvs.length + f.selectedEnvProfileIDs.length + manualEnvCnt) || '' },
        ]} />
      }
      footer={
        <div className="flex w-full items-center justify-between gap-4">
          {deploy.active ? (
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-blue-600" />
              <div className="min-w-0 flex-1">
                <div className="mb-1 flex justify-between font-mono text-[11px] text-slate-600 dark:text-zinc-300"><span>{isRecreate ? t('更新应用中...', 'Applying changes...') : t('部署中...', 'Deploying...')}</span><span>{deploy.sec}s · {deploy.pct}%</span></div>
                <div className="h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-zinc-800"><div className="h-full rounded-full bg-blue-600 transition-all duration-300" style={{ width: `${deploy.pct}%` }} /></div>
              </div>
            </div>
          ) : (
            <span className="text-[11px] text-slate-400 dark:text-zinc-500">
              {f.runner !== 'builtin-react' ? `${activeTpl ? activeTpl.name.split(' (')[0] : f.runner} · ` : ''}
              {f.cpuLimit.trim() || defaultTaskCPU} CPU / {f.memoryLimit.trim() || defaultTaskMemory}
            </span>
          )}
          <div className="flex shrink-0 items-center gap-2">
            <Btn onClick={handleClose}>{t('取消', 'Cancel')}</Btn>
            <Btn variant="primary" disabled={deploy.active} onClick={() => void handleSubmit()}>
              {deploy.active
                ? (isRecreate ? t('更新中 · {pct}%', 'Updating · {pct}%', { pct: deploy.pct }) : t('创建中 · {pct}%', 'Creating · {pct}%', { pct: deploy.pct }))
                : isRecreate ? t('保存并应用', 'Save & Apply') : t('创建 Agent', 'Create Agent')}
            </Btn>
          </div>
        </div>
      }
    >
      <div className="space-y-4">

        {tab === 'basic' && (
          <div className="space-y-3.5">
            <SectionCard title={t('基本信息', 'Basic Info')} icon={<Cpu className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />}>
              {lockRunner && !isRecreate && activeTpl && (
                <div className="flex items-center justify-between gap-2 rounded-lg border border-blue-200 bg-blue-50/70 px-3 py-2 dark:border-blue-500/30 dark:bg-blue-500/10">
                  <div className="flex items-center gap-2"><span className="text-xs font-semibold">{activeTpl.name.split(' (')[0]}</span><Badge tone="blue" mono>{activeTpl.id}</Badge></div>
                  <Badge mono>{activeTpl.base_runner || 'cli-json'}</Badge>
                </div>
              )}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <Field label={t('实例名称', 'Instance Name')} hint={isRecreate ? t('保存后保留历史会话、产物及 API 地址', 'Preserves existing sessions, artifacts, and API URL') : undefined}><input value={f.name} disabled={isRecreate} onChange={(e) => patch({ name: e.target.value })} placeholder="agent-1" className={`${CLS.input} font-mono`} /></Field>
                {models.length > 0 ? (
                  <Field label={t('模型配置', 'Model Config')}>
                    <Select
                      value={f.modelConfigID}
                      onChange={(val) => {
                        const mc = models.find((m) => m.id === val);
                        patch((prev) => ({ modelConfigID: val, ...(mc ? { model: mc.model_id, webSearch: mc.web_search ? prev.webSearch : false, ...(mc.gateway_name ? { gateway: mc.gateway_name } : {}) } : {}) }));
                      }}
                      options={models.map((m) => ({
                        value: m.id,
                        label: `${m.name} · ${m.model_id}${m.web_search ? t(' · 支持联网', ' · Web Search') : ''}`,
                        searchText: `${m.name} ${m.model_id}`,
                      }))}
                    />
                  </Field>
                ) : <Field label={t('默认模型', 'Default Model')}><input value={f.model} onChange={(e) => patch({ model: e.target.value })} className={`${CLS.input} font-mono`} /></Field>}
                <Field label={t('思考强度', 'Reasoning Effort')}>
                  <Select
                    value={f.reasoningEffort}
                    searchable={false}
                    onChange={(reasoningEffort) => patch({ reasoningEffort })}
                    options={[
                      { value: '', label: t('跟随模型', 'Inherit Model') },
                      { value: 'none', label: t('关闭', 'None') },
                      { value: 'minimal', label: t('极低', 'Minimal') },
                      { value: 'low', label: t('低', 'Low') },
                      { value: 'medium', label: t('中', 'Medium') },
                      { value: 'high', label: t('高', 'High') },
                      { value: 'xhigh', label: t('极高', 'XHigh') },
                    ]}
                  />
                </Field>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-slate-200/80 bg-white/80 px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900/70">
                <Checkbox
                  checked={effectiveWebSearch}
                  disabled={!modelSupportsWebSearch}
                  onChange={(webSearch) => patch({ webSearch })}
                  label={
                    <span className="inline-flex items-center gap-1.5 font-medium text-slate-700 dark:text-zinc-200">
                      <Globe className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                      <span>{t('启用联网搜索', 'Enable Web Search')}</span>
                    </span>
                  }
                />
                <span className="text-[11px] text-slate-500 dark:text-zinc-400">
                  {!modelSupportsWebSearch
                    ? t('当前模型未开启联网搜索，请先在模型配置中启用', 'Selected model does not support Web Search; enable it in Model Config first')
                    : t('由所选模型通过网关原生联网搜索，按 Agent 独立控制', 'Uses native web search via the model gateway, controlled per Agent')}
                </span>
              </div>
              {lockRunner && (f.runner === 'cli-json' || f.runner === 'acp') && (
                <Field label={f.runner === 'acp' ? t('ACP 启动命令', 'ACP Command') : t('启动命令', 'Startup Command')}>
                  <input value={f.cliCmd} onChange={(e) => patch({ cliCmd: e.target.value })} placeholder={f.runner === 'acp' ? t('例如: opencode acp 或 gemini --experimental-acp', 'e.g. opencode acp or gemini --experimental-acp') : t('例如: claude -p "$AGENT_PROMPT" --output-format stream-json', 'e.g. claude -p "$AGENT_PROMPT" --output-format stream-json')} className={`${CLS.input} font-mono`} />
                </Field>
              )}
            </SectionCard>

            <SectionCard title={t('系统提示词', 'System Prompt')} icon={<FileText className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />} extra={<span className="font-mono text-[10.5px] text-slate-400">{f.systemPrompt.trim() ? t('{n} 字', '{n} chars', { n: f.systemPrompt.trim().length }) : t('可选', 'Optional')}</span>}>
              <textarea rows={10} value={f.systemPrompt} onChange={(e) => patch({ systemPrompt: e.target.value })} placeholder={t('定义该 Agent 的角色定位、回答规范与任务约束...', 'Define this Agent’s role, response guidelines, and constraints...')} className={`${CLS.textarea} min-h-[220px] resize-y leading-relaxed`} />
            </SectionCard>

            {!showAdvanced ? (
              <div className="rounded-xl border border-slate-200/80 bg-slate-50/60 px-3.5 py-2.5 dark:border-zinc-800 dark:bg-zinc-900/50">
                <button type="button" onClick={() => setShowAdvanced(true)} className="flex w-full items-center justify-between gap-2 text-left text-xs font-medium text-slate-600 hover:text-slate-900 dark:text-zinc-300 dark:hover:text-zinc-100">
                  <span className="inline-flex items-center gap-1.5">
                    <ChevronRight className="h-3.5 w-3.5" />
                    <HardDrive className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                    <span>{t('高级设置', 'Advanced Settings')}</span>
                  </span>
                  <span className="font-mono text-[11px] text-slate-400 dark:text-zinc-500">
                    {f.runner !== 'builtin-react' ? `${activeTpl ? activeTpl.name.split(' (')[0] : f.runner} · ` : ''}
                    {f.workspace || t('默认工作环境', 'Default Environment')} · {f.cpuLimit.trim() || defaultTaskCPU} CPU / {f.memoryLimit.trim() || defaultTaskMemory}
                  </span>
                </button>
              </div>
            ) : (
            <SectionCard
              title={t('高级设置', 'Advanced Settings')}
              icon={<HardDrive className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />}
              extra={
                <div className="flex items-center gap-2">
                  <Badge mono>{f.cpuLimit.trim() || defaultTaskCPU} CPU · {f.memoryLimit.trim() || defaultTaskMemory}</Badge>
                  <button type="button" onClick={() => setShowAdvanced(false)} className="text-[11px] text-slate-500 hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200">
                    {t('收起', 'Collapse')}
                  </button>
                </div>
              }
            >
              {(!lockRunner || isRecreate) && allRuntimes.length > 1 && (
                <div className="space-y-2 border-b border-slate-200/80 pb-3 dark:border-zinc-800">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-slate-600 dark:text-zinc-400">{t('运行时引擎', 'Runtime')}</span>
                    {activeTpl?.default_image && <code title={activeTpl.default_image} className="max-w-[280px] truncate rounded-md border border-slate-200 bg-white px-2 py-0.5 font-mono text-[10.5px] text-slate-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">{activeTpl.default_image}</code>}
                  </div>
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                    {allRuntimes.map((tpl) => <CheckCard key={tpl.id} radio checked={f.runner === tpl.id} onClick={() => patch({ runner: tpl.id })} title={tpl.name.split(' (')[0]} desc={tpl.badge || tpl.id} />)}
                  </div>
                  {(f.runner === 'cli-json' || f.runner === 'acp') && (
                    <Field label={f.runner === 'acp' ? t('ACP 启动命令', 'ACP Command') : t('启动命令', 'Startup Command')}>
                      <input value={f.cliCmd} onChange={(e) => patch({ cliCmd: e.target.value })} placeholder={f.runner === 'acp' ? t('例如: opencode acp 或 gemini --experimental-acp', 'e.g. opencode acp or gemini --experimental-acp') : t('例如: claude -p "$AGENT_PROMPT" --output-format stream-json', 'e.g. claude -p "$AGENT_PROMPT" --output-format stream-json')} className={`${CLS.input} font-mono`} />
                    </Field>
                  )}
                </div>
              )}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-12">
                <Field label={t('出网网关', 'Egress Gateway')} className="sm:col-span-4"><GatewaySelect value={f.gateway} onChange={(gateway) => patch({ gateway })} gateways={gateways} fallback={defaultGateway} /></Field>
                <Field label={t('工作环境', 'Environment')} className="sm:col-span-5">
                  <Select
                    value={f.workspace}
                    onChange={handleSelectWorkspace}
                    options={[
                      { value: '', label: t('默认工作环境', 'Default Environment') },
                      ...workspaces.map((w) => {
                        const ph = (w.status?.phase || 'Ready').replace('WORKSPACE_PHASE_', ''), g = w.spec?.setup?.git?.length ?? 0, c = Math.max(0, (w.spec?.setup?.commands?.length ?? 0) - 1);
                        const wCpu = w.spec?.profile?.resources?.limits?.cpu, wMem = w.spec?.profile?.resources?.limits?.memory;
                        return {
                          value: w.metadata.name,
                          label: `${w.metadata.name} · ${ph}${wCpu && wMem ? ` · ${wCpu}C/${wMem}` : ''}${[g ? ` · Git:${g}` : '', c ? t(' · 脚本:{n}', ' · Scripts:{n}', { n: c }) : ''].join('')}`,
                          searchText: `${w.metadata.name} ${ph}`,
                        };
                      }),
                    ]}
                  />
                </Field>
                <Field label={t('挂载路径', 'Mount Path')} className="sm:col-span-3"><input value={f.workspacePath} onChange={(e) => patch({ workspacePath: e.target.value })} placeholder="/workspace" className={`${CLS.input} font-mono`} /></Field>
              </div>
              <div className="space-y-2 border-t border-slate-200/80 pt-3 dark:border-zinc-800">
                <div className="text-[11px] font-medium text-slate-600 dark:text-zinc-400">{t('算力规格', 'Compute Tier')}</div>
                <div className="grid grid-cols-5 gap-2">
                  {resourceTierItems.map((tier) => (
                    <button key={tier.id} type="button" onClick={() => patch(tier.id === 'custom' ? { resourceTier: 'custom' } : { resourceTier: tier.id, cpuLimit: tier.cpu, memoryLimit: tier.memory })}
                      className={`flex flex-col items-center rounded-xl border px-2 py-2 text-center transition ${f.resourceTier === tier.id ? 'border-blue-600 bg-white ring-1 ring-blue-600 dark:border-blue-500 dark:bg-blue-500/15' : 'border-slate-200 bg-white/90 hover:border-slate-300 dark:border-zinc-800 dark:bg-zinc-900'}`}>
                      <span className={`text-xs font-semibold ${f.resourceTier === tier.id ? 'text-blue-600 dark:text-blue-400' : 'text-slate-800 dark:text-zinc-100'}`}>{tier.label}</span>
                      <span className="mt-0.5 font-mono text-[10px] text-slate-500 dark:text-zinc-400">{tier.hint}</span>
                    </button>
                  ))}
                </div>
                {f.resourceTier === 'custom' && (
                  <div className="mt-2 grid grid-cols-2 gap-2.5">
                    <Field label="CPU Limit"><input value={f.cpuLimit} onChange={(e) => patch({ cpuLimit: e.target.value })} placeholder={t('例如: 500m / 1 / 2', 'e.g. 500m / 1 / 2')} className={`${CLS.input} font-mono`} /></Field>
                    <Field label="Memory Limit"><input value={f.memoryLimit} onChange={(e) => patch({ memoryLimit: e.target.value })} placeholder={t('例如: 512Mi / 1Gi / 2Gi', 'e.g. 512Mi / 1Gi / 2Gi')} className={`${CLS.input} font-mono`} /></Field>
                  </div>
                )}
                {wsQuotaKnown && (
                  wsQuotaMatches && !runnerImgMismatch ? (
                    <div className="flex items-center justify-between gap-2 rounded-lg border border-emerald-200/80 bg-emerald-50/70 px-3 py-1.5 text-[11px] text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300">
                      <span>{t('已对齐工作环境「{ws}」配额 {cpu} CPU / {mem}，部署将直接复用快照快速启动。', 'Aligned with environment "{ws}" quota {cpu} CPU / {mem} for fast startup.', { ws: f.workspace, cpu: selectedWSCPU, mem: selectedWSMem })}</span>
                    </div>
                  ) : runnerImgMismatch ? (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200/80 bg-amber-50/70 px-3 py-1.5 text-[11px] text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300">
                      <span>{t('当前运行时「{runner}」需要专属镜像，与工作环境「{ws}」基础镜像不同，部署时将自动切换至对应镜像并首次重建快照。', 'Runtime "{runner}" requires a different image than environment "{ws}"; deploy will switch images and build a snapshot once.', { runner: activeTpl?.name.split(' (')[0] || f.runner, ws: f.workspace })}</span>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200/80 bg-amber-50/70 px-3 py-1.5 text-[11px] text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300">
                      <span>{t('当前配额与工作环境「{ws}」快照 {cpu} CPU / {mem} 不一致，首次部署会触发重新拉取并构建新快照。', 'Quota differs from environment "{ws}" snapshot {cpu} CPU / {mem}; first deploy will rebuild the snapshot.', { ws: f.workspace, cpu: selectedWSCPU, mem: selectedWSMem })}</span>
                      <button type="button" onClick={() => patch({ cpuLimit: selectedWSCPU, memoryLimit: selectedWSMem, resourceTier: matchTier(selectedWSCPU, selectedWSMem) })} className="shrink-0 font-semibold text-amber-900 underline hover:opacity-80 dark:text-amber-200">
                        {t('对齐环境配额', 'Match Environment')}
                      </button>
                    </div>
                  )
                )}
              </div>
            </SectionCard>
            )}
          </div>
        )}

        {tab === 'tools' && (
          <div className="space-y-4">
            {!supportsTools && !supportsApproval ? (
              <div className="rounded-xl border border-amber-200 bg-amber-50/70 p-4 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300">
                {t('当前运行时 ', 'Runtime ')}<code className="font-mono">{f.runner}</code>{t(' 为自定义脚本或镜像引擎，工具逻辑由自定义入口自行实现；写入 ', ' uses a custom script or image whose tools are self-managed; files written to ')}<code className="font-mono">/workspace/outputs</code>{t(' 的文件会自动同步至对象存储。', ' are automatically synced to object storage.')}
              </div>
            ) : (
              <SectionCard
                title={t('工具与执行策略', 'Tools & Execution Policy')}
                icon={<ShieldCheck className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />}
                extra={
                  <span className="font-mono text-[11px] text-slate-500">
                    {askRuleCount || denyRuleCount
                      ? `${t('{ask} 审批 · {deny} 拒绝', '{ask} ask · {deny} deny', { ask: askRuleCount, deny: denyRuleCount })}${offToolCount > 0 ? t(' · {off} 关闭', ' · {off} off', { off: offToolCount }) : ''}`
                      : offToolCount > 0
                        ? t('已启用 {n} / {total}', '{n} / {total} enabled', { n: f.enabledTools.length, total: ALL_TOOLS.length })
                        : t('全部放行', 'All Allow')}
                  </span>
                }
              >
                <p className="text-[11px] text-slate-500 dark:text-zinc-400">
                  {supportsTools && supportsApproval
                    ? t('统一控制每个工具的开关与执行策略；审批将在对话流实时确认并推送 approval.requested Webhook，关闭则不对模型暴露该工具。', 'Configure each tool in one place: ask pauses for inline approval and webhooks, deny blocks calls, and off hides the tool from the model.')
                    : supportsApproval
                      ? t('为每个工具独立设置放行、需审批或直接拒绝；需审批调用会在对话流实时确认并推送 approval.requested Webhook。', 'Set allow, ask, or deny per tool; ask pauses for inline chat approval and sends approval.requested webhooks.')
                      : t('控制该实例可调用的内置环境工具。', 'Choose which built-in environment tools are available to this instance.')}
                </p>
                <div className="flex flex-wrap gap-1.5">
                  <ToggleChip
                    active={(!supportsTools || f.toolPreset === 'full') && !askRuleCount && !denyRuleCount}
                    label={t('全部放行', 'All Allow')}
                    onClick={() => patch({ toolPreset: 'full', enabledTools: [...ALL_TOOLS], toolPermissions: {}, customPermRules: [] })}
                  />
                  {supportsApproval && (
                    <>
                      <ToggleChip
                        active={(!supportsTools || f.toolPreset === 'full') && askRuleCount === 1 && denyRuleCount === 0 && effectiveToolPerms.run_shell === 'ask'}
                        label={t('终端需审批', 'Ask Shell')}
                        onClick={() => patch({ toolPreset: 'full', enabledTools: [...ALL_TOOLS], toolPermissions: { run_shell: 'ask' }, customPermRules: [] })}
                      />
                      <ToggleChip
                        active={(!supportsTools || f.toolPreset === 'full') && askRuleCount === 4 && denyRuleCount === 0 && effectiveToolPerms.run_shell === 'ask' && effectiveToolPerms.write_file === 'ask' && effectiveToolPerms.edit_file === 'ask' && effectiveToolPerms.publish_artifact === 'ask'}
                        label={t('写操作需审批', 'Ask Mutating')}
                        onClick={() => patch({ toolPreset: 'full', enabledTools: [...ALL_TOOLS], toolPermissions: { run_shell: 'ask', write_file: 'ask', edit_file: 'ask', publish_artifact: 'ask' }, customPermRules: [] })}
                      />
                    </>
                  )}
                  {supportsTools ? (
                    <>
                      <ToggleChip
                        active={f.toolPreset === 'readonly' && !askRuleCount && !denyRuleCount}
                        label={t('仅只读', 'Read-only')}
                        onClick={() => patch({ toolPreset: 'readonly', enabledTools: ['read', 'glob', 'grep'], toolPermissions: {}, customPermRules: [] })}
                      />
                      <ToggleChip
                        active={f.toolPreset === 'none' && !askRuleCount && !denyRuleCount}
                        label={t('关闭全部', 'Disable All')}
                        onClick={() => patch({ toolPreset: 'none', enabledTools: [], toolPermissions: {}, customPermRules: [] })}
                      />
                    </>
                  ) : (
                    <ToggleChip
                      active={denyRuleCount === 4 && askRuleCount === 0 && effectiveToolPerms.run_shell === 'deny' && effectiveToolPerms.write_file === 'deny' && effectiveToolPerms.edit_file === 'deny' && effectiveToolPerms.publish_artifact === 'deny'}
                      label={t('禁止写与终端', 'Deny Mutating')}
                      onClick={() => patch({ toolPermissions: { run_shell: 'deny', write_file: 'deny', edit_file: 'deny', publish_artifact: 'deny' }, customPermRules: [] })}
                    />
                  )}
                </div>
                <div className="divide-y divide-slate-200/80 overflow-hidden rounded-xl border border-slate-200/90 bg-white dark:divide-zinc-800 dark:border-zinc-800 dark:bg-zinc-900">
                  {toolRows.map((row) => {
                    const canDisable = Boolean(supportsTools && row.builtinID);
                    const isOff = Boolean(canDisable && row.builtinID && !f.enabledTools.includes(row.builtinID));
                    const cur: ToolPermissionAction | 'off' = isOff ? 'off' : (supportsApproval ? (f.toolPermissions[row.id] || 'allow') : 'allow');
                    const setState = (nextState: ToolPermissionAction | 'off') => patch((prev) => {
                      let nextEnabled = prev.enabledTools;
                      if (canDisable && row.builtinID) {
                        if (nextState === 'off') {
                          nextEnabled = prev.enabledTools.filter((id) => id !== row.builtinID);
                        } else if (!prev.enabledTools.includes(row.builtinID)) {
                          nextEnabled = [...prev.enabledTools, row.builtinID];
                        }
                      }
                      const nextPerms = { ...prev.toolPermissions };
                      if (nextState === 'off' || nextState === 'allow') delete nextPerms[row.id];
                      else nextPerms[row.id] = nextState;
                      return {
                        ...(canDisable ? { enabledTools: nextEnabled, toolPreset: matchToolPreset(nextEnabled) } : {}),
                        toolPermissions: nextPerms,
                      };
                    });
                    const actions: ReadonlyArray<readonly [ToolPermissionAction | 'off', string, string]> = supportsApproval
                      ? [
                        ['allow', t('放行', 'Allow'), 'bg-white text-slate-900 shadow-2xs ring-1 ring-slate-200/90 dark:bg-zinc-800 dark:text-zinc-100 dark:ring-zinc-700'],
                        ['ask', t('审批', 'Ask'), 'bg-amber-50 text-amber-700 ring-1 ring-amber-300/80 dark:bg-amber-500/20 dark:text-amber-300 dark:ring-amber-500/40'],
                        ['deny', t('拒绝', 'Deny'), 'bg-red-50 text-red-700 ring-1 ring-red-300/80 dark:bg-red-500/20 dark:text-red-300 dark:ring-red-500/40'],
                        ...(canDisable ? [['off', t('关闭', 'Off'), 'bg-slate-200/90 text-slate-600 dark:bg-zinc-700 dark:text-zinc-200'] as const] : []),
                      ]
                      : [
                        ['allow', t('开启', 'On'), 'bg-white text-slate-900 shadow-2xs ring-1 ring-slate-200/90 dark:bg-zinc-800 dark:text-zinc-100 dark:ring-zinc-700'],
                        ['off', t('关闭', 'Off'), 'bg-slate-200/90 text-slate-600 dark:bg-zinc-700 dark:text-zinc-200'],
                      ];
                    return (
                      <div key={row.id} data-perm-tool={row.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                        <div className={`min-w-0 flex-1 ${isOff ? 'opacity-50' : ''}`}>
                          <div className="flex items-center gap-2">
                            <span className="text-xs font-medium text-slate-800 dark:text-zinc-100">{row.label}</span>
                            <code className="font-mono text-[10.5px] text-slate-400">{row.id}</code>
                          </div>
                          <p className="truncate text-[11px] text-slate-400 dark:text-zinc-500">{row.desc}</p>
                        </div>
                        <div className={`inline-flex shrink-0 items-center rounded-lg border border-slate-200/90 bg-slate-100/80 p-0.5 text-[11px] dark:border-zinc-700 dark:bg-zinc-950 ${supportsTools && supportsApproval && !canDisable ? 'mr-[46px]' : ''}`}>
                          {actions.map(([act, btnLabel, activeCls]) => (
                            <button
                              key={act}
                              type="button"
                              data-perm-action={act}
                              aria-pressed={cur === act}
                              onClick={() => setState(act)}
                              className={`w-11 rounded-md py-0.5 text-center font-medium transition ${cur === act ? activeCls : 'text-slate-500 hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200'}`}
                            >
                              {btnLabel}
                            </button>
                          ))}
                        </div>
                      </div>
                    );
                  })}
                </div>
                {supportsApproval && (
                  <div className="space-y-2 pt-1">
                    <div className="flex items-center justify-between">
                      <span className="text-[11px] font-medium text-slate-600 dark:text-zinc-400">
                        {t('自定义工具规则，支持前缀通配如 mcp_github_*', 'Custom tool rules, supports prefix wildcards like mcp_github_*')}
                      </span>
                      <button
                        type="button"
                        onClick={() => patch((prev) => ({ customPermRules: [...prev.customPermRules, { pattern: '', action: 'ask' }] }))}
                        className="text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400"
                      >
                        + {t('添加规则', 'Add Rule')}
                      </button>
                    </div>
                    {f.customPermRules.map((rule, idx) => (
                      <div key={idx} className="flex items-center gap-2">
                        <input
                          value={rule.pattern}
                          onChange={(e) => patch((prev) => ({
                            customPermRules: prev.customPermRules.map((it, i) => (i === idx ? { ...it, pattern: e.target.value } : it)),
                          }))}
                          placeholder="mcp_github_*, delete_file"
                          className={`${CLS.input} h-8 flex-1 font-mono text-xs`}
                        />
                        <Select
                          size="xs"
                          searchable={false}
                          menuMinWidth={112}
                          className="w-28"
                          value={rule.action}
                          onChange={(nextAction) => patch((prev) => ({
                            customPermRules: prev.customPermRules.map((it, i) => (i === idx ? { ...it, action: nextAction as ToolPermissionAction } : it)),
                          }))}
                          options={[
                            { value: 'allow', label: t('放行', 'Allow') },
                            { value: 'ask', label: t('审批', 'Ask') },
                            { value: 'deny', label: t('拒绝', 'Deny') },
                          ]}
                        />
                        <Btn
                          size="icon"
                          variant="ghost"
                          onClick={() => patch((prev) => ({ customPermRules: prev.customPermRules.filter((_, i) => i !== idx) }))}
                        >
                          <X className="h-3.5 w-3.5" />
                        </Btn>
                      </div>
                    ))}
                  </div>
                )}
              </SectionCard>
            )}
          </div>
        )}

        {tab === 'capabilities' && (
          <div className="space-y-4">
            <SectionCard title={<>{t('技能', 'Skills')} {supportsSkills && <span className="font-mono text-[11px] font-normal text-slate-500">{t('已选 {n} / {total}', '{n} / {total} selected', { n: f.selectedLibSkillIDs.length, total: lib.skills.length })}</span>}</>} icon={<BookOpen className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />}
              extra={supportsSkills && (
                <div className="flex items-center gap-2.5">
                  <input ref={skillZipInputRef} type="file" accept=".zip,application/zip" className="hidden" onChange={(e) => { void handleQuickUploadSkillZip(e.target.files?.[0] ?? null); e.target.value = ''; }} />
                  <Btn size="xs" variant="soft" disabled={skillZipBusy} onClick={() => skillZipInputRef.current?.click()}>
                    {skillZipBusy ? <Loader2 className="h-3 w-3 animate-spin" /> : <Upload className="h-3 w-3" />}
                    {skillZipBusy ? t('上传中...', 'Uploading...') : t('上传 .zip 挂载', 'Upload .zip')}
                  </Btn>
                  <PickerActions hasItems={lib.skills.length > 0} hasSelected={f.selectedLibSkillIDs.length > 0} onAll={() => patch({ selectedLibSkillIDs: lib.skills.map((s) => s.id) })} onClear={() => patch({ selectedLibSkillIDs: [] })} linkLabel={t('管理技能库', 'Manage Skills')} onLink={onNavigate ? () => onNavigate('skills') : undefined} />
                </div>
              )}>
              {!supportsSkills ? <p className="text-xs text-amber-700 dark:text-amber-300">{t('当前运行时 ', 'Runtime ')}<code className="font-mono">{f.runner}</code>{t(' 为自定义 CLI 引擎，不由平台自动注入 Skill。', ' is a custom CLI engine and does not receive platform-injected skills.')}</p> : (
                <>
                  {lib.skills.length > 4 && <input value={f.skillSearch} onChange={(e) => patch({ skillSearch: e.target.value })} placeholder={t('按名称或标识筛选技能...', 'Filter skills by name or slug...')} className={CLS.input} />}
                  {!lib.skills.length ? <EmptyLibBanner text={t('技能库暂无可用 Skill，可直接点右上角「上传 .zip 挂载」或前往技能库维护。', 'No skills in the library yet. Click "Upload .zip" above or open Skill Library.')} btnLabel={t('前往技能库新建', 'Open Skill Library')} onAction={onNavigate ? () => onNavigate('skills') : undefined} /> : (
                    <div className="grid max-h-44 grid-cols-1 gap-2 overflow-y-auto pr-0.5 sm:grid-cols-2">
                      {filteredSkills.map((sk) => <CheckCard key={sk.id} checked={f.selectedLibSkillIDs.includes(sk.id)} title={sk.name} code={sk.bundle_url ? `${sk.slug} · ZIP` : sk.slug} desc={sk.description} onClick={() => patch((p) => ({ selectedLibSkillIDs: toggleItem(p.selectedLibSkillIDs, sk.id) }))} />)}
                    </div>
                  )}
                  <CollapsibleToggle open={f.showInlineSkill} onToggle={() => patch((p) => ({ showInlineSkill: !p.showInlineSkill }))} label={t('附加临时内联 Skill', 'Attach Inline Skill')} badge={((f.skillName.trim() && f.skillContent.trim()) || f.extraSkills.length > 0) && <Badge tone="blue" className="ml-1">{t('已配置', 'Configured')}</Badge>}>
                    <input value={f.skillName} onChange={(e) => patch({ skillName: e.target.value })} placeholder={t('Skill 名称，例如 code-review', 'Skill name, e.g. code-review')} className={`${CLS.input} font-mono`} />
                    <textarea rows={3} value={f.skillContent} onChange={(e) => patch({ skillContent: e.target.value })} placeholder={t('SKILL.md 内容，描述该技能的适用条件与执行步骤', 'SKILL.md content describing when and how to apply this skill')} className={`${CLS.textarea} font-mono`} />
                  </CollapsibleToggle>
                </>
              )}
            </SectionCard>

            <SectionCard title={<>{t('连接器', 'Connectors')} {supportsMCP && <span className="font-mono text-[11px] font-normal text-slate-500">{t('已选 {n} / {total}', '{n} / {total} selected', { n: mcpSelectedCnt, total: lib.mcps.length })}</span>}</>} icon={<Plug className="h-3.5 w-3.5 text-violet-600 dark:text-violet-400" />}
              extra={supportsMCP && <PickerActions hasItems={lib.mcps.length > 0} hasSelected={mcpSelectedCnt > 0} onAll={() => patch((p) => ({ selectedMCPBindings: Object.fromEntries(lib.mcps.map((m) => [m.id, p.selectedMCPBindings[m.id] ?? []])) }))} onClear={() => patch({ selectedMCPBindings: {} })} linkLabel={t('管理连接器', 'Manage Connectors')} onLink={onNavigate ? () => onNavigate('mcps') : undefined} />}>
              {!supportsMCP ? <p className="text-xs text-amber-700 dark:text-amber-300">{t('当前运行时 ', 'Runtime ')}<code className="font-mono">{f.runner}</code>{t(' 暂不支持控制面连接器挂载，默认 Go、OMP 与 ACP 运行时原生支持连接器。', ' does not support control-plane connector mounting yet. Default Go, OMP, and ACP runtimes support connectors natively.')}</p> : (
                <>
                  {!lib.mcps.length ? <EmptyLibBanner text={t('尚未注册启用的连接器，请先在连接器库接入后再勾选。', 'No enabled connectors registered yet. Add one in Connectors first.')} btnLabel={t('前往连接器接入', 'Open Connectors')} variant="violet" onAction={onNavigate ? () => onNavigate('mcps') : undefined} /> : (
                    <div className="space-y-2">
                      {lib.mcps.map((m) => {
                        const on = m.id in f.selectedMCPBindings, allowed = f.selectedMCPBindings[m.id] ?? [], tools = m.cached_tools || [];
                        return (
                          <div key={m.id} className={`rounded-lg border transition ${on ? 'border-violet-600 bg-violet-50/70 ring-1 ring-violet-600 dark:border-violet-500 dark:bg-violet-500/10' : 'border-slate-200 bg-white dark:border-zinc-700 dark:bg-zinc-900'}`}>
                            <button type="button" className="flex w-full items-start justify-between gap-3 p-2.5 text-left" onClick={() => patch((p) => { const next = { ...p.selectedMCPBindings }; if (m.id in next) delete next[m.id]; else next[m.id] = []; return { selectedMCPBindings: next }; })}>
                              <div className="min-w-0 flex-1">
                                <div className="flex flex-wrap items-center gap-2"><span className="truncate text-xs font-semibold">{m.name}</span><Badge mono>{m.transport} · {t('{n} 工具', '{n} tools', { n: tools.length })}</Badge>{m.has_secret && <Badge tone="emerald">{t('密钥代理', 'Secret Proxy')}</Badge>}</div>
                                {m.description && <p className="mt-0.5 line-clamp-1 text-[11px] text-slate-500 dark:text-zinc-400">{m.description}</p>}
                              </div>
                              <span className={`mt-0.5 grid h-4 w-4 shrink-0 place-items-center rounded border ${on ? 'border-violet-600 bg-violet-600 text-white' : 'border-slate-300 bg-white dark:border-zinc-600 dark:bg-zinc-950'}`}>{on && <Check className="h-3 w-3" />}</span>
                            </button>
                            {on && tools.length > 0 && (
                              <div className="border-t border-violet-200/70 px-2.5 py-2 dark:border-violet-500/25">
                                <div className="mb-1.5 flex items-center justify-between text-[11px]">
                                  <span className="text-slate-600 dark:text-zinc-300">{t('工具授权 · ', 'Tool Access · ')}{allowed.length === 0 ? t('全部 {n} 个工具', 'All {n} tools', { n: tools.length }) : t('已选 {n} / {total}', '{n} / {total} selected', { n: allowed.length, total: tools.length })}</span>
                                  {allowed.length > 0 && <button type="button" onClick={() => patch((p) => ({ selectedMCPBindings: { ...p.selectedMCPBindings, [m.id]: [] } }))} className="text-violet-600 hover:underline dark:text-violet-400">{t('恢复全部工具', 'Allow all tools')}</button>}
                                </div>
                                <div className="flex flex-wrap gap-1.5">{tools.map((tool) => <ToggleChip key={tool.name} accent="violet" active={allowed.length === 0 || allowed.includes(tool.name)} label={tool.name} title={tool.description || tool.name} className="font-mono text-[10.5px]" onClick={() => toggleMCPTool(m, tool.name)} />)}</div>
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}
                  <CollapsibleToggle open={f.showCustomMCPJSON} onToggle={() => patch((p) => ({ showCustomMCPJSON: !p.showCustomMCPJSON }))} label={t('高级：自定义连接器 JSON', 'Advanced: Custom Connector JSON')} badge={f.mcpJSON.trim() && <Badge tone="violet" className="ml-1">{t('已配置', 'Configured')}</Badge>}>
                    <textarea rows={3} value={f.mcpJSON} onChange={(e) => patch({ mcpJSON: e.target.value })} placeholder='{"mcpServers": {...}}' className={`${CLS.textarea} font-mono`} />
                  </CollapsibleToggle>
                </>
              )}
            </SectionCard>
          </div>
        )}

        {tab === 'collab' && (
          <SectionCard>
            <label className="flex cursor-pointer items-start justify-between gap-4">
              <div className="space-y-0.5">
                <div className="flex items-center gap-2 text-xs font-semibold">
                  <Network className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" /><span>{t('Agent 团队', 'Agent Team')}</span>
                  {f.enableCollab && <Badge tone="indigo">{f.collabScope === 'selected' && f.collabAllowedAgents.length ? t('已选 {n}', '{n} selected', { n: f.collabAllowedAgents.length }) : t('允许全部', 'Allow All')}</Badge>}
                </div>
                <p className="text-[11px] text-slate-500 dark:text-zinc-400">{t('开启后可发现并委派调用其他 Agent，读写共享团队消息板。', 'Allows discovering and delegating to other Agents and reading or writing shared team boards.')}</p>
              </div>
              <input type="checkbox" checked={f.enableCollab} onChange={(e) => patch({ enableCollab: e.target.checked })} className={`mt-0.5 ${CLS.checkbox}`} />
            </label>
            {f.enableCollab && (
              <div className="space-y-3 border-t border-slate-200/80 pt-3 dark:border-zinc-800">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-medium text-slate-700 dark:text-zinc-200">{t('允许协作调用的 Agent', 'Allowed Collaboration Targets')}</span>
                  <Tabs value={f.collabScope} onChange={(collabScope) => patch({ collabScope })} items={[{ id: 'all', label: t('允许全部', 'Allow All') }, { id: 'selected', label: t('指定 Agent', 'Selected Agents') }]} />
                </div>
                {f.collabScope === 'all' ? (
                  <p className="rounded-lg border border-slate-200/80 bg-white px-3 py-2 text-xs text-slate-500 dark:border-zinc-800 dark:bg-zinc-900">{t('不限制协作目标，可发现并调用同空间下全部 Agent 及可用运行时。', 'No target restriction. Can discover and invoke all Agents and runtimes in this tenant.')}</p>
                ) : (
                  <div className="space-y-3">
                    <div className="space-y-2">
                      <div className="flex items-center justify-between text-[11px]">
                        <span className="text-slate-500">{t('同空间 Agent · 已选 {n} / {total}', 'Tenant Agents · {n} / {total} selected', { n: candTasks.filter((task) => f.collabAllowedAgents.includes(task.metadata.name)).length, total: candTasks.length })}</span>
                        <PickerActions hasItems={candTasks.length > 0} hasSelected={f.collabAllowedAgents.length > 0} onAll={() => patch((p) => ({ collabAllowedAgents: [...new Set([...p.collabAllowedAgents, ...candTasks.map((task) => task.metadata.name)])] }))} onClear={() => patch({ collabAllowedAgents: [] })} />
                      </div>
                      {!candTasks.length ? <p className="rounded-lg border border-dashed border-slate-300 bg-white px-3 py-2.5 text-xs text-slate-500 dark:border-zinc-700 dark:bg-zinc-900">{t('当前空间暂无其他 Agent，可在下方选择可按需派生的运行时。', 'No other Agents in this tenant. Select on-demand runtimes below.')}</p> : (
                        <div className="grid max-h-44 grid-cols-1 gap-2 overflow-y-auto pr-0.5 sm:grid-cols-2">
                          {candTasks.map((task) => { const tn = task.metadata.name, st = getTaskStatusInfo(task, lang); return <CheckCard key={tn} checked={f.collabAllowedAgents.includes(tn)} title={<span className="font-mono">{tn}</span>} desc={runnerDisplayName(getTaskRunner(task), lang)} meta={<Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>} onClick={() => patch((p) => ({ collabAllowedAgents: toggleItem(p.collabAllowedAgents, tn) }))} />; })}
                        </div>
                      )}
                    </div>
                    {candTpls.length > 0 && (
                      <div className="space-y-1.5 border-t border-slate-200/80 pt-2.5 dark:border-zinc-800">
                        <div className="text-[11px] font-medium text-slate-500">{t('可按需派生的运行时', 'On-demand spawnable runtimes')}</div>
                        <div className="flex flex-wrap gap-1.5">{candTpls.map((tpl) => <ToggleChip key={tpl.id} active={f.collabAllowedAgents.includes(tpl.id)} label={tpl.name.split(' (')[0]} onClick={() => patch((p) => ({ collabAllowedAgents: toggleItem(p.collabAllowedAgents, tpl.id) }))} />)}</div>
                      </div>
                    )}
                    {orphanAllowed.length > 0 && (
                      <div className="space-y-1.5 border-t border-slate-200/80 pt-2.5 dark:border-zinc-800">
                        <div className="text-[11px] font-medium text-amber-600 dark:text-amber-400">{t('已配置但当前不存在的目标，点击移除', 'Configured targets not found, click to remove')}</div>
                        <div className="flex flex-wrap gap-1.5">{orphanAllowed.map((id) => <button key={id} type="button" onClick={() => patch((p) => ({ collabAllowedAgents: toggleItem(p.collabAllowedAgents, id) }))} className="inline-flex items-center gap-1 rounded-md border border-amber-300 bg-amber-50 px-2 py-0.5 font-mono text-[11px] text-amber-700 dark:border-amber-500/40 dark:bg-amber-500/15 dark:text-amber-300">{id}<X className="h-3 w-3" /></button>)}</div>
                      </div>
                    )}
                    <p className="text-[11px] text-slate-400">{t('白名单由控制面在发现与调用环节双重校验。', 'Allowlist is enforced by the control plane during discovery and invocation.')}</p>
                  </div>
                )}
              </div>
            )}
          </SectionCard>
        )}

        {tab === 'env' && (
          <div className="space-y-4">
            <SectionCard title={t('环境变量配置集', 'Env Profiles')} extra={onNavigate && <LibLink label={t('管理环境变量库', 'Manage Env Profiles')} onClick={() => onNavigate('env-profiles')} />}>
              {!autoEnvs.length && !pickEnvs.length ? <EmptyLibBanner text={t('暂无可用环境变量配置集，可先在环境变量库统一维护脱敏变量后再直接勾选关联。', 'No env profiles available. Create secret-managed env profiles in the Env Profile Library first.')} btnLabel={t('前往环境变量库', 'Open Env Profiles')} onAction={onNavigate ? () => onNavigate('env-profiles') : undefined} /> : (
                <>
                  {autoEnvs.length > 0 && <div className="space-y-1.5"><div className="text-[11px] text-slate-500">{t('已自动注入', 'Auto-injected')}</div><div className="flex flex-wrap gap-1.5">{autoEnvs.map((p) => <Badge key={p.id} tone="emerald" title={p.entries.map((e) => e.key).join(', ')}>{p.name} · {t('{n} 项', '{n} vars', { n: p.entries.length })}</Badge>)}</div></div>}
                  {pickEnvs.length > 0 && <div className="space-y-2"><div className="text-[11px] text-slate-500">{t('按需勾选配置集', 'Optional Env Profiles')}</div><div className="grid grid-cols-1 gap-2 sm:grid-cols-2">{pickEnvs.map((p) => <CheckCard key={p.id} checked={f.selectedEnvProfileIDs.includes(p.id)} title={p.name} desc={t('{n} 项变量', '{n} variables', { n: p.entries.length })} onClick={() => patch((prev) => ({ selectedEnvProfileIDs: toggleItem(prev.selectedEnvProfileIDs, p.id) }))} />)}</div></div>}
                </>
              )}
            </SectionCard>
            <div className={CLS.card}>
              <button type="button" onClick={() => patch((p) => ({ showAdvancedEnv: !p.showAdvancedEnv }))} className="flex w-full items-center justify-between px-3.5 py-2.5 text-xs font-medium text-slate-600 hover:text-slate-900 dark:text-zinc-400">
                <span className="inline-flex items-center gap-1.5">{f.showAdvancedEnv ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}{t('高级：附加环境变量', 'Advanced: Additional Env Vars')}</span>
                {manualEnvCnt > 0 && <Badge tone="blue" mono>{t('{n} 项', '{n} vars', { n: manualEnvCnt })}</Badge>}
              </button>
              {f.showAdvancedEnv && (
                <div className="space-y-3 border-t border-slate-200 p-3.5 dark:border-zinc-800">
                  <Field label={t('附加环境变量，每行 KEY=VALUE', 'Additional Env Vars, KEY=VALUE per line')}><textarea rows={3} value={f.extraEnvText} onChange={(e) => patch({ extraEnvText: e.target.value })} placeholder={'ENV_NAME=prod\nLOG_LEVEL=debug'} className={`${CLS.textarea} font-mono`} /></Field>
                </div>
              )}
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
}

const EndpointStrip = ({ label, url, tone = 'slate', btnLabel, onCopy }: { label: string; url: string; tone?: 'slate' | 'blue'; btnLabel?: string; onCopy: (t: string) => void }) => {
  const { t } = useI18n();
  return (
    <div className={`flex items-center justify-between gap-2 rounded-lg border px-3 py-2 font-mono text-xs ${tone === 'blue' ? 'border-blue-200/80 bg-blue-50/70 dark:border-blue-500/30 dark:bg-blue-500/10' : 'border-slate-200 bg-slate-50 dark:border-zinc-800 dark:bg-zinc-950'}`}>
      <div className="truncate"><span className={`mr-2 font-bold ${tone === 'blue' ? 'text-emerald-600 dark:text-emerald-400' : 'text-blue-600 dark:text-blue-400'}`}>{label}</span><span>{url}</span></div>
      <Btn size="xs" variant={tone === 'blue' ? 'soft' : 'secondary'} onClick={() => onCopy(url)}>{btnLabel ?? t('复制地址', 'Copy URL')}</Btn>
    </div>
  );
};

/* --- 2. API Integration Modals --- */
export function IntegrateModal({ taskName, onClose, onOpenDebug, onCopy }: { taskName: string | null; onClose: () => void; onOpenDebug: (name: string) => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<'invoke' | 'async' | 'chat' | 'a2a' | 'life'>('invoke');
  const [lang, setLang] = useState<CodeLang>('curl');
  const n = taskName || 'my-agent-1', tenant = getActiveTenant() || 'default', base = `${window.location.origin}${APP_BASE}`;
  const endpoint = mode === 'invoke' || mode === 'async' ? `${FULL_RPC_BASE}/agent.invoke` : mode === 'chat' ? `${FULL_RPC_BASE}/agent.invokeStream` : mode === 'a2a' ? `${base}/a2a/${tenant}/${n}` : `${FULL_RPC_BASE}/agent.create`;
  return (
    <Modal open={Boolean(taskName)} title={`API · ${n}`} wide onClose={onClose} footer={<><Btn onClick={() => { onClose(); onOpenDebug(n); }}>{t('发送消息', 'Send Message')}</Btn><Btn variant="primary" onClick={onClose}>{t('完成', 'Done')}</Btn></>}>
      <div className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Tabs value={mode} onChange={setMode} items={[{ id: 'invoke', label: t('同步调用', 'Sync Invoke') }, { id: 'async', label: t('异步+回调', 'Async + Webhook') }, { id: 'chat', label: t('流式调用', 'Streaming') }, { id: 'a2a', label: 'A2A' }, { id: 'life', label: t('生命周期', 'Lifecycle') }]} />
          <Tabs value={lang} onChange={setLang} items={[{ id: 'curl', label: 'cURL' }, { id: 'go', label: 'Go' }, { id: 'py', label: 'Python' }]} />
        </div>
        {mode === 'a2a' && <EndpointStrip label="CARD" url={`${base}/a2a/${tenant}/${n}/.well-known/agent-card.json`} tone="blue" btnLabel={t('复制 Card URL', 'Copy Card URL')} onCopy={onCopy} />}
        <EndpointStrip label={mode === 'a2a' ? 'A2A' : 'RPC'} url={endpoint} onCopy={onCopy} />
        <CodeBox code={buildAgentSnippet(mode, lang, { taskName: n, tenant })} lang={lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : 'go'} onCopy={onCopy} />
      </div>
    </Modal>
  );
}

export function TeamIntegrateModal({ team, onClose, onCopy }: { team: AgentTeam | null; onClose: () => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<'run' | 'stream' | 'board'>('run');
  const [lang, setLang] = useState<CodeLang>('curl');
  const id = team?.id || 'my-team', leaderTask = team?.leader_task || `team-${id}-leader`;
  const endpoint = mode === 'run' ? `${FULL_RPC_BASE}/team.run` : mode === 'stream' ? `${FULL_RPC_BASE}/agent.invokeStream` : `${FULL_RPC_BASE}/team.listBoard`;
  return (
    <Modal open={Boolean(team)} wide title={`API · ${team?.name || id}`} onClose={onClose} footer={<Btn variant="primary" onClick={onClose}>{t('完成', 'Done')}</Btn>}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Tabs value={mode} onChange={setMode} items={[{ id: 'run', label: t('同步运行', 'Sync Run') }, { id: 'stream', label: t('流式调用', 'Streaming') }, { id: 'board', label: t('消息板', 'Message Board') }]} />
          {mode !== 'board' && <Tabs value={lang} onChange={setLang} items={[{ id: 'curl', label: 'cURL' }, { id: 'py', label: 'Python' }, { id: 'go', label: 'Go' }]} />}
        </div>
        <EndpointStrip label="RPC" url={endpoint} onCopy={onCopy} />
        <CodeBox code={buildTeamSnippet(mode, lang, { teamID: id, leaderTask })} lang={mode === 'board' || lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : 'go'} onCopy={onCopy} />
      </div>
    </Modal>
  );
}

/* --- 3. Register Custom Agent Modal --- */
const buildStarterPython = (t: TranslateFn) => `#!/usr/bin/env python3
import json, os
from pathlib import Path
from urllib.request import Request, urlopen

def emit(ev): print(json.dumps(ev, ensure_ascii=False), flush=True)
prompt = os.environ.get("AGENT_PROMPT", "").strip()
base_url = os.environ.get("AI_BASE_URL", "https://api.openai.com/v1").rstrip("/")
model, api_key = os.environ.get("AI_MODEL", "gpt-4o-mini"), os.environ.get("OPENAI_API_KEY", "placeholder")
emit({"type": "thinking", "content": f"${t('正在通过 AX 网关调用 {model} 处理任务...', 'Calling {model} via AX Gateway...')}"})
req = Request(f"{base_url}/chat/completions", data=json.dumps({"model": model, "messages": [{"role": "user", "content": prompt}]}).encode(), headers={"Content-Type": "application/json", "Authorization": f"Bearer {api_key}"})
with urlopen(req, timeout=120) as resp: answer = json.load(resp)["choices"][0]["message"]["content"]
out = Path("/workspace/outputs"); out.mkdir(parents=True, exist_ok=True)
(out / "custom-result.md").write_text(f"# Agent Output\\n\\n{answer}\\n", encoding="utf-8")
emit({"type": "delta", "content": answer})
`;

export function RegisterTemplateModal({ open, onClose, onOpenSpec, onNavigate, onRegistered, onNotify }: {
  open: boolean; onClose: () => void; onOpenSpec: () => void;
  onNavigate?: (target: 'skills' | 'mcps') => void; onRegistered: () => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const [f, setF] = useState(() => ({
    mode: 'script' as 'script' | 'image' | 'acp' | 'omp-pi', baseRunner: 'builtin-react' as 'builtin-react' | 'omp' | 'pi',
    id: '', name: '', desc: '', image: '', cmd: 'python3 /workspace/agent.py', filePath: 'agent.py', fileContent: buildStarterPython(t),
    selectedSkillIDs: [] as string[], selectedMCPIDs: [] as string[], showCustomMCP: false, showCustomSkills: false, showAdv: false,
    mcpJSON: '', systemPrompt: '', skills: [{ name: '', content: '' }] as TemplateSkill[],
  }));
  const [lib, setLib] = useState<{ skills: SkillItem[]; mcps: MCPServerItem[] }>({ skills: [], mcps: [] });
  const [saving, setSaving] = useState(false);
  const patch = (p: Partial<typeof f> | ((prev: typeof f) => Partial<typeof f>)) => setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) }));

  useEffect(() => {
    if (!open) return;
    setF((prev) => ({ ...prev, showAdv: false }));
    Promise.all([hubAPI.listSkills().catch(() => ({ skills: [] })), hubAPI.listMCPServers().catch(() => ({ mcp_servers: [] }))])
      .then(([s, m]) => setLib({ skills: s.skills || [], mcps: (m.mcp_servers || []).filter((x) => x.enabled) }));
  }, [open]);

  const handleSubmit = async () => {
    if (!f.name.trim() && !f.id.trim()) return onNotify(t('请填写运行时名称', 'Please enter a runtime name'), 'err');
    if (f.mode !== 'omp-pi' && !f.cmd.trim()) return onNotify(t('请填写启动命令', 'Please enter a startup command'), 'err');
    const cleanSkills = f.skills.map((s) => ({ name: s.name.trim(), content: s.content.trim() })).filter((s) => s.name || s.content);
    const hasCaps = f.mode === 'omp-pi' || f.mode === 'acp';
    const supportsMCP = f.mode === 'acp' || f.baseRunner === 'builtin-react' || f.baseRunner === 'omp';
    setSaving(true);
    try {
      const created = await hubAPI.registerTemplate({
        ...(f.id.trim() ? { id: f.id.trim() } : {}),
        name: f.name.trim() || f.id.trim(), description: f.desc.trim(),
        base_runner: f.mode === 'omp-pi' ? f.baseRunner : f.mode === 'acp' ? 'acp' : 'cli-json', command: f.mode === 'omp-pi' ? '' : f.cmd.trim(),
        image: f.mode !== 'script' ? f.image.trim() : '', files: f.mode === 'script' ? [{ path: f.filePath.trim() || 'agent.py', content: f.fileContent }] : [],
        ...(hasCaps && supportsMCP && f.selectedMCPIDs.length ? { mcp_bindings: f.selectedMCPIDs.map((mcp_id) => ({ mcp_id })) } : {}),
        ...(hasCaps && supportsMCP && f.mcpJSON.trim() ? { mcp_json: f.mcpJSON.trim() } : {}),
        ...(hasCaps && f.selectedSkillIDs.length ? { skill_ids: f.selectedSkillIDs } : {}),
        ...(hasCaps && cleanSkills.length ? { skills: cleanSkills } : {}),
        ...(hasCaps && f.systemPrompt.trim() ? { system_prompt: f.systemPrompt.trim() } : {}),
      });
      onNotify(t('自定义运行时 {name} 已注册', 'Registered custom runtime {name}', { name: created?.name || created?.id || f.name.trim() }), 'ok'); onRegistered(); onClose();
    } catch (err) { onNotify(t('注册失败: {err}', 'Registration failed: {err}', { err: (err as Error).message }), 'err'); } finally { setSaving(false); }
  };

  return (
    <Modal open={open} title={t('注册运行时', 'Register Runtime')} wide onClose={onClose} footer={<><Btn onClick={onOpenSpec}>{t('开发规范', 'Dev Spec')}</Btn><Btn onClick={onClose}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={saving} onClick={() => void handleSubmit()}>{saving ? t('注册中...', 'Registering...') : t('注册', 'Register')}</Btn></>}>
      <div className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Tabs value={f.mode} onChange={(m) => patch({ mode: m, ...(m === 'script' ? { cmd: 'python3 /workspace/agent.py' } : m === 'image' ? { cmd: '/usr/local/bin/my-agent' } : m === 'acp' ? { cmd: 'opencode acp' } : {}) })} items={[{ id: 'script', label: t('脚本', 'Script') }, { id: 'image', label: t('镜像', 'Image') }, { id: 'acp', label: t('ACP 协议', 'ACP Protocol') }, { id: 'omp-pi', label: t('基于内置引擎', 'Built-in Engine') }]} />
          {f.mode === 'script' && <Btn variant="soft" size="xs" onClick={() => patch({ fileContent: buildStarterPython(t) })}>{t('重置示例', 'Reset Example')}</Btn>}
        </div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label={t('名称 *', 'Name *')}><input value={f.name} onChange={(e) => patch({ name: e.target.value })} placeholder={f.mode === 'acp' ? 'OpenCode ACP' : t('例如：周报助手', 'e.g. Report Helper')} className={CLS.input} /></Field>
          <Field label={t('描述', 'Description')}><input value={f.desc} onChange={(e) => patch({ desc: e.target.value })} placeholder={t('可选', 'Optional')} className={CLS.input} /></Field>
        </div>
        {f.mode !== 'script' && <Field label={f.mode === 'omp-pi' ? t('镜像地址，留空使用引擎默认镜像', 'Image URL, leave blank for engine default') : t('镜像地址', 'Image URL')}><input value={f.image} onChange={(e) => patch({ image: e.target.value })} placeholder="ghcr.io/example/opencode:v1" className={`${CLS.input} font-mono`} /></Field>}
        {f.mode !== 'omp-pi' && <Field label={f.mode === 'acp' ? t('ACP 启动命令', 'ACP Command') : t('启动命令', 'Startup Command')}><input value={f.cmd} onChange={(e) => patch({ cmd: e.target.value })} placeholder={f.mode === 'acp' ? 'opencode acp' : ''} className={`${CLS.input} font-mono`} /></Field>}
        {(f.mode === 'omp-pi' || f.mode === 'acp') && (
          <div className="space-y-3">
            {f.mode === 'omp-pi' && <Field label={t('底层引擎', 'Base Engine')}><Tabs value={f.baseRunner} onChange={(baseRunner) => patch({ baseRunner })} items={[{ id: 'builtin-react', label: t('默认运行时', 'Default Runtime') }, { id: 'omp', label: 'OMP' }, { id: 'pi', label: 'Pi' }]} /></Field>}
            {(f.mode === 'acp' || f.baseRunner === 'builtin-react' || f.baseRunner === 'omp') && (
              <SectionCard title={t('绑定连接器 · 已选 {n}', 'Bind Connectors · {n} selected', { n: f.selectedMCPIDs.length })} extra={<div className="flex items-center gap-2 text-[11px]">{onNavigate && <LibLink label={t('管理连接器', 'Manage Connectors')} onClick={() => onNavigate('mcps')} />}<button type="button" onClick={() => patch((p) => ({ showCustomMCP: !p.showCustomMCP }))} className="text-slate-500 hover:underline">{f.showCustomMCP ? t('收起自定义 JSON', 'Hide Custom JSON') : t('自定义 JSON', 'Custom JSON')}</button></div>}>
                {!lib.mcps.length ? <p className="text-xs text-slate-500">{t('暂无已启用的连接器，可前往连接器接入后再勾选。', 'No enabled connectors. Add them in Connectors first.')}</p> : <div className="flex flex-wrap gap-1.5">{lib.mcps.map((m) => <ToggleChip key={m.id} accent="violet" active={f.selectedMCPIDs.includes(m.id)} label={m.name} onClick={() => patch((p) => ({ selectedMCPIDs: toggleItem(p.selectedMCPIDs, m.id) }))} />)}</div>}
                {f.showCustomMCP && <textarea rows={4} value={f.mcpJSON} onChange={(e) => patch({ mcpJSON: e.target.value })} placeholder='{"mcpServers": {...}}' className={`${CLS.textarea} font-mono`} />}
              </SectionCard>
            )}
            <SectionCard title={t('绑定技能库 Skill · 已选 {n}', 'Bind Library Skills · {n} selected', { n: f.selectedSkillIDs.length })} extra={<div className="flex items-center gap-2 text-[11px]">{onNavigate && <LibLink label={t('管理技能库', 'Manage Skills')} onClick={() => onNavigate('skills')} />}<button type="button" onClick={() => patch((p) => ({ showCustomSkills: !p.showCustomSkills }))} className="text-slate-500 hover:underline">{f.showCustomSkills ? t('收起内联 Skill', 'Hide Inline Skills') : t('内联 Skill', 'Inline Skills')}</button></div>}>
              {!lib.skills.length ? <p className="text-xs text-slate-500">{t('暂无技能库 Skill，可前往技能库新建后再勾选。', 'No skills in library. Create them in the Skill Library first.')}</p> : <div className="flex flex-wrap gap-1.5">{lib.skills.map((sk) => <ToggleChip key={sk.id} active={f.selectedSkillIDs.includes(sk.id)} label={sk.name} onClick={() => patch((p) => ({ selectedSkillIDs: toggleItem(p.selectedSkillIDs, sk.id) }))} />)}</div>}
              {f.showCustomSkills && (
                <div className="space-y-2 pt-1">
                  <div className="flex justify-end"><Btn size="xs" onClick={() => patch((p) => ({ skills: [...p.skills, { name: '', content: '' }] }))}>{t('+ 添加 Skill', '+ Add Skill')}</Btn></div>
                  {f.skills.map((sk, idx) => (
                    <div key={idx} className="space-y-1.5 rounded-lg border border-slate-200 bg-white p-2.5 dark:border-zinc-800 dark:bg-zinc-900">
                      <div className="flex items-center gap-2">
                        <input value={sk.name} onChange={(e) => patch((p) => ({ skills: p.skills.map((x, i) => (i === idx ? { ...x, name: e.target.value } : x)) }))} placeholder={t('Skill 名称', 'Skill name')} className={`${CLS.input} font-mono`} />
                        {f.skills.length > 1 && <button type="button" onClick={() => patch((p) => ({ skills: p.skills.filter((_, i) => i !== idx) }))} className="text-xs text-red-500 hover:underline">{t('移除', 'Remove')}</button>}
                      </div>
                      <textarea rows={3} value={sk.content} onChange={(e) => patch((p) => ({ skills: p.skills.map((x, i) => (i === idx ? { ...x, content: e.target.value } : x)) }))} placeholder={t('SKILL.md 内容', 'SKILL.md content')} className={`${CLS.textarea} font-mono`} />
                    </div>
                  ))}
                </div>
              )}
            </SectionCard>
          </div>
        )}
        {f.mode === 'script' && (
          <textarea rows={10} value={f.fileContent} onChange={(e) => patch({ fileContent: e.target.value })} className={`${CLS.textarea} bg-slate-50 font-mono`} />
        )}
        <AdvancedSection open={f.showAdv} onToggle={() => patch((p) => ({ showAdv: !p.showAdv }))} label={t('高级设置', 'Advanced')}>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('运行时 ID', 'Runtime ID')}><input value={f.id} onChange={(e) => patch({ id: e.target.value })} placeholder={t('留空自动生成', 'Auto-generated if blank')} className={`${CLS.input} font-mono`} /></Field>
            {f.mode === 'script' && <Field label={t('脚本路径', 'Script Path')}><input value={f.filePath} onChange={(e) => patch({ filePath: e.target.value })} className={`${CLS.input} font-mono`} /></Field>}
          </div>
          {(f.mode === 'omp-pi' || f.mode === 'acp') && (
            <Field label={t('系统提示词', 'System Prompt')}><textarea rows={6} value={f.systemPrompt} onChange={(e) => patch({ systemPrompt: e.target.value })} placeholder={t('可选', 'Optional')} className={`${CLS.textarea} min-h-[140px] resize-y leading-relaxed`} /></Field>
          )}
        </AdvancedSection>
      </div>
    </Modal>
  );
}

/* --- 4 & 5. Spec & Artifact Preview Modals --- */
export function SpecModal({ open, onClose, onOpenRegister, onCopy }: { open: boolean; onClose: () => void; onOpenRegister: () => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [md, setMd] = useState('');
  const [loadErr, setLoadErr] = useState('');
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    if (!open) return;
    setLoading(true);
    setLoadErr('');
    hubAPI.getSpec().then((r) => setMd(r.markdown)).catch((e) => setLoadErr((e as Error).message)).finally(() => setLoading(false));
  }, [open]);
  const displayMd = loadErr ? t('加载失败: {err}', 'Failed to load: {err}', { err: loadErr }) : md;
  return (
    <Modal open={open} title={t('开发规范', 'Runtime Dev Spec')} wide onClose={onClose} footer={<><Btn onClick={() => { onClose(); onOpenRegister(); }}>{t('注册运行时', 'Register Runtime')}</Btn><Btn variant="primary" onClick={onClose}>{t('关闭', 'Close')}</Btn></>}>
      <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-zinc-800 dark:bg-zinc-950">{loading ? <Spinner /> : <MarkdownView content={displayMd} onCopy={onCopy} />}</div>
    </Modal>
  );
}

export function ArtifactPreviewModal({ target, onClose, onCopy }: { target: { key: string; filename: string; downloadPath: string } | null; onClose: () => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [content, setContent] = useState('');
  const [blobURL, setBlobURL] = useState('');
  const [loadErr, setLoadErr] = useState('');
  const [loading, setLoading] = useState(false);
  const [mode, setMode] = useState<'render' | 'raw'>('render');
  const isMd = Boolean(target && /\.md$/i.test(target.filename));
  const isImage = Boolean(target && /\.(png|jpe?g|webp|gif)$/i.test(target.filename));
  const isPDF = Boolean(target && /\.pdf$/i.test(target.filename));
  useEffect(() => {
    if (!target) return;
    let alive = true;
    let createdURL = '';
    setMode(/\.md$/i.test(target.filename) ? 'render' : 'raw');
    setLoading(true);
    setLoadErr('');
    setContent('');
    setBlobURL('');
    if (/\.(png|jpe?g|webp|gif|pdf)$/i.test(target.filename)) {
      hubAPI.fetchArtifactBlob(target.key)
        .then(({ blob }) => {
          if (!alive) return;
          createdURL = URL.createObjectURL(blob);
          setBlobURL(createdURL);
        })
        .catch((e) => { if (alive) setLoadErr((e as Error).message); })
        .finally(() => { if (alive) setLoading(false); });
    } else {
      hubAPI.fetchArtifactText(target.key)
        .then((txt) => { if (alive) setContent(txt); })
        .catch((e) => { if (alive) setLoadErr((e as Error).message); })
        .finally(() => { if (alive) setLoading(false); });
    }
    return () => {
      alive = false;
      if (createdURL) URL.revokeObjectURL(createdURL);
    };
  }, [target]);
  const displayContent = loadErr ? t('加载失败: {err}', 'Failed to load: {err}', { err: loadErr }) : content;
  return (
    <Modal open={Boolean(target)} title={target?.filename || t('产物预览', 'Artifact Preview')} wide onClose={onClose}
      headerExtra={isMd ? <Tabs value={mode} onChange={setMode} items={[{ id: 'render', label: t('渲染视图', 'Rendered') }, { id: 'raw', label: t('源码', 'Raw') }]} /> : undefined}
      footer={target && (<>{!isImage && !isPDF && <Btn onClick={() => onCopy(displayContent)}><Copy className="h-3.5 w-3.5" /> {t('复制内容', 'Copy Content')}</Btn>}<a href={artifactDownloadURL(target.downloadPath)} download className="inline-flex items-center gap-1.5 rounded-lg bg-blue-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-blue-700"><Download className="h-3.5 w-3.5" /> {t('下载文件', 'Download')}</a></>)}>
      <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-zinc-800 dark:bg-zinc-950">
        {loading ? <Spinner /> : loadErr ? (
          <pre className="whitespace-pre-wrap break-words font-mono text-[12.5px] leading-relaxed text-red-600 dark:text-red-400">{displayContent}</pre>
        ) : isImage && blobURL ? (
          <div className="flex justify-center"><img src={blobURL} alt={target?.filename || ''} className="max-h-[70vh] max-w-full rounded-lg object-contain" /></div>
        ) : isPDF && blobURL ? (
          <iframe src={blobURL} title={target?.filename || 'PDF'} className="h-[72vh] w-full rounded-lg border border-slate-200 bg-white dark:border-zinc-800" />
        ) : mode === 'render' && isMd ? (
          <MarkdownView content={displayContent} onCopy={onCopy} />
        ) : (
          <pre className="whitespace-pre-wrap break-words font-mono text-[12.5px] leading-relaxed text-slate-900 dark:text-zinc-100">{displayContent}</pre>
        )}
      </div>
    </Modal>
  );
}
