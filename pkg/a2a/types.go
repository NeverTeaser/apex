package a2a

import (
	"encoding/json"
	"strings"
)

const (
	ProtocolVersion, HeaderVersion, HeaderHop, ProtocolJSONRPC   = "1.0", "A2A-Version", "X-Apex-Hop", "JSONRPC"
	RoleUser, RoleAgent                                          = "ROLE_USER", "ROLE_AGENT"
	TaskStateUnspecified, TaskStateSubmitted, TaskStateWorking   = "TASK_STATE_UNSPECIFIED", "TASK_STATE_SUBMITTED", "TASK_STATE_WORKING"
	TaskStateInputRequired, TaskStateCompleted, TaskStateFailed  = "TASK_STATE_INPUT_REQUIRED", "TASK_STATE_COMPLETED", "TASK_STATE_FAILED"
	TaskStateCanceled, TaskStateRejected                         = "TASK_STATE_CANCELED", "TASK_STATE_REJECTED"
	MethodSendMessage, MethodSendStreamingMessage, MethodGetTask = "SendMessage", "SendStreamingMessage", "GetTask"
	MethodSubscribeToTask, MethodCancelTask                      = "SubscribeToTask", "CancelTask"
	CodeParseError, CodeInvalidRequest, CodeMethodNotFound       = -32700, -32600, -32601
	CodeInvalidParams, CodeInternalError, CodeTaskNotFound       = -32602, -32603, -32001
	CodeTaskNotCancelable, CodePushNotificationNotSupported      = -32002, -32003
	CodeUnsupportedOperation, CodeContentTypeNotSupported        = -32004, -32005
)

type (
	AgentCard struct {
		Name                 string                    `json:"name"`
		Description          string                    `json:"description"`
		Version              string                    `json:"version"`
		SupportedInterfaces  []AgentInterface          `json:"supportedInterfaces"`
		Provider             *AgentProvider            `json:"provider,omitempty"`
		Capabilities         AgentCapabilities         `json:"capabilities"`
		SecuritySchemes      map[string]SecurityScheme `json:"securitySchemes,omitempty"`
		SecurityRequirements []SecurityRequirement     `json:"securityRequirements,omitempty"`
		DefaultInputModes    []string                  `json:"defaultInputModes"`
		DefaultOutputModes   []string                  `json:"defaultOutputModes"`
		Skills               []AgentSkill              `json:"skills"`
	}
	AgentInterface struct {
		URL             string `json:"url"`
		ProtocolBinding string `json:"protocolBinding"`
		Tenant          string `json:"tenant,omitempty"`
		ProtocolVersion string `json:"protocolVersion"`
	}
	AgentProvider struct {
		Organization string `json:"organization"`
		URL          string `json:"url,omitempty"`
	}
	AgentCapabilities struct {
		Streaming         bool `json:"streaming,omitempty"`
		PushNotifications bool `json:"pushNotifications,omitempty"`
		ExtendedAgentCard bool `json:"extendedAgentCard,omitempty"`
	}
	SecurityScheme struct {
		HTTPAuthSecurityScheme *HTTPAuthSecurityScheme `json:"httpAuthSecurityScheme,omitempty"`
	}
	HTTPAuthSecurityScheme struct {
		Description  string `json:"description,omitempty"`
		Scheme       string `json:"scheme"`
		BearerFormat string `json:"bearerFormat,omitempty"`
	}
	SecurityRequirement struct {
		Schemes map[string]StringList `json:"schemes"`
	}
	StringList struct {
		List []string `json:"list,omitempty"`
	}
	AgentSkill struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Tags        []string `json:"tags,omitempty"`
		Examples    []string `json:"examples,omitempty"`
		InputModes  []string `json:"inputModes,omitempty"`
		OutputModes []string `json:"outputModes,omitempty"`
	}
	Part struct {
		Text      string         `json:"text,omitempty"`
		Raw       string         `json:"raw,omitempty"`
		URL       string         `json:"url,omitempty"`
		Data      any            `json:"data,omitempty"`
		Filename  string         `json:"filename,omitempty"`
		MediaType string         `json:"mediaType,omitempty"`
		Metadata  map[string]any `json:"metadata,omitempty"`
	}
	Message struct {
		MessageID string         `json:"messageId"`
		ContextID string         `json:"contextId,omitempty"`
		TaskID    string         `json:"taskId,omitempty"`
		Role      string         `json:"role"`
		Parts     []Part         `json:"parts"`
		Metadata  map[string]any `json:"metadata,omitempty"`
	}
	Artifact struct {
		ArtifactID  string         `json:"artifactId"`
		Name        string         `json:"name,omitempty"`
		Description string         `json:"description,omitempty"`
		Parts       []Part         `json:"parts"`
		Metadata    map[string]any `json:"metadata,omitempty"`
	}
	TaskStatus struct {
		State     string   `json:"state"`
		Message   *Message `json:"message,omitempty"`
		Timestamp string   `json:"timestamp,omitempty"`
	}
	Task struct {
		ID        string         `json:"id"`
		ContextID string         `json:"contextId"`
		Status    TaskStatus     `json:"status"`
		Artifacts []Artifact     `json:"artifacts,omitempty"`
		History   []Message      `json:"history,omitempty"`
		Metadata  map[string]any `json:"metadata,omitempty"`
	}
	SendMessageConfiguration struct {
		AcceptedOutputModes []string `json:"acceptedOutputModes,omitempty"`
		HistoryLength       *int     `json:"historyLength,omitempty"`
		ReturnImmediately   bool     `json:"returnImmediately,omitempty"`
	}
	SendMessageRequest struct {
		Tenant        string                    `json:"tenant,omitempty"`
		Message       Message                   `json:"message"`
		Configuration *SendMessageConfiguration `json:"configuration,omitempty"`
		Metadata      map[string]any            `json:"metadata,omitempty"`
	}
	SendMessageResponse struct {
		Task    *Task    `json:"task,omitempty"`
		Message *Message `json:"message,omitempty"`
	}
	GetTaskRequest struct {
		Tenant        string `json:"tenant,omitempty"`
		ID            string `json:"id"`
		HistoryLength *int   `json:"historyLength,omitempty"`
	}
	CancelTaskRequest struct {
		Tenant   string         `json:"tenant,omitempty"`
		ID       string         `json:"id"`
		Metadata map[string]any `json:"metadata,omitempty"`
	}
	SubscribeToTaskRequest struct {
		Tenant string `json:"tenant,omitempty"`
		ID     string `json:"id"`
	}
	TaskStatusUpdateEvent struct {
		TaskID    string         `json:"taskId"`
		ContextID string         `json:"contextId"`
		Status    TaskStatus     `json:"status"`
		Metadata  map[string]any `json:"metadata,omitempty"`
	}
	TaskArtifactUpdateEvent struct {
		TaskID    string         `json:"taskId"`
		ContextID string         `json:"contextId"`
		Artifact  Artifact       `json:"artifact"`
		Append    bool           `json:"append,omitempty"`
		LastChunk bool           `json:"lastChunk,omitempty"`
		Metadata  map[string]any `json:"metadata,omitempty"`
	}
	StreamResponse struct {
		Task           *Task                    `json:"task,omitempty"`
		Message        *Message                 `json:"message,omitempty"`
		StatusUpdate   *TaskStatusUpdateEvent   `json:"statusUpdate,omitempty"`
		ArtifactUpdate *TaskArtifactUpdateEvent `json:"artifactUpdate,omitempty"`
	}
	JSONRPCRequest struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}
	JSONRPCError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data,omitempty"`
	}
	JSONRPCResponse struct {
		JSONRPC string        `json:"jsonrpc"`
		ID      any           `json:"id"`
		Result  any           `json:"result,omitempty"`
		Error   *JSONRPCError `json:"error,omitempty"`
	}
)

// ExtractText concatenates all text/data/url parts from a Message into a prompt string.
func ExtractText(msg Message) string {
	var parts []string
	for _, p := range msg.Parts {
		if t := strings.TrimSpace(p.Text); t != "" {
			parts = append(parts, t)
		} else if p.Data != nil {
			if b, err := json.Marshal(p.Data); err == nil {
				parts = append(parts, string(b))
			}
		} else if u := strings.TrimSpace(p.URL); u != "" {
			if p.Filename != "" {
				parts = append(parts, "[file: "+p.Filename+" ("+u+")]")
			} else {
				parts = append(parts, "[file: "+u+"]")
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// IsTerminalState reports whether an A2A task state is final.
func IsTerminalState(state string) bool {
	return state == TaskStateCompleted || state == TaskStateFailed || state == TaskStateCanceled || state == TaskStateRejected
}
