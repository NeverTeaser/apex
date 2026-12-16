package apexclient

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type (
	Client struct {
		baseURL, serviceAPIKey, defaultTenant string
		httpClient, streamClient              *http.Client
	}
	ForwardAuth        struct{ EndUserID, TenantID, TraceID string }
	flushWriter        struct{ w http.ResponseWriter }
	SaveAssistantInput struct {
		ID               string   `json:"id,omitempty"`
		Name             string   `json:"name"`
		Description      string   `json:"description,omitempty"`
		Icon             string   `json:"icon,omitempty"`
		WelcomeMessage   string   `json:"welcome_message,omitempty"`
		SuggestedPrompts []string `json:"suggested_prompts,omitempty"`
		SystemPrompt     string   `json:"system_prompt,omitempty"`
		ModelConfigID    string   `json:"model_config_id,omitempty"`
		EnableTools      bool     `json:"enable_tools,omitempty"`
		SkillIDs         []string `json:"skill_ids,omitempty"`
		MCPIDs           []string `json:"mcp_ids,omitempty"`
		Visibility       string   `json:"visibility,omitempty"`
	}
	Assistant struct {
		SaveAssistantInput
		Online        bool   `json:"online"`
		CanEdit       bool   `json:"can_edit,omitempty"`
		ModelName     string `json:"model_name,omitempty"`
		ToolPreset    string `json:"tool_preset,omitempty"`
		SkillCount    int    `json:"skill_count,omitempty"`
		MCPCount      int    `json:"mcp_count,omitempty"`
		OwnerUsername string `json:"owner_username,omitempty"`
	}
	FriendlyCapability struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		IsDefault   bool   `json:"is_default,omitempty"`
		ModelID     string `json:"model_id,omitempty"`
		Enabled     bool   `json:"enabled,omitempty"`
	}
	ConsumerTeam struct {
		ID             string   `json:"id"`
		Name           string   `json:"name"`
		Description    string   `json:"description,omitempty"`
		Mode           string   `json:"mode"`
		LeaderTask     string   `json:"leader_task,omitempty"`
		LeaderAgentID  string   `json:"leader_agent_id,omitempty"`
		MemberAgentIDs []string `json:"member_agent_ids,omitempty"`
		Members        []struct {
			Task string `json:"task"`
			Role string `json:"role"`
		} `json:"members,omitempty"`
	}
	rpcEnvelope struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
)

func New(baseURL, serviceAPIKey, defaultTenant string) *Client {
	return &Client{strings.TrimRight(strings.TrimSpace(baseURL), "/"), strings.TrimSpace(serviceAPIKey), cmp.Or(strings.TrimSpace(defaultTenant), "default"), &http.Client{Timeout: 60 * time.Second}, &http.Client{}}
}
func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	_ = http.NewResponseController(f.w).Flush()
	return n, err
}
func setHdrs(h http.Header, kv [][2]string) {
	for _, p := range kv {
		if p[1] != "" {
			h.Set(p[0], p[1])
		}
	}
}
func (c *Client) send(ctx context.Context, auth ForwardAuth, cli *http.Client, method, path string, payload any) (resp *http.Response, err error) {
	raw, ok := payload.([]byte)
	if !ok && payload != nil {
		if raw, err = json.Marshal(payload); err != nil {
			return
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return
	}
	setHdrs(req.Header, [][2]string{
		{"Content-Type", map[bool]string{true: "application/json"}[len(raw) > 0]},
		{"X-Tenant-Id", cmp.Or(strings.TrimSpace(auth.TenantID), c.defaultTenant)},
		{"X-End-User-Id", strings.TrimSpace(auth.EndUserID)},
		{"X-Trace-Id", strings.TrimSpace(auth.TraceID)},
		{"Authorization", map[bool]string{true: "Bearer " + c.serviceAPIKey}[c.serviceAPIKey != ""]},
	})
	return cli.Do(req)
}
func (c *Client) DoJSON(ctx context.Context, auth ForwardAuth, method, path string, payload any) (int, []byte, http.Header, error) {
	resp, err := c.send(ctx, auth, c.httpClient, method, path, payload)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("contact apex runtime: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, data, resp.Header, err
}
func (c *Client) DoRPC(ctx context.Context, auth ForwardAuth, methodName string, payload any) (int, []byte, http.Header, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	st, raw, hdrs, err := c.DoJSON(ctx, auth, "POST", "/rpc/v1/"+methodName, payload)
	if err != nil {
		return 502, nil, nil, err
	}
	var env rpcEnvelope
	if json.Unmarshal(raw, &env) == nil && (env.OK || env.Error != nil) {
		if !env.OK {
			msg := fmt.Sprintf("HTTP %d", st)
			if env.Error != nil && strings.TrimSpace(env.Error.Message) != "" {
				msg = strings.TrimSpace(env.Error.Message)
			}
			b, _ := json.Marshal(map[string]string{"error": msg})
			if st >= 200 && st < 300 {
				st = 400
			}
			return st, b, hdrs, nil
		}
		if len(env.Data) == 0 {
			return st, []byte("{}"), hdrs, nil
		}
		return st, env.Data, hdrs, nil
	}
	return st, raw, hdrs, nil
}
func doRPC[T any](ctx context.Context, c *Client, auth ForwardAuth, methodName string, payload any) (out T, st int, err error) {
	st, data, _, err := c.DoRPC(ctx, auth, methodName, payload)
	if err != nil {
		return out, 502, err
	}
	if st < 200 || st >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e)
		return out, st, fmt.Errorf("%s", cmp.Or(strings.TrimSpace(e.Error), strings.TrimSpace(string(data)), fmt.Sprintf("HTTP %d", st)))
	}
	err = json.Unmarshal(data, &out)
	return out, map[bool]int{true: 502, false: 200}[err != nil], err
}
func (c *Client) HealthCheck(ctx context.Context) bool {
	hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	st, _, _, err := c.DoJSON(hctx, ForwardAuth{}, "GET", "/healthz", nil)
	return err == nil && st == 200
}
func (c *Client) CanManage(ctx context.Context) bool {
	if c.serviceAPIKey == "" {
		return false
	}
	hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	me, st, err := doRPC[struct{ Scopes []string }](hctx, c, ForwardAuth{}, "auth.me", nil)
	return err == nil && st == 200 && (slices.Contains(me.Scopes, "*") || slices.Contains(me.Scopes, "manage"))
}

type apexTaskItem struct {
	Metadata struct {
		Name     string `json:"name"`
		Atespace string `json:"atespace"`
	} `json:"metadata"`
	Spec struct {
		Env []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"env"`
	} `json:"spec"`
	Bridge struct {
		Online bool   `json:"online"`
		Runner string `json:"runner"`
	} `json:"bridge"`
	OwnerUsername string `json:"owner_username"`
}

func taskToAssistant(t apexTaskItem, canEdit bool) Assistant {
	env := map[string]string{}
	for _, e := range t.Spec.Env {
		env[e.Name] = e.Value
	}
	id := strings.TrimSpace(t.Metadata.Name)
	displayName := cmp.Or(strings.TrimSpace(env["PORTAL_DISPLAY_NAME"]), id)
	runner := cmp.Or(strings.TrimSpace(t.Bridge.Runner), strings.TrimSpace(env["AGENT_RUNNER"]), "builtin-react")
	desc := cmp.Or(strings.TrimSpace(env["PORTAL_DESCRIPTION"]), "运行时："+runner)
	var prompts []string
	if raw := strings.TrimSpace(env["PORTAL_PROMPTS"]); raw != "" {
		for _, p := range strings.Split(raw, "\n") {
			if p = strings.TrimSpace(p); p != "" {
				prompts = append(prompts, p)
			}
		}
	}
	return Assistant{
		SaveAssistantInput: SaveAssistantInput{
			ID:               id,
			Name:             displayName,
			Description:      desc,
			Icon:             cmp.Or(strings.TrimSpace(env["PORTAL_ICON"]), "sparkles"),
			WelcomeMessage:   strings.TrimSpace(env["PORTAL_WELCOME"]),
			SuggestedPrompts: prompts,
			SystemPrompt:     strings.TrimSpace(env["AGENT_SYSTEM_PROMPT"]),
			Visibility:       "tenant",
		},
		Online:        t.Bridge.Online,
		CanEdit:       canEdit,
		ModelName:     strings.TrimSpace(env["AI_MODEL"]),
		ToolPreset:    "full",
		OwnerUsername: t.OwnerUsername,
	}
}

func (c *Client) ListAssistants(ctx context.Context, auth ForwardAuth, canManage bool) ([]Assistant, int, error) {
	r, st, err := doRPC[struct{ Tasks []apexTaskItem }](ctx, c, auth, "agent.list", nil)
	if err != nil {
		return nil, st, err
	}
	out := make([]Assistant, 0, len(r.Tasks))
	for _, t := range r.Tasks {
		if strings.TrimSpace(t.Metadata.Name) == "" {
			continue
		}
		out = append(out, taskToAssistant(t, canManage))
	}
	return out, 200, nil
}

func sanitizeTaskName(id, name string) string {
	base := cmp.Or(strings.TrimSpace(id), strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ':
			if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
				b.WriteByte('-')
			}
		}
		if b.Len() >= 32 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) < 3 {
		buf := make([]byte, 3)
		_, _ = rand.Read(buf)
		slug = "portal-" + hex.EncodeToString(buf)
	}
	return slug
}

func (c *Client) SaveAssistant(ctx context.Context, auth ForwardAuth, in SaveAssistantInput) (Assistant, int, error) {
	taskName := sanitizeTaskName(in.ID, in.Name)
	extraEnv := map[string]string{
		"PORTAL_DISPLAY_NAME": strings.TrimSpace(in.Name),
		"PORTAL_DESCRIPTION":  strings.TrimSpace(in.Description),
		"PORTAL_ICON":         cmp.Or(strings.TrimSpace(in.Icon), "sparkles"),
		"PORTAL_WELCOME":      strings.TrimSpace(in.WelcomeMessage),
		"PORTAL_PROMPTS":      strings.Join(in.SuggestedPrompts, "\n"),
	}
	autoResume := true
	payload := map[string]any{
		"name":            taskName,
		"overwrite":       true,
		"runner":          "builtin-react",
		"model_config_id": strings.TrimSpace(in.ModelConfigID),
		"system_prompt":   strings.TrimSpace(in.SystemPrompt),
		"skill_ids":       in.SkillIDs,
		"mcp_server_ids":  in.MCPIDs,
		"auto_resume":     autoResume,
		"extra_env":       extraEnv,
	}
	_, st, err := doRPC[map[string]any](ctx, c, auth, "agent.create", payload)
	if err != nil {
		return Assistant{}, st, err
	}
	in.ID = taskName
	return Assistant{
		SaveAssistantInput: in,
		CanEdit:            true,
		SkillCount:         len(in.SkillIDs),
		MCPCount:           len(in.MCPIDs),
	}, 200, nil
}
func (c *Client) DeleteAssistant(ctx context.Context, auth ForwardAuth, id string) (int, []byte, http.Header, error) {
	return c.DoRPC(ctx, auth, "agent.delete", map[string]any{"task": id})
}
func (c *Client) ListSessions(ctx context.Context, auth ForwardAuth, id string) (int, []byte, http.Header, error) {
	return c.DoRPC(ctx, auth, "session.listByAgent", map[string]any{"task": id})
}
func (c *Client) GetMessages(ctx context.Context, auth ForwardAuth, id, sessionID string) (int, []byte, http.Header, error) {
	return c.DoRPC(ctx, auth, "session.messages", map[string]any{"task": id, "session_id": cmp.Or(strings.TrimSpace(sessionID), "default")})
}
func (c *Client) CancelRun(ctx context.Context, auth ForwardAuth, id string) (int, []byte, http.Header, error) {
	return c.DoRPC(ctx, auth, "run.cancel", map[string]any{"id": id})
}
func (c *Client) ListFriendlyCapabilities(ctx context.Context, auth ForwardAuth) ([]FriendlyCapability, error) {
	out := []FriendlyCapability{}
	for _, s := range [][3]string{{"model.list", "model", "models"}, {"skill.list", "skill", "skills"}, {"mcp.list", "mcp", "mcp_servers"}} {
		m, st, err := doRPC[map[string][]FriendlyCapability](ctx, c, auth, s[0], nil)
		if err != nil || st != 200 {
			continue
		}
		for _, it := range m[s[2]] {
			if s[1] != "mcp" || it.Enabled {
				it.Kind, it.Description, it.ModelID, it.Enabled = s[1], cmp.Or(it.Description, it.ModelID), "", false
				out = append(out, it)
			}
		}
	}
	return out, nil
}
func (c *Client) ListTeams(ctx context.Context, auth ForwardAuth) ([]ConsumerTeam, int, error) {
	r, st, err := doRPC[struct{ Teams []ConsumerTeam }](ctx, c, auth, "team.list", nil)
	if err != nil {
		return nil, st, err
	}
	out := make([]ConsumerTeam, 0, len(r.Teams))
	for _, t := range r.Teams {
		if len(t.MemberAgentIDs) == 0 && len(t.Members) > 0 {
			for _, m := range t.Members {
				if strings.TrimSpace(m.Task) != "" {
					t.MemberAgentIDs = append(t.MemberAgentIDs, m.Task)
				}
			}
		}
		if t.LeaderAgentID == "" && t.LeaderTask != "" {
			t.LeaderAgentID = t.LeaderTask
		}
		out = append(out, t)
	}
	return out, 200, nil
}
func (c *Client) RunTeam(ctx context.Context, auth ForwardAuth, id string, body map[string]any) (int, []byte, http.Header, error) {
	req := map[string]any{"team_id": id}
	for k, v := range body {
		req[k] = v
	}
	return c.DoRPC(ctx, auth, "team.run", req)
}
func (c *Client) GetTeamBoard(ctx context.Context, auth ForwardAuth, id string) (int, []byte, http.Header, error) {
	return c.DoRPC(ctx, auth, "team.listBoard", map[string]any{"team_id": id, "limit": 30})
}
func (c *Client) pipe(ctx context.Context, auth ForwardAuth, sse bool, method, path string, body []byte, w http.ResponseWriter) {
	resp, err := c.send(ctx, auth, map[bool]*http.Client{true: c.streamClient, false: c.httpClient}[sse], method, path, body)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	okSSE := sse && resp.StatusCode == 200
	setHdrs(w.Header(), map[bool][][2]string{
		true:  {{"Content-Type", "text/event-stream"}, {"Cache-Control", "no-cache"}, {"X-Accel-Buffering", "no"}},
		false: {{"Content-Type", resp.Header.Get("Content-Type")}, {"Content-Disposition", resp.Header.Get("Content-Disposition")}},
	}[okSSE])
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(map[bool]io.Writer{true: flushWriter{w}, false: w}[okSSE], resp.Body)
}
func (c *Client) StreamChat(ctx context.Context, auth ForwardAuth, id string, body []byte, w http.ResponseWriter) {
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	if in == nil {
		in = map[string]any{}
	}
	in["task"] = id
	if _, ok := in["auto_resume"]; !ok {
		in["auto_resume"] = true
	}
	raw, _ := json.Marshal(in)
	c.pipe(ctx, auth, true, "POST", "/rpc/v1/agent.invokeStream", raw, w)
}
func (c *Client) DownloadArtifact(ctx context.Context, auth ForwardAuth, key string, w http.ResponseWriter) {
	c.pipe(ctx, auth, false, "GET", "/rpc/v1/files/artifacts/download?key="+url.QueryEscape(key), nil, w)
}
