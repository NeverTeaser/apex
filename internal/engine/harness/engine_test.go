package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestEngineRunTurnSkillMemoryAndToolIsolation(t *testing.T) {
	var calls atomic.Int32
	var seenToolNames []string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		step := calls.Add(1)
		if step == 1 {
			mu.Lock()
			for _, tool := range body.Tools {
				seenToolNames = append(seenToolNames, tool.Function.Name)
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"type\":\"function\",\"function\":{\"name\":\"read_skill\",\"arguments\":\"{\\\"name\\\":\\\"kb-sop\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"tc_2\",\"type\":\"function\",\"function\":{\"name\":\"read_memory\",\"arguments\":\"{\\\"name\\\":\\\"release-notes\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// Verify both tool outputs arrived cleanly in messages.
		raw, _ := json.Marshal(body.Messages)
		if !strings.Contains(string(raw), "SKILL-SECRET-STEP") || !strings.Contains(string(raw), "MEMORY-BODY-123") {
			http.Error(w, "missing tool results in step 2: "+string(raw), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"done with skill and memory\"}}],\"usage\":{\"prompt_tokens\":42,\"completion_tokens\":8}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := NewEngine(64, nil)
	var events []protocol.BridgeEvent
	var evMu sync.Mutex
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-1",
		Atespace:    "ai-infra",
		TaskName:    "kb-assistant",
		SessionID:   "s1",
		UserMessage: "check sop",
		ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "sk-test", Model: "mock-1"},
		History:     []domain.TranscriptMessage{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}},
		Skills:      []SkillDoc{{Name: "kb-sop", Content: "Always follow SKILL-SECRET-STEP"}},
		Memories:    []protocol.BridgeRuntimeMemory{{ID: "m1", Slug: "release-notes", Name: "Release Notes", ReadKey: "rk-1", InjectMode: "on_demand"}},
		MemoryLoader: func(_ context.Context, rk string) (string, error) {
			if rk != "rk-1" {
				return "", fmt.Errorf("unexpected key %s", rk)
			}
			return "MEMORY-BODY-123", nil
		},
		MCPServers: []protocol.BridgeRuntimeMCPServer{
			{Slug: "bad-stdio", Transport: "stdio", Command: "/bin/sh"},
		},
	}, func(ev protocol.BridgeEvent) {
		evMu.Lock()
		events = append(events, ev)
		evMu.Unlock()
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	// INV-H1: run_shell and filesystem tools must NOT be exposed without SandboxExec.
	for _, tn := range seenToolNames {
		if sandboxToolSet[tn] {
			t.Fatalf("sandbox tool %q leaked into stateless harness without SandboxExec", tn)
		}
	}
	var gotDelta strings.Builder
	var gotDone bool
	for _, ev := range events {
		if ev.Type == protocol.EventDelta {
			gotDelta.WriteString(ev.Content)
		}
		if ev.Type == protocol.EventDone {
			gotDone = true
		}
	}
	if !gotDone || gotDelta.String() != "done with skill and memory" {
		t.Fatalf("unexpected events: done=%v delta=%q", gotDone, gotDelta.String())
	}
	if eng.localLocks.Len() != 0 {
		t.Fatalf("expected 0 leaked locks, got %d", eng.localLocks.Len())
	}
}

func TestEngineConcurrentSessionsNoBleedOrLockLeak(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := body.Messages[len(body.Messages)-1].Content
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"model\":\"mock\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", "echo:"+reply)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := NewEngine(128, nil)
	const n = 100
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			msg := fmt.Sprintf("msg-%d", i)
			var out strings.Builder
			err := eng.RunTurn(context.Background(), TurnRequest{
				ReqID:       fmt.Sprintf("req-%d", i),
				Atespace:    "default",
				TaskName:    "shared-bot",
				SessionID:   fmt.Sprintf("sess-%d", i),
				UserMessage: msg,
				ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "sk-test", Model: "mock"},
			}, func(ev protocol.BridgeEvent) {
				if ev.Type == protocol.EventDelta {
					out.WriteString(ev.Content)
				}
			})
			if err != nil {
				errs <- err
				return
			}
			if out.String() != "echo:"+msg {
				errs <- fmt.Errorf("session %d bleed: got %q want %q", i, out.String(), "echo:"+msg)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if eng.localLocks.Len() != 0 {
		t.Fatalf("expected 0 leaked locks after 100 concurrent sessions, got %d", eng.localLocks.Len())
	}
}
