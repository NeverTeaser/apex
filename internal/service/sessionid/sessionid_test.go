package sessionid

import (
	"context"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestNormalizeAndEndUserMapping(t *testing.T) {
	if s, err := Normalize(""); err != nil || s != "default" {
		t.Fatalf("want default, got %q %v", s, err)
	}
	if _, err := Normalize("../escape"); err == nil {
		t.Fatal("expected error for path traversal session_id")
	}
	ctx := domain.WithEndUserID(context.Background(), "alice@example.com")
	clean, mapped, err := MapEndUser(ctx, "chat-1")
	if err != nil || clean != "chat-1" || !strings.HasPrefix(mapped, EndUserPrefix("alice@example.com")) {
		t.Fatalf("unexpected mapping: clean=%q mapped=%q err=%v", clean, mapped, err)
	}
	// INV-03a: Long IDs hash with disjoint h_ prefix and stay <= 64 chars.
	_, longMapped, err := MapEndUser(ctx, strings.Repeat("a", 60))
	if err != nil || len(longMapped) > 64 || !strings.Contains(longMapped, "_h_") {
		t.Fatalf("unexpected long mapping: %q err=%v", longMapped, err)
	}
	if k := TranscriptKey("ns1", "t1", "default"); k != "_transcripts/ns1/t1.json" {
		t.Fatalf("unexpected default transcript key: %q", k)
	}
}
