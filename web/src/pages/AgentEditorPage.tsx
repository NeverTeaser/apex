import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft, ArrowUpRight, BookOpen, Check, ChevronDown, ChevronRight, Cpu,
  FileText, Globe, Loader2, Network, Plug, SlidersHorizontal, Upload, Wrench, X,
} from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import {
  Badge, Btn, CheckCard, Checkbox, CLS, Field, GatewaySelect, PageHeader,
  Select, Tabs, ToggleChip, toggleItem,
} from '../components/ui';
import {
  ALL_TOOLS, buildEffectiveToolPermissions, hydrateTaskBase, hydrateTaskCaps,
  makeDefaultForm, matchTier, matchToolPreset, RESOURCE_TIERS, type AgentForm,
} from '../lib/agentForm';
import { hubAPI } from '../lib/api';
import { getTaskRunner, getTaskStatusInfo, runnerDisplayName } from '../lib/format';
import { localizeTemplate, useI18n } from '../lib/i18n';
import type {
  AXGateway, AXTask, AXWorkspace, AgentTemplate, EnvProfile,
  MCPBinding, MCPServerItem, ModelConfig, SkillItem, ToolPermissionAction,
} from '../types/api';

type StarterID = 'blank' | 'assistant' | 'engineer' | 'analyst';

const LibLink = ({ label, onClick }: { label: string; onClick: () => void }) => (
  <button type="button" onClick={onClick} className="inline-flex items-center gap-0.5 text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400">
    {label}<ArrowUpRight className="h-3 w-3" />
  </button>
);

function formatSpecChip(cpu: string, mem: string) {
  const c = cpu.trim();
  return `${c.endsWith('m') ? c : `${c}C`}/${mem.trim()}`;
}

export function AgentEditorPage({
  presetRunner, presetWorkspace, lockRunner = false, recreateTask, editTaskName, loadingTasks = false,
  isDeveloper = true, existingTasks = [], templates, models, gateways, workspaces,
  defaultGateway = 'platform-ai-gw', defaultModel, defaultTaskCPU = '500m', defaultTaskMemory = '1Gi',
  onBack, onNavigate, onCreated, onNotify,
}: {
  presetRunner?: string; presetWorkspace?: string; lockRunner?: boolean;
  recreateTask?: AXTask | null; editTaskName?: string; loadingTasks?: boolean;
  isDeveloper?: boolean; existingTasks?: AXTask[]; templates: AgentTemplate[];
  models: ModelConfig[]; gateways: AXGateway[]; workspaces: AXWorkspace[];
  defaultGateway?: string; defaultModel: string; defaultTaskCPU?: string; defaultTaskMemory?: string;
  onBack: () => void;
  onNavigate?: (target: 'skills' | 'mcps' | 'env-profiles') => void;
  onCreated: (name: string, recreated: boolean) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const confirm = useConfirm();
  const [f, setF] = useState<AgentForm>(() => makeDefaultForm(defaultGateway, defaultModel, defaultTaskCPU, defaultTaskMemory));
  const [lib, setLib] = useState<{ skills: SkillItem[]; mcps: MCPServerItem[]; envs: EnvProfile[] }>({ skills: [], mcps: [], envs: [] });
  const [starter, setStarter] = useState<StarterID>('blank');
  const [openTools, setOpenTools] = useState(false);
  const [openCollab, setOpenCollab] = useState(false);
  const [openAdvanced, setOpenAdvanced] = useState(false);
  const [expandedMCPToolsID, setExpandedMCPToolsID] = useState<string | null>(null);
  const [deploy, setDeploy] = useState({ active: false, pct: 0, sec: 0 });
  const [skillZipBusy, setSkillZipBusy] = useState(false);

  const skillZipInputRef = useRef<HTMLInputElement | null>(null);
  const nameInputRef = useRef<HTMLInputElement | null>(null);
  const initialSnapshotRef = useRef<string>('');
  const hydratedKeyRef = useRef<string>('');
  const capsHydratedForRef = useRef<string>('');
  const abortRef = useRef<AbortController | null>(null);
  const timerRef = useRef<number | null>(null);
  const seqRef = useRef(0);

  const targetTask = recreateTask ?? (editTaskName ? existingTasks.find((item) => item.metadata.name === editTaskName) ?? null : null);
  const isRecreate = Boolean(targetTask || editTaskName);
  const patch = useCallback(
    (p: Partial<AgentForm> | ((prev: AgentForm) => Partial<AgentForm>)) =>
      setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) })),
    [],
  );

  const cancelSubmit = useCallback(() => {
    seqRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    if (timerRef.current !== null) { window.clearInterval(timerRef.current); timerRef.current = null; }
    setDeploy({ active: false, pct: 0, sec: 0 });
  }, []);

  useEffect(() => () => cancelSubmit(), [cancelSubmit]);

  useEffect(() => {
    let alive = true;
    Promise.all([
      hubAPI.listSkills().catch(() => ({ skills: [] })),
      hubAPI.listMCPServers().catch(() => ({ mcp_servers: [] })),
      hubAPI.listEnvProfiles().catch(() => ({ env_profiles: [] })),
    ]).then(([skRes, mcpRes, envRes]) => {
      if (!alive) return;
      setLib({
        skills: skRes.skills || [],
        mcps: (mcpRes.mcp_servers || []).filter((m) => m.enabled),
        envs: (envRes.env_profiles || []).filter((p) => p.enabled),
      });
    });
    return () => { alive = false; };
  }, []);

  const hydrationKey = targetTask
    ? `edit:${targetTask.metadata.name}:${targetTask.metadata.id || targetTask.metadata.createTime || ''}`
    : editTaskName
      ? `edit-pending:${editTaskName}`
      : `new:${presetRunner || ''}:${presetWorkspace || ''}:${lockRunner ? '1' : '0'}`;

  useEffect(() => {
    if (hydratedKeyRef.current === hydrationKey) return;
    if (editTaskName && !targetTask) return;
    hydratedKeyRef.current = hydrationKey;
    capsHydratedForRef.current = '';
    cancelSubmit();
    setOpenTools(false);
    setOpenCollab(false);
    setOpenAdvanced(false);
    setExpandedMCPToolsID(null);
    if (targetTask) {
      const hydrated = hydrateTaskBase(targetTask, models, {
        gw: defaultGateway, model: defaultModel, cpu: defaultTaskCPU, mem: defaultTaskMemory,
      });
      setF(hydrated);
      initialSnapshotRef.current = JSON.stringify(hydrated);
      return;
    }
    const initRunner = presetRunner || 'builtin-react';
    const defMC = models.find((m) => m.is_default) || models[0];
    const fallbackGW = gateways.some((g) => g.metadata.name === defaultGateway) ? defaultGateway : (gateways[0]?.metadata.name || defaultGateway);
    const initWS = presetWorkspace || '';
    const initWSObj = initWS ? workspaces.find((w) => w.metadata.name === initWS) : undefined;
    const initCPU = initWSObj?.spec?.profile?.resources?.limits?.cpu?.trim() || defaultTaskCPU;
    const initMem = initWSObj?.spec?.profile?.resources?.limits?.memory?.trim() || defaultTaskMemory;
    const nextForm: AgentForm = {
      ...makeDefaultForm(defMC?.gateway_name || fallbackGW, defMC?.model_id || defaultModel, initCPU, initMem),
      runner: initRunner,
      modelConfigID: defMC?.id || '',
      workspace: initWS,
      name: `${initRunner === 'builtin-react' ? 'agent' : initRunner.slice(0, 12)}-${Math.floor((Date.now() / 1000) % 10000)}`,
    };
    setF(nextForm);
    setStarter('blank');
    initialSnapshotRef.current = JSON.stringify(nextForm);
  }, [
    hydrationKey, targetTask, editTaskName, presetRunner, presetWorkspace, lockRunner,
    models, gateways, workspaces, defaultGateway, defaultModel, defaultTaskCPU, defaultTaskMemory, cancelSubmit,
  ]);

  useEffect(() => {
    if (isRecreate || !models.length) return;
    const defMC = models.find((m) => m.is_default) || models[0];
    if (!defMC) return;
    setF((prev) => {
      if (prev.modelConfigID) return prev;
      const wasClean = !initialSnapshotRef.current || JSON.stringify(prev) === initialSnapshotRef.current;
      const merged = {
        ...prev,
        modelConfigID: defMC.id,
        model: defMC.model_id,
        ...(defMC.gateway_name ? { gateway: defMC.gateway_name } : {}),
      };
      if (wasClean) initialSnapshotRef.current = JSON.stringify(merged);
      return merged;
    });
  }, [isRecreate, models]);

  useEffect(() => {
    if (!targetTask || (!lib.skills.length && !lib.mcps.length)) return;
    const key = `${targetTask.metadata.name}:${lib.skills.length}:${lib.mcps.length}`;
    if (capsHydratedForRef.current === key) return;
    capsHydratedForRef.current = key;
    const capPatch = hydrateTaskCaps(targetTask, lib.skills, lib.mcps);
    setF((prev) => {
      const wasClean = !initialSnapshotRef.current || JSON.stringify(prev) === initialSnapshotRef.current;
      const merged = { ...prev, ...capPatch };
      if (wasClean) initialSnapshotRef.current = JSON.stringify(merged);
      return merged;
    });
  }, [targetTask, lib.skills, lib.mcps]);

  const isFormDirty = Boolean(initialSnapshotRef.current) && JSON.stringify(f) !== initialSnapshotRef.current;

  const handleLeave = async () => {
    if (isFormDirty && !deploy.active) {
      const ok = await confirm({
        title: t('放弃未保存的配置', 'Discard Unsaved Changes'),
        description: t('离开后当前填写的 Agent 配置将不会保存。', 'Your unsaved Agent configuration will be discarded.'),
        confirmText: t('放弃并返回', 'Discard & Leave'),
        cancelText: t('继续编辑', 'Keep Editing'),
        danger: true,
      });
      if (!ok) return;
    }
    cancelSubmit();
    onBack();
  };

  const localizedTemplates = useMemo(() => templates.map((tpl) => localizeTemplate(tpl, lang)), [templates, lang]);
  const defaultTpls = useMemo(() => localizedTemplates.filter((tpl) => !tpl.developer_only), [localizedTemplates]);
  const devTpls = useMemo(() => (isDeveloper ? localizedTemplates.filter((tpl) => tpl.developer_only) : []), [isDeveloper, localizedTemplates]);
  const allRuntimes = useMemo(() => [...defaultTpls, ...devTpls], [defaultTpls, devTpls]);
  const activeTpl = useMemo(() => localizedTemplates.find((tpl) => tpl.id === f.runner), [localizedTemplates, f.runner]);
  const baseRunner = activeTpl?.base_runner || f.runner;

  const supportsTools = ['builtin-react', 'omp', 'pi'].includes(baseRunner);
  const supportsApproval = ['builtin-react', 'acp', 'omp'].includes(baseRunner);
  const supportsSkills = ['builtin-react', 'omp', 'pi', 'acp'].includes(baseRunner);
  const supportsMCP = ['builtin-react', 'omp', 'acp'].includes(baseRunner);

  const effectiveToolPerms = useMemo(() => (supportsApproval ? buildEffectiveToolPermissions(f) : {}), [supportsApproval, f]);
  const permRuleEntries = Object.entries(effectiveToolPerms);
  const askRuleCount = permRuleEntries.filter(([, a]) => a === 'ask').length;
  const denyRuleCount = permRuleEntries.filter(([, a]) => a === 'deny').length;
  const offToolCount = supportsTools ? ALL_TOOLS.length - f.enabledTools.length : 0;

  const selectedMC = models.find((m) => m.id === f.modelConfigID);
  const modelSupportsWebSearch = selectedMC ? Boolean(selectedMC.web_search) : true;
  const effectiveWebSearch = modelSupportsWebSearch && f.webSearch;

  const selectedWS = f.workspace ? workspaces.find((w) => w.metadata.name === f.workspace) : undefined;
  const selectedWSCPU = selectedWS?.spec?.profile?.resources?.limits?.cpu?.trim() || '';
  const selectedWSMem = selectedWS?.spec?.profile?.resources?.limits?.memory?.trim() || '';
  const selectedWSImg = selectedWS?.spec?.profile?.image?.trim() || '';
  const builtinImages = useMemo(
    () => new Set(templates.filter((tpl) => tpl.builtin && tpl.default_image).map((tpl) => tpl.default_image!.trim())),
    [templates],
  );
  const runnerRequiresOwnImg = baseRunner === 'omp' || baseRunner === 'pi' || Boolean(activeTpl && !activeTpl.builtin && activeTpl.default_image);
  const runnerImgMismatch = Boolean(selectedWS && selectedWSImg && builtinImages.has(selectedWSImg) && runnerRequiresOwnImg && activeTpl?.default_image && activeTpl.default_image.trim() !== selectedWSImg);
  const curCPU = f.cpuLimit.trim() || defaultTaskCPU;
  const curMem = f.memoryLimit.trim() || defaultTaskMemory;
  const wsQuotaKnown = Boolean(selectedWS && selectedWSCPU && selectedWSMem);
  const wsQuotaMatches = wsQuotaKnown && curCPU === selectedWSCPU && curMem === selectedWSMem;

  const applyStarter = (id: StarterID) => {
    setStarter(id);
    if (id === 'blank') {
      patch({
        systemPrompt: '',
        webSearch: false,
        toolPreset: 'full',
        enabledTools: [...ALL_TOOLS],
        toolPermissions: {},
        customPermRules: [],
      });
      return;
    }
    if (id === 'assistant') {
      patch({
        systemPrompt: t(
          '你是一位清晰、严谨、响应迅速的通用智能助手。回答直接切中要点，先给结论再补充细节；遇到不确定的事实时优先检索核实，避免臆测。',
          'You are a clear, accurate general-purpose assistant. Lead with direct answers before supporting details, and verify uncertain facts instead of guessing.',
        ),
        webSearch: modelSupportsWebSearch,
        toolPreset: 'full',
        enabledTools: [...ALL_TOOLS],
        toolPermissions: supportsApproval ? { run_shell: 'ask' } : {},
        customPermRules: [],
      });
      return;
    }
    if (id === 'engineer') {
      const nextCPU = f.workspace ? f.cpuLimit : '1';
      const nextMem = f.workspace ? f.memoryLimit : '2Gi';
      patch({
        systemPrompt: t(
          '你是一位资深全栈研发工程师。修改代码前先阅读相关上下文与测试，保持改动克制、风格与现有代码一致，每次修改后运行最小必要验证命令并汇报结果。',
          'You are a senior software engineer. Read relevant context and tests before making changes, keep edits focused and idiomatic, and verify with targeted commands after editing.',
        ),
        webSearch: false,
        toolPreset: 'full',
        enabledTools: [...ALL_TOOLS],
        toolPermissions: {},
        customPermRules: [],
        cpuLimit: nextCPU,
        memoryLimit: nextMem,
        resourceTier: matchTier(nextCPU, nextMem),
      });
      return;
    }
    if (id === 'analyst') {
      patch({
        systemPrompt: t(
          '你是一位只读调研与代码审计分析专家。专注于检索、归纳、对比与风险评估，输出结构化结论并附带文件路径或来源依据，不直接改动生产文件。',
          'You are a read-only research and audit analyst. Focus on discovery, synthesis, comparisons, and risk analysis with concrete file paths or citations without mutating files.',
        ),
        webSearch: modelSupportsWebSearch,
        ...(supportsTools
          ? { toolPreset: 'readonly' as const, enabledTools: ['read', 'glob', 'grep'], toolPermissions: {}, customPermRules: [] }
          : { toolPermissions: { run_shell: 'deny', write_file: 'deny', edit_file: 'deny', publish_artifact: 'deny' }, customPermRules: [] }),
      });
    }
  };

  const handleSelectWorkspace = (wsName: string) => {
    const ws = wsName ? workspaces.find((w) => w.metadata.name === wsName) : undefined;
    const nextCPU = ws?.spec?.profile?.resources?.limits?.cpu?.trim() || defaultTaskCPU;
    const nextMem = ws?.spec?.profile?.resources?.limits?.memory?.trim() || defaultTaskMemory;
    patch({ workspace: wsName, cpuLimit: nextCPU, memoryLimit: nextMem, resourceTier: matchTier(nextCPU, nextMem) });
  };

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

  const handleSubmit = async () => {
    if (!f.name.trim()) {
      nameInputRef.current?.focus();
      onNotify(t('请输入 Agent 名称', 'Please enter an Agent name'), 'err');
      return;
    }
    const cleanAllowed = f.collabAllowedAgents.filter((a) => a.trim() && a.trim() !== f.name.trim());
    if (f.enableCollab && f.collabScope === 'selected' && !cleanAllowed.length) {
      setOpenCollab(true);
      onNotify(t('请至少选择 1 个允许协作的 Agent，或切换为「允许全部」', 'Select at least 1 allowed Agent for collaboration, or switch to "Allow All"'), 'err');
      return;
    }
    const inlineSkills = [...f.extraSkills, ...(f.skillName.trim() && f.skillContent.trim() ? [{ name: f.skillName, content: f.skillContent }] : [])]
      .map((s) => ({ name: s.name.trim(), content: s.content.trim() })).filter((s) => s.name && s.content);
    const mcpBindings: MCPBinding[] = Object.entries(f.selectedMCPBindings)
      .map(([mcp_id, allowed_tools]) => ({ mcp_id, ...(allowed_tools.length ? { allowed_tools } : {}) }));
    const extraEnv = Object.fromEntries(
      f.extraEnvText.split('\n').filter((l) => l.includes('='))
        .map((l) => [l.slice(0, l.indexOf('=')).trim(), l.slice(l.indexOf('=') + 1).trim()])
        .filter(([k]) => k),
    );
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
      initialSnapshotRef.current = JSON.stringify(f);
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
    } finally {
      if (seqRef.current === seq) cancelSubmit();
    }
  };

  const resourceTierItems = [
    { ...RESOURCE_TIERS[0], label: t('轻量', 'Lite') },
    { ...RESOURCE_TIERS[1], label: t('标准', 'Standard') },
    { ...RESOURCE_TIERS[2], label: t('高性能', 'Pro') },
    { ...RESOURCE_TIERS[3], label: t('大内存', 'Large') },
    { id: 'custom', label: t('自定义', 'Custom'), cpu: f.cpuLimit, memory: f.memoryLimit, hint: t('手动', 'Manual') },
  ];

  const toolRows: ReadonlyArray<{ id: string; builtinID?: string; label: string }> = [
    { id: 'run_shell', builtinID: 'bash', label: t('终端执行', 'Shell') },
    { id: 'write_file', builtinID: 'write', label: t('文件写入', 'Write') },
    { id: 'edit_file', builtinID: 'edit', label: t('精准编辑', 'Edit') },
    { id: 'publish_artifact', builtinID: 'publish_artifact', label: t('产物发布', 'Artifact') },
    { id: 'read_file', builtinID: 'read', label: t('文件读取', 'Read') },
    { id: 'list_files', builtinID: 'glob', label: t('目录浏览', 'List') },
    { id: 'grep_search', builtinID: 'grep', label: t('内容搜索', 'Search') },
    ...(supportsApproval ? [{ id: 'mcp_*', label: t('连接器工具', 'Connectors') }] : []),
  ];

  const matchProfile = (p: EnvProfile) => !p.target_runners?.length || p.target_runners.some((r) => r === '*' || r === f.runner || r === baseRunner);
  const autoEnvs = lib.envs.filter((p) => p.auto_inject && matchProfile(p));
  const pickEnvs = lib.envs.filter((p) => !p.auto_inject && matchProfile(p));
  const manualEnvCnt = f.extraEnvText.split('\n').filter((l) => l.indexOf('=') > 0 && l.slice(0, l.indexOf('=')).trim()).length;
  const envTotalCnt = autoEnvs.length + f.selectedEnvProfileIDs.length + manualEnvCnt;
  const skillsCnt = f.selectedLibSkillIDs.length + (f.skillName.trim() && f.skillContent.trim() ? 1 : 0) + f.extraSkills.length;
  const mcpSelectedCnt = Object.keys(f.selectedMCPBindings).length;
  const qSkill = f.skillSearch.trim().toLowerCase();
  const filteredSkills = qSkill ? lib.skills.filter((s) => `${s.name} ${s.slug} ${s.description || ''}`.toLowerCase().includes(qSkill)) : lib.skills;

  const selfName = f.name.trim();
  const candTasks = existingTasks.filter((task) => task.metadata.name !== selfName);
  const taskNames = new Set(candTasks.map((task) => task.metadata.name));
  const candTpls = localizedTemplates.filter((tpl) => tpl.id !== 'cli-json' && tpl.id !== 'acp' && !taskNames.has(tpl.id));
  const orphanAllowed = f.collabAllowedAgents.filter((id) => id !== selfName && !taskNames.has(id) && !candTpls.some((tpl) => tpl.id === id));

  const toolSummaryText = !supportsTools && !supportsApproval
    ? t('自定义运行时托管', 'Custom Runtime')
    : askRuleCount || denyRuleCount
      ? `${askRuleCount ? t('{n} 项审批', '{n} ask', { n: askRuleCount }) : ''}${askRuleCount && denyRuleCount ? ' · ' : ''}${denyRuleCount ? t('{n} 项拒绝', '{n} deny', { n: denyRuleCount }) : ''}${offToolCount > 0 ? t(' · {n} 关闭', ' · {n} off', { n: offToolCount }) : ''}`
      : f.toolPreset === 'readonly'
        ? t('仅只读', 'Read-only')
        : f.toolPreset === 'none'
          ? t('全部关闭', 'Disabled')
          : offToolCount > 0
            ? t('已启用 {n}/{total}', '{n}/{total} on', { n: f.enabledTools.length, total: ALL_TOOLS.length })
            : t('全部放行', 'All Allow');

  const toolTone: 'slate' | 'amber' | 'blue' = (askRuleCount || denyRuleCount || f.toolPreset === 'none')
    ? 'amber'
    : f.toolPreset === 'readonly' || offToolCount > 0
      ? 'blue'
      : 'slate';

  const collabSummaryText = !f.enableCollab
    ? t('未开启', 'Off')
    : f.collabScope === 'selected' && f.collabAllowedAgents.length
      ? t('指定 {n} 个目标', '{n} selected', { n: f.collabAllowedAgents.length })
      : t('允许全部', 'Allow All');

  const advSummaryParts = [
    formatSpecChip(curCPU, curMem),
    activeTpl ? activeTpl.name.split(' (')[0] : f.runner,
    f.gateway !== defaultGateway ? f.gateway : '',
    envTotalCnt > 0 ? t('环境变量 {n}', '{n} env', { n: envTotalCnt }) : '',
  ].filter(Boolean).join(' · ');

  const starterItems: ReadonlyArray<{ id: StarterID; label: string }> = [
    { id: 'blank', label: t('空白', 'Blank') },
    { id: 'assistant', label: t('通用助手', 'Assistant') },
    { id: 'engineer', label: t('研发专家', 'Engineer') },
    { id: 'analyst', label: t('只读分析', 'Analyst') },
  ];

  const pageTitle = isRecreate
    ? t('编辑 Agent · {name}', 'Edit Agent · {name}', { name: targetTask?.metadata.name || editTaskName || '' })
    : lockRunner && activeTpl
      ? t('新建 Agent · {name}', 'New Agent · {name}', { name: activeTpl.name.split(' (')[0] })
      : t('新建 Agent', 'New Agent');

  if (editTaskName && !targetTask) {
    return (
      <div className="flex h-full flex-col overflow-hidden">
        <PageHeader
          back={<Btn variant="ghost" size="xs" onClick={onBack}><ArrowLeft className="h-3.5 w-3.5" />{t('返回', 'Back')}</Btn>}
          title={pageTitle}
        />
        <div className="flex flex-1 items-center justify-center p-8 text-sm text-slate-500 dark:text-zinc-400">
          {loadingTasks ? (
            <span className="inline-flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin text-blue-600" />{t('正在加载 Agent 配置...', 'Loading Agent configuration...')}</span>
          ) : (
            <div className="space-y-3 text-center">
              <p>{t('未找到名为 {name} 的 Agent。', 'Agent "{name}" was not found.', { name: editTaskName })}</p>
              <Btn onClick={onBack}>{t('返回 Agent 列表', 'Back to Agents')}</Btn>
            </div>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col overflow-hidden bg-slate-50/40 dark:bg-zinc-950/60">
      <PageHeader
        back={(
          <Btn variant="ghost" size="xs" onClick={() => void handleLeave()} aria-label={t('返回 Agent', 'Back to Agents')}>
            <ArrowLeft className="h-3.5 w-3.5" />{t('返回', 'Back')}
          </Btn>
        )}
        title={pageTitle}
        badge={(
          <>
            {isRecreate && <Badge tone="blue">{t('保留历史会话', 'Keeps History')}</Badge>}
            {lockRunner && !isRecreate && activeTpl && <Badge mono>{activeTpl.id}</Badge>}
            {isFormDirty && !deploy.active && <Badge tone="amber">{t('未保存', 'Unsaved')}</Badge>}
          </>
        )}
      />

      <div className="flex-1 overflow-y-auto px-5 py-4 sm:px-7">
        <div className="mx-auto w-full max-w-[960px] overflow-hidden rounded-xl border border-slate-200/90 bg-white shadow-2xs dark:border-zinc-800 dark:bg-zinc-900/90">
          {/* Section 1: 基本信息 */}
          <section className="space-y-2.5 px-5 py-3.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-800 dark:text-zinc-100">
                <Cpu className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                <span>{t('基本信息', 'Basic Info')}</span>
              </div>
              {!isRecreate && !lockRunner && (
                <div className="flex items-center gap-1 text-[11px]">
                  <span className="mr-1 text-slate-400 dark:text-zinc-500">{t('预设', 'Preset')}</span>
                  {starterItems.map((item) => {
                    const active = starter === item.id;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => applyStarter(item.id)}
                        className={`rounded-md px-2 py-0.5 transition ${
                          active
                            ? 'bg-blue-50 font-semibold text-blue-700 ring-1 ring-blue-200 dark:bg-blue-500/15 dark:text-blue-300 dark:ring-blue-500/40'
                            : 'text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-200'
                        }`}
                      >
                        {item.label}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-12">
              <Field label={t('实例名称', 'Instance Name')} className="sm:col-span-3">
                <input
                  ref={nameInputRef}
                  value={f.name}
                  disabled={isRecreate}
                  onChange={(e) => patch({ name: e.target.value })}
                  placeholder="agent-1"
                  className={`${CLS.input} font-mono`}
                />
              </Field>

              {models.length > 0 ? (
                <Field label={t('模型配置', 'Model Config')} className="sm:col-span-4">
                  <Select
                    value={f.modelConfigID}
                    onChange={(val) => {
                      const mc = models.find((m) => m.id === val);
                      patch((prev) => ({
                        modelConfigID: val,
                        ...(mc ? { model: mc.model_id, webSearch: mc.web_search ? prev.webSearch : false, ...(mc.gateway_name ? { gateway: mc.gateway_name } : {}) } : {}),
                      }));
                    }}
                    options={models.map((m) => ({
                      value: m.id,
                      label: `${m.name} · ${m.model_id}${m.web_search ? t(' · 联网', ' · Web') : ''}`,
                      searchText: `${m.name} ${m.model_id}`,
                    }))}
                  />
                </Field>
              ) : (
                <Field label={t('默认模型', 'Default Model')} className="sm:col-span-4">
                  <input value={f.model} onChange={(e) => patch({ model: e.target.value })} className={`${CLS.input} font-mono`} />
                </Field>
              )}

              <Field label={t('思考强度', 'Reasoning')} className="sm:col-span-2">
                <Select
                  value={f.reasoningEffort}
                  searchable={false}
                  onChange={(reasoningEffort) => patch({ reasoningEffort })}
                  options={[
                    { value: '', label: t('跟随模型', 'Inherit') },
                    { value: 'none', label: t('关闭', 'None') },
                    { value: 'minimal', label: t('极低', 'Minimal') },
                    { value: 'low', label: t('低', 'Low') },
                    { value: 'medium', label: t('中', 'Medium') },
                    { value: 'high', label: t('高', 'High') },
                    { value: 'xhigh', label: t('极高', 'XHigh') },
                  ]}
                />
              </Field>

              <Field label={t('工作环境', 'Environment')} className="sm:col-span-3">
                <Select
                  value={f.workspace}
                  onChange={handleSelectWorkspace}
                  options={[
                    { value: '', label: t('默认工作环境', 'Default Environment') },
                    ...workspaces.map((w) => {
                      const ph = (w.status?.phase || 'Ready').replace('WORKSPACE_PHASE_', '');
                      const wCpu = w.spec?.profile?.resources?.limits?.cpu;
                      const wMem = w.spec?.profile?.resources?.limits?.memory;
                      return {
                        value: w.metadata.name,
                        label: `${w.metadata.name} · ${ph}${wCpu && wMem ? ` · ${formatSpecChip(wCpu, wMem)}` : ''}`,
                        searchText: `${w.metadata.name} ${ph}`,
                      };
                    }),
                  ]}
                />
              </Field>
            </div>

            <div className="flex flex-wrap items-center gap-3 pt-0.5">
              <Checkbox
                checked={effectiveWebSearch}
                disabled={!modelSupportsWebSearch}
                onChange={(webSearch) => patch({ webSearch })}
                label={(
                  <span className="inline-flex items-center gap-1.5 text-xs text-slate-700 dark:text-zinc-200">
                    <Globe className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                    <span>{t('联网搜索', 'Web Search')}</span>
                    {!modelSupportsWebSearch && (
                      <span className="text-[11px] text-slate-400 dark:text-zinc-500">{t('· 当前模型未开启', '· Unsupported by model')}</span>
                    )}
                  </span>
                )}
              />
              {wsQuotaKnown && wsQuotaMatches && !runnerImgMismatch && (
                <Badge tone="emerald">{t('快照复用', 'Fast Snapshot')}</Badge>
              )}
              {wsQuotaKnown && (!wsQuotaMatches || runnerImgMismatch) && (
                <span className="inline-flex items-center gap-1.5 text-[11px] text-amber-700 dark:text-amber-300">
                  <span>
                    {runnerImgMismatch
                      ? t('运行时镜像与工作区不同，首次将重建快照', 'Image differs; will rebuild snapshot')
                      : t('算力与工作区 {spec} 不一致', 'Quota differs from {spec}', { spec: formatSpecChip(selectedWSCPU, selectedWSMem) })}
                  </span>
                  {!runnerImgMismatch && (
                    <button
                      type="button"
                      onClick={() => patch({ cpuLimit: selectedWSCPU, memoryLimit: selectedWSMem, resourceTier: matchTier(selectedWSCPU, selectedWSMem) })}
                      className="font-semibold underline hover:opacity-80"
                    >
                      {t('对齐', 'Match')}
                    </button>
                  )}
                </span>
              )}
            </div>

            {lockRunner && (f.runner === 'cli-json' || f.runner === 'acp') && (
              <Field label={f.runner === 'acp' ? t('ACP 启动命令', 'ACP Command') : t('启动命令', 'Startup Command')}>
                <input
                  value={f.cliCmd}
                  onChange={(e) => patch({ cliCmd: e.target.value })}
                  placeholder={f.runner === 'acp' ? 'opencode acp' : 'claude -p "$AGENT_PROMPT" --output-format stream-json'}
                  className={`${CLS.input} font-mono`}
                />
              </Field>
            )}
          </section>

          {/* Section 2: 系统提示词 */}
          <section className="space-y-1.5 border-t border-slate-200/80 px-5 py-3 dark:border-zinc-800">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-800 dark:text-zinc-100">
                <FileText className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />
                <span>{t('系统提示词', 'System Prompt')}</span>
              </div>
              <span className="font-mono text-[11px] text-slate-400 dark:text-zinc-500">
                {f.systemPrompt.trim() ? t('{n} 字', '{n} chars', { n: f.systemPrompt.trim().length }) : t('可选，可拖拽拉高', 'Optional, resizable')}
              </span>
            </div>
            <textarea
              rows={4}
              value={f.systemPrompt}
              onChange={(e) => patch({ systemPrompt: e.target.value })}
              placeholder={t('定义该 Agent 的角色定位、回答规范与任务约束...', 'Define this Agent’s role, response guidelines, and constraints...')}
              className={`${CLS.textarea} min-h-[92px] resize-y leading-relaxed`}
            />
          </section>

          {/* Section 3: 技能与连接器（占一行） */}
          <section className="grid grid-cols-1 divide-y divide-slate-200/80 border-t border-slate-200/80 dark:divide-zinc-800 dark:border-zinc-800 md:grid-cols-2 md:divide-x md:divide-y-0">
            {/* 技能 / Skill */}
            <div className="space-y-1.5 px-5 py-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5">
                  <BookOpen className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                  <span className="text-xs font-semibold text-slate-800 dark:text-zinc-100">{t('技能 · Skill', 'Skills')}</span>
                  {supportsSkills && <span className="font-mono text-[11px] text-slate-400">{skillsCnt}/{lib.skills.length}</span>}
                </div>
                {supportsSkills && (
                  <div className="flex items-center gap-2.5 text-[11px]">
                    <input
                      ref={skillZipInputRef}
                      type="file"
                      accept=".zip,application/zip"
                      className="hidden"
                      onChange={(e) => { void handleQuickUploadSkillZip(e.target.files?.[0] ?? null); e.target.value = ''; }}
                    />
                    <button
                      type="button"
                      disabled={skillZipBusy}
                      onClick={() => skillZipInputRef.current?.click()}
                      className="inline-flex items-center gap-1 font-medium text-blue-600 hover:underline disabled:opacity-50 dark:text-blue-400"
                    >
                      {skillZipBusy ? <Loader2 className="h-3 w-3 animate-spin" /> : <Upload className="h-3 w-3" />}
                      {t('上传 .zip', 'Upload .zip')}
                    </button>
                    <button
                      type="button"
                      onClick={() => patch((p) => ({ showInlineSkill: !p.showInlineSkill }))}
                      className={`font-medium hover:underline ${f.showInlineSkill || (f.skillName.trim() && f.skillContent.trim()) ? 'text-blue-600 dark:text-blue-400' : 'text-slate-500 dark:text-zinc-400'}`}
                    >
                      {t('内联', 'Inline')}
                    </button>
                    {lib.skills.length > 0 && f.selectedLibSkillIDs.length > 0 && (
                      <button type="button" onClick={() => patch({ selectedLibSkillIDs: [] })} className="text-slate-400 hover:underline">{t('清空', 'Clear')}</button>
                    )}
                    {onNavigate && <LibLink label={t('管理', 'Manage')} onClick={() => onNavigate('skills')} />}
                  </div>
                )}
              </div>

              {!supportsSkills ? (
                <p className="text-xs text-amber-700 dark:text-amber-300">{t('自定义 CLI 运行时不由平台注入技能。', 'Custom CLI runtime does not receive injected skills.')}</p>
              ) : !lib.skills.length ? (
                <p className="text-xs text-slate-400 dark:text-zinc-500">
                  {t('暂无技能库条目，可点击右上角上传 .zip 或内联添加。', 'No library skills yet. Upload a .zip or attach inline above.')}
                </p>
              ) : (
                <div className="space-y-1.5">
                  {lib.skills.length > 6 && (
                    <input
                      value={f.skillSearch}
                      onChange={(e) => patch({ skillSearch: e.target.value })}
                      placeholder={t('筛选技能...', 'Filter skills...')}
                      className={`${CLS.input} h-7 text-xs`}
                    />
                  )}
                  <div className="flex max-h-24 flex-wrap gap-1.5 overflow-y-auto">
                    {filteredSkills.map((sk) => (
                      <ToggleChip
                        key={sk.id}
                        active={f.selectedLibSkillIDs.includes(sk.id)}
                        label={sk.name}
                        title={sk.description || sk.slug}
                        onClick={() => patch((p) => ({ selectedLibSkillIDs: toggleItem(p.selectedLibSkillIDs, sk.id) }))}
                      />
                    ))}
                  </div>
                </div>
              )}

              {supportsSkills && f.showInlineSkill && (
                <div className="space-y-1.5 pt-1">
                  <input value={f.skillName} onChange={(e) => patch({ skillName: e.target.value })} placeholder={t('Skill 名称，如 code-review', 'Skill name, e.g. code-review')} className={`${CLS.input} h-8 font-mono text-xs`} />
                  <textarea rows={2} value={f.skillContent} onChange={(e) => patch({ skillContent: e.target.value })} placeholder={t('SKILL.md 内容', 'SKILL.md content')} className={`${CLS.textarea} font-mono text-xs`} />
                </div>
              )}
            </div>

            {/* 连接器 */}
            <div className="space-y-1.5 px-5 py-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5">
                  <Plug className="h-3.5 w-3.5 text-violet-600 dark:text-violet-400" />
                  <span className="text-xs font-semibold text-slate-800 dark:text-zinc-100">{t('连接器', 'Connectors')}</span>
                  {supportsMCP && <span className="font-mono text-[11px] text-slate-400">{mcpSelectedCnt}/{lib.mcps.length}</span>}
                </div>
                {supportsMCP && (
                  <div className="flex items-center gap-2.5 text-[11px]">
                    <button
                      type="button"
                      onClick={() => patch((p) => ({ showCustomMCPJSON: !p.showCustomMCPJSON }))}
                      className={`font-medium hover:underline ${f.showCustomMCPJSON || f.mcpJSON.trim() ? 'text-violet-600 dark:text-violet-400' : 'text-slate-500 dark:text-zinc-400'}`}
                    >
                      JSON
                    </button>
                    {mcpSelectedCnt > 0 && (
                      <button type="button" onClick={() => { patch({ selectedMCPBindings: {} }); setExpandedMCPToolsID(null); }} className="text-slate-400 hover:underline">{t('清空', 'Clear')}</button>
                    )}
                    {onNavigate && <LibLink label={t('管理', 'Manage')} onClick={() => onNavigate('mcps')} />}
                  </div>
                )}
              </div>

              {!supportsMCP ? (
                <p className="text-xs text-amber-700 dark:text-amber-300">{t('当前运行时暂不支持控制面连接器。', 'Runtime does not support control-plane connectors.')}</p>
              ) : !lib.mcps.length ? (
                <p className="text-xs text-slate-400 dark:text-zinc-500">
                  {t('暂无启用的连接器，可前往管理页接入或点击右上角填写 JSON。', 'No enabled connectors yet. Manage connectors or attach JSON above.')}
                </p>
              ) : (
                <div className="space-y-2">
                  <div className="flex max-h-24 flex-wrap gap-1.5 overflow-y-auto">
                    {lib.mcps.map((m) => {
                      const on = m.id in f.selectedMCPBindings;
                      const allowed = f.selectedMCPBindings[m.id] ?? [];
                      const tools = m.cached_tools || [];
                      return (
                        <div key={m.id} className="inline-flex items-center">
                          <button
                            type="button"
                            onClick={() => patch((p) => {
                              const next = { ...p.selectedMCPBindings };
                              if (m.id in next) {
                                delete next[m.id];
                                if (expandedMCPToolsID === m.id) setExpandedMCPToolsID(null);
                              } else {
                                next[m.id] = [];
                              }
                              return { selectedMCPBindings: next };
                            })}
                            className={`inline-flex items-center gap-1.5 border px-2.5 py-1 text-xs transition ${
                              on && tools.length > 0 ? 'rounded-l-lg border-r-0' : 'rounded-lg'
                            } ${
                              on
                                ? 'border-violet-600 bg-violet-50 font-medium text-violet-700 dark:border-violet-500 dark:bg-violet-500/15 dark:text-violet-300'
                                : 'border-slate-200 bg-white text-slate-600 hover:border-slate-300 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300'
                            }`}
                          >
                            {on && <Check className="h-3 w-3 shrink-0" />}
                            <span>{m.name}</span>
                          </button>
                          {on && tools.length > 0 && (
                            <button
                              type="button"
                              title={t('选择工具授权范围', 'Configure allowed tools')}
                              onClick={() => setExpandedMCPToolsID((cur) => (cur === m.id ? null : m.id))}
                              className={`inline-flex items-center gap-0.5 rounded-r-lg border px-1.5 py-1 font-mono text-[10.5px] transition ${
                                expandedMCPToolsID === m.id
                                  ? 'border-violet-600 bg-violet-600 text-white dark:border-violet-500 dark:bg-violet-500'
                                  : 'border-violet-600 bg-violet-100/70 text-violet-700 hover:bg-violet-100 dark:border-violet-500 dark:bg-violet-500/25 dark:text-violet-200'
                              }`}
                            >
                              {allowed.length === 0 ? tools.length : `${allowed.length}/${tools.length}`}
                              <ChevronDown className="h-3 w-3" />
                            </button>
                          )}
                        </div>
                      );
                    })}
                  </div>
                  {expandedMCPToolsID && (() => {
                    const m = lib.mcps.find((x) => x.id === expandedMCPToolsID);
                    if (!m || !(m.id in f.selectedMCPBindings)) return null;
                    const allowed = f.selectedMCPBindings[m.id] ?? [];
                    const tools = m.cached_tools || [];
                    return (
                      <div className="rounded-lg border border-violet-200/80 bg-violet-50/40 p-2 dark:border-violet-500/30 dark:bg-violet-500/10">
                        <div className="mb-1.5 flex items-center justify-between text-[11px]">
                          <span className="font-medium text-violet-700 dark:text-violet-300">{m.name} · {t('工具授权', 'Tool Access')}</span>
                          {allowed.length > 0 && (
                            <button type="button" onClick={() => patch((p) => ({ selectedMCPBindings: { ...p.selectedMCPBindings, [m.id]: [] } }))} className="text-violet-600 hover:underline dark:text-violet-400">
                              {t('全部允许', 'Allow All')}
                            </button>
                          )}
                        </div>
                        <div className="flex flex-wrap gap-1">
                          {tools.map((tool) => (
                            <ToggleChip
                              key={tool.name}
                              accent="violet"
                              active={allowed.length === 0 || allowed.includes(tool.name)}
                              label={tool.name}
                              title={tool.description || tool.name}
                              className="font-mono text-[10px]"
                              onClick={() => toggleMCPTool(m, tool.name)}
                            />
                          ))}
                        </div>
                      </div>
                    );
                  })()}
                </div>
              )}

              {supportsMCP && f.showCustomMCPJSON && (
                <div className="pt-1">
                  <textarea rows={2} value={f.mcpJSON} onChange={(e) => patch({ mcpJSON: e.target.value })} placeholder='{"mcpServers": {...}}' className={`${CLS.textarea} font-mono text-xs`} />
                </div>
              )}
            </div>
          </section>

          {/* Section 4: 工具（独立栏目，默认收起） */}
          <section className="border-t border-slate-200/80 dark:border-zinc-800">
            <button
              type="button"
              onClick={() => setOpenTools((v) => !v)}
              className="flex w-full items-center justify-between gap-3 px-5 py-2.5 text-left transition hover:bg-slate-50/80 dark:hover:bg-zinc-800/40"
            >
              <span className="inline-flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-zinc-100">
                {openTools ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
                <Wrench className="h-3.5 w-3.5 text-amber-600 dark:text-amber-400" />
                <span>{t('工具', 'Tools')}</span>
                <span className="font-normal text-slate-400 dark:text-zinc-500">{t('内置工具开关与执行审批策略', 'Built-in tools and execution policy')}</span>
              </span>
              <Badge tone={toolTone}>{toolSummaryText}</Badge>
            </button>

            {openTools && (
              <div className="space-y-3 border-t border-slate-200/70 bg-slate-50/40 px-5 py-3.5 dark:border-zinc-800 dark:bg-zinc-950/30">
                {!supportsTools && !supportsApproval ? (
                  <p className="text-xs text-amber-700 dark:text-amber-300">
                    {t('当前运行时自行管理工具，写入 /workspace/outputs 的文件会自动同步。', 'Runtime manages its own tools; files in /workspace/outputs sync automatically.')}
                  </p>
                ) : (
                  <>
                    <div className="flex flex-wrap items-center justify-between gap-2">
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
                              label={t('终端审批', 'Ask Shell')}
                              onClick={() => patch({ toolPreset: 'full', enabledTools: [...ALL_TOOLS], toolPermissions: { run_shell: 'ask' }, customPermRules: [] })}
                            />
                            <ToggleChip
                              active={(!supportsTools || f.toolPreset === 'full') && askRuleCount === 4 && denyRuleCount === 0 && effectiveToolPerms.run_shell === 'ask' && effectiveToolPerms.write_file === 'ask' && effectiveToolPerms.edit_file === 'ask' && effectiveToolPerms.publish_artifact === 'ask'}
                              label={t('写操作审批', 'Ask Mutating')}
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
                            label={t('禁写与终端', 'Deny Mutating')}
                            onClick={() => patch({ toolPermissions: { run_shell: 'deny', write_file: 'deny', edit_file: 'deny', publish_artifact: 'deny' }, customPermRules: [] })}
                          />
                        )}
                      </div>
                      {supportsApproval && (
                        <button
                          type="button"
                          onClick={() => patch((prev) => ({ customPermRules: [...prev.customPermRules, { pattern: '', action: 'ask' }] }))}
                          className="text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400"
                        >
                          + {t('自定义通配规则', 'Custom Rule')}
                        </button>
                      )}
                    </div>

                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      {toolRows.map((row) => {
                        const canDisable = Boolean(supportsTools && row.builtinID);
                        const isOff = Boolean(canDisable && row.builtinID && !f.enabledTools.includes(row.builtinID));
                        const cur: ToolPermissionAction | 'off' = isOff ? 'off' : (supportsApproval ? (f.toolPermissions[row.id] || 'allow') : 'allow');
                        const setState = (nextState: ToolPermissionAction | 'off') => patch((prev) => {
                          let nextEnabled = prev.enabledTools;
                          if (canDisable && row.builtinID) {
                            if (nextState === 'off') nextEnabled = prev.enabledTools.filter((id) => id !== row.builtinID);
                            else if (!prev.enabledTools.includes(row.builtinID)) nextEnabled = [...prev.enabledTools, row.builtinID];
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
                            ...(canDisable ? [['off', t('关', 'Off'), 'bg-slate-200/90 text-slate-600 dark:bg-zinc-700 dark:text-zinc-200'] as const] : []),
                          ]
                          : [
                            ['allow', t('开', 'On'), 'bg-white text-slate-900 shadow-2xs ring-1 ring-slate-200/90 dark:bg-zinc-800 dark:text-zinc-100 dark:ring-zinc-700'],
                            ['off', t('关', 'Off'), 'bg-slate-200/90 text-slate-600 dark:bg-zinc-700 dark:text-zinc-200'],
                          ];
                        return (
                          <div key={row.id} data-perm-tool={row.id} className="flex items-center justify-between gap-2 rounded-lg border border-slate-200/80 bg-white px-2.5 py-1.5 dark:border-zinc-800 dark:bg-zinc-900">
                            <div className={`min-w-0 ${isOff ? 'opacity-50' : ''}`}>
                              <span className="text-xs font-medium text-slate-800 dark:text-zinc-100">{row.label}</span>
                              <code className="ml-1.5 font-mono text-[10.5px] text-slate-400">{row.id}</code>
                            </div>
                            <div className="inline-flex shrink-0 items-center rounded-md border border-slate-200/90 bg-slate-100/80 p-0.5 text-[10.5px] dark:border-zinc-700 dark:bg-zinc-950">
                              {actions.map(([act, btnLabel, activeCls]) => (
                                <button
                                  key={act}
                                  type="button"
                                  data-perm-action={act}
                                  aria-pressed={cur === act}
                                  onClick={() => setState(act)}
                                  className={`w-9 rounded py-0.5 text-center font-medium transition ${cur === act ? activeCls : 'text-slate-500 hover:text-slate-800 dark:text-zinc-400 dark:hover:text-zinc-200'}`}
                                >
                                  {btnLabel}
                                </button>
                              ))}
                            </div>
                          </div>
                        );
                      })}
                    </div>

                    {supportsApproval && f.customPermRules.length > 0 && (
                      <div className="space-y-1.5 pt-1">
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
                              menuMinWidth={100}
                              className="w-24"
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
                            <Btn size="icon" variant="ghost" onClick={() => patch((prev) => ({ customPermRules: prev.customPermRules.filter((_, i) => i !== idx) }))}>
                              <X className="h-3.5 w-3.5" />
                            </Btn>
                          </div>
                        ))}
                      </div>
                    )}
                  </>
                )}
              </div>
            )}
          </section>

          {/* Section 5: 团队协作（独立栏目，默认收起） */}
          <section className="border-t border-slate-200/80 dark:border-zinc-800">
            <button
              type="button"
              onClick={() => setOpenCollab((v) => !v)}
              className="flex w-full items-center justify-between gap-3 px-5 py-2.5 text-left transition hover:bg-slate-50/80 dark:hover:bg-zinc-800/40"
            >
              <span className="inline-flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-zinc-100">
                {openCollab ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
                <Network className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
                <span>{t('团队协作', 'Agent Team')}</span>
                <span className="font-normal text-slate-400 dark:text-zinc-500">{t('跨 Agent 委派与共享消息板权限', 'Cross-agent delegation and team board access')}</span>
              </span>
              {f.enableCollab ? <Badge tone="indigo">{collabSummaryText}</Badge> : <span className="text-[11px] text-slate-400 dark:text-zinc-500">{collabSummaryText}</span>}
            </button>

            {openCollab && (
              <div className="space-y-3 border-t border-slate-200/70 bg-slate-50/40 px-5 py-3.5 dark:border-zinc-800 dark:bg-zinc-950/30">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <Checkbox
                    checked={f.enableCollab}
                    onChange={(enableCollab) => patch({ enableCollab })}
                    label={<span className="text-xs font-medium text-slate-800 dark:text-zinc-100">{t('允许发现并委派调用其他 Agent，读写团队共享消息板', 'Allow discovering and delegating to other Agents and shared team boards')}</span>}
                  />
                  {f.enableCollab && (
                    <Tabs value={f.collabScope} onChange={(collabScope) => patch({ collabScope })} items={[{ id: 'all', label: t('允许全部', 'Allow All') }, { id: 'selected', label: t('指定 Agent', 'Selected') }]} />
                  )}
                </div>
                {f.enableCollab && f.collabScope === 'selected' && (
                  <div className="space-y-2.5 border-t border-slate-200/80 pt-2.5 dark:border-zinc-800">
                    {candTasks.length > 0 && (
                      <div className="grid max-h-36 grid-cols-1 gap-2 overflow-y-auto sm:grid-cols-3">
                        {candTasks.map((task) => {
                          const tn = task.metadata.name;
                          const st = getTaskStatusInfo(task, lang);
                          return (
                            <CheckCard
                              key={tn}
                              checked={f.collabAllowedAgents.includes(tn)}
                              title={<span className="font-mono">{tn}</span>}
                              desc={runnerDisplayName(getTaskRunner(task), lang)}
                              meta={<Badge tone={st.tone === 'ok' ? 'emerald' : st.tone === 'warn' ? 'amber' : 'slate'}>{st.label}</Badge>}
                              onClick={() => patch((p) => ({ collabAllowedAgents: toggleItem(p.collabAllowedAgents, tn) }))}
                            />
                          );
                        })}
                      </div>
                    )}
                    {candTpls.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-[11px] text-slate-400">{t('可派生运行时', 'Runtimes')}</span>
                        {candTpls.map((tpl) => (
                          <ToggleChip
                            key={tpl.id}
                            active={f.collabAllowedAgents.includes(tpl.id)}
                            label={tpl.name.split(' (')[0]}
                            onClick={() => patch((p) => ({ collabAllowedAgents: toggleItem(p.collabAllowedAgents, tpl.id) }))}
                          />
                        ))}
                      </div>
                    )}
                    {orphanAllowed.length > 0 && (
                      <div className="flex flex-wrap gap-1.5">
                        {orphanAllowed.map((id) => (
                          <button
                            key={id}
                            type="button"
                            onClick={() => patch((p) => ({ collabAllowedAgents: toggleItem(p.collabAllowedAgents, id) }))}
                            className="inline-flex items-center gap-1 rounded-md border border-amber-300 bg-amber-50 px-2 py-0.5 font-mono text-[11px] text-amber-700 dark:border-amber-500/40 dark:bg-amber-500/15 dark:text-amber-300"
                          >
                            {id}<X className="h-3 w-3" />
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}
          </section>

          {/* Section 6: 高级配置（含算力配置、运行时、出网网关、挂载路径与环境变量，默认收起） */}
          <section className="border-t border-slate-200/80 dark:border-zinc-800">
            <button
              type="button"
              onClick={() => setOpenAdvanced((v) => !v)}
              className="flex w-full items-center justify-between gap-3 px-5 py-2.5 text-left transition hover:bg-slate-50/80 dark:hover:bg-zinc-800/40"
            >
              <span className="inline-flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-zinc-100">
                {openAdvanced ? <ChevronDown className="h-3.5 w-3.5 text-slate-400" /> : <ChevronRight className="h-3.5 w-3.5 text-slate-400" />}
                <SlidersHorizontal className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                <span>{t('高级配置', 'Advanced Settings')}</span>
                <span className="font-normal text-slate-400 dark:text-zinc-500">{t('算力规格、运行时、出网网关与环境变量', 'Compute tier, runtime, gateway, and env vars')}</span>
              </span>
              <span className="font-mono text-[11px] text-slate-500 dark:text-zinc-400">{advSummaryParts}</span>
            </button>

            {openAdvanced && (
              <div className="space-y-3.5 border-t border-slate-200/70 bg-slate-50/40 px-5 py-3.5 dark:border-zinc-800 dark:bg-zinc-950/30">
                {/* 算力配置 */}
                <div className="space-y-2">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold text-slate-700 dark:text-zinc-200">{t('算力配置', 'Compute Spec')}</span>
                    <span className="font-mono text-[11px] text-slate-400">{formatSpecChip(curCPU, curMem)}</span>
                  </div>
                  <div className="grid grid-cols-5 gap-2">
                    {resourceTierItems.map((tier) => (
                      <button
                        key={tier.id}
                        type="button"
                        onClick={() => patch(tier.id === 'custom' ? { resourceTier: 'custom' } : { resourceTier: tier.id, cpuLimit: tier.cpu, memoryLimit: tier.memory })}
                        className={`flex flex-col items-center rounded-lg border px-2 py-1.5 text-center transition ${
                          f.resourceTier === tier.id
                            ? 'border-blue-600 bg-blue-50/70 text-blue-700 ring-1 ring-blue-600 dark:border-blue-500 dark:bg-blue-500/15 dark:text-blue-300'
                            : 'border-slate-200 bg-white text-slate-700 hover:border-slate-300 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200'
                        }`}
                      >
                        <span className="text-xs font-semibold">{tier.label}</span>
                        <span className="font-mono text-[10px] opacity-75">{tier.hint}</span>
                      </button>
                    ))}
                  </div>
                  {f.resourceTier === 'custom' && (
                    <div className="grid grid-cols-2 gap-3 sm:max-w-sm">
                      <Field label="CPU Limit"><input value={f.cpuLimit} onChange={(e) => patch({ cpuLimit: e.target.value })} placeholder="500m / 1 / 2" className={`${CLS.input} font-mono`} /></Field>
                      <Field label="Memory Limit"><input value={f.memoryLimit} onChange={(e) => patch({ memoryLimit: e.target.value })} placeholder="1Gi / 2Gi" className={`${CLS.input} font-mono`} /></Field>
                    </div>
                  )}
                </div>

                {/* 运行时引擎、出网网关、挂载路径 */}
                <div className="space-y-2.5 border-t border-slate-200/80 pt-3 dark:border-zinc-800">
                  {(!lockRunner || isRecreate) && allRuntimes.length > 1 && (
                    <div className="space-y-1.5">
                      <span className="text-[11px] font-medium text-slate-600 dark:text-zinc-400">{t('运行时引擎', 'Runtime')}</span>
                      <div className="flex flex-wrap gap-1.5">
                        {allRuntimes.map((tpl) => (
                          <ToggleChip
                            key={tpl.id}
                            active={f.runner === tpl.id}
                            label={tpl.name.split(' (')[0]}
                            onClick={() => patch({ runner: tpl.id })}
                          />
                        ))}
                      </div>
                      {(f.runner === 'cli-json' || f.runner === 'acp') && (
                        <Field label={f.runner === 'acp' ? t('ACP 启动命令', 'ACP Command') : t('启动命令', 'Startup Command')}>
                          <input
                            value={f.cliCmd}
                            onChange={(e) => patch({ cliCmd: e.target.value })}
                            placeholder={f.runner === 'acp' ? 'opencode acp' : 'claude -p "$AGENT_PROMPT" --output-format stream-json'}
                            className={`${CLS.input} font-mono`}
                          />
                        </Field>
                      )}
                    </div>
                  )}

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-12">
                    <Field label={t('出网网关', 'Egress Gateway')} className="sm:col-span-6">
                      <GatewaySelect value={f.gateway} onChange={(gateway) => patch({ gateway })} gateways={gateways} fallback={defaultGateway} />
                    </Field>
                    <Field label={t('工作区挂载路径', 'Workspace Mount Path')} className="sm:col-span-6">
                      <input value={f.workspacePath} onChange={(e) => patch({ workspacePath: e.target.value })} placeholder="/workspace" className={`${CLS.input} font-mono`} />
                    </Field>
                  </div>
                </div>

                {/* 环境变量 */}
                <div className="space-y-2 border-t border-slate-200/80 pt-3 dark:border-zinc-800">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-slate-700 dark:text-zinc-200">{t('环境变量', 'Env Vars')}</span>
                    {onNavigate && <LibLink label={t('管理环境变量库', 'Manage Env Profiles')} onClick={() => onNavigate('env-profiles')} />}
                  </div>
                  {(autoEnvs.length > 0 || pickEnvs.length > 0) && (
                    <div className="flex flex-wrap gap-1.5">
                      {autoEnvs.map((p) => (
                        <Badge key={p.id} tone="emerald" title={p.entries.map((e) => e.key).join(', ')}>
                          {p.name} · {p.entries.length}
                        </Badge>
                      ))}
                      {pickEnvs.map((p) => (
                        <ToggleChip
                          key={p.id}
                          active={f.selectedEnvProfileIDs.includes(p.id)}
                          label={`${p.name} · ${p.entries.length}`}
                          onClick={() => patch((prev) => ({ selectedEnvProfileIDs: toggleItem(prev.selectedEnvProfileIDs, p.id) }))}
                        />
                      ))}
                    </div>
                  )}
                  <Field label={t('附加变量，每行 KEY=VALUE', 'Additional KEY=VALUE per line')}>
                    <textarea
                      rows={2}
                      value={f.extraEnvText}
                      onChange={(e) => patch({ extraEnvText: e.target.value })}
                      placeholder={'ENV_NAME=prod\nLOG_LEVEL=debug'}
                      className={`${CLS.textarea} font-mono text-xs`}
                    />
                  </Field>
                </div>
              </div>
            )}
          </section>

          {/* Footer Action Bar */}
          <div className="flex flex-wrap items-center justify-between gap-3 border-t border-slate-200/80 bg-slate-50/50 px-5 py-3 dark:border-zinc-800 dark:bg-zinc-950/40">
            {deploy.active ? (
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-blue-600" />
                <div className="min-w-0 max-w-xs flex-1">
                  <div className="mb-1 flex justify-between font-mono text-[11px] text-slate-600 dark:text-zinc-300">
                    <span>{isRecreate ? t('更新应用中...', 'Applying changes...') : t('部署中...', 'Deploying...')}</span>
                    <span>{deploy.sec}s · {deploy.pct}%</span>
                  </div>
                  <div className="h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-zinc-800">
                    <div className="h-full rounded-full bg-blue-600 transition-all duration-300" style={{ width: `${deploy.pct}%` }} />
                  </div>
                </div>
              </div>
            ) : (
              <span className="font-mono text-[11px] text-slate-400 dark:text-zinc-500">
                {(activeTpl ? activeTpl.name.split(' (')[0] : f.runner)} · {formatSpecChip(curCPU, curMem)} · {toolSummaryText}
              </span>
            )}
            <div className="flex shrink-0 items-center gap-2">
              <Btn onClick={() => void handleLeave()} disabled={deploy.active}>{t('取消', 'Cancel')}</Btn>
              <Btn variant="primary" disabled={deploy.active} onClick={() => void handleSubmit()}>
                {deploy.active
                  ? (isRecreate ? t('更新中 · {pct}%', 'Updating · {pct}%', { pct: deploy.pct }) : t('创建中 · {pct}%', 'Creating · {pct}%', { pct: deploy.pct }))
                  : isRecreate ? t('保存并应用', 'Save & Apply') : t('创建 Agent', 'Create Agent')}
              </Btn>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
