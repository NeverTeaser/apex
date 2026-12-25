package builtin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	contentAttachment struct {
		Kind       string `json:"kind,omitempty"`
		MimeType   string `json:"mime_type,omitempty"`
		Filename   string `json:"filename,omitempty"`
		URL        string `json:"url,omitempty"`
		DataBase64 string `json:"data_base64,omitempty"`
	}
	thinkingBlock struct {
		Type      string `json:"type"`
		Thinking  string `json:"thinking,omitempty"`
		Signature string `json:"signature,omitempty"`
		Data      string `json:"data,omitempty"`
	}
	chatMessage struct {
		Role             string              `json:"role"`
		Content          string              `json:"content,omitempty"`
		Attachments      []contentAttachment `json:"attachments,omitempty"`
		ReasoningContent string              `json:"reasoning_content,omitempty"`
		ThinkingBlocks   []thinkingBlock     `json:"thinking_blocks,omitempty"`
		ToolCalls        []toolCall          `json:"tool_calls,omitempty"`
		ToolCallID       string              `json:"tool_call_id,omitempty"`
		Name             string              `json:"name,omitempty"`
	}
	toolCall struct {
		Index    int          `json:"index,omitempty"`
		ID       string       `json:"id,omitempty"`
		Type     string       `json:"type,omitempty"`
		Function toolFunction `json:"function"`
	}
	toolFunction struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	}
	llmClient struct {
		atespace   string
		taskName   string
		runnerName string
		modelCfg   bridgecfg.ModelConfig
		httpClient *http.Client
	}
	llmTurnOpts struct {
		model            string
		sessionID        string
		upstreamSID      string
		authHeaderName   string
		authHeaderPrefix string
		webSearch        bool
		webSearchForced  bool
		openAITools      []map[string]any
		responseFormat   *protocol.ResponseFormat
	}
	blockAcc struct {
		id, typ, data string
		a, b          strings.Builder
		emitted       bool
	}
	oaSearchResult struct {
		Title    string `json:"title"`
		URL      string `json:"url"`
		Link     string `json:"link"`
		SiteName string `json:"site_name"`
		Media    string `json:"media"`
		PageAge  string `json:"page_age"`
		Snippet  string `json:"snippet"`
	}
	oaAnnotation struct {
		Type        string `json:"type"`
		URLCitation *struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"url_citation"`
	}
)

func (c *llmClient) runner() string {
	return cmp.Or(strings.TrimSpace(c.runnerName), "builtin-react")
}

func isReasoningParamErr(err error) bool {
	if err == nil || !strings.Contains(err.Error(), "HTTP 400:") {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{"reasoning", "effort", "thinking", "budget_tokens", "unknown", "unrecognized", "unsupported", "extra_forbidden", "invalid"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func (c *llmClient) doLLMPost(ctx context.Context, ep string, body any, opts *llmTurnOpts, anth bool) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	upstreamSID := ""
	if opts != nil {
		upstreamSID = opts.upstreamSID
	}
	xak := c.modelCfg.AuthHeaderMode == "x-api-key"
	authHdrName := runtime.If(xak, "x-api-key", "Authorization")
	authHdrVal := runtime.If(xak, c.modelCfg.APIKey, "Bearer "+c.modelCfg.APIKey)
	if opts != nil && strings.TrimSpace(opts.authHeaderName) != "" {
		authHdrName = strings.TrimSpace(opts.authHeaderName)
		authHdrVal = opts.authHeaderPrefix + c.modelCfg.APIKey
	}
	hdr := map[string]string{
		"Content-Type": "application/json", "User-Agent": proxy.DefaultUserAgent,
		"anthropic-version":          runtime.If(anth, "2023-06-01", ""),
		proxy.HeaderOpenCodeSession:  cmp.Or(upstreamSID, proxy.BuildUpstreamSessionID(c.atespace, c.taskName)),
		proxy.HeaderDisableWebSearch: runtime.If(opts != nil && opts.webSearchForced && !opts.webSearch, "1", ""),
		authHdrName:                  authHdrVal,
	}
	resp, err := runtime.DoHTTP(ctx, c.httpClient, http.MethodPost, ep, hdr, raw)
	if err != nil {
		return nil, fmt.Errorf("call AI gateway: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("AI gateway HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

func finalizeToolCalls(m map[int]*blockAcc, prefix string) []toolCall {
	calls := make([]toolCall, 0, len(m))
	for _, idx := range slices.Sorted(maps.Keys(m)) {
		x := m[idx]
		calls = append(calls, toolCall{idx, cmp.Or(x.id, fmt.Sprintf("%s_%d_%d", prefix, time.Now().UnixNano(), idx)), x.typ, toolFunction{x.a.String(), cmp.Or(x.b.String(), "{}")}})
	}
	return calls
}

func lastUserQuery(msgs []chatMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			q := strings.TrimSpace(msgs[i].Content)
			if len(q) > 200 {
				q = string([]rune(q)[:min(len([]rune(q)), 120)])
			}
			return q
		}
	}
	return ""
}

func appendUniqueSearchSource(dst *[]oaSearchResult, seen map[string]struct{}, src oaSearchResult) {
	url := strings.TrimSpace(cmp.Or(src.URL, src.Link))
	title := strings.TrimSpace(src.Title)
	if url == "" && title == "" {
		return
	}
	key := strings.ToLower(cmp.Or(url, title))
	if _, ok := seen[key]; ok {
		return
	}
	seen[key] = struct{}{}
	src.URL, src.Title = url, title
	*dst = append(*dst, src)
}

func formatWebSearchSources(sources []oaSearchResult) string {
	var sb strings.Builder
	limit := min(len(sources), 20)
	for i := 0; i < limit; i++ {
		s := sources[i]
		if i > 0 {
			sb.WriteByte('\n')
		}
		site := strings.TrimSpace(cmp.Or(s.SiteName, s.Media))
		title := cmp.Or(s.Title, s.URL)
		fmt.Fprintf(&sb, "[%d] %s", i+1, title)
		if site != "" {
			fmt.Fprintf(&sb, " (%s)", site)
		}
		if s.PageAge != "" {
			fmt.Fprintf(&sb, " · %s", s.PageAge)
		}
		if s.URL != "" && s.URL != title {
			fmt.Fprintf(&sb, "\n    %s", s.URL)
		}
		if snip := strings.TrimSpace(s.Snippet); snip != "" {
			if r := []rune(snip); len(r) > 160 {
				snip = string(r[:160]) + "..."
			}
			fmt.Fprintf(&sb, "\n    %s", snip)
		}
	}
	if len(sources) > limit {
		fmt.Fprintf(&sb, "\n... (+%d more sources)", len(sources)-limit)
	}
	return sb.String()
}
