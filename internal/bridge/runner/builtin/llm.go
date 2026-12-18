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

	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

type (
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

func (r *Runner) doLLMPost(ctx context.Context, ep string, body any, rt *turnRuntime, anth bool) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	sessionID := ""
	if rt != nil {
		sessionID = rt.sessionID
	}
	xak := r.cfg.Model.AuthHeaderMode == "x-api-key"
	authHdrName := runtime.If(xak, "x-api-key", "Authorization")
	authHdrVal := runtime.If(xak, r.cfg.Model.APIKey, "Bearer "+r.cfg.Model.APIKey)
	if rt != nil && strings.TrimSpace(rt.authHeaderName) != "" {
		authHdrName = strings.TrimSpace(rt.authHeaderName)
		authHdrVal = rt.authHeaderPrefix + r.cfg.Model.APIKey
	}
	hdr := map[string]string{
		"Content-Type": "application/json", "User-Agent": proxy.DefaultUserAgent,
		"anthropic-version":          runtime.If(anth, "2023-06-01", ""),
		proxy.HeaderOpenCodeSession:  cmp.Or(sessionID, proxy.BuildUpstreamSessionID(r.cfg.Atespace, r.cfg.TaskName)),
		proxy.HeaderDisableWebSearch: runtime.If(rt != nil && rt.webSearchForced && !rt.webSearch, "1", ""),
		authHdrName:                  authHdrVal,
	}
	resp, err := runtime.DoHTTP(ctx, r.httpClient, http.MethodPost, ep, hdr, raw)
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
