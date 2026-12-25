//go:build e2e

package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type mmE2EClient struct {
	t       *testing.T
	baseURL string
	http    *http.Client
}

func newMME2EClient(t *testing.T) *mmE2EClient {
	t.Helper()
	pass := strings.TrimSpace(os.Getenv("APEX_E2E_PASSWORD"))
	if pass == "" {
		t.Skip("APEX_E2E_PASSWORD is required to run live E2E tests")
	}
	jar, _ := cookiejar.New(nil)
	base := cmp.Or(strings.TrimRight(strings.TrimSpace(os.Getenv("APEX_E2E_URL")), "/"), "http://127.0.0.1/platform")
	c := &mmE2EClient{t: t, baseURL: base, http: &http.Client{Jar: jar, Timeout: 120 * time.Second}}
	c.mustRPC("auth.login", M{
		"username": cmp.Or(strings.TrimSpace(os.Getenv("APEX_E2E_USER")), "admin"),
		"password": pass,
	}, "")
	return c
}

func (c *mmE2EClient) doReq(method, path string, body io.Reader, contentType string, headers map[string]string, useCookies bool) (int, http.Header, []byte) {
	c.t.Helper()
	return c.doReqCtx(c.t.Context(), method, path, body, contentType, headers, useCookies)
}

func (c *mmE2EClient) doReqCtx(ctx context.Context, method, path string, body io.Reader, contentType string, headers map[string]string, useCookies bool) (int, http.Header, []byte) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		c.t.Fatalf("new req %s %s: %v", method, path, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	hc := c.http
	if !useCookies {
		hc = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		c.t.Fatalf("http %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, resp.Header, raw
}

func (c *mmE2EClient) mustRPC(method string, payload any, apiKey string) map[string]any {
	c.t.Helper()
	raw, _ := json.Marshal(payload)
	hdrs := map[string]string{}
	useCookies := apiKey == ""
	if apiKey != "" {
		hdrs["Authorization"] = "Bearer " + apiKey
	}
	st, _, body := c.doReq(http.MethodPost, "/rpc/v1/"+method, bytes.NewReader(raw), "application/json", hdrs, useCookies)
	if st != http.StatusOK {
		c.t.Fatalf("RPC %s: HTTP %d body=%s", method, st, body)
	}
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil || !env.OK {
		c.t.Fatalf("RPC %s failed: err=%v body=%s", method, err, body)
	}
	return env.Data
}

func (c *mmE2EClient) uploadFile(filename string, data []byte, task, apiKey string) (int, []byte) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if task != "" {
		_ = mw.WriteField("task", task)
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		c.t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	hdrs := map[string]string{}
	useCookies := apiKey == ""
	if apiKey != "" {
		hdrs["Authorization"] = "Bearer " + apiKey
	}
	st, _, body := c.doReq(http.MethodPost, "/rpc/v1/files/upload", &buf, mw.FormDataContentType(), hdrs, useCookies)
	return st, body
}

func makeRedPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, red)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeSamplePDF() []byte {
	stream := "BT /F1 16 Tf 36 720 Td (INVOICE-2026-8842 TOTAL USD 128.50) Tj ET\n"
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>\nendobj\n",
		"4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
		fmt.Sprintf("5 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream), stream),
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = b.Len()
		b.WriteString(obj)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return []byte(b.String())
}

func extractJSONObject(raw string) (map[string]any, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "```"))
		}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func TestE2EMultimodalAndStructuredOutput(t *testing.T) {
	c := newMME2EClient(t)

	// 1. Discover target model config.
	modelID := strings.TrimSpace(os.Getenv("APEX_E2E_MODEL_ID"))
	if modelID == "" {
		ml := c.mustRPC("model.list", M{}, "")
		models, _ := ml["models"].([]any)
		for _, item := range models {
			m, _ := item.(map[string]any)
			id, _ := m["id"].(string)
			if id == "" {
				continue
			}
			if modelID == "" {
				modelID = id
			}
			if isDef, _ := m["is_default"].(bool); isDef {
				modelID = id
				break
			}
		}
	}
	if modelID == "" {
		t.Fatal("no model config available in target environment")
	}

	// 2. Create temporary tool-free multimodal test agent + invoke-scoped API key.
	agentName := fmt.Sprintf("e2e-mm-%d", time.Now().Unix()%100000)
	c.mustRPC("agent.create", M{
		"name":            agentName,
		"runner":          "builtin-react",
		"model_config_id": modelID,
		"tool_preset":     "none",
		"system_prompt":   "你是多模态识别与审核助手。严格遵循用户指定的 JSON 格式要求，直接输出合法 JSON，不附加多余解释。",
	}, "")
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		raw, _ := json.Marshal(M{"task": agentName})
		c.doReqCtx(cleanCtx, http.MethodPost, "/rpc/v1/agent.delete", bytes.NewReader(raw), "application/json", nil, true)
	})

	keyResp := c.mustRPC("apiKey.create", M{
		"name":           agentName + "-invoke",
		"scopes":         []string{"invoke"},
		"allowed_agents": []string{agentName},
	}, "")
	invokeKey, _ := keyResp["plaintext"].(string)
	keyObj, _ := keyResp["key"].(map[string]any)
	keyID, _ := keyObj["id"].(string)
	if invokeKey == "" || keyID == "" {
		t.Fatalf("apiKey.create missing plaintext/id: %+v", keyResp)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		raw, _ := json.Marshal(M{"id": keyID})
		c.doReqCtx(cleanCtx, http.MethodPost, "/rpc/v1/apiKey.revoke", bytes.NewReader(raw), "application/json", nil, true)
	})

	// 3. Upload PNG & PDF using invoke-scoped API key, reject unsupported .txt, verify sandboxed inline download.
	pngBytes := makeRedPNG(t)
	st, body := c.uploadFile("red-box.png", pngBytes, agentName, invokeKey)
	if st != http.StatusOK {
		t.Fatalf("upload png failed: HTTP %d body=%s", st, body)
	}
	var pngArt struct {
		Key         string `json:"key"`
		ContentType string `json:"content_type"`
	}
	if err := json.Unmarshal(body, &pngArt); err != nil || pngArt.Key == "" || pngArt.ContentType != "image/png" {
		t.Fatalf("unexpected png upload artifact: %s", body)
	}

	pdfBytes := makeSamplePDF()
	st, body = c.uploadFile("invoice-8842.pdf", pdfBytes, agentName, invokeKey)
	if st != http.StatusOK {
		t.Fatalf("upload pdf failed: HTTP %d body=%s", st, body)
	}
	var pdfArt struct {
		Key         string `json:"key"`
		ContentType string `json:"content_type"`
	}
	if err := json.Unmarshal(body, &pdfArt); err != nil || pdfArt.Key == "" || pdfArt.ContentType != "application/pdf" {
		t.Fatalf("unexpected pdf upload artifact: %s", body)
	}

	if badSt, badBody := c.uploadFile("bad.txt", []byte("plain text"), agentName, invokeKey); badSt != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported txt upload, got %d body=%s", badSt, badBody)
	}

	dlSt, dlHdr, dlBody := c.doReq(http.MethodGet, "/rpc/v1/files/artifacts/download?inline=1&key="+url.QueryEscape(pngArt.Key), nil, "", map[string]string{"Authorization": "Bearer " + invokeKey}, false)
	if dlSt != http.StatusOK || dlHdr.Get("X-Content-Type-Options") != "nosniff" || dlHdr.Get("Content-Security-Policy") != "sandbox" || !bytes.Equal(dlBody, pngBytes) {
		t.Fatalf("inline download security/content mismatch: st=%d nosniff=%q csp=%q bytes=%d", dlSt, dlHdr.Get("X-Content-Type-Options"), dlHdr.Get("Content-Security-Policy"), len(dlBody))
	}

	// 4. RPC agent.invoke with uploaded PNG + response_format json_schema -> valid JSON, source=api_invoke, persisted user attachment.
	invData := c.mustRPC("agent.invoke", M{
		"task":       agentName,
		"session_id": "s-ocr-rpc",
		"message":    "识别图片主色调并按 JSON Schema 输出。",
		"attachments": []M{
			{"artifact_key": pngArt.Key},
		},
		"response_format": M{
			"type": "json_schema",
			"json_schema": M{
				"name":   "color_check",
				"strict": true,
				"schema": M{
					"type": "object",
					"properties": M{
						"dominant_color": M{"type": "string"},
						"is_red":         M{"type": "boolean"},
					},
					"required":             []string{"dominant_color", "is_red"},
					"additionalProperties": false,
				},
			},
		},
	}, invokeKey)
	invContent, _ := invData["content"].(string)
	invRunID, _ := invData["run_id"].(string)
	parsedJSON, err := extractJSONObject(invContent)
	if err != nil {
		t.Fatalf("agent.invoke response_format did not return valid JSON: err=%v content=%q", err, invContent)
	}
	if _, ok := parsedJSON["dominant_color"]; !ok {
		t.Fatalf("agent.invoke JSON missing dominant_color: %+v", parsedJSON)
	}
	if isRed, ok := parsedJSON["is_red"].(bool); !ok || !isRed {
		t.Fatalf("expected vision model to detect red square (is_red=true), got %+v", parsedJSON)
	}
	rpcRun := c.mustRPC("run.get", M{"id": invRunID}, "")
	if src, _ := rpcRun["source"].(string); src != "api_invoke" {
		t.Fatalf("RPC API-key invoke source = %q, want api_invoke", src)
	}
	if tc, _ := rpcRun["tool_call_count"].(float64); tc != 0 {
		t.Fatalf("expected 0 tool calls for tool-free OCR invoke, got %v", tc)
	}
	msgData := c.mustRPC("session.messages", M{"task": agentName, "session_id": "s-ocr-rpc"}, "")
	msgs, _ := msgData["messages"].([]any)
	if len(msgs) < 2 {
		t.Fatalf("expected persisted user+assistant messages, got %d", len(msgs))
	}
	firstMsg, _ := msgs[0].(map[string]any)
	firstArts, _ := firstMsg["artifacts"].([]any)
	if len(firstArts) != 1 {
		t.Fatalf("expected user transcript message to retain uploaded PNG artifact, got %+v", firstMsg)
	}

	// 5. Console SSE agent.invokeStream (session cookie + X-Apex-Client: web) with uploaded PNG -> source=ui_chat.
	streamPayload, _ := json.Marshal(M{
		"task":       agentName,
		"session_id": "s-ui-chat",
		"message":    "用一句话说出这张图是什么颜色。",
		"attachments": []M{
			{"artifact_key": pngArt.Key},
		},
	})
	sseReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, c.baseURL+"/rpc/v1/agent.invokeStream", bytes.NewReader(streamPayload))
	if err != nil {
		t.Fatalf("new SSE req: %v", err)
	}
	sseReq.Header.Set("Content-Type", "application/json")
	sseReq.Header.Set("X-Apex-Client", "web")
	sseResp, err := c.http.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE request: %v", err)
	}
	var uiRunID string
	var gotDone bool
	var curEvent string
	sc := bufio.NewScanner(sseResp.Body)
	for sc.Scan() {
		line := sc.Text()
		if ev, ok := strings.CutPrefix(line, "event:"); ok {
			curEvent = strings.TrimSpace(ev)
		} else if dataStr, ok := strings.CutPrefix(line, "data:"); ok {
			if curEvent == "run_started" {
				var startObj map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(dataStr)), &startObj) == nil {
					uiRunID, _ = startObj["run_id"].(string)
				}
			}
			if curEvent == "done" {
				gotDone = true
			}
		}
	}
	_ = sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !gotDone || uiRunID == "" {
		t.Fatalf("agent.invokeStream failed: st=%d gotDone=%v runID=%q", sseResp.StatusCode, gotDone, uiRunID)
	}
	uiRun := c.mustRPC("run.get", M{"id": uiRunID}, "")
	if src, _ := uiRun["source"].(string); src != "ui_chat" {
		t.Fatalf("console stream source = %q, want ui_chat", src)
	}

	// 6. OpenAI /v1/chat/completions non-streaming + streaming with image_url data URI & response_format=json_object.
	oaiReqBody := M{
		"model": "task:" + agentName,
		"messages": []M{
			{
				"role": "user",
				"content": []M{
					{"type": "text", "text": `返回 JSON 对象 {"color":"red"} 描述图片主色调。`},
					{"type": "image_url", "image_url": M{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)}},
				},
			},
		},
		"response_format": M{"type": "json_object"},
	}
	rawOAI, _ := json.Marshal(oaiReqBody)
	oaiSt, _, oaiBody := c.doReq(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawOAI), "application/json", map[string]string{"Authorization": "Bearer " + invokeKey}, false)
	if oaiSt != http.StatusOK {
		t.Fatalf("OpenAI non-stream failed: HTTP %d body=%s", oaiSt, oaiBody)
	}
	var oaiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Apex struct {
			RunID string `json:"run_id"`
		} `json:"apex"`
	}
	if err := json.Unmarshal(oaiBody, &oaiResp); err != nil || len(oaiResp.Choices) == 0 || oaiResp.Apex.RunID == "" {
		t.Fatalf("unexpected OpenAI response: %s", oaiBody)
	}
	if _, err := extractJSONObject(oaiResp.Choices[0].Message.Content); err != nil {
		t.Fatalf("OpenAI json_object reply not valid JSON: %v content=%q", err, oaiResp.Choices[0].Message.Content)
	}
	oaiRun := c.mustRPC("run.get", M{"id": oaiResp.Apex.RunID}, "")
	if src, _ := oaiRun["source"].(string); src != "openai" {
		t.Fatalf("OpenAI non-stream source = %q, want openai", src)
	}

	// OpenAI streaming check.
	oaiReqBody["stream"] = true
	rawOAIStream, _ := json.Marshal(oaiReqBody)
	osSt, _, osBody := c.doReq(http.MethodPost, "/v1/chat/completions", bytes.NewReader(rawOAIStream), "application/json", map[string]string{"Authorization": "Bearer " + invokeKey}, false)
	if osSt != http.StatusOK || !strings.Contains(string(osBody), "data: [DONE]") {
		t.Fatalf("OpenAI stream failed: HTTP %d body=%s", osSt, osBody)
	}

	// 7. Live OpenAPI schema check.
	oaSt, _, oaBody := c.doReq(http.MethodGet, "/rpc/v1/openapi.json?lang=zh", nil, "", nil, false)
	if oaSt != http.StatusOK || !strings.Contains(string(oaBody), `"attachments"`) || !strings.Contains(string(oaBody), `"response_format"`) {
		t.Fatalf("OpenAPI schema missing attachments/response_format: HTTP %d", oaSt)
	}
}
