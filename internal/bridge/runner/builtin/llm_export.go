package builtin

import (
	"cmp"
	"context"
	"net/http"
	"strings"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	LLMMessage       = chatMessage
	LLMAttachment    = contentAttachment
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
		ResponseFormat    *protocol.ResponseFormat
	}
)

// CallLLMStream executes a single stateless streaming LLM turn using the
// OpenAI Chat, Anthropic Messages, or OpenAI Responses wire clients without any sandbox state.
func CallLLMStream(ctx context.Context, httpClient *http.Client, req LLMStreamRequest, usage *runtime.TurnUsageAccumulator, emit runtime.EmitFunc) (LLMMessage, error) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	req.ModelCfg.BaseURL = strings.TrimRight(strings.TrimSpace(req.ModelCfg.BaseURL), "/")
	req.ModelCfg.DirectBaseURL = strings.TrimRight(strings.TrimSpace(req.ModelCfg.DirectBaseURL), "/")
	c := &llmClient{
		atespace:   req.Atespace,
		taskName:   req.TaskName,
		runnerName: req.RunnerName,
		modelCfg:   req.ModelCfg,
		httpClient: httpClient,
	}
	opts := &llmTurnOpts{
		model:            cmp.Or(strings.TrimSpace(req.Model), req.ModelCfg.Model),
		sessionID:        cmp.Or(strings.TrimSpace(req.SessionID), "default"),
		upstreamSID:      req.UpstreamSessionID,
		authHeaderName:   req.AuthHeaderName,
		authHeaderPrefix: req.AuthHeaderPrefix,
		webSearch:        req.WebSearch,
		webSearchForced:  req.WebSearchForced,
		openAITools:      req.Tools,
		responseFormat:   req.ResponseFormat,
	}
	switch strings.ToLower(strings.TrimSpace(req.ModelCfg.Protocol)) {
	case "anthropic-messages", "anthropic", "messages":
		return c.callAnthropicMessagesStream(ctx, req.ReqID, req.Messages, opts, usage, emit, anthStreamFlags{includeReasoning: true, includeCacheControl: true})
	case "openai-responses", "responses":
		return c.callOpenAIResponsesStream(ctx, req.ReqID, req.Messages, opts, usage, emit, true)
	default:
		return c.callOpenAICompletionsStream(ctx, req.ReqID, req.Messages, opts, usage, emit, oaChatStreamFlags{
			includeUsage:          true,
			includeSearchSource:   opts.webSearch,
			includeReasoning:      true,
			includeEnableThinking: true,
			includeResponseFormat: opts.responseFormat != nil,
		})
	}
}
