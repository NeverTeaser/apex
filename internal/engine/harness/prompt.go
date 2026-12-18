package harness

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const defaultHarnessPrompt = "You are a capable, efficient AI assistant. Answer concisely and accurately in the user's language, using available skills, memories, and tools when relevant."

func normalizeSkills(in []SkillDoc) []SkillDoc {
	if len(in) == 0 {
		return nil
	}
	out := make([]SkillDoc, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, sk := range in {
		name := strings.TrimSpace(sk.Name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		desc := strings.TrimSpace(sk.Description)
		if desc == "" {
			desc = firstNonEmptyLine(sk.Content)
		}
		out = append(out, SkillDoc{Name: name, Description: desc, Content: sk.Content, BundleURL: sk.BundleURL})
	}
	return out
}

func firstNonEmptyLine(content string) string {
	for line := range strings.SplitSeq(content, "\n") {
		s := strings.TrimSpace(strings.TrimLeft(line, "#-* "))
		if s != "" && !strings.HasPrefix(s, "---") {
			if r := []rune(s); len(r) > 120 {
				return string(r[:120]) + "..."
			}
			return s
		}
	}
	return ""
}

func buildSystemPrompt(req TurnRequest, skills []SkillDoc, memories []protocol.BridgeRuntimeMemory) string {
	base := cmp.Or(strings.TrimSpace(req.SessionSystemPrompt), strings.TrimSpace(req.SystemPrompt), defaultHarnessPrompt)
	parts := []string{base}

	if len(skills) > 0 {
		var sb strings.Builder
		sb.WriteString("Available Skills (call `read_skill(name)` to load full instructions before applying a relevant skill):\n")
		for _, sk := range skills {
			fmt.Fprintf(&sb, "- %s: %s\n", sk.Name, cmp.Or(sk.Description, sk.Name))
		}
		parts = append(parts, sb.String())
	}
	if len(memories) > 0 {
		parts = append(parts, runtime.BuildSessionMemoriesHint(memories, "", true))
	}
	if strings.TrimSpace(req.CollabHint) != "" {
		parts = append(parts, req.CollabHint)
	}
	if req.WebSearch {
		parts = append(parts, proxy.NativeWebSearchHint)
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n\n")
}
