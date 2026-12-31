import { SandboxClient, type StorageUploadInputResult } from './sandbox.js';
import type {
  AgentRun, ApexClientOptions, ArtifactInfo, CallOptions, ChatRequest, CreateTaskRequest,
  DreamMemoryRequest, GlobalSessionSummary, InvokeRequest, InvokeResult, LifecycleQuery, LifecycleReport,
  ListApprovalsQuery, ListRunsQuery, Memory, MemoryDreamJob, MessagesResponse, RunListResult, RunStats, SessionConfig, StreamEvent,
  TaskSessionSummary, ToolApproval, UpsertMemoryRequest, UpsertWebhookRequest, Webhook,
} from './types.js';

type Obj = Record<string, unknown>;
const enc = encodeURIComponent;

export class ApexError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly requestId?: string,
    readonly traceId?: string,
  ) {
    super(requestId ? `apex HTTP ${status} (${requestId}): ${message}` : `apex HTTP ${status}: ${message}`);
    this.name = 'ApexError';
  }
}

export class ApexClient {
  readonly sandbox: SandboxClient;
  private readonly baseUrl: string;
  private readonly apiKey?: string;
  private readonly tenantId?: string;
  private readonly endUserId?: string;
  private readonly traceId?: string;
  private readonly fetchImpl: typeof globalThis.fetch;

  constructor(options: ApexClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/, '');
    this.apiKey = options.apiKey?.trim();
    this.tenantId = options.tenantId?.trim();
    this.endUserId = options.endUserId?.trim();
    this.traceId = options.traceId?.trim();
    this.fetchImpl = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.sandbox = new SandboxClient(this);
  }

  private headers(opts?: CallOptions, extra?: Record<string, string>): Record<string, string> {
    const h: Record<string, string> = { ...extra };
    if (this.apiKey) h['Authorization'] = `Bearer ${this.apiKey}`;
    const tenant = opts?.tenantId?.trim() || this.tenantId;
    if (tenant) h['X-Tenant-Id'] = tenant;
    const endUser = opts?.endUserId?.trim() || this.endUserId;
    if (endUser) h['X-End-User-Id'] = endUser;
    const trace = opts?.traceId?.trim() || this.traceId;
    if (trace) h['X-Trace-Id'] = trace;
    return h;
  }

  private async fail(res: Response): Promise<never> {
    const text = await res.text();
    let msg = text.trim() || res.statusText;
    try {
      const parsed = JSON.parse(text) as { error?: string | { message?: string } };
      if (typeof parsed.error === 'string' && parsed.error) msg = parsed.error;
      else if (parsed.error && typeof parsed.error === 'object' && parsed.error.message) msg = parsed.error.message;
    } catch { /* plain-text error */ }
    throw new ApexError(res.status, msg, res.headers.get('x-request-id') ?? undefined, res.headers.get('x-trace-id') ?? undefined);
  }

  private async req<T>(method: string, path: string, body?: unknown, opts?: CallOptions): Promise<T> {
    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers: this.headers(opts, body !== undefined ? { 'Content-Type': 'application/json' } : undefined),
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: opts?.signal,
    });
    if (!res.ok) await this.fail(res);
    const text = await res.text();
    return (text ? JSON.parse(text) : {}) as T;
  }

  private get = <T>(path: string, opts?: CallOptions): Promise<T> => this.req<T>('GET', path, undefined, opts);
  private post = <T>(path: string, body?: unknown, opts?: CallOptions): Promise<T> => this.req<T>('POST', path, body, opts);
  private rpcField = async <T>(method: string, params: Obj, key: string, opts?: CallOptions): Promise<T[]> =>
    ((await this.callRpc<Record<string, T[] | undefined>>(method, params, opts))[key]) ?? [];

  private async *sse(method: string, path: string, body?: unknown, opts?: CallOptions): AsyncGenerator<StreamEvent> {
    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers: this.headers(opts, body !== undefined ? { 'Content-Type': 'application/json', Accept: 'text/event-stream' } : { Accept: 'text/event-stream' }),
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: opts?.signal,
    });
    if (!res.ok || !res.body) await this.fail(res);
    const reader = res.body!.getReader();
    const decoder = new TextDecoder();
    let buf = '';
    const parseBlock = (block: string): StreamEvent | null => {
      let evName = '', evId = '';
      const dataLines: string[] = [];
      for (const raw of block.split('\n')) {
        const line = raw.replace(/\r$/, '');
        if (!line || line.startsWith(':')) continue;
        if (line.startsWith('event:')) evName = line.slice(6).trim();
        else if (line.startsWith('id:')) evId = line.slice(3).trim();
        else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
      }
      if (!dataLines.length) return null;
      const joined = dataLines.join('\n');
      try {
        const parsed = JSON.parse(joined) as Partial<StreamEvent>;
        return { ...parsed, id: evId || undefined, event: evName || parsed.type || 'message' };
      } catch {
        return { id: evId || undefined, event: evName || 'message', content: joined };
      }
    };
    try {
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        const parts = buf.split(/\r?\n\r?\n/);
        buf = parts.pop() ?? '';
        for (const blk of parts) { const ev = parseBlock(blk); if (ev) yield ev; }
      }
      if (buf.trim()) { const ev = parseBlock(buf); if (ev) yield ev; }
    } finally {
      reader.releaseLock();
    }
  }

  health(): Promise<{ status: string; time?: string }> { return this.get('/healthz'); }
  async openApiYaml(): Promise<string> {
    const res = await this.fetchImpl(`${this.baseUrl}/rpc/v1/openapi.json`);
    if (!res.ok) await this.fail(res);
    return res.text();
  }

  listTasks(opts?: CallOptions): Promise<Obj[]> { return this.rpcField('agent.list', {}, 'tasks', opts); }
  getTask(name: string, opts?: CallOptions): Promise<Obj> { return this.callRpc('agent.get', { task: name }, opts); }
  createTask(req: CreateTaskRequest, opts?: CallOptions): Promise<Obj> { return this.callRpc('agent.create', req as unknown as Obj, opts); }
  suspendTask(name: string, opts?: CallOptions): Promise<Obj> { return this.callRpc('agent.suspend', { task: name }, opts); }
  resumeTask(name: string, opts?: CallOptions): Promise<Obj> { return this.callRpc('agent.resume', { task: name }, opts); }
  async deleteTask(name: string, opts?: CallOptions): Promise<void> { await this.callRpc('agent.delete', { task: name }, opts); }

  invokeTask(name: string, req: InvokeRequest, opts?: CallOptions): Promise<InvokeResult> { return this.callRpc('agent.invoke', { task: name, ...(req as unknown as Obj) }, opts); }
  streamChat(name: string, req: ChatRequest, opts?: CallOptions): AsyncGenerator<StreamEvent> { return this.sse('POST', '/rpc/v1/agent.invokeStream', { task: name, ...(req as unknown as Obj) }, opts); }
  streamRun(runId: string, afterSeq = 0, opts?: CallOptions): AsyncGenerator<StreamEvent> { return this.sse('POST', '/rpc/v1/run.stream', { id: runId, after_seq: afterSeq }, opts); }
  cancelRun(runId: string, opts?: CallOptions): Promise<AgentRun> { return this.callRpc('run.cancel', { id: runId }, opts); }

  listTaskSessions(taskName: string, opts?: CallOptions): Promise<TaskSessionSummary[]> { return this.rpcField('session.listByAgent', { task: taskName }, 'sessions', opts); }
  createTaskSession(taskName: string, sessionId?: string, title?: string, opts?: CallOptions): Promise<TaskSessionSummary> { return this.callRpc('session.create', { task: taskName, session_id: sessionId, title }, opts); }
  createTaskSessionWithConfig(taskName: string, req: { session_id?: string } & SessionConfig, opts?: CallOptions): Promise<TaskSessionSummary> { return this.callRpc('session.create', { task: taskName, ...(req as unknown as Obj) }, opts); }
  updateTaskSessionConfig(taskName: string, sessionId: string, cfg: SessionConfig, opts?: CallOptions): Promise<SessionConfig> { return this.callRpc('session.configure', { task: taskName, session_id: sessionId, ...(cfg as unknown as Obj) }, opts); }
  listMemories(opts?: CallOptions): Promise<Memory[]> { return this.rpcField('memory.list', {}, 'memories', opts); }
  upsertMemory(req: UpsertMemoryRequest, opts?: CallOptions): Promise<Memory> { return this.callRpc('memory.save', req as unknown as Obj, opts); }
  async deleteMemory(id: string, opts?: CallOptions): Promise<void> { await this.callRpc('memory.delete', { id }, opts); }
  startDreamJob(req: DreamMemoryRequest, opts?: CallOptions): Promise<MemoryDreamJob> { return this.callRpc('memory.dream', req as unknown as Obj, opts); }
  getDreamJob(id: string, opts?: CallOptions): Promise<MemoryDreamJob> { return this.callRpc('memory.getDreamJob', { id }, opts); }
  async deleteTaskSession(taskName: string, sessionId: string, opts?: CallOptions): Promise<void> { await this.callRpc('session.delete', { task: taskName, session_id: sessionId }, opts); }
  getTaskMessages(taskName: string, sessionId = 'default', opts?: CallOptions): Promise<MessagesResponse> { return this.callRpc('session.messages', { task: taskName, session_id: sessionId }, opts); }
  async clearTaskMessages(taskName: string, sessionId = 'default', opts?: CallOptions): Promise<void> { await this.callRpc('session.clearMessages', { task: taskName, session_id: sessionId }, opts); }

  listRuns(query?: ListRunsQuery, opts?: CallOptions): Promise<RunListResult> { return this.callRpc('run.list', (query as unknown as Obj) ?? {}, opts); }
  getRun(runId: string, opts?: CallOptions): Promise<AgentRun> { return this.callRpc('run.get', { id: runId }, opts); }
  getRunStats(query?: { task?: string; end_user_id?: string; range?: string }, opts?: CallOptions): Promise<RunStats> { return this.callRpc('run.stats', (query as unknown as Obj) ?? {}, opts); }
  getRunTrace(runId: string, opts?: CallOptions): Promise<Obj> { return this.callRpc('run.trace', { id: runId }, opts); }
  getLifecycle(query?: LifecycleQuery, opts?: CallOptions): Promise<LifecycleReport> { return this.callRpc('run.lifecycle', (query as unknown as Obj) ?? {}, opts); }
  listSessions(query?: { task?: string; session_id?: string; end_user_id?: string; q?: string; limit?: number; offset?: number }, opts?: CallOptions): Promise<GlobalSessionSummary[]> {
    return this.rpcField('session.list', (query as unknown as Obj) ?? {}, 'sessions', opts);
  }

  listArtifacts(opts?: CallOptions): Promise<ArtifactInfo[]> { return this.rpcField('artifact.list', {}, 'artifacts', opts); }
  async uploadFile(file: Blob | Uint8Array, filename: string, task?: string, opts?: CallOptions): Promise<ArtifactInfo> {
    const fd = new FormData();
    const blob = file instanceof Blob ? file : new Blob([new Uint8Array(file)]);
    fd.append('file', blob, filename);
    if (task) fd.append('task', task);
    const res = await this.fetchImpl(`${this.baseUrl}/rpc/v1/files/upload`, {
      method: 'POST',
      headers: this.headers(opts),
      body: fd,
      signal: opts?.signal,
    });
    if (!res.ok) await this.fail(res);
    return (await res.json()) as ArtifactInfo;
  }
  async uploadSandboxInput(file: Blob | Uint8Array, filename: string, opts?: CallOptions): Promise<StorageUploadInputResult> {
    const fd = new FormData();
    const blob = file instanceof Blob ? file : new Blob([new Uint8Array(file)]);
    fd.append('file', blob, filename);
    const res = await this.fetchImpl(`${this.baseUrl}/rpc/v1/sandbox/files/upload`, {
      method: 'POST',
      headers: this.headers(opts),
      body: fd,
      signal: opts?.signal,
    });
    if (!res.ok) await this.fail(res);
    const body = (await res.json()) as { data?: StorageUploadInputResult } & StorageUploadInputResult;
    return (body && typeof body === 'object' && body.data ? body.data : body) as StorageUploadInputResult;
  }
  async downloadArtifact(key: string, opts?: CallOptions): Promise<Response> {
    const res = await this.fetchImpl(`${this.baseUrl}/rpc/v1/files/artifacts/download?key=${enc(key)}`, { method: 'GET', headers: this.headers(opts), signal: opts?.signal });
    if (!res.ok) await this.fail(res);
    return res;
  }
  listWebhooks(opts?: CallOptions): Promise<Webhook[]> { return this.rpcField('webhook.list', {}, 'webhooks', opts); }
  upsertWebhook(req: UpsertWebhookRequest, opts?: CallOptions): Promise<Webhook> { return this.callRpc('webhook.upsert', req as unknown as Obj, opts); }
  async deleteWebhook(id: string, opts?: CallOptions): Promise<void> { await this.callRpc('webhook.delete', { id }, opts); }
  listApprovals(query?: ListApprovalsQuery, opts?: CallOptions): Promise<ToolApproval[]> { return this.rpcField('approval.list', (query as unknown as Obj) ?? {}, 'approvals', opts); }
  decideApproval(id: string, approved: boolean, reason = '', opts?: CallOptions): Promise<ToolApproval> { return this.callRpc('approval.decide', { id, approved, reason }, opts); }

  listTeams(opts?: CallOptions): Promise<Obj[]> { return this.rpcField('team.list', {}, 'teams', opts); }
  runTeam(teamId: string, req: { goal: string; timeout_seconds?: number }, opts?: CallOptions): Promise<{ team?: Obj; result: InvokeResult; board?: Obj[] }> {
    return this.callRpc('team.run', { team_id: teamId, ...(req as unknown as Obj) }, opts);
  }

  snapshotSession(task: string, sessionId = 'default', suspend = false, opts?: CallOptions): Promise<Obj> {
    return this.callRpc('session.snapshot', { task, session_id: sessionId, suspend }, opts);
  }
  getWorkspaceTree(task: string, sessionId = 'default', path = '', maxEntries = 500, opts?: CallOptions): Promise<Obj> {
    return this.callRpc('session.workspaceTree', { task, session_id: sessionId, ...(path ? { path } : {}), max_entries: maxEntries }, opts);
  }
  readWorkspaceFile(task: string, sessionId: string, path: string, maxBytes = 262144, opts?: CallOptions): Promise<Obj> {
    return this.callRpc('session.workspaceFile', { task, session_id: sessionId || 'default', path, max_bytes: maxBytes }, opts);
  }
  getWorkspaceDiff(task: string, sessionId = 'default', path = '', opts?: CallOptions): Promise<Obj> {
    return this.callRpc('session.workspaceDiff', { task, session_id: sessionId, ...(path ? { path } : {}) }, opts);
  }
  listTriggers(opts?: CallOptions): Promise<Obj[]> { return this.rpcField('trigger.list', {}, 'triggers', opts); }
  upsertTrigger(req: Obj, opts?: CallOptions): Promise<Obj> { return this.callRpc('trigger.upsert', req, opts); }
  deleteTrigger(id: string, opts?: CallOptions): Promise<{ deleted: boolean }> { return this.callRpc('trigger.delete', { id }, opts); }
  fireTrigger(id: string, event = 'manual', payload?: Obj, opts?: CallOptions): Promise<Obj> {
    return this.callRpc('trigger.fire', { id, event, ...(payload ? { payload } : {}) }, opts);
  }

  streamRpc(method: string, params: Obj = {}, opts?: CallOptions): AsyncGenerator<StreamEvent> {
    const clean = method.trim().replace(/^\/+/, '');
    return this.sse('POST', `/rpc/v1/${clean}`, params, opts);
  }

  async callRpc<T = Obj>(method: string, params: Obj = {}, opts?: CallOptions): Promise<T> {
    const clean = method.trim().replace(/^\/+/, '');
    const env = await this.post<{ ok: boolean; data?: T; error?: { code?: string; message?: string } }>(`/rpc/v1/${clean}`, params, opts);
    if (!env.ok && env.error) {
      throw new Error(`RPC ${clean} (${env.error.code || 'error'}): ${env.error.message || 'unknown error'}`);
    }
    return env.data as T;
  }
}

/** Verifies X-Apex-Signature-256 using WebCrypto HMAC-SHA256. */
export async function verifyWebhookSignature(secret: string, timestamp: string, rawBody: string | Uint8Array, signatureHeader: string): Promise<boolean> {
  if (!secret || !signatureHeader) return false;
  const te = new TextEncoder();
  const key = await globalThis.crypto.subtle.importKey('raw', te.encode(secret), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
  const prefix = te.encode(`${timestamp}.`), body = typeof rawBody === 'string' ? te.encode(rawBody) : rawBody;
  const payload = new Uint8Array(prefix.length + body.length);
  payload.set(prefix, 0);
  payload.set(body, prefix.length);
  const sig = new Uint8Array(await globalThis.crypto.subtle.sign('HMAC', key, payload));
  const expected = `sha256=${Array.from(sig, (b) => b.toString(16).padStart(2, '0')).join('')}`;
  const actual = signatureHeader.trim();
  if (expected.length !== actual.length) return false;
  let diff = 0;
  for (let i = 0; i < expected.length; i++) diff |= expected.charCodeAt(i) ^ actual.charCodeAt(i);
  return diff === 0;
}
