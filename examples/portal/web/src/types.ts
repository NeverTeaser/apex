export interface PortalMeta { brand_name: string; subtitle: string; guest_mode: boolean; can_manage?: boolean; default_tenant: string; runtime_ready: boolean; }
export interface PortalUser { id: string; username: string; display_name?: string; role: string; }
export interface SaveAssistantPayload {
  id?: string; name: string; description?: string; icon?: string; welcome_message?: string; suggested_prompts?: string[];
  system_prompt?: string; model_config_id?: string; enable_tools?: boolean; skill_ids?: string[]; mcp_ids?: string[]; visibility?: string;
}
export interface Assistant extends SaveAssistantPayload {
  id: string; online: boolean; can_edit?: boolean; model_name?: string; tool_preset?: string; skill_count?: number; mcp_count?: number; owner_username?: string;
}
export interface FriendlyCapability { id: string; kind: 'model' | 'skill' | 'mcp'; name: string; description?: string; is_default?: boolean; }
export interface ConsumerTeam { id: string; name: string; description?: string; mode: string; leader_agent_id?: string; member_agent_ids?: string[]; }
export interface ChatStep { kind: 'thinking' | 'tool_call' | 'tool_result' | 'artifact'; label: string; content?: string; artifactKey?: string; filename?: string; }
export interface ChatMessage {
  id: string; role: 'user' | 'assistant'; content: string; steps?: ChatStep[]; streaming?: boolean; error?: string;
  timestamp?: string; run_id?: string; model?: string; duration_ms?: number; input_tokens?: number; output_tokens?: number; estimated_cost?: number; cost_currency?: string;
}
export interface SessionSummary { session_id: string; title?: string; last_message?: string; message_count?: number; updated_at?: string; last_updated_at?: string; }
export interface PortalMetricsSnapshot { total_requests: number; error_requests: number; active_streams: number; avg_latency_ms: number; uptime_seconds: number; }
export interface PortalArtifact { key: string; filename: string; size?: number; content_type?: string; download_path: string; }
export interface PortalRunRecord {
  id: string; trace_id?: string; parent_run_id?: string; assistant_id?: string; assistant_name: string; session_id: string;
  source?: string; caller_name?: string; model?: string; prompt?: string; content?: string; status: string; error_message?: string;
  created_at: string; finished_at?: string; duration_ms?: number; first_token_ms?: number; input_tokens?: number; output_tokens?: number;
  estimated_cost?: number; cost_currency?: string; tool_call_count?: number; artifacts?: PortalArtifact[];
}
export interface PortalRunListResult { runs: PortalRunRecord[]; total: number; limit: number; offset: number; }
interface RunAgg { total_runs: number; completed_runs: number; failed_runs: number; avg_duration_ms: number; estimated_cost: number; }
export interface PortalRunTimeBucket extends RunAgg { bucket: string; total_tokens: number; }
export interface PortalSourceStats extends RunAgg { source: string; }
export interface PortalAssistantStats extends RunAgg { assistant_id: string; assistant_name: string; input_tokens: number; output_tokens: number; cost_currency: string; }
export interface PortalRunStats extends RunAgg {
  assistant_id?: string; range: string; canceled_runs?: number; running_runs?: number; success_rate: number;
  p50_duration_ms: number; p95_duration_ms: number; max_duration_ms?: number; avg_first_token_ms: number;
  input_tokens: number; output_tokens: number; total_tokens: number; cost_currency: string; cost_by_currency?: Record<string, number>;
  time_series: PortalRunTimeBucket[]; by_source: PortalSourceStats[]; by_assistant: PortalAssistantStats[];
}
export interface PortalTraceSpan { id: string; kind: string; name: string; status?: string; offset_ms: number; duration_ms: number; input?: string; output?: string; exit_code?: number; }
export interface PortalTraceRunNode { run: PortalRunRecord; spans: PortalTraceSpan[]; children?: PortalTraceRunNode[]; }
export interface PortalRunTraceDetail {
  trace_id: string; focus_run_id: string; root: PortalTraceRunNode; total_runs: number;
  total_tokens: number; estimated_cost: number; cost_currency: string; total_duration_ms: number;
}
export interface PortalSessionSummary {
  assistant_id: string; assistant_name: string; session_id: string; message_count: number; run_count: number;
  sources?: string[]; last_prompt?: string; last_message?: string; total_tokens: number; estimated_cost: number; cost_currency?: string; last_updated_at: string;
}
