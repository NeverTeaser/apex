import { DocsCode } from '../components/DocsCode';
import { useEffect, useMemo, useState } from 'react';
import { ArrowUpRight, BookOpen, Braces, ChevronDown, ChevronRight, Copy, Download, ExternalLink, Languages, Loader2, LogIn, Moon, Package, RefreshCw, Sparkles, Sun } from 'lucide-react';
import { BrandMark } from '../components/BrandMark';
import { InstancePicker } from '../components/InstancePicker';
import { MarkdownView } from '../components/MarkdownView';
import { Badge, Btn, CLS, Modal, SearchInput, Spinner, Tabs, Select } from '../components/ui';
import { APP_BASE, APP_HOME, FULL_RPC_BASE, fetchRPCCatalog, getActiveTenant, hubAPI, type RPCMethodDoc, type RPCMethodSchema } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { CodeLang } from '../lib/snippets';
import type { AXTask, AgentTeam } from '../types/api';
import { A2ADocsSection } from './A2ADocsSection';
import { AgentSkillSection, buildAgentSkillPrompt } from './AgentSkillSection';
import { SDKPage } from './SDKPage';

export type DocSection = 'rpc' | 'a2a' | 'sdk' | 'protocols' | 'skill' | 'spec' | 'openapi';
type PrimaryDocTab = 'api' | 'sdks' | 'skill' | 'spec';
type EndpointRow = readonly ['GET' | 'POST', string, string, string?, string?];

function methodTone(method: 'GET' | 'POST') {
  return method === 'POST' ? 'indigo' : 'emerald';
}

function primaryTabForSection(s: DocSection): PrimaryDocTab {
  if (s === 'sdk' || s === 'a2a') return 'sdks';
  if (s === 'skill') return 'skill';
  if (s === 'spec') return 'spec';
  return 'api';
}

function buildRPCCurl(m: RPCMethodDoc, taskName: string, teamID: string): string {
  const example: Record<string, unknown> = { ...(m.example || {}) };
  if ('task' in example && taskName) example.task = taskName;
  if ('team_id' in example && teamID) example.team_id = teamID;
  const body = JSON.stringify(example, null, 2);
  return [
    `curl ${m.streaming ? '-N ' : ''}-X POST '${FULL_RPC_BASE}/${m.method}'`,
    `  -H 'Authorization: Bearer <YOUR_API_KEY>'`,
    `  -H 'Content-Type: application/json'`,
    `  -d '${body}'`,
  ].join(' \\\n');
}

function buildRPCSnippet(lang: CodeLang, taskName: string, uiLang: 'zh' | 'en'): string {
  const prompt = uiLang === 'en' ? 'Analyze the repository structure and summarize key modules' : '分析当前仓库目录结构并总结核心模块';
  const originBase = `${window.location.origin}${APP_BASE}`;
  if (lang === 'curl') {
    return [
      `curl -sS -X POST '${FULL_RPC_BASE}/agent.invoke' \\`,
      `  -H "Authorization: Bearer $APEX_API_KEY" \\`,
      `  -H 'Content-Type: application/json' \\`,
      `  -d '${JSON.stringify({ task: taskName, session_id: 'default', end_user_id: 'user-42', message: prompt }, null, 2)}'`,
    ].join('\n');
  }
  if (lang === 'ts') {
    return [
      `import { ApexClient } from '@apex-agent/sdk';`,
      `const client = new ApexClient({ baseUrl: '${originBase}', apiKey: process.env.APEX_API_KEY! });`,
      `const res = await client.callRpc('agent.invoke', {`,
      `  task: '${taskName}',`,
      `  session_id: 'default',`,
      `  end_user_id: 'user-42',`,
      `  message: '${prompt}',`,
      `});`,
      `console.log(res);`,
    ].join('\n');
  }
  if (lang === 'py') {
    return [
      `import os`,
      `from apex_sdk import ApexClient`,
      `client = ApexClient(base_url="${originBase}", api_key=os.environ["APEX_API_KEY"])`,
      `res = client.call_rpc("agent.invoke", {`,
      `    "task": "${taskName}",`,
      `    "session_id": "default",`,
      `    "end_user_id": "user-42",`,
      `    "message": "${prompt}",`,
      `})`,
      `print(res)`,
    ].join('\n');
  }
  return [
    `client := sdk.New("${originBase}", sdk.WithAPIKey(os.Getenv("APEX_API_KEY")))`,
    `var out sdk.InvokeResult`,
    `err := client.CallRPC(ctx, "agent.invoke", map[string]any{`,
    `    "task":        "${taskName}",`,
    `    "session_id":  "default",`,
    `    "end_user_id": "user-42",`,
    `    "message":     "${prompt}",`,
    `}, &out)`,
  ].join('\n');
}

function buildOpenAISnippet(lang: CodeLang, taskName: string, uiLang: 'zh' | 'en'): string {
  const prompt = uiLang === 'en' ? 'Summarize the current workspace structure' : '总结当前工作区的目录结构';
  const baseV1 = `${window.location.origin}${APP_BASE}/v1`;
  if (lang === 'curl') {
    return [
      `curl -N -sS -X POST '${baseV1}/chat/completions' \\`,
      `  -H "Authorization: Bearer $APEX_API_KEY" \\`,
      `  -H 'Content-Type: application/json' \\`,
      `  -d '{"model":"${taskName}","stream":true,"messages":[{"role":"user","content":"${prompt}"}]}'`,
    ].join('\n');
  }
  if (lang === 'ts') {
    return [
      `import OpenAI from 'openai';`,
      `const client = new OpenAI({ baseURL: '${baseV1}', apiKey: process.env.APEX_API_KEY });`,
      `const res = await client.chat.completions.create({`,
      `  model: '${taskName}',`,
      `  messages: [{ role: 'user', content: '${prompt}' }],`,
      `});`,
      `console.log(res.choices[0]?.message?.content);`,
    ].join('\n');
  }
  if (lang === 'py') {
    return [
      `import os`,
      `from openai import OpenAI`,
      `client = OpenAI(base_url="${baseV1}", api_key=os.environ["APEX_API_KEY"])`,
      `res = client.chat.completions.create(`,
      `    model="${taskName}",`,
      `    messages=[{"role": "user", "content": "${prompt}"}],`,
      `)`,
      `print(res.choices[0].message.content)`,
    ].join('\n');
  }
  return [
    `body := \`{"model":"${taskName}","messages":[{"role":"user","content":"${prompt}"}]}\``,
    `req, _ := http.NewRequest("POST", "${baseV1}/chat/completions", strings.NewReader(body))`,
    `req.Header.Set("Content-Type", "application/json")`,
    `req.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))`,
    `resp, err := (&http.Client{Timeout: 180 * time.Second}).Do(req)`,
  ].join('\n');
}

function schemaTypeText(s?: RPCMethodSchema): string {
  if (!s) return 'any';
  if (s.enum?.length) return s.enum.join(' | ');
  if (s.type === 'array') return `${schemaTypeText(s.items)}[]`;
  if (s.format) return `${s.type || 'string'} · ${s.format}`;
  return s.type || 'object';
}

const RPC_CATEGORY_DEFS = [
  { id: 'execution', zh: '执行与会话', en: 'Execution & Sessions', groups: ['agent', 'session', 'run', 'approval', 'team', 'copilot'] },
  { id: 'sandbox', zh: '通用沙箱与文件', en: 'Sandbox & Files', groups: ['sandbox', 'files'] },
  { id: 'capabilities', zh: '能力与存储', en: 'Capabilities & Storage', groups: ['skill', 'mcp', 'memory', 'workspace', 'artifact'] },
  { id: 'runtime', zh: '平台与配置', en: 'Runtime & Config', groups: ['model', 'gateway', 'template', 'envProfile', 'system'] },
  { id: 'automation', zh: '自动化集成', en: 'Automation', groups: ['trigger', 'webhook'] },
  { id: 'governance', zh: '鉴权与治理', en: 'Access & Governance', groups: ['auth', 'tenant', 'user', 'apiKey', 'audit'] },
] as const;

export function APIDocsPage({
  tasks,
  teams,
  section: controlledSection,
  onSectionChange,
  initialSection = 'rpc',
  standalone = false,
  brandName = 'Apex',
  theme,
  onToggleTheme,
  onOpenSignIn,
  onCopy,
}: {
  tasks: AXTask[];
  teams: AgentTeam[];
  section?: DocSection;
  onSectionChange?: (next: DocSection) => void;
  initialSection?: DocSection;
  standalone?: boolean;
  brandName?: string;
  theme?: 'light' | 'dark';
  onToggleTheme?: () => void;
  onOpenSignIn?: () => void;
  onCopy: (text: string) => void;
}) {
  const { lang: uiLang, toggleLang, t } = useI18n();
  const [uncontrolledSection, setUncontrolledSection] = useState<DocSection>(initialSection);
  useEffect(() => { setUncontrolledSection(initialSection); }, [initialSection]);
  const section = controlledSection ?? uncontrolledSection;
  const setSection = (next: DocSection) => {
    setUncontrolledSection(next);
    onSectionChange?.(next);
  };
  const [lang, setLang] = useState<CodeLang>('curl');
  const [selectedTask, setSelectedTask] = useState('');
  const [endpointQuery, setEndpointQuery] = useState('');
  const [rpcGroup, setRpcGroup] = useState('all');
  const [collapsedCats, setCollapsedCats] = useState<Record<string, boolean>>({ runtime: true, automation: true, governance: true });
  const [rpcMethods, setRpcMethods] = useState<RPCMethodDoc[]>([]);
  const [catalogFailed, setCatalogFailed] = useState(false);
  const [catalogReloadKey, setCatalogReloadKey] = useState(0);
  const [loadingRPC, setLoadingRPC] = useState(false);
  const [activeRPC, setActiveRPC] = useState<RPCMethodDoc | null>(null);
  const [openapiLang, setOpenapiLang] = useState<'zh' | 'en'>(uiLang);
  const [isDark, setIsDark] = useState(() => document.documentElement.classList.contains('dark'));
  const [specMD, setSpecMD] = useState('');
  const [loadingSpec, setLoadingSpec] = useState(false);

  const primaryTab = primaryTabForSection(section);
  const handlePrimaryTabChange = (next: PrimaryDocTab) => {
    setEndpointQuery('');
    if (next === 'api') setSection(section === 'protocols' || section === 'openapi' ? section : 'rpc');
    else if (next === 'sdks') setSection(section === 'a2a' ? 'a2a' : 'sdk');
    else if (next === 'skill') setSection('skill');
    else setSection('spec');
  };

  useEffect(() => { setOpenapiLang(uiLang); }, [uiLang]);

  useEffect(() => {
    if (section !== 'spec' || specMD) return;
    let active = true;
    setLoadingSpec(true);
    hubAPI.getSpec()
      .then((d) => { if (active) setSpecMD(d.markdown || ''); })
      .catch((e) => { if (active) setSpecMD(t('加载规范失败: {err}', 'Failed to load spec: {err}', { err: (e as Error).message })); })
      .finally(() => { if (active) setLoadingSpec(false); });
    return () => { active = false; };
  }, [section, specMD, t]);

  useEffect(() => {
    let active = true;
    setLoadingRPC(true);
    setCatalogFailed(false);
    fetchRPCCatalog(uiLang)
      .then((c) => {
        if (!active) return;
        const list = c.methods || [];
        setRpcMethods(list);
        setActiveRPC((prev) => (prev ? list.find((m) => m.method === prev.method) || prev : null));
      })
      .catch(() => { if (active) setCatalogFailed(true); })
      .finally(() => { if (active) setLoadingRPC(false); });
    return () => { active = false; };
  }, [uiLang, catalogReloadKey]);

  useEffect(() => {
    const obs = new MutationObserver(() => setIsDark(document.documentElement.classList.contains('dark')));
    obs.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    return () => obs.disconnect();
  }, []);

  const taskName = selectedTask || tasks[0]?.metadata.name || 'my-agent-1';
  const tenant = getActiveTenant() || 'default';
  const originBase = `${window.location.origin}${APP_BASE}`;
  const teamID = teams[0]?.id || 'my-team';

  const rpcGroups = useMemo(() => {
    const groups = new Map<string, number>();
    for (const method of rpcMethods) groups.set(method.group, (groups.get(method.group) ?? 0) + 1);
    return [{ value: 'all', label: t('全部方法', 'All methods'), count: rpcMethods.length },
      ...Array.from(groups, ([value, count]) => ({ value, label: value, count }))];
  }, [rpcMethods, t]);

  const categorizedRPCGroups = useMemo(() => {
    const counts = new Map<string, number>();
    for (const method of rpcMethods) counts.set(method.group, (counts.get(method.group) ?? 0) + 1);
    const assigned = new Set<string>();
    const sections: Array<{ id: string; label: string; items: Array<{ value: string; label: string; count: number }> }> = RPC_CATEGORY_DEFS.map((cat) => {
      const items = cat.groups
        .filter((g) => counts.has(g))
        .map((g) => {
          assigned.add(g);
          return { value: String(g), label: String(g), count: counts.get(g) ?? 0 };
        });
      return { id: String(cat.id), label: uiLang === 'zh' ? cat.zh : cat.en, items };
    }).filter((cat) => cat.items.length > 0);
    const otherItems = Array.from(counts.entries())
      .filter(([g]) => !assigned.has(g))
      .map(([value, count]) => ({ value, label: value, count }));
    if (otherItems.length > 0) {
      sections.push({ id: 'other', label: t('其他', 'Other'), items: otherItems });
    }
    return sections;
  }, [rpcMethods, uiLang, t]);

  const filteredRPCMethods = useMemo(() => {
    const q = endpointQuery.trim().toLowerCase();
    return rpcMethods.filter((m) => {
      if (rpcGroup !== 'all' && m.group !== rpcGroup) return false;
      if (!q) return true;
      return `${m.method} ${m.group} ${m.summary_zh} ${m.summary_en} ${m.description_zh || ''} ${m.description_en || ''}`.toLowerCase().includes(q);
    });
  }, [rpcMethods, rpcGroup, endpointQuery]);

  const protocolEndpoints = useMemo<EndpointRow[]>(() => [
    ['POST', `${FULL_RPC_BASE}/files/upload`, t('Multipart 上传多模态图片或 PDF 输入文件', 'Upload multimodal image or PDF input via multipart form')],
    ['POST', `${FULL_RPC_BASE}/sandbox/files/upload`, t('Multipart 上传沙箱临时输入文件，返回 file_ref', 'Upload temporary sandbox input file via multipart form and return file_ref')],
    ['GET', `${FULL_RPC_BASE}/files/artifacts/download?key=<key>`, t('下载产物二进制文件，inline=1 可在沙箱内预览', 'Download artifact binary; pass inline=1 for sandboxed preview')],
    ['POST', `${FULL_RPC_BASE}/files/workspaces/upload`, t('Multipart 上传工作环境文件或压缩包', 'Upload environment files or archive via multipart form')],
    ['POST', `${FULL_RPC_BASE}/files/skills/upload-zip`, t('Multipart 上传技能 Zip 包', 'Upload skill zip package via multipart form')],
    ['POST', `${FULL_RPC_BASE}/files/memories/upload`, t('Multipart 上传 Markdown 记忆文件', 'Upload Markdown memory file via multipart form')],
    ['GET', `${originBase}/v1/models`, t('OpenAI 兼容模型列表，每个运行中实例映射为一个模型', 'OpenAI-compatible models list')],
    ['POST', `${originBase}/v1/chat/completions`, t('OpenAI 兼容对话接口，支持流式、图片与 PDF 多模态及 response_format', 'OpenAI-compatible chat completions with streaming, image/PDF multimodal, and response_format')],
    ['GET', `${originBase}/a2a/${tenant}/${taskName}/.well-known/agent-card.json`, t('A2A v1.0.0 Agent Card 发现端点', 'A2A v1.0.0 Agent Card discovery')],
    ['POST', `${originBase}/a2a/${tenant}/${taskName}`, t('A2A v1.0.0 JSON-RPC 调用端点', 'A2A v1.0.0 JSON-RPC endpoint')],
    ['GET', `${FULL_RPC_BASE}/docs/agent-skill.zip`, t('下载 Coding Agent 接入 Skill 压缩包，内置动态 OpenAPI 探针脚本', 'Download Coding Agent integration Skill zip with live OpenAPI probe script')],
    ['GET', `${FULL_RPC_BASE}/docs/agent-skill/SKILL.md`, t('获取渲染后的 Agent Skill 主说明文档', 'Fetch rendered Agent Skill SKILL.md markdown')],
  ], [originBase, tenant, taskName, t]);

  const filteredProtocols = useMemo(() => {
    const q = endpointQuery.trim().toLowerCase();
    if (!q) return protocolEndpoints;
    return protocolEndpoints.filter(([method, url, summary]) => `${method} ${url} ${summary}`.toLowerCase().includes(q));
  }, [protocolEndpoints, endpointQuery]);

  const rpcDocsURL = `${FULL_RPC_BASE}/docs?lang=${openapiLang}&theme=${isDark ? 'dark' : 'light'}`;
  const brandSlug = useMemo(
    () => brandName.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || 'apex',
    [brandName],
  );
  const skillSlug = useMemo(
    () => (brandSlug.endsWith('-agent') ? brandSlug : `${brandSlug}-agent`),
    [brandSlug],
  );
  const skillZipURL = `${FULL_RPC_BASE}/docs/agent-skill.zip`;
  const skillMDURL = `${FULL_RPC_BASE}/docs/agent-skill/SKILL.md`;
  const agentSkillPrompt = useMemo(
    () => buildAgentSkillPrompt(brandName, skillZipURL, skillMDURL, uiLang),
    [brandName, skillZipURL, skillMDURL, uiLang],
  );
  const snippet = useMemo(() => {
    if (section === 'protocols') return buildOpenAISnippet(lang, taskName, uiLang);
    return buildRPCSnippet(lang, taskName, uiLang);
  }, [section, lang, taskName, uiLang]);

  const activeRPCCurl = useMemo(() => (activeRPC ? buildRPCCurl(activeRPC, taskName, teamID) : ''), [activeRPC, taskName, teamID]);

  const activeRPCFields = useMemo(() => {
    if (!activeRPC?.input_schema?.properties) return [];
    const reqSet = new Set(activeRPC.input_schema.required || []);
    return Object.entries(activeRPC.input_schema.properties).map(([name, prop]) => ({
      name,
      type: schemaTypeText(prop),
      required: reqSet.has(name),
      desc: prop.description || '',
    }));
  }, [activeRPC]);

  const primaryTabItems = useMemo(() => [
    { id: 'api' as const, icon: Braces, label: t('API 参考', 'API Reference') },
    { id: 'sdks' as const, icon: Package, label: t('A2A 与 SDK', 'A2A & SDKs') },
    { id: 'skill' as const, icon: Sparkles, label: 'Agent Skill' },
    { id: 'spec' as const, icon: BookOpen, label: t('开发规范', 'Dev Spec') },
  ], [t]);

  const apiSubItems = useMemo(() => [
    { id: 'rpc' as const, label: 'JSON-RPC v1' },
    { id: 'protocols' as const, label: t('协议与文件', 'Protocols & Files') },
    { id: 'openapi' as const, label: t('在线调试', 'Interactive') },
  ], [t]);

  const sdkSubItems = useMemo(() => [
    { id: 'sdk' as const, label: t('SDK 集成', 'SDKs') },
    { id: 'a2a' as const, label: 'A2A v1.0' },
  ], [t]);

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <header className="shrink-0 border-b border-zinc-200/80 bg-white px-4 pt-3.5 sm:px-6 dark:border-zinc-800/90 dark:bg-[#12151E]">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-wrap items-center gap-2.5">
            {standalone && (
              <>
                <a
                  href={APP_HOME}
                  title={t('返回控制台', 'Back to Console')}
                  className="inline-flex items-center gap-2 text-[17px] leading-none font-semibold tracking-tight text-zinc-950 transition hover:text-indigo-600 dark:text-zinc-50 dark:hover:text-indigo-400"
                >
                  <BrandMark className="h-[18px] w-auto shrink-0 text-zinc-950 dark:text-zinc-50" />
                  <span>{brandName}</span>
                </a>
                <span aria-hidden="true" className="h-4 w-px bg-zinc-200 dark:bg-zinc-800" />
              </>
            )}
            <h1 className="text-[17px] leading-none font-semibold tracking-tight text-zinc-950 dark:text-zinc-50">{t('开发者文档', 'Developer Docs')}</h1>
            <button
              type="button"
              onClick={() => onCopy(FULL_RPC_BASE)}
              title={t('点击复制 RPC 地址', 'Click to copy RPC URL')}
              className="hidden max-w-full items-center gap-2 rounded-md border border-zinc-200/80 bg-[#F7F8FB] px-2.5 py-1 font-mono text-[11px] text-zinc-600 transition hover:border-zinc-300 hover:text-zinc-900 sm:inline-flex dark:border-zinc-800 dark:bg-[#0D1017] dark:text-zinc-300 dark:hover:border-zinc-700"
            >
              <span className="truncate">{FULL_RPC_BASE}</span>
              <Copy className="h-3 w-3 shrink-0 opacity-65" />
            </button>
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
            {section === 'openapi' ? (
              <>
                {!standalone && <Tabs value={openapiLang} onChange={setOpenapiLang} items={[{ id: 'zh', label: '中文' }, { id: 'en', label: 'English' }]} />}
                <a href={`${FULL_RPC_BASE}/openapi.json?lang=${openapiLang}`} download={`${brandSlug}-rpc-${openapiLang}.json`} className="inline-flex h-7 items-center gap-1 rounded-md border border-zinc-200 bg-white px-2.5 text-[11px] font-medium text-zinc-700 transition hover:bg-zinc-50 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-200"><Download className="h-3 w-3" /> OpenAPI</a>
                <a href={rpcDocsURL} target="_blank" rel="noreferrer" className="inline-flex h-7 items-center gap-1 rounded-md border border-zinc-200 bg-white px-2.5 text-[11px] font-medium text-zinc-700 transition hover:bg-zinc-50 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-200"><ExternalLink className="h-3 w-3" /> {t('新窗口', 'Pop out')}</a>
              </>
            ) : section === 'spec' ? (
              <Btn size="xs" disabled={!specMD} onClick={() => onCopy(specMD)}><Copy className="h-3 w-3" /> {t('复制 Markdown', 'Copy Markdown')}</Btn>
            ) : section === 'skill' ? (
              <a href={skillZipURL} download={`${skillSlug}.zip`} className="inline-flex h-7 items-center gap-1 rounded-md border border-indigo-200/80 bg-indigo-50/80 px-2.5 text-[11px] font-medium text-indigo-700 transition hover:bg-indigo-100 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300"><Download className="h-3 w-3" /> {skillSlug}.zip</a>
            ) : tasks.length > 0 ? (
              <InstancePicker
                tasks={tasks}
                value={taskName}
                onChange={(next) => { if (next) setSelectedTask(next); }}
                className="w-52"
              />
            ) : null}
            {standalone && (
              <>
                {(section === 'openapi' || section === 'spec' || section === 'skill' || tasks.length > 0) && (
                  <span aria-hidden="true" className="hidden h-4 w-px bg-zinc-200 sm:inline-block dark:bg-zinc-800" />
                )}
                <button
                  type="button"
                  onClick={toggleLang}
                  title={t('Switch to English', '切换为中文')}
                  aria-label={t('Switch to English', '切换为中文')}
                  className="inline-flex h-7 items-center gap-1 rounded-md border border-zinc-200 bg-white px-2 text-[11px] font-medium text-zinc-600 transition hover:bg-zinc-50 hover:text-zinc-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  <Languages className="h-3.5 w-3.5 shrink-0" />
                  <span>{uiLang === 'en' ? '中文' : 'EN'}</span>
                </button>
                {onToggleTheme && (
                  <button
                    type="button"
                    onClick={onToggleTheme}
                    title={(theme === 'dark' || isDark) ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
                    aria-label={(theme === 'dark' || isDark) ? t('切换到亮色模式', 'Switch to light mode') : t('切换到深色模式', 'Switch to dark mode')}
                    className="grid h-7 w-7 place-items-center rounded-md border border-zinc-200 bg-white text-zinc-600 transition hover:bg-zinc-50 hover:text-zinc-900 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-300 dark:hover:bg-zinc-800"
                  >
                    {(theme === 'dark' || isDark) ? <Sun className="h-3.5 w-3.5 text-amber-500" /> : <Moon className="h-3.5 w-3.5" />}
                  </button>
                )}
                {onOpenSignIn && (
                  <Btn variant="primary" size="xs" onClick={onOpenSignIn}>
                    <LogIn className="h-3.5 w-3.5" /> {t('登录控制台', 'Sign In')}
                  </Btn>
                )}
              </>
            )}
          </div>
        </div>

        {/* Navigation bar: compact dropdown on mobile, 4 primary tabs + inline sub-toggle on sm+ */}
        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 pb-2.5 sm:pb-0">
          <div className="w-full sm:hidden">
            <Select
              ariaLabel={t('文档分类', 'Docs section')}
              value={section}
              searchable={false}
              onChange={(v) => { setSection(v as DocSection); setEndpointQuery(''); }}
              options={[
                { value: 'rpc', label: t('API 参考 · JSON-RPC v1', 'API Reference · JSON-RPC v1') },
                { value: 'protocols', label: t('API 参考 · 协议与文件', 'API Reference · Protocols & Files') },
                { value: 'openapi', label: t('API 参考 · 在线调试', 'API Reference · Interactive') },
                { value: 'sdk', label: t('A2A 与 SDK · SDK 集成', 'A2A & SDKs · SDKs') },
                { value: 'a2a', label: t('A2A 与 SDK · A2A v1.0', 'A2A & SDKs · A2A v1.0') },
                { value: 'skill', label: 'Agent Skill' },
                { value: 'spec', label: t('开发规范', 'Dev Spec') },
              ]}
            />
          </div>
          <div className="hidden sm:block">
            <Tabs variant="underline" nowrap value={primaryTab} onChange={handlePrimaryTabChange} items={primaryTabItems} />
          </div>
          <div className="hidden pb-2 sm:block">
            {primaryTab === 'api' && (
              <Tabs
                value={section === 'protocols' || section === 'openapi' ? section : 'rpc'}
                onChange={(next) => { setSection(next); setEndpointQuery(''); }}
                items={apiSubItems}
              />
            )}
            {primaryTab === 'sdks' && (
              <Tabs
                value={section === 'a2a' ? 'a2a' : 'sdk'}
                onChange={(next) => { setSection(next); setEndpointQuery(''); }}
                items={sdkSubItems}
              />
            )}
          </div>
        </div>
      </header>

      {section === 'a2a' ? (
        <A2ADocsSection
          brandName={brandName}
          originBase={originBase}
          tenant={tenant}
          taskName={taskName}
          lang={lang}
          onLangChange={setLang}
          onCopy={onCopy}
        />
      ) : section === 'skill' ? (
        <AgentSkillSection brandName={brandName} skillSlug={skillSlug} onCopy={onCopy} />
      ) : section === 'spec' ? (
        <div className="flex-1 overflow-y-auto px-4 py-5 sm:px-6">
          <div className="mx-auto max-w-4xl">
            <div className="rounded-xl border border-zinc-200/80 bg-white p-6 dark:border-zinc-800/80 dark:bg-[#151822]">
              {loadingSpec ? <Spinner /> : <MarkdownView content={specMD} onCopy={onCopy} />}
            </div>
          </div>
        </div>
      ) : section === 'sdk' ? (
        <SDKPage tasks={tasks} selectedTask={taskName} embedded onCopy={onCopy} />
      ) : section === 'openapi' ? (
        <div className="flex-1 overflow-hidden bg-white dark:bg-[#0D1017]">
          <iframe key={`${openapiLang}-${isDark}`} title={`${brandName} Interactive RPC Reference`} src={`${rpcDocsURL}&embed=1`} className="h-full w-full border-0" />
        </div>
      ) : section === 'rpc' ? (
        <div className="mx-auto grid min-h-0 w-full max-w-[1800px] flex-1 grid-cols-1 overflow-y-auto lg:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)] lg:overflow-hidden xl:grid-cols-[216px_minmax(0,1.25fr)_minmax(0,1fr)]">
          <nav aria-label={t('方法分组', 'Method groups')} className="hidden overflow-y-auto border-r border-zinc-200/80 bg-white p-3 dark:border-zinc-800/90 dark:bg-[#12151E] xl:block">
            <h2 className="px-3 pt-2 pb-2 text-[11px] font-semibold tracking-wider text-zinc-500 uppercase dark:text-zinc-400">{t('方法分组', 'Method groups')}</h2>
            <button
              type="button"
              aria-pressed={rpcGroup === 'all'}
              onClick={() => setRpcGroup('all')}
              className={`mb-2 flex w-full items-center justify-between gap-2 rounded-lg px-3 py-2 text-left text-[12.5px] transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 ${rpcGroup === 'all'
                ? 'bg-indigo-50 font-semibold text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-300 dark:hover:bg-zinc-800/60'}`}
            >
              <span className="truncate">{t('全部方法', 'All methods')}</span>
              <span className={`font-mono text-[11px] tabular-nums ${rpcGroup === 'all' ? 'text-indigo-700 dark:text-indigo-300' : 'text-zinc-500 dark:text-zinc-400'}`}>{rpcMethods.length}</span>
            </button>
            <div className="space-y-1.5">
              {categorizedRPCGroups.map((cat) => {
                const hasSelected = cat.items.some((it) => it.value === rpcGroup);
                const isOpen = Boolean(endpointQuery.trim()) || hasSelected || !collapsedCats[cat.id];
                const catCount = cat.items.reduce((sum, it) => sum + it.count, 0);
                return (
                  <div key={cat.id}>
                    <button
                      type="button"
                      aria-expanded={isOpen}
                      onClick={() => setCollapsedCats((prev) => ({ ...prev, [cat.id]: isOpen }))}
                      className="flex w-full items-center justify-between gap-1.5 rounded-md px-2.5 py-1.5 text-left text-[11px] font-semibold text-zinc-500 transition hover:bg-zinc-100/80 hover:text-zinc-800 dark:text-zinc-400 dark:hover:bg-zinc-800/50 dark:hover:text-zinc-200"
                    >
                      <span className="inline-flex items-center gap-1 truncate">
                        {isOpen ? <ChevronDown className="h-3 w-3 shrink-0" /> : <ChevronRight className="h-3 w-3 shrink-0" />}
                        <span className="truncate">{cat.label}</span>
                      </span>
                      <span className="font-mono text-[11px] font-normal text-zinc-400 dark:text-zinc-500">{catCount}</span>
                    </button>
                    {isOpen && (
                      <div className="mt-0.5 space-y-0.5 pl-2">
                        {cat.items.map(({ value, label, count }) => (
                          <button key={value} type="button" aria-pressed={value === rpcGroup} onClick={() => setRpcGroup(value)}
                            className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-[12.5px] transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 ${value === rpcGroup
                              ? 'bg-indigo-50 font-semibold text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300'
                              : 'text-zinc-700 hover:bg-zinc-100 dark:text-zinc-300 dark:hover:bg-zinc-800/60'}`}>
                            <span className="truncate">{label}</span>
                            <span className={`font-mono text-[11px] tabular-nums ${value === rpcGroup ? 'text-indigo-700 dark:text-indigo-300' : 'text-zinc-500 dark:text-zinc-400'}`}>{count}</span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </nav>
          <section className="flex min-w-0 flex-col gap-4 p-4 sm:p-5 lg:min-h-0">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h2 className="text-[15px] font-semibold text-zinc-900 dark:text-zinc-100">{t('方法目录', 'Method reference')} <span className="ml-1 font-mono text-xs font-normal text-zinc-500 dark:text-zinc-400">{filteredRPCMethods.length}</span></h2>
              <Select ariaLabel={t('方法分组', 'Method group')} className="w-40 xl:hidden" value={rpcGroup} options={rpcGroups} onChange={setRpcGroup} searchable />
              <SearchInput value={endpointQuery} onChange={setEndpointQuery} placeholder={t('搜索方法名或说明', 'Search methods or summaries')} className="w-full sm:w-60" />
            </div>
            <div key={rpcGroup + ':' + endpointQuery} className={`${CLS.card} max-h-[60vh] overflow-y-auto lg:max-h-none`}>
              {loadingRPC ? (
                <div className="flex items-center justify-center gap-2 py-12 text-xs text-zinc-500 dark:text-zinc-400">
                  <Loader2 className="h-4 w-4 animate-spin text-indigo-500" /> {t('正在加载方法目录...', 'Loading method catalog...')}
                </div>
              ) : catalogFailed ? (
                <div role="alert" className="flex flex-col items-center justify-center gap-3 px-4 py-10 text-center">
                  <p className="text-xs text-red-600 dark:text-red-400">{t('方法目录加载失败，请重试。', 'Could not load the method catalog.')}</p>
                  <Btn size="xs" onClick={() => setCatalogReloadKey((n) => n + 1)}>
                    <RefreshCw className="h-3 w-3" /> {t('重试', 'Retry')}
                  </Btn>
                </div>
              ) : filteredRPCMethods.length === 0 ? (
                <div className="px-4 py-10 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('没有匹配的方法', 'No matching RPC methods')}</div>
              ) : (
                <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                  {filteredRPCMethods.map((m) => (
                    <button
                      key={m.method}
                      type="button"
                      onClick={() => setActiveRPC(m)}
                      className="group flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition hover:bg-zinc-50/90 dark:hover:bg-white/[0.03]"
                    >
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center gap-2">
                          <code className="truncate font-mono text-[13px] font-semibold text-zinc-900 group-hover:text-indigo-600 dark:text-zinc-100 dark:group-hover:text-indigo-400">{m.method}</code>
                          {m.streaming && <Badge tone="violet" mono>SSE</Badge>}
                        </div>
                        <p className="text-xs leading-5 text-zinc-500 dark:text-zinc-400">{uiLang === 'zh' ? m.summary_zh : m.summary_en}</p>
                      </div>
                      <div className="flex shrink-0 items-center gap-3">
                        <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{m.scope}</span>
                        <ArrowUpRight size={15} className="text-zinc-400 transition group-hover:text-indigo-600 dark:group-hover:text-indigo-400" />
                      </div>
                    </button>
                  ))}
                </div>
              )}
            </div>
          </section>
          <section className="min-w-0 space-y-4 border-zinc-200/80 p-4 sm:p-5 lg:overflow-y-auto lg:border-l dark:border-zinc-800">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('快速调用示例', 'Quickstart')}</h2>
              <Tabs value={lang} onChange={setLang} items={[{ id: 'curl', label: 'cURL' }, { id: 'ts', label: 'TypeScript' }, { id: 'py', label: 'Python' }, { id: 'go', label: 'Go' }]} />
            </div>
            <DocsCode code={snippet} lang={lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : lang === 'ts' ? 'typescript' : 'go'} onCopy={onCopy} />
            <div className={`${CLS.card} space-y-2 p-4 text-[13px] leading-6 text-zinc-600 dark:text-zinc-300`}>
              <div className="font-semibold text-zinc-900 dark:text-zinc-100">{t('协议约定', 'Protocol Conventions')}</div>
              <div>• {t('向 POST /rpc/v1/{domain}.{action} 发送 JSON 请求体。', 'Every action uses POST /rpc/v1/{domain}.{action} with a single JSON body.')}</div>
              <div>• {t('成功时读取 data，失败时查看 error.code 和 error.message。', 'Read data on success or error.code and error.message on failure.')}</div>
              <div>• {t('租户与终端用户隔离可直接写在 Body 的 tenant 和 end_user_id 字段，也支持 X-Tenant-ID 与 X-End-User-Id 请求头。', 'Pass tenant and end_user_id in the JSON body or via X-Tenant-ID and X-End-User-Id headers.')}</div>
            </div>
            <div className={`${CLS.card} space-y-2.5 p-4 text-xs`}>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 font-semibold text-zinc-900 dark:text-zinc-100">
                  <Sparkles className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
                  <span>{t('直接发给 Agent 的提示词', 'Prompt for Your Coding Agent')}</span>
                </div>
                <div className="flex items-center gap-1.5">
                  <Btn size="xs" variant="secondary" onClick={() => onCopy(agentSkillPrompt)}><Copy className="h-3 w-3" /> {t('复制提示词', 'Copy Prompt')}</Btn>
                  <Btn size="xs" variant="ghost" onClick={() => setSection('skill')}>{t('查看 Skill', 'View Skill')}</Btn>
                </div>
              </div>
              <div className="rounded-lg border border-zinc-200/70 bg-[#F7F8FB] px-3 py-2.5 dark:border-zinc-800 dark:bg-[#0D1017]">
                <p className="leading-5 text-zinc-700 select-all dark:text-zinc-300">
                  {agentSkillPrompt}
                </p>
              </div>
            </div>
          </section>
        </div>
      ) : (
        <div className="flex-1 overflow-x-hidden overflow-y-auto px-4 py-5 sm:px-6">
          <div className="mx-auto grid max-w-[1600px] grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.12fr)_minmax(0,0.88fr)]">
            <div className="min-w-0 space-y-3.5">
              <div className="flex items-center justify-between gap-2">
                <div className="text-xs font-medium text-zinc-500 dark:text-zinc-400">{t('文件传输、OpenAI 与 A2A 兼容端点', 'Binary Transfer, OpenAI & A2A Endpoints')}</div>
                <SearchInput value={endpointQuery} onChange={setEndpointQuery} placeholder={t('搜索端点...', 'Filter endpoints...')} className="w-56" />
              </div>
              <div className={`${CLS.card} divide-y divide-zinc-100 overflow-hidden dark:divide-zinc-800/80`}>
                {filteredProtocols.map(([method, url, summary]) => (
                  <div key={`${method}-${url}`} className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="min-w-0 space-y-1">
                      <div className="flex items-center gap-2">
                        <Badge tone={methodTone(method)} mono>{method}</Badge>
                        <code className="truncate font-mono text-xs text-zinc-900 dark:text-zinc-100">{url}</code>
                      </div>
                      <div className="text-xs text-zinc-500 dark:text-zinc-400">{summary}</div>
                    </div>
                    <Btn size="xs" aria-label={t('复制端点地址', 'Copy endpoint URL')} onClick={() => onCopy(url)}><Copy className="h-3 w-3" /></Btn>
                  </div>
                ))}
              </div>
            </div>
            <div className="min-w-0 space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('OpenAI 兼容调用示例', 'OpenAI-Compatible Example')}</h2>
                <Tabs value={lang} onChange={setLang} items={[{ id: 'curl', label: 'cURL' }, { id: 'ts', label: 'TypeScript' }, { id: 'py', label: 'Python' }, { id: 'go', label: 'Go' }]} />
              </div>
              <DocsCode code={snippet} lang={lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : lang === 'ts' ? 'typescript' : 'go'} onCopy={onCopy} />
            </div>
          </div>
        </div>
      )}

      <Modal
        open={Boolean(activeRPC)}
        title={activeRPC ? `POST /rpc/v1/${activeRPC.method}` : ''}
        wide
        onClose={() => setActiveRPC(null)}
        footer={<Btn variant="primary" onClick={() => setActiveRPC(null)}>{t('关闭', 'Close')}</Btn>}
      >
        {activeRPC && (
          <div className="space-y-4 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={activeRPC.streaming ? 'violet' : 'indigo'} mono>{activeRPC.streaming ? 'SSE STREAM' : 'POST JSON-RPC'}</Badge>
              <Badge tone={activeRPC.scope === 'public' ? 'slate' : activeRPC.scope === 'invoke' ? 'emerald' : 'amber'}>scope: {activeRPC.scope}</Badge>
              <span className="font-medium text-zinc-800 dark:text-zinc-200">{uiLang === 'zh' ? activeRPC.summary_zh : activeRPC.summary_en}</span>
            </div>
            {(uiLang === 'zh' ? activeRPC.description_zh : activeRPC.description_en) && (
              <p className="text-zinc-600 dark:text-zinc-400">{uiLang === 'zh' ? activeRPC.description_zh : activeRPC.description_en}</p>
            )}
            {activeRPCFields.length > 0 && (
              <div className="overflow-hidden rounded-lg border border-zinc-200 dark:border-zinc-800">
                <div className="border-b border-zinc-200 bg-[#F7F8FB] px-3 py-2 font-semibold text-zinc-700 dark:border-zinc-800 dark:bg-[#12151E] dark:text-zinc-300">
                  {t('请求参数', 'Request Fields')}
                </div>
                <div className="max-h-64 overflow-y-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-zinc-100 text-[11px] text-zinc-600 dark:border-zinc-800 dark:text-zinc-400">
                      <tr>
                        <th className="px-3 py-1.5 font-medium">{t('字段', 'Field')}</th>
                        <th className="px-3 py-1.5 font-medium">{t('类型', 'Type')}</th>
                        <th className="px-3 py-1.5 font-medium">{t('必填', 'Required')}</th>
                        <th className="px-3 py-1.5 font-medium">{t('说明', 'Description')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                      {activeRPCFields.map((f) => (
                        <tr key={f.name}>
                          <td className="px-3 py-1.5 font-mono text-zinc-900 dark:text-zinc-100">{f.name}</td>
                          <td className="px-3 py-1.5 font-mono text-zinc-600 dark:text-zinc-400">{f.type}</td>
                          <td className="px-3 py-1.5">{f.required ? <Badge tone="red">{t('是', 'Yes')}</Badge> : <span className="text-zinc-500 dark:text-zinc-400">{t('否', 'No')}</span>}</td>
                          <td className="px-3 py-1.5 text-zinc-600 dark:text-zinc-300">{f.desc || '-'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
            <DocsCode title="cURL" code={activeRPCCurl} lang="bash" onCopy={onCopy} />
          </div>
        )}
      </Modal>
    </div>
  );
}
