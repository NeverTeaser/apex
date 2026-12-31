import { DocsCode } from '../components/DocsCode';
import { useMemo, useState } from 'react';
import { ArrowLeft, ExternalLink, LogIn, Package } from 'lucide-react';
import { Badge, Btn, CLS, Select, Tabs } from '../components/ui';
import { APP_BASE, APP_HOME, FULL_RPC_BASE, getActiveTenant } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { buildSDKCards } from '../lib/snippets';
import type { AXTask } from '../types/api';

export function SDKPage({
  tasks,
  standalone = false,
  embedded = false,
  selectedTask: controlledTask,
  brandName = 'Apex',
  onOpenSignIn,
  onCopy,
}: {
  tasks: AXTask[];
  standalone?: boolean;
  embedded?: boolean;
  selectedTask?: string;
  brandName?: string;
  onOpenSignIn?: () => void;
  onCopy: (text: string) => void;
}) {
  const { lang, t } = useI18n();
  const [sdkLang, setSdkLang] = useState<'ts' | 'py' | 'go'>('ts');
  const [selectedTask, setSelectedTask] = useState('');
  const taskName = controlledTask || selectedTask || tasks[0]?.metadata.name || 'my-agent-1';
  const tenant = getActiveTenant() || 'default';
  const originBase = `${window.location.origin}${APP_BASE}`;

  const sdk = useMemo(() => {
    const raw = buildSDKCards(sdkLang, { taskName, tenant }, lang);
    const cardTitles: Record<'ts' | 'py' | 'go', string[]> = {
      ts: [
        t('1. 引入与初始化客户端', '1. Import & Initialize Client'),
        t('2. 同步调用与终端用户会话隔离', '2. Sync Invoke & End-User Session Isolation'),
        t('3. SSE 流式对话与事件处理', '3. SSE Streaming Chat & Events'),
        t('4. 账单查询、规范拉取与 Webhook 验签', '4. Usage Stats, OpenAPI Spec & Webhook Verification'),
      ],
      py: [
        t('1. 安装与初始化客户端', '1. Install & Initialize Client'),
        t('2. 同步调用与终端用户会话隔离', '2. Sync Invoke & End-User Session Isolation'),
        t('3. SSE 流式对话与异步客户端', '3. SSE Streaming Chat & Async Client'),
        t('4. 账单查询、规范拉取与 Webhook 验签', '4. Usage Stats, OpenAPI Spec & Webhook Verification'),
      ],
      go: [
        t('1. 导入与初始化客户端', '1. Import & Initialize Client'),
        t('2. 同步调用与终端用户会话隔离', '2. Sync Invoke & End-User Session Isolation'),
        t('3. SSE 流式对话与事件订阅', '3. SSE Streaming Chat & Event Subscription'),
        t('4. 账单查询、规范拉取与 Webhook 验签', '4. Usage Stats, OpenAPI Spec & Webhook Verification'),
      ],
    };
    return {
      ...raw,
      cards: raw.cards.map((c, idx) => ({ ...c, title: cardTitles[sdkLang][idx] ?? c.title })),
    };
  }, [sdkLang, taskName, tenant, lang, t]);

  const sdkMatrix = useMemo(() => [
    ['rpc', t('通用 JSON-RPC 调用', 'Generic JSON-RPC Call'), 'CallRPC', 'callRpc', 'call_rpc', 'POST /rpc/v1/{domain}.{action}'],
    ['invoke', t('同步 / 异步调用实例', 'Sync / Async Invoke'), 'InvokeTask', 'invokeTask', 'invoke_task', 'POST /rpc/v1/agent.invoke'],
    ['chat', t('SSE 流式对话', 'SSE Streaming Chat'), 'ChatTaskStream', 'streamChat', 'stream_chat', 'POST /rpc/v1/agent.invokeStream'],
    ['cancel', t('取消运行中任务', 'Cancel Active Run'), 'CancelRun', 'cancelRun', 'cancel_run', 'POST /rpc/v1/run.cancel'],
    ['sessions', t('会话管理与配置', 'Session Management & Config'), 'CreateTaskSession / UpdateTaskSessionConfig', 'createTaskSession / updateTaskSessionConfig', 'create_task_session / update_task_session_config', 'POST /rpc/v1/session.create · configure'],
    ['messages', t('消息历史查询 / 清空', 'Get / Clear Messages'), 'GetTaskMessages / ClearTaskMessages', 'getTaskMessages / clearTaskMessages', 'get_task_messages / clear_task_messages', 'POST /rpc/v1/session.messages · clearMessages'],
    ['memories', t('记忆文档与 Dreaming', 'Memories & Dreaming'), 'UpsertMemory / CreateDreamJob', 'upsertMemory / createDreamJob', 'upsert_memory / create_dream_job', 'POST /rpc/v1/memory.save · dream'],
    ['runs', t('运行记录与链路树', 'Runs & Trace Tree'), 'ListRuns / GetRun / GetRunTrace', 'listRuns / getRun / getRunTrace', 'list_runs / get_run / get_run_trace', 'POST /rpc/v1/run.list · trace'],
    ['stats', t('统计账单与生命周期', 'Stats & Billing'), 'GetRunStats / GetLifecycle', 'getRunStats / getLifecycle', 'get_run_stats / get_lifecycle', 'POST /rpc/v1/run.stats'],
    ['artifacts', t('产物列表与二进制下载', 'List & Download Artifacts'), 'ListArtifacts / DownloadArtifact', 'listArtifacts / downloadArtifact', 'list_artifacts / download_artifact', 'POST /rpc/v1/artifact.list · GET /rpc/v1/files/artifacts/download'],
    ['teams', t('协作团队执行', 'Run Multi-Agent Team'), 'ListTeams / RunTeam', 'listTeams / runTeam', 'list_teams / run_team', 'POST /rpc/v1/team.run'],
    ['sandbox', t('独立沙箱执行与观测', 'Standalone Sandbox Exec & Observe'), 'NewSandboxClient · Exec / Stream / ListInstances', 'createSandboxClient · exec / stream / listInstances', 'SandboxClient · exec / stream / list_instances', 'POST /rpc/v1/sandbox.exec · stream · instances'],
    ['sandbox_files', t('持久化版本文件与离线读写', 'Persistent Versioned Files'), 'SandboxClient · ListFiles / ReadFile / WriteFile / PublishFile', 'SandboxClient · listFiles / readFile / writeFile / publishFile', 'SandboxClient · list_files / read_file / write_file / publish_file', 'POST /rpc/v1/files.list · read · write · publish'],
    ['webhooks', t('Webhook 管理与验签', 'Webhooks & Verification'), 'UpsertWebhook / VerifyWebhookSignature', 'upsertWebhook / verifyWebhookSignature', 'upsert_webhook / verify_webhook_signature', 'POST /rpc/v1/webhook.upsert'],
  ] as const, [t]);

  const body = (
    <div className="mx-auto max-w-6xl space-y-5">
      <div className={`${CLS.card} flex flex-wrap items-center justify-between gap-3 px-4 py-3`}>
        <div className="flex items-center gap-3">
          <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-indigo-50 text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-400"><Package className="h-4 w-4" /></div>
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{sdk.title}</h2>
            <code className="font-mono text-xs text-zinc-500 dark:text-zinc-400">{sdk.pkgPath}</code>
          </div>
        </div>
        {embedded ? (
          <Tabs value={sdkLang} onChange={setSdkLang} items={[{ id: 'ts', label: 'TypeScript' }, { id: 'py', label: 'Python' }, { id: 'go', label: 'Go' }]} />
        ) : (
          <Badge mono size="md" className="hidden sm:inline-flex">RPC: {FULL_RPC_BASE}</Badge>
        )}
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {sdk.cards.map((c) => <DocsCode key={c.title} title={c.title} code={c.code} onCopy={onCopy} />)}
      </div>

      <div className={`${CLS.card} overflow-hidden`}>
        <div className="border-b border-zinc-200/80 px-4 py-3 text-xs font-semibold text-zinc-900 dark:border-zinc-800 dark:text-zinc-100">{t('SDK 方法与接口速查', 'SDK Methods & Endpoints')}</div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-200/80 bg-[#F7F8FB] dark:border-zinc-800 dark:bg-[#12151E]">
              <tr>
                <th className={CLS.th}>{t('能力', 'Capability')}</th>
                <th className={CLS.th}>Go SDK</th>
                <th className={CLS.th}>TypeScript SDK</th>
                <th className={CLS.th}>Python SDK</th>
                <th className={CLS.th}>{t('对应端点', 'Endpoint')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
              {sdkMatrix.map(([id, cap, goM, tsM, pyM, ep]) => (
                <tr key={id} className={CLS.tr}>
                  <td className="whitespace-nowrap px-3.5 py-2 text-zinc-700 dark:text-zinc-200">{cap}</td>
                  <td className="px-3.5 py-2 font-mono text-xs text-indigo-700 dark:text-indigo-300">{goM}</td>
                  <td className="px-3.5 py-2 font-mono text-xs text-emerald-700 dark:text-emerald-300">{tsM}</td>
                  <td className="px-3.5 py-2 font-mono text-xs text-amber-700 dark:text-amber-300">{pyM}</td>
                  <td className="px-3.5 py-2 font-mono text-xs text-zinc-600 dark:text-zinc-400">{ep}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );

  if (embedded) {
    return <div className="flex-1 overflow-y-auto px-4 py-5 sm:px-6">{body}</div>;
  }

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <header className={CLS.header}>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            {standalone && (
              <a
                href={APP_HOME}
                className="inline-flex items-center gap-1 rounded-md border border-zinc-200 bg-white px-2.5 py-1 text-xs font-medium text-zinc-600 transition hover:bg-zinc-50 hover:text-zinc-900 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-300 dark:hover:bg-zinc-800"
              >
                <ArrowLeft className="h-3.5 w-3.5" /> {brandName}
              </a>
            )}
            <h1 className="text-[17px] font-semibold tracking-tight">{t('SDK 集成', 'SDK Integration')}</h1>
            <Badge mono size="md">Base: {originBase}</Badge>
            <a href={`${FULL_RPC_BASE}/docs`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 rounded-md border border-indigo-200/80 bg-indigo-50/80 px-2.5 py-1 text-[11px] font-medium text-indigo-700 hover:bg-indigo-100 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300"><ExternalLink className="h-3 w-3" /> {t('JSON-RPC 文档', 'JSON-RPC Docs')}</a>
          </div>
          <div className="flex items-center gap-2 text-xs">
            {tasks.length > 0 && (
              <Select
                value={taskName}
                onChange={setSelectedTask}
                mono
                className="w-56"
                options={tasks.map((task) => ({
                  value: task.metadata.name,
                  label: t('实例: {name}', 'Instance: {name}', { name: task.metadata.name }),
                  searchText: task.metadata.name,
                }))}
              />
            )}
            <Tabs value={sdkLang} onChange={setSdkLang} items={[{ id: 'ts', label: 'TypeScript SDK' }, { id: 'py', label: 'Python SDK' }, { id: 'go', label: 'Go SDK' }]} />
            {standalone && onOpenSignIn && (
              <Btn variant="primary" size="xs" onClick={onOpenSignIn}>
                <LogIn className="h-3.5 w-3.5" /> {t('登录控制台', 'Sign In')}
              </Btn>
            )}
          </div>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto px-4 py-5 sm:px-6">{body}</div>
    </div>
  );
}
