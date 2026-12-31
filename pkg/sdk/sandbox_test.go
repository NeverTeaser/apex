package sdk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSandboxClientEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer kak_sbx" {
			t.Errorf("unexpected auth header: %q", got)
		}
		if got := r.Header.Get("X-End-User-Id"); got != "user-7" {
			t.Errorf("unexpected end-user header: %q", got)
		}
		switch r.URL.Path {
		case "/rpc/v1/sandboxTemplate.upsert":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"sbt-1","name":"base","image":"python:3.12"}}`))
		case "/rpc/v1/sandboxTemplate.list":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"items":[{"id":"sbt-1","name":"base"}]}}`))
		case "/rpc/v1/sandbox.exec":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"exec_id":"exec-1","status":"succeeded","exit_code":0,"output":"hello","duration_ms":120}}`))
		case "/rpc/v1/sandbox.stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: output\ndata: {\"type\":\"output\",\"exec_id\":\"exec-1\",\"stream\":\"stdout\",\"content\":\"line1\",\"timestamp\":\"2026-12-30T00:00:00Z\"}\n\nevent: done\ndata: {\"type\":\"done\",\"exec_id\":\"exec-1\",\"status\":\"succeeded\",\"exit_code\":0,\"commit_status\":\"committed\",\"committed_version\":2,\"artifacts\":[{\"key\":\"default/_sandbox/out.txt\",\"filename\":\"out.txt\"}],\"timestamp\":\"2026-12-30T00:00:01Z\"}\n\n"))
		case "/rpc/v1/sandbox.instances":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"instances":[{"task_name":"sbx-1","kind":"standalone_warm","online":true,"storage_key":"u1"}]}}`))
		case "/rpc/v1/sandbox.debugExec":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"task_name":"sbx-1","exit_code":0,"output":"ok","duration_ms":15}}`))
		case "/rpc/v1/sandbox/files/upload":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"file_ref":"inp-1","filename":"in.csv","size":3,"sha256":"abc","content_type":"text/csv"}}`))
		case "/rpc/v1/files.write":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"storage_key":"u1","version":1,"path":"a.txt","size":2,"sha256":"def"}}`))
		case "/rpc/v1/files.read":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"storage_key":"u1","version":1,"path":"a.txt","encoding":"utf8","content":"hi"}}`))
		case "/rpc/v1/files.publish":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"key":"default/_sandbox/a.txt","filename":"a.txt","size":2}}`))
		case "/rpc/v1/files/artifacts/download":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("hi"))
		default:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"deleted":true}}`))
		}
	}))
	defer srv.Close()

	sb := NewSandboxClient(srv.URL, WithAPIKey("kak_sbx"), WithEndUser("user-7"))
	ctx := context.Background()

	tpl, err := sb.UpsertTemplate(ctx, UpsertSandboxTemplateRequest{Name: "base", Image: "python:3.12"})
	if err != nil || tpl.Name != "base" {
		t.Fatalf("UpsertTemplate: %+v %v", tpl, err)
	}
	tpls, err := sb.ListTemplates(ctx)
	if err != nil || len(tpls) != 1 {
		t.Fatalf("ListTemplates: %+v %v", tpls, err)
	}
	ex, err := sb.Exec(ctx, SandboxExecRequest{Template: "base", Command: []string{"echo", "hello"}})
	if err != nil || ex.ExecID != "exec-1" || ex.DurationMs != 120 {
		t.Fatalf("Exec: %+v %v", ex, err)
	}
	var streamed strings.Builder
	var doneEv StreamEvent
	if err := sb.Stream(ctx, "exec-1", func(ev StreamEvent) error {
		if ev.Event == "output" {
			if ev.ExecID != "exec-1" || ev.Stream != "stdout" || ev.Timestamp == "" {
				t.Errorf("unexpected output stream metadata: %+v", ev)
			}
			streamed.WriteString(ev.Content)
		}
		if ev.Event == "done" {
			doneEv = ev
		}
		return nil
	}); err != nil || streamed.String() != "line1" {
		t.Fatalf("Stream: %q %v", streamed.String(), err)
	}
	if doneEv.Status != "succeeded" || doneEv.CommitStatus != "committed" || doneEv.CommittedVersion != 2 || len(doneEv.Artifacts) != 1 {
		t.Fatalf("unexpected done event: %+v", doneEv)
	}
	insts, err := sb.ListInstances(ctx)
	if err != nil || len(insts) != 1 || insts[0].TaskName != "sbx-1" {
		t.Fatalf("ListInstances: %+v %v", insts, err)
	}
	dbg, err := sb.DebugExec(ctx, SandboxDebugExecRequest{TaskName: "sbx-1", Command: []string{"ls"}})
	if err != nil || dbg.ExitCode != 0 {
		t.Fatalf("DebugExec: %+v %v", dbg, err)
	}
	up, err := sb.UploadInput(ctx, "in.csv", []byte("a,b"))
	if err != nil || up.FileRef != "inp-1" {
		t.Fatalf("UploadInput: %+v %v", up, err)
	}
	wres, err := sb.WriteFile(ctx, StorageWriteRequest{StorageKey: "u1", Path: "a.txt", Content: "hi"})
	if err != nil || wres.Version != 1 {
		t.Fatalf("WriteFile: %+v %v", wres, err)
	}
	rres, err := sb.ReadFile(ctx, StorageReadRequest{StorageKey: "u1", Path: "a.txt"})
	if err != nil || rres.Content != "hi" {
		t.Fatalf("ReadFile: %+v %v", rres, err)
	}
	art, err := sb.PublishFile(ctx, StoragePublishRequest{StorageKey: "u1", Path: "a.txt"})
	if err != nil || art.Key == "" {
		t.Fatalf("PublishFile: %+v %v", art, err)
	}
	rc, _, _, err := sb.DownloadArtifact(ctx, art.Key)
	if err != nil {
		t.Fatalf("DownloadArtifact: %v", err)
	}
	raw, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(raw) != "hi" {
		t.Fatalf("unexpected artifact payload: %q", string(raw))
	}
}
