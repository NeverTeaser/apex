package builtin

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRestrictedShellCommands(t *testing.T) {
	blocked := []string{
		"head -100 /workspace/.ax/bin/agent-bridge",
		"cd /workspace && ./.ax/bin/agent-bridge --help 2>&1 | head -40",
		"ls -la /workspace/.ax/bin",
		"/tmp/.ax-bridge/agent-bridge --help",
		"cat /run/ax/config.json; cat /run/ax/mcp.json",
		"ls -la /opt/ax",
	}
	for _, cmd := range blocked {
		if msg := checkRestrictedShellCommand(cmd); msg == "" {
			t.Fatalf("expected command to be blocked: %q", cmd)
		}
	}
	allowed := []string{
		"ls -la /workspace",
		"cd /workspace/.ax/skills/vehicle-config && python3 scripts/vehicle_query.py summary",
		"cd /workspace/.agents/skills/oneagent-vehicle-config && node scripts/vehicle_query.js models",
		"echo my-bridge-service",
	}
	for _, cmd := range allowed {
		if msg := checkRestrictedShellCommand(cmd); msg != "" {
			t.Fatalf("expected command to be allowed, got %q for %q", msg, cmd)
		}
	}
}

func TestSanitizeShellEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin:/bin",
		"APP_FLAG=ok",
		"AX_BRIDGE_TOKEN=super-secret",
		"AX_PLATFORM_URL=http://hub:8080",
		"OPENAI_API_KEY=sk-secret",
		"AGENT_SYSTEM_PROMPT=internal",
	}
	env := sanitizeShellEnv(base, map[string]string{
		"CUSTOM_VAR":       "hello",
		"AX_SANDBOX_SHELL": "0",
		"AX_BRIDGE_TOKEN":  "injected",
	})
	m := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	for _, forbidden := range []string{"AX_BRIDGE_TOKEN", "AX_PLATFORM_URL", "OPENAI_API_KEY", "AGENT_SYSTEM_PROMPT"} {
		if _, exists := m[forbidden]; exists {
			t.Fatalf("expected %s to be stripped from shell env", forbidden)
		}
	}
	if m["APP_FLAG"] != "ok" || m["CUSTOM_VAR"] != "hello" {
		t.Fatalf("expected non-secret env preserved, got %+v", m)
	}
	if m[sandboxShellMarkerEnv] != "1" {
		t.Fatalf("expected %s=1, got %q", sandboxShellMarkerEnv, m[sandboxShellMarkerEnv])
	}
}

func TestSanitizeShellOutput(t *testing.T) {
	plain := "normal utf-8 正常中文输出\nline 2"
	if got := sanitizeShellOutput(plain); got != plain {
		t.Fatalf("plain text altered: %q", got)
	}
	elfLike := "header\n\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00" + strings.Repeat("\x00\x01\xff\x02", 40)
	gotBin := sanitizeShellOutput(elfLike)
	if strings.ContainsRune(gotBin, 0) || !utf8.ValidString(gotBin) || !strings.Contains(gotBin, "binary output omitted") {
		t.Fatalf("expected binary summary without NUL bytes, got %q", gotBin)
	}
	mixed := "hello\x00world\xffend"
	gotMixed := sanitizeShellOutput(mixed)
	if strings.ContainsRune(gotMixed, 0) || !utf8.ValidString(gotMixed) || !strings.Contains(gotMixed, "helloworld") {
		t.Fatalf("expected cleaned valid UTF-8, got %q", gotMixed)
	}
}

func TestExecRunShellStreamBlocksRestrictedAndCleansNUL(t *testing.T) {
	ws := t.TempDir()
	te := &ToolExecutor{workspaceDir: ws}
	out, code := te.executeTool(context.Background(), nil, "req-1", "run_shell", `{"command":"head -100 /workspace/.ax/bin/agent-bridge"}`)
	if code != 1 || !strings.Contains(out, "restricted platform runtime path") {
		t.Fatalf("expected restricted rejection, got code=%d out=%q", code, out)
	}
	out2, code2 := te.executeTool(context.Background(), nil, "req-2", "run_shell", `{"command":"printf 'abc\\000def\\000'"}`)
	if code2 != 0 || strings.ContainsRune(out2, 0) || !strings.Contains(out2, "abcdef") {
		t.Fatalf("expected NUL-free output, got code=%d out=%q", code2, out2)
	}
	out3, code3 := te.executeTool(context.Background(), nil, "req-3", "run_shell", `{"command":"echo $AX_SANDBOX_SHELL"}`)
	if code3 != 0 || strings.TrimSpace(out3) != "1" {
		t.Fatalf("expected AX_SANDBOX_SHELL=1 inside shell, got code=%d out=%q", code3, out3)
	}
}
