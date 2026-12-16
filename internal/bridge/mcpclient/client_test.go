package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type rpcReq struct {
	ID     json.RawMessage
	Method string
	Params map[string]any
}

func rpcOK(id json.RawMessage, res any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": res}
}
func stdRes(method, tool, text string) (any, bool) {
	v, ok := map[string]any{"initialize": map[string]any{}, "tools/list": map[string]any{"tools": []map[string]any{{"name": tool, "description": tool}}}, "tools/call": map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": false}}[method]
	return v, ok
}
func srvHTTP(t *testing.T, fn http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(fn)
	t.Cleanup(s.Close)
	return s
}
func TestParseServersAndMakeUniqueToolName(t *testing.T) {
	srvs, m := ParseServersFromJSON(`{"mcpServers":{"http-srv":{"url":"https://mcp.example.com/rpc","headers":{"X-Key":"abc"},"allowed_tools":["search"]},"sse-srv":{"transport":"sse","endpoint":"https://mcp.example.com/sse"},"stdio-srv":{"command":"npx","args":["-y","demo"],"env":{"FOO":"bar"}}}}`), map[string]protocol.BridgeRuntimeMCPServer{}
	for _, s := range srvs {
		m[s.Slug] = s
	}
	used, a, b := map[string]bool{}, strings.Repeat("a", 40), strings.Repeat("b", 40)
	if n1, n2 := makeUniqueToolName(a, b, used), makeUniqueToolName(a, b, used); len(srvs) != 3 || m["http-srv"].Transport != "http" || m["http-srv"].Headers["X-Key"] != "abc" || len(m["http-srv"].AllowedTools) != 1 || m["sse-srv"].Transport != "sse" || m["sse-srv"].Endpoint != "https://mcp.example.com/sse" || m["stdio-srv"].Transport != "stdio" || m["stdio-srv"].Command != "npx" || m["stdio-srv"].Env["FOO"] != "bar" || len(n1) > 64 || len(n2) > 64 || n1 == n2 || !strings.HasSuffix(n2, "_2") {
		t.Fatalf("parse/unique failed: srvs=%+v n1=%q n2=%q", srvs, n1, n2)
	}
}
func TestHTTPMCPStreamableSSEResponseAllowlistAndDenyAll(t *testing.T) {
	var seenSID string
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		var rpc rpcReq
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		switch rpc.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sid-xyz")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rpcOK(rpc.ID, map[string]any{}))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			seenSID = r.Header.Get("Mcp-Session-Id")
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[{\"name\":\"echo\",\"description\":\"Echo\"},{\"name\":\"drop_all\",\"description\":\"Forbidden\"}]}}\n\n", rpc.ID)
		case "tools/call":
			w.Header().Set("Content-Type", "application/json")
			args, _ := rpc.Params["arguments"].(map[string]any)
			fail := args["fail"] == true
			txt := map[bool]string{false: fmt.Sprintf("echo:%v", args["msg"]), true: "boom"}[fail]
			_ = json.NewEncoder(w).Encode(rpcOK(rpc.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": txt}}, "isError": fail}))
		}
	})
	sess := NewTurnSession(context.Background(), t.TempDir(), []protocol.BridgeRuntimeMCPServer{{Slug: "demo", Transport: "http", Endpoint: srv.URL, AllowedTools: []string{"echo"}}})
	defer sess.Close()
	deny := NewTurnSession(context.Background(), t.TempDir(), []protocol.BridgeRuntimeMCPServer{{Slug: "deny", Transport: "http", Endpoint: srv.URL, AllowedTools: []string{"__none__"}}})
	defer deny.Close()
	o1, c1 := sess.Execute(context.Background(), "mcp__demo__echo", `{"msg":"hello"}`)
	o2, c2 := sess.Execute(context.Background(), "mcp__demo__echo", `{"fail":true}`)
	if seenSID != "sid-xyz" || !sess.HasTool("mcp__demo__echo") || sess.HasTool("mcp__demo__drop_all") || c1 != 0 || o1 != "echo:hello" || c2 != 1 || o2 != "boom" || len(deny.OpenAIToolsSchema()) != 0 {
		t.Fatalf("http mcp: sid=%q c1=%d/%q c2=%d/%q deny=%d", seenSID, c1, o1, c2, o2, len(deny.OpenAIToolsSchema()))
	}
}
func TestLegacySSEMCPClient(t *testing.T) {
	sseCh := make(chan string, 8)
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sse" {
			fl := w.(http.Flusher)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: endpoint\ndata: /messages?session=1\n\n")
			fl.Flush()
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-sseCh:
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
					fl.Flush()
				}
			}
		}
		var rpc rpcReq
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		w.WriteHeader(http.StatusAccepted)
		if res, ok := stdRes(rpc.Method, "ping_sse", "sse-pong"); ok && len(rpc.ID) > 0 {
			raw, _ := json.Marshal(rpcOK(rpc.ID, res))
			sseCh <- string(raw)
		}
	})
	sess := NewTurnSession(context.Background(), t.TempDir(), []protocol.BridgeRuntimeMCPServer{{Slug: "legacy", Transport: "sse", Endpoint: srv.URL + "/sse"}})
	defer sess.Close()
	if out, code := sess.Execute(context.Background(), "mcp__legacy__ping_sse", `{}`); !sess.HasTool("mcp__legacy__ping_sse") || code != 0 || out != "sse-pong" {
		t.Fatalf("sse: code=%d out=%q", code, out)
	}
}
func TestHelperStdioMCP(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_STDIO_MCP") != "1" {
		return
	}
	sc, enc := bufio.NewScanner(os.Stdin), json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var rpc rpcReq
		if json.Unmarshal(sc.Bytes(), &rpc) == nil && len(rpc.ID) > 0 {
			if res, ok := stdRes(rpc.Method, "hello_stdio", "hi-from-stdio"); ok {
				_ = enc.Encode(rpcOK(rpc.ID, res))
			}
		}
	}
	os.Exit(0)
}
func TestStdioMCPClient(t *testing.T) {
	exe, _ := os.Executable()
	sess := NewTurnSession(context.Background(), t.TempDir(), []protocol.BridgeRuntimeMCPServer{{Slug: "local", Transport: "stdio", Command: exe, Args: []string{"-test.run=^TestHelperStdioMCP$"}, Env: map[string]string{"GO_WANT_HELPER_STDIO_MCP": "1"}}})
	defer sess.Close()
	if out, code := sess.Execute(context.Background(), "mcp__local__hello_stdio", `{}`); !sess.HasTool("mcp__local__hello_stdio") || code != 0 || out != "hi-from-stdio" {
		t.Fatalf("stdio: code=%d out=%q", code, out)
	}
}
