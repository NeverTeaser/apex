package harness

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestRunTurnEmitsStepNumbersAndLLMStepEvents(t *testing.T) {
	var callNum atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			fmt.Fprint(w, `{"model":"mock-llm","choices":[{"message":{"role":"assistant","content":"先看下技能","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_skill","arguments":"{\"name\":\"sku\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":20}}`)
			return
		}
		fmt.Fprint(w, `{"model":"mock-llm","choices":[{"message":{"role":"assistant","reasoning_content":"核对 SKU 列表后总结","content":"一共 5 款车型"}}],"usage":{"prompt_tokens":160,"completion_tokens":30}}`)
	}))
	defer srv.Close()

	eng := NewEngine(4, nil)
	eng.httpClient = srv.Client()
	var events []protocol.BridgeEvent
	err := eng.RunTurn(t.Context(), TurnRequest{
		ReqID:       "req-step-1",
		Atespace:    "default",
		TaskName:    "sku-bot",
		SessionID:   "s1",
		UserMessage: "查一下车型",
		ModelCfg:    bridgecfg.ModelConfig{Protocol: "openai-completions", BaseURL: srv.URL, APIKey: "sk-test", Model: "mock-llm"},
		Skills:      []SkillDoc{{Name: "sku", Description: "SKU 技能", Content: "使用 CSV 查询"}},
	}, func(ev protocol.BridgeEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	var llmSteps []protocol.BridgeEvent
	var commits []protocol.BridgeEvent
	var toolStep int
	var toolCallID, toolResultID string
	var doneEv *protocol.BridgeEvent
	var progressIdx, toolCallIdx = -1, -1
	for i := range events {
		ev := events[i]
		if ev.Type == protocol.EventStatus && ev.Phase == "llm_step" {
			llmSteps = append(llmSteps, ev)
		}
		if ev.Type == protocol.EventMessageCommit {
			commits = append(commits, ev)
			if ev.MessageKind == "progress" && progressIdx < 0 {
				progressIdx = i
			}
		}
		if ev.Type == protocol.EventToolCall {
			toolStep = ev.Step
			toolCallID = ev.ToolCallID
			if toolCallIdx < 0 {
				toolCallIdx = i
			}
		}
		if ev.Type == protocol.EventToolResult {
			toolResultID = ev.ToolCallID
		}
		if ev.Type == protocol.EventDone {
			e := ev
			doneEv = &e
		}
	}
	if len(llmSteps) != 2 || llmSteps[0].Step != 1 || llmSteps[1].Step != 2 {
		t.Fatalf("expected 2 llm_step events for steps 1 and 2, got %+v", llmSteps)
	}
	if llmSteps[1].Meta["thinking_preview"] != "核对 SKU 列表后总结" || llmSteps[1].Meta["response_preview"] != "一共 5 款车型" || llmSteps[1].Meta["thinking_start_at"] == nil || llmSteps[1].Meta["response_start_at"] == nil {
		t.Fatalf("expected step 2 phase previews and timestamps, got %+v", llmSteps[1].Meta)
	}
	if toolStep != 1 || toolCallID != "call_1" || toolResultID != "call_1" {
		t.Fatalf("expected tool_call & tool_result stamped with step=1 and tool_call_id=call_1, got step=%d call=%q res=%q", toolStep, toolCallID, toolResultID)
	}
	if len(commits) != 2 || commits[0].MessageKind != "progress" || commits[0].Content != "先看下技能" || commits[1].MessageKind != "final" || commits[1].Content != "一共 5 款车型" {
		t.Fatalf("expected progress commit followed by final commit, got %+v", commits)
	}
	if progressIdx < 0 || toolCallIdx < 0 || progressIdx >= toolCallIdx {
		t.Fatalf("expected progress message committed BEFORE tool_call dispatch (progress=%d tool=%d)", progressIdx, toolCallIdx)
	}
	if doneEv == nil || doneEv.Step != 2 || doneEv.Meta["step_count"] != 2 {
		t.Fatalf("expected done event with step=2 and step_count=2, got %+v", doneEv)
	}
	prompt := buildSystemPrompt(TurnRequest{BrandName: "Apex", TaskName: "sku-bot"}, []SkillDoc{{Name: "sku", Content: "body"}}, nil, false)
	if !strings.Contains(prompt, "Progress communication") {
		t.Fatalf("expected progress communication hint in system prompt, got %q", prompt)
	}
	structuredPrompt := buildSystemPrompt(TurnRequest{BrandName: "Apex", TaskName: "sku-bot", ResponseFormat: &protocol.ResponseFormat{Type: "json_object"}}, []SkillDoc{{Name: "sku", Content: "body"}}, nil, false)
	if !strings.Contains(structuredPrompt, "Tool execution discipline") {
		t.Fatalf("expected structured-output silence hint when response_format is set, got %q", structuredPrompt)
	}
}
