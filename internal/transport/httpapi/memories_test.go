package httpapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestBridgeMemoryBatchAndVersionInvalidation(t *testing.T) {
	ctx := t.Context()
	meta := testutil.NewMemMeta()
	const token = "test-bridge"
	svc := service.NewHubService(config.Config{DefaultAtespace: "default", BridgeToken: token}, testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(meta)
	srv := httptest.NewServer(NewServer(svc, nil, nil).Handler())
	defer srv.Close()
	content := []string{strings.Repeat("中文", 85000) + "tail", "second"}
	var ids []string
	for _, body := range content {
		m, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{Name: "大型文档", Content: body, InjectMode: "on_demand"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	if err := meta.UpsertSessionConfig(ctx, "default", "box", "sid", domain.SessionConfig{MemoryIDs: ids}); err != nil {
		t.Fatal(err)
	}
	var dl protocol.DownlinkMessage
	svc.EnrichDownlinkForSession(ctx, "default", "box", "sid", &dl)
	if len(dl.Memories) != 2 || dl.Memories[0].Content != "" || dl.Memories[1].ReadKey == "" {
		t.Fatal("expected two deferred documents")
	}
	key := dl.Memories[0].ReadKey
	if _, err := runtime.FetchMemoryBodies(ctx, srv.URL, "wrong", []string{key}); err == nil {
		t.Fatal("missing bridge authentication")
	}
	if _, err := runtime.FetchMemoryBodies(ctx, srv.URL, token, ids); err == nil {
		t.Fatal("document IDs must not authorize reads")
	}
	if err := runtime.NewProfileManager(srv.URL, token).LoadMemoryFiles(ctx, dl.Memories); err != nil {
		t.Fatal(err)
	}
	for i, m := range dl.Memories {
		if m.ReadKey != "" || m.Content != content[i] {
			t.Fatalf("incomplete body at %d", i)
		}
	}
	if _, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{ID: ids[0], Name: "changed", Content: "changed", ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.FetchMemoryBodies(ctx, srv.URL, token, []string{key}); err == nil {
		t.Fatal("old grant survived an edit")
	}
}

func TestUploadMemoryStreamingMultipartAndBounds(t *testing.T) {
	env := newStudioTestEnv(t)

	// 1. Valid streaming Markdown upload with form fields.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("category", "sop")
	_ = mw.WriteField("inject_mode", "on_demand")
	_ = mw.WriteField("is_shared", "true")
	fw, err := mw.CreateFormFile("file", "runbook.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("# Runbook\nCheck readyz.\n"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/rpc/v1/files/memories/upload", &buf)
	req.Header.Set("Authorization", "Bearer "+env.adminKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d body=%s", rec.Code, rec.Body.String())
	}
	var saved domain.Memory
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Category != "sop" || saved.InjectMode != "on_demand" || !saved.IsShared || !strings.Contains(saved.Content, "Check readyz.") {
		t.Fatalf("unexpected uploaded memory: %+v", saved)
	}

	// 2. Oversized file (>512KB) rejected with 400 cleanly.
	var big bytes.Buffer
	mw2 := multipart.NewWriter(&big)
	fw2, _ := mw2.CreateFormFile("file", "huge.md")
	_, _ = fw2.Write(bytes.Repeat([]byte("a"), 512*1024+16))
	_ = mw2.Close()
	req2 := httptest.NewRequest(http.MethodPost, "/rpc/v1/files/memories/upload", &big)
	req2.Header.Set("Authorization", "Bearer "+env.adminKey)
	req2.Header.Set("Content-Type", mw2.FormDataContentType())
	rec2 := httptest.NewRecorder()
	env.handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >512KB markdown upload, got %d", rec2.Code)
	}

	// 3. readMultipartUpload enforces maxBodyBytes and supports multiple files + repeated values.
	var multi bytes.Buffer
	mw3 := multipart.NewWriter(&multi)
	_ = mw3.WriteField("paths", "dir/a.txt")
	_ = mw3.WriteField("paths", "dir/b.txt")
	p1, _ := mw3.CreateFormFile("files", "a.txt")
	_, _ = p1.Write([]byte("hello"))
	p2, _ := mw3.CreateFormFile("files", "b.txt")
	_, _ = p2.Write([]byte("world"))
	_ = mw3.Close()
	req3 := httptest.NewRequest(http.MethodPost, "/upload?extract_archives=1", &multi)
	req3.Header.Set("Content-Type", mw3.FormDataContentType())
	up, err := readMultipartUpload(httptest.NewRecorder(), req3, 4096, 1024)
	if err != nil {
		t.Fatalf("readMultipartUpload failed: %v", err)
	}
	if len(up.Files["files"]) != 2 || len(up.Values["paths"]) != 2 || up.FormValue("extract_archives") != "1" {
		t.Fatalf("unexpected multi upload: files=%d paths=%v query=%q", len(up.Files["files"]), up.Values["paths"], up.FormValue("extract_archives"))
	}
	// Exceeding maxBodyBytes fails immediately.
	var over bytes.Buffer
	mw4 := multipart.NewWriter(&over)
	p4, _ := mw4.CreateFormFile("files", "x.bin")
	_, _ = p4.Write(bytes.Repeat([]byte("z"), 2048))
	_ = mw4.Close()
	req4 := httptest.NewRequest(http.MethodPost, "/upload", &over)
	req4.Header.Set("Content-Type", mw4.FormDataContentType())
	if _, err := readMultipartUpload(httptest.NewRecorder(), req4, 512, 4096); err == nil {
		t.Fatal("expected maxBodyBytes error")
	}
}
