package sessionid

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

const TranscriptPrefix = "_transcripts/"

var validRegexp = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func Normalize(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "default" {
		return "default", nil
	}
	if strings.Contains(s, "..") || !validRegexp.MatchString(s) {
		return "", fmt.Errorf("%w: session_id 仅允许字母、数字、点、下划线和连字符（1-64位）", domain.ErrInvalidArgument)
	}
	return s, nil
}

func EndUserPrefix(endUserID string) string {
	if eu := strings.TrimSpace(endUserID); eu != "" {
		sum := sha256.Sum256([]byte(eu))
		return "eu_" + hex.EncodeToString(sum[:4]) + "_"
	}
	return ""
}

// Prefix applies an end-user isolation prefix to cleanSID while preserving INV-03/03a collision safety.
func Prefix(prefix, cleanSID string, minTail int) string {
	if len(cleanSID) > max(minTail, 64-len(prefix)) || (strings.HasPrefix(cleanSID, "h_") && len(cleanSID) == 10) {
		sum := sha256.Sum256([]byte(cleanSID))
		return prefix + "h_" + hex.EncodeToString(sum[:4])
	}
	return prefix + cleanSID
}

func MapEndUser(ctx context.Context, rawSessionID string) (string, string, error) {
	cleanSID, err := Normalize(rawSessionID)
	if err != nil {
		return "", "", err
	}
	eu := domain.EndUserIDFrom(ctx)
	if eu == "" {
		return cleanSID, cleanSID, nil
	}
	prefix := EndUserPrefix(eu)
	if strings.HasPrefix(cleanSID, prefix) && len(cleanSID) > len(prefix) {
		return strings.TrimPrefix(cleanSID, prefix), cleanSID, nil
	}
	return cleanSID, Prefix(prefix, cleanSID, 0), nil
}

func TranscriptKey(ns, task, sid string) string {
	ns = cmp.Or(strings.TrimSpace(ns), "default")
	if sid == "" || sid == "default" {
		return fmt.Sprintf("%s%s/%s.json", TranscriptPrefix, ns, task)
	}
	return fmt.Sprintf("%s%s/%s__%s.json", TranscriptPrefix, ns, task, sid)
}
