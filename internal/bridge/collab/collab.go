package collab

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

type (
	Client struct {
		platformURL, bridgeToken, atespace, callerTask, teamID, callerAgentID, callerAgentName, sessionID, parentRunID, traceID, workspaceDir string
		swarmID, swarmMember                                                                                                                  string
		callDepth                                                                                                                             int
		allowedSet                                                                                                                            map[string]bool
		httpClient, probeClient                                                                                                               *http.Client
		pollInterval                                                                                                                          time.Duration
	}
	CallArgs struct {
		TargetAgentID      string   `json:"target_agent_id,omitempty"`
		TargetTemplate     string   `json:"target_template,omitempty"`
		TaskName           string   `json:"task_name,omitempty"`
		WorkspaceName      string   `json:"workspace_name,omitempty"`
		WorkspacePath      string   `json:"workspace_path,omitempty"`
		Prompt             string   `json:"prompt"`
		InputArtifacts     []string `json:"input_artifacts,omitempty"`
		TimeoutSeconds     int      `json:"timeout_seconds,omitempty"`
		IdleTimeoutSeconds int      `json:"idle_timeout_seconds,omitempty"`
		Async              bool     `json:"async,omitempty"`
	}
	BoardPostArgs struct {
		To        string   `json:"to,omitempty"`
		Content   string   `json:"content"`
		Artifacts []string `json:"artifacts,omitempty"`
	}
	FetchArtifactArgs struct {
		ArtifactKey string `json:"artifact_key"`
		SaveTo      string `json:"save_to,omitempty"`
	}
	probeResp struct {
		RunID           string `json:"run_id"`
		Status          string `json:"status"`
		TargetAgentName string `json:"target_agent_name,omitempty"`
		WorkerTask      string `json:"worker_task"`
		IdleSeconds     int64  `json:"idle_seconds"`
		ElapsedSeconds  int64  `json:"elapsed_seconds"`
		LastStep        string `json:"last_step"`
		Error           string `json:"error"`
	}
	mcpRPCError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	mcpRequest struct {
		JSONRPC, Method string
		ID, Params      json.RawMessage
	}
	mcpResponse struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result,omitempty"`
		Error   *mcpRPCError    `json:"error,omitempty"`
	}
)

const (
	collabToolsJSON = `[{"name":"hub_list_agents","description":"Discover available specialist runtime templates (kind='template') and online instances (kind='online_task').","inputSchema":{"type":"object","properties":{}}},{"name":"hub_call_agent","description":"Delegate a subtask to a specialist template (target_template, auto-spawns a sub-sandbox) or an existing online task (task_name).","inputSchema":{"type":"object","required":["prompt"],"properties":{"target_template":{"type":"string","description":"Template ID from hub_list_agents where kind='template' (e.g. 'opencode', 'omp', 'pi'). Auto-spawns a dedicated sub-sandbox."},"task_name":{"type":"string","description":"Existing task name from hub_list_agents where kind='online_task', OR an optional short slug alias when combined with target_template."},"workspace_name":{"type":"string","description":"Optional AX workspace name override."},"workspace_path":{"type":"string","description":"Optional workspace mount path override."},"prompt":{"type":"string","description":"Self-contained task instruction for the delegated agent."},"input_artifacts":{"type":"array","items":{"type":"string"},"description":"Optional artifact keys to download into /workspace/inputs/ before execution."},"idle_timeout_seconds":{"type":"integer","description":"Max idle seconds without activity before timeout (default 180, max 600)."},"async":{"type":"boolean","description":"Dispatch asynchronously and return run_id immediately (poll with hub_check_run) for parallel delegation."}}}},{"name":"hub_check_run","description":"Probe status and result of an async sub-agent run.","inputSchema":{"type":"object","required":["run_id"],"properties":{"run_id":{"type":"string","description":"The run_id returned by an async hub_call_agent call."}}}},{"name":"hub_fetch_artifact","description":"Download an artifact produced by another agent into /workspace/inputs/ so you can inspect or reuse it without rewriting.","inputSchema":{"type":"object","required":["artifact_key"],"properties":{"artifact_key":{"type":"string","description":"Artifact object key returned by a sub-agent or Team Board (e.g. default/sub-agent/report.md)."},"save_to":{"type":"string","description":"Optional relative filename under /workspace/inputs/."}}}},{"name":"hub_board_post","description":"Post a note or handoff summary to the Team Board.","inputSchema":{"type":"object","required":["content"],"properties":{"to":{"type":"string","description":"Optional recipient name or 'all'."},"content":{"type":"string","description":"Message body to post on the Team Board."},"artifacts":{"type":"array","items":{"type":"string"},"description":"Optional artifact keys or paths to attach."}}}},{"name":"hub_board_read","description":"Read recent messages from the Team Board.","inputSchema":{"type":"object","properties":{"limit":{"type":"integer","description":"Max recent messages to return (default 20)."}}}}]`
	SystemHint      = "You are connected to AX Agent Hub Dynamic Collaboration (MCP server \"ax-hub\"). Tools: hub_list_agents, hub_call_agent, hub_check_run, hub_fetch_artifact, hub_board_post, hub_board_read. Discover agents with hub_list_agents, then call hub_call_agent using target_template for kind='template' (auto-spawns sub-sandbox; task_name optional alias) or task_name for kind='online_task' (use async=true + hub_check_run for parallel work, pass input_artifacts for /workspace/inputs/). Use hub_fetch_artifact to inspect sub-agent artifacts in /workspace/inputs/ instead of rewriting them; only write final consolidated deliverables to /workspace/outputs/."
)

var (
	cachedToolDefs []map[string]any
	cliSubcommands = map[string]string{"list": "hub_list_agents", "call": "hub_call_agent", "check": "hub_check_run", "fetch": "hub_fetch_artifact", "board-post": "hub_board_post", "board-read": "hub_board_read"}
)

func init() { _ = json.Unmarshal([]byte(collabToolsJSON), &cachedToolDefs) }
func NewClient(cfg bridgecfg.Config) *Client {
	return &Client{
		strings.TrimRight(cfg.PlatformURL, "/"), cfg.BridgeToken, cfg.Atespace, cfg.TaskName, cfg.Collab.TeamID,
		cfg.Collab.CallerAgentID, cfg.Collab.CallerAgentName, cfg.Collab.SessionID, cfg.Collab.ParentRunID, cfg.Collab.TraceID,
		cmp.Or(strings.TrimSpace(cfg.WorkspaceDir), "/workspace"),
		cfg.Collab.SwarmID, cfg.Collab.SwarmMember,
		cfg.Collab.CallDepth, cfg.Collab.AllowedSet, &http.Client{Timeout: 120 * time.Second}, &http.Client{Timeout: 35 * time.Second}, 0,
	}
}
func (c *Client) doJSON(ctx context.Context, cli *http.Client, method, path string, body any) (string, error) {
	var raw []byte
	hdr := map[string]string{"X-Bridge-Token": c.bridgeToken}
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return "", err
		}
		hdr["Content-Type"] = "application/json"
	}
	data, code, err := runtime.ReadHTTP(ctx, cmp.Or(cli, c.httpClient), method, c.platformURL+path, hdr, raw, 512*1024)
	if err != nil {
		return "", err
	}
	if code/100 != 2 {
		return "", fmt.Errorf("HTTP %d: %s", code, strings.TrimSpace(string(data)))
	}
	return string(data), nil
}
func (c *Client) callerMeta(ctx context.Context) (string, string, string) {
	cc, p := runtime.CollabFrom(ctx), runtime.RuntimeProfileFrom(ctx)
	var pt, pi, pn string
	if p != nil {
		pt, pi, pn = strings.TrimSpace(p.TeamID), strings.TrimSpace(p.ProfileID), strings.TrimSpace(p.AgentName)
	}
	return cmp.Or(cc.TeamID, pt, c.teamID), cmp.Or(cc.CallerAgentID, pi, c.callerAgentID), cmp.Or(cc.CallerAgentName, pn, c.callerAgentName)
}
func (c *Client) ListAgents(ctx context.Context) (string, error) {
	team, id, _ := c.callerMeta(ctx)
	q := url.Values{"caller": {c.callerTask}, "atespace": {c.atespace}}
	for k, v := range map[string]string{
		"team":          team,
		"caller_agent":  id,
		"session_id":    c.sessionID,
		"parent_run_id": cmp.Or(runtime.ParentRunIDFrom(ctx), c.parentRunID),
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return c.doJSON(ctx, c.httpClient, http.MethodGet, "/internal/collab/agents?"+q.Encode(), nil)
}
func (c *Client) ProbeRun(ctx context.Context, runID string) (string, error) {
	if id := strings.TrimSpace(runID); id == "" {
		return "", fmt.Errorf("run_id is required")
	} else {
		return c.doJSON(ctx, c.probeClient, http.MethodGet, "/internal/collab/runs/"+url.PathEscape(id), nil)
	}
}
func (c *Client) CallAgent(ctx context.Context, args CallArgs) (string, error) {
	tid, tn, tpl := strings.TrimSpace(args.TargetAgentID), strings.TrimSpace(args.TaskName), strings.TrimSpace(args.TargetTemplate)
	if prof := runtime.RuntimeProfileFrom(ctx); prof != nil && len(prof.CallableAgents) > 0 {
		ok := false
		for _, ca := range prof.CallableAgents {
			ok = ok || (tid != "" && strings.EqualFold(strings.TrimSpace(ca.AgentID), tid)) || (tn != "" && strings.EqualFold(strings.TrimSpace(ca.TaskName), tn))
		}
		if !ok {
			return "", fmt.Errorf("agent %q is not in authorized callable_agents", cmp.Or(tid, tn, tpl))
		}
	} else if len(c.allowedSet) > 0 && !((tid != "" && c.allowedSet[strings.ToLower(tid)]) || (tn != "" && c.allowedSet[strings.ToLower(tn)]) || (tpl != "" && c.allowedSet[strings.ToLower(tpl)])) {
		return "", fmt.Errorf("agent %q is not in authorized collab allowlist", cmp.Or(tid, tn, tpl))
	}
	idle := cmp.Or(args.IdleTimeoutSeconds, args.TimeoutSeconds)
	idle = runtime.If(idle > 0 && idle <= 600, idle, 180)
	team, cid, cname := c.callerMeta(ctx)
	raw, err := c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/collab/call", map[string]any{
		"caller_task": c.callerTask, "caller_session_id": c.sessionID, "caller_agent_id": cid, "caller_agent_name": cname, "atespace": c.atespace, "team_id": team,
		"parent_run_id": cmp.Or(runtime.ParentRunIDFrom(ctx), c.parentRunID), "trace_id": cmp.Or(runtime.TraceIDFrom(ctx), c.traceID),
		"call_depth": cmp.Or(runtime.CollabFrom(ctx).CallDepth, c.callDepth), "target_agent_id": tid, "target_template": tpl, "task_name": tn,
		"workspace_name": strings.TrimSpace(args.WorkspaceName), "workspace_path": strings.TrimSpace(args.WorkspacePath), "prompt": args.Prompt,
		"input_artifacts": args.InputArtifacts, "timeout_seconds": idle, "idle_timeout_seconds": idle, "async": true,
	})
	var ir probeResp
	if err != nil || json.Unmarshal([]byte(raw), &ir) != nil || ir.RunID == "" || ir.Status != "running" || args.Async {
		return raw, err
	}
	wait, probePath, errs := cmp.Or(c.pollInterval, time.Second), fmt.Sprintf("/internal/collab/runs/%s?wait=1&timeout=%d", url.PathEscape(ir.RunID), min(25, idle)), 0
	for ctx.Err() == nil {
		start := time.Now()
		probeRaw, perr := c.doJSON(ctx, c.probeClient, http.MethodGet, probePath, nil)
		if perr != nil {
			if errs++; errs >= 15 {
				return "", fmt.Errorf("probe sub-agent run %s failed: %w", ir.RunID, perr)
			}
		} else {
			errs = 0
			var pr probeResp
			if json.Unmarshal([]byte(probeRaw), &pr) == nil {
				lbl := cmp.Or(strings.TrimSpace(pr.TargetAgentName), strings.TrimSpace(pr.WorkerTask))
				switch pr.Status {
				case "completed":
					return probeRaw, nil
				case "canceled":
					return "", fmt.Errorf("sub-agent %s was canceled (run_id=%s)", lbl, pr.RunID)
				case "failed":
					return "", fmt.Errorf("sub-agent %s failed (run_id=%s): %s", lbl, pr.RunID, cmp.Or(strings.TrimSpace(pr.Error), "failed"))
				default:
					if pr.IdleSeconds >= int64(idle) {
						return "", fmt.Errorf("sub-agent %s idle for %ds (limit %ds, last_step=%s, run_id=%s); results post to Team Board", lbl, pr.IdleSeconds, idle, pr.LastStep, pr.RunID)
					}
					if pr.ElapsedSeconds >= 1800 {
						return "", fmt.Errorf("sub-agent %s max duration 1800s (run_id=%s)", lbl, pr.RunID)
					}
				}
			}
		}
		if perr != nil || time.Since(start) < 200*time.Millisecond {
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
	}
	return "", ctx.Err()
}
func (c *Client) BoardPost(ctx context.Context, args BoardPostArgs) (string, error) {
	team, id, name := c.callerMeta(ctx)
	return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/collab/board", map[string]any{
		"team_id": team, "from": cmp.Or(name, id, c.callerTask), "to": strings.TrimSpace(args.To), "kind": "note", "content": args.Content, "artifacts": args.Artifacts,
	})
}
func (c *Client) BoardRead(ctx context.Context, limit int) (string, error) {
	team, _, _ := c.callerMeta(ctx)
	q := url.Values{}
	for k, v := range map[string]string{"team": team, "limit": runtime.If(limit > 0, fmt.Sprint(limit), "")} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return c.doJSON(ctx, c.httpClient, http.MethodGet, "/internal/collab/board?"+q.Encode(), nil)
}
func (c *Client) FetchArtifact(ctx context.Context, args FetchArtifactArgs) (string, error) {
	key := strings.TrimSpace(args.ArtifactKey)
	if key == "" || strings.Contains(key, "..") {
		return "", fmt.Errorf("valid artifact_key is required")
	}
	if ns := strings.TrimSpace(c.atespace); ns != "" && !strings.HasPrefix(key, ns+"/") && !strings.HasPrefix(key, "tasks/"+ns+"/") {
		return "", fmt.Errorf("artifact %q is outside tenant %q", key, ns)
	}
	inDir := filepath.Join(filepath.Clean(cmp.Or(strings.TrimSpace(c.workspaceDir), "/workspace")), "inputs")
	if err := os.MkdirAll(inDir, 0o750); err != nil {
		return "", fmt.Errorf("prepare inputs dir: %w", err)
	}
	rel := strings.TrimSpace(args.SaveTo)
	if rel == "" {
		rel = filepath.Base(key)
	}
	if filepath.IsAbs(rel) || rel == "." || rel == "/" || rel == ".." {
		return "", fmt.Errorf("invalid save_to %q: must be relative to /workspace/inputs", rel)
	}
	dst := filepath.Clean(filepath.Join(inDir, rel))
	sep := string(os.PathSeparator)
	if dst == inDir || !strings.HasPrefix(dst, inDir+sep) {
		return "", fmt.Errorf("save_to %q escapes /workspace/inputs", rel)
	}
	data, code, err := runtime.ReadHTTP(ctx, c.httpClient, http.MethodGet, c.platformURL+"/internal/bridge/artifact?key="+url.QueryEscape(key), map[string]string{"X-Bridge-Token": c.bridgeToken}, nil, 32<<20)
	if err != nil {
		return "", fmt.Errorf("download artifact: %w", err)
	}
	if code/100 != 2 {
		return "", fmt.Errorf("download artifact HTTP %d: %s", code, strings.TrimSpace(string(data)))
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return "", fmt.Errorf("prepare artifact parent dir: %w", err)
	}
	resolvedIn, errIn := filepath.EvalSymlinks(inDir)
	resolvedParent, errPar := filepath.EvalSymlinks(filepath.Dir(dst))
	if errIn != nil || errPar != nil || (resolvedParent != resolvedIn && !strings.HasPrefix(resolvedParent, resolvedIn+sep)) {
		return "", fmt.Errorf("save_to %q symlink escapes /workspace/inputs", rel)
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", fmt.Errorf("write artifact: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("finalize artifact: %w", err)
	}
	res := map[string]any{"artifact_key": key, "saved_path": dst, "size": len(data)}
	if utf8.Valid(data) {
		const maxPreview = 4096
		if len(data) <= maxPreview {
			res["preview"] = string(data)
		} else {
			cut := maxPreview
			for cut > 0 && !utf8.RuneStart(data[cut]) {
				cut--
			}
			res["preview"] = string(data[:cut]) + "\n...(truncated, read full file at saved_path)"
		}
	}
	raw, _ := json.Marshal(res)
	return string(raw), nil
}
func (c *Client) ExecuteTool(ctx context.Context, name string, rawArgs []byte) (string, error) {
	if strings.HasPrefix(name, "swarm_") {
		return c.executeSwarmTool(ctx, name, rawArgs)
	}
	switch name {
	case "hub_list_agents":
		return c.ListAgents(ctx)
	case "hub_call_agent":
		var a CallArgs
		if err := json.Unmarshal(rawArgs, &a); err != nil || strings.TrimSpace(a.Prompt) == "" || cmp.Or(strings.TrimSpace(a.TargetAgentID), strings.TrimSpace(a.TargetTemplate), strings.TrimSpace(a.TaskName)) == "" {
			return "", fmt.Errorf("invalid hub_call_agent args: prompt and target required (%w)", err)
		}
		return c.CallAgent(ctx, a)
	case "hub_fetch_artifact":
		var a FetchArtifactArgs
		if err := json.Unmarshal(rawArgs, &a); err != nil || strings.TrimSpace(a.ArtifactKey) == "" {
			return "", fmt.Errorf("artifact_key is required for hub_fetch_artifact (%w)", err)
		}
		return c.FetchArtifact(ctx, a)
	case "hub_board_post":
		var a BoardPostArgs
		if err := json.Unmarshal(rawArgs, &a); err != nil || strings.TrimSpace(a.Content) == "" {
			return "", fmt.Errorf("content is required for hub_board_post (%w)", err)
		}
		return c.BoardPost(ctx, a)
	case "hub_board_read":
		var a struct{ Limit int }
		_ = json.Unmarshal(rawArgs, &a)
		return c.BoardRead(ctx, a.Limit)
	case "hub_check_run":
		var a struct {
			RunID string `json:"run_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid hub_check_run args: %w", err)
		}
		return c.ProbeRun(ctx, a.RunID)
	}
	return "", fmt.Errorf("unknown collaboration tool: %s", name)
}
func ToolDefs() []map[string]any { return cachedToolDefs }
func OpenAIToolsSchema() []map[string]any {
	out := make([]map[string]any, len(cachedToolDefs))
	for i, d := range cachedToolDefs {
		out[i] = map[string]any{"type": "function", "function": map[string]any{"name": d["name"], "description": d["description"], "parameters": d["inputSchema"]}}
	}
	return out
}
func RunMCPServer(in io.Reader, out io.Writer, client *Client) error {
	enc := json.NewEncoder(out)
	var outMu sync.Mutex
	var wg sync.WaitGroup
	write := func(resp mcpResponse) { outMu.Lock(); _ = enc.Encode(resp); outMu.Unlock() }
	err := runtime.ReadLinesUnlimited(in, 4<<20, func(raw []byte, over bool) {
		var req mcpRequest
		if over || json.Unmarshal(raw, &req) != nil || len(req.ID) == 0 || string(req.ID) == "null" {
			return
		}
		if req.Method == "tools/call" {
			wg.Add(1)
			go func() { defer wg.Done(); write(handleMCPRequest(context.Background(), req, client)) }()
			return
		}
		write(handleMCPRequest(context.Background(), req, client))
	})
	wg.Wait()
	return err
}
func handleMCPRequest(ctx context.Context, req mcpRequest, client *Client) mcpResponse {
	switch req.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		_ = json.Unmarshal(req.Params, &p)
		return mcpResponse{"2.0", req.ID, map[string]any{"protocolVersion": cmp.Or(p.ProtocolVersion, "2024-11-05"), "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "ax-hub", "version": "1.0.0"}}, nil}
	case "ping":
		return mcpResponse{"2.0", req.ID, map[string]any{}, nil}
	case "tools/list":
		defs := ToolDefs()
		if client != nil && client.IsSwarmMode(ctx) {
			defs = SwarmToolDefs()
		}
		return mcpResponse{"2.0", req.ID, map[string]any{"tools": defs}, nil}
	case "tools/call":
		var p struct {
			Name      string
			Arguments json.RawMessage
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return mcpResponse{"2.0", req.ID, nil, &mcpRPCError{-32602, "invalid params: " + err.Error()}}
		}
		text, err := client.ExecuteTool(ctx, p.Name, []byte(cmp.Or(string(p.Arguments), "{}")))
		return mcpResponse{"2.0", req.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": runtime.If(err != nil, "ERROR: "+fmt.Sprint(err), text)}}, "isError": err != nil}, nil}
	}
	return mcpResponse{"2.0", req.ID, nil, &mcpRPCError{-32601, "method not found: " + req.Method}}
}
func RunCLI(args []string, cfg bridgecfg.Config) int {
	if len(args) == 0 || cliSubcommands[args[0]] == "" {
		fmt.Fprintln(os.Stderr, "usage: collab <list|call|check|fetch|board-post|board-read> [json-args]")
		return 2
	}
	raw := "{}"
	if len(args) >= 2 {
		raw = args[1]
	}
	if out, err := NewClient(cfg).ExecuteTool(context.Background(), cliSubcommands[args[0]], []byte(raw)); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	} else {
		fmt.Println(out)
		return 0
	}
}
