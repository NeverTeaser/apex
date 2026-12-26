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
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestMicroCompactToolResultsFoldsOlderLargeOutputsOnly(t *testing.T) {
	big := strings.Repeat("line of log output\n", 100) // ~1900 bytes
	msgs := []builtin.LLMMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "inspect"},
		{Role: "tool", Name: "read_file", Content: big},
		{Role: "tool", Name: "grep_search", Content: "small hit"},
		{Role: "tool", Name: "run_shell", Content: big},
		{Role: "tool", Name: "read_file", Content: big},
	}
	reclaimed, cnt := microCompactToolResults(msgs, 2)
	if cnt != 1 || reclaimed <= 1000 {
		t.Fatalf("expected 1 old big tool output compacted, got cnt=%d reclaimed=%d", cnt, reclaimed)
	}
	if !strings.HasPrefix(msgs[2].Content, "[compacted earlier read_file output") {
		t.Fatalf("expected msgs[2] compacted, got %q", msgs[2].Content)
	}
	if msgs[3].Content != "small hit" || msgs[4].Content != big || msgs[5].Content != big {
		t.Fatalf("recent or small tool outputs should stay intact")
	}
	// Idempotent second call.
	if r2, c2 := microCompactToolResults(msgs, 2); r2 != 0 || c2 != 0 {
		t.Fatalf("expected second micro-compaction to be a no-op, got r=%d c=%d", r2, c2)
	}
}

func TestPreTurnAutoCompactionPersistsSummaryAndRetainsTail(t *testing.T) {
	var sawSummarizerPrompt bool
	var sawSummaryInMainTurn bool
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		n := calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			if len(body.Messages) > 0 && strings.Contains(body.Messages[0].Content, "MUST preserve their exact registered names") {
				sawSummarizerPrompt = true
			}
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"- Goal: optimize mcp__loki__query latency\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		for _, m := range body.Messages {
			if strings.Contains(m.Content, "[Earlier Conversation Summary") && strings.Contains(m.Content, "mcp__loki__query") {
				sawSummaryInMainTurn = true
			}
		}
		fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"COMPACTED_TURN_OK\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	baseTS := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	var history []domain.TranscriptMessage
	for i := range 10 {
		history = append(history,
			domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("turn-%d: %s", i, strings.Repeat("details ", 120)), Timestamp: baseTS.Add(time.Duration(i*2) * time.Minute)},
			domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("reply-%d: %s", i, strings.Repeat("analysis ", 120)), Timestamp: baseTS.Add(time.Duration(i*2+1) * time.Minute)},
		)
	}

	eng := NewEngine(16, nil)
	var savedSummary string
	var savedCursor time.Time
	var reply strings.Builder
	var statuses []string
	var mu sync.Mutex
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:           "req-c1",
		Atespace:        "default",
		TaskName:        "bot",
		SessionID:       "s1",
		UserMessage:     "what is next?",
		ModelCfg:        bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m", ContextWindow: 4096, MaxTokens: 512},
		ContextMaxTurns: 30,
		History:         history,
		OnCompacted: func(summary string, cursor time.Time) {
			savedSummary = summary
			savedCursor = cursor
		},
	}, func(ev protocol.BridgeEvent) {
		mu.Lock()
		defer mu.Unlock()
		if ev.Type == protocol.EventDelta {
			reply.WriteString(ev.Content)
		}
		if ev.Type == protocol.EventStatus {
			statuses = append(statuses, ev.Content)
		}
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if !sawSummarizerPrompt || !sawSummaryInMainTurn || !strings.Contains(savedSummary, "mcp__loki__query") || savedCursor.IsZero() || reply.String() != "COMPACTED_TURN_OK" || len(statuses) == 0 {
		t.Fatalf("auto-compaction assertions failed: sumPrompt=%v sumInTurn=%v saved=%q cursor=%v reply=%q statuses=%v",
			sawSummarizerPrompt, sawSummaryInMainTurn, savedSummary, savedCursor, reply.String(), statuses)
	}
}

func TestTier3OverflowRecoveryCompactsAndRetries(t *testing.T) {
	var attempt atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempt.Add(1)
		switch n {
		case 1:
			http.Error(w, `{"error":{"message":"This model's maximum context length is 8192 tokens (context_length_exceeded)"}}`, http.StatusBadRequest)
			return
		case 2:
			// Summarizer call triggered by Tier 3 recovery.
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"Compact recovery summary\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"RECOVERED_AFTER_OVERFLOW\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}
	}))
	defer srv.Close()

	baseTS := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	var history []domain.TranscriptMessage
	for i := range 5 {
		history = append(history,
			domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("q-%d", i), Timestamp: baseTS.Add(time.Duration(i*2) * time.Minute)},
			domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("a-%d", i), Timestamp: baseTS.Add(time.Duration(i*2+1) * time.Minute)},
		)
	}

	eng := NewEngine(16, nil)
	var out strings.Builder
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-ovf",
		Atespace:    "default",
		TaskName:    "bot",
		SessionID:   "s1",
		UserMessage: "continue",
		ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m", ContextWindow: 131072, MaxTokens: 4096},
		History:     history,
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDelta {
			out.WriteString(ev.Content)
		}
	})
	if err != nil || out.String() != "RECOVERED_AFTER_OVERFLOW" || attempt.Load() != 3 {
		t.Fatalf("overflow recovery failed: err=%v out=%q attempts=%d", err, out.String(), attempt.Load())
	}
}

func TestCompactionTrackerWatermarkPreventsPerStepCacheBusting(t *testing.T) {
	// Window=8192, maxOut=1024 -> usable=7168, microTrigger=5160, autoTrigger=5734, microKeepRecent=6.
	budget := computeCompactionBudget(bridgecfg.ModelConfig{ContextWindow: 8192, MaxTokens: 1024})
	tracker := newCompactionTracker(budget)
	eng := NewEngine(4, nil)

	// Build 7 tool outputs (~800 tokens each -> ~5600 tokens total, above microTrigger=5160 and below autoTrigger=5734).
	chunk := strings.Repeat("abcdefgh ", 350) // ~3150 bytes (~790 tokens)
	oldWithMeta := chunk + "\n... [output truncated: 100 bytes omitted; full output saved to /workspace/.state/shell_out/exec-7.log] ...\n[exit_code: 1]"
	msgs := []builtin.LLMMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "debug"},
		{Role: "tool", Name: "run_shell", Content: oldWithMeta},
	}
	for i := range 6 {
		msgs = append(msgs, builtin.LLMMessage{Role: "tool", Name: "run_shell", Content: fmt.Sprintf("step-%d: %s", i, chunk)})
	}

	var statusCount int
	emit := func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventStatus && strings.Contains(ev.Content, "微压缩") {
			statusCount++
		}
	}
	req := TurnRequest{ReqID: "req-wm", SessionID: "s1", ModelCfg: bridgecfg.ModelConfig{ContextWindow: 8192, MaxTokens: 1024}}

	// Pass 1: crosses microTrigger -> folds msgs[2] and preserves diagnostic clues (exit_code & full log path).
	msgs = tracker.ensureStepBudget(context.Background(), eng, req, "m", "up", msgs, emit)
	if statusCount != 1 {
		t.Fatalf("expected 1 micro-compaction pass, got %d", statusCount)
	}
	if !strings.Contains(msgs[2].Content, "exit_code=1") || !strings.Contains(msgs[2].Content, "/workspace/.state/shell_out/exec-7.log") {
		t.Fatalf("expected compacted stub to keep exit_code and log path, got %q", msgs[2].Content)
	}

	// Pass 2: append another medium tool output so total tokens exceed initial microTrigger again,
	// but remain below the advanced watermark -> must NOT mutate earlier tool results on consecutive step!
	beforeMsg3 := msgs[3].Content
	msgs = append(msgs, builtin.LLMMessage{Role: "tool", Name: "run_shell", Content: strings.Repeat("z", 1600)})
	msgs = tracker.ensureStepBudget(context.Background(), eng, req, "m", "up", msgs, emit)
	if statusCount != 1 || msgs[3].Content != beforeMsg3 {
		t.Fatalf("watermark failed to prevent consecutive-step prefix mutation: statusCount=%d mutated=%v", statusCount, msgs[3].Content != beforeMsg3)
	}
}
