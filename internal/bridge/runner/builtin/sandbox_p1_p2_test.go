package builtin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestP1_3_StorageSyncConcurrentMkdirAndNestedDotAX(t *testing.T) {
	blobs := map[string][]byte{}
	var entries []StorageSyncEntry
	for i := range 20 {
		body := []byte(fmt.Sprintf("payload-%02d", i))
		sum := sha256.Sum256(body)
		sha := hex.EncodeToString(sum[:])
		blobs[sha] = body
		entries = append(entries, StorageSyncEntry{
			Path: fmt.Sprintf("a/b/c/file-%02d.txt", i), Size: int64(len(body)), Mode: 0o644, SHA256: sha,
		})
	}
	nestedBody := []byte("nested-dot-ax-content")
	nestedSum := sha256.Sum256(nestedBody)
	nestedSHA := hex.EncodeToString(nestedSum[:])
	blobs[nestedSHA] = nestedBody
	entries = append(entries, StorageSyncEntry{
		Path: "sub/.ax/keep.txt", Size: int64(len(nestedBody)), Mode: 0o644, SHA256: nestedSHA,
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sha := r.URL.Query().Get("sha")
		if r.Method == http.MethodGet {
			raw, ok := blobs[sha]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(raw)
			return
		}
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ws := t.TempDir()
	// Pre-populate internal .ax file that must stay ignored.
	_ = os.MkdirAll(filepath.Join(ws, ".ax"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, ".ax", "internal.log"), []byte("internal"), 0o600)

	te := NewToolExecutor(config.Config{WorkspaceDir: ws}, nil)
	syncArgs, _ := json.Marshal(StorageSyncArgs{
		StorageID:   "stg-1",
		Version:     1,
		BlobBaseURL: srv.URL + "/blob?t=1",
		Entries:     entries,
		CleanExtra:  true,
	})
	out, code := te.execStorageSync(context.Background(), protocol.DownlinkMessage{ToolArgs: string(syncArgs)})
	if code != 0 {
		t.Fatalf("execStorageSync failed (code=%d): %s", code, out)
	}

	gotNested, err := os.ReadFile(filepath.Join(ws, "sub", ".ax", "keep.txt"))
	if err != nil || string(gotNested) != "nested-dot-ax-content" {
		t.Fatalf("expected nested sub/.ax/keep.txt synced, got %q err=%v", string(gotNested), err)
	}

	// Commit must include sub/.ax/keep.txt and exclude top-level .ax/internal.log.
	commitArgs, _ := json.Marshal(StorageCommitArgs{
		StorageID:     "stg-1",
		BlobUploadURL: srv.URL + "/blob?t=1",
		Baseline:      map[string]string{},
	})
	cout, ccode := te.execStorageCommit(context.Background(), protocol.DownlinkMessage{ToolArgs: string(commitArgs)})
	if ccode != 0 {
		t.Fatalf("execStorageCommit failed (code=%d): %s", ccode, cout)
	}
	var res StorageCommitResult
	if err := json.Unmarshal([]byte(cout), &res); err != nil {
		t.Fatalf("unmarshal commit result: %v", err)
	}
	foundNested := false
	for _, e := range res.Entries {
		if e.Path == ".ax/internal.log" || strings.HasPrefix(e.Path, ".ax/") {
			t.Fatalf("top-level .ax file leaked into commit: %+v", e)
		}
		if e.Path == "sub/.ax/keep.txt" {
			foundNested = true
		}
	}
	if !foundNested || res.FileCount != 21 {
		t.Fatalf("expected 21 entries including sub/.ax/keep.txt, got count=%d foundNested=%v", res.FileCount, foundNested)
	}
}

func TestP1_4_ExecArgvSpillDirDoesNotPolluteWorkspace(t *testing.T) {
	ws := t.TempDir()
	te := NewToolExecutor(config.Config{WorkspaceDir: ws}, nil)

	// Generate >20 KiB stdout to trigger output spill.
	args, _ := json.Marshal(ExecArgvArgs{
		Command:        []string{"sh", "-c", "head -c 24576 /dev/zero | tr '\\0' 'x'"},
		TimeoutSeconds: 15,
	})
	_, code, _ := te.execArgvStream(context.Background(), protocol.DownlinkMessage{ToolArgs: string(args)}, nil)
	if code != 0 {
		t.Fatalf("execArgvStream exited with code %d", code)
	}
	if _, err := os.Stat(filepath.Join(ws, ".state")); !os.IsNotExist(err) {
		t.Fatalf("expected no .state directory inside workspace, got err=%v", err)
	}
	// Commit must find 0 user files (spill went into .ax/shell_out).
	commitArgs, _ := json.Marshal(StorageCommitArgs{
		StorageID: "stg-spill",
		Baseline:  map[string]string{},
	})
	cout, ccode := te.execStorageCommit(context.Background(), protocol.DownlinkMessage{ToolArgs: string(commitArgs)})
	if ccode != 0 {
		t.Fatalf("execStorageCommit failed: %s", cout)
	}
	var res StorageCommitResult
	if err := json.Unmarshal([]byte(cout), &res); err != nil {
		t.Fatalf("unmarshal commit: %v", err)
	}
	if res.FileCount != 0 {
		t.Fatalf("expected spill output not to pollute committed files, got %+v", res.Entries)
	}
}
