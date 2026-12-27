import { useEffect, useMemo, useState } from 'react';
import { Copy, Download, FileCode2, FileText, FolderArchive, MessageSquareText, RefreshCw, Sparkles, Terminal } from 'lucide-react';
import { DocsCode } from '../components/DocsCode';
import { MarkdownView } from '../components/MarkdownView';
import { Badge, Btn, CLS, Spinner, Tabs } from '../components/ui';
import { FULL_RPC_BASE } from '../lib/api';
import { useI18n } from '../lib/i18n';

type ShellInstallScope = 'project' | 'global';

export function buildAgentSkillPrompt(
  brandName: string,
  skillZipURL: string,
  skillMDURL: string,
  uiLang: 'zh' | 'en',
): string {
  if (uiLang === 'en') {
    return `Download and unzip ${skillZipURL} into .agents/skills/, or fetch ${skillMDURL} directly. Read SKILL.md, run the bundled probe script to inspect live OpenAPI schemas and parameter definitions from this server before writing code, and help me configure and integrate ${brandName} Agents into this project.`;
  }
  return `请通过 curl 下载并解压 ${skillZipURL} 到 .agents/skills/，或直接读取 ${skillMDURL}。阅读其中的 SKILL.md，编写代码前先运行包内探针脚本从当前环境动态拉取最新 OpenAPI 契约与参数定义，然后帮我完成 ${brandName} 的 Agent 配置与业务接入。`;
}

export function AgentSkillSection({
  brandName = 'Apex',
  skillSlug,
  onCopy,
}: {
  brandName?: string;
  skillSlug: string;
  onCopy: (text: string) => void;
}) {
  const { lang: uiLang, t } = useI18n();
  const [installScope, setInstallScope] = useState<ShellInstallScope>('project');
  const [skillMD, setSkillMD] = useState('');
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);

  const skillZipURL = `${FULL_RPC_BASE}/docs/agent-skill.zip`;
  const skillMDURL = `${FULL_RPC_BASE}/docs/agent-skill/SKILL.md`;
  const catalogURL = `${FULL_RPC_BASE}/catalog`;
  const openAPIURL = `${FULL_RPC_BASE}/openapi.json?lang=zh`;

  const agentPrompt = useMemo(
    () => buildAgentSkillPrompt(brandName, skillZipURL, skillMDURL, uiLang),
    [brandName, skillZipURL, skillMDURL, uiLang],
  );

  const loadSkillPreview = () => {
    setLoading(true);
    setLoadFailed(false);
    fetch(skillMDURL, { headers: { Accept: 'text/markdown, text/plain' } })
      .then((res) => {
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        return res.text();
      })
      .then((text) => setSkillMD(text))
      .catch(() => setLoadFailed(true))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    let active = true;
    setLoading(true);
    setLoadFailed(false);
    fetch(skillMDURL, { headers: { Accept: 'text/markdown, text/plain' } })
      .then((res) => {
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        return res.text();
      })
      .then((text) => { if (active) setSkillMD(text); })
      .catch(() => { if (active) setLoadFailed(true); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [skillMDURL]);

  const installSnippet = useMemo(() => {
    const targetDir = installScope === 'global' ? '~/.agents/skills' : '.agents/skills';
    return [
      `mkdir -p ${targetDir}`,
      `curl -fsSL '${skillZipURL}' -o /tmp/${skillSlug}.zip`,
      `unzip -oq /tmp/${skillSlug}.zip -d ${targetDir} && rm -f /tmp/${skillSlug}.zip`,
    ].join(' && \\\n  ');
  }, [installScope, skillZipURL, skillSlug]);

  const bundledFiles = useMemo(() => [
    {
      path: `${skillSlug}/SKILL.md`,
      icon: Sparkles,
      desc: t('主入口流程：接入选型、动态契约预检、Agent 配置与业务系统上线验收', 'Main workflow covering routing, live schema preflight, Agent setup, and production checklist'),
    },
    {
      path: `${skillSlug}/scripts/cloud_agent_probe.py`,
      icon: Terminal,
      desc: t('零依赖探针脚本：支持 health、catalog、describe、search、spec、runtimes、smoke 与 verify-webhook', 'Zero-dependency probe CLI supporting health, catalog, describe, search, spec, runtimes, smoke, and verify-webhook'),
    },
    {
      path: `${skillSlug}/references/agent-setup-and-runtimes.md`,
      icon: FileText,
      desc: t('四实体解耦架构、默认按需沙箱 Harness、ACP 与 cli-json 自定义运行时接入契约', 'Four-entity decoupling, lazy-sandbox Harness, and custom ACP or cli-json runtime specs'),
    },
    {
      path: `${skillSlug}/references/api-and-sdk.md`,
      icon: FileCode2,
      desc: t('Action JSON-RPC v1、SSE 流式续订、二进制传输、Go / TS / Python SDK、OpenAI 与 A2A v1.0', 'Action JSON-RPC v1, SSE resume, binary transfer, Go/TS/Python SDKs, OpenAI, and A2A v1.0'),
    },
    {
      path: `${skillSlug}/references/events-hitl-and-production.md`,
      icon: FileText,
      desc: t('终端用户隔离、Webhook HMAC 验签、HITL 审批、入站触发器与多 Agent 协作实践', 'End-user isolation, Webhook HMAC verification, HITL approvals, inbound triggers, and teams'),
    },
  ], [skillSlug, t]);

  return (
    <div className="flex-1 overflow-y-auto px-4 py-5 sm:px-6">
      <div className="mx-auto max-w-6xl space-y-5">
        <div className={`${CLS.card} flex flex-wrap items-center justify-between gap-4 p-5`}>
          <div className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-indigo-50 text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-400">
                <FolderArchive className="h-4 w-4" />
              </div>
              <h2 className="text-base font-semibold text-zinc-900 dark:text-zinc-100">
                {t('Coding Agent 接入 Skill 包', 'Coding Agent Integration Skill')}
              </h2>
              <Badge mono size="md">{skillSlug}.zip</Badge>
              <Badge tone="emerald">{t('实时 OpenAPI 驱动', 'Live OpenAPI Driven')}</Badge>
            </div>
            <p className="text-xs leading-5 text-zinc-500 dark:text-zinc-400">
              {t(
                '适用于 Antigravity、Claude Code、Codex、OpenCode 等支持 .agents/skills/ 规范的智能体。下载时自动注入当前服务地址，并在执行前实时拉取 OpenAPI 契约与最新参数档位。',
                'Compatible with Antigravity, Claude Code, Codex, OpenCode, and other agents supporting .agents/skills/. Preconfigured with this server URL and live OpenAPI schema discovery.',
              )}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Btn variant="primary" size="sm" onClick={() => onCopy(agentPrompt)}>
              <Copy className="h-3.5 w-3.5" />
              {t('复制 Agent 提示词', 'Copy Agent Prompt')}
            </Btn>
            <a
              href={skillZipURL}
              download={`${skillSlug}.zip`}
              className="inline-flex h-8 items-center gap-1.5 rounded-md border border-zinc-200 bg-white px-3 text-xs font-medium text-zinc-700 transition hover:bg-zinc-50 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-200 dark:hover:bg-zinc-800"
            >
              <Download className="h-3.5 w-3.5" />
              {t('下载 Skill Zip', 'Download Skill Zip')}
            </a>
            <Btn size="sm" disabled={!skillMD} onClick={() => onCopy(skillMD)}>
              <Copy className="h-3.5 w-3.5" />
              {t('复制 SKILL.md', 'Copy SKILL.md')}
            </Btn>
          </div>
        </div>

        <div className={`${CLS.card} space-y-3 p-5`}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <MessageSquareText className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />
              <h3 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
                {t('直接发给 Agent 的提示词', 'Ready-to-Use Prompt for Your Agent')}
              </h3>
            </div>
            <Btn size="xs" variant="secondary" onClick={() => onCopy(agentPrompt)}>
              <Copy className="h-3 w-3" />
              {t('一键复制', 'Copy Prompt')}
            </Btn>
          </div>
          <div className="rounded-lg border border-zinc-200/70 bg-[#F7F8FB] px-4 py-3 dark:border-zinc-800 dark:bg-[#0D1017]">
            <p className="max-w-[68ch] text-[13px] leading-6 text-zinc-800 select-all dark:text-zinc-200">
              {agentPrompt}
            </p>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1.15fr)_minmax(0,0.85fr)]">
          <div className="min-w-0 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
                {t('终端手动安装', 'CLI Install')}
              </h3>
              <Tabs
                value={installScope}
                onChange={setInstallScope}
                items={[
                  { id: 'project', label: t('项目目录', 'Project') },
                  { id: 'global', label: t('全局目录', 'Global') },
                ]}
              />
            </div>
            <DocsCode
              title={t('终端安装命令', 'Shell Install Command')}
              code={installSnippet}
              lang="bash"
              onCopy={onCopy}
            />
            <div className={`${CLS.card} space-y-2 p-4 text-xs leading-5 text-zinc-600 dark:text-zinc-400`}>
              <div className="font-semibold text-zinc-900 dark:text-zinc-100">
                {t('公开动态发现端点', 'Public Live Discovery Endpoints')}
              </div>
              <div className="flex items-center justify-between gap-2">
                <code className="truncate font-mono text-xs text-zinc-800 dark:text-zinc-200">{skillZipURL}</code>
                <Btn size="xs" aria-label={t('复制 Skill Zip 地址', 'Copy Skill Zip URL')} onClick={() => onCopy(skillZipURL)}><Copy className="h-3 w-3" /></Btn>
              </div>
              <div className="flex items-center justify-between gap-2">
                <code className="truncate font-mono text-xs text-zinc-800 dark:text-zinc-200">{skillMDURL}</code>
                <Btn size="xs" aria-label={t('复制 SKILL.md 地址', 'Copy SKILL.md URL')} onClick={() => onCopy(skillMDURL)}><Copy className="h-3 w-3" /></Btn>
              </div>
              <div className="flex items-center justify-between gap-2">
                <code className="truncate font-mono text-xs text-zinc-800 dark:text-zinc-200">{openAPIURL}</code>
                <Btn size="xs" aria-label={t('复制 OpenAPI 地址', 'Copy OpenAPI URL')} onClick={() => onCopy(openAPIURL)}><Copy className="h-3 w-3" /></Btn>
              </div>
              <div className="flex items-center justify-between gap-2">
                <code className="truncate font-mono text-xs text-zinc-800 dark:text-zinc-200">{catalogURL}</code>
                <Btn size="xs" aria-label={t('复制 Catalog 地址', 'Copy Catalog URL')} onClick={() => onCopy(catalogURL)}><Copy className="h-3 w-3" /></Btn>
              </div>
            </div>
          </div>

          <div className={`${CLS.card} flex flex-col overflow-hidden`}>
            <div className="border-b border-zinc-200/80 px-4 py-3 text-xs font-semibold text-zinc-900 dark:border-zinc-800 dark:text-zinc-100">
              {t('压缩包文件清单', 'Bundled Files')}
            </div>
            <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
              {bundledFiles.map(({ path, icon: Icon, desc }) => (
                <div key={path} className="flex items-start gap-3 px-4 py-3">
                  <Icon className="mt-0.5 h-4 w-4 shrink-0 text-indigo-600 dark:text-indigo-400" />
                  <div className="min-w-0 space-y-0.5">
                    <div className="truncate font-mono text-xs font-medium text-zinc-900 dark:text-zinc-100">{path}</div>
                    <p className="text-xs leading-5 text-zinc-500 dark:text-zinc-400">{desc}</p>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>

        <div className="overflow-hidden rounded-xl border border-zinc-200/80 bg-white dark:border-zinc-800/80 dark:bg-[#151822]">
          <div className="flex items-center justify-between gap-2 border-b border-zinc-200/80 px-5 py-3 dark:border-zinc-800">
            <div className="flex items-center gap-2 text-xs font-semibold text-zinc-900 dark:text-zinc-100">
              <span>{t('SKILL.md 实时预览', 'Live SKILL.md Preview')}</span>
              <Badge mono size="md">{skillSlug}/SKILL.md</Badge>
            </div>
            <div className="flex items-center gap-2">
              <Btn size="xs" onClick={loadSkillPreview}>
                <RefreshCw className="h-3 w-3" />
                {t('刷新', 'Refresh')}
              </Btn>
              <Btn size="xs" disabled={!skillMD} onClick={() => onCopy(skillMD)}>
                <Copy className="h-3 w-3" />
                {t('复制全文', 'Copy All')}
              </Btn>
            </div>
          </div>
          <div className="p-6">
            {loading ? (
              <Spinner />
            ) : loadFailed ? (
              <div role="alert" className="flex flex-col items-center gap-3 py-6 text-center">
                <p className="text-xs text-red-600 dark:text-red-400">
                  {t('Skill 预览加载失败，请点击重试或直接下载 Zip 包。', 'Failed to load skill preview. Retry or download the zip package directly.')}
                </p>
                <Btn size="xs" onClick={loadSkillPreview}>
                  <RefreshCw className="h-3 w-3" /> {t('重试', 'Retry')}
                </Btn>
              </div>
            ) : (
              <MarkdownView content={skillMD} onCopy={onCopy} />
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
