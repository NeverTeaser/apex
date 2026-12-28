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

func isGenericAgentDescription(desc string) bool {
	switch strings.TrimSpace(desc) {
	case "", "Managed AI agent sandbox hosted on AX Agent Hub.", "Stateless-brain managed agent hosted on Apex.":
		return true
	default:
		return false
	}
}

func defaultHarnessPrompt(brandName, displayName, description string) string {
	brand := cmp.Or(strings.TrimSpace(brandName), "Apex")
	var base string
	if name := strings.TrimSpace(displayName); name != "" {
		base = fmt.Sprintf("You are %s, an AI assistant hosted on %s. Answer concisely and accurately in the user's language, using available skills, memories, and tools when relevant.", name, brand)
	} else {
		base = fmt.Sprintf("You are an AI assistant hosted on %s. Answer concisely and accurately in the user's language, using available skills, memories, and tools when relevant.", brand)
	}
	if desc := strings.TrimSpace(description); !isGenericAgentDescription(desc) {
		return base + "\n\nRole description: " + desc
	}
	return base
}

const harnessDirectWebSearchHint = "Native server-side web search is enabled on this model. Rely directly on your native web search results for live web information."

const harnessSandboxEfficiencyHint = "Sandbox tool efficiency: combine related lookups, filters, aggregations, edge-case checks, and sample rows into a single shell command or script instead of running many tiny sequential probes. Once you have the verified facts needed to answer accurately, stop calling tools and respond directly."

const harnessProgressReplyHint = "Progress communication: for simple questions that need no tools, answer directly. When a task requires tools, write one brief, natural sentence in the user's language stating your immediate next action before your first tool call, and add concise progress notes only at meaningful stage transitions on long tasks (never narrate every minor read or repeat tool names mechanically)."

const harnessStructuredToolHint = "Tool execution discipline: when invoking tools while structured output is required, emit the tool calls directly without writing preamble, progress commentary, or partial answers before tool execution finishes."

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

func buildSystemPrompt(req TurnRequest, skills []SkillDoc, memories []protocol.BridgeRuntimeMemory, hasSandboxTools bool) string {
	agentBase := cmp.Or(
		strings.TrimSpace(req.SystemPrompt),
		defaultHarnessPrompt(req.BrandName, cmp.Or(req.DisplayName, req.TaskName), req.AgentDescription),
	)
	base := agentBase
	if sessPrompt := strings.TrimSpace(req.SessionSystemPrompt); sessPrompt != "" {
		if strings.EqualFold(strings.TrimSpace(req.SessionSystemPromptMode), "append") {
			base = agentBase + "\n\n" + sessPrompt
		} else {
			base = sessPrompt
		}
	}
	parts := []string{base}

	if len(skills) > 0 {
		var sb strings.Builder
		sb.WriteString("Available Skills (call `read_skill(name)` to load full instructions before applying a relevant skill):\n")
		for _, sk := range skills {
			if hasSandboxTools {
				slug := runtime.SanitizeSkillName(sk.Name)
				if slug != "" && strings.TrimSpace(sk.BundleURL) != "" {
					fmt.Fprintf(&sb, "- %s: %s [sandbox dir: /workspace/.agents/skills/%s/]\n", sk.Name, cmp.Or(sk.Description, sk.Name), slug)
					continue
				}
			}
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
		if hasSandboxTools {
			parts = append(parts, proxy.NativeWebSearchHint)
		} else {
			parts = append(parts, harnessDirectWebSearchHint)
		}
	}
	if hasSandboxTools {
		parts = append(parts, harnessSandboxEfficiencyHint)
	}
	if hasSandboxTools || len(skills) > 0 || len(memories) > 0 || len(req.MCPServers) > 0 || len(req.CollabTools) > 0 {
		if req.ResponseFormat != nil && strings.TrimSpace(req.ResponseFormat.Type) != "" && !strings.EqualFold(strings.TrimSpace(req.ResponseFormat.Type), "text") {
			parts = append(parts, harnessStructuredToolHint)
		} else if !req.SuppressProgressPrompt {
			parts = append(parts, harnessProgressReplyHint)
		}
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n\n")
}
