package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

var (
	mcpFilterProxyOnce sync.Once
	mcpFilterProxyInst *MCPFilterHTTPProxy
)

type (
	mcpFilterRoute struct {
		Endpoint string
		Headers  map[string]string
		Allowed  map[string]bool
		Enforce  bool
	}
	MCPFilterHTTPProxy struct {
		mu      sync.RWMutex
		routes  map[string]mcpFilterRoute
		baseURL string
		client  *http.Client
		srv     *http.Server
	}
)

func EnsureMCPFilterHTTPProxy() *MCPFilterHTTPProxy {
	mcpFilterProxyOnce.Do(func() { mcpFilterProxyInst, _ = StartMCPFilterHTTPProxy() })
	return mcpFilterProxyInst
}

func StartMCPFilterHTTPProxy() (*MCPFilterHTTPProxy, error) {
	p := &MCPFilterHTTPProxy{routes: map[string]mcpFilterRoute{}, client: &http.Client{Timeout: 120 * time.Second}}
	var err error
	p.baseURL, p.srv, err = startLocalServer(context.Background(), http.HandlerFunc(p.handleProxy))
	return p, err
}

func (p *MCPFilterHTTPProxy) BaseURL() string { return p.baseURL }

func (p *MCPFilterHTTPProxy) Close() error {
	if p == nil || p.srv == nil {
		return nil
	}
	return p.srv.Close()
}

func parseAllowedTools(list []string) (map[string]bool, bool) {
	allowed, enforce := map[string]bool{}, false
	for _, raw := range list {
		if t := strings.TrimSpace(raw); t != "" {
			if strings.EqualFold(t, DenyAllToolsSentinel) {
				return map[string]bool{}, true
			}
			allowed[t], enforce = true, true
		}
	}
	return allowed, enforce
}

func (p *MCPFilterHTTPProxy) Register(profileID string, srv protocol.BridgeRuntimeMCPServer) string {
	key := runtime.SanitizeSkillName(profileID) + "/" + runtime.SanitizeSkillName(srv.Slug)
	allowed, enforce := parseAllowedTools(srv.AllowedTools)
	p.mu.Lock()
	p.routes[key] = mcpFilterRoute{srv.Endpoint, srv.Headers, allowed, enforce}
	p.mu.Unlock()
	return p.baseURL + "/mcp/" + key
}

func rpcErr(id json.RawMessage, code int, msg string) []byte {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": runtime.If(len(bytes.TrimSpace(id)) == 0, json.RawMessage("null"), id), "error": map[string]any{"code": code, "message": msg}})
	return b
}

func normJSONRPCID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	return s
}

func inspectMCPRequest(raw []byte, allowed map[string]bool) (listIDs []string, isList bool, reject []byte) {
	t := bytes.TrimSpace(raw)
	var items []json.RawMessage
	if len(t) == 0 {
		return nil, false, nil
	} else if t[0] == '{' {
		items = []json.RawMessage{t}
	} else if t[0] != '[' || json.Unmarshal(t, &items) != nil || len(items) == 0 {
		return nil, false, rpcErr(nil, -32600, "invalid JSON-RPC request")
	}
	for _, it := range items {
		var r struct {
			ID     json.RawMessage
			Method string
			Params struct{ Name string }
		}
		if json.Unmarshal(it, &r) != nil {
			return nil, false, rpcErr(nil, -32600, "invalid JSON-RPC request")
		}
		if r.Method == "tools/list" {
			isList = true
			if id := normJSONRPCID(r.ID); id != "" {
				listIDs = append(listIDs, id)
			}
		} else if name := strings.TrimSpace(r.Params.Name); r.Method == "tools/call" && (name == "" || !allowed[name]) {
			return nil, false, rpcErr(r.ID, -32602, fmt.Sprintf("tool %q is not permitted by this Smart Agent policy", name))
		}
	}
	return listIDs, isList, nil
}

func (p *MCPFilterHTTPProxy) handleProxy(w http.ResponseWriter, r *http.Request) {
	key, hasPfx := strings.CutPrefix(r.URL.Path, "/mcp/")
	p.mu.RLock()
	rt, ok := p.routes[key]
	p.mu.RUnlock()
	if !hasPfx || !ok || rt.Endpoint == "" {
		http.Error(w, "unknown mcp filter route", 404)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	isList := false
	if err == nil && rt.Enforce && len(body) > 0 {
		var rej []byte
		if _, isList, rej = inspectMCPRequest(body, rt.Allowed); rej != nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(rej)
			return
		}
	}
	upReq, e2 := http.NewRequestWithContext(r.Context(), r.Method, rt.Endpoint, bytes.NewReader(body))
	if err != nil || e2 != nil {
		http.Error(w, "invalid mcp request", 400)
		return
	}
	maps.Copy(upReq.Header, r.Header)
	upReq.Header.Del("Host")
	upReq.Header.Del("Content-Length")
	if isList && rt.Enforce {
		// Let http.Transport handle decompression transparently so filterJSONToolsList always inspects plain text.
		upReq.Header.Del("Accept-Encoding")
	}
	for k, v := range rt.Headers {
		if strings.TrimSpace(k) != "" {
			upReq.Header.Set(k, v)
		}
	}
	resp, err := p.client.Do(upReq)
	if err != nil {
		http.Error(w, "upstream mcp error: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	maps.Copy(w.Header(), resp.Header)
	if !isList || !rt.Enforce {
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	out := filterJSONToolsList(rawResp, rt.Allowed)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		var buf bytes.Buffer
		_ = runtime.ReadLinesUnlimited(bytes.NewReader(rawResp), 8<<20, func(line []byte, over bool) {
			if over {
				return
			}
			if rest, hasData := bytes.CutPrefix(line, []byte("data:")); hasData {
				trimmed := bytes.TrimSpace(rest)
				if len(trimmed) > 0 {
					buf.WriteString("data: ")
					buf.Write(filterJSONToolsList(trimmed, rt.Allowed))
					buf.WriteByte('\n')
					return
				}
			}
			buf.Write(line)
			buf.WriteByte('\n')
		})
		out = buf.Bytes()
	}
	w.Header().Del("Content-Length")
	w.Header().Del("Content-Encoding")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(out)
}

func filterJSONToolsListCanonical(raw []byte, allowed map[string]bool) []byte {
	var env map[string]any
	if json.Unmarshal(raw, &env) != nil || env == nil {
		return raw
	}
	res, ok := env["result"].(map[string]any)
	if !ok {
		return raw
	}
	tools, ok := res["tools"].([]any)
	if !ok {
		return raw
	}
	filtered := make([]any, 0, len(tools))
	for _, it := range tools {
		if m, ok := it.(map[string]any); ok {
			if name, ok := m["name"].(string); ok && allowed[strings.TrimSpace(name)] {
				filtered = append(filtered, m)
			}
		}
	}
	res["tools"] = filtered
	if b, err := json.Marshal(env); err == nil {
		return b
	}
	return raw
}

func filterJSONToolsList(raw []byte, allowed map[string]bool) []byte {
	s := skipWS(raw, 0)
	if s < len(raw) && raw[s] == '[' {
		var items []json.RawMessage
		if json.Unmarshal(raw[s:], &items) == nil {
			out := make([][]byte, len(items))
			for i, it := range items {
				out[i] = filterJSONToolsList(it, allowed)
			}
			return append(append([]byte{'['}, bytes.Join(out, []byte{','})...), ']')
		}
		return raw
	}
	resS, _, _, _, resHits := findField(raw, s, "result", false)
	if resHits > 1 {
		return filterJSONToolsListCanonical(raw, allowed)
	}
	arrS, _, _, _, arrHits := findField(raw, resS, "tools", false)
	if arrHits > 1 {
		return filterJSONToolsListCanonical(raw, allowed)
	}
	if arrS < 0 || arrS >= len(raw) || raw[arrS] != '[' {
		return raw
	}
	out, kept := append(make([]byte, 0, arrS+512), raw[:arrS+1]...), 0
	for i := skipWS(raw, arrS+1); i < len(raw); i = skipWS(raw, i) {
		if raw[i] == ']' {
			return append(append(out, ']'), raw[i+1:]...)
		}
		if raw[i] != '{' {
			// Skip non-object elements (e.g. null) rather than aborting and leaking unfiltered tools.
			next := skipVal(raw, i)
			if next < 0 {
				return filterJSONToolsListCanonical(raw, allowed)
			}
			if i = skipWS(raw, next); i < len(raw) && raw[i] == ',' {
				i++
			}
			continue
		}
		ns, ne, end, _, _ := findField(raw, i, "name", false)
		if end < 0 {
			return filterJSONToolsListCanonical(raw, allowed)
		}
		if ns >= 0 && raw[ns] == '"' && allowed[string(bytes.TrimSpace(unq(raw[ns:ne])))] {
			out = append(append(out, runtime.If(kept > 0, ",", "")...), raw[i:end+1]...)
			kept++
		}
		if i = skipWS(raw, end+1); i < len(raw) && raw[i] == ',' {
			i++
		}
	}
	return filterJSONToolsListCanonical(raw, allowed)
}

func filterStdioResponseByIDs(raw []byte, allowed map[string]bool, takeID func(string) bool) []byte {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return raw
	}
	if t[0] == '[' {
		var items []json.RawMessage
		if json.Unmarshal(t, &items) != nil {
			return raw
		}
		changed := false
		out := make([][]byte, len(items))
		for i, it := range items {
			out[i] = it
			var r struct{ ID json.RawMessage }
			if json.Unmarshal(it, &r) == nil {
				if id := normJSONRPCID(r.ID); id != "" && takeID(id) {
					out[i] = filterJSONToolsList(it, allowed)
					changed = true
				}
			}
		}
		if !changed {
			return raw
		}
		return append(append([]byte{'['}, bytes.Join(out, []byte{','})...), ']')
	}
	if t[0] == '{' {
		var r struct{ ID json.RawMessage }
		if json.Unmarshal(t, &r) == nil {
			if id := normJSONRPCID(r.ID); id != "" && takeID(id) {
				return filterJSONToolsList(t, allowed)
			}
		}
	}
	return raw
}

func RunMCPFilterStdioSubcommand(args []string) int {
	fs := flag.NewFlagSet("mcp-filter", flag.ContinueOnError)
	allowCSV := fs.String("allow", "", "allowed MCP tools")
	if fs.Parse(args) != nil || len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "usage: agent-bridge mcp-filter --allow=t1,t2 -- <cmd> [args...]")
		return 2
	}
	allowed, enforce := parseAllowedTools(strings.Split(*allowCSV, ","))
	cmd := exec.CommandContext(context.Background(), fs.Args()[0], fs.Args()[1:]...)
	cmd.Stderr = os.Stderr
	childIn, e1 := cmd.StdinPipe()
	childOut, e2 := cmd.StdoutPipe()
	if e1 != nil || e2 != nil || cmd.Start() != nil {
		return 1
	}
	var outMu, listMu sync.Mutex
	listIDs := map[string]bool{}
	takeListID := func(id string) bool {
		listMu.Lock()
		defer listMu.Unlock()
		if listIDs[id] {
			delete(listIDs, id)
			return true
		}
		return false
	}
	hasListIDs := func() bool {
		listMu.Lock()
		n := len(listIDs)
		listMu.Unlock()
		return n > 0
	}
	var wg sync.WaitGroup
	write := func(b []byte) {
		outMu.Lock()
		_, _ = os.Stdout.Write(append(append([]byte(nil), b...), '\n'))
		outMu.Unlock()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = runtime.ReadLinesUnlimited(childOut, 8<<20, func(raw []byte, over bool) {
			if over {
				write(rpcErr(nil, -32603, "MCP response exceeded 8MB filter limit"))
				return
			}
			if enforce && hasListIDs() {
				raw = filterStdioResponseByIDs(raw, allowed, takeListID)
			}
			write(raw)
		})
	}()
	_ = runtime.ReadLinesUnlimited(os.Stdin, 8<<20, func(raw []byte, over bool) {
		if over {
			write(rpcErr(nil, -32600, "JSON-RPC request exceeded 8MB filter limit"))
			return
		}
		if enforce {
			if ids, _, rej := inspectMCPRequest(raw, allowed); rej != nil {
				write(rej)
				return
			} else if len(ids) > 0 {
				listMu.Lock()
				for _, id := range ids {
					listIDs[id] = true
				}
				listMu.Unlock()
			}
		}
		_, _ = childIn.Write(append(append([]byte(nil), raw...), '\n'))
	})
	_ = childIn.Close()
	wg.Wait()
	return runtime.If(cmd.Wait() != nil, 1, 0)
}
