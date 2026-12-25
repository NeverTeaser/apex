package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestMultimodalWireAllProtocols(t *testing.T) {
	atts := []LLMAttachment{
		{Kind: "image", MimeType: "image/png", Filename: "invoice.png", DataBase64: "iVBORw0KGgo="},
		{Kind: "pdf", MimeType: "application/pdf", Filename: "contract.pdf", DataBase64: "JVBERi0xLjQ="},
	}
	strict := true
	rf := &protocol.ResponseFormat{
		Type: "json_schema",
		JSONSchema: &protocol.ResponseFormatJSONSchema{
			Name:   "ocr_result",
			Strict: &strict,
			Schema: map[string]any{"type": "object", "properties": map[string]any{"total": map[string]any{"type": "number"}}},
		},
	}
	msgs := []LLMMessage{
		{Role: "system", Content: "You are an OCR assistant."},
		{Role: "user", Content: "Extract fields", Attachments: atts},
	}

	t.Run("openai-completions", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"total\\\":99}\"}}]}\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ModelCfg:       bridgecfg.ModelConfig{Protocol: "openai-completions", BaseURL: srv.URL, Model: "gpt-4o"},
			Messages:       msgs,
			ResponseFormat: rf,
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || msg.Content != `{"total":99}` {
			t.Fatalf("unexpected openai chat result: msg=%+v err=%v", msg, err)
		}
		raw, _ := json.Marshal(got)
		body := string(raw)
		for _, want := range []string{`"type":"image_url"`, `data:image/png;base64,iVBORw0KGgo=`, `"type":"file"`, `data:application/pdf;base64,JVBERi0xLjQ=`, `"response_format"`, `"name":"ocr_result"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("openai chat payload missing %s: %s", want, body)
			}
		}
	})

	t.Run("anthropic-messages", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"total\\\":42}\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		defer srv.Close()
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ModelCfg:       bridgecfg.ModelConfig{Protocol: "anthropic-messages", BaseURL: srv.URL, Model: "claude-sonnet"},
			Messages:       msgs,
			ResponseFormat: rf,
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || msg.Content != `{"total":42}` {
			t.Fatalf("unexpected anthropic result: msg=%+v err=%v", msg, err)
		}
		raw, _ := json.Marshal(got)
		body := string(raw)
		for _, want := range []string{`"type":"image"`, `"media_type":"image/png"`, `"type":"document"`, `"media_type":"application/pdf"`, `JSON Schema (ocr_result)`} {
			if !strings.Contains(body, want) {
				t.Fatalf("anthropic payload missing %s: %s", want, body)
			}
		}
	})

	t.Run("openai-responses", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"total\\\":7}\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		}))
		defer srv.Close()
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ModelCfg:       bridgecfg.ModelConfig{Protocol: "openai-responses", BaseURL: srv.URL, Model: "gpt-5"},
			Messages:       msgs,
			ResponseFormat: rf,
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || msg.Content != `{"total":7}` {
			t.Fatalf("unexpected responses result: msg=%+v err=%v", msg, err)
		}
		raw, _ := json.Marshal(got)
		body := string(raw)
		for _, want := range []string{`"type":"input_image"`, `"type":"input_file"`, `"filename":"contract.pdf"`, `"text":{"format":{"name":"ocr_result"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("responses payload missing %s: %s", want, body)
			}
		}
	})
}
