package builtin

import (
	"cmp"
	"context"
	"net/http"
	"strings"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

type (
	LLMMessage       = chatMessage
	LLMToolCall      = toolCall
	LLMToolFunction  = toolFunction
	LLMThinkingBlock = thinkingBlock

	LLMStreamRequest struct {
		ReqID             string
		SessionID         string
		UpstreamSessionID string
		Atespace          string
		TaskName          string
		RunnerName        string
		ModelCfg          bridgecfg.ModelConfig
		Model             string
		AuthHeaderName    string
		AuthHeaderPrefix  string
		WebSearch         bool
		WebSearchForced   bool
		Messages          []LLMMessage
		Tools             []map[string]any
	}
)

// CallLLMStream executes a single stateless streaming LLM turn reusing builtin's
// OpenAI Chat, Anthropic Messages, and OpenAI Responses wire clients without any sandbox state.
func CallLLMStream(ctx context.Context, httpClient *http.Client, req LLMStreamRequest, usage *runtime.TurnUsageAccumulator, emit runtime.EmitFunc) (LLMMessage, error) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	req.ModelCfg.BaseURL = strings.TrimRight(strings.TrimSpace(req.ModelCfg.BaseURL), "/")
	req.ModelCfg.DirectBaseURL = strings.TrimRight(strings.TrimSpace(req.ModelCfg.DirectBaseURL), "/")
	r := &Runner{
		cfg: bridgecfg.Config{
			Atespace: req.Atespace,
			TaskName: req.TaskName,
			Model:    req.ModelCfg,
		},
		httpClient: httpClient,
	}
	sess := &persistedSession{
		SessionID: cmp.Or(strings.TrimSpace(req.SessionID), "default"),
		Messages:  req.Messages,
	}
	rt := &turnRuntime{
		model:            cmp.Or(strings.TrimSpace(req.Model), req.ModelCfg.Model),
		sessionID:        req.UpstreamSessionID,
		authHeaderName:   req.AuthHeaderName,
		authHeaderPrefix: req.AuthHeaderPrefix,
		webSearch:        req.WebSearch,
		webSearchForced:  req.WebSearchForced,
		openAITools:      req.Tools,
	}
	switch req.ModelCfg.Protocol {
	case "anthropic-messages":
		return r.callAnthropicMessagesStream(ctx, req.ReqID, sess, rt, usage, emit)
	case "openai-responses":
		return r.callOpenAIResponsesStream(ctx, req.ReqID, sess, rt, usage, emit)
	default:
		return r.callOpenAICompletionsStream(ctx, req.ReqID, sess, rt, usage, emit, true, rt.webSearch)
	}
}
