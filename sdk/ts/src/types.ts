export interface ApexClientOptions {
  baseUrl: string;
  apiKey?: string;
  tenantId?: string;
  endUserId?: string;
  traceId?: string;
  fetch?: typeof globalThis.fetch;
}

export interface CallOptions {
  tenantId?: string;
  endUserId?: string;
  traceId?: string;
  signal?: AbortSignal;
}

export interface MCPBinding { mcp_id: string; allowed_tools?: string[]; }

export interface CreateTaskRequest {
  name: string; atespace?: string; workspace_name?: string; gateway_name?: string;
  runner?: 'builtin-react' | 'omp' | 'pi' | string;
  model_config_id?: string; model?: string; system_prompt?: string;
  cpu_limit?: string; memory_limit?: string;
  tool_preset?: 'full' | 'files' | 'readonly' | 'none' | 'custom';
  enabled_tools?: string[]; approval_tools?: string[]; tool_permissions?: Record<string, 'allow' | 'ask' | 'deny'>; skill_ids?: string[]; mcp_bindings?: MCPBinding[];
  enable_collab?: boolean; collab_allowed_agents?: string[];
  env_profile_ids?: string[]; extra_env?: Record<string, string>;
}

export interface AttachmentInput {
  artifact_key?: string; data_base64?: string; url?: string; mime_type?: string; filename?: string;
}

export interface ResponseFormat {
  type: 'text' | 'json_object' | 'json_schema' | string;
  json_schema?: { name?: string; description?: string; schema?: Record<string, unknown>; strict?: boolean };
}

export interface ChatRequest {
  message?: string; session_id?: string; model?: string; reasoning_effort?: string;
  workspace_name?: string; env_profile_ids?: string[]; auto_resume?: boolean;
  attachments?: AttachmentInput[]; response_format?: ResponseFormat;
}

export interface InvokeRequest extends ChatRequest {
  timeout_seconds?: number; input_artifacts?: string[]; async?: boolean;
  callback_url?: string; callback_secret?: string; callback_headers?: Record<string, string>;
}

export interface ArtifactInfo {
  key: string; filename: string; task?: string; atespace?: string;
  size?: number; content_type?: string; download_path?: string; last_modified?: string;
}

export interface TurnMessage {
  id: string; kind: 'progress' | 'final' | string; content: string; step?: number; timestamp?: string;
}

export interface TranscriptStep {
  kind: string; step?: number; tool?: string; tool_call_id?: string; summary?: string; input?: string; content?: string; exit_code?: number; duration_ms?: number;
}

export interface TranscriptMessage {
  role: string; runner?: string; run_id?: string; trace_id?: string; source?: string; model?: string;
  duration_ms?: number; first_token_ms?: number; input_tokens?: number; output_tokens?: number;
  estimated_cost?: number; cost_currency?: string;
  content?: string; messages?: TurnMessage[]; steps?: TranscriptStep[]; artifacts?: ArtifactInfo[]; timestamp?: string;
}

export interface InvokeResult {
  task: string; atespace: string; req_id: string; run_id?: string; trace_id?: string;
  status?: 'running' | 'completed' | 'failed' | 'canceled' | string;
  runner: string; model?: string; session_id: string; end_user_id?: string;
  current_step?: string; step_summary?: string;
  content: string; messages?: TurnMessage[]; steps: TranscriptStep[]; artifacts: ArtifactInfo[];
  duration_ms: number; first_token_ms?: number; input_tokens?: number; output_tokens?: number;
  estimated_cost?: number; cost_currency?: string; callback_url?: string; error?: string;
}

export interface StreamEvent {
  id?: string; event: string; type?: string; seq?: number; step?: number; phase?: string; summary?: string; duration_ms?: number;
  message_id?: string; message_kind?: string; run_id?: string; req_id?: string; trace_id?: string;
  task?: string; session_id?: string; end_user_id?: string; content?: string; message?: string;
  tool?: string; tool_call_id?: string; tool_input?: string; approval_id?: string; exit_code?: number;
  exec_id?: string; stream?: string; status?: string; commit_status?: string; committed_version?: number;
  artifact?: ArtifactInfo; artifacts?: ArtifactInfo[]; timestamp?: string;
  error?: string; meta?: Record<string, unknown>;
}

export interface TaskSessionSummary {
  session_id: string; title?: string; end_user_id?: string; workspace_name?: string; sandbox_isolation?: string;
  snapshot_key?: string; snapshot_size?: number;
  skill_ids?: string[]; mcp_bindings?: MCPBinding[];
  system_prompt?: string; system_prompt_mode?: 'append' | 'override' | string;
  collab_enabled?: boolean | null; collab_allowed_agents?: string[];
  model_config_id?: string; reasoning_effort?: string; max_steps?: number;
  message_count: number; last_message?: string; last_updated_at?: string;
}

export interface MessagesResponse {
  session_id: string; end_user_id?: string; messages: TranscriptMessage[]; active_run?: Record<string, unknown>;
}

export interface AgentRun {
  id: string; trace_id?: string; parent_run_id?: string; atespace: string; task_name: string; team_id?: string;
  source?: string; caller_type?: string; caller_id?: string; caller_name?: string; end_user_id?: string;
  runner?: string; model?: string; prompt: string; status: string; content?: string; session_id?: string;
  error_message?: string; created_at: string; finished_at?: string;
  duration_ms?: number; first_token_ms?: number; input_tokens?: number; output_tokens?: number;
  estimated_cost?: number; cost_currency?: string; tool_call_count?: number; artifacts?: ArtifactInfo[];
}

export interface ListRunsQuery {
  task?: string; session_id?: string; end_user_id?: string; source?: string; status?: string;
  trace_id?: string; q?: string; limit?: number; offset?: number;
}

export interface RunListResult { runs: AgentRun[]; total: number; limit: number; offset: number; }

export interface EndUserStatsBreakdown {
  end_user_id: string; total_runs: number; completed_runs: number; failed_runs: number;
  avg_duration_ms: number; input_tokens: number; output_tokens: number;
  estimated_cost: number; cost_currency: string;
}

export interface RunStats {
  atespace: string; task_name?: string; end_user_id?: string; range: string;
  total_runs: number; completed_runs: number; failed_runs: number; canceled_runs: number; running_runs: number;
  success_rate: number; avg_duration_ms: number; p50_duration_ms: number; p95_duration_ms: number; avg_first_token_ms: number;
  input_tokens: number; output_tokens: number; total_tokens: number;
  estimated_cost: number; cost_currency: string; by_end_user?: EndUserStatsBreakdown[];
}

export interface LifecycleQuery {
  task?: string; end_user_id?: string;
  range?: '24h' | '7d' | '30d' | 'all' | string;
  kind?: 'agent_start' | 'session_create' | string;
  limit?: number; offset?: number;
}

export interface LifecycleEvent {
  id: number; task_name: string; kind: string; source: string; session_id?: string;
  caller_name?: string; end_user_id?: string; runner?: string;
  started_at: string; status: string; failure?: string; duration_ms: number; retired?: boolean;
}

export interface LifecycleReport {
  starts: number; ready: number; failed: number; avg_ready_ms: number;
  sessions: number; historical: number; total: number; events: LifecycleEvent[];
}

export interface GlobalSessionSummary {
  atespace: string; task_name: string; session_id: string; end_user_id?: string;
  message_count: number; run_count: number; last_duration_ms: number; total_duration_ms: number;
  avg_duration_ms: number; avg_first_token_ms: number; running: boolean;
  last_prompt?: string; last_message?: string; total_tokens: number;
  estimated_cost: number; cost_currency?: string; last_updated_at: string;
}

export interface Webhook {
  id: string; tenant_id?: string; name: string; task_name: string;
  url: string; events: string[]; enabled: boolean; has_secret: boolean;
}

export interface UpsertWebhookRequest {
  id?: string; name: string; task_name?: string; url: string;
  secret?: string; events?: string[]; enabled?: boolean;
}

export interface MemorySourceSession {
  atespace?: string; task_name: string; session_id: string; end_user_id?: string; storage_session_id?: string;
  title?: string;
}

export interface Memory {
  id: string; tenant_id?: string; end_user_id?: string; slug: string; name: string; description?: string;
  summary?: string; content: string; category: string; inject_mode: string;
  source_sessions?: MemorySourceSession[]; version: number; is_shared: boolean;
  created_at: string; updated_at: string;
}

export interface UpsertMemoryRequest {
  id?: string; slug?: string; name: string; description?: string; summary?: string;
  content: string; category?: string; inject_mode?: string;
  source_sessions?: MemorySourceSession[]; change_note?: string; is_shared?: boolean; expected_version?: number;
}

export interface DreamMemoryRequest {
  sessions: MemorySourceSession[]; target_memory_id?: string; model_config_id?: string;
  template?: string; instruction?: string; auto_save?: boolean; memory_name?: string;
}

export interface MemoryDreamJob {
  id: string; tenant_id: string; end_user_id?: string; status: 'pending' | 'running' | 'completed' | 'failed';
  sessions: MemorySourceSession[]; target_memory_id?: string; target_memory_version?: number;
  result_name?: string; result_description?: string; result_summary?: string;
  result_content?: string; previous_content?: string; saved_memory_id?: string;
  error_message?: string; created_at: string; updated_at: string; finished_at?: string;
}

export interface SessionConfig {
  title?: string; workspace_name?: string; sandbox_isolation?: 'session' | 'persistent' | 'shared' | string;
  memory_ids?: string[]; env_profile_ids?: string[];
  extra_env?: Record<string, string>; skill_ids?: string[]; mcp_bindings?: MCPBinding[];
  system_prompt?: string; system_prompt_mode?: 'append' | 'override' | string;
  collab_enabled?: boolean | null; collab_allowed_agents?: string[];
  model_config_id?: string; reasoning_effort?: string; max_steps?: number;
}

export interface ToolApproval {
  id: string; run_id: string; atespace: string; task_name: string;
  tool_name: string; tool_input?: string; status: 'pending' | 'approved' | 'rejected' | 'canceled' | string;
  decision_by?: string; decision_reason?: string; expires_at: string; decided_at?: string; created_at: string;
}

export interface ListApprovalsQuery {
  status?: string; run_id?: string; limit?: number;
}
