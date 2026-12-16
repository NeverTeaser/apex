package proxy

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	maxObsLineBytes = 512 * 1024
	maxObsJSONBytes = 2 * 1024 * 1024
)

type (
	wsObsSource struct {
		Title    string `json:"title"`
		URL      string `json:"url"`
		Link     string `json:"link"`
		SiteName string `json:"site_name"`
		Media    string `json:"media"`
		PageAge  string `json:"page_age"`
	}
	wsObsRespAction struct {
		Type    string        `json:"type"`
		Query   string        `json:"query"`
		URL     string        `json:"url"`
		Sources []wsObsSource `json:"sources"`
	}
	wsObsRespItem struct {
		ID     string           `json:"id"`
		Type   string           `json:"type"`
		Status string           `json:"status"`
		Action *wsObsRespAction `json:"action"`
	}
	wsObsAnthropicBlock struct {
		Type    string          `json:"type"`
		ID      string          `json:"id"`
		Name    string          `json:"name"`
		Input   json.RawMessage `json:"input"`
		Content json.RawMessage `json:"content"`
	}
	wsObsSSEEvent struct {
		Type         string              `json:"type"`
		OutputIndex  int                 `json:"output_index"`
		Index        int                 `json:"index"`
		Item         *wsObsRespItem      `json:"item"`
		ContentBlock wsObsAnthropicBlock `json:"content_block"`
		Delta        struct {
			Type        string `json:"type"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		SearchInfo *struct {
			SearchResults []wsObsSource `json:"search_results"`
		} `json:"search_info"`
		Choices []struct {
			Delta struct {
				Annotations []struct {
					URLCitation *struct {
						URL   string `json:"url"`
						Title string `json:"title"`
					} `json:"url_citation"`
				} `json:"annotations"`
			} `json:"delta"`
		} `json:"choices"`
	}
	wsObsServerTool struct {
		name    string
		input   strings.Builder
		emitted bool
	}
	webSearchResponseObserver struct {
		rc          io.ReadCloser
		obs         *turnWebSearchObserver
		isSSE       bool
		lineBuf     []byte
		lineDropped bool
		jsonBuf     []byte
		jsonDropped bool
		finalized   bool

		wsStarted  map[string]bool
		wsFinished map[string]bool
		anthTools  map[int]*wsObsServerTool
		oaSources  []wsObsSource
		oaSeen     map[string]struct{}
		oaEmitted  bool
	}
)

func newWebSearchResponseObserver(rc io.ReadCloser, contentType string, obs *turnWebSearchObserver) io.ReadCloser {
	return &webSearchResponseObserver{
		rc:         rc,
		obs:        obs,
		isSSE:      strings.Contains(strings.ToLower(contentType), "text/event-stream"),
		wsStarted:  map[string]bool{},
		wsFinished: map[string]bool{},
		anthTools:  map[int]*wsObsServerTool{},
		oaSeen:     map[string]struct{}{},
	}
}

func (o *webSearchResponseObserver) Read(p []byte) (int, error) {
	n, err := o.rc.Read(p)
	if n > 0 {
		o.feed(p[:n])
	}
	if err == io.EOF {
		o.finalize()
	}
	return n, err
}

func (o *webSearchResponseObserver) Close() error {
	o.finalize()
	return o.rc.Close()
}

func (o *webSearchResponseObserver) feed(chunk []byte) {
	if !o.isSSE {
		if !o.jsonDropped {
			if len(o.jsonBuf)+len(chunk) <= maxObsJSONBytes {
				o.jsonBuf = append(o.jsonBuf, chunk...)
			} else {
				o.jsonDropped = true
				o.jsonBuf = nil
			}
		}
		return
	}
	for len(chunk) > 0 {
		nl := bytes.IndexByte(chunk, '\n')
		if nl < 0 {
			o.appendLine(chunk)
			return
		}
		o.appendLine(chunk[:nl])
		if !o.lineDropped {
			o.processSSELine(o.lineBuf)
		}
		o.lineBuf = o.lineBuf[:0]
		o.lineDropped = false
		chunk = chunk[nl+1:]
	}
}

func (o *webSearchResponseObserver) appendLine(part []byte) {
	if o.lineDropped {
		return
	}
	if len(o.lineBuf)+len(part) > maxObsLineBytes {
		o.lineDropped = true
		o.lineBuf = o.lineBuf[:0]
		return
	}
	o.lineBuf = append(o.lineBuf, part...)
}

func (o *webSearchResponseObserver) finalize() {
	if o.finalized {
		return
	}
	o.finalized = true
	if o.isSSE {
		if !o.lineDropped && len(o.lineBuf) > 0 {
			o.processSSELine(o.lineBuf)
		}
		for _, st := range o.anthTools {
			o.emitAnthToolCall(st)
		}
		o.flushOpenAISources()
		return
	}
	if !o.jsonDropped && len(o.jsonBuf) > 0 {
		o.processJSONBody(o.jsonBuf)
	}
}

func hasWebSearchMarker(b []byte) bool {
	return bytes.Contains(b, []byte("web_search_call")) ||
		bytes.Contains(b, []byte("server_tool_use")) ||
		bytes.Contains(b, []byte("web_search_tool_result")) ||
		bytes.Contains(b, []byte("input_json_delta")) ||
		bytes.Contains(b, []byte("content_block_stop")) ||
		bytes.Contains(b, []byte("search_info")) ||
		bytes.Contains(b, []byte("url_citation"))
}

func (o *webSearchResponseObserver) processSSELine(line []byte) {
	line = bytes.TrimSpace(line)
	payload, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return
	}
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) || !hasWebSearchMarker(payload) {
		return
	}
	var ev wsObsSSEEvent
	if json.Unmarshal(payload, &ev) != nil {
		return
	}
	switch ev.Type {
	case "response.output_item.added":
		if ev.Item != nil && ev.Item.Type == "web_search_call" {
			o.emitRespStart(ev.OutputIndex, ev.Item)
		}
	case "response.output_item.done":
		if ev.Item != nil && ev.Item.Type == "web_search_call" {
			o.emitRespDone(ev.OutputIndex, ev.Item)
		}
	case "content_block_start":
		switch ev.ContentBlock.Type {
		case "server_tool_use":
			o.anthTools[ev.Index] = &wsObsServerTool{name: cmp.Or(ev.ContentBlock.Name, "web_search")}
		case "web_search_tool_result":
			body, code := formatObsAnthropicResult(ev.ContentBlock.Content)
			o.emitResult("web_search", body, code)
		}
	case "content_block_delta":
		if ev.Delta.Type == "input_json_delta" {
			if st := o.anthTools[ev.Index]; st != nil && ev.Delta.PartialJSON != "" {
				st.input.WriteString(ev.Delta.PartialJSON)
			}
		}
	case "content_block_stop":
		o.emitAnthToolCall(o.anthTools[ev.Index])
	}
	if ev.SearchInfo != nil {
		for _, s := range ev.SearchInfo.SearchResults {
			o.addOASource(s)
		}
	}
	for _, ch := range ev.Choices {
		for _, ann := range ch.Delta.Annotations {
			if ann.URLCitation != nil {
				o.addOASource(wsObsSource{Title: ann.URLCitation.Title, URL: ann.URLCitation.URL})
			}
		}
	}
}

func (o *webSearchResponseObserver) processJSONBody(b []byte) {
	if !hasWebSearchMarker(b) {
		return
	}
	var doc struct {
		Output     []wsObsRespItem       `json:"output"`
		Content    []wsObsAnthropicBlock `json:"content"`
		SearchInfo *struct {
			SearchResults []wsObsSource `json:"search_results"`
		} `json:"search_info"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return
	}
	for i := range doc.Output {
		if doc.Output[i].Type == "web_search_call" {
			o.emitRespDone(i, &doc.Output[i])
		}
	}
	for _, cb := range doc.Content {
		switch cb.Type {
		case "server_tool_use":
			o.emitCall(cmp.Or(cb.Name, "web_search"), cmp.Or(strings.TrimSpace(string(cb.Input)), "{}"))
		case "web_search_tool_result":
			body, code := formatObsAnthropicResult(cb.Content)
			o.emitResult("web_search", body, code)
		}
	}
	if doc.SearchInfo != nil {
		for _, s := range doc.SearchInfo.SearchResults {
			o.addOASource(s)
		}
		o.flushOpenAISources()
	}
}

func (o *webSearchResponseObserver) emitCall(tool, input string) {
	o.obs.emit(protocol.BridgeEvent{
		ReqID: o.obs.reqID, SessionID: o.obs.sessionID, Runner: o.obs.runner,
		Type: protocol.EventToolCall, Tool: tool, ToolInput: input,
	})
}

func (o *webSearchResponseObserver) emitResult(tool, content string, code int) {
	o.obs.emit(protocol.BridgeEvent{
		ReqID: o.obs.reqID, SessionID: o.obs.sessionID, Runner: o.obs.runner,
		Type: protocol.EventToolResult, Tool: tool, Content: content, ExitCode: &code,
	})
}

func (o *webSearchResponseObserver) emitAnthToolCall(st *wsObsServerTool) {
	if st == nil || st.emitted {
		return
	}
	st.emitted = true
	o.emitCall(cmp.Or(st.name, "web_search"), cmp.Or(strings.TrimSpace(st.input.String()), "{}"))
}

func (o *webSearchResponseObserver) emitRespStart(idx int, item *wsObsRespItem) {
	k := cmp.Or(item.ID, fmt.Sprintf("idx-%d", idx))
	if o.wsStarted[k] {
		return
	}
	o.wsStarted[k] = true
	o.emitCall("web_search", formatObsRespInput(item.Action))
}

func (o *webSearchResponseObserver) emitRespDone(idx int, item *wsObsRespItem) {
	k := cmp.Or(item.ID, fmt.Sprintf("idx-%d", idx))
	if !o.wsStarted[k] {
		o.emitRespStart(idx, item)
	}
	if o.wsFinished[k] {
		return
	}
	o.wsFinished[k] = true
	code := 0
	if strings.EqualFold(item.Status, "failed") || strings.EqualFold(item.Status, "incomplete") {
		code = 1
		o.emitResult("web_search", "web_search status: "+item.Status, code)
		return
	}
	var uniq []wsObsSource
	seen := map[string]struct{}{}
	if item.Action != nil {
		for _, s := range item.Action.Sources {
			appendObsSource(&uniq, seen, s)
		}
		if len(uniq) == 0 && strings.TrimSpace(item.Action.URL) != "" {
			appendObsSource(&uniq, seen, wsObsSource{URL: item.Action.URL})
		}
	}
	body := "search completed"
	if len(uniq) > 0 {
		body = formatObsSources(uniq)
	} else if item.Action != nil && strings.TrimSpace(item.Action.Query) != "" {
		body = "search completed: " + strings.TrimSpace(item.Action.Query)
	}
	o.emitResult("web_search", body, code)
}

func (o *webSearchResponseObserver) addOASource(s wsObsSource) {
	appendObsSource(&o.oaSources, o.oaSeen, s)
}

func (o *webSearchResponseObserver) flushOpenAISources() {
	if o.oaEmitted || len(o.oaSources) == 0 {
		return
	}
	o.oaEmitted = true
	o.emitCall("web_search", `{"source":"ai_gateway"}`)
	o.emitResult("web_search", formatObsSources(o.oaSources), 0)
}

func appendObsSource(dst *[]wsObsSource, seen map[string]struct{}, s wsObsSource) {
	u := strings.TrimSpace(cmp.Or(s.URL, s.Link))
	t := strings.TrimSpace(s.Title)
	if u == "" && t == "" {
		return
	}
	k := strings.ToLower(cmp.Or(u, t))
	if _, ok := seen[k]; ok {
		return
	}
	seen[k] = struct{}{}
	s.URL, s.Title = u, t
	*dst = append(*dst, s)
}

func formatObsRespInput(act *wsObsRespAction) string {
	m := map[string]any{}
	if act != nil {
		if q := strings.TrimSpace(act.Query); q != "" {
			m["query"] = q
		}
		if u := strings.TrimSpace(act.URL); u != "" {
			m["url"] = u
		}
		if t := strings.TrimSpace(act.Type); t != "" && t != "search" {
			m["action"] = t
		}
	}
	if len(m) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func formatObsSources(sources []wsObsSource) string {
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
	}
	if len(sources) > limit {
		fmt.Fprintf(&sb, "\n... (+%d more sources)", len(sources)-limit)
	}
	return sb.String()
}

func formatObsAnthropicResult(raw json.RawMessage) (string, int) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "(no results)", 0
	}
	if trimmed[0] == '[' {
		var items []wsObsSource
		if json.Unmarshal(trimmed, &items) == nil && len(items) > 0 {
			var uniq []wsObsSource
			seen := map[string]struct{}{}
			for _, it := range items {
				appendObsSource(&uniq, seen, it)
			}
			if len(uniq) > 0 {
				return formatObsSources(uniq), 0
			}
		}
	} else if trimmed[0] == '{' {
		var errObj struct {
			Type      string `json:"type"`
			ErrorCode string `json:"error_code"`
		}
		if json.Unmarshal(trimmed, &errObj) == nil && strings.Contains(errObj.Type, "error") {
			return "web_search error: " + cmp.Or(errObj.ErrorCode, errObj.Type), 1
		}
	}
	s := string(trimmed)
	if len(s) > 2000 {
		s = s[:2000] + "..."
	}
	return s, 0
}
