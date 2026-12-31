package sdk

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
)

// SandboxClient provides a focused client for standalone sandbox execution, templates,
// live instance observability, and versioned persistent file storage without exposing Agent concepts.
type SandboxClient struct {
	client *Client
}

// NewSandboxClient constructs a standalone sandbox and storage client.
func NewSandboxClient(baseURL string, opts ...Option) *SandboxClient {
	return &SandboxClient{client: New(baseURL, opts...)}
}

// Sandbox returns a SandboxClient view backed by this Client's transport and credentials.
func (c *Client) Sandbox() *SandboxClient {
	return &SandboxClient{client: c}
}

func (s *SandboxClient) ListTemplates(ctx context.Context, opts ...CallOption) ([]SandboxTemplate, error) {
	return rpcField[[]SandboxTemplate](ctx, s.client, "sandboxTemplate.list", nil, "items", opts...)
}

func (s *SandboxClient) GetTemplate(ctx context.Context, name string, opts ...CallOption) (SandboxTemplate, error) {
	return rpc[SandboxTemplate](ctx, s.client, "sandboxTemplate.get", map[string]any{"name": name}, opts...)
}

func (s *SandboxClient) UpsertTemplate(ctx context.Context, req UpsertSandboxTemplateRequest, opts ...CallOption) (SandboxTemplate, error) {
	return rpc[SandboxTemplate](ctx, s.client, "sandboxTemplate.upsert", req, opts...)
}

func (s *SandboxClient) DeleteTemplate(ctx context.Context, name string, opts ...CallOption) error {
	return s.client.CallRPC(ctx, "sandboxTemplate.delete", map[string]any{"name": name}, nil, opts...)
}

func (s *SandboxClient) Exec(ctx context.Context, req SandboxExecRequest, opts ...CallOption) (SandboxExecution, error) {
	return rpc[SandboxExecution](ctx, s.client, "sandbox.exec", req, opts...)
}

func (s *SandboxClient) Status(ctx context.Context, execID string, opts ...CallOption) (SandboxExecution, error) {
	return rpc[SandboxExecution](ctx, s.client, "sandbox.status", map[string]any{"exec_id": execID}, opts...)
}

func (s *SandboxClient) ListExecutions(ctx context.Context, limit int, opts ...CallOption) ([]SandboxExecution, error) {
	params := map[string]any{}
	if limit > 0 {
		params["limit"] = limit
	}
	return rpcField[[]SandboxExecution](ctx, s.client, "sandbox.list", params, "executions", opts...)
}

func (s *SandboxClient) Cancel(ctx context.Context, execID string, opts ...CallOption) (SandboxExecution, error) {
	return rpc[SandboxExecution](ctx, s.client, "sandbox.cancel", map[string]any{"exec_id": execID}, opts...)
}

func (s *SandboxClient) Stream(ctx context.Context, execID string, onEvent func(StreamEvent) error, opts ...CallOption) error {
	return s.client.readSSE(ctx, "POST", "/rpc/v1/sandbox.stream", map[string]any{"exec_id": execID}, onEvent, opts...)
}

func (s *SandboxClient) ListInstances(ctx context.Context, opts ...CallOption) ([]SandboxInstance, error) {
	return rpcField[[]SandboxInstance](ctx, s.client, "sandbox.instances", nil, "instances", opts...)
}

func (s *SandboxClient) GetInstance(ctx context.Context, taskName string, opts ...CallOption) (SandboxInstanceDetail, error) {
	return rpc[SandboxInstanceDetail](ctx, s.client, "sandbox.instance", map[string]any{"task_name": taskName}, opts...)
}

func (s *SandboxClient) DestroyInstance(ctx context.Context, taskName string, opts ...CallOption) error {
	return s.client.CallRPC(ctx, "sandbox.destroy", map[string]any{"task_name": taskName}, nil, opts...)
}

func (s *SandboxClient) DebugExec(ctx context.Context, req SandboxDebugExecRequest, opts ...CallOption) (SandboxDebugExecResult, error) {
	return rpc[SandboxDebugExecResult](ctx, s.client, "sandbox.debugExec", req, opts...)
}

func (s *SandboxClient) GetPolicy(ctx context.Context, opts ...CallOption) (SandboxPolicy, error) {
	return rpc[SandboxPolicy](ctx, s.client, "sandbox.getPolicy", nil, opts...)
}

func (s *SandboxClient) UpdatePolicy(ctx context.Context, req UpdateSandboxPolicyRequest, opts ...CallOption) (SandboxPolicy, error) {
	return rpc[SandboxPolicy](ctx, s.client, "sandbox.updatePolicy", req, opts...)
}

func (s *SandboxClient) ListSpaces(ctx context.Context, limit int, opts ...CallOption) ([]StorageSpace, error) {
	params := map[string]any{}
	if limit > 0 {
		params["limit"] = limit
	}
	return rpcField[[]StorageSpace](ctx, s.client, "files.spaces", params, "spaces", opts...)
}

func (s *SandboxClient) UploadInput(ctx context.Context, filename string, data []byte, opts ...CallOption) (StorageUploadInputResult, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", cmp.Or(trim(filename), "input.bin"))
	if err != nil {
		return StorageUploadInputResult{}, err
	}
	if _, err := fw.Write(data); err != nil {
		return StorageUploadInputResult{}, err
	}
	if err := mw.Close(); err != nil {
		return StorageUploadInputResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.client.baseURL+"/rpc/v1/sandbox/files/upload", &buf)
	if err != nil {
		return StorageUploadInputResult{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	cc := callConfig{s.client.tenant, s.client.endUser, s.client.traceID}
	for _, opt := range opts {
		if opt != nil {
			opt(&cc)
		}
	}
	if s.client.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.client.apiKey)
	}
	setHdr(req.Header, "X-Tenant-Id", cc.tenant)
	setHdr(req.Header, "X-End-User-Id", cc.endUser)
	setHdr(req.Header, "X-Trace-Id", cc.traceID)
	resp, err := s.client.httpClient.Do(req)
	if err != nil {
		return StorageUploadInputResult{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return StorageUploadInputResult{}, err
	}
	if resp.StatusCode >= 400 {
		return StorageUploadInputResult{}, parseAPIError(resp, raw)
	}
	var env struct {
		OK   *bool           `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	payload := raw
	if json.Unmarshal(raw, &env) == nil && len(env.Data) > 0 && string(env.Data) != "null" {
		payload = env.Data
	}
	var out StorageUploadInputResult
	if err := json.Unmarshal(payload, &out); err != nil {
		return StorageUploadInputResult{}, fmt.Errorf("apex: decode sandbox upload response: %w", err)
	}
	return out, nil
}

func (s *SandboxClient) ListFiles(ctx context.Context, req StorageListRequest, opts ...CallOption) (StorageListResult, error) {
	return rpc[StorageListResult](ctx, s.client, "files.list", req, opts...)
}

func (s *SandboxClient) ReadFile(ctx context.Context, req StorageReadRequest, opts ...CallOption) (StorageReadResult, error) {
	return rpc[StorageReadResult](ctx, s.client, "files.read", req, opts...)
}

func (s *SandboxClient) WriteFile(ctx context.Context, req StorageWriteRequest, opts ...CallOption) (StorageWriteResult, error) {
	return rpc[StorageWriteResult](ctx, s.client, "files.write", req, opts...)
}

func (s *SandboxClient) DeleteFile(ctx context.Context, req StorageDeleteRequest, opts ...CallOption) (StorageDeleteResult, error) {
	return rpc[StorageDeleteResult](ctx, s.client, "files.delete", req, opts...)
}

func (s *SandboxClient) PublishFile(ctx context.Context, req StoragePublishRequest, opts ...CallOption) (ArtifactInfo, error) {
	return rpc[ArtifactInfo](ctx, s.client, "files.publish", req, opts...)
}

func (s *SandboxClient) DownloadArtifact(ctx context.Context, key string, opts ...CallOption) (io.ReadCloser, string, string, error) {
	return s.client.DownloadArtifact(ctx, key, opts...)
}
