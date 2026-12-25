package docs

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedDocsAssets(t *testing.T) {
	if !strings.Contains(AgentSpecMD, "ACP") {
		t.Fatalf("expected AgentSpecMD to describe ACP runtime spec")
	}
	gz, err := gzip.NewReader(bytes.NewReader(ScalarStandaloneJSGz))
	if err != nil {
		t.Fatalf("ScalarStandaloneJSGz invalid gzip: %v", err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(io.LimitReader(gz, 2<<20))
	if err != nil || len(raw) < 100000 {
		t.Fatalf("ScalarStandaloneJSGz unexpected decoded size=%d err=%v", len(raw), err)
	}
	requiredSkillFiles := []string{
		"skill/SKILL.md",
		"skill/references/agent-setup-and-runtimes.md",
		"skill/references/api-and-sdk.md",
		"skill/references/events-hitl-and-production.md",
		"skill/scripts/cloud_agent_probe.py",
	}
	for _, p := range requiredSkillFiles {
		b, rerr := fs.ReadFile(AgentSkillFS, p)
		if rerr != nil || len(b) == 0 {
			t.Fatalf("embedded skill asset missing or empty: %s err=%v", p, rerr)
		}
	}
}
