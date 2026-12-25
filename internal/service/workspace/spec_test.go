package workspace

import (
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestWorkspaceSpecHelpers(t *testing.T) {
	if err := ValidateResourceLimits("500m", "256Mi"); err != nil {
		t.Fatalf("valid limits rejected: %v", err)
	}
	if err := ValidateResourceLimits("bad", "1Gi"); err == nil {
		t.Fatal("expected invalid cpu_limit error")
	}
	if got := SystemNameForResources("platform-go-ws", "500m", "1Gi"); got != "platform-go-ws-500m-1gi" || !IsSystemName(got) {
		t.Fatalf("unexpected system workspace name: %q", got)
	}
	tpl := domain.AgentTemplate{ID: "opencode", BaseRunner: "acp", DefaultImage: "img@sha256:abc"}
	ws := TemplateDefaultName(tpl)
	if !IsForTemplate(ws, "opencode") || !IsForTemplate(ws+"-1-2gi", "opencode") || IsForTemplate("ws-tpl-other-r123456", "opencode") {
		t.Fatalf("unexpected template workspace match for %q", ws)
	}
	if _, err := CleanPresetFiles([]domain.TemplateFile{{Path: ".ax/secret", Content: "x"}}, false); err == nil {
		t.Fatal("expected .ax/ preset path rejection")
	}
	withSHA := BridgeBootCmd("/workspace", "http://hub/downloads/agent-bridge", "deadbeef")
	if !strings.Contains(withSHA, "sha256sum /usr/local/bin/agent-bridge") || !strings.Contains(withSHA, "deadbeef") || strings.Contains(withSHA, "/workspace/.ax/bin") {
		t.Fatalf("expected BridgeBootCmd to include sha256 short-circuit outside /workspace/.ax/bin, got %q", withSHA)
	}
	noSHA := BridgeBootCmd("/workspace", "http://hub/downloads/agent-bridge", "")
	if strings.Contains(noSHA, "sha256sum") || !strings.Contains(noSHA, "exec /usr/local/bin/agent-bridge") || !strings.Contains(noSHA, "/tmp/.ax-bridge") {
		t.Fatalf("unexpected BridgeBootCmd without sha: %q", noSHA)
	}
}
