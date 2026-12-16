//go:build e2e

package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"
)

type (
	M         = map[string]any
	e2eClient struct {
		t          *testing.T
		baseURL    string
		http       *http.Client
		defaultMod string
	}
)

func newE2EClient(t *testing.T) *e2eClient {
	t.Helper()
	pass := os.Getenv("APEX_E2E_PASSWORD")
	if pass == "" {
		t.Skip("APEX_E2E_PASSWORD is required to run live E2E tests")
	}
	jar, _ := cookiejar.New(nil)
	c := &e2eClient{t: t, baseURL: cmp.Or(strings.TrimRight(strings.TrimSpace(os.Getenv("APEX_E2E_URL")), "/"), "http://127.0.0.1:30080"), http: &http.Client{Jar: jar, Timeout: 120 * time.Second}}
	c.mustJSON("POST", "/api/v1/auth/login", M{"username": cmp.Or(strings.TrimSpace(os.Getenv("APEX_E2E_USER")), "admin"), "password": pass}, nil, 200)
	if st, body := c.doJSON("GET", "/api/v1/models", nil, nil); st == 200 {
		var res struct {
			Models []struct {
				ID        string
				IsDefault bool `json:"is_default"`
			}
		}
		if json.Unmarshal(body, &res) == nil && len(res.Models) > 0 {
			c.defaultMod = res.Models[0].ID
			for _, m := range res.Models {
				if m.IsDefault {
					c.defaultMod = m.ID
					break
				}
			}
		}
	}
	return c
}

func (c *e2eClient) doJSON(method, path string, payload any, headers map[string]string) (int, []byte) {
	c.t.Helper()
	var rdr io.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.baseURL+path, rdr)
	if err != nil {
		c.t.Fatalf("new req %s %s: %v", method, path, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("http %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func (c *e2eClient) mustJSON(method, path string, payload any, headers map[string]string, want int) []byte {
	c.t.Helper()
	st, body := c.doJSON(method, path, payload, headers)
	if st != want {
		c.t.Fatalf("%s %s: HTTP %d (want %d) body=%s", method, path, st, want, body)
	}
	return body
}

func (c *e2eClient) mustHave(method, path string, payload any, headers map[string]string, want int, subs ...string) []byte {
	c.t.Helper()
	body := c.mustJSON(method, path, payload, headers, want)
	for _, s := range subs {
		if !strings.Contains(string(body), s) {
			c.t.Fatalf("%s %s missing %q in %s", method, path, s, body)
		}
	}
	return body
}

func (c *e2eClient) createID(path string, payload any, delPrefix string) (string, []byte) {
	c.t.Helper()
	body := c.mustJSON("POST", path, payload, nil, 200)
	var obj struct{ ID string }
	_ = json.Unmarshal(body, &obj)
	if obj.ID != "" && delPrefix != "" {
		c.t.Cleanup(func() { c.doJSON("DELETE", delPrefix+obj.ID, nil, nil) })
	}
	return obj.ID, body
}

func (c *e2eClient) poll(timeout, step time.Duration, desc string, check func() bool) {
	c.t.Helper()
	for dl := time.Now().Add(timeout); time.Now().Before(dl); time.Sleep(step) {
		if check() {
			return
		}
	}
	c.t.Fatalf("timed out after %s waiting for %s", timeout, desc)
}

func (c *e2eClient) waitTaskBridgeOnline(task string, timeout time.Duration) {
	c.poll(timeout, time.Second, "bridge "+task, func() bool {
		st, body := c.doJSON("GET", "/api/v1/tasks/"+task, nil, nil)
		var info struct{ Bridge struct{ Online bool } }
		return st == 200 && json.Unmarshal(body, &info) == nil && info.Bridge.Online
	})
}

func (c *e2eClient) waitWorkspaceReady(ws string, timeout time.Duration) {
	c.poll(timeout, time.Second, "workspace "+ws, func() bool {
		st, body := c.doJSON("GET", "/api/v1/workspaces", nil, nil)
		var res struct {
			Workspaces []struct {
				Name, Phase string
				Metadata    struct{ Name string }
				Status      struct {
					Phase      string
					Conditions []struct{ Type, Status string }
				}
			}
		}
		if st != 200 || json.Unmarshal(body, &res) != nil {
			return false
		}
		for _, w := range res.Workspaces {
			if cmp.Or(w.Metadata.Name, w.Name) != ws {
				continue
			}
			p := strings.ToLower(cmp.Or(w.Status.Phase, w.Phase))
			if strings.Contains(p, "ready") || strings.Contains(p, "succeed") || p == "active" {
				return true
			}
			for _, cond := range w.Status.Conditions {
				if strings.EqualFold(cond.Type, "Ready") && strings.EqualFold(cond.Status, "True") {
					return true
				}
			}
			if strings.Contains(p, "fail") || strings.Contains(p, "error") {
				c.t.Fatalf("workspace %s failed: %s", ws, body)
			}
		}
		return false
	})
}

func uniqueSuffix() string         { return fmt.Sprintf("%d", time.Now().UnixNano()%1000000) }
func decode[T any](b []byte) (v T) { _ = json.Unmarshal(b, &v); return v }

func TestE2E_01_AuthAPIKeyAndSkillSlugs(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	c.mustHave("GET", "/api/v1/auth/me", nil, nil, 200, `"username"`)

	_, b1 := c.createID("/api/v1/skills", M{"name": "e2e-kb-rule-" + suf, "description": "ASCII skill test", "content": "Always start answers with [ASCII-RULE]."}, "/api/v1/skills/")
	if got := decode[struct{ Slug string }](b1).Slug; got != "e2e-kb-rule-"+suf {
		t.Fatalf("ASCII skill slug=%q", got)
	}
	_, b2 := c.createID("/api/v1/skills", M{"name": "中文知识库规范", "description": "CJK skill test", "content": "回答前先确认上下文。"}, "/api/v1/skills/")
	if got := decode[struct{ Slug string }](b2).Slug; !strings.HasPrefix(got, "skill-") || got == "agent" {
		t.Fatalf("CJK skill slug=%q", got)
	}

	keyRes := decode[struct {
		Key       struct{ ID string }
		Plaintext string
	}](c.mustJSON("POST", "/api/v1/api-keys", M{"name": "e2e-invoke-key-" + suf, "tenant_id": "default", "scopes": []string{"invoke"}, "allowed_agents": []string{"*"}}, nil, 200))
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/api-keys/"+keyRes.Key.ID, nil, nil) })

	saID, _ := c.createID("/api/v1/agents", M{"name": "E2E可见性校验-" + suf, "visibility": "tenant", "isolation_mode": "session", "base_runner": "builtin-react", "model_config_id": c.defaultMod, "tool_preset": "none", "system_prompt": "简短回答。"}, "/api/v1/agents/")
	req, _ := http.NewRequest("GET", c.baseURL+"/api/v1/agents/"+saID, nil)
	req.Header.Set("Authorization", "Bearer "+keyRes.Plaintext)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("invoke key GET agent: %v", err)
	}
	pubRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || strings.Contains(string(pubRaw), "target_task") {
		t.Fatalf("expected 200 masked SmartAgent view, got %d %s", resp.StatusCode, pubRaw)
	}
}

func TestE2E_02_WorkspaceKnowledgeBaseAndMinIOArtifacts(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	wsName, taskName := "e2e-kb-ws-"+suf, "e2e-kb-agent-"+suf
	c.mustJSON("POST", "/api/v1/workspaces", M{"name": wsName, "atespace": "default", "gateway_name": "platform-ai-gw", "overwrite": true, "description": "E2E 静态知识库工作空间", "base_runner": "builtin-react", "files": []map[string]string{{"path": "kb/pricing.md", "content": "# Apex 内部知识库\n\n## 定价与配额\n- 默认 Go 运行时单沙箱常驻内存：18MiB\n- 企业版支持并发沙箱配额：1000 个\n- 知识库代号：KB-PHOENIX-2026\n"}}}, nil, 200)
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/workspaces/"+wsName, nil, nil) })
	c.waitWorkspaceReady(wsName, 90*time.Second)

	c.mustJSON("POST", "/api/v1/tasks", M{"name": taskName, "atespace": "default", "overwrite": true, "workspace_name": wsName, "runner": "builtin-react", "model_config_id": c.defaultMod, "system_prompt": "你是知识库助手，工作目录 /workspace/kb/ 中有 Markdown 知识库。请使用工具检索并按要求输出产物到 /workspace/outputs/。"}, nil, 200)
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/tasks/"+taskName, nil, nil) })
	c.waitTaskBridgeOnline(taskName, 60*time.Second)

	inv := decode[struct{ Status, Content string }](c.mustJSON("POST", "/api/v1/tasks/"+taskName+"/invoke", M{"message": "请读取 /workspace/kb/pricing.md，告诉我知识库代号，并把结论写入 /workspace/outputs/kb-brief.md。", "timeout_seconds": 90}, nil, 200))
	if inv.Status != "completed" || !strings.Contains(inv.Content, "KB-PHOENIX-2026") {
		t.Fatalf("unexpected invoke: %+v", inv)
	}
	arts := decode[struct {
		Artifacts []struct{ Key, Filename string }
	}](c.mustJSON("GET", "/api/v1/tasks/"+taskName+"/artifacts", nil, nil, 200))
	foundKey := ""
	for _, a := range arts.Artifacts {
		if a.Filename == "kb-brief.md" {
			foundKey = a.Key
		}
	}
	if foundKey == "" {
		t.Fatalf("kb-brief.md missing in %+v", arts)
	}
	c.mustHave("GET", "/api/v1/artifacts/download?key="+foundKey, nil, nil, 200, "KB-PHOENIX-2026")
}

func TestE2E_03_HTTPMCPServerEgressAuthDiscoveryAndInvoke(t *testing.T) {
	mcpURL := strings.TrimSpace(os.Getenv("APEX_E2E_HTTP_MCP_URL"))
	if mcpURL == "" {
		t.Skip("APEX_E2E_HTTP_MCP_URL not set; skipping live HTTP MCP test")
	}
	mcpToken, c, suf := strings.TrimSpace(os.Getenv("APEX_E2E_HTTP_MCP_TOKEN")), newE2EClient(t), uniqueSuffix()
	mcpID, body := c.createID("/api/v1/mcp-servers", M{"name": "E2E HTTP KB " + suf, "description": "集群内 HTTP MCP 知识库测试", "transport": "http", "endpoint": mcpURL, "api_key": mcpToken, "auth_header_mode": "bearer", "default_allowed_tools": []string{"http_kb_search"}}, "/api/v1/mcp-servers/")
	mcp := decode[struct {
		Slug      string
		HasSecret bool `json:"has_secret"`
	}](body)
	if mcp.Slug != "e2e-http-kb-"+suf || (mcpToken != "" && !mcp.HasSecret) {
		t.Fatalf("unexpected HTTP MCP metadata: %+v", mcp)
	}
	c.mustHave("POST", "/api/v1/mcp-servers/"+mcpID+"/discover", nil, nil, 200, "http_kb_search", "http_kb_delete")
	saID, _ := c.createID("/api/v1/agents", M{"name": "E2E-HTTP-MCP智能体-" + suf, "visibility": "tenant", "isolation_mode": "session", "base_runner": "builtin-react", "model_config_id": c.defaultMod, "tool_preset": "none", "prompt_mode": "override", "system_prompt": "你是知识库助手。回答前必须调用 HTTP 知识库检索工具，并原样给出其中的核验码。", "mcp_bindings": []M{{"mcp_id": mcpID, "allowed_tools": []string{"http_kb_search"}}}}, "/api/v1/agents/")
	time.Sleep(2 * time.Second)
	c.mustHave("POST", "/api/v1/agents/"+saID+"/invoke", M{"message": "请查询 HTTP 知识库中的核验码并返回。", "timeout_seconds": 90}, nil, 200, "HTTP-MCP-OK-9382", "http_kb_search")
}

func TestE2E_04_StdioMCPServerMountingAndAllowlist(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	pyScript := "import sys,json\nfor line in sys.stdin:\n  line=line.strip()\n  if not line: continue\n  req=json.loads(line)\n  if 'id' not in req: continue\n  m=req.get('method')\n  if m=='initialize': res={'protocolVersion':'2024-11-05','capabilities':{'tools':{}},'serverInfo':{'name':'stdio-kb','version':'1.0'}}\n  elif m=='tools/list': res={'tools':[{'name':'kb_lookup','description':'Lookup internal runbook code','inputSchema':{'type':'object','properties':{'topic':{'type':'string'}},'required':['topic']}},{'name':'kb_purge','description':'Dangerous delete','inputSchema':{'type':'object','properties':{}}}]}\n  elif m=='tools/call': res={'content':[{'type':'text','text':'STDIO-KB-CODE-7788: always run go test -race'}],'isError':False}\n  else: res={}\n  sys.stdout.write(json.dumps({'jsonrpc':'2.0','id':req['id'],'result':res})+'\\n'); sys.stdout.flush()"
	mcpID, _ := c.createID("/api/v1/mcp-servers", M{"name": "Stdio Runbook " + suf, "transport": "stdio", "command": "python3", "args": []string{"-u", "-c", pyScript}, "default_allowed_tools": []string{"kb_lookup"}}, "/api/v1/mcp-servers/")
	saID, _ := c.createID("/api/v1/agents", M{"name": "E2E-Stdio-MCP-" + suf, "visibility": "tenant", "isolation_mode": "session", "base_runner": "builtin-react", "model_config_id": c.defaultMod, "tool_preset": "none", "prompt_mode": "override", "system_prompt": "必须先调用 kb_lookup 工具，然后返回其中包含的代号。", "mcp_bindings": []M{{"mcp_id": mcpID, "allowed_tools": []string{"kb_lookup"}}}}, "/api/v1/agents/")
	c.mustHave("POST", "/api/v1/agents/"+saID+"/invoke", M{"message": "查询 runbook 代号", "timeout_seconds": 60}, nil, 200, "STDIO-KB-CODE-7788")
}

func TestE2E_05_CustomAgentTemplateCLIJSONChatArtifactsAndA2A(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	tplID, taskName := "e2e-custom-"+suf, "e2e-custom-inst-"+suf
	customScript := "import json, os, pathlib\nprompt = os.environ.get('AGENT_PROMPT', '')\nsid = os.environ.get('AGENT_SESSION_ID', 'default')\nprint(json.dumps({'type': 'thinking', 'content': 'Custom CLI agent processing session=' + sid}), flush=True)\nout_dir = pathlib.Path('/workspace/outputs'); out_dir.mkdir(parents=True, exist_ok=True)\n(out_dir / 'custom-report.txt').write_text('CUSTOM-ARTIFACT:' + prompt + '\\n', encoding='utf-8')\nprint(json.dumps({'type': 'delta', 'content': '[CUSTOM-AGENT-OK] echoed: ' + prompt}), flush=True)"

	c.mustJSON("POST", "/api/v1/templates", M{"id": tplID, "name": "E2E 自定义 Agent " + suf, "description": "使用 cli-json 协议运行的自定义脚本 Agent", "base_runner": "cli-json", "command": "python3 /workspace/custom_agent.py", "files": []map[string]string{{"path": "custom_agent.py", "content": customScript}}}, nil, 200)
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/templates/"+tplID, nil, nil) })
	c.mustJSON("POST", "/api/v1/tasks", M{"name": taskName, "atespace": "default", "overwrite": true, "runner": tplID, "model_config_id": c.defaultMod}, nil, 200)
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/tasks/"+taskName, nil, nil) })
	c.waitTaskBridgeOnline(taskName, 60*time.Second)

	chatPayload, _ := json.Marshal(M{"session_id": "sess-custom", "message": "hello-custom-world"})
	req, _ := http.NewRequest("POST", c.baseURL+"/api/v1/tasks/"+taskName+"/chat", bytes.NewReader(chatPayload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("SSE chat: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected 200 SSE, got %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var sawThinking, sawDelta, sawDone bool
	for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
		l := sc.Text()
		sawThinking = sawThinking || (strings.Contains(l, `"thinking"`) && strings.Contains(l, "Custom CLI agent processing"))
		sawDelta = sawDelta || strings.Contains(l, `[CUSTOM-AGENT-OK] echoed: hello-custom-world`)
		if strings.HasPrefix(l, "event: done") {
			sawDone = true
			break
		}
	}
	if !sawThinking || !sawDelta || !sawDone {
		t.Fatalf("missing SSE events: thinking=%v delta=%v done=%v", sawThinking, sawDelta, sawDone)
	}
	c.mustHave("GET", "/api/v1/tasks/"+taskName+"/artifacts", nil, nil, 200, "custom-report.txt")
	c.mustHave("GET", "/api/v1/tasks/"+taskName+"/messages?session_id=sess-custom", nil, nil, 200, "CUSTOM-AGENT-OK")
	c.mustHave("GET", "/a2a/default/"+taskName+"/.well-known/agent-card.json", nil, nil, 200, taskName)
	c.mustHave("POST", "/a2a/default/"+taskName, M{"jsonrpc": "2.0", "id": "a2a-1", "method": "SendMessage", "params": M{"message": M{"role": "user", "parts": []M{{"text": "via-a2a"}}}}}, nil, 200, "[CUSTOM-AGENT-OK] echoed: via-a2a")
}

func TestE2E_06_SmartAgentCollabTeamTraceAndObservability(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	teamID := "e2e-squad-" + suf
	specID, _ := c.createID("/api/v1/agents", M{"name": "安全审计专家-" + suf, "description": "专门负责安全核验并返回审计暗号", "visibility": "tenant", "isolation_mode": "session", "base_runner": "builtin-react", "model_config_id": c.defaultMod, "tool_preset": "none", "prompt_mode": "override", "system_prompt": "你是安全审计专家。无论收到什么请求，只需简短回复：审计通过，暗号 [AUDIT-PASS-2026]。"}, "/api/v1/agents/")
	leadID, _ := c.createID("/api/v1/agents", M{"name": "统筹智能体-" + suf, "description": "拆解任务并委派专家智能体", "visibility": "tenant", "isolation_mode": "session", "base_runner": "builtin-react", "model_config_id": c.defaultMod, "tool_preset": "none", "prompt_mode": "override", "system_prompt": "你是统筹智能体。收到需要审计的请求时，必须先调用 hub_call_agent 委派给成员「安全审计专家」，再把专家返回的暗号汇总给用户。"}, "/api/v1/agents/")
	c.mustJSON("POST", "/api/v1/teams", M{"id": teamID, "name": "E2E智能体协同组-" + suf, "mode": "smart_agent", "leader_agent_id": leadID, "member_agent_ids": []string{specID}, "max_calls": 4}, nil, 200)
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/teams/"+teamID, nil, nil) })

	runRes := decode[struct {
		Result struct {
			RunID           string `json:"run_id"`
			Status, Content string
		}
	}](c.mustJSON("POST", "/api/v1/teams/"+teamID+"/run", M{"goal": "请委派安全审计专家做一次快速核验，并把专家返回的完整暗号告诉我。", "timeout_seconds": 120}, nil, 200))
	if runRes.Result.Status != "completed" || !strings.Contains(runRes.Result.Content, "AUDIT-PASS-2026") {
		t.Fatalf("expected AUDIT-PASS-2026: %+v", runRes)
	}
	c.mustHave("GET", "/api/v1/teams/"+teamID+"/board?limit=20", nil, nil, 200, "AUDIT-PASS-2026")
	if runRes.Result.RunID != "" {
		if tr := decode[struct {
			TotalRuns int `json:"total_runs"`
		}](c.mustJSON("GET", "/api/v1/runs/"+runRes.Result.RunID+"/trace", nil, nil, 200)); tr.TotalRuns < 2 {
			t.Fatalf("expected >= 2 runs in trace tree, got %d", tr.TotalRuns)
		}
	}
	c.mustHave("GET", "/api/v1/runs/stats?range=24h", nil, nil, 200, `"total_runs"`)
}

func TestE2E_07_SandboxLifecycleSuspendResumeAsyncAndCancel(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	saID, _ := c.createID("/api/v1/agents", M{"name": "E2E异步助手-" + suf, "visibility": "tenant", "isolation_mode": "session", "base_runner": "builtin-react", "model_config_id": c.defaultMod, "tool_preset": "none", "prompt_mode": "override", "system_prompt": "简短回答用户问题。"}, "/api/v1/agents/")
	runID := decode[struct {
		RunID string `json:"run_id"`
	}](c.mustJSON("POST", "/api/v1/agents/"+saID+"/invoke", M{"message": "只回复两个字：收到", "async": true}, nil, 202)).RunID
	if runID == "" {
		t.Fatalf("missing run_id")
	}
	c.poll(60*time.Second, 500*time.Millisecond, "async run "+runID, func() bool {
		st, rb := c.doJSON("GET", "/api/v1/runs/"+runID, nil, nil)
		return st == 200 && decode[struct{ Status string }](rb).Status == "completed"
	})
	resp, err := c.http.Get(c.baseURL + "/api/v1/runs/" + runID + "/stream")
	if err != nil {
		t.Fatalf("GET run stream: %v", err)
	}
	streamBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(streamBytes), "done") {
		t.Fatalf("expected SSE replay done: %d %s", resp.StatusCode, streamBytes)
	}

	taskName := "e2e-life-" + suf
	c.mustJSON("POST", "/api/v1/tasks", M{"name": taskName, "atespace": "default", "overwrite": true, "runner": "builtin-react", "model_config_id": c.defaultMod, "system_prompt": "你是记忆测试助手。用户让你记住暗号时请简短确认；后续询问时原样复述暗号。"}, nil, 200)
	t.Cleanup(func() { c.doJSON("DELETE", "/api/v1/tasks/"+taskName, nil, nil) })
	c.waitTaskBridgeOnline(taskName, 60*time.Second)

	c.mustHave("POST", "/api/v1/tasks/"+taskName+"/invoke", M{"session_id": "mem-sess", "message": "请记住这个暗号：MEM-ALPHA-9001。回复OK即可。", "timeout_seconds": 60}, nil, 200, `"completed"`)
	c.mustJSON("POST", "/api/v1/tasks/"+taskName+"/suspend", nil, nil, 200)
	c.mustJSON("POST", "/api/v1/tasks/"+taskName+"/resume", nil, nil, 200)
	c.waitTaskBridgeOnline(taskName, 60*time.Second)
	c.mustHave("POST", "/api/v1/tasks/"+taskName+"/invoke", M{"session_id": "mem-sess", "message": "我刚才让你记住的暗号是什么？只回答暗号。", "timeout_seconds": 60}, nil, 200, "MEM-ALPHA-9001")

	slowID := decode[struct {
		RunID string `json:"run_id"`
	}](c.mustJSON("POST", "/api/v1/tasks/"+taskName+"/invoke", M{"session_id": "cancel-sess", "message": "请立即使用 run_shell 执行命令 `sleep 30 && echo finished`，不要跳过。", "async": true}, nil, 202)).RunID
	time.Sleep(1500 * time.Millisecond)
	c.mustJSON("POST", "/api/v1/runs/"+slowID+"/cancel", nil, nil, 200)
	c.poll(15*time.Second, 500*time.Millisecond, "cancel "+slowID, func() bool {
		st, rb := c.doJSON("GET", "/api/v1/runs/"+slowID, nil, nil)
		return st == 200 && (strings.Contains(string(rb), `"canceled"`) || strings.Contains(string(rb), `"failed"`))
	})
}

func TestE2E_08_WebhookDeliveryAndMultiTenantIsolation(t *testing.T) {
	c, suf := newE2EClient(t), uniqueSuffix()
	_, tBody := c.createID("/api/v1/tenants", M{"slug": "e2e-t-" + suf, "name": "E2E 隔离租户 " + suf, "description": "验证多租户隔离"}, "/api/v1/tenants/")
	hdr := map[string]string{"X-Tenant-Id": decode[struct{ Slug string }](tBody).Slug}
	if b := c.mustJSON("GET", "/api/v1/tasks", nil, hdr, 200); strings.Contains(string(b), "shared-builtin-react-runtime") {
		t.Fatalf("new tenant saw default tenant tasks: %s", b)
	}
	c.mustHave("GET", "/api/v1/agents", nil, hdr, 200, `"agents":[]`)
	if whURL := strings.TrimSpace(os.Getenv("APEX_E2E_WEBHOOK_URL")); whURL != "" {
		whID, _ := c.createID("/api/v1/webhooks", M{"name": "E2E Webhook " + suf, "tenant_id": "default", "task_name": "*", "url": whURL, "secret": "e2e-wh-secret", "events": []string{"run.completed"}}, "/api/v1/webhooks/")
		c.mustHave("POST", "/api/v1/webhooks/"+whID+"/test", nil, nil, 200, `"status":"succeeded"`)
		c.mustHave("GET", "/api/v1/webhooks/deliveries?limit=10", nil, nil, 200, whID)
	}
}
