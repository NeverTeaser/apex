package domain

// CopilotMessage represents a prior conversation turn sent to the built-in platform copilot.
type CopilotMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CopilotContext optionally pins the copilot to a specific run, session, or agent in the active tenant.
type CopilotContext struct {
	RunID     string `json:"run_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	TaskName  string `json:"task_name,omitempty"`
}

// CopilotChatRequest drives a stateless turn of the built-in control-plane assistant.
type CopilotChatRequest struct {
	Messages      []CopilotMessage `json:"messages" required:"true"`
	ModelConfigID string           `json:"model_config_id,omitempty"`
	Mode          string           `json:"mode,omitempty"`
	Context       *CopilotContext  `json:"context,omitempty"`
}

// CopilotAgentProposal is a validated, confirmation-ready agent creation spec emitted by the copilot.
type CopilotAgentProposal struct {
	ProposalID   string            `json:"proposal_id"`
	Summary      string            `json:"summary,omitempty"`
	Request      CreateTaskRequest `json:"request"`
	ModelName    string            `json:"model_name,omitempty"`
	SkillNames   []string          `json:"skill_names,omitempty"`
	MCPNames     []string          `json:"mcp_names,omitempty"`
	Warnings     []string          `json:"warnings,omitempty"`
	CanCreateNow bool              `json:"can_create_now"`
}

// CopilotTeamProposal is a validated, confirmation-ready multi-agent team spec emitted by the copilot.
type CopilotTeamProposal struct {
	ProposalID   string            `json:"proposal_id"`
	Summary      string            `json:"summary,omitempty"`
	Request      CreateTeamRequest `json:"request"`
	ModelName    string            `json:"model_name,omitempty"`
	Warnings     []string          `json:"warnings,omitempty"`
	CanCreateNow bool              `json:"can_create_now"`
}
