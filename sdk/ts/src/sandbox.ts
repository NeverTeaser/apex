import type { ApexClient } from './client.js';
import type { ApexClientOptions, ArtifactInfo, CallOptions, StreamEvent } from './types.js';

type Obj = Record<string, unknown>;

export interface SandboxTemplate {
  id: string;
  atespace: string;
  name: string;
  description?: string;
  image?: string;
  resolved_image?: string;
  cpu?: string;
  memory?: string;
  gateway_name?: string;
  env_profile_ids?: string[];
  startup_script?: string;
  default_timeout_sec: number;
  max_timeout_sec: number;
  warm_pool_size?: number;
  is_shared?: boolean;
  owner_id?: string;
  created_at: string;
  updated_at: string;
}

export interface UpsertSandboxTemplateRequest {
  name: string;
  description?: string;
  image?: string;
  cpu?: string;
  memory?: string;
  gateway_name?: string;
  env_profile_ids?: string[];
  startup_script?: string;
  default_timeout_sec?: number;
  max_timeout_sec?: number;
  warm_pool_size?: number;
  is_shared?: boolean;
}

export interface SandboxExecInput {
  path: string;
  file_ref?: string;
  content?: string;
  content_base64?: string;
}

export interface SandboxExecRequest {
  template?: string;
  command: string[];
  workdir?: string;
  timeout_seconds?: number;
  wait_seconds?: number;
  idempotency_key?: string;
  env?: Record<string, string>;
  inputs?: SandboxExecInput[];
  outputs?: string[];
  storage_key?: string;
  storage_mode?: 'read_write' | 'read_only' | string;
  mount_paths?: string[];
  commit_policy?: 'on_success' | 'always' | string;
}

export interface SandboxExecution {
  exec_id: string;
  atespace: string;
  caller_id?: string;
  end_user_id?: string;
  idempotency_key?: string;
  template?: string;
  command: string[];
  workdir?: string;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'timed_out' | 'unknown' | string;
  exit_code?: number | null;
  output?: string;
  error?: string;
  storage_key?: string;
  storage_mode?: string;
  commit_policy?: string;
  commit_status?: string;
  commit_error?: string;
  base_version?: number;
  committed_version?: number;
  artifacts?: ArtifactInfo[];
  duration_ms?: number;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
}

export interface StorageSpace {
  storage_id: string;
  atespace: string;
  caller_id: string;
  end_user_id?: string;
  storage_key: string;
  head_version: number;
  lease_gen: number;
  writer_owner?: string;
  writer_expires_at?: string;
  total_bytes: number;
  file_count: number;
  max_bytes?: number;
  max_files?: number;
  warm_sandbox_task?: string;
  warm_version?: number;
  warm_template_hash?: string;
  warm_last_used_at?: string;
  recovery_state?: string;
  recovery_sandbox_task?: string;
  recovery_error?: string;
  created_at: string;
  updated_at: string;
}

export interface SandboxInstance {
  task_name: string;
  atespace: string;
  kind: string;
  state: string;
  online: boolean;
  active_run: boolean;
  template?: string;
  image?: string;
  cpu?: string;
  memory?: string;
  gateway_name?: string;
  storage_key?: string;
  storage_id?: string;
  head_version?: number;
  warm_version?: number;
  agent_name?: string;
  session_id?: string;
  exec_id?: string;
  exec_status?: string;
  recovery_state?: string;
  recovery_error?: string;
  idle_seconds?: number;
  created_at?: string;
  last_used_at?: string;
}

export interface SandboxInstanceDetail {
  instance: SandboxInstance;
  storage_space?: StorageSpace;
  executions: SandboxExecution[];
}

export interface SandboxDebugExecRequest {
  task_name: string;
  command: string[];
  workdir?: string;
  timeout_seconds?: number;
}

export interface SandboxDebugExecResult {
  task_name: string;
  exit_code: number;
  output: string;
  duration_ms: number;
}

export interface SandboxPolicyDefaults {
  ephemeral_idle_seconds: number;
  persistent_idle_seconds: number;
  storage_warm_idle_seconds: number;
  default_warm_pool_size: number;
}

export interface SandboxPolicy {
  atespace: string;
  ephemeral_idle_seconds: number;
  persistent_idle_seconds: number;
  storage_warm_idle_seconds: number;
  default_warm_pool_size: number;
  custom_configured: boolean;
  defaults: SandboxPolicyDefaults;
  updated_at?: string;
}

export interface UpdateSandboxPolicyRequest {
  ephemeral_idle_seconds?: number;
  persistent_idle_seconds?: number;
  storage_warm_idle_seconds?: number;
  default_warm_pool_size?: number;
  reset?: boolean;
}

export interface StorageEntry {
  path: string;
  size: number;
  mode: number;
  sha256: string;
  content_type?: string;
  updated_at: string;
}

export interface StorageListResult {
  storage_key: string;
  version: number;
  total_bytes: number;
  file_count: number;
  entries: StorageEntry[];
}

export interface StorageReadResult {
  storage_key: string;
  version: number;
  path: string;
  size: number;
  sha256: string;
  content_type?: string;
  encoding: string;
  content: string;
}

export interface StorageWriteResult {
  storage_key: string;
  version: number;
  path: string;
  size: number;
  sha256: string;
}

export interface StorageDeleteResult {
  storage_key: string;
  version: number;
  deleted: boolean;
}

export interface StorageUploadInputResult {
  file_ref: string;
  filename: string;
  size: number;
  sha256: string;
  content_type: string;
}

/** Focused client for standalone sandbox execution, templates, live instances, and versioned file storage. */
export class SandboxClient {
  constructor(private readonly client: ApexClient) {}

  static create(options: ApexClientOptions, factory: (opts: ApexClientOptions) => ApexClient): SandboxClient {
    return new SandboxClient(factory(options));
  }

  async listTemplates(opts?: CallOptions): Promise<SandboxTemplate[]> {
    const res = await this.client.callRpc<{ items?: SandboxTemplate[] }>('sandboxTemplate.list', {}, opts);
    return res.items ?? [];
  }
  getTemplate(name: string, opts?: CallOptions): Promise<SandboxTemplate> {
    return this.client.callRpc('sandboxTemplate.get', { name }, opts);
  }
  upsertTemplate(req: UpsertSandboxTemplateRequest, opts?: CallOptions): Promise<SandboxTemplate> {
    return this.client.callRpc('sandboxTemplate.upsert', req as unknown as Obj, opts);
  }
  async deleteTemplate(name: string, opts?: CallOptions): Promise<void> {
    await this.client.callRpc('sandboxTemplate.delete', { name }, opts);
  }

  exec(req: SandboxExecRequest, opts?: CallOptions): Promise<SandboxExecution> {
    return this.client.callRpc('sandbox.exec', req as unknown as Obj, opts);
  }
  status(execId: string, opts?: CallOptions): Promise<SandboxExecution> {
    return this.client.callRpc('sandbox.status', { exec_id: execId }, opts);
  }
  async listExecutions(limit = 30, opts?: CallOptions): Promise<SandboxExecution[]> {
    const res = await this.client.callRpc<{ executions?: SandboxExecution[] }>('sandbox.list', { limit }, opts);
    return res.executions ?? [];
  }
  cancel(execId: string, opts?: CallOptions): Promise<SandboxExecution> {
    return this.client.callRpc('sandbox.cancel', { exec_id: execId }, opts);
  }
  stream(execId: string, opts?: CallOptions): AsyncGenerator<StreamEvent> {
    return this.client.streamRpc('sandbox.stream', { exec_id: execId }, opts);
  }

  async listInstances(opts?: CallOptions): Promise<SandboxInstance[]> {
    const res = await this.client.callRpc<{ instances?: SandboxInstance[] }>('sandbox.instances', {}, opts);
    return res.instances ?? [];
  }
  getInstance(taskName: string, opts?: CallOptions): Promise<SandboxInstanceDetail> {
    return this.client.callRpc('sandbox.instance', { task_name: taskName }, opts);
  }
  async destroyInstance(taskName: string, opts?: CallOptions): Promise<void> {
    await this.client.callRpc('sandbox.destroy', { task_name: taskName }, opts);
  }
  debugExec(req: SandboxDebugExecRequest, opts?: CallOptions): Promise<SandboxDebugExecResult> {
    return this.client.callRpc('sandbox.debugExec', req as unknown as Obj, opts);
  }
  getPolicy(opts?: CallOptions): Promise<SandboxPolicy> {
    return this.client.callRpc('sandbox.getPolicy', {}, opts);
  }
  updatePolicy(req: UpdateSandboxPolicyRequest, opts?: CallOptions): Promise<SandboxPolicy> {
    return this.client.callRpc('sandbox.updatePolicy', req as unknown as Obj, opts);
  }

  async listSpaces(limit = 50, opts?: CallOptions): Promise<StorageSpace[]> {
    const res = await this.client.callRpc<{ spaces?: StorageSpace[] }>('files.spaces', { limit }, opts);
    return res.spaces ?? [];
  }
  uploadInput(file: Blob | Uint8Array, filename: string, opts?: CallOptions): Promise<StorageUploadInputResult> {
    return this.client.uploadSandboxInput(file, filename, opts);
  }
  listFiles(req: { storage_id?: string; storage_key?: string; prefix?: string; version?: number; limit?: number }, opts?: CallOptions): Promise<StorageListResult> {
    return this.client.callRpc('files.list', req as unknown as Obj, opts);
  }
  readFile(req: { storage_id?: string; storage_key?: string; path: string; version?: number; encoding?: 'utf8' | 'base64' | string }, opts?: CallOptions): Promise<StorageReadResult> {
    return this.client.callRpc('files.read', req as unknown as Obj, opts);
  }
  writeFile(req: { storage_id?: string; storage_key?: string; path: string; content?: string; content_base64?: string; content_type?: string; mode?: number; expected_version?: number }, opts?: CallOptions): Promise<StorageWriteResult> {
    return this.client.callRpc('files.write', req as unknown as Obj, opts);
  }
  deleteFile(req: { storage_id?: string; storage_key?: string; path: string; expected_version?: number }, opts?: CallOptions): Promise<StorageDeleteResult> {
    return this.client.callRpc('files.delete', req as unknown as Obj, opts);
  }
  publishFile(req: { storage_id?: string; storage_key?: string; path: string; version?: number; filename?: string }, opts?: CallOptions): Promise<ArtifactInfo> {
    return this.client.callRpc('files.publish', req as unknown as Obj, opts);
  }
  downloadArtifact(key: string, opts?: CallOptions): Promise<Response> {
    return this.client.downloadArtifact(key, opts);
  }
}
