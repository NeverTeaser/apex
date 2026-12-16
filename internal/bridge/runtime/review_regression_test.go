package runtime

import (
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestReview_StreamCoalescerPreservesDeltaBeforeThinkingOrder(t *testing.T) {
	var seq []string
	c := NewStreamCoalescer("req-1", "s1", "builtin", func(ev protocol.BridgeEvent) {
		seq = append(seq, ev.Type+":"+ev.Content)
	})
	c.Push(true, []byte("part1"))
	c.Push(false, []byte("hmm"))
	c.Push(true, []byte("part2"))
	c.FlushAll()

	got := strings.Join(seq, "|")
	want := "delta:part1|thinking:hmm|delta:part2"
	if got != want {
		t.Fatalf("StreamCoalescer reordered events: got %q, want %q", got, want)
	}
}

func TestReview_NegativeLimitsSafe(t *testing.T) {
	lb := NewLimitedBuffer(-10)
	_, _ = lb.Write([]byte("hello"))
	if lb.String() != "hello" {
		t.Fatalf("NewLimitedBuffer(-10) failed: %q", lb.String())
	}
	var lines []string
	if err := ReadLinesUnlimited(strings.NewReader("a\nb\n"), -1, func(l []byte, over bool) {
		if !over {
			lines = append(lines, string(l))
		}
	}); err != nil || len(lines) != 2 || lines[0] != "a" || lines[1] != "b" {
		t.Fatalf("ReadLinesUnlimited(-1) failed: lines=%v err=%v", lines, err)
	}
}
