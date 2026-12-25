package builtin

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

const sandboxShellMarkerEnv = "AX_SANDBOX_SHELL"

var restrictedShellPathRE = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])(?:\.ax/bin(?:/|\b)|agent-bridge\b|/tmp/\.ax-bridge(?:/|\b)|/opt/ax(?:/|\b)|/run/ax(?:/|\b))`)

var strippedShellEnvKeys = map[string]bool{
	"AX_BRIDGE_TOKEN":          true,
	"AX_PLATFORM_URL":          true,
	"AX_TASK_NAME":             true,
	"AX_ATESPACE":              true,
	"AX_MCP_JSON":              true,
	"AX_SKILLS_JSON":           true,
	"AX_TEAM_ID":               true,
	"AX_CALLER_AGENT_ID":       true,
	"AX_CALLER_AGENT_NAME":     true,
	"AX_PARENT_RUN_ID":         true,
	"AX_TRACE_ID":              true,
	"AX_COLLAB_ALLOWED_AGENTS": true,
	"AX_ALLOWED_COLLAB_AGENTS": true,
	"AGENT_SYSTEM_PROMPT":      true,
	"AGENT_DESCRIPTION":        true,
	"OPENAI_API_KEY":           true,
	"ANTHROPIC_API_KEY":        true,
}

func checkRestrictedShellCommand(command string) string {
	if restrictedShellPathRE.MatchString(command) {
		return "restricted platform runtime path: do not inspect or execute agent-bridge or internal /ax runtime files"
	}
	return ""
}

func sanitizeShellEnv(base []string, sessionEnv map[string]string) []string {
	filtered := make([]string, 0, len(base)+5)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && strippedShellEnvKeys[strings.ToUpper(strings.TrimSpace(k))] {
			continue
		}
		filtered = append(filtered, kv)
	}
	filtered = append(filtered, "DEBIAN_FRONTEND=noninteractive", "CI=true", "GIT_TERMINAL_PROMPT=0", "TERM=dumb")
	if len(sessionEnv) > 0 {
		filtered = runtime.MergeSessionEnv(filtered, sessionEnv)
	}
	return append(filtered, sandboxShellMarkerEnv+"=1")
}

func sanitizeShellChunk(p []byte) string {
	if bytes.IndexByte(p, 0) < 0 && utf8.Valid(p) {
		return string(p)
	}
	clean := bytes.ReplaceAll(p, []byte{0}, nil)
	return strings.ToValidUTF8(string(clean), "\uFFFD")
}

func sanitizeShellOutput(raw string) string {
	nulIdx := strings.IndexByte(raw, 0)
	if nulIdx < 0 && utf8.ValidString(raw) {
		return raw
	}
	if nulIdx >= 0 && len(raw) >= 64 {
		var nuls, ctrls int
		for i := 0; i < len(raw); i++ {
			b := raw[i]
			if b == 0 {
				nuls++
				ctrls++
			} else if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
				ctrls++
			}
		}
		if nuls*20 >= len(raw) || ctrls*4 >= len(raw) {
			prefix := strings.TrimSpace(strings.ToValidUTF8(raw[:nulIdx], ""))
			if len(prefix) > 512 {
				prefix = prefix[:512]
			}
			note := fmt.Sprintf("(binary output omitted: %d bytes containing NUL/control bytes)", len(raw))
			if prefix != "" {
				return prefix + "\n" + note
			}
			return note
		}
	}
	return strings.ToValidUTF8(strings.ReplaceAll(raw, "\x00", ""), "\uFFFD")
}
