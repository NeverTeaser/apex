package acp

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	// Options configures optional overrides when another runner (e.g. OMP v19+) delegates to acp.Runner.
	Options struct {
		RunnerName             string
		ExtraEnv               []string
		SkipOpenCodeAutoConfig bool
	}

	// Runner implements runtime.Runner for any Agent Client Protocol (ACP) v1 compliant
	// coding agent over stdio JSON-RPC 2.0 (e.g., `opencode acp`, `omp --mode=acp`, Gemini CLI).
	Runner struct {
		cfg          bridgecfg.Config
		opts         Options
		runnerName   string
		workspaceDir string
		internalDir  string
		sessDir      string
		cmdTemplate  string
		cfgMCP       []protocol.BridgeRuntimeMCPServer

		locks  runtime.SessionLockMap
		procMu sync.Mutex
		proc   *acpProcess
	}

	acpProcess struct {
		runner         *Runner
		cmd            *exec.Cmd
		stdin          io.WriteCloser
		stdinBuf       *bufio.Writer
		stderr         *runtime.LimitedBuffer
		writeMu        sync.Mutex
		nextID         atomic.Int64
		pendMu         sync.Mutex
		pending        map[int64]chan rpcResponse
		turnMu         sync.RWMutex
		activeTurns    map[string]*activeTurn
		sessMu         sync.RWMutex
		loadedSessions map[string]string // lockKey -> acpSessionID
		loadSupported  bool
		mcpHTTP        bool
		mcpSSE         bool
		procCancel     context.CancelFunc
		done           chan struct{}
		exitErr        error
	}

	activeTurn struct {
		ctx          context.Context
		reqID        string
		sid          string
		prof         *protocol.BridgeRuntimeProfile
		emitMu       sync.Mutex
		emit         runtime.EmitFunc
		coalescer    *runtime.StreamCoalescer
		usage        *runtime.TurnUsageAccumulator
		toolMu       sync.Mutex
		toolNames    map[string]string
		pendingTools map[string]pendingToolCall
	}

	pendingToolCall struct {
		name  string
		input string
	}

	rpcEnvelope struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Method  string          `json:"method,omitempty"`
		Params  json.RawMessage `json:"params,omitempty"`
		Result  json.RawMessage `json:"result,omitempty"`
		Error   *rpcError       `json:"error,omitempty"`
	}

	rpcRequest struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int64  `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}

	rpcNotification struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}

	rpcReplyResult struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result"`
	}

	rpcReplyError struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   rpcError        `json:"error"`
	}

	rpcError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data,omitempty"`
	}

	rpcResponse struct {
		Result json.RawMessage
		Error  *rpcError
	}

	acpSessionUpdateParams struct {
		SessionID string           `json:"sessionId"`
		Update    acpSessionUpdate `json:"update"`
	}

	acpSessionUpdate struct {
		SessionUpdate string          `json:"sessionUpdate"`
		Content       acpContentText  `json:"content"`
		ToolCallID    string          `json:"toolCallId"`
		Title         string          `json:"title"`
		Name          string          `json:"name"`
		Kind          string          `json:"kind"`
		Status        string          `json:"status"`
		RawInput      json.RawMessage `json:"rawInput"`
		RawOutput     json.RawMessage `json:"rawOutput"`
	}

	acpUsageUpdateParams struct {
		Update acpUsageFields `json:"update"`
	}

	acpContentText string

	acpUsageFields struct {
		Model                    string `json:"model"`
		InputTokens              int64  `json:"inputTokens"`
		InputTokensSnake         int64  `json:"input_tokens"`
		PromptTokens             int64  `json:"promptTokens"`
		PromptTokensSnake        int64  `json:"prompt_tokens"`
		OutputTokens             int64  `json:"outputTokens"`
		OutputTokensSnake        int64  `json:"output_tokens"`
		CompletionTokens         int64  `json:"completionTokens"`
		CompletionTokensSnake    int64  `json:"completion_tokens"`
		CachedReadTokens         int64  `json:"cachedReadTokens"`
		CacheReadTokens          int64  `json:"cacheReadTokens"`
		CacheReadTokensSnake     int64  `json:"cache_read_tokens"`
		CacheReadInputTokens     int64  `json:"cache_read_input_tokens"`
		CachedWriteTokens        int64  `json:"cachedWriteTokens"`
		CacheWriteTokens         int64  `json:"cacheWriteTokens"`
		CacheWriteTokensSnake    int64  `json:"cache_write_tokens"`
		CacheCreationInputTokens int64  `json:"cache_creation_input_tokens"`
	}

	acpPromptResult struct {
		StopReason string          `json:"stopReason"`
		Usage      *acpUsageFields `json:"usage"`
	}

	acpContentBlock struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}

	acpHTTPMCPServer struct {
		Type    string       `json:"type"`
		Name    string       `json:"name"`
		URL     string       `json:"url"`
		Headers []acpNameVal `json:"headers"`
	}
	acpStdioMCPServer struct {
		Name    string       `json:"name"`
		Command string       `json:"command"`
		Args    []string     `json:"args"`
		Env     []acpNameVal `json:"env"`
	}
	acpNameVal struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
)

// acpOutcomeCancelled is the ACP v1 JSON-RPC wire literal (British spelling per ACP spec).
const acpOutcomeCancelled = "cancelled" //nolint:misspell

var (
	readOnlyACPKinds = map[string]bool{"read": true, "search": true, "think": true, "fetch": true}
	encodeBufPool    = sync.Pool{New: func() any { return bytes.NewBuffer(make([]byte, 0, 1024)) }}
)

// UnmarshalJSON decodes ACP content fields (`{"type":"text","text":"..."}`, nested content blocks,
// arrays of blocks, or plain strings) directly into text without intermediate RawMessage copies.
func (t *acpContentText) UnmarshalJSON(raw []byte) error {
	*t = acpContentText(extractACPContentBytes(raw))
	return nil
}

// extractACPContentBytes extracts text from ACP content fields without `map[string]any` reflection.
// Handles `{"type":"text","text":"..."}`, nested `{"type":"content","content":{...}}`, string, and arrays.
func extractACPContentBytes(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return ""
	}
	switch b[0] {
	case '{':
		var blk acpContentBlock
		if json.Unmarshal(b, &blk) != nil {
			return ""
		}
		if blk.Text != "" {
			return blk.Text
		}
		if len(blk.Content) > 0 {
			return extractACPContentBytes(blk.Content)
		}
		return ""
	case '[':
		var items []json.RawMessage
		if json.Unmarshal(b, &items) != nil {
			return ""
		}
		if len(items) == 1 {
			return extractACPContentBytes(items[0])
		}
		var sb strings.Builder
		for _, item := range items {
			if t := extractACPContentBytes(item); t != "" {
				sb.WriteString(t)
			}
		}
		return sb.String()
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			return s
		}
	}
	return ""
}

// rawJSONToString converts an already-encoded json.RawMessage directly into a compact string
// without unmarshaling into `interface{}` and re-marshaling.
func rawJSONToString(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return ""
	}
	if b[0] == '"' {
		var s string
		if json.Unmarshal(b, &s) == nil {
			return s
		}
	}
	return string(b)
}

func recordACPUsageStruct(acc *runtime.TurnUsageAccumulator, u *acpUsageFields) {
	if acc == nil || u == nil {
		return
	}
	in := cmp.Or(u.InputTokens, u.InputTokensSnake, u.PromptTokens, u.PromptTokensSnake)
	out := cmp.Or(u.OutputTokens, u.OutputTokensSnake, u.CompletionTokens, u.CompletionTokensSnake)
	cr := cmp.Or(u.CachedReadTokens, u.CacheReadTokens, u.CacheReadTokensSnake, u.CacheReadInputTokens)
	cw := cmp.Or(u.CachedWriteTokens, u.CacheWriteTokens, u.CacheWriteTokensSnake, u.CacheCreationInputTokens)
	if in > 0 || out > 0 || cr > 0 || cw > 0 {
		acc.AddUsage(u.Model, in, out, cr, cw)
	}
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func mapToNameVals(m map[string]string) []acpNameVal {
	if len(m) == 0 {
		return []acpNameVal{}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]acpNameVal, 0, len(keys))
	for _, k := range keys {
		out = append(out, acpNameVal{Name: k, Value: m[k]})
	}
	return out
}

func parseMCPJSONToServers(raw string) []protocol.BridgeRuntimeMCPServer {
	var top map[string]any
	if json.Unmarshal([]byte(raw), &top) != nil {
		return nil
	}
	entries := top
	if nested, ok := top["mcpServers"].(map[string]any); ok {
		entries = nested
	}
	slugs := make([]string, 0, len(entries))
	for k := range entries {
		slugs = append(slugs, k)
	}
	slices.Sort(slugs)
	out := make([]protocol.BridgeRuntimeMCPServer, 0, len(slugs))
	for _, slug := range slugs {
		m, ok := entries[slug].(map[string]any)
		if !ok {
			continue
		}
		srv := protocol.BridgeRuntimeMCPServer{
			Slug:      slug,
			Transport: firstStr(m, "type", "transport"),
			Endpoint:  firstStr(m, "url", "endpoint"),
			Command:   firstStr(m, "command"),
		}
		if rawArgs, ok := m["args"].([]any); ok {
			for _, a := range rawArgs {
				if s, ok := a.(string); ok {
					srv.Args = append(srv.Args, s)
				}
			}
		}
		if rawEnv, ok := m["env"].(map[string]any); ok {
			srv.Env = map[string]string{}
			for k, v := range rawEnv {
				if s, ok := v.(string); ok {
					srv.Env[k] = s
				}
			}
		}
		if rawHdr, ok := m["headers"].(map[string]any); ok {
			srv.Headers = map[string]string{}
			for k, v := range rawHdr {
				if s, ok := v.(string); ok {
					srv.Headers[k] = s
				}
			}
		}
		if srv.Transport == "" {
			if srv.Endpoint != "" {
				srv.Transport = "http"
			} else {
				srv.Transport = "stdio"
			}
		}
		out = append(out, srv)
	}
	return out
}
