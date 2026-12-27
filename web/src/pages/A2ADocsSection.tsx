import { DocsCode } from '../components/DocsCode';
import { useMemo, useState } from 'react';
import { ArrowUpRight, Copy, ExternalLink } from 'lucide-react';
import { Badge, Btn, CLS, Modal, SearchInput, Tabs } from '../components/ui';
import { useI18n } from '../lib/i18n';
import { buildAgentSnippet, type CodeLang } from '../lib/snippets';

interface A2AField {
  name: string;
  type: string;
  required: boolean;
  desc: string;
}

interface A2AMethodDoc {
  id: string;
  kind: 'get' | 'rpc' | 'sse';
  method: string;
  summary: string;
  description: string;
  fields: A2AField[];
  curl: string;
}

export const A2A_METHOD_COUNT = 6;

export function A2ADocsSection({
  brandName = 'Apex',
  originBase,
  tenant,
  taskName,
  lang,
  onLangChange,
  onCopy,
}: {
  brandName?: string;
  originBase: string;
  tenant: string;
  taskName: string;
  lang: CodeLang;
  onLangChange: (next: CodeLang) => void;
  onCopy: (text: string) => void;
}) {
  const { lang: uiLang, t } = useI18n();
  const [query, setQuery] = useState('');
  const [activeMethod, setActiveMethod] = useState<A2AMethodDoc | null>(null);

  const cardURL = `${originBase}/a2a/${tenant}/${taskName}/.well-known/agent-card.json`;
  const rpcURL = `${originBase}/a2a/${tenant}/${taskName}`;

  const methods = useMemo<A2AMethodDoc[]>(() => {
    const prompt = uiLang === 'en' ? 'Inspect the workspace and summarize key findings' : '检查当前工作区并汇报核心结论';
    return [
      {
        id: 'agent-card',
        kind: 'get',
        method: 'GET /.well-known/agent-card.json',
        summary: t('发现 Agent Card 能力清单与调用端点', 'Discover Agent Card capabilities and interfaces'),
        description: t(
          '返回符合 A2A v1.0 规范的 AgentCard，包含 supportedInterfaces、capabilities、securitySchemes 与 skills。',
          'Returns the A2A v1.0 AgentCard including supportedInterfaces, capabilities, securitySchemes, and skills.',
        ),
        fields: [
          { name: 'tenant', type: 'path · string', required: false, desc: t('租户标识，默认租户可省略', 'Tenant slug; optional for the default tenant') },
          { name: 'slug', type: 'path · string', required: true, desc: t('目标 Agent 实例名称', 'Target agent instance name') },
        ],
        curl: [
          `curl -sS '${cardURL}' \\`,
          `  -H 'Authorization: Bearer <YOUR_API_KEY>'`,
        ].join('\n'),
      },
      {
        id: 'send-message',
        kind: 'rpc',
        method: 'SendMessage',
        summary: t('发送消息并同步或异步执行任务', 'Send a message for sync or async execution'),
        description: t(
          '默认阻塞等待任务完成并返回完整 Task、历史消息与产物列表。传入 configuration.returnImmediately 为 true 时立即返回 TASK_STATE_WORKING 并在后台执行。',
          'Blocks until completion by default and returns the final Task, history, and artifacts. Set configuration.returnImmediately to true for async submission.',
        ),
        fields: [
          { name: 'message.messageId', type: 'string', required: true, desc: t('消息唯一标识', 'Unique message identifier') },
          { name: 'message.contextId', type: 'string', required: false, desc: t('会话上下文 ID，同值复用多轮记忆', 'Conversation context ID mapped to a {brand} session', { brand: brandName }) },
          { name: 'message.role', type: 'ROLE_USER', required: true, desc: t('发送方角色', 'Message sender role') },
          { name: 'message.parts', type: 'Part[]', required: true, desc: t('消息内容数组，支持 text、data、url', 'Content parts supporting text, data, or url') },
          { name: 'configuration.returnImmediately', type: 'boolean', required: false, desc: t('设为 true 异步提交并立即返回运行中状态', 'Submit asynchronously and return TASK_STATE_WORKING immediately') },
          { name: 'configuration.historyLength', type: 'integer', required: false, desc: t('限制返回 history 消息条数', 'Maximum number of history messages to return') },
          { name: 'metadata.model', type: 'string', required: false, desc: t('本次调用覆盖的模型 ID', 'Optional model ID override for this run') },
          { name: 'metadata.callback_url', type: 'string', required: false, desc: t('完成后推送 Webhook 的回调地址', 'Webhook URL invoked on run completion') },
          { name: 'metadata.callback_secret', type: 'string', required: false, desc: t('用于 X-Apex-Signature-256 验签的密钥', 'HMAC secret used to sign X-Apex-Signature-256') },
        ],
        curl: [
          `curl -sS -X POST '${rpcURL}' \\`,
          `  -H 'Authorization: Bearer <YOUR_API_KEY>' \\`,
          `  -H 'A2A-Version: 1.0' \\`,
          `  -H 'Content-Type: application/json' \\`,
          `  -d '{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"msg-1","contextId":"conv-1","role":"ROLE_USER","parts":[{"text":"${prompt}"}]},"configuration":{"returnImmediately":false}}}'`,
        ].join('\n'),
      },
      {
        id: 'send-streaming-message',
        kind: 'sse',
        method: 'SendStreamingMessage',
        summary: t('流式执行并实时推送 SSE 事件帧', 'Execute with live SSE StreamResponse frames'),
        description: t(
          '响应为 text/event-stream，每条 data 为标准 JSON-RPC 2.0 包装的 StreamResponse，依次推送首帧 task、增量 artifactUpdate 与状态 statusUpdate。',
          'Responds with text/event-stream where each frame wraps a StreamResponse inside JSON-RPC 2.0, emitting initial task, artifactUpdate chunks, and statusUpdate frames.',
        ),
        fields: [
          { name: 'message.messageId', type: 'string', required: true, desc: t('消息唯一标识', 'Unique message identifier') },
          { name: 'message.contextId', type: 'string', required: false, desc: t('会话上下文 ID', 'Conversation context ID') },
          { name: 'message.role', type: 'ROLE_USER', required: true, desc: t('发送方角色', 'Message sender role') },
          { name: 'message.parts', type: 'Part[]', required: true, desc: t('消息内容数组，支持 text、data、url', 'Content parts supporting text, data, or url') },
          { name: 'metadata.model', type: 'string', required: false, desc: t('本次调用覆盖的模型 ID', 'Optional model ID override') },
        ],
        curl: [
          `curl -N -sS -X POST '${rpcURL}' \\`,
          `  -H 'Authorization: Bearer <YOUR_API_KEY>' \\`,
          `  -H 'A2A-Version: 1.0' \\`,
          `  -H 'Content-Type: application/json' \\`,
          `  -d '{"jsonrpc":"2.0","id":2,"method":"SendStreamingMessage","params":{"message":{"messageId":"msg-2","contextId":"conv-1","role":"ROLE_USER","parts":[{"text":"${prompt}"}]}}}'`,
        ].join('\n'),
      },
      {
        id: 'get-task',
        kind: 'rpc',
        method: 'GetTask',
        summary: t('按 Task ID 查询状态、历史与产物', 'Fetch task status, history, and artifacts by ID'),
        description: t(
          '查询任意同步、异步或流式任务的当前快照，Task ID 与 {brand} 运行记录 run_id 一一对应。',
          'Retrieves the current snapshot of any sync, async, or streaming task. The A2A task ID maps directly to the {brand} run_id.',
          { brand: brandName },
        ),
        fields: [
          { name: 'id', type: 'string', required: true, desc: t('目标 A2A Task ID', 'Target A2A task ID') },
          { name: 'historyLength', type: 'integer', required: false, desc: t('限制返回 history 消息条数', 'Maximum number of history messages to return') },
        ],
        curl: [
          `curl -sS -X POST '${rpcURL}' \\`,
          `  -H 'Authorization: Bearer <YOUR_API_KEY>' \\`,
          `  -H 'A2A-Version: 1.0' \\`,
          `  -H 'Content-Type: application/json' \\`,
          `  -d '{"jsonrpc":"2.0","id":3,"method":"GetTask","params":{"id":"<TASK_ID>","historyLength":10}}'`,
        ].join('\n'),
      },
      {
        id: 'subscribe-to-task',
        kind: 'sse',
        method: 'SubscribeToTask',
        summary: t('订阅运行中任务的实时 SSE 事件流', 'Subscribe to live SSE updates for an existing task'),
        description: t(
          '适合异步 SendMessage 提交后或断线重连场景。服务端先下发当前 task 快照并补发已持久化事件，再持续推送后续实时帧直至终态。',
          'Useful after async SendMessage calls or reconnects. Replays persisted events after the initial snapshot and streams live frames until a terminal state.',
        ),
        fields: [
          { name: 'id', type: 'string', required: true, desc: t('目标 A2A Task ID', 'Target A2A task ID') },
        ],
        curl: [
          `curl -N -sS -X POST '${rpcURL}' \\`,
          `  -H 'Authorization: Bearer <YOUR_API_KEY>' \\`,
          `  -H 'A2A-Version: 1.0' \\`,
          `  -H 'Content-Type: application/json' \\`,
          `  -d '{"jsonrpc":"2.0","id":4,"method":"SubscribeToTask","params":{"id":"<TASK_ID>"}}'`,
        ].join('\n'),
      },
      {
        id: 'cancel-task',
        kind: 'rpc',
        method: 'CancelTask',
        summary: t('取消运行中的 A2A 任务', 'Cancel an active A2A task'),
        description: t(
          '中止运行中任务并返回更新后的 Task 对象；若任务已处于终态则返回 -32002 TaskNotCancelableError。',
          'Stops a running task and returns the updated Task. Returns -32002 TaskNotCancelableError if the task is already terminal.',
        ),
        fields: [
          { name: 'id', type: 'string', required: true, desc: t('待取消的 A2A Task ID', 'A2A task ID to cancel') },
        ],
        curl: [
          `curl -sS -X POST '${rpcURL}' \\`,
          `  -H 'Authorization: Bearer <YOUR_API_KEY>' \\`,
          `  -H 'A2A-Version: 1.0' \\`,
          `  -H 'Content-Type: application/json' \\`,
          `  -d '{"jsonrpc":"2.0","id":5,"method":"CancelTask","params":{"id":"<TASK_ID>"}}'`,
        ].join('\n'),
      },
    ];
  }, [brandName, cardURL, rpcURL, uiLang, t]);

  const filteredMethods = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return methods;
    return methods.filter((m) => `${m.method} ${m.summary} ${m.description}`.toLowerCase().includes(q));
  }, [methods, query]);

  const quickstart = useMemo(
    () => buildAgentSnippet('a2a', lang, { taskName, tenant }, uiLang),
    [lang, taskName, tenant, uiLang],
  );

  const taskStates = useMemo(() => [
    ['TASK_STATE_SUBMITTED', 'slate', t('已提交', 'Submitted')],
    ['TASK_STATE_WORKING', 'blue', t('运行中', 'Working')],
    ['TASK_STATE_INPUT_REQUIRED', 'amber', t('等待审批', 'Input required')],
    ['TASK_STATE_COMPLETED', 'emerald', t('已完成', 'Completed')],
    ['TASK_STATE_FAILED', 'red', t('失败', 'Failed')],
    ['TASK_STATE_CANCELED', 'slate', t('已取消', 'Canceled')],
  ] as const, [t]);

  const streamFrames = useMemo(() => [
    ['task', t('首帧快照，包含任务 ID、contextId 与初始状态', 'Initial task snapshot with task ID, contextId, and state')],
    ['artifactUpdate', t('增量文本输出 append: true，或 /workspace/outputs 文件产物 lastChunk: true', 'Incremental text with append: true, or output file artifact with lastChunk: true')],
    ['statusUpdate', t('思考、工具调用、审批挂起 TASK_STATE_INPUT_REQUIRED 与终态通知', 'Thinking, tool call, approval wait TASK_STATE_INPUT_REQUIRED, and terminal states')],
  ] as const, [t]);

  const errorCodes = useMemo(() => [
    ['-32700', 'ParseError', t('JSON 解析失败', 'Malformed JSON body')],
    ['-32600', 'InvalidRequest', t('缺少 jsonrpc 2.0 或 method', 'Missing jsonrpc 2.0 or method')],
    ['-32601', 'MethodNotFound', t('未知 A2A 方法名', 'Unsupported A2A method')],
    ['-32602', 'InvalidParams', t('参数校验失败', 'Invalid method parameters')],
    ['-32001', 'TaskNotFoundError', t('指定任务不存在或无权访问', 'Task not found or inaccessible')],
    ['-32002', 'TaskNotCancelableError', t('任务已处于终态，无法取消', 'Task is already in a terminal state')],
  ] as const, [t]);

  return (
    <div className="flex-1 overflow-x-hidden overflow-y-auto px-4 py-5 sm:px-6">
      <div className="mx-auto grid max-w-[1600px] grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.12fr)_minmax(0,0.88fr)]">
        <div className="min-w-0 space-y-4">
          <div className={`${CLS.card} divide-y divide-zinc-100 overflow-hidden dark:divide-zinc-800/80`}>
            <div className="flex items-center justify-between gap-3 px-4 py-3">
              <div className="min-w-0 space-y-0.5">
                <div className="flex items-center gap-2">
                  <Badge tone="emerald" mono>GET</Badge>
                  <code className="truncate font-mono text-xs text-zinc-900 dark:text-zinc-100">{cardURL}</code>
                </div>
                <div className="text-xs text-zinc-500 dark:text-zinc-400">{t('Agent Card 发现端点', 'Agent Card discovery endpoint')}</div>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <a
                  href={cardURL}
                  target="_blank"
                  rel="noopener noreferrer"
                  aria-label={t('在新标签页查看 Agent Card', 'Open Agent Card in new tab')}
                  title={t('在新标签页查看 Agent Card', 'Open Agent Card in new tab')}
                  className="inline-flex h-7 items-center gap-1 rounded-md border border-zinc-200 bg-white px-2 text-[11px] font-medium text-zinc-600 transition hover:bg-zinc-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-300 dark:hover:bg-zinc-800"
                >
                  <ExternalLink className="h-3 w-3" />
                </a>
                <Btn size="xs" aria-label={t('复制 Agent Card 地址', 'Copy Agent Card URL')} onClick={() => onCopy(cardURL)}><Copy className="h-3 w-3" /></Btn>
              </div>
            </div>
            <div className="flex items-center justify-between gap-3 px-4 py-3">
              <div className="min-w-0 space-y-0.5">
                <div className="flex items-center gap-2">
                  <Badge tone="indigo" mono>POST</Badge>
                  <code className="truncate font-mono text-xs text-zinc-900 dark:text-zinc-100">{rpcURL}</code>
                </div>
                <div className="text-xs text-zinc-500 dark:text-zinc-400">{t('A2A v1.0 JSON-RPC 2.0 端点', 'A2A v1.0 JSON-RPC 2.0 endpoint')}</div>
              </div>
              <Btn size="xs" aria-label={t('复制 A2A RPC 地址', 'Copy A2A RPC URL')} onClick={() => onCopy(rpcURL)}><Copy className="h-3 w-3" /></Btn>
            </div>
          </div>

          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
                {t('A2A v1.0 方法参考', 'A2A v1.0 Methods')}
              </div>
              <SearchInput value={query} onChange={setQuery} placeholder={t('搜索 A2A 方法...', 'Filter A2A methods...')} className="w-56" />
            </div>

            <div className={`${CLS.card} overflow-hidden`}>
              {filteredMethods.length === 0 ? (
                <div className="px-4 py-10 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('没有匹配的方法', 'No matching methods')}</div>
              ) : (
                <div className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                  {filteredMethods.map((m) => (
                    <button
                      key={m.id}
                      type="button"
                      onClick={() => setActiveMethod(m)}
                      className="group flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition hover:bg-zinc-50/90 dark:hover:bg-white/[0.03]"
                    >
                      <div className="flex min-w-0 items-center gap-2.5">
                        <Badge tone={m.kind === 'get' ? 'emerald' : m.kind === 'sse' ? 'violet' : 'indigo'} mono>
                          {m.kind === 'get' ? 'GET' : m.kind === 'sse' ? 'SSE' : 'RPC'}
                        </Badge>
                        <code className="truncate font-mono text-xs font-medium text-zinc-900 group-hover:text-indigo-600 dark:text-zinc-100 dark:group-hover:text-indigo-400">{m.method}</code>
                      </div>
                      <div className="flex shrink-0 items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                        <span className="max-w-[280px] truncate">{m.summary}</span>
                        <ArrowUpRight className="h-3.5 w-3.5 text-zinc-400 transition group-hover:text-indigo-600 dark:text-zinc-500 dark:group-hover:text-indigo-400" />
                      </div>
                    </button>
                  ))}
                </div>
              )}
            </div>
          </div>

          <div className={`${CLS.card} space-y-4 p-4 text-xs`}>
            <div className="space-y-2">
              <div className="font-semibold text-zinc-900 dark:text-zinc-100">{t('任务生命周期状态', 'Task Lifecycle States')}</div>
              <div className="flex flex-wrap gap-1.5">
                {taskStates.map(([state, tone, label]) => (
                  <span key={state} className="inline-flex items-center gap-1.5 rounded-md border border-zinc-200/80 bg-[#F7F8FB] px-2 py-1 dark:border-zinc-800 dark:bg-[#0D1017]">
                    <Badge tone={tone} mono>{state}</Badge>
                    <span className="text-[11px] text-zinc-600 dark:text-zinc-400">{label}</span>
                  </span>
                ))}
              </div>
            </div>

            <div className="space-y-2 border-t border-zinc-100 pt-3.5 dark:border-zinc-800/80">
              <div className="font-semibold text-zinc-900 dark:text-zinc-100">{t('SSE 流式帧结构 · StreamResponse', 'SSE Stream Frames · StreamResponse')}</div>
              <div className="space-y-1.5 text-zinc-600 dark:text-zinc-400">
                {streamFrames.map(([field, desc]) => (
                  <div key={field} className="flex items-start gap-2">
                    <code className="shrink-0 rounded bg-zinc-100 px-1.5 py-0.5 font-mono text-[11px] text-zinc-800 dark:bg-zinc-800 dark:text-zinc-200">result.{field}</code>
                    <span>{desc}</span>
                  </div>
                ))}
              </div>
            </div>

            <div className="space-y-2 border-t border-zinc-100 pt-3.5 dark:border-zinc-800/80">
              <div className="font-semibold text-zinc-900 dark:text-zinc-100">{t('JSON-RPC 2.0 错误码', 'JSON-RPC 2.0 Error Codes')}</div>
              <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                {errorCodes.map(([code, name, desc]) => (
                  <div key={code} className="flex items-center gap-2 text-xs text-zinc-600 dark:text-zinc-300">
                    <code className="shrink-0 font-mono text-xs font-semibold text-zinc-900 dark:text-zinc-100">{code}</code>
                    <span className="truncate font-mono text-xs text-zinc-600 dark:text-zinc-400">{name}</span>
                    <span className="truncate text-xs">· {desc}</span>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </div>

        <div className="min-w-0 space-y-4">
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">{t('A2A 快速接入示例', 'A2A Quickstart')}</h2>
            <Tabs value={lang} onChange={onLangChange} items={[{ id: 'curl', label: 'cURL' }, { id: 'ts', label: 'TypeScript' }, { id: 'py', label: 'Python' }, { id: 'go', label: 'Go' }]} />
          </div>
          <DocsCode code={quickstart} lang={lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : lang === 'ts' ? 'typescript' : 'go'} onCopy={onCopy} />
          <div className={`${CLS.card} space-y-2 p-4 text-xs text-zinc-600 dark:text-zinc-400`}>
            <div className="font-semibold text-zinc-900 dark:text-zinc-100">{t('A2A 协议约定', 'A2A Conventions')}</div>
            <div>• {t('鉴权统一使用 Authorization: Bearer <API_KEY>，响应头固定返回 A2A-Version: 1.0。', 'Authenticate with Authorization: Bearer <API_KEY>. Responses include A2A-Version: 1.0.')}</div>
            <div>• {t('默认租户同时兼容简写路径 /a2a/{slug} 与 /a2a/{slug}/.well-known/agent-card.json。', 'The default tenant also accepts shorthand /a2a/{slug} and /a2a/{slug}/.well-known/agent-card.json paths.')}</div>
            <div>• {t('message.contextId 自动映射为 {brand} 会话 ID；携带 X-End-User-Id 可按终端用户隔离会话。', 'message.contextId maps to a {brand} session ID. Pass X-End-User-Id to isolate sessions per end user.', { brand: brandName })}</div>
            <div>• {t('写入 /workspace/outputs 的文件会自动作为 Task artifacts[].parts[].url 返回。', 'Files written to /workspace/outputs are exposed as Task artifacts[].parts[].url.')}</div>
            <div>• {t('跨实例互调通过 X-Apex-Hop 防循环计数，最大允许 3 跳。', 'Cross-instance calls track recursion via X-Apex-Hop with a maximum depth of 3 hops.')}</div>
          </div>
        </div>
      </div>

      <Modal
        open={Boolean(activeMethod)}
        title={activeMethod ? activeMethod.method : ''}
        wide
        onClose={() => setActiveMethod(null)}
        footer={<Btn variant="primary" onClick={() => setActiveMethod(null)}>{t('关闭', 'Close')}</Btn>}
      >
        {activeMethod && (
          <div className="space-y-4 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={activeMethod.kind === 'get' ? 'emerald' : activeMethod.kind === 'sse' ? 'violet' : 'indigo'} mono>
                {activeMethod.kind === 'get' ? 'HTTP GET' : activeMethod.kind === 'sse' ? 'SSE STREAM' : 'JSON-RPC 2.0'}
              </Badge>
              <Badge tone="slate" mono>A2A-Version: 1.0</Badge>
              <span className="font-medium text-zinc-800 dark:text-zinc-200">{activeMethod.summary}</span>
            </div>
            <p className="text-zinc-600 dark:text-zinc-400">{activeMethod.description}</p>
            {activeMethod.fields.length > 0 && (
              <div className="overflow-hidden rounded-lg border border-zinc-200 dark:border-zinc-800">
                <div className="border-b border-zinc-200 bg-[#F7F8FB] px-3 py-2 font-semibold text-zinc-700 dark:border-zinc-800 dark:bg-[#12151E] dark:text-zinc-300">
                  {t('请求参数', 'Request Fields')}
                </div>
                <div className="max-h-64 overflow-y-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-zinc-100 text-[11px] text-zinc-500 dark:border-zinc-800 dark:text-zinc-400">
                      <tr>
                        <th className="px-3 py-1.5 font-medium">{t('字段', 'Field')}</th>
                        <th className="px-3 py-1.5 font-medium">{t('类型', 'Type')}</th>
                        <th className="px-3 py-1.5 font-medium">{t('必填', 'Required')}</th>
                        <th className="px-3 py-1.5 font-medium">{t('说明', 'Description')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                      {activeMethod.fields.map((f) => (
                        <tr key={f.name}>
                          <td className="px-3 py-1.5 font-mono text-zinc-900 dark:text-zinc-100">{f.name}</td>
                          <td className="px-3 py-1.5 font-mono text-zinc-500 dark:text-zinc-400">{f.type}</td>
                          <td className="px-3 py-1.5">{f.required ? <Badge tone="red">{t('是', 'Yes')}</Badge> : <span className="text-zinc-500 dark:text-zinc-400">{t('否', 'No')}</span>}</td>
                          <td className="px-3 py-1.5 text-zinc-600 dark:text-zinc-400">{f.desc}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
            <DocsCode title="cURL" code={activeMethod.curl} lang="bash" onCopy={onCopy} />
          </div>
        )}
      </Modal>
    </div>
  );
}
