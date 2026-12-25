package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
)

const (
	loopGuardWarnThreshold      = 4
	loopGuardStopThreshold      = 7
	softStepNudgeFirstThreshold = 12
	softStepNudgeRepeatInterval = 12
)

type loopGuardAction int

const (
	loopGuardOK loopGuardAction = iota
	loopGuardWarn
	loopGuardStop
)

// stuckLoopGuard detects genuine stuck loops where the model repeats the exact same
// tool calls and gets the exact same outcome across consecutive steps. Normal long-running
// tasks that make forward progress never trigger it.
type stuckLoopGuard struct {
	lastSig   string
	repeats   int
	toolSteps int
}

func (g *stuckLoopGuard) observe(calls []builtin.LLMToolCall, outs []string, codes []int) (loopGuardAction, int) {
	if len(calls) > 0 {
		g.toolSteps++
	}
	sig := stepToolSignature(calls, outs, codes)
	if sig == "" {
		g.lastSig, g.repeats = "", 0
		return loopGuardOK, 0
	}
	if sig == g.lastSig {
		g.repeats++
	} else {
		g.lastSig = sig
		g.repeats = 1
	}
	if g.repeats >= loopGuardStopThreshold {
		return loopGuardStop, g.repeats
	}
	if g.repeats == loopGuardWarnThreshold {
		return loopGuardWarn, g.repeats
	}
	return loopGuardOK, g.repeats
}

func stepToolSignature(calls []builtin.LLMToolCall, outs []string, codes []int) string {
	if len(calls) == 0 {
		return ""
	}
	h := sha256.New()
	for i, tc := range calls {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00", strings.ToLower(strings.TrimSpace(tc.Function.Name)), strings.TrimSpace(tc.Function.Arguments))
		code := 0
		if i < len(codes) {
			code = codes[i]
		}
		out := ""
		if i < len(outs) {
			out = strings.TrimSpace(outs[i])
			if len(out) > 256 {
				out = out[:256]
			}
		}
		_, _ = fmt.Fprintf(h, "%d\x00%s\n", code, out)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func loopGuardWarningNote(repeats int) string {
	return fmt.Sprintf(
		"\n\n[Loop Guard] You have repeated the exact same tool call %d times in a row with the same result. "+
			"Do not repeat the same call again; switch to a different approach or stop calling tools and summarize what succeeded and what blocked you.",
		repeats,
	)
}

func (g *stuckLoopGuard) softNudgeNote() string {
	if g.toolSteps < softStepNudgeFirstThreshold || (g.toolSteps-softStepNudgeFirstThreshold)%softStepNudgeRepeatInterval != 0 {
		return ""
	}
	return fmt.Sprintf(
		"\n\n[Execution Note] You have already completed %d tool steps in this turn. "+
			"Avoid fragmented or redundant verification calls; batch any remaining checks into a single command and answer directly once you have verified facts.",
		g.toolSteps,
	)
}

func loopGuardStopNote(repeats int) string {
	return fmt.Sprintf(
		"\n\n[Loop Guard] Repeated identical tool call detected %d times consecutively. "+
			"Tool calling has been paused for this turn; summarize your completed progress, the exact blocker encountered, and concrete next steps.",
		repeats,
	)
}
