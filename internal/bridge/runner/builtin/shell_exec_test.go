package builtin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestRunShellBashFeaturesWorkdirSpillAndTimeout(t *testing.T) {
	ws := t.TempDir()
	subDir := filepath.Join(ws, "sub", "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "marker.txt"), []byte("inside-sub-pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	te := NewToolExecutor(bridgecfg.Config{WorkspaceDir: ws, Runner: ToolExecRunnerName}, nil)
	ctx := context.Background()

	// 1. Bash features work when bash is available on host.
	if _, err := exec.LookPath("bash"); err == nil {
		args, _ := json.Marshal(map[string]any{
			"command": `set -o pipefail; arr=(alpha beta gamma); [[ "${arr[1]}" == "beta" ]] && echo "bash-ok:${arr[2]}"`,
		})
		out, code, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
			ReqID: "req-bash", ExecID: "exec-bash", ToolName: "run_shell", ToolArgs: string(args),
		})
		if code != 0 || strings.TrimSpace(out) != "bash-ok:gamma" {
			t.Fatalf("expected bash syntax to succeed, got code=%d out=%q", code, out)
		}
	}

	// 2. workdir runs inside requested subdirectory and enforces workspace/.ax guards.
	wdArgs, _ := json.Marshal(map[string]any{
		"command": "cat marker.txt",
		"workdir": "sub/pkg",
	})
	out, code, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-wd", ExecID: "exec-wd", ToolName: "run_shell", ToolArgs: string(wdArgs),
	})
	if code != 0 || strings.TrimSpace(out) != "inside-sub-pkg" {
		t.Fatalf("workdir execution failed: code=%d out=%q", code, out)
	}
	for _, badWD := range []string{"../../etc", ".ax", "sub/pkg/marker.txt", "does-not-exist"} {
		badArgs, _ := json.Marshal(map[string]any{"command": "pwd", "workdir": badWD})
		_, badCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
			ReqID: "req-wd-bad", ExecID: "exec-wd-bad", ToolName: "run_shell", ToolArgs: string(badArgs),
		})
		if badCode == 0 {
			t.Fatalf("expected workdir %q to be rejected", badWD)
		}
	}

	// 3. Large output >16KB preserves head + tail, spills full output to .state/shell_out/, and skips spill dir in snapshots.
	spillArgs, _ := json.Marshal(map[string]any{
		"command": `echo "HEAD_MARKER_START"; i=1; while [ "$i" -le 450 ]; do printf "line-%04d 中文内容 payload-abcdef012345678901234567890123456789\n" "$i"; i=$((i+1)); done; echo "TAIL_MARKER_FATAL_ERROR"`,
	})
	spillOut, spillCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-spill", ExecID: "exec-spill-42", ToolName: "run_shell", ToolArgs: string(spillArgs),
	})
	spillFile := filepath.Join(ws, ".state", "shell_out", "exec-spill-42.log")
	if spillCode != 0 || !utf8.ValidString(spillOut) {
		t.Fatalf("spill command failed or produced invalid UTF-8: code=%d valid=%v", spillCode, utf8.ValidString(spillOut))
	}
	for _, want := range []string{"HEAD_MARKER_START", "TAIL_MARKER_FATAL_ERROR", "output truncated:", filepath.ToSlash(spillFile)} {
		if !strings.Contains(spillOut, want) {
			t.Fatalf("spill output missing %q:\n%s", want, spillOut)
		}
	}
	fullDisk, err := os.ReadFile(spillFile)
	if err != nil {
		t.Fatalf("expected full output file at %s: %v", spillFile, err)
	}
	if !strings.Contains(string(fullDisk), "line-0225") || !strings.Contains(string(fullDisk), "TAIL_MARKER_FATAL_ERROR") {
		t.Fatalf("spilled file missing middle or tail lines: size=%d", len(fullDisk))
	}
	// Verify grep_search and find_files skip .state/shell_out logs while direct read_file works.
	if gOut, gCode := te.executeTool(ctx, nil, "req-g", "grep_search", `{"pattern":"TAIL_MARKER_FATAL_ERROR"}`); gCode != 0 || strings.Contains(gOut, "shell_out") {
		t.Fatalf("grep_search should skip .state/shell_out logs: code=%d out=%q", gCode, gOut)
	}
	readSpillArgs, _ := json.Marshal(map[string]any{"path": filepath.ToSlash(spillFile), "start_line": 1, "end_line": 5})
	if rOut, rCode := te.executeTool(ctx, nil, "req-r", "read_file", string(readSpillArgs)); rCode != 0 || !strings.Contains(rOut, "HEAD_MARKER_START") {
		t.Fatalf("direct read_file on spilled shell_out log failed: code=%d out=%q", rCode, rOut)
	}
	// Verify snapshot archive excludes .state/shell_out/.
	rawSnap, _, _, err := te.packWorkspaceTarGz()
	if err != nil {
		t.Fatalf("packWorkspaceTarGz failed: %v", err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(rawSnap))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, terr := tr.Next()
		if errors.Is(terr, io.EOF) {
			break
		}
		if terr != nil {
			t.Fatal(terr)
		}
		if strings.Contains(hdr.Name, "shell_out") {
			t.Fatalf("ephemeral shell_out log leaked into snapshot: %s", hdr.Name)
		}
	}

	// 4. Timeout returns exit code 124 and preserves partial stdout emitted before timeout.
	toArgs, _ := json.Marshal(map[string]any{
		"command":         `echo "PARTIAL_BEFORE_TIMEOUT"; sleep 5`,
		"timeout_seconds": 1,
	})
	toOut, toCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-to", ExecID: "exec-to", ToolName: "run_shell", ToolArgs: string(toArgs),
	})
	if toCode != 124 || !strings.Contains(toOut, "PARTIAL_BEFORE_TIMEOUT") || !strings.Contains(toOut, "[command timed out after 1s]") {
		t.Fatalf("expected timeout code 124 with partial output, got code=%d out=%q", toCode, toOut)
	}
}

func extractTestJobID(out string) string {
	for _, field := range strings.Fields(out) {
		if strings.HasPrefix(field, "job-") {
			return strings.TrimRight(field, ",.)\"")
		}
	}
	return ""
}

func TestRunShellBackgroundJobsWaitStopTimeoutAndCleanup(t *testing.T) {
	ws := t.TempDir()
	var uploadedName string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploadedName = r.URL.Query().Get("filename")
		_ = json.NewEncoder(w).Encode(protocol.ArtifactInfo{
			Key: "default/coder/" + uploadedName, Task: "coder", Atespace: "default", Filename: uploadedName, Size: 10,
		})
	}))
	defer srv.Close()

	pub := artifact.NewPublisher(srv.URL, "tok", "default", "sbe-bg", ws)
	te := NewToolExecutor(bridgecfg.Config{WorkspaceDir: ws, Runner: ToolExecRunnerName}, pub)
	defer func() { _ = te.Close() }()
	ctx := context.Background()

	// 1. Start async job that completes quickly and writes an output artifact.
	startArgs, _ := json.Marshal(map[string]any{
		"command":    `echo "BG_STEP_1"; sleep 0.2; mkdir -p outputs; echo "async-done" > outputs/async.txt; echo "BG_STEP_DONE"`,
		"background": true,
	})
	startOut, startCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-1", ExecID: "exec-bg-1", LogicalTask: "coder", ToolName: "run_shell", ToolArgs: string(startArgs),
	})
	jobID := extractTestJobID(startOut)
	if startCode != 0 || jobID == "" || !strings.Contains(startOut, "status: running") {
		t.Fatalf("failed to start background job: code=%d jobID=%q out=%q", startCode, jobID, startOut)
	}

	// 2. Wait returns promptly when job completes and auto-publishes outputs/async.txt.
	t0 := time.Now()
	waitArgs, _ := json.Marshal(map[string]any{"action": "wait", "job_id": jobID, "wait_seconds": 10})
	waitOut, waitCode, waitArts := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-2", ExecID: "exec-bg-2", LogicalTask: "coder", ToolName: "shell_job", ToolArgs: string(waitArgs),
	})
	if waitCode != 0 || time.Since(t0) > 4*time.Second || !strings.Contains(waitOut, "status: completed") || !strings.Contains(waitOut, "exit_code: 0") || !strings.Contains(waitOut, "BG_STEP_DONE") {
		t.Fatalf("wait failed: code=%d elapsed=%v out=%q", waitCode, time.Since(t0), waitOut)
	}
	if len(waitArts) != 1 || uploadedName != "async.txt" {
		t.Fatalf("expected shell_job wait to sync outputs/async.txt, got arts=%+v name=%q", waitArts, uploadedName)
	}

	// 3. List shows the job and keeps UTF-8 multiline commands valid single-line UTF-8.
	zhCmd := "echo '" + strings.Repeat("中文命令测试内容", 15) + "'\nsleep 0.05"
	zhArgs, _ := json.Marshal(map[string]any{"command": zhCmd, "background": true})
	zhOut, zhCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-zh", ExecID: "exec-bg-zh", ToolName: "run_shell", ToolArgs: string(zhArgs),
	})
	zhID := extractTestJobID(zhOut)
	if zhCode != 0 || zhID == "" {
		t.Fatalf("failed to start utf8 job: code=%d out=%q", zhCode, zhOut)
	}
	listOut, listCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-3", ExecID: "exec-bg-3", ToolName: "shell_job", ToolArgs: `{"action":"list"}`,
	})
	if listCode != 0 || !utf8.ValidString(listOut) || !strings.Contains(listOut, jobID) || !strings.Contains(listOut, zhID) || !strings.Contains(listOut, "status=completed") {
		t.Fatalf("list failed or invalid UTF-8: code=%d valid=%v out=%q", listCode, utf8.ValidString(listOut), listOut)
	}

	// 4. Start long-running job and stop it cleanly.
	longArgs, _ := json.Marshal(map[string]any{"command": `echo "SERVER_READY"; sleep 30`, "background": true})
	longOut, longCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-4", ExecID: "exec-bg-4", ToolName: "run_shell", ToolArgs: string(longArgs),
	})
	longID := extractTestJobID(longOut)
	if longCode != 0 || longID == "" {
		t.Fatalf("failed to start long job: code=%d out=%q", longCode, longOut)
	}
	stopArgs, _ := json.Marshal(map[string]any{"action": "stop", "job_id": longID})
	stopOut, stopCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-5", ExecID: "exec-bg-5", ToolName: "shell_job", ToolArgs: string(stopArgs),
	})
	if stopCode != 0 || !strings.Contains(stopOut, "status: stopped") || (!strings.Contains(stopOut, "exit_code: 143") && !strings.Contains(stopOut, "exit_code: 137")) {
		t.Fatalf("stop failed or non-POSIX signal exit code: code=%d out=%q", stopCode, stopOut)
	}

	// 5. Background job timeout marks timed_out with exit_code 124.
	toArgs, _ := json.Marshal(map[string]any{"command": `echo "BG_TIMEOUT_START"; sleep 10`, "background": true, "timeout_seconds": 1})
	toStartOut, toStartCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-6", ExecID: "exec-bg-6", ToolName: "run_shell", ToolArgs: string(toArgs),
	})
	toID := extractTestJobID(toStartOut)
	if toStartCode != 0 || toID == "" {
		t.Fatalf("failed to start timeout job: code=%d out=%q", toStartCode, toStartOut)
	}
	toWaitArgs, _ := json.Marshal(map[string]any{"action": "wait", "job_id": toID, "wait_seconds": 5})
	toWaitOut, toWaitCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-7", ExecID: "exec-bg-7", ToolName: "shell_job", ToolArgs: string(toWaitArgs),
	})
	if toWaitCode != 0 || !strings.Contains(toWaitOut, "status: timed_out") || !strings.Contains(toWaitOut, "exit_code: 124") {
		t.Fatalf("expected timed_out with exit_code 124, got code=%d out=%q", toWaitCode, toWaitOut)
	}

	// 6. Snapshot archive excludes .state/shell_jobs/.
	rawSnap, _, _, err := te.packWorkspaceTarGz()
	if err != nil {
		t.Fatalf("packWorkspaceTarGz failed: %v", err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(rawSnap))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, terr := tr.Next()
		if errors.Is(terr, io.EOF) {
			break
		}
		if terr != nil {
			t.Fatal(terr)
		}
		if strings.Contains(hdr.Name, "shell_jobs") {
			t.Fatalf("ephemeral shell_jobs log leaked into snapshot: %s", hdr.Name)
		}
	}

	// 7. Close() terminates remaining running background jobs cleanly.
	orphanOut, orphanCode, _ := te.ExecuteSingleTool(ctx, protocol.DownlinkMessage{
		ReqID: "req-bg-8", ExecID: "exec-bg-8", ToolName: "run_shell", ToolArgs: `{"command":"sleep 30","background":true}`,
	})
	if orphanCode != 0 || extractTestJobID(orphanOut) == "" {
		t.Fatalf("failed to start orphan job: code=%d out=%q", orphanCode, orphanOut)
	}
	if err := te.Close(); err != nil {
		t.Fatalf("ToolExecutor.Close failed: %v", err)
	}
}
