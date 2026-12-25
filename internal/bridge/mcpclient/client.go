package mcpclient

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	mcpTool struct {
		Name, Description string
		InputSchema       map[string]any
	}
	rpcResp struct {
		ID, Result json.RawMessage
		Error      map[string]any
	}
	poolEntry struct {
		key   string
		conn  *mcpConn
		tools []mcpTool
		last  time.Time
	}
	rpcAppError struct {
		err error
	}
	boundTool struct {
		orig, desc, poolKey, ws string
		schema                  map[string]any
		srv                     protocol.BridgeRuntimeMCPServer
		conn                    *mcpConn
	}
	TurnSession struct {
		unpooled []*mcpConn
		tools    map[string]boundTool
		order    []string
	}
	mcpConn struct {
		kind, endpoint, sid string
		headers             map[string]string
		mu, writeMu         sync.Mutex
		nextID              int64
		pending             map[string]chan rpcResp
		closed              chan struct{}
		closeOnce           sync.Once
		shutdownOnce        sync.Once
		cancel              context.CancelFunc
		respBody            io.ReadCloser
		cmd                 *exec.Cmd
		stdin               io.WriteCloser
	}
)

var (
	mcpPoolMu sync.Mutex
	mcpPool   = map[string]*poolEntry{}
	httpCli   = &http.Client{
		Timeout: 65 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        2048,
			MaxIdleConnsPerHost: 256,
			IdleConnTimeout:     90 * time.Second,
		},
	}
)

func (e *rpcAppError) Error() string { return e.err.Error() }
func (e *rpcAppError) Unwrap() error { return e.err }
func (r rpcResp) unwrap() (json.RawMessage, error) {
	if r.Error != nil {
		return nil, &rpcAppError{fmt.Errorf("RPC error %v: %v", r.Error["code"], r.Error["message"])}
	}
	return r.Result, nil
}
func NewTurnSession(ctx context.Context, workspaceDir string, servers []protocol.BridgeRuntimeMCPServer) *TurnSession {
	sess, slots := &TurnSession{tools: make(map[string]boundTool, len(servers)*2)}, make([]poolEntry, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		key := ""
		if normTransport(srv) == "http" {
			b, _ := json.Marshal(srv.Headers)
			key = workspaceDir + "\x00" + strings.TrimSpace(srv.Endpoint) + "\x00" + string(b)
			hit := false
			runtime.WithLock(&mcpPoolMu, func() {
				if e := mcpPool[key]; e != nil && time.Since(e.last) <= 5*time.Minute {
					e.last, slots[i], hit = time.Now(), *e, true
				}
			})
			if hit {
				continue
			}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := dialMCP(ctx, workspaceDir, srv)
			if err != nil {
				return
			}
			tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			var list struct{ Tools []mcpTool }
			if _, err = conn.rpc(tctx, "initialize", map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "apex-builtin-react", "version": "1.0.0"}}, false); err == nil {
				_, _ = conn.rpc(tctx, "notifications/initialized", map[string]any{}, true)
				if res, e2 := conn.rpc(tctx, "tools/list", map[string]any{}, false); e2 == nil && json.Unmarshal(res, &list) == nil {
					slots[i] = poolEntry{key, conn, list.Tools, time.Now()}
					if key != "" {
						e := slots[i]
						runtime.WithLock(&mcpPoolMu, func() {
							maps.DeleteFunc(mcpPool, func(_ string, v *poolEntry) bool { return time.Since(v.last) > 5*time.Minute || len(mcpPool) >= 512 })
							mcpPool[key] = &e
						})
					}
					return
				}
			}
			_ = conn.Close()
		}()
	}
	wg.Wait()
	used := make(map[string]bool, len(servers)*2)
	for i, srv := range servers {
		r := slots[i]
		if r.conn == nil {
			continue
		}
		slug, allow, added := cmp.Or(sanitizeID(srv.Slug), "server"), map[string]bool{}, 0
		for _, a := range srv.AllowedTools {
			if t := strings.ToLower(strings.TrimSpace(a)); t != "" {
				allow[t] = true
			}
		}
		for _, dt := range r.tools {
			orig := strings.TrimSpace(dt.Name)
			if allow["__none__"] || orig == "" || (len(allow) > 0 && !allow[strings.ToLower(orig)]) {
				continue
			}
			exp, d := makeUniqueToolName(slug, orig, used), strings.TrimSpace(dt.Description)
			schema := map[string]any{"type": "object", "properties": map[string]any{}}
			maps.Copy(schema, dt.InputSchema)
			sess.tools[exp], sess.order, added = boundTool{orig, runtime.If(d != "", "[MCP:"+slug+"] "+d, "MCP tool "+orig+" from server "+slug), r.key, workspaceDir, schema, srv, r.conn}, append(sess.order, exp), added+1
		}
		if r.key == "" && added == 0 {
			_ = r.conn.Close()
		} else if r.key == "" {
			sess.unpooled = append(sess.unpooled, r.conn)
		}
	}
	return sess
}
func (s *TurnSession) Close() {
	if s != nil {
		for _, c := range s.unpooled {
			_ = c.Close()
		}
		s.unpooled = nil
	}
}
func (s *TurnSession) HasTool(name string) bool { return s != nil && s.tools[name].conn != nil }
func (s *TurnSession) OpenAIToolsSchema() []map[string]any {
	if s == nil || len(s.order) == 0 {
		return nil
	}
	out := make([]map[string]any, len(s.order))
	for i, n := range s.order {
		t := s.tools[n]
		out[i] = map[string]any{"type": "function", "function": map[string]any{"name": n, "description": t.desc, "parameters": t.schema}}
	}
	return out
}
func (s *TurnSession) Execute(ctx context.Context, exposedName, rawArgs string) (string, int) {
	if s == nil || s.tools[exposedName].conn == nil {
		return "unknown MCP tool: " + exposedName, 1
	}
	bt, args := s.tools[exposedName], map[string]any{}
	if strings.TrimSpace(rawArgs) != "" && json.Unmarshal([]byte(rawArgs), &args) != nil {
		return "invalid JSON arguments for " + exposedName, 1
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := bt.conn.rpc(cctx, "tools/call", map[string]any{"name": bt.orig, "arguments": args}, false)
	if err != nil {
		var appErr *rpcAppError
		if bt.poolKey != "" && !errors.As(err, &appErr) {
			var cachedTools []mcpTool
			runtime.WithLock(&mcpPoolMu, func() {
				if e := mcpPool[bt.poolKey]; e != nil && e.conn == bt.conn {
					cachedTools = e.tools
					delete(mcpPool, bt.poolKey)
				}
			})
			// Retry once on a fresh pooled HTTP session in case the server restarted or expired Mcp-Session-Id.
			if fresh, derr := dialMCP(cctx, bt.ws, bt.srv); derr == nil {
				if _, ierr := fresh.rpc(cctx, "initialize", map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "apex-builtin-react", "version": "1.0.0"}}, false); ierr == nil {
					_, _ = fresh.rpc(cctx, "notifications/initialized", map[string]any{}, true)
					if retryRes, rerr := fresh.rpc(cctx, "tools/call", map[string]any{"name": bt.orig, "arguments": args}, false); rerr == nil {
						res, err = retryRes, nil
						if len(cachedTools) > 0 {
							runtime.WithLock(&mcpPoolMu, func() {
								mcpPool[bt.poolKey] = &poolEntry{bt.poolKey, fresh, cachedTools, time.Now()}
							})
						}
					} else {
						err = rerr
						_ = fresh.Close()
					}
				} else {
					_ = fresh.Close()
				}
			}
		}
		if err != nil {
			return fmt.Sprintf("MCP tool %s failed: %v", exposedName, err), 1
		}
	}
	var p struct {
		Content []map[string]any
		IsError bool
	}
	out := string(res)
	if json.Unmarshal(res, &p) == nil && len(p.Content) > 0 {
		parts := make([]string, len(p.Content))
		for i, it := range p.Content {
			if t, ok := it["text"].(string); ok {
				parts[i] = t
			} else {
				b, _ := json.Marshal(it)
				parts[i] = string(b)
			}
		}
		out = strings.Join(parts, "\n")
	}
	out = runtime.TruncateToolText(out, 32*1024)
	return runtime.If(p.IsError, out, cmp.Or(out, "(MCP tool succeeded with empty output)")), runtime.If(p.IsError, 1, 0)
}
func ParseServersFromJSON(rawJSON string) []protocol.BridgeRuntimeMCPServer {
	var root, inner map[string]json.RawMessage
	if json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &root) != nil || root == nil {
		return nil
	}
	if json.Unmarshal(root["mcpServers"], &inner) == nil && inner != nil {
		root = inner
	}
	out := make([]protocol.BridgeRuntimeMCPServer, 0, len(root))
	for _, slug := range slices.Sorted(maps.Keys(root)) {
		var e struct {
			Type, Transport, URL, Endpoint, Command string
			Args                                    []string
			Env, Headers                            map[string]string
			AllowedTools                            []string `json:"allowed_tools"`
		}
		if json.Unmarshal(root[slug], &e) != nil {
			continue
		}
		srv := protocol.BridgeRuntimeMCPServer{
			Slug: slug, Transport: cmp.Or(e.Type, e.Transport), Endpoint: cmp.Or(strings.TrimSpace(e.URL), strings.TrimSpace(e.Endpoint)),
			Command: strings.TrimSpace(e.Command), Args: e.Args, Env: e.Env, Headers: e.Headers,
			AllowedTools: slices.DeleteFunc(e.AllowedTools, func(s string) bool { return strings.TrimSpace(s) == "" }),
		}
		if srv.Transport = normTransport(srv); srv.Transport != "" {
			out = append(out, srv)
		}
	}
	return out
}
func normTransport(s protocol.BridgeRuntimeMCPServer) string {
	switch t := strings.ToLower(strings.TrimSpace(s.Transport)); t {
	case "http", "streamable-http", "streamable_http":
		return "http"
	case "sse", "stdio":
		return t
	}
	return cmp.Or(runtime.If(strings.TrimSpace(s.Command) != "", "stdio", ""), runtime.If(strings.TrimSpace(s.Endpoint) != "", "http", ""))
}
func sanitizeID(s string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		return runtime.If((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-', r, '_')
	}, strings.TrimSpace(s)), "_")
}
func makeUniqueToolName(slug, origName string, used map[string]bool) string {
	base := "mcp__" + sanitizeID(slug) + "__" + sanitizeID(origName)
	base, cand := base[:min(len(base), 64)], base[:min(len(base), 64)]
	for i := 2; used[cand]; i++ {
		suf := "_" + strconv.Itoa(i)
		cand = base[:min(len(base), 64-len(suf))] + suf
	}
	used[cand] = true
	return cand
}
func normRPCID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	return runtime.If(s != "" && s != "null", strings.Trim(s, `"`), "")
}
func mergeHeaders(base map[string]string, ct, accept, sid string) map[string]string {
	h := map[string]string{}
	maps.Copy(h, base)
	h["Content-Type"], h["Accept"], h["Mcp-Session-Id"] = ct, accept, sid
	return h
}
func dialMCP(parentCtx context.Context, ws string, srv protocol.BridgeRuntimeMCPServer) (_ *mcpConn, err error) {
	c := &mcpConn{kind: normTransport(srv), endpoint: strings.TrimSpace(srv.Endpoint), headers: srv.Headers, pending: map[string]chan rpcResp{}, closed: make(chan struct{})}
	if c.kind == "http" {
		return c, nil
	}
	pctx, cancel := context.WithCancel(parentCtx)
	defer func() {
		if err != nil {
			cancel()
			_ = c.Close()
		} else {
			c.cancel = cancel
		}
	}()
	if c.kind == "sse" {
		//nolint:bodyclose // SSE stream body is owned by c.respBody and closed in c.Close()
		resp, e := runtime.DoHTTP(pctx, &http.Client{}, http.MethodGet, c.endpoint, mergeHeaders(srv.Headers, "", "text/event-stream", ""), nil)
		if e != nil || resp.StatusCode/100 != 2 {
			if resp != nil {
				_ = resp.Body.Close()
			}
			return nil, fmt.Errorf("SSE connect failed: %w", e)
		}
		c.respBody = resp.Body
		epCh, sent := make(chan string, 1), false
		go func() {
			defer c.closeOnce.Do(func() { close(c.closed) })
			_ = runtime.ScanSSE(resp.Body, func(ev, d []byte) bool {
				if string(ev) == "endpoint" && !sent {
					sent = true
					epCh <- string(d)
				} else {
					c.deliver(d)
				}
				return true
			})
		}()
		select {
		case rel := <-epCh:
			bu, e1 := url.Parse(c.endpoint)
			ru, e2 := url.Parse(strings.TrimSpace(rel))
			if e1 == nil && e2 == nil {
				c.endpoint = bu.ResolveReference(ru).String()
				return c, nil
			}
		case <-c.closed:
		case <-time.After(10 * time.Second):
		case <-parentCtx.Done():
		}
		return nil, fmt.Errorf("SSE endpoint handshake failed")
	}
	if c.kind != "stdio" {
		return nil, fmt.Errorf("unsupported MCP transport %q", srv.Transport)
	}
	cmd := exec.CommandContext(pctx, srv.Command, srv.Args...)
	cmd.Dir, cmd.Env = ws, os.Environ()
	for k, v := range srv.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, e1 := cmd.StdinPipe()
	stdout, e2 := cmd.StdoutPipe()
	if cmp.Or(e1, e2) != nil || cmd.Start() != nil {
		return nil, fmt.Errorf("start stdio MCP %s failed", srv.Slug)
	}
	c.cmd, c.stdin = cmd, stdin
	go func() {
		defer c.closeOnce.Do(func() { close(c.closed) })
		_ = runtime.ReadLinesUnlimited(stdout, 8<<20, func(raw []byte, over bool) {
			if l := bytes.TrimSpace(raw); !over && len(l) > 0 && l[0] == '{' {
				c.deliver(l)
			}
		})
	}()
	return c, nil
}
func (c *mcpConn) deliver(raw []byte) {
	var r rpcResp
	if json.Unmarshal(raw, &r) == nil {
		var ch chan rpcResp
		runtime.WithLock(&c.mu, func() { k := normRPCID(r.ID); ch = c.pending[k]; delete(c.pending, k) })
		if ch != nil {
			ch <- r
		}
	}
}
func (c *mcpConn) rpc(ctx context.Context, method string, params any, notify bool) (json.RawMessage, error) {
	obj, sid, key, ch := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}, "", "", (chan rpcResp)(nil)
	runtime.WithLock(&c.mu, func() {
		sid = c.sid
		if !notify {
			c.nextID++
			obj["id"], key = c.nextID, strconv.FormatInt(c.nextID, 10)
			if c.kind != "http" {
				ch = make(chan rpcResp, 1)
				c.pending[key] = ch
			}
		}
	})
	if ch != nil {
		defer func() { runtime.WithLock(&c.mu, func() { delete(c.pending, key) }) }()
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	if c.kind == "stdio" {
		runtime.WithLock(&c.writeMu, func() { _, err = c.stdin.Write(append(body, '\n')) })
		if err != nil || notify {
			return nil, err
		}
	} else {
		resp, err := runtime.DoHTTP(ctx, httpCli, http.MethodPost, c.endpoint, mergeHeaders(c.headers, "application/json", runtime.If(c.kind == "http", "application/json, text/event-stream", ""), sid), body)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if nsid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); nsid != "" {
			runtime.WithLock(&c.mu, func() { c.sid = nsid })
		}
		if notify {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return nil, nil
		}
		if resp.StatusCode/100 != 2 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		var got *rpcResp
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
			_ = runtime.ScanSSE(resp.Body, func(_, d []byte) bool {
				var r rpcResp
				if json.Unmarshal(d, &r) == nil && (normRPCID(r.ID) == key || len(r.Result) > 0 || r.Error != nil) {
					got = &r
					return normRPCID(r.ID) != key
				}
				return true
			})
		} else if b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20)); err != nil {
			return nil, err
		} else if r := (rpcResp{}); json.Unmarshal(bytes.TrimSpace(b), &r) == nil && (c.kind == "http" || normRPCID(r.ID) == key) {
			got = &r
		}
		if got != nil {
			return got.unwrap()
		}
		if c.kind == "http" {
			return nil, fmt.Errorf("no valid JSON-RPC response")
		}
	}
	select {
	case r := <-ch:
		return r.unwrap()
	case <-c.closed:
		return nil, fmt.Errorf("%s MCP closed", c.kind)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (c *mcpConn) Close() error {
	c.shutdownOnce.Do(func() {
		for _, cl := range []io.Closer{c.stdin, c.respBody} {
			if cl != nil {
				_ = cl.Close()
			}
		}
		if c.cancel != nil {
			c.cancel()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			// Wait for the stdout reader goroutine to drain before cmd.Wait() closes StdoutPipe.
			t := time.AfterFunc(2*time.Second, func() { _ = c.cmd.Process.Kill() })
			<-c.closed
			_ = c.cmd.Wait()
			t.Stop()
		}
		c.closeOnce.Do(func() { close(c.closed) })
	})
	return nil
}
