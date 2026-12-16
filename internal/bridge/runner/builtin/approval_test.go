package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestBuiltinRunnerToolApprovalApproveAndReject(t *testing.T) {
	runCase := func(t *testing.T, approve bool) (markerExists bool, finalText string) {
		t.Helper()
		ws := t.TempDir()
		marker := filepath.Join(ws, "approved.txt")
		var step atomic.Int32
		llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := step.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n == 1 {
				args, _ := json.Marshal(map[string]any{"command": "echo ok > " + marker})
				chunk := map[string]any{
					"choices": []any{map[string]any{
						"delta": map[string]any{
							"tool_calls": []any{map[string]any{
								"index": 0, "id": "call_1", "type": "function",
								"function": map[string]any{"name": "run_shell", "arguments": string(args)},
							}},
						},
					}},
				}
				b, _ := json.Marshal(chunk)
				fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
				return
			}
			// Echo back whether the tool result contained "rejected".
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			reply := "executed"
			for _, m := range body.Messages {
				if m.Role == "tool" && strings.Contains(m.Content, "rejected") {
					reply = "was_rejected"
				}
			}
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
		}))
		defer llm.Close()

		cfg := bridgecfg.Config{
			WorkspaceDir:  ws,
			Runner:        "builtin-react",
			ApprovalTools: []string{"run_shell"},
			Model:         bridgecfg.ModelConfig{BaseURL: llm.URL, Model: "test-model", Protocol: "openai-completions"},
		}
		r := New(cfg, nil)
		broker := runtime.NewApprovalBroker()
		ctx := runtime.WithApprovalBroker(context.Background(), broker)

		var out strings.Builder
		var sawReq atomic.Bool
		emit := func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventApprovalRequest {
				sawReq.Store(true)
				go func(id string) {
					time.Sleep(10 * time.Millisecond)
					broker.Resolve(id, runtime.ApprovalDecision{Approved: approve, Reason: "policy check"})
				}(ev.ApprovalID)
			}
			if ev.Type == protocol.EventDelta {
				out.WriteString(ev.Content)
			}
		}
		if err := r.HandleTurn(ctx, "req-apr-1", "s1", "run command", "", emit); err != nil {
			t.Fatalf("HandleTurn: %v", err)
		}
		if !sawReq.Load() {
			t.Fatal("expected EventApprovalRequest to be emitted")
		}
		_, statErr := os.Stat(marker)
		return statErr == nil, out.String()
	}

	if exists, text := runCase(t, false); exists || text != "was_rejected" {
		t.Fatalf("reject case: expected marker=false text=was_rejected, got exists=%v text=%q", exists, text)
	}
	if exists, text := runCase(t, true); !exists || text != "executed" {
		t.Fatalf("approve case: expected marker=true text=executed, got exists=%v text=%q", exists, text)
	}
}

func TestBuiltinRunnerToolPermissionDenySkipsApprovalAndExecution(t *testing.T) {
	ws := t.TempDir()
	marker := filepath.Join(ws, "denied.txt")
	var step atomic.Int32
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			args, _ := json.Marshal(map[string]any{"command": "echo nope > " + marker})
			chunk := map[string]any{
				"choices": []any{map[string]any{
					"delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "call_deny", "type": "function",
							"function": map[string]any{"name": "run_shell", "arguments": string(args)},
						}},
					},
				}},
			}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := "unexpected"
		for _, m := range body.Messages {
			if m.Role == "tool" && strings.Contains(m.Content, "denied by tool permission policy") {
				reply = "policy_denied"
			}
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	defer llm.Close()

	cfg := bridgecfg.Config{
		WorkspaceDir:    ws,
		Runner:          "builtin-react",
		ToolPermissions: map[string]string{"run_shell": "deny"},
		Model:           bridgecfg.ModelConfig{BaseURL: llm.URL, Model: "test-model", Protocol: "openai-completions"},
	}
	r := New(cfg, nil)
	ctx := runtime.WithApprovalBroker(context.Background(), runtime.NewApprovalBroker())
	var out strings.Builder
	var sawReq atomic.Bool
	if err := r.HandleTurn(ctx, "req-deny-1", "s1", "run command", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventApprovalRequest {
			sawReq.Store(true)
		}
		if ev.Type == protocol.EventDelta {
			out.WriteString(ev.Content)
		}
	}); err != nil {
		t.Fatalf("HandleTurn: %v", err)
	}
	if sawReq.Load() {
		t.Fatal("denied tool should NOT emit EventApprovalRequest")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("denied tool should NOT execute command")
	}
	if out.String() != "policy_denied" {
		t.Fatalf("expected policy_denied, got %q", out.String())
	}
}
