package httpapi

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestFullStackMultimodalE2EAcrossAllProtocols(t *testing.T) {
	ctx := t.Context()

	// Capture upstream wire payloads for all 3 LLM protocols.
	var mu sync.Mutex
	captured := map[string]map[string]any{}
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		mu.Lock()
		captured[r.URL.Path] = req
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		switch r.URL.Path {
		case "/v1/chat/completions":
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"ok\\\":true,\\\"proto\\\":\\\"openai-chat\\\"}\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":120,\"completion_tokens\":18}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		case "/v1/messages":
			fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":110}}}\n\n")
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"ok\\\":true,\\\"proto\\\":\\\"anthropic\\\"}\"}}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":16}}\n\n")
			fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		case "/v1/responses":
			fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"ok\\\":true,\\\"proto\\\":\\\"responses\\\"}\"}\n\n")
			fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":130,\"output_tokens\":15}}}\n\n")
		default:
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer mockLLM.Close()

	ax := testutil.NewMemAX()
	obj := testutil.NewMemObj()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	meta.Users["u-admin"] = domain.User{ID: "u-admin", Username: "admin", Role: "admin"}
	meta.Users["u-caller"] = domain.User{ID: "u-caller", Username: "caller", Role: "member"}
	meta.Members["default:u-admin"] = domain.TenantMember{TenantID: "default", UserID: "u-admin", Role: "admin"}
	meta.Members["default:u-caller"] = domain.TenantMember{TenantID: "default", UserID: "u-caller", Role: "caller"}
	meta.AddKey("kak_e2e_multimodal_invoke_01", domain.APIKey{
		ID: "key-mm", UserID: "u-caller", TenantID: "default",
		Scopes: []string{"invoke"}, AllowedAgents: []string{"*"},
	})
	meta.Models["m-openai"] = domain.ModelConfig{
		ID: "m-openai", Name: "OpenAI Vision", APIProtocol: "openai-completions",
		BaseURL: mockLLM.URL + "/v1", ModelID: "gpt-4o", GatewayName: "gw-1", IsShared: true,
	}
	meta.Models["m-anthropic"] = domain.ModelConfig{
		ID: "m-anthropic", Name: "Claude Vision", APIProtocol: "anthropic-messages",
		BaseURL: mockLLM.URL, ModelID: "claude-sonnet", GatewayName: "gw-1", IsShared: true,
	}
	meta.Models["m-responses"] = domain.ModelConfig{
		ID: "m-responses", Name: "Responses Vision", APIProtocol: "openai-responses",
		BaseURL: mockLLM.URL + "/v1", ModelID: "gpt-5", GatewayName: "gw-1", IsShared: true, IsDefault: true,
	}

	svc := service.NewHubService(
		config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1"},
		ax, nil, obj, service.NewSessionHub(), nil, "",
	).WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(16, nil))

	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	for _, spec := range []struct{ name, modelID string }{
		{"ocr-openai", "m-openai"},
		{"ocr-anthropic", "m-anthropic"},
		{"ocr-responses", "m-responses"},
	} {
		if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
			Name: spec.name, Runner: "builtin-react", ModelConfigID: spec.modelID, GatewayName: "gw-1", ToolPreset: "none",
		}); err != nil {
			t.Fatalf("CreateTask %s: %v", spec.name, err)
		}
	}

	// Create a real session cookie for console UI chat verification.
	sessToken := "tok_console_e2e_session_001"
	sum := sha256.Sum256([]byte(sessToken))
	if err := meta.CreateSession(ctx, domain.UserSession{
		UserID: "u-admin", TokenHash: hex.EncodeToString(sum[:]),
		ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	srv := httptest.NewServer(NewServer(svc, nil, nil).Handler())
	defer srv.Close()
	hc := srv.Client()

	const invokeAuth = "Bearer kak_e2e_multimodal_invoke_01"
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")

	upload := func(fname string, data []byte, task string) (int, []byte) {
		body, ct := buildFileMultipart(t, "file", fname, data, map[string]string{"task": task})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/rpc/v1/files/upload", body)
		req.Header.Set("Authorization", invokeAuth)
		req.Header.Set("Content-Type", ct)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatalf("upload %s: %v", fname, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// 1. Upload PNG + PDF with invoke-only key; reject unsupported file; check inline download headers.
	st, raw := upload("receipt.png", pngBytes, "ocr-openai")
	if st != http.StatusOK {
		t.Fatalf("upload png: %d %s", st, raw)
	}
	var pngArt protocol.ArtifactInfo
	_ = json.Unmarshal(raw, &pngArt)
	st, raw = upload("invoice.pdf", pdfBytes, "ocr-openai")
	if st != http.StatusOK {
		t.Fatalf("upload pdf: %d %s", st, raw)
	}
	var pdfArt protocol.ArtifactInfo
	_ = json.Unmarshal(raw, &pdfArt)
	if badSt, _ := upload("bad.txt", []byte("nope"), "ocr-openai"); badSt != http.StatusBadRequest {
		t.Fatalf("expected 400 for txt upload, got %d", badSt)
	}
	dlReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/rpc/v1/files/artifacts/download?inline=1&key="+url.QueryEscape(pngArt.Key), nil)
	dlReq.Header.Set("Authorization", invokeAuth)
	dlResp, err := hc.Do(dlReq)
	if err != nil {
		t.Fatalf("download artifact: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || dlResp.Header.Get("X-Content-Type-Options") != "nosniff" || dlResp.Header.Get("Content-Security-Policy") != "sandbox" || !bytes.Equal(dlBytes, pngBytes) {
		t.Fatalf("inline download failed: st=%d nosniff=%q csp=%q", dlResp.StatusCode, dlResp.Header.Get("X-Content-Type-Options"), dlResp.Header.Get("Content-Security-Policy"))
	}

	// 2. End-to-end RPC agent.invoke with uploaded PNG + PDF + json_schema across ALL 3 protocols.
	rf := map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "ocr_result",
			"strict": true,
			"schema": map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}},
		},
	}
	for _, tc := range []struct{ task, path, wantProto string }{
		{"ocr-openai", "/v1/chat/completions", "openai-chat"},
		{"ocr-anthropic", "/v1/messages", "anthropic"},
		{"ocr-responses", "/v1/responses", "responses"},
	} {
		// Upload per-agent so task ACL matches.
		_, pRaw := upload("doc.png", pngBytes, tc.task)
		_, dRaw := upload("doc.pdf", pdfBytes, tc.task)
		var pArt, dArt protocol.ArtifactInfo
		_ = json.Unmarshal(pRaw, &pArt)
		_ = json.Unmarshal(dRaw, &dArt)

		payload, _ := json.Marshal(map[string]any{
			"task":            tc.task,
			"session_id":      "s-" + tc.wantProto,
			"message":         "提取图片与 PDF 字段",
			"attachments":     []map[string]any{{"artifact_key": pArt.Key}, {"artifact_key": dArt.Key}},
			"response_format": rf,
		})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/rpc/v1/agent.invoke", bytes.NewReader(payload))
		req.Header.Set("Authorization", invokeAuth)
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatalf("invoke %s: %v", tc.task, err)
		}
		respBody, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(respBody), tc.wantProto) {
			t.Fatalf("invoke %s failed: st=%d body=%s", tc.task, resp.StatusCode, respBody)
		}
	}

	// Verify wire payloads received by all 3 upstream protocols.
	mu.Lock()
	oaiWire, _ := json.Marshal(captured["/v1/chat/completions"])
	anthWire, _ := json.Marshal(captured["/v1/messages"])
	respWire, _ := json.Marshal(captured["/v1/responses"])
	mu.Unlock()
	if !strings.Contains(string(oaiWire), `"image_url"`) || !strings.Contains(string(oaiWire), `"file"`) || !strings.Contains(string(oaiWire), `"json_schema"`) {
		t.Fatalf("openai-completions wire missing multimodal/response_format: %s", oaiWire)
	}
	if !strings.Contains(string(anthWire), `"image"`) || !strings.Contains(string(anthWire), `"document"`) || !strings.Contains(string(anthWire), `ocr_result`) {
		t.Fatalf("anthropic-messages wire missing multimodal/schema prompt: %s", anthWire)
	}
	if !strings.Contains(string(respWire), `"input_image"`) || !strings.Contains(string(respWire), `"input_file"`) || !strings.Contains(string(respWire), `"json_schema"`) {
		t.Fatalf("openai-responses wire missing multimodal/text.format: %s", respWire)
	}
	if len(ax.Tasks) != 0 {
		t.Fatalf("expected 0 sandbox tasks booted for tool-free multimodal turns, got %d", len(ax.Tasks))
	}

	// Verify user attachments persisted on transcript.
	msgs, err := meta.ListTranscript(ctx, "default", "ocr-openai", "s-openai-chat", 10)
	if err != nil || len(msgs) != 2 || len(msgs[0].Artifacts) != 2 {
		t.Fatalf("expected 2 user attachments persisted in transcript, got err=%v msgs=%+v", err, msgs)
	}

	// 3. Console SSE agent.invokeStream with session cookie + X-Apex-Client: web -> records source=ui_chat.
	ssePayload, _ := json.Marshal(map[string]any{
		"task":       "ocr-responses",
		"session_id": "s-console",
		"message":    "识别图片",
		"attachments": []map[string]any{
			{"data_base64": base64.StdEncoding.EncodeToString(pngBytes), "mime_type": "image/png", "filename": "clip.png"},
		},
	})
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/rpc/v1/agent.invokeStream", bytes.NewReader(ssePayload))
	sseReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sessToken})
	sseReq.Header.Set("Content-Type", "application/json")
	sseReq.Header.Set("X-Apex-Client", "web")
	sseResp, err := hc.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE invokeStream: %v", err)
	}
	var uiRunID string
	var gotDone bool
	var evType string
	sc := bufio.NewScanner(sseResp.Body)
	for sc.Scan() {
		line := sc.Text()
		if ev, ok := strings.CutPrefix(line, "event:"); ok {
			evType = strings.TrimSpace(ev)
		} else if d, ok := strings.CutPrefix(line, "data:"); ok {
			if evType == "run_started" {
				var obj map[string]any
				_ = json.Unmarshal([]byte(strings.TrimSpace(d)), &obj)
				uiRunID, _ = obj["run_id"].(string)
			}
			if evType == "done" {
				gotDone = true
			}
		}
	}
	_ = sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !gotDone || uiRunID == "" {
		t.Fatalf("console SSE failed: st=%d done=%v runID=%q", sseResp.StatusCode, gotDone, uiRunID)
	}
	if run, ok := meta.Runs[uiRunID]; !ok || run.Source != domain.RunSourceUIChat {
		t.Fatalf("expected console SSE run source=%q, got %+v", domain.RunSourceUIChat, run)
	}

	// 4. OpenAI /v1/chat/completions non-streaming + streaming with image_url data URI + response_format -> source=openai.
	oaiPayload := map[string]any{
		"model": "task:ocr-openai",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "Extract JSON"},
					{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)}},
				},
			},
		},
		"response_format": map[string]any{"type": "json_object"},
	}
	rawOAI, _ := json.Marshal(oaiPayload)
	oaiReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/chat/completions", bytes.NewReader(rawOAI))
	oaiReq.Header.Set("Authorization", invokeAuth)
	oaiReq.Header.Set("Content-Type", "application/json")
	oaiResp, err := hc.Do(oaiReq)
	if err != nil {
		t.Fatalf("OpenAI non-stream: %v", err)
	}
	oaiBody, _ := io.ReadAll(oaiResp.Body)
	_ = oaiResp.Body.Close()
	var parsedOAI struct {
		Apex struct {
			RunID string `json:"run_id"`
		} `json:"apex"`
	}
	_ = json.Unmarshal(oaiBody, &parsedOAI)
	if oaiResp.StatusCode != http.StatusOK || parsedOAI.Apex.RunID == "" {
		t.Fatalf("OpenAI non-stream failed: st=%d body=%s", oaiResp.StatusCode, oaiBody)
	}
	if run, ok := meta.Runs[parsedOAI.Apex.RunID]; !ok || run.Source != domain.RunSourceOpenAI {
		t.Fatalf("expected OpenAI run source=%q, got %+v", domain.RunSourceOpenAI, run)
	}
}
