package service

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

var (
	samplePNG = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
	samplePDF = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
)

func TestUploadAndResolveAttachments(t *testing.T) {
	ax := testutil.NewMemAX()
	obj := testutil.NewMemObj()
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, obj, NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	// Upload PNG without task -> stored in shared _uploads bucket.
	pngArt, err := svc.UploadInputFile(adminCtx, "default", "", "receipt.png", "image/png", samplePNG)
	if err != nil {
		t.Fatalf("UploadInputFile png: %v", err)
	}
	if !strings.HasPrefix(pngArt.Key, "default/_uploads/inputs/att-") || pngArt.ContentType != "image/png" {
		t.Fatalf("unexpected png artifact: %+v", pngArt)
	}
	if !strings.Contains(pngArt.DownloadPath, "rpc/v1/files/artifacts/download?key=") {
		t.Fatalf("unexpected download path: %q", pngArt.DownloadPath)
	}

	// Upload PDF bound to a specific task.
	pdfArt, err := svc.UploadInputFile(adminCtx, "default", "ocr-agent", "invoice.pdf", "application/pdf", samplePDF)
	if err != nil {
		t.Fatalf("UploadInputFile pdf: %v", err)
	}
	if !strings.HasPrefix(pdfArt.Key, "default/ocr-agent/inputs/att-") || pdfArt.ContentType != "application/pdf" {
		t.Fatalf("unexpected pdf artifact: %+v", pdfArt)
	}

	// Reject unsupported file type.
	if _, err := svc.UploadInputFile(adminCtx, "default", "", "script.sh", "text/x-shellscript", []byte("#!/bin/sh\necho hi\n")); err == nil {
		t.Fatal("expected unsupported file type to fail")
	}

	// PrepareTurnAttachments: artifact_key + data URI base64.
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(samplePNG)
	norm, userArts, inputKeys, err := svc.PrepareTurnAttachments(adminCtx, "default", "ocr-agent", []protocol.Attachment{
		{ArtifactKey: pdfArt.Key},
		{URL: dataURI, Filename: "clip.png"},
	})
	if err != nil {
		t.Fatalf("PrepareTurnAttachments: %v", err)
	}
	if len(norm) != 2 || len(userArts) != 2 || len(inputKeys) != 2 {
		t.Fatalf("expected 2 normalized attachments, got norm=%d arts=%d keys=%d", len(norm), len(userArts), len(inputKeys))
	}
	if norm[1].ArtifactKey == "" || norm[1].DataBase64 != "" {
		t.Fatalf("expected inline base64 to be persisted as artifact_key when MinIO is configured, got %+v", norm[1])
	}

	// ResolveAttachmentsForLLM reads bytes from MinIO and returns base64 payloads.
	resolved, err := svc.ResolveAttachmentsForLLM(adminCtx, "default", norm)
	if err != nil {
		t.Fatalf("ResolveAttachmentsForLLM: %v", err)
	}
	if len(resolved) != 2 {
		t.Fatalf("expected 2 resolved LLM attachments, got %d", len(resolved))
	}
	if resolved[0].Kind != "pdf" || resolved[0].MimeType != "application/pdf" || resolved[0].DataBase64 == "" {
		t.Fatalf("unexpected resolved pdf: %+v", resolved[0])
	}
	if resolved[1].Kind != "image" || resolved[1].MimeType != "image/png" || resolved[1].DataBase64 == "" {
		t.Fatalf("unexpected resolved png: %+v", resolved[1])
	}

	// Cross-tenant resolution must be rejected.
	if _, err := svc.ResolveAttachmentsForLLM(adminCtx, "other-tenant", norm); err == nil {
		t.Fatal("expected cross-tenant ResolveAttachmentsForLLM to fail")
	}

	// SSRF guard rejects loopback URLs.
	if _, _, _, err := svc.PrepareTurnAttachments(adminCtx, "default", "ocr-agent", []protocol.Attachment{
		{URL: "http://127.0.0.1:8080/secret.png"},
	}); err == nil {
		t.Fatal("expected loopback attachment URL to be blocked")
	}

	// Reject > MaxAttachmentsPerTurn.
	tooMany := make([]protocol.Attachment, MaxAttachmentsPerTurn+1)
	for i := range tooMany {
		tooMany[i] = protocol.Attachment{ArtifactKey: pngArt.Key}
	}
	if _, _, _, err := svc.PrepareTurnAttachments(adminCtx, "default", "ocr-agent", tooMany); err == nil {
		t.Fatal("expected exceeding MaxAttachmentsPerTurn to fail")
	}
}

func TestValidateResponseFormat(t *testing.T) {
	if err := ValidateResponseFormat(nil); err != nil {
		t.Fatalf("nil: %v", err)
	}
	for _, rf := range []*protocol.ResponseFormat{
		{Type: "text"},
		{Type: "json_object"},
		{Type: "json_schema", JSONSchema: &protocol.ResponseFormatJSONSchema{Name: "ocr", Schema: map[string]any{"type": "object"}}},
	} {
		if err := ValidateResponseFormat(rf); err != nil {
			t.Fatalf("expected valid %+v, got %v", rf, err)
		}
	}
	if err := ValidateResponseFormat(&protocol.ResponseFormat{Type: "json_schema"}); err == nil {
		t.Fatal("expected json_schema without schema to fail")
	}
	if err := ValidateResponseFormat(&protocol.ResponseFormat{Type: "xml"}); err == nil {
		t.Fatal("expected unknown response_format type to fail")
	}
	gotPaths := formatSandboxInputPaths([]string{"default/t1/inputs/a.pdf", "default/t2/inputs/a.pdf", "default/t1/inputs/b.png"})
	wantPaths := []string{"/workspace/inputs/a.pdf", "/workspace/inputs/a_2.pdf", "/workspace/inputs/b.png"}
	if strings.Join(gotPaths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("formatSandboxInputPaths = %v, want %v", gotPaths, wantPaths)
	}
}

func TestRunUserAttachmentsPersistedInTranscript(t *testing.T) {
	ax := testutil.NewMemAX()
	obj := testutil.NewMemObj()
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, obj, NewSessionHub(), nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	art := protocol.ArtifactInfo{Key: "default/ocr/inputs/att-1234-a.png", Task: "ocr", Atespace: "default", Filename: "a.png", ContentType: "image/png", Size: 12}
	svc.StartRunWithOptions(ctx, StartRunOptions{
		RunID: "run-att-1", Atespace: "default", TaskName: "ocr", SessionID: "s1",
		Prompt: "识别图片内容", Source: domain.RunSourceUIChat, UserAttachments: []protocol.ArtifactInfo{art},
	})
	run, err := meta.GetRun(ctx, "run-att-1")
	if err != nil || run == nil {
		t.Fatalf("GetRun: %v", err)
	}
	_, _, err = svc.completeRun(ctx, run, []domain.RunEventRecord{
		{Seq: 1, Event: protocol.BridgeEvent{Type: protocol.EventDelta, Content: `{"ok":true}`}},
	}, finishRunSpec{status: "completed", appendTranscript: true})
	if err != nil {
		t.Fatalf("completeRun: %v", err)
	}
	msgs, err := meta.ListTranscript(ctx, "default", "ocr", "s1", 20)
	if err != nil {
		t.Fatalf("GetTranscript: %v", err)
	}
	if len(msgs) != 2 || msgs[0].Role != "user" {
		t.Fatalf("expected 2 transcript messages, got %+v", msgs)
	}
	if len(msgs[0].Artifacts) != 1 || msgs[0].Artifacts[0].Key != art.Key {
		t.Fatalf("expected user transcript message to preserve attachment artifacts, got %+v", msgs[0].Artifacts)
	}
}
