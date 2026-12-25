package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func buildFileMultipart(t *testing.T, field, filename string, data []byte, extra map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extra {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("WriteField %s: %v", k, err)
		}
	}
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("Write file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("Close multipart: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestMultimodalUploadAndInvokeRPCAndOpenAI(t *testing.T) {
	ctx := t.Context()
	ax := testutil.NewMemAX()
	obj := testutil.NewMemObj()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	meta.Users["u-caller"] = domain.User{ID: "u-caller", Username: "caller", Role: "member"}
	meta.Members["default:u-caller"] = domain.TenantMember{TenantID: "default", UserID: "u-caller", Role: "caller"}
	meta.AddKey("kak_ocr_invoke_test_001", domain.APIKey{ID: "key-ocr", UserID: "u-caller", TenantID: "default", Scopes: []string{"invoke"}, AllowedAgents: []string{"ocr-bot"}})
	hub := service.NewSessionHub()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, obj, hub, nil, "").WithMetadataStore(meta)
	handler := NewServer(svc, nil, nil).Handler()

	// Seed an online agent bridge.
	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "ocr-bot", "atespace": "default"}, "spec": map[string]any{}})
	sess, unreg := hub.RegisterBridge("default", "ocr-bot", "builtin-react")
	defer unreg()

	var captured []protocol.DownlinkMessage
	stopPump := make(chan struct{})
	donePump := make(chan struct{})
	go func() {
		defer close(donePump)
		for {
			select {
			case <-stopPump:
				return
			case msg, ok := <-sess.Downlink:
				if !ok {
					return
				}
				if msg.Type != protocol.DownlinkUserMsg {
					continue
				}
				captured = append(captured, msg)
				svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Task: "ocr-bot", Atespace: "default", ReqID: msg.ReqID, Type: protocol.EventDelta, Content: `{"total":42.5}`, Timestamp: time.Now()})
				svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Task: "ocr-bot", Atespace: "default", ReqID: msg.ReqID, Type: protocol.EventDone, Timestamp: time.Now()})
			}
		}
	}()

	// 1. Upload a PNG via POST /rpc/v1/files/upload using an invoke-scoped API key.
	const authHeader = "Bearer kak_ocr_invoke_test_001"
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
	body, ct := buildFileMultipart(t, "file", "receipt.png", pngBytes, map[string]string{"task": "ocr-bot"})
	req := httptest.NewRequest(http.MethodPost, "/rpc/v1/files/upload", body)
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload png expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var uploaded protocol.ArtifactInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("unmarshal upload response: %v", err)
	}
	if uploaded.Key == "" || uploaded.ContentType != "image/png" {
		t.Fatalf("unexpected upload artifact: %+v", uploaded)
	}

	// 2. Reject unsupported text upload.
	badBody, badCT := buildFileMultipart(t, "file", "notes.txt", []byte("hello"), nil)
	badReq := httptest.NewRequest(http.MethodPost, "/rpc/v1/files/upload", badBody)
	badReq.Header.Set("Authorization", authHeader)
	badReq.Header.Set("Content-Type", badCT)
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported file, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 3. Invoke via RPC agent.invoke with artifact_key + response_format (attachment-only message allowed).
	rpcPayload := map[string]any{
		"task":       "ocr-bot",
		"session_id": "s-ocr",
		"attachments": []map[string]any{
			{"artifact_key": uploaded.Key},
		},
		"response_format": map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "invoice_ocr",
				"strict": true,
				"schema": map[string]any{"type": "object", "properties": map[string]any{"total": map[string]any{"type": "number"}}},
			},
		},
	}
	rawRPC, _ := json.Marshal(rpcPayload)
	rpcReq := httptest.NewRequest(http.MethodPost, "/rpc/v1/agent.invoke", bytes.NewReader(rawRPC))
	rpcReq.Header.Set("Authorization", authHeader)
	rpcReq.Header.Set("Content-Type", "application/json")
	rpcRec := httptest.NewRecorder()
	handler.ServeHTTP(rpcRec, rpcReq)
	if rpcRec.Code != http.StatusOK {
		t.Fatalf("agent.invoke expected 200, got %d: %s", rpcRec.Code, rpcRec.Body.String())
	}

	// 4. Invoke via OpenAI /v1/chat/completions with image_url data URI + file + response_format.
	pdfB64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n%%EOF\n"))
	oaiPayload := map[string]any{
		"model": "task:ocr-bot",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "Extract invoice fields"},
					{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)}},
					{"type": "file", "file": map[string]any{"filename": "bill.pdf", "file_data": "data:application/pdf;base64," + pdfB64}},
				},
			},
		},
		"response_format": map[string]any{"type": "json_object"},
	}
	rawOAI, _ := json.Marshal(oaiPayload)
	oaiReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawOAI))
	oaiReq.Header.Set("Authorization", authHeader)
	oaiReq.Header.Set("Content-Type", "application/json")
	oaiRec := httptest.NewRecorder()
	handler.ServeHTTP(oaiRec, oaiReq)
	if oaiRec.Code != http.StatusOK {
		t.Fatalf("openai chat expected 200, got %d: %s", oaiRec.Code, oaiRec.Body.String())
	}

	// 5. OpenAI streaming with image_url.
	oaiPayload["stream"] = true
	rawStream, _ := json.Marshal(oaiPayload)
	streamReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawStream))
	streamReq.Header.Set("Authorization", authHeader)
	streamReq.Header.Set("Content-Type", "application/json")
	streamRec := httptest.NewRecorder()
	handler.ServeHTTP(streamRec, streamReq)
	if streamRec.Code != http.StatusOK || !strings.Contains(streamRec.Body.String(), "data: [DONE]") {
		t.Fatalf("openai stream failed: code=%d body=%s", streamRec.Code, streamRec.Body.String())
	}

	close(stopPump)
	unreg()
	<-donePump

	if len(captured) != 3 {
		t.Fatalf("expected 3 captured bridge messages, got %d", len(captured))
	}
	if len(captured[0].Attachments) != 1 || captured[0].Attachments[0].ArtifactKey != uploaded.Key {
		t.Fatalf("RPC invoke missing attachment: %+v", captured[0].Attachments)
	}
	if captured[0].ResponseFormat == nil || captured[0].ResponseFormat.Type != "json_schema" {
		t.Fatalf("RPC invoke missing response_format: %+v", captured[0].ResponseFormat)
	}
	if len(captured[1].Attachments) != 2 || captured[1].ResponseFormat == nil || captured[1].ResponseFormat.Type != "json_object" {
		t.Fatalf("OpenAI non-stream missing attachments/response_format: %+v %+v", captured[1].Attachments, captured[1].ResponseFormat)
	}
	if len(captured[2].Attachments) != 2 || captured[2].ResponseFormat == nil || captured[2].ResponseFormat.Type != "json_object" {
		t.Fatalf("OpenAI stream missing attachments/response_format: %+v %+v", captured[2].Attachments, captured[2].ResponseFormat)
	}

	// 6. Verify invoke-scoped API key is allowed to call POST /rpc/v1/files/upload.
	if !isInvokeAllowedRoute(http.MethodPost, "/rpc/v1/files/upload") {
		t.Fatal("expected POST /rpc/v1/files/upload to be allowed for invoke-scoped API keys")
	}

	// 7. Verify OpenAPI document exposes attachments and response_format on agent.invoke.
	oaReq := httptest.NewRequest(http.MethodGet, "/rpc/v1/openapi.json?lang=zh", nil)
	oaRec := httptest.NewRecorder()
	handler.ServeHTTP(oaRec, oaReq)
	oaBody, _ := io.ReadAll(oaRec.Result().Body)
	if oaRec.Code != http.StatusOK || !strings.Contains(string(oaBody), `"attachments"`) || !strings.Contains(string(oaBody), `"response_format"`) {
		t.Fatalf("expected openapi.json to include attachments & response_format, code=%d", oaRec.Code)
	}
	// 8. Verify run source classification for console chat vs API key vs OpenAI non-streaming.
	reqSess := httptest.NewRequest(http.MethodPost, "/rpc/v1/agent.invokeStream", nil)
	reqSess = reqSess.WithContext(withPrincipal(reqSess.Context(), domain.AuthPrincipal{AuthType: "session"}))
	if got := resolveInvokeStreamSource(reqSess); got != domain.RunSourceUIChat {
		t.Fatalf("session auth stream source = %q, want %q", got, domain.RunSourceUIChat)
	}
	reqKey := httptest.NewRequest(http.MethodPost, "/rpc/v1/agent.invokeStream", nil)
	reqKey.Header.Set("X-Apex-Client", "web")
	reqKey = reqKey.WithContext(withPrincipal(reqKey.Context(), domain.AuthPrincipal{AuthType: "api_key"}))
	if got := resolveInvokeStreamSource(reqKey); got != domain.RunSourceAPIInvoke {
		t.Fatalf("api_key auth stream source = %q, want %q", got, domain.RunSourceAPIInvoke)
	}
	reqWebNoAuth := httptest.NewRequest(http.MethodPost, "/rpc/v1/agent.invokeStream", nil)
	reqWebNoAuth.Header.Set("X-Apex-Client", "web")
	if got := resolveInvokeStreamSource(reqWebNoAuth); got != domain.RunSourceUIChat {
		t.Fatalf("no-auth web header stream source = %q, want %q", got, domain.RunSourceUIChat)
	}
	foundOpenAI := false
	for _, r := range meta.Runs {
		if r.Source == domain.RunSourceOpenAI {
			foundOpenAI = true
		}
	}
	if !foundOpenAI {
		t.Fatalf("expected OpenAI invoke to record source=%q, got runs=%+v", domain.RunSourceOpenAI, meta.Runs)
	}
}
