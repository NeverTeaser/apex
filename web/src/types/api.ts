interface OwnedMeta { owner_id?: string; owner_username?: string; created_at?: string; updated_at?: string }
interface EgressProtoRule { hostnames?: string[]; ports?: { numbers?: number[] }; effects?: { replaceHeaders?: Array<{ header?: string; prefix?: string; credentialUri?: string }> } }
interface StatsCore { total_runs: number; completed_runs: number; failed_runs: number; avg_duration_ms: number; estimated_cost: number }

export interface TemplateFile { path: string; content: string }
export interface TemplateSkill { name: string; content: string }
export interface MCPBinding { mcp_id: string; allowed_tools?: string[] }
export interface TaskEnvVar { name: string; value: string }

export interface AgentTemplate extends OwnedMeta {
  id: string; name: string; badge?: string; description?: string; protocol?: string; session?: string;
  base_runner?: string; image?: string; default_image: string; default_workspace: string; default_model?: string;
  command?: string; system_prompt?: string; mcp_json?: string; mcp_bindings?: MCPBinding[];
  skill_ids?: string[]; skills?: TemplateSkill[]; files?: TemplateFile[]; files_count?: number; skills_count?: number; builtin: boolean; developer_only?: boolean;
}
export interface ModelConfig extends OwnedMeta {
  id: string; name: string; api_protocol: 'openai-completions' | 'anthropic-messages' | 'openai-responses' | string;
  base_url: string; model_id: string; gateway_name: string; secret_name?: string; header_name: string; header_prefix: string;
  context_window: number; max_tokens: number; reasoning: boolean; reasoning_effort?: '' | 'none' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | string; web_search?: boolean;
  input_price_per_1m?: number; output_price_per_1m?: number; price_currency?: 'CNY' | 'USD' | string; is_default: boolean; is_shared?: boolean; tenant_id?: string;
}
export interface ModelTestResult {
  ok: boolean; model_id: string; api_protocol: string; base_url: string;
  latency_ms: number; first_token_ms?: number; input_tokens?: number; output_tokens?: number;
  reply?: string; error?: string;
}
export interface SystemInfo {
  brand_name?: string; ax_server: string; platform_bridge_url: string; bridge_binary_ready: boolean;
  default_atespace: string; default_gateway_name?: string; egress_alias_domain?: string; extra_default_egress_hosts?: string[];
  default_image: string; default_task_cpu?: string; default_task_memory?: string; default_secret: string;
  default_ai_base_url: string; default_model: string; auto_suspend_seconds: number;
  postgres?: { enabled: boolean; ready: boolean; migration_version: number };
  minio: { enabled: boolean; ready: boolean; endpoint: string; bucket: string };
  templates: AgentTemplate[]; models?: ModelConfig[];
}
export interface ClusterNodeInfo {
  name: string; ready: boolean; cpu_capacity_millicores: number; cpu_allocatable_millicores: number;
  memory_capacity_bytes: number; memory_allocatable_bytes: number; kubelet_version?: string; os_image?: string;
}
export interface WorkerPoolPodInfo {
  name: string; namespace: string; pool: string; node_name?: string; pod_ip?: string; phase: string; ready: boolean;
  cpu_limit_millicores: number; memory_limit_bytes: number; cpu_request_millicores: number; memory_request_bytes: number;
  restarts: number; started_at?: string;
}
export interface RunningSandboxResource {
  atespace: string; task_name: string; runner: string; state: string; bridge_online: boolean; active_run: boolean;
  cpu_millicores: number; memory_bytes: number; owner_username?: string; team_id?: string; workspace_name?: string;
  last_active_at?: string; idle_seconds: number;
}
export interface SystemResourceStatus {
  collected_at: string;
  k8s_available: boolean;
  k8s_error?: string;
  pool: {
    worker_count: number; ready_worker_count: number;
    capacity_cpu_millicores: number; capacity_memory_bytes: number;
    allocated_cpu_millicores: number; allocated_memory_bytes: number;
    available_cpu_millicores: number; available_memory_bytes: number;
    cpu_utilization_pct: number; memory_utilization_pct: number;
    max_single_worker_cpu_millicores: number;
    estimated_standard_slots: number; estimated_pro_slots: number;
    running_tasks: number; suspended_tasks: number; total_tasks: number;
    online_bridges: number; active_runs: number;
  };
  nodes: ClusterNodeInfo[];
  workers: WorkerPoolPodInfo[];
  running_sandboxes: RunningSandboxResource[];
  infra: {
    postgres_ready: boolean; postgres_version: number; minio_ready: boolean; minio_bucket?: string;
    artifact_count: number; artifact_total_bytes: number; ha_bus_mode: string; ha_bus_ready: boolean;
  };
  runtime: {
    go_version: string; num_cpu: number; goroutines: number; heap_alloc_bytes: number; sys_bytes: number; uptime_seconds: number;
  };
  alerts: Array<{ level: 'warn' | 'critical' | string; code: string; message: string }>;
}
export interface SuspendIdleResult {
  suspended: string[]; skipped_active: string[]; failed: string[];
  freed_cpu_millicores: number; freed_memory_bytes: number;
}
export interface AXTask {
  metadata: { id?: string; name: string; atespace?: string; createTime?: string; labels?: Record<string, string> };
  spec?: { workspace?: { name: string; path?: string }; gateway?: { name: string }; env?: TaskEnvVar[]; goal?: { text?: string } };
  status?: { state?: string; actor?: string; sandbox_state?: string }; bridge?: { online: boolean; runner?: string; last_active?: string };
  execution_mode?: string; sandbox_state?: string;
  artifact_count?: number; owner_id?: string; owner_username?: string;
}
export interface AXGateway {
  metadata: { name: string; atespace?: string; createTime?: string }; ip_aliases?: Record<string, string>;
  spec?: { egress?: Array<{ https?: EgressProtoRule; http?: EgressProtoRule }> };
}
export interface WorkspaceGitRepo { name?: string; repo: string; dir?: string; ref?: string; depth?: number; username?: string; token?: string }
export interface WorkspaceUploadBundle { bundle_id: string; target_dir?: string; file_count?: number; total_bytes?: number; sample_files?: string[] }
export interface WorkspaceMount { name: string; provider?: 'minio' | 's3' | 'oss' | string; bucket?: string; prefix?: string; mount_path?: string; mode?: 'ro' | 'rw' | string; env_profile_id?: string }
export interface AXWorkspace {
  metadata: { name: string; atespace?: string; createTime?: string }; base_runner?: string; agents_md?: string;
  user_git_repos?: WorkspaceGitRepo[]; user_setup_commands?: string[]; startup_script?: string; env_profile_ids?: string[]; mounts?: WorkspaceMount[]; user_files?: TemplateFile[];
  upload_bundles?: WorkspaceUploadBundle[]; owner_id?: string; owner_username?: string;
  spec?: { profile?: { image?: string; resources?: { limits?: { cpu?: string; memory?: string } } }; setup?: { gateway?: { name?: string }; git?: WorkspaceGitRepo[]; files?: TemplateFile[]; commands?: string[] } };
  status?: { phase?: string };
}
export interface ArtifactInfo {
  key: string; task: string; atespace: string; filename: string; size: number;
  content_type?: string; sha256?: string; download_path: string; last_modified: string;
}
export interface AttachmentInput {
  artifact_key?: string; data_base64?: string; url?: string; mime_type?: string; filename?: string;
}
export interface ResponseFormat {
  type: 'text' | 'json_object' | 'json_schema' | string;
  json_schema?: { name?: string; description?: string; schema?: Record<string, unknown>; strict?: boolean };
}
export interface TurnMessage {
  id: string;
  kind: 'progress' | 'final' | string;
  content: string;
  step?: number;
  timestamp?: string;
}
export interface TranscriptStep { kind: 'thinking' | 'tool_call' | 'tool_result'; step?: number; tool?: string; tool_call_id?: string; summary?: string; input?: string; content?: string; exit_code?: number; duration_ms?: number; child_run_id?: string }
export interface TranscriptMessage {
  role: 'user' | 'assistant'; runner?: string; run_id?: string; trace_id?: string; source?: string; model?: string;
  first_token_ms?: number; duration_ms?: number; input_tokens?: number; output_tokens?: number; estimated_cost?: number; cost_currency?: string;
  content: string; messages?: TurnMessage[]; current_step?: string; step_summary?: string; steps?: TranscriptStep[]; artifacts?: ArtifactInfo[]; timestamp?: string;
}
export interface TaskSessionSummary {
  session_id: string; title?: string; end_user_id?: string; workspace_name?: string; sandbox_isolation?: 'session' | 'persistent' | 'shared' | string;
  snapshot_key?: string; snapshot_size?: number; snapshot_updated_at?: string;
  sandbox_lease_gen?: number; sandbox_startup_done?: boolean; sandbox_recovery_state?: string; sandbox_recovery_error?: string;
  memory_ids?: string[]; env_profile_ids?: string[];
  extra_env?: Record<string, string>; skill_ids?: string[]; mcp_bindings?: MCPBinding[];
  system_prompt?: string; system_prompt_mode?: 'append' | 'override' | string;
  collab_enabled?: boolean | null; collab_allowed_agents?: string[];
  model_config_id?: string; reasoning_effort?: string;
  max_steps?: number; message_count: number; last_message?: string; last_updated_at?: string;
}
export interface BridgeSSEEvent {
  task?: string; req_id?: string; run_id?: string; type?: string; seq?: number; step?: number; phase?: string; summary?: string; duration_ms?: number;
  message_id?: string; message_kind?: string;
  content?: string; tool?: string; tool_call_id?: string; tool_input?: string; exit_code?: number; runner?: string; message?: string; error?: string;
  approval_id?: string; artifact?: ArtifactInfo;
  meta?: {
    seq?: number; step_summary?: string; stream?: string; proposal?: CopilotAgentProposal; team_proposal?: CopilotTeamProposal;
    child_run_id?: string; worker_task?: string; target_agent_name?: string; target_agent_id?: string; template?: string;
  };
}
export interface TeamExpert {
  name: string;
  title?: string;
  description?: string;
  system_prompt?: string;
  runner?: string;
  model_config_id?: string;
  model?: string;
  skill_ids?: string[];
  mcp_bindings?: MCPBinding[];
  auto_join?: boolean;
}
export interface AgentTeam extends OwnedMeta {
  id: string; name: string; description?: string;
  atespace: string; gateway_name: string; workspace_name?: string; workspace_path?: string;
  leader_runner: string; leader_task: string; leader_model?: string; model_config_id?: string; leader_online: boolean;
  allowed_templates?: string[]; roster?: TeamExpert[]; max_subagents: number; max_calls: number; board_count?: number; created_at: string;
}
export interface TeamBoardMessage {
  id: string; team_id: string; session_id?: string; kind: 'goal' | 'delegate' | 'result' | 'note' | 'summary' | 'error' | string;
  from: string; to?: string; template?: string; content: string; artifacts?: ArtifactInfo[]; duration_ms?: number; timestamp: string;
}
export interface TeamSessionSummary {
  session_id: string;
  title?: string;
  status: 'running' | 'completed' | 'error' | 'idle' | string;
  round_count: number;
  message_count: number;
  last_activity_at: string;
  created_at: string;
}
export interface TeamRunResponse {
  team: AgentTeam;
  swarm_id?: string;
  session_id?: string;
  result: { task: string; runner: string; content: string; steps: TranscriptStep[]; artifacts: ArtifactInfo[]; duration_ms: number; error?: string };
  board: TeamBoardMessage[];
  swarm?: SwarmSnapshot;
}
export interface SwarmChannel {
  name: string;
  archived?: boolean;
  created_by?: string;
}
export interface SwarmPlanGoal {
  title?: string;
  line?: string;
}
export interface SwarmPlanThread {
  id?: string;
  title?: string;
  goal?: string;
  tasks?: string[];
}
export interface SwarmPlan {
  goal?: SwarmPlanGoal;
  tasks?: Record<string, string>;
  threads?: SwarmPlanThread[];
}
export interface SwarmDone {
  seq: number;
  at: string;
  summary: string;
}
export interface SwarmBlockedMember {
  member_name: string;
  task_name: string;
  run_id: string;
  approval_id: string;
  tool?: string;
  summary?: string;
}
export interface SwarmInfo {
  id: string;
  atespace: string;
  team_id?: string;
  session_id?: string;
  title: string;
  coordinator_task: string;
  created_at: string;
  updated_at: string;
  done?: SwarmDone | null;
  counts: Record<string, number>;
  stalls: number;
  asks: number[];
  blocked?: SwarmBlockedMember[];
}
export type SwarmMemberState = 'starting' | 'working' | 'waiting' | 'blocked' | 'stopped' | 'killed' | string;
export interface SwarmMemberView {
  name: string;
  role: 'coordinator' | 'worker' | string;
  task_name: string;
  session_id: string;
  runtime?: string;
  model_config_id?: string;
  model?: string;
  parent?: string;
  group?: string;
  state: SwarmMemberState;
  done: boolean;
  posts: number;
  last_post_at?: string;
  activity?: string;
  active_run_id?: string;
  pending_approval_id?: string;
  unread: number;
  brief?: string;
  channels: string[];
  workdir?: string;
  joined_at: string;
}
export interface SwarmPost {
  swarm_id?: string;
  seq: number;
  agent: string;
  text: string;
  channel?: string;
  to: string[];
  all?: boolean;
  kind?: 'goal' | 'brief' | 'done' | 'stall' | 'nudge' | 'system' | 'error' | '' | string;
  refs?: number[];
  artifacts?: ArtifactInfo[];
  run_id?: string;
  duration_ms?: number;
  time: string;
}
export interface SwarmEdge {
  from: string;
  to: string;
  count: number;
  last: number;
}
export interface SwarmSnapshot {
  etag: string;
  unchanged?: boolean;
  swarm?: SwarmInfo | null;
  members?: SwarmMemberView[];
  posts?: SwarmPost[];
  total?: number;
  edges?: SwarmEdge[];
  channels?: SwarmChannel[];
  plan?: SwarmPlan | null;
}
export interface SwarmStartResponse {
  swarm_id: string;
  team_id?: string;
  session_id: string;
  post: SwarmPost;
  snapshot?: SwarmSnapshot;
}
export interface User { id: string; username: string; display_name: string; role: 'admin' | 'member' | string; disabled: boolean; created_at?: string; updated_at?: string }
export type TenantRole = 'admin' | 'developer' | 'caller';
export type CreateUserRequest = {
  username: string; display_name: string; password: string; role: 'member' | 'admin';
  tenant_id?: string; tenant_role?: TenantRole;
}
export interface Tenant {
  id: string; slug: string; name: string; description?: string; is_default: boolean;
  created_by?: string; member_role?: 'admin' | 'developer' | 'caller' | string; member_count?: number; created_at?: string; updated_at?: string;
}
export interface TenantMember {
  tenant_id: string; user_id: string; username: string; display_name: string;
  user_role: 'admin' | 'member' | string; role: 'admin' | 'developer' | 'caller' | string; created_at: string;
}
export interface AuthMeResponse {
  auth_enabled: boolean; brand_name?: string; auth_type?: 'session' | 'api_key';
  tenant_id?: string; scopes?: string[]; allowed_agents?: string[]; tenants?: Tenant[]; user: User;
}
export interface APIKey {
  id: string; user_id: string; username?: string; tenant_id?: string; name: string; key_prefix: string;
  scopes: string[]; allowed_agents?: string[]; expires_at?: string | null; revoked: boolean; last_used_at?: string | null; created_at: string;
}
export interface CreateAPIKeyResponse { key: APIKey; plaintext: string }
export interface Webhook extends OwnedMeta {
  id: string; tenant_id: string; name: string; task_name: string; url: string; has_secret: boolean;
  events: string[]; headers?: Record<string, string>; enabled: boolean; created_at: string; updated_at: string;
}
export interface WebhookDelivery {
  id: string; tenant_id: string; webhook_id?: string; run_id?: string; task_name?: string; event: string; url: string;
  status: 'succeeded' | 'failed' | string; http_status: number; attempts: number; response_body?: string; error_message?: string; duration_ms: number; created_at: string;
}
export interface AgentTrigger extends OwnedMeta {
  id: string; atespace: string; name: string;
  kind: 'cron' | 'webhook' | 'github' | 'gitlab' | 'feishu' | 'dingtalk' | 'slack' | string;
  task_name: string; workspace_name?: string; env_profile_ids?: string[];
  session_policy: 'per_run' | 'fixed' | 'per_thread' | string; fixed_session_id?: string;
  cron_expr?: string; timezone?: string; prompt_template: string; has_secret: boolean; generated_secret?: string; hook_url?: string;
  config?: Record<string, unknown>; enabled: boolean;
  next_run_at?: string; last_run_at?: string; last_run_id?: string; last_status?: string; last_error?: string; consecutive_failures?: number;
}
export interface TriggerDelivery {
  id: string; trigger_id: string; atespace: string; kind: string; event_summary?: string;
  session_id?: string; run_id?: string; status: string; error_message?: string; duration_ms?: number; created_at: string;
}
export interface TriggerFireResult {
  delivery_id: string; trigger_id: string; run_id?: string; session_id?: string; status: string; message?: string;
}
export interface AgentRunRecord {
  id: string; trace_id?: string; parent_run_id?: string; atespace: string; task_name: string;
  team_id?: string;
  source?: 'ui_chat' | 'api_invoke' | 'a2a' | 'team' | 'collab' | string; caller_type?: string; caller_id?: string; caller_name?: string;
  runner?: string; model?: string; model_config_id?: string; prompt: string;
  status: 'running' | 'completed' | 'failed' | 'canceled' | string; current_phase?: string; current_step?: string; step_count?: number; step_summary?: string;
  content?: string; messages?: TurnMessage[]; steps?: TranscriptStep[]; artifacts?: ArtifactInfo[];
  session_id?: string; error_message?: string; callback_url?: string; created_at: string; finished_at?: string;
  duration_ms?: number; first_token_ms?: number; input_tokens?: number; output_tokens?: number;
  cache_read_tokens?: number; cache_write_tokens?: number; estimated_cost?: number; cost_currency?: string; tool_call_count?: number;
}
export interface RunListResult { runs: AgentRunRecord[]; total: number; limit: number; offset: number }
export interface RunTimeBucket extends StatsCore { bucket: string; total_tokens: number }
export interface SourceStatsBreakdown extends StatsCore { source: string }
export interface AgentStatsBreakdown extends StatsCore { task_name: string; input_tokens: number; output_tokens: number; cost_currency: string }
export interface RunStats extends StatsCore {
  atespace: string; task_name?: string; range: string; canceled_runs: number; running_runs: number;
  success_rate: number; p50_duration_ms: number; p95_duration_ms: number; max_duration_ms: number; avg_first_token_ms: number;
  input_tokens: number; output_tokens: number; total_tokens: number; cost_currency: string; cost_by_currency?: Record<string, number>;
  time_series: RunTimeBucket[]; by_source: SourceStatsBreakdown[]; by_agent: AgentStatsBreakdown[];
}
export interface TraceSpan {
  id: string; kind: 'queue' | 'sandbox_boot' | 'llm_step' | 'thinking' | 'tool_call' | 'response' | 'compaction' | 'status' | 'error' | 'artifact' | 'webhook' | string;
  step?: number; name: string; status: 'ok' | 'error' | 'running' | string; start_at: string; end_at: string;
  offset_ms: number; duration_ms: number; input?: string; output?: string; exit_code?: number; meta?: Record<string, unknown>;
}
export interface TraceRunNode { run: AgentRunRecord; spans: TraceSpan[]; deliveries?: WebhookDelivery[]; children?: TraceRunNode[] }
export interface RunTraceDetail {
  trace_id: string; focus_run_id: string; root: TraceRunNode; total_runs: number;
  total_tokens: number; estimated_cost: number; cost_currency: string; total_duration_ms: number;
}
export interface SessionTrajectory {
  atespace: string; task_name: string; session_id: string;
  runs: TraceRunNode[];
  total_runs: number; sub_call_count: number; tool_call_count: number;
  total_duration_ms: number; total_tokens: number; estimated_cost: number; cost_currency: string;
  compaction_summary?: string; compacted_before?: string; compaction_count?: number;
}
export interface StartTiming { source: string; started_at: string; duration_ms: number; pending: boolean; failure?: string }
export interface GlobalSessionSummary {
  last_duration_ms: number; total_duration_ms: number; avg_duration_ms: number; avg_first_token_ms: number; running: boolean;
  latest_start?: StartTiming; latest_wake?: StartTiming; atespace: string; task_name: string;
  session_id: string; title?: string; workspace_name?: string; sandbox_isolation?: 'session' | 'persistent' | 'shared' | string; memory_ids?: string[];
  env_profile_ids?: string[]; extra_env?: Record<string, string>; skill_ids?: string[]; mcp_bindings?: MCPBinding[];
  system_prompt?: string; system_prompt_mode?: 'append' | 'override' | string;
  collab_enabled?: boolean | null; collab_allowed_agents?: string[];
  model_config_id?: string; last_model?: string; reasoning_effort?: string; max_steps?: number;
  message_count: number; run_count: number; sources?: string[];
  last_prompt?: string; last_message?: string; total_tokens: number; estimated_cost: number; cost_currency?: string; last_updated_at: string;
}
export interface SkillItem extends OwnedMeta {
  id: string; tenant_id: string; slug: string; name: string; description?: string; category?: string; content: string;
  source_type: 'local' | 'skillhub' | 'git' | string; external_id?: string; source_url?: string; bundle_url?: string;
  version?: string; synced_at?: string; is_shared: boolean; created_at: string; updated_at: string;
}
export interface SkillZipUploadResult { skills: SkillItem[]; file_counts: Record<string, number> }
export interface MCPToolDescriptor { name: string; description?: string; input_schema?: Record<string, unknown> }
export interface MCPServerItem extends OwnedMeta {
  id: string; tenant_id: string; slug: string; name: string; description?: string; transport: 'http' | 'sse' | 'stdio' | string;
  endpoint?: string; command?: string; args?: string[]; env?: Record<string, string>; headers?: Record<string, string>;
  secret_name?: string; has_secret: boolean; auth_header_name?: string; auth_header_prefix?: string; gateway_name?: string;
  cached_tools?: MCPToolDescriptor[]; default_allowed_tools?: string[]; source_type: 'local' | 'skillhub' | string;
  external_id?: string; source_url?: string; version?: string; synced_at?: string; is_shared: boolean; enabled: boolean; created_at: string; updated_at: string;
}
export interface LifecycleEvent {
  id: number; task_name: string; kind: 'agent_start' | 'session_create'; source: string; session_id?: string; caller_name?: string;
  runner?: string; started_at: string; status: 'success' | 'pending' | 'failed'; failure?: string; duration_ms: number; retired?: boolean;
}
export interface LifecycleReport { starts: number; ready: number; failed: number; avg_ready_ms: number; sessions: number; historical: number; total: number; events: LifecycleEvent[] }
export interface EnvVarEntry { key: string; value?: string; secret?: boolean; has_value?: boolean }
export interface EnvProfile extends OwnedMeta {
  id: string; tenant_id?: string; name: string; description?: string; entries: EnvVarEntry[];
  auto_inject: boolean; target_runners?: string[]; enabled: boolean; is_shared?: boolean; created_at: string; updated_at: string;
}
export interface MemorySourceSession {
  atespace?: string; task_name: string; session_id: string; end_user_id?: string; storage_session_id?: string;
  title?: string;
}
export interface MemoryItem extends OwnedMeta {
  id: string; tenant_id?: string; end_user_id?: string; slug: string; name: string; description?: string; summary?: string;
  content: string; category: 'general' | 'preferences' | 'project' | 'sop' | 'uploaded' | string;
  inject_mode: 'auto' | 'inline' | 'on_demand' | string;
  source_sessions?: MemorySourceSession[]; version: number; is_shared: boolean;
  created_at: string; updated_at: string;
}
export interface MemoryVersion {
  memory_id: string; version: number; name: string; description?: string; summary?: string;
  content: string; change_note?: string; updated_by?: string; created_at: string;
}
export interface MemoryDreamJob extends OwnedMeta {
  id: string; tenant_id: string; end_user_id?: string; status: 'pending' | 'running' | 'completed' | 'failed' | string;
  sessions: MemorySourceSession[]; target_memory_id?: string; target_memory_version?: number; model_config_id?: string;
  template?: string; instruction?: string; auto_save: boolean; memory_name?: string;
  result_name?: string; result_description?: string; result_summary?: string;
  result_content?: string; previous_content?: string; saved_memory_id?: string;
  error_message?: string; input_tokens?: number; output_tokens?: number;
  created_at: string; updated_at: string; finished_at?: string;
}
export interface SessionConfig {
  title?: string; workspace_name?: string; sandbox_isolation?: 'session' | 'persistent' | 'shared' | string;
  memory_ids?: string[]; env_profile_ids?: string[];
  extra_env?: Record<string, string>; skill_ids?: string[]; mcp_bindings?: MCPBinding[];
  system_prompt?: string; system_prompt_mode?: 'append' | 'override' | string;
  collab_enabled?: boolean | null; collab_allowed_agents?: string[];
  model_config_id?: string; reasoning_effort?: string; max_steps?: number;
  snapshot_key?: string; snapshot_size?: number; snapshot_sha256?: string; snapshot_dirty?: boolean; snapshot_updated_at?: string;
  compaction_summary?: string; compacted_before?: string; compaction_count?: number;
}
export interface SessionSnapshotResult {
  saved: boolean; suspended: boolean; snapshot_key?: string; size?: number; sha256?: string;
  file_count?: number; updated_at?: string; message?: string;
}
export interface WorkspaceTreeEntry {
  path: string; name: string; is_dir: boolean; size?: number; mod_time?: string; git_status?: string;
}
export interface SessionWorkspaceTreeResult {
  source: 'sandbox' | 'snapshot' | 'none' | string; root: string; is_git: boolean; truncated?: boolean; entries: WorkspaceTreeEntry[];
}
export interface SessionWorkspaceFileResult {
  source: 'sandbox' | 'snapshot' | string; path: string; size: number; binary: boolean; truncated?: boolean; content: string;
}
export interface SessionWorkspaceDiffResult {
  source: 'sandbox' | 'snapshot' | 'none' | string; is_git: boolean; truncated?: boolean;
  files: Array<{ path: string; status: string }>; diff: string; message?: string;
}
export interface SessionCompactionResult {
  compacted: boolean;
  compacted_messages: number;
  retained_messages: number;
  estimated_tokens_before: number;
  estimated_tokens_after: number;
  summary?: string;
  compacted_before?: string;
  compaction_count: number;
  message?: string;
}
export type ToolPermissionAction = 'allow' | 'ask' | 'deny';

export interface ToolApproval {
  id: string;
  run_id: string;
  atespace: string;
  task_name: string;
  tool_name: string;
  tool_input?: string;
  status: 'pending' | 'approved' | 'rejected' | 'canceled' | string;
  decision_by?: string;
  decision_reason?: string;
  expires_at: string;
  created_at: string;
  decided_at?: string;
}

export type CopilotMode = 'general' | 'trace_analysis' | 'create_agent' | 'create_team';

export interface CopilotMessage {
  role: 'user' | 'assistant';
  content: string;
}

export interface CopilotContext {
  run_id?: string;
  session_id?: string;
  task_name?: string;
}

export interface CopilotAgentProposal {
  proposal_id: string;
  summary?: string;
  request: Record<string, unknown> & {
    name: string;
    atespace?: string;
    goal?: string;
    runner?: string;
    model_config_id?: string;
    model?: string;
    reasoning_effort?: string;
    gateway_name?: string;
    workspace_name?: string;
    skill_ids?: string[];
    mcp_bindings?: MCPBinding[];
    env_profile_ids?: string[];
    system_prompt?: string;
    tool_preset?: string;
    web_search?: boolean;
    enable_collab?: boolean;
    collab_allowed_agents?: string[];
  };
  model_name?: string;
  skill_names?: string[];
  mcp_names?: string[];
  warnings?: string[];
  can_create_now?: boolean;
}

export interface CopilotTeamProposal {
  proposal_id: string;
  summary?: string;
  request: {
    id: string;
    name: string;
    description?: string;
    atespace?: string;
    gateway_name?: string;
    workspace_name?: string;
    workspace_path?: string;
    leader_runner?: string;
    leader_model?: string;
    model_config_id?: string;
    allowed_templates?: string[];
    roster?: TeamExpert[];
    max_subagents?: number;
    max_calls?: number;
  };
  model_name?: string;
  warnings?: string[];
  can_create_now?: boolean;
}

export interface SandboxTemplateItem {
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

export interface SandboxExecutionItem {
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

export interface StorageSpaceItem {
  storage_id: string;
  atespace: string;
  caller_id?: string;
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

export interface StorageEntryItem {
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
  entries: StorageEntryItem[];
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

export interface SandboxInstanceItem {
  task_name: string;
  atespace: string;
  kind: 'standalone_active' | 'standalone_warm' | 'standalone_recovery' | 'standalone' | 'agent_shared' | 'agent_session' | 'warm_pool' | 'agent_sandbox' | string;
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
  instance: SandboxInstanceItem;
  storage_space?: StorageSpaceItem;
  executions: SandboxExecutionItem[];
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
