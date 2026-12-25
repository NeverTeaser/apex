// Package sdk provides a zero-dependency Go client for the Apex Cloud Agent Platform Action JSON-RPC v1 & SSE APIs.
package sdk

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type (
	// APIError is returned when Apex responds with HTTP >= 400.
	APIError struct {
		StatusCode                  int
		Message, RequestID, TraceID string
	}
	// Client talks to Apex Control Plane over HTTP/SSE.
	Client struct {
		baseURL, apiKey, tenant, endUser, traceID string
		httpClient, streamClient                  *http.Client
	}
	Option     func(*Client)
	CallOption func(*callConfig)
	callConfig struct{ tenant, endUser, traceID string }
)

var trim = strings.TrimSpace

func (e *APIError) Error() string {
	if e.RequestID != "" {
		return fmt.Sprintf("apex HTTP %d (%s): %s", e.StatusCode, e.RequestID, e.Message)
	}
	return fmt.Sprintf("apex HTTP %d: %s", e.StatusCode, e.Message)
}
func setHC(dst **http.Client, hc *http.Client) {
	if hc != nil {
		*dst = hc
	}
}
func WithAPIKey(k string) Option              { return func(c *Client) { c.apiKey = trim(k) } }
func WithTenant(s string) Option              { return func(c *Client) { c.tenant = trim(s) } }
func WithEndUser(id string) Option            { return func(c *Client) { c.endUser = trim(id) } }
func WithTraceID(id string) Option            { return func(c *Client) { c.traceID = trim(id) } }
func WithHTTPClient(hc *http.Client) Option   { return func(c *Client) { setHC(&c.httpClient, hc) } }
func WithStreamClient(hc *http.Client) Option { return func(c *Client) { setHC(&c.streamClient, hc) } }
func ForTenant(s string) CallOption           { return func(cc *callConfig) { cc.tenant = trim(s) } }
func ForEndUser(id string) CallOption         { return func(cc *callConfig) { cc.endUser = trim(id) } }
func WithCallTraceID(id string) CallOption    { return func(cc *callConfig) { cc.traceID = trim(id) } }

// New creates a new Apex SDK client.
func New(baseURL string, opts ...Option) *Client {
	c := &Client{baseURL: strings.TrimRight(trim(baseURL), "/"), httpClient: &http.Client{Timeout: 5 * time.Minute}, streamClient: &http.Client{}}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}
func setHdr(h http.Header, k, v string) {
	if v != "" {
		h.Set(k, v)
	}
}
func (c *Client) send(ctx context.Context, hc *http.Client, method, path string, body any, accept string, auth bool, opts []CallOption) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setHdr(req.Header, "Accept", accept)
	if auth {
		cc := callConfig{c.tenant, c.endUser, c.traceID}
		for _, opt := range opts {
			if opt != nil {
				opt(&cc)
			}
		}
		if c.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		setHdr(req.Header, "X-Tenant-Id", cc.tenant)
		setHdr(req.Header, "X-End-User-Id", cc.endUser)
		setHdr(req.Header, "X-Trace-Id", cc.traceID)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, parseAPIError(resp, data)
	}
	return resp, nil
}
func parseAPIError(resp *http.Response, body []byte) *APIError {
	var obj map[string]any
	_ = json.Unmarshal(body, &obj)
	var s string
	switch v := obj["error"].(type) {
	case string:
		s = v
	case map[string]any:
		s, _ = v["message"].(string)
	}
	return &APIError{resp.StatusCode, cmp.Or(trim(s), trim(string(body)), http.StatusText(resp.StatusCode)), resp.Header.Get("X-Request-ID"), resp.Header.Get("X-Trace-Id")}
}
func (c *Client) doRaw(ctx context.Context, method, path string, body any, limit int64, auth bool, opts ...CallOption) ([]byte, error) {
	resp, err := c.send(ctx, c.httpClient, method, path, body, "", auth, opts)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}
func do[T any](ctx context.Context, c *Client, method, path string, body any, opts ...CallOption) (T, error) {
	var out T
	data, err := c.doRaw(ctx, method, path, body, 16<<20, true, opts...)
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}
func (c *Client) noBody(ctx context.Context, method, path string, opts ...CallOption) error {
	_, err := c.doRaw(ctx, method, path, nil, 16<<20, true, opts...)
	return err
}
func (c *Client) readSSE(ctx context.Context, method, path string, body any, onEvent func(StreamEvent) error, opts ...CallOption) error {
	resp, err := c.send(ctx, c.streamClient, method, path, body, "text/event-stream", true, opts)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var evName, evID string
	var dataLines []string
	dispatch := func() error {
		if len(dataLines) == 0 {
			evName, evID = "", ""
			return nil
		}
		joined := strings.Join(dataLines, "\n")
		dataLines = nil
		var ev StreamEvent
		_ = json.Unmarshal([]byte(joined), &ev)
		ev.Event, ev.ID, ev.RawData, evName, evID = cmp.Or(evName, ev.Type, "message"), evID, json.RawMessage(joined), "", ""
		if onEvent != nil {
			return onEvent(ev)
		}
		return nil
	}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			if err := dispatch(); err != nil {
				return err
			}
		} else if v, ok := strings.CutPrefix(line, "event:"); ok {
			evName = trim(v)
		} else if v, ok := strings.CutPrefix(line, "id:"); ok {
			evID = trim(v)
		} else if v, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, trim(v))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return dispatch()
}

func (c *Client) Health(ctx context.Context) error { return c.noBody(ctx, "GET", "/healthz") }

// CallRPC invokes an Action JSON-RPC v1 method at POST /rpc/v1/{method} and decodes data into out.
func (c *Client) CallRPC(ctx context.Context, method string, params any, out any, opts ...CallOption) error {
	if params == nil {
		params = map[string]any{}
	}
	var env struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	env, err := do[struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}](ctx, c, "POST", "/rpc/v1/"+strings.TrimPrefix(trim(method), "/"), params, opts...)
	if err != nil {
		return err
	}
	if !env.OK && env.Error != nil {
		return fmt.Errorf("rpc %s (%s): %s", method, env.Error.Code, env.Error.Message)
	}
	if out == nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	return json.Unmarshal(env.Data, out)
}

func rpc[T any](ctx context.Context, c *Client, method string, params any, opts ...CallOption) (T, error) {
	var out T
	err := c.CallRPC(ctx, method, params, &out, opts...)
	return out, err
}

func rpcField[T any](ctx context.Context, c *Client, method string, params any, key string, opts ...CallOption) (T, error) {
	var out T
	m, err := rpc[map[string]json.RawMessage](ctx, c, method, params, opts...)
	if err == nil && len(m[key]) > 0 {
		err = json.Unmarshal(m[key], &out)
	}
	return out, err
}

func mergeMap(extra map[string]any, payload any) map[string]any {
	out := map[string]any{}
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			_ = json.Unmarshal(b, &out)
		}
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func (c *Client) OpenAPIYAML(ctx context.Context) ([]byte, error) {
	return c.doRaw(ctx, "GET", "/rpc/v1/openapi.json", nil, 4<<20, false)
}
func (c *Client) ListTasks(ctx context.Context, opts ...CallOption) ([]map[string]any, error) {
	return rpcField[[]map[string]any](ctx, c, "agent.list", nil, "tasks", opts...)
}
func (c *Client) GetTask(ctx context.Context, name string, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "agent.get", map[string]any{"task": name}, opts...)
}
func (c *Client) CreateTask(ctx context.Context, req CreateTaskRequest, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "agent.create", req, opts...)
}
func (c *Client) SuspendTask(ctx context.Context, name string, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "agent.suspend", map[string]any{"task": name}, opts...)
}
func (c *Client) ResumeTask(ctx context.Context, name string, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "agent.resume", map[string]any{"task": name}, opts...)
}
func (c *Client) DeleteTask(ctx context.Context, name string, opts ...CallOption) error {
	return c.CallRPC(ctx, "agent.delete", map[string]any{"task": name}, nil, opts...)
}
func (c *Client) InvokeTask(ctx context.Context, name string, req InvokeRequest, opts ...CallOption) (InvokeResult, error) {
	return rpc[InvokeResult](ctx, c, "agent.invoke", mergeMap(map[string]any{"task": name}, req), opts...)
}
func (c *Client) ChatTaskStream(ctx context.Context, name string, req ChatRequest, onEvent func(StreamEvent) error, opts ...CallOption) error {
	return c.readSSE(ctx, "POST", "/rpc/v1/agent.invokeStream", mergeMap(map[string]any{"task": name}, req), onEvent, opts...)
}
func (c *Client) StreamRun(ctx context.Context, runID string, afterSeq int, onEvent func(StreamEvent) error, opts ...CallOption) error {
	return c.readSSE(ctx, "POST", "/rpc/v1/run.stream", map[string]any{"id": runID, "after_seq": afterSeq}, onEvent, opts...)
}
func (c *Client) CancelRun(ctx context.Context, runID string, opts ...CallOption) (AgentRun, error) {
	return rpc[AgentRun](ctx, c, "run.cancel", map[string]any{"id": runID}, opts...)
}
func (c *Client) ListTaskSessions(ctx context.Context, task string, opts ...CallOption) ([]TaskSessionSummary, error) {
	return rpcField[[]TaskSessionSummary](ctx, c, "session.listByAgent", map[string]any{"task": task}, "sessions", opts...)
}
func (c *Client) CreateTaskSession(ctx context.Context, task, sid, title string, opts ...CallOption) (TaskSessionSummary, error) {
	return rpc[TaskSessionSummary](ctx, c, "session.create", map[string]any{"task": task, "session_id": sid, "title": title}, opts...)
}
func (c *Client) CreateTaskSessionWithConfig(ctx context.Context, task string, req CreateSessionRequest, opts ...CallOption) (TaskSessionSummary, error) {
	return rpc[TaskSessionSummary](ctx, c, "session.create", mergeMap(map[string]any{"task": task}, req), opts...)
}
func (c *Client) UpdateTaskSessionConfig(ctx context.Context, task, sid string, cfg SessionConfig, opts ...CallOption) (SessionConfig, error) {
	return rpc[SessionConfig](ctx, c, "session.configure", mergeMap(map[string]any{"task": task, "session_id": sid}, cfg), opts...)
}
func (c *Client) ListMemories(ctx context.Context, opts ...CallOption) ([]Memory, error) {
	return rpcField[[]Memory](ctx, c, "memory.list", nil, "memories", opts...)
}
func (c *Client) UpsertMemory(ctx context.Context, req UpsertMemoryRequest, opts ...CallOption) (Memory, error) {
	return rpc[Memory](ctx, c, "memory.save", req, opts...)
}
func (c *Client) DeleteMemory(ctx context.Context, id string, opts ...CallOption) error {
	return c.CallRPC(ctx, "memory.delete", map[string]any{"id": id}, nil, opts...)
}
func (c *Client) StartDreamJob(ctx context.Context, req DreamMemoryRequest, opts ...CallOption) (MemoryDreamJob, error) {
	return rpc[MemoryDreamJob](ctx, c, "memory.dream", req, opts...)
}
func (c *Client) GetDreamJob(ctx context.Context, id string, opts ...CallOption) (MemoryDreamJob, error) {
	return rpc[MemoryDreamJob](ctx, c, "memory.getDreamJob", map[string]any{"id": id}, opts...)
}
func (c *Client) DeleteTaskSession(ctx context.Context, task, sid string, opts ...CallOption) error {
	return c.CallRPC(ctx, "session.delete", map[string]any{"task": task, "session_id": sid}, nil, opts...)
}
func (c *Client) GetTaskMessages(ctx context.Context, task, sid string, opts ...CallOption) (MessagesResponse, error) {
	return rpc[MessagesResponse](ctx, c, "session.messages", map[string]any{"task": task, "session_id": trim(sid)}, opts...)
}
func (c *Client) ClearTaskMessages(ctx context.Context, task, sid string, opts ...CallOption) error {
	return c.CallRPC(ctx, "session.clearMessages", map[string]any{"task": task, "session_id": trim(sid)}, nil, opts...)
}
func (c *Client) ListRuns(ctx context.Context, q ListRunsQuery, opts ...CallOption) (RunListResult, error) {
	return rpc[RunListResult](ctx, c, "run.list", q, opts...)
}
func (c *Client) GetRun(ctx context.Context, runID string, opts ...CallOption) (AgentRun, error) {
	return rpc[AgentRun](ctx, c, "run.get", map[string]any{"id": runID}, opts...)
}
func (c *Client) GetRunStats(ctx context.Context, q RunStatsQuery, opts ...CallOption) (RunStats, error) {
	return rpc[RunStats](ctx, c, "run.stats", q, opts...)
}
func (c *Client) GetRunTrace(ctx context.Context, runID string, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "run.trace", map[string]any{"id": runID}, opts...)
}
func (c *Client) GetLifecycle(ctx context.Context, q LifecycleQuery, opts ...CallOption) (LifecycleReport, error) {
	return rpc[LifecycleReport](ctx, c, "run.lifecycle", q, opts...)
}
func (c *Client) ListSessions(ctx context.Context, q GlobalSessionsQuery, opts ...CallOption) ([]GlobalSessionSummary, error) {
	return rpcField[[]GlobalSessionSummary](ctx, c, "session.list", q, "sessions", opts...)
}
func (c *Client) ListArtifacts(ctx context.Context, opts ...CallOption) ([]ArtifactInfo, error) {
	return rpcField[[]ArtifactInfo](ctx, c, "artifact.list", nil, "artifacts", opts...)
}
func (c *Client) ListTeams(ctx context.Context, opts ...CallOption) ([]map[string]any, error) {
	return rpcField[[]map[string]any](ctx, c, "team.list", nil, "teams", opts...)
}
func (c *Client) RunTeam(ctx context.Context, teamID string, req RunTeamRequest, opts ...CallOption) (RunTeamResult, error) {
	return rpc[RunTeamResult](ctx, c, "team.run", mergeMap(map[string]any{"team_id": teamID}, req), opts...)
}
func (c *Client) ListWebhooks(ctx context.Context, opts ...CallOption) ([]Webhook, error) {
	return rpcField[[]Webhook](ctx, c, "webhook.list", nil, "webhooks", opts...)
}
func (c *Client) UpsertWebhook(ctx context.Context, req UpsertWebhookRequest, opts ...CallOption) (Webhook, error) {
	return rpc[Webhook](ctx, c, "webhook.upsert", req, opts...)
}
func (c *Client) DeleteWebhook(ctx context.Context, id string, opts ...CallOption) error {
	return c.CallRPC(ctx, "webhook.delete", map[string]any{"id": id}, nil, opts...)
}
func (c *Client) ListApprovals(ctx context.Context, q ListApprovalsQuery, opts ...CallOption) ([]ToolApproval, error) {
	return rpcField[[]ToolApproval](ctx, c, "approval.list", q, "approvals", opts...)
}
func (c *Client) DecideApproval(ctx context.Context, id string, approved bool, reason string, opts ...CallOption) (ToolApproval, error) {
	return rpc[ToolApproval](ctx, c, "approval.decide", map[string]any{"id": id, "approved": approved, "reason": reason}, opts...)
}

func (c *Client) UploadFile(ctx context.Context, filename string, data []byte, task string, opts ...CallOption) (ArtifactInfo, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if t := trim(task); t != "" {
		if err := mw.WriteField("task", t); err != nil {
			return ArtifactInfo{}, err
		}
	}
	fw, err := mw.CreateFormFile("file", cmp.Or(trim(filename), "file"))
	if err != nil {
		return ArtifactInfo{}, err
	}
	if _, err := fw.Write(data); err != nil {
		return ArtifactInfo{}, err
	}
	if err := mw.Close(); err != nil {
		return ArtifactInfo{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/rpc/v1/files/upload", &buf)
	if err != nil {
		return ArtifactInfo{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	cc := callConfig{c.tenant, c.endUser, c.traceID}
	for _, opt := range opts {
		if opt != nil {
			opt(&cc)
		}
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	setHdr(req.Header, "X-Tenant-Id", cc.tenant)
	setHdr(req.Header, "X-End-User-Id", cc.endUser)
	setHdr(req.Header, "X-Trace-Id", cc.traceID)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ArtifactInfo{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ArtifactInfo{}, err
	}
	if resp.StatusCode >= 400 {
		return ArtifactInfo{}, parseAPIError(resp, raw)
	}
	var out ArtifactInfo
	if err := json.Unmarshal(raw, &out); err != nil {
		return ArtifactInfo{}, fmt.Errorf("apex: decode upload response: %w", err)
	}
	return out, nil
}

func (c *Client) DownloadArtifact(ctx context.Context, key string, opts ...CallOption) (io.ReadCloser, string, string, error) {
	resp, err := c.send(ctx, c.httpClient, "GET", "/rpc/v1/files/artifacts/download?key="+url.QueryEscape(key), nil, "", true, opts)
	if err != nil {
		return nil, "", "", err
	}
	var filename string
	if _, params, perr := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); perr == nil {
		filename = params["filename"]
	}
	return resp.Body, resp.Header.Get("Content-Type"), filename, nil
}

// VerifyWebhookSignature validates X-Apex-Signature-256 against secret, timestamp, and raw body.
func VerifyWebhookSignature(secret, timestamp string, body []byte, signatureHeader string) bool {
	if secret == "" || signatureHeader == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	return hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(trim(signatureHeader)))
}
