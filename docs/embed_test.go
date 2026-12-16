package docs

import (
	"bytes"
	"compress/gzip"
	"io"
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
}
