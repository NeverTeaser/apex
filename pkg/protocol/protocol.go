package protocol

import "time"

const (
	DownlinkUserMsg, DownlinkCancel, DownlinkPing, DownlinkApprovalResp, DownlinkExecTool = "user_msg", "cancel", "ping", "approval_resp", "exec_tool"
	EventReady, EventStatus, EventDelta, EventThinking, EventMessageCommit                = "ready", "status", "delta", "thinking", "message_commit"
	EventToolCall, EventToolResult, EventToolOutput, EventArtifact, EventApprovalRequest  = "tool_call", "tool_result", "tool_output", "artifact", "approval_req"
	EventDone, EventError, EventToolExecDone                                              = "done", "error", "tool_exec_done"
)

type (
	DownlinkMessage struct {
		Type                       string                   `json:"type"`
		ReqID                      string                   `json:"req_id,omitempty"`
		TraceID                    string                   `json:"trace_id,omitempty"`
		ProfileID                  string                   `json:"profile_id,omitempty"`
		ConfigVersion              int64                    `json:"config_version,omitempty"`
		TeamID                     string                   `json:"team_id,omitempty"`
		SwarmID                    string                   `json:"swarm_id,omitempty"`
		SwarmMember                string                   `json:"swarm_member,omitempty"`
		CallDepth                  int                      `json:"call_depth,omitempty"`
		SessionID                  string                   `json:"session_id,omitempty"`
		Content                    string                   `json:"content,omitempty"`
		Model                      string                   `json:"model,omitempty"`
		ReasoningEffort            string                   `json:"reasoning_effort,omitempty"`
		Attachments                []Attachment             `json:"attachments,omitempty"`
		ResponseFormat             *ResponseFormat          `json:"response_format,omitempty"`
		InputArtifacts             []string                 `json:"input_artifacts,omitempty"`
		Memories                   []BridgeRuntimeMemory    `json:"memories,omitempty"`
		SessionEnv                 map[string]string        `json:"session_env,omitempty"`
		SessionSkills              []BridgeRuntimeSkill     `json:"session_skills,omitempty"`
		SessionMCPServers          []BridgeRuntimeMCPServer `json:"session_mcp_servers,omitempty"`
		SessionSystemPrompt        string                   `json:"session_system_prompt,omitempty"`
		SessionSystemPromptMode    string                   `json:"session_system_prompt_mode,omitempty"`
		SessionCollabEnabled       *bool                    `json:"session_collab_enabled,omitempty"`
		SessionCollabAllowedAgents []string                 `json:"session_collab_allowed_agents,omitempty"`
		MaxSteps                   int                      `json:"max_steps,omitempty"`
		ApprovalID                 string                   `json:"approval_id,omitempty"`
		Approved                   *bool                    `json:"approved,omitempty"`
		Reason                     string                   `json:"reason,omitempty"`
		ExecID                     string                   `json:"exec_id,omitempty"`
		LogicalTask                string                   `json:"logical_task,omitempty"`
		ToolName                   string                   `json:"tool_name,omitempty"`
		ToolArgs                   string                   `json:"tool_args,omitempty"`
		TimeoutSeconds             int                      `json:"timeout_seconds,omitempty"`
		LeaseGen                   int64                    `json:"lease_gen,omitempty"`
	}
	BridgeRuntimeMemory struct {
		ReadKey     string `json:"read_key,omitempty"`
		ID          string `json:"id,omitempty"`
		Slug        string `json:"slug"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Summary     string `json:"summary,omitempty"`
		Content     string `json:"content"`
		InjectMode  string `json:"inject_mode,omitempty"`
	}
	BridgeRuntimeSkill struct {
		Name      string `json:"name"`
		Content   string `json:"content"`
		BundleURL string `json:"bundle_url,omitempty"`
	}
	BridgeRuntimeMCPServer struct {
		Slug         string            `json:"slug"`
		Transport    string            `json:"transport"`
		Endpoint     string            `json:"endpoint,omitempty"`
		Command      string            `json:"command,omitempty"`
		Args         []string          `json:"args,omitempty"`
		Env          map[string]string `json:"env,omitempty"`
		Headers      map[string]string `json:"headers,omitempty"`
		AllowedTools []string          `json:"allowed_tools,omitempty"`
	}
	BridgeRuntimeCallableAgent struct {
		AgentID     string `json:"agent_id,omitempty"`
		AgentName   string `json:"agent_name,omitempty"`
		TaskName    string `json:"task_name,omitempty"`
		Description string `json:"description,omitempty"`
	}
	BridgeRuntimeProfile struct {
		ProfileID       string                       `json:"profile_id"`
		AgentName       string                       `json:"agent_name,omitempty"`
		TeamID          string                       `json:"team_id,omitempty"`
		ConfigVersion   int64                        `json:"config_version"`
		PromptMode      string                       `json:"prompt_mode,omitempty"`
		SystemPrompt    string                       `json:"system_prompt,omitempty"`
		ToolMode        string                       `json:"tool_mode,omitempty"`
		EnabledTools    []string                     `json:"enabled_tools,omitempty"`
		ApprovalTools   []string                     `json:"approval_tools,omitempty"`
		ToolPermissions map[string]string            `json:"tool_permissions,omitempty"`
		Skills          []BridgeRuntimeSkill         `json:"skills,omitempty"`
		MCPServers      []BridgeRuntimeMCPServer     `json:"mcp_servers,omitempty"`
		CallableAgents  []BridgeRuntimeCallableAgent `json:"callable_agents,omitempty"`
		Model           string                       `json:"model,omitempty"`
		WebSearch       *bool                        `json:"web_search,omitempty"`
	}
	Attachment struct {
		ArtifactKey string `json:"artifact_key,omitempty"`
		URL         string `json:"url,omitempty"`
		DataBase64  string `json:"data_base64,omitempty"`
		MimeType    string `json:"mime_type,omitempty"`
		Filename    string `json:"filename,omitempty"`
	}
	ResponseFormatJSONSchema struct {
		Name        string         `json:"name"`
		Description string         `json:"description,omitempty"`
		Schema      map[string]any `json:"schema"`
		Strict      *bool          `json:"strict,omitempty"`
	}
	ResponseFormat struct {
		Type       string                    `json:"type"`
		JSONSchema *ResponseFormatJSONSchema `json:"json_schema,omitempty"`
	}
	ArtifactInfo struct {
		Key          string    `json:"key"`
		Task         string    `json:"task"`
		Atespace     string    `json:"atespace"`
		Filename     string    `json:"filename"`
		Size         int64     `json:"size"`
		ContentType  string    `json:"content_type,omitempty"`
		SHA256       string    `json:"sha256,omitempty"`
		DownloadPath string    `json:"download_path"`
		LastModified time.Time `json:"last_modified"`
	}
	BridgeEvent struct {
		Task        string         `json:"task"`
		Atespace    string         `json:"atespace,omitempty"`
		ReqID       string         `json:"req_id,omitempty"`
		ExecID      string         `json:"exec_id,omitempty"`
		Type        string         `json:"type"`
		Seq         int            `json:"seq,omitempty"`
		Step        int            `json:"step,omitempty"`
		Phase       string         `json:"phase,omitempty"`
		Summary     string         `json:"summary,omitempty"`
		DurationMs  int64          `json:"duration_ms,omitempty"`
		MessageID   string         `json:"message_id,omitempty"`
		MessageKind string         `json:"message_kind,omitempty"`
		Content     string         `json:"content,omitempty"`
		Tool        string         `json:"tool,omitempty"`
		ToolCallID  string         `json:"tool_call_id,omitempty"`
		ToolInput   string         `json:"tool_input,omitempty"`
		ApprovalID  string         `json:"approval_id,omitempty"`
		ExitCode    *int           `json:"exit_code,omitempty"`
		ActiveJobs  *int           `json:"active_jobs,omitempty"`
		SessionID   string         `json:"session_id,omitempty"`
		Runner      string         `json:"runner,omitempty"`
		Artifact    *ArtifactInfo  `json:"artifact,omitempty"`
		Artifacts   []ArtifactInfo `json:"artifacts,omitempty"`
		Error       string         `json:"error,omitempty"`
		Meta        map[string]any `json:"meta,omitempty"`
		Timestamp   time.Time      `json:"timestamp"`
	}
)
