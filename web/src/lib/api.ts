import type * as T from '../types/api';
import { getLang } from './i18n';

const initPath = window.location.pathname;
export const APP_BASE = initPath === '/platform' || initPath.startsWith('/platform/') ? '/platform' : '';
export const APP_HOME = APP_BASE ? `${APP_BASE}/` : '/';
export const RPC_BASE = `${APP_BASE}/rpc/v1`;
export const FULL_RPC_BASE = `${window.location.origin}${RPC_BASE}`;
export const FILES_BASE = `${RPC_BASE}/files`;

export interface RPCMethodSchema {
  type?: string;
  format?: string;
  description?: string;
  enum?: string[];
  required?: string[];
  properties?: Record<string, RPCMethodSchema>;
  items?: RPCMethodSchema;
}

export interface RPCMethodDoc {
  method: string;
  group: string;
  scope: 'invoke' | 'manage' | 'public' | string;
  streaming: boolean;
  summary_zh: string;
  summary_en: string;
  description_zh?: string;
  description_en?: string;
  input_schema?: RPCMethodSchema;
  output_schema?: RPCMethodSchema;
  example?: Record<string, unknown>;
}

export interface RPCCatalog {
  version: string;
  protocol: string;
  base: string;
  methods: RPCMethodDoc[];
}

export async function fetchRPCCatalog(lang?: 'zh' | 'en'): Promise<RPCCatalog> {
  const q = lang || getLang();
  const res = await fetch(`${RPC_BASE}/catalog?lang=${encodeURIComponent(q)}`, { credentials: 'same-origin' });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as RPCCatalog;
}

const ACTIVE_TENANT_KEY = 'apex_active_tenant';
let currentActiveTenant = localStorage.getItem(ACTIVE_TENANT_KEY) || 'default';
export const getActiveTenant = () => currentActiveTenant || 'default';
export function setActiveTenant(slug: string): void {
  currentActiveTenant = (slug || 'default').trim() || 'default';
  localStorage.setItem(ACTIVE_TENANT_KEY, currentActiveTenant);
}

const tenantHeaders = (): Record<string, string> => ({ 'X-Tenant-ID': getActiveTenant() });
const enc = encodeURIComponent;
export const artifactDownloadURL = (downloadPath: string, inline = false) => {
  const normalized = String(downloadPath ?? '')
    .trim()
    .replace(/^\/+/, '')
    .replace(/^api\/v1\/artifacts\/download(?=[/?#]|$)/, 'rpc/v1/files/artifacts/download');
  const sep = normalized.includes('?') ? '&' : '?';
  return `${APP_BASE}/${normalized}${inline ? `${sep}inline=1` : ''}`;
};

const SYS_WS = new Set(['platform-go-ws', 'platform-omp-ws', 'platform-pi-ws', 'platform-ai-client']);
const SYS_WS_PREFIXES = ['platform-go-ws-', 'platform-omp-ws-', 'platform-pi-ws-', 'ws-tpl-'];
export const isSystemWorkspace = (name?: string | null) => {
  const s = (name || '').trim();
  return !s || SYS_WS.has(s) || SYS_WS_PREFIXES.some((p) => s.startsWith(p));
};

interface RPCEnvelope<R> {
  ok: boolean;
  data?: R;
  error?: { code?: string; message?: string };
}

function extractRPCError(raw: unknown, fallbackStatus: number): string {
  if (raw && typeof raw === 'object') {
    const env = raw as { error?: string | { message?: string } };
    if (typeof env.error === 'string' && env.error) return env.error;
    if (env.error && typeof env.error === 'object' && env.error.message) return env.error.message;
  }
  return `HTTP ${fallbackStatus}`;
}

export async function rpcCall<R>(method: string, params?: Record<string, unknown>, signal?: AbortSignal): Promise<R> {
  const res = await fetch(`${RPC_BASE}/${method}`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { ...tenantHeaders(), 'Content-Type': 'application/json' },
    body: JSON.stringify(params ?? {}),
    signal,
  });
  const payload = (await res.json().catch(() => ({}))) as RPCEnvelope<R>;
  if (res.status === 401 && !method.startsWith('auth.')) {
    window.dispatchEvent(new CustomEvent('apex:unauthorized'));
  }
  if (!res.ok || payload.ok === false) {
    throw new Error(extractRPCError(payload, res.status));
  }
  return payload.data as R;
}

type SSEHandler = (eventType: string, payload: T.BridgeSSEEvent) => void;

async function consumeSSE(res: Response, onEvent: SSEHandler): Promise<void> {
  if (!res.body) throw new Error('empty SSE response body');
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += decoder.decode(value, { stream: true });
    const chunks = buf.split('\n\n');
    buf = chunks.pop() ?? '';
    for (const chunk of chunks) {
      let evType = 'message', dataStr = '', evID = '';
      for (const line of chunk.split('\n')) {
        if (line.startsWith('id:')) evID = line.slice(3).trim();
        else if (line.startsWith('event:')) evType = line.slice(6).trim();
        else if (line.startsWith('data:')) dataStr += line.slice(5).trim();
      }
      if (!dataStr) continue;
      try {
        const parsed = JSON.parse(dataStr) as T.BridgeSSEEvent;
        if (evID && parsed && typeof parsed === 'object' && parsed.seq == null) {
          const n = Number(evID);
          if (Number.isFinite(n) && n > 0) parsed.seq = n;
        }
        onEvent(evType, parsed);
      } catch { /* ignore keepalive */ }
    }
  }
}

async function rpcStream(method: string, params: Record<string, unknown>, onEvent: SSEHandler, signal?: AbortSignal): Promise<void> {
  const res = await fetch(`${RPC_BASE}/${method}`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { ...tenantHeaders(), 'Content-Type': 'application/json', 'X-Apex-Client': 'web' },
    body: JSON.stringify(params),
    signal,
  });
  if (!res.ok) {
    const txt = await res.text().catch(() => '');
    let msg = txt;
    try { msg = extractRPCError(JSON.parse(txt), res.status); } catch { /* raw text */ }
    throw new Error(msg || `HTTP ${res.status}`);
  }
  await consumeSSE(res, onEvent);
}

export const hubAPI = {
  getPublicMeta: () => rpcCall<{ brand_name: string; auth_enabled: boolean }>('auth.meta'),
  getMe: () => rpcCall<T.AuthMeResponse>('auth.me'),
  login: (username: string, password: string) => rpcCall<{ user: T.User; expires_at: string }>('auth.login', { username, password }),
  logout: () => rpcCall<{ logged_out: boolean }>('auth.logout'),
  changePassword: (old_password: string, new_password: string) => rpcCall<{ updated: boolean }>('auth.changePassword', { old_password, new_password }),

  listUsers: () => rpcCall<{ users: T.User[] }>('user.list'),
  createUser: (p: T.CreateUserRequest) => rpcCall<T.User>('user.create', p),
  updateUser: (id: string, p: { display_name?: string; role?: string; disabled?: boolean; password?: string }) => rpcCall<T.User>('user.update', { id, ...p }),
  deleteUser: (id: string) => rpcCall<{ deleted: boolean }>('user.delete', { id }),

  listTenants: () => rpcCall<{ tenants: T.Tenant[] }>('tenant.list'),
  createTenant: (p: { slug: string; name: string; description?: string }) => rpcCall<T.Tenant>('tenant.create', p),
  updateTenant: (id: string, p: { name?: string; description?: string }) => rpcCall<T.Tenant>('tenant.update', { id, ...p }),
  deleteTenant: (id: string) => rpcCall<{ deleted: boolean }>('tenant.delete', { id }),
  listTenantMembers: (id: string) => rpcCall<{ members: T.TenantMember[] }>('tenant.listMembers', { id }),
  upsertTenantMember: (id: string, p: { user_id?: string; username?: string; role: string }) => rpcCall<T.TenantMember>('tenant.upsertMember', { tenant_id: id, ...p }),
  deleteTenantMember: (id: string, uid: string) => rpcCall<{ deleted: boolean }>('tenant.deleteMember', { tenant_id: id, user_id: uid }),

  listAPIKeys: (all = false, tenantID?: string) => rpcCall<{ api_keys: T.APIKey[] }>('apiKey.list', { all, ...(tenantID ? { tenant_id: tenantID } : {}) }),
  createAPIKey: (p: { name: string; tenant_id?: string; scopes: string[]; allowed_agents?: string[]; expires_in_days?: number }) => rpcCall<T.CreateAPIKeyResponse>('apiKey.create', p),
  revokeAPIKey: (id: string) => rpcCall<{ revoked: boolean }>('apiKey.revoke', { id }),
  deleteAPIKey: (id: string) => rpcCall<{ deleted: boolean }>('apiKey.delete', { id }),

  getInfo: () => rpcCall<T.SystemInfo>('system.info'),
  getSystemResources: (refresh = false) => rpcCall<T.SystemResourceStatus>('system.resources', { refresh }),
  suspendIdleSandboxes: (idleMinutes: number, atespace?: string) =>
    rpcCall<T.SuspendIdleResult>('system.suspendIdle', { idle_minutes: idleMinutes, ...(atespace ? { atespace } : {}) }),
  getSpec: () => rpcCall<{ markdown: string }>('system.spec'),
  registerTemplate: (p: Partial<T.AgentTemplate>) => rpcCall<T.AgentTemplate>('template.register', p as Record<string, unknown>),
  deleteTemplate: (id: string) => rpcCall<{ deleted: boolean }>('template.delete', { id }),
  upsertModel: (p: Record<string, unknown>) => rpcCall<T.ModelConfig>('model.upsert', p),
  deleteModel: (id: string) => rpcCall<{ deleted: boolean }>('model.delete', { id }),
  testModel: (p: Record<string, unknown>) => rpcCall<T.ModelTestResult>('model.test', p),

  listWebhooks: () => rpcCall<{ webhooks: T.Webhook[] }>('webhook.list'),
  upsertWebhook: (p: { id?: string; name: string; task_name?: string; url: string; secret?: string; events?: string[]; headers?: Record<string, string>; enabled?: boolean }) =>
    rpcCall<T.Webhook>('webhook.upsert', p as Record<string, unknown>),
  deleteWebhook: (id: string) => rpcCall<{ deleted: boolean }>('webhook.delete', { id }),
  testWebhook: (id: string) => rpcCall<T.WebhookDelivery>('webhook.test', { id }),
  listWebhookDeliveries: (limit = 50, runID = '') => rpcCall<{ deliveries: T.WebhookDelivery[] }>('webhook.deliveries', { limit, ...(runID ? { run_id: runID } : {}) }),

  listTriggers: () => rpcCall<{ triggers: T.AgentTrigger[] }>('trigger.list'),
  upsertTrigger: (p: Record<string, unknown>) => rpcCall<T.AgentTrigger>('trigger.upsert', p),
  deleteTrigger: (id: string) => rpcCall<{ deleted: boolean }>('trigger.delete', { id }),
  fireTrigger: (id: string, event = 'manual', payload?: Record<string, unknown>) =>
    rpcCall<T.TriggerFireResult>('trigger.fire', { id, event, ...(payload ? { payload } : {}) }),
  listTriggerDeliveries: (limit = 50, triggerID = '') =>
    rpcCall<{ deliveries: T.TriggerDelivery[] }>('trigger.deliveries', { limit, ...(triggerID ? { trigger_id: triggerID } : {}) }),

  listTasks: () => rpcCall<{ tasks?: T.AXTask[] }>('agent.list'),
  createTask: (p: Record<string, unknown>, signal?: AbortSignal) => rpcCall<T.AXTask>('agent.create', p, signal),
  suspendTask: (name: string) => rpcCall<T.AXTask>('agent.suspend', { task: name }),
  resumeTask: (name: string) => rpcCall<T.AXTask>('agent.resume', { task: name }),
  deleteTask: (name: string) => rpcCall<{ deleted: boolean }>('agent.delete', { task: name }),
  cancelRun: (runID: string) => rpcCall<unknown>('run.cancel', { id: runID }),
  listApprovals: (p?: { status?: string; run_id?: string; limit?: number }) =>
    rpcCall<{ approvals: T.ToolApproval[] }>('approval.list', (p ?? {}) as Record<string, unknown>),
  decideApproval: (id: string, approved: boolean, reason = '') =>
    rpcCall<T.ToolApproval>('approval.decide', { id, approved, ...(reason.trim() ? { reason: reason.trim() } : {}) }),

  listRuns: (p?: { task?: string; session_id?: string; source?: string; status?: string; caller?: string; trace_id?: string; q?: string; root_only?: boolean; from?: string; to?: string; limit?: number; offset?: number }) =>
    rpcCall<T.RunListResult>('run.list', (p ?? {}) as Record<string, unknown>),
  getRun: (runID: string) => rpcCall<T.AgentRunRecord>('run.get', { id: runID }),
  getRunStats: (p?: { task?: string; range?: '24h' | '7d' | '30d' | 'all' }) =>
    rpcCall<T.RunStats>('run.stats', (p ?? {}) as Record<string, unknown>),
  getRunTrace: (runID: string) => rpcCall<T.RunTraceDetail>('run.trace', { id: runID }),
  getSessionTrajectory: (task: string, sessionID = 'default', limit = 50) =>
    rpcCall<T.SessionTrajectory>('session.trajectory', { task, session_id: sessionID || 'default', limit }),
  lifecycle: (p: { task?: string; range: string; kind: string; limit: number; offset: number }) =>
    rpcCall<T.LifecycleReport>('run.lifecycle', p as Record<string, unknown>),
  listGlobalSessions: (p?: { task?: string; session_id?: string; q?: string; limit?: number; offset?: number }) =>
    rpcCall<{ sessions: T.GlobalSessionSummary[]; total?: number }>('session.list', (p ?? {}) as Record<string, unknown>),

  listSkills: () => rpcCall<{ skills: T.SkillItem[] }>('skill.list'),
  upsertSkill: (p: Record<string, unknown>) => rpcCall<T.SkillItem>('skill.upsert', p),
  uploadSkillZip: async (file: File, opts?: { id?: string; name?: string; slug?: string; description?: string; category?: string; version?: string; is_shared?: boolean }): Promise<T.SkillZipUploadResult> => {
    const fd = new FormData();
    fd.append('file', file, file.name);
    if (opts?.id) fd.append('id', opts.id);
    if (opts?.name) fd.append('name', opts.name);
    if (opts?.slug) fd.append('slug', opts.slug);
    if (opts?.description) fd.append('description', opts.description);
    if (opts?.category) fd.append('category', opts.category);
    if (opts?.version) fd.append('version', opts.version);
    if (opts?.is_shared !== undefined) fd.append('is_shared', opts.is_shared ? 'true' : 'false');
    const res = await fetch(`${FILES_BASE}/skills/upload-zip`, { method: 'POST', headers: { 'X-Tenant-ID': getActiveTenant() }, body: fd, credentials: 'same-origin' });
    const text = await res.text();
    let data: unknown = null;
    try { data = text ? JSON.parse(text) : null; } catch { /* non-json */ }
    if (!res.ok) throw new Error(extractRPCError(data, res.status) || text);
    return data as T.SkillZipUploadResult;
  },
  deleteSkill: (id: string) => rpcCall<{ deleted: boolean }>('skill.delete', { id }),
  listMCPServers: () => rpcCall<{ mcp_servers: T.MCPServerItem[] }>('mcp.list'),
  upsertMCPServer: (p: Record<string, unknown>) => rpcCall<T.MCPServerItem>('mcp.upsert', p),
  deleteMCPServer: (id: string) => rpcCall<{ deleted: boolean }>('mcp.delete', { id }),
  discoverMCPTools: (id: string) => rpcCall<{ tools: T.MCPToolDescriptor[] }>('mcp.discover', { id }),
  listEnvProfiles: () => rpcCall<{ env_profiles: T.EnvProfile[] }>('envProfile.list'),
  upsertEnvProfile: (p: Record<string, unknown>) => rpcCall<T.EnvProfile>('envProfile.upsert', p),
  deleteEnvProfile: (id: string) => rpcCall<{ deleted: boolean }>('envProfile.delete', { id }),

  listMemories: () => rpcCall<{ memories: T.MemoryItem[] }>('memory.list'),
  getMemory: (id: string) => rpcCall<T.MemoryItem>('memory.get', { id }),
  upsertMemory: (p: Record<string, unknown>) => rpcCall<T.MemoryItem>('memory.save', p),
  uploadMemoryFile: async (file: File, opts?: { category?: string; inject_mode?: string; is_shared?: boolean }): Promise<T.MemoryItem> => {
    const fd = new FormData();
    fd.append('file', file, file.name);
    if (opts?.category) fd.append('category', opts.category);
    if (opts?.inject_mode) fd.append('inject_mode', opts.inject_mode);
    if (opts?.is_shared !== undefined) fd.append('is_shared', opts.is_shared ? 'true' : 'false');
    const res = await fetch(`${FILES_BASE}/memories/upload`, { method: 'POST', headers: { 'X-Tenant-ID': getActiveTenant() }, body: fd, credentials: 'same-origin' });
    const text = await res.text();
    let data: unknown = null;
    try { data = text ? JSON.parse(text) : null; } catch { /* non-json */ }
    if (!res.ok) throw new Error(extractRPCError(data, res.status) || text);
    return data as T.MemoryItem;
  },
  deleteMemory: (id: string) => rpcCall<{ deleted: boolean }>('memory.delete', { id }),
  listMemoryVersions: (id: string, limit = 30) => rpcCall<{ versions: T.MemoryVersion[] }>('memory.versions', { id, limit }),
  rollbackMemory: (id: string, version: number, expectedVersion: number) =>
    rpcCall<T.MemoryItem>('memory.rollback', { id, version, expected_version: expectedVersion }),
  createDreamJob: (p: { sessions: T.MemorySourceSession[]; target_memory_id?: string; model_config_id?: string; template?: string; instruction?: string; auto_save?: boolean; memory_name?: string }) =>
    rpcCall<T.MemoryDreamJob>('memory.dream', p as Record<string, unknown>),
  listDreamJobs: (limit = 30) => rpcCall<{ jobs: T.MemoryDreamJob[] }>('memory.listDreamJobs', { limit }),
  getDreamJob: (id: string) => rpcCall<T.MemoryDreamJob>('memory.getDreamJob', { id }),

  listTaskSessions: (name: string) => rpcCall<{ sessions: T.TaskSessionSummary[] }>('session.listByAgent', { task: name }),
  createTaskSession: (name: string, opts?: string | ({ session_id?: string } & T.SessionConfig)) =>
    rpcCall<T.TaskSessionSummary>('session.create', { task: name, ...(typeof opts === 'string' ? { session_id: opts } : (opts || {})) }),
  getTaskSessionConfig: (name: string, sessionID: string) =>
    rpcCall<T.SessionConfig>('session.getConfig', { task: name, session_id: sessionID }),
  updateTaskSessionConfig: (name: string, sessionID: string, cfg: T.SessionConfig) =>
    rpcCall<T.SessionConfig>('session.configure', { task: name, session_id: sessionID, ...cfg }),
  compactSession: (name: string, sessionID = 'default', keepRecentTurns = 2) =>
    rpcCall<T.SessionCompactionResult>('session.compact', { task: name, session_id: sessionID || 'default', keep_recent_turns: keepRecentTurns }),
  snapshotSession: (name: string, sessionID = 'default', suspend = false) =>
    rpcCall<T.SessionSnapshotResult>('session.snapshot', { task: name, session_id: sessionID || 'default', suspend }),
  getSessionWorkspaceTree: (name: string, sessionID = 'default', path = '', maxEntries = 500) =>
    rpcCall<T.SessionWorkspaceTreeResult>('session.workspaceTree', { task: name, session_id: sessionID || 'default', ...(path ? { path } : {}), max_entries: maxEntries }),
  readSessionWorkspaceFile: (name: string, sessionID = 'default', path: string, maxBytes = 262144) =>
    rpcCall<T.SessionWorkspaceFileResult>('session.workspaceFile', { task: name, session_id: sessionID || 'default', path, max_bytes: maxBytes }),
  getSessionWorkspaceDiff: (name: string, sessionID = 'default', path = '') =>
    rpcCall<T.SessionWorkspaceDiffResult>('session.workspaceDiff', { task: name, session_id: sessionID || 'default', ...(path ? { path } : {}) }),
  deleteTaskSession: (name: string, sessionID: string) =>
    rpcCall<{ deleted: boolean }>('session.delete', { task: name, session_id: sessionID }),
  getMessages: (name: string, sessionID = 'default') =>
    rpcCall<{ session_id?: string; messages: T.TranscriptMessage[]; active_run?: { id: string; session_id: string; prompt: string; created_at: string; last_seq: number; turn: T.TranscriptMessage } }>(
      'session.messages',
      { task: name, session_id: sessionID || 'default' },
    ),
  clearMessages: (name: string, sessionID = 'default') =>
    rpcCall<{ cleared: boolean }>('session.clearMessages', { task: name, session_id: sessionID || 'default' }),

  listGateways: () => rpcCall<{ gateways?: T.AXGateway[] }>('gateway.list'),
  upsertGateway: (p: Record<string, unknown>) => rpcCall<T.AXGateway>('gateway.upsert', p),
  deleteGateway: (name: string) => rpcCall<{ deleted: boolean }>('gateway.delete', { name }),

  listWorkspaces: () => rpcCall<{ workspaces?: T.AXWorkspace[] }>('workspace.list'),
  createWorkspace: (p: Record<string, unknown>) => rpcCall<T.AXWorkspace>('workspace.create', p),
  deleteWorkspace: (name: string) => rpcCall<{ deleted: boolean }>('workspace.delete', { name }),
  uploadWorkspaceBundle: (entries: Array<{ file: File; relPath: string }>, extractArchives = true, onProgress?: (loaded: number, total: number, pct: number) => void): Promise<T.WorkspaceUploadBundle> => {
    const fd = new FormData();
    fd.append('extract_archives', extractArchives ? 'true' : 'false');
    for (const { file, relPath } of entries) { fd.append('files', file, file.name); fd.append('paths', relPath); }
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', `${FILES_BASE}/workspaces/upload`);
      xhr.setRequestHeader('X-Tenant-ID', getActiveTenant());
      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && onProgress) onProgress(ev.loaded, ev.total, ev.total > 0 ? Math.min(100, Math.round((ev.loaded / ev.total) * 100)) : 0);
      };
      xhr.onload = () => {
        let data: Record<string, unknown> = {};
        try { data = JSON.parse(xhr.responseText || '{}'); } catch { /* ignore */ }
        if (xhr.status >= 200 && xhr.status < 300) resolve(data as unknown as T.WorkspaceUploadBundle);
        else reject(new Error(extractRPCError(data, xhr.status)));
      };
      xhr.onerror = () => reject(new Error(getLang() === 'en' ? 'Network error: failed to upload bundle' : '网络错误：上传文件包失败'));
      xhr.onabort = () => reject(new Error(getLang() === 'en' ? 'Upload canceled' : '上传已取消'));
      xhr.send(fd);
    });
  },

  listArtifacts: (task?: string) => rpcCall<{ bucket: string; artifacts: T.ArtifactInfo[] }>('artifact.list', task ? { task } : {}),
  deleteArtifact: (key: string) => rpcCall<{ deleted: boolean }>('artifact.delete', { key }),
  uploadInputFile: async (file: File, task?: string): Promise<T.ArtifactInfo> => {
    const fd = new FormData();
    fd.append('file', file, file.name);
    if (task) fd.append('task', task);
    const res = await fetch(`${FILES_BASE}/upload`, { method: 'POST', headers: tenantHeaders(), body: fd, credentials: 'same-origin' });
    const text = await res.text();
    let data: unknown = null;
    try { data = text ? JSON.parse(text) : null; } catch { /* non-json */ }
    if (!res.ok) throw new Error(extractRPCError(data, res.status) || text);
    return data as T.ArtifactInfo;
  },
  fetchArtifactText: async (key: string) => {
    const res = await fetch(`${FILES_BASE}/artifacts/download?inline=1&key=${enc(key)}`, { headers: tenantHeaders(), credentials: 'same-origin' });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.text();
  },
  fetchArtifactBlob: async (key: string): Promise<{ blob: Blob; contentType: string }> => {
    const res = await fetch(`${FILES_BASE}/artifacts/download?inline=1&key=${enc(key)}`, { headers: tenantHeaders(), credentials: 'same-origin' });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const blob = await res.blob();
    return { blob, contentType: res.headers.get('content-type') || blob.type || '' };
  },

  listTeams: () => rpcCall<{ teams: T.AgentTeam[] }>('team.list'),
  createTeam: (p: Record<string, unknown>) => rpcCall<T.AgentTeam>('team.create', p),
  updateTeam: (id: string, p: Record<string, unknown>) => rpcCall<T.AgentTeam>('team.update', { team_id: id, ...p }),
  deleteTeam: (id: string) => rpcCall<{ deleted: boolean }>('team.delete', { team_id: id }),
  listTeamSessions: (id: string) => rpcCall<{ team_id: string; sessions: T.TeamSessionSummary[] }>('team.sessions', { team_id: id }),
  getTeamBoard: (id: string, limit = 80, sessionID?: string) =>
    rpcCall<{ team_id: string; session_id?: string; messages: T.TeamBoardMessage[] }>('team.listBoard', { team_id: id, limit, ...(sessionID ? { session_id: sessionID } : {}) }),
  postTeamBoard: (id: string, p: { session_id?: string; from?: string; to?: string; content: string }) =>
    rpcCall<T.TeamBoardMessage>('team.postBoard', { team_id: id, ...p }),
  runTeam: (id: string, goal: string, timeoutSeconds = 300, sessionID?: string) =>
    rpcCall<T.TeamRunResponse>('team.run', { team_id: id, goal, timeout_seconds: timeoutSeconds, ...(sessionID ? { session_id: sessionID } : {}) }),

  listSwarms: (teamID?: string, limit = 50) =>
    rpcCall<{ swarms: T.SwarmInfo[] }>('swarm.list', { ...(teamID ? { team_id: teamID } : {}), limit }),
  getSwarm: (p: { swarm_id?: string; team_id?: string; session_id?: string; etag?: string }) =>
    rpcCall<T.SwarmSnapshot>('swarm.get', p as Record<string, unknown>),
  startSwarm: (teamID: string, goal: string, sessionID?: string, title?: string) =>
    rpcCall<T.SwarmStartResponse>('swarm.start', { team_id: teamID, goal, ...(sessionID ? { session_id: sessionID } : {}), ...(title ? { title } : {}) }),
  postSwarm: (p: { swarm_id?: string; team_id?: string; session_id?: string; text: string; channel?: string }) =>
    rpcCall<T.SwarmPost>('swarm.post', p as Record<string, unknown>),
  killSwarmMember: (swarmID: string, name: string) =>
    rpcCall<{ swarm_id: string; killed: string[] }>('swarm.kill', { swarm_id: swarmID, name }),
  switchSwarmMemberModel: (swarmID: string, name: string, p: { model_config_id?: string; model?: string }) =>
    rpcCall<{ swarm_id: string; switched: string[]; model: string; model_config_id: string }>('swarm.model', { swarm_id: swarmID, name, ...p }),
  endSwarm: (swarmID: string, summary?: string) =>
    rpcCall<Record<string, unknown>>('swarm.end', { swarm_id: swarmID, ...(summary ? { summary } : {}) }),
  swarmChannel: (swarmID: string, action: 'list' | 'create' | 'archive', name?: string) =>
    rpcCall<{ swarm_id: string; channels: T.SwarmChannel[] }>('swarm.channel', { swarm_id: swarmID, action, ...(name ? { name } : {}) }),

  streamChat: async (taskName: string, message: string, onEvent: SSEHandler, signal?: AbortSignal, sessionID = 'default', opts?: { reasoning_effort?: string; attachments?: T.AttachmentInput[]; response_format?: T.ResponseFormat }) => {
    let runID = '', lastSeq = 0, finished = false;
    const handleEvent: SSEHandler = (evType, payload) => {
      if (evType === 'run_started') {
        runID = payload.run_id || payload.req_id || runID;
        onEvent(evType, payload);
        return;
      }
      const evSeq = typeof payload.seq === 'number' ? payload.seq : payload.meta?.seq;
      if (typeof evSeq === 'number' && evSeq > lastSeq) lastSeq = evSeq;
      if (evType === 'done' || evType === 'error') finished = true;
      onEvent(evType, payload);
    };
    try {
      await rpcStream(
        'agent.invokeStream',
        {
          task: taskName,
          message,
          session_id: sessionID || 'default',
          ...(opts?.reasoning_effort ? { reasoning_effort: opts.reasoning_effort } : {}),
          ...(opts?.attachments?.length ? { attachments: opts.attachments } : {}),
          ...(opts?.response_format ? { response_format: opts.response_format } : {}),
        },
        handleEvent,
        signal,
      );
    } catch (err) {
      if (signal?.aborted || !runID) throw err;
    }
    for (let i = 0; !finished && runID && !signal?.aborted && i < 20; i++) {
      onEvent('status', { message: getLang() === 'en' ? 'Reconnecting to control plane, resuming live stream...' : '控制面重连中，正在自动续订未完成的执行流...' });
      await new Promise((r) => setTimeout(r, 1500));
      if (signal?.aborted) break;
      try {
        await rpcStream('run.stream', { id: runID, after_seq: lastSeq }, handleEvent, signal);
      } catch { /* retry until backend finishes rolling restart */ }
    }
  },

  streamRun: async (runID: string, afterSeq: number, onEvent: SSEHandler, signal?: AbortSignal) => {
    await rpcStream('run.stream', { id: runID, after_seq: Math.max(0, afterSeq) }, onEvent, signal);
  },

  streamCopilot: async (
    req: { messages: T.CopilotMessage[]; model_config_id?: string; mode?: T.CopilotMode; context?: T.CopilotContext },
    onEvent: SSEHandler,
    signal?: AbortSignal,
  ) => {
    await rpcStream('copilot.chat', req as Record<string, unknown>, onEvent, signal);
  },

  listSandboxTemplates: () => rpcCall<{ items: T.SandboxTemplateItem[] }>('sandboxTemplate.list'),
  upsertSandboxTemplate: (p: Record<string, unknown>) => rpcCall<T.SandboxTemplateItem>('sandboxTemplate.upsert', p),
  deleteSandboxTemplate: (name: string) => rpcCall<{ deleted: boolean }>('sandboxTemplate.delete', { name }),
  listSandboxExecutions: (limit = 30) => rpcCall<{ executions: T.SandboxExecutionItem[] }>('sandbox.list', { limit }),
  listSandboxInstances: () => rpcCall<{ instances: T.SandboxInstanceItem[] }>('sandbox.instances'),
  getSandboxInstance: (taskName: string) => rpcCall<T.SandboxInstanceDetail>('sandbox.instance', { task_name: taskName }),
  destroySandboxInstance: (taskName: string) => rpcCall<{ deleted: boolean }>('sandbox.destroy', { task_name: taskName }),
  debugSandboxInstance: (p: { task_name: string; command: string[]; workdir?: string; timeout_seconds?: number }) =>
    rpcCall<T.SandboxDebugExecResult>('sandbox.debugExec', p as Record<string, unknown>),
  getSandboxPolicy: () => rpcCall<T.SandboxPolicy>('sandbox.getPolicy'),
  updateSandboxPolicy: (p: {
    ephemeral_idle_seconds?: number;
    persistent_idle_seconds?: number;
    storage_warm_idle_seconds?: number;
    default_warm_pool_size?: number;
    reset?: boolean;
  }) => rpcCall<T.SandboxPolicy>('sandbox.updatePolicy', p as Record<string, unknown>),
  execSandbox: (p: Record<string, unknown>) => rpcCall<T.SandboxExecutionItem>('sandbox.exec', p),
  getSandboxStatus: (execID: string) => rpcCall<T.SandboxExecutionItem>('sandbox.status', { exec_id: execID }),
  cancelSandboxExec: (execID: string) => rpcCall<T.SandboxExecutionItem>('sandbox.cancel', { exec_id: execID }),
  listStorageSpaces: (limit = 50) => rpcCall<{ spaces: T.StorageSpaceItem[] }>('files.spaces', { limit }),
  listStorageFiles: (p: { storage_id?: string; storage_key?: string; prefix?: string; version?: number; limit?: number }) =>
    rpcCall<T.StorageListResult>('files.list', p as Record<string, unknown>),
  readStorageFile: (p: { storage_id?: string; storage_key?: string; path: string; version?: number; encoding?: string }) =>
    rpcCall<T.StorageReadResult>('files.read', p as Record<string, unknown>),
  writeStorageFile: (p: { storage_id?: string; storage_key?: string; path: string; content?: string; content_base64?: string; expected_version?: number }) =>
    rpcCall<T.StorageWriteResult>('files.write', p as Record<string, unknown>),
  deleteStorageFile: (p: { storage_id?: string; storage_key?: string; path: string; expected_version?: number }) =>
    rpcCall<T.StorageDeleteResult>('files.delete', p as Record<string, unknown>),
  publishStorageFile: (p: { storage_id?: string; storage_key?: string; path: string; version?: number; filename?: string }) =>
    rpcCall<T.ArtifactInfo>('files.publish', p as Record<string, unknown>),
};
