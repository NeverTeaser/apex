package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func writeSSEChatToolCall(w http.ResponseWriter, callID, toolName, argsJSON string) {
	w.Header().Set("Content-Type", "text/event-stream")
	payload, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{
			"delta": map[string]any{
				"tool_calls": []map[string]any{{
					"index": 0,
					"id":    callID,
					"type":  "function",
					"function": map[string]any{
						"name":      toolName,
						"arguments": argsJSON,
					},
				}},
			},
			"finish_reason": "tool_calls",
		}},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
}

func writeSSEChatText(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "text/event-stream")
	payload, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{
			"delta":         map[string]any{"content": content},
			"finish_reason": "stop",
		}},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
}

type echoSandboxExec struct{}

func (*echoSandboxExec) ExecuteTool(_ context.Context, req SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	if strings.Contains(req.ToolArgs, "fail-same") {
		return "exit status 1: permission denied", 1, nil
	}
	return "ok: " + req.ToolArgs, 0, nil
}

func TestRunTurn_UnlimitedDefaultStepsExceeds30(t *testing.T) {
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		if n <= 35 {
			writeSSEChatToolCall(w, fmt.Sprintf("call-%d", n), "run_shell", fmt.Sprintf(`{"command":"echo step-%d"}`, n))
			return
		}
		writeSSEChatText(w, "completed 35 distinct steps")
	}))
	defer srv.Close()

	eng := NewEngine(4, nil)
	var doneSeen bool
	var errSeen string
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-unlimited",
		Atespace:    "default",
		TaskName:    "agent-long",
		SessionID:   "s1",
		UserMessage: "run 35 distinct steps",
		MaxSteps:    0,
		SandboxExec: &echoSandboxExec{},
		ModelCfg: config.ModelConfig{
			BaseURL:  srv.URL,
			APIKey:   "test-key",
			Model:    "mock-model",
			Protocol: "openai-completions",
		},
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDone {
			doneSeen = true
		}
		if ev.Type == protocol.EventError {
			errSeen = ev.Error
		}
	})
	if err != nil {
		t.Fatalf("RunTurn err: %v", err)
	}
	if errSeen != "" || !doneSeen {
		t.Fatalf("expected clean EventDone after 35 steps, done=%v err=%q", doneSeen, errSeen)
	}
	if got := step.Load(); got != 36 {
		t.Fatalf("expected 36 LLM calls (35 tool steps + 1 final answer), got %d", got)
	}
}

func TestRunTurn_ExplicitMaxStepsStillEnforced(t *testing.T) {
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		writeSSEChatToolCall(w, fmt.Sprintf("call-%d", n), "run_shell", fmt.Sprintf(`{"command":"echo step-%d"}`, n))
	}))
	defer srv.Close()

	eng := NewEngine(4, nil)
	var errSeen string
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-cap",
		Atespace:    "default",
		TaskName:    "agent-cap",
		SessionID:   "s1",
		UserMessage: "keep running",
		MaxSteps:    3,
		SandboxExec: &echoSandboxExec{},
		ModelCfg: config.ModelConfig{
			BaseURL:  srv.URL,
			APIKey:   "test-key",
			Model:    "mock-model",
			Protocol: "openai-completions",
		},
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventError {
			errSeen = ev.Error
		}
	})
	if err != nil {
		t.Fatalf("RunTurn err: %v", err)
	}
	if !strings.Contains(errSeen, "reached maximum step limit (3)") {
		t.Fatalf("expected explicit step limit error, got %q", errSeen)
	}
}

func TestRunTurn_StuckLoopGuardWarnsThenSummarizesGracefully(t *testing.T) {
	var calls atomic.Int32
	var sawWarningInPrompt atomic.Bool
	var sawFinalToolFree atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if strings.Contains(m.Content, "[Loop Guard]") {
				sawWarningInPrompt.Store(true)
			}
		}
		n := calls.Add(1)
		if len(body.Tools) == 0 {
			sawFinalToolFree.Store(true)
			writeSSEChatText(w, "Loop stopped gracefully with summary.")
			return
		}
		writeSSEChatToolCall(w, fmt.Sprintf("stuck-%d", n), "run_shell", `{"command":"fail-same"}`)
	}))
	defer srv.Close()

	eng := NewEngine(4, nil)
	var doneSeen bool
	var deltas strings.Builder
	var statusMsgs []string
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-stuck",
		Atespace:    "default",
		TaskName:    "agent-stuck",
		SessionID:   "s1",
		UserMessage: "trigger stuck loop",
		MaxSteps:    0,
		SandboxExec: &echoSandboxExec{},
		ModelCfg: config.ModelConfig{
			BaseURL:  srv.URL,
			APIKey:   "test-key",
			Model:    "mock-model",
			Protocol: "openai-completions",
		},
	}, func(ev protocol.BridgeEvent) {
		switch ev.Type {
		case protocol.EventDone:
			doneSeen = true
		case protocol.EventDelta:
			deltas.WriteString(ev.Content)
		case protocol.EventStatus:
			statusMsgs = append(statusMsgs, ev.Content)
		}
	})
	if err != nil {
		t.Fatalf("RunTurn err: %v", err)
	}
	if !doneSeen || !sawWarningInPrompt.Load() || !sawFinalToolFree.Load() {
		t.Fatalf("expected graceful loop guard summary: done=%v warn=%v finalToolFree=%v calls=%d",
			doneSeen, sawWarningInPrompt.Load(), sawFinalToolFree.Load(), calls.Load())
	}
	if !strings.Contains(deltas.String(), "Loop stopped gracefully with summary.") {
		t.Fatalf("unexpected final summary delta: %q", deltas.String())
	}
	if calls.Load() != loopGuardStopThreshold+1 {
		t.Fatalf("expected %d LLM calls (%d loop steps + 1 tool-free wrap-up), got %d",
			loopGuardStopThreshold+1, loopGuardStopThreshold, calls.Load())
	}
	if len(statusMsgs) < 2 {
		t.Fatalf("expected both warning and stop status events, got %v", statusMsgs)
	}
}

func TestSoftStepNudgeAndSandboxEfficiencyPrompt(t *testing.T) {
	// 1. Efficiency hint is included only when sandbox tools are enabled, without auto-inlining skills.
	withSB := buildSystemPrompt(TurnRequest{BrandName: "Apex", TaskName: "sku-bot"}, []SkillDoc{{Name: "vehicle-config", Description: "SKU query", Content: "SECRET-BODY", BundleURL: "http://hub/b"}}, nil, true)
	if !strings.Contains(withSB, "Sandbox tool efficiency:") || !strings.Contains(withSB, "/workspace/.agents/skills/vehicle-config/") || strings.Contains(withSB, "SECRET-BODY") {
		t.Fatalf("unexpected sandbox prompt: %q", withSB)
	}
	noSB := buildSystemPrompt(TurnRequest{BrandName: "Apex", TaskName: "chat-bot"}, nil, nil, false)
	if strings.Contains(noSB, "Sandbox tool efficiency:") {
		t.Fatalf("did not expect sandbox efficiency hint when sandbox tools disabled: %q", noSB)
	}

	// 2. Soft step nudge triggers non-blocking note at step 12 without halting execution.
	var step atomic.Int32
	var sawSoftNudge atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if m.Role == "tool" && strings.Contains(m.Content, "[Execution Note]") {
				sawSoftNudge.Store(true)
			}
		}
		n := step.Add(1)
		if n <= 13 {
			writeSSEChatToolCall(w, fmt.Sprintf("call-%d", n), "run_shell", fmt.Sprintf(`{"command":"echo step-%d"}`, n))
			return
		}
		writeSSEChatText(w, "wrapped up after nudge")
	}))
	defer srv.Close()

	eng := NewEngine(4, nil)
	if err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-nudge",
		Atespace:    "default",
		TaskName:    "agent-nudge",
		SessionID:   "s1",
		UserMessage: "check data",
		SandboxExec: &echoSandboxExec{},
		ModelCfg:    config.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m1", Protocol: "openai-completions"},
	}, func(protocol.BridgeEvent) {}); err != nil {
		t.Fatalf("RunTurn err: %v", err)
	}
	if !sawSoftNudge.Load() || step.Load() != 14 {
		t.Fatalf("expected soft nudge at step 12 and clean completion at call 14, sawNudge=%v calls=%d", sawSoftNudge.Load(), step.Load())
	}
}
