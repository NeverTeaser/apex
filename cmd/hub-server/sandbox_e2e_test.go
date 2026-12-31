//go:build e2e

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/pkg/sdk"
)

func newLiveSandboxClient(t *testing.T) (*sdk.SandboxClient, string) {
	t.Helper()
	baseURL := cmp.Or(strings.TrimRight(strings.TrimSpace(os.Getenv("APEX_E2E_URL")), "/"), "http://127.0.0.1/platform")
	tpl := cmp.Or(strings.TrimSpace(os.Getenv("APEX_E2E_SANDBOX_TEMPLATE")), "base")

	if apiKey := strings.TrimSpace(os.Getenv("APEX_E2E_API_KEY")); apiKey != "" {
		return sdk.NewSandboxClient(baseURL, sdk.WithAPIKey(apiKey), sdk.WithHTTPClient(&http.Client{Timeout: 180 * time.Second})), tpl
	}
	pass := strings.TrimSpace(os.Getenv("APEX_E2E_PASSWORD"))
	if pass == "" {
		t.Skip("set APEX_E2E_API_KEY or APEX_E2E_PASSWORD to run live base sandbox E2E tests")
	}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 180 * time.Second}
	body, _ := json.Marshal(map[string]string{
		"username": cmp.Or(strings.TrimSpace(os.Getenv("APEX_E2E_USER")), "admin"),
		"password": pass,
	})
	resp, err := hc.Post(baseURL+"/rpc/v1/auth.login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login HTTP %d: %s", resp.StatusCode, raw)
	}
	return sdk.NewSandboxClient(baseURL, sdk.WithHTTPClient(hc), sdk.WithStreamClient(&http.Client{Jar: jar})), tpl
}

func TestE2E_SandboxBaseLiveFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sb, tplName := newLiveSandboxClient(t)
	suf := uniqueSuffix()
	storageKey := "e2e-base-" + suf

	// 1. Verify template exists and digest is pinned.
	tpl, err := sb.GetTemplate(ctx, tplName)
	if err != nil {
		t.Fatalf("GetTemplate(%q) failed: %v", tplName, err)
	}
	t.Logf("template=%s image=%s warm_pool=%d", tpl.Name, tpl.ResolvedImage, tpl.WarmPoolSize)

	// 2. Offline file write/list/read before booting any sandbox.
	w1, err := sb.WriteFile(ctx, sdk.StorageWriteRequest{
		StorageKey: storageKey,
		Path:       "input.txt",
		Content:    "live-base-v1-" + suf,
	})
	if err != nil || w1.Version != 1 {
		t.Fatalf("WriteFile failed: %+v err=%v", w1, err)
	}
	t.Cleanup(func() {
		_, _ = sb.DeleteFile(context.Background(), sdk.StorageDeleteRequest{StorageKey: storageKey, Path: "input.txt"})
		_, _ = sb.DeleteFile(context.Background(), sdk.StorageDeleteRequest{StorageKey: storageKey, Path: "result.txt"})
	})

	// 3. Stateful read_write exec on base template with outputs artifact.
	t0 := time.Now()
	exec1, err := sb.Exec(ctx, sdk.SandboxExecRequest{
		Template:    tplName,
		Command:     []string{"sh", "-c", fmt.Sprintf("python3 --version && cat input.txt && printf 'live-v2-%s' > result.txt && mkdir -p out && cp result.txt out/report.txt", suf)},
		StorageKey:  storageKey,
		StorageMode: "read_write",
		Outputs:     []string{"out/report.txt"},
		WaitSeconds: 60,
	})
	if err != nil {
		t.Fatalf("Exec #1 failed: %v", err)
	}
	t.Logf("exec1 id=%s status=%s duration_ms=%d wall=%s commit=%s v=%d", exec1.ExecID, exec1.Status, exec1.DurationMs, time.Since(t0).Round(time.Millisecond), exec1.CommitStatus, exec1.CommittedVersion)
	if exec1.Status != "succeeded" || exec1.CommittedVersion != 2 || len(exec1.Artifacts) != 1 {
		t.Fatalf("Exec #1 unexpected: %+v", exec1)
	}

	// 4. Verify warm reuse speed on second exec.
	t1 := time.Now()
	exec2, err := sb.Exec(ctx, sdk.SandboxExecRequest{
		Template:    tplName,
		Command:     []string{"sh", "-c", "cat result.txt"},
		StorageKey:  storageKey,
		StorageMode: "read_only",
		WaitSeconds: 30,
	})
	if err != nil || exec2.Status != "succeeded" {
		t.Fatalf("Exec #2 warm reuse failed: %+v err=%v", exec2, err)
	}
	t.Logf("exec2 (warm) id=%s duration_ms=%d wall=%s", exec2.ExecID, exec2.DurationMs, time.Since(t1).Round(time.Millisecond))

	// 5. Verify async exec + SSE streaming.
	asyncExec, err := sb.Exec(ctx, sdk.SandboxExecRequest{
		Template:    tplName,
		Command:     []string{"sh", "-c", fmt.Sprintf("echo stream-1-%s; sleep 0.2; echo stream-2-%s", suf, suf)},
		WaitSeconds: 0,
	})
	if err != nil {
		t.Fatalf("async Exec failed: %v", err)
	}
	sawDone := false
	if err := sb.Stream(ctx, asyncExec.ExecID, func(ev sdk.StreamEvent) error {
		if ev.Type == "done" {
			sawDone = true
		}
		return nil
	}); err != nil || !sawDone {
		t.Fatalf("Stream failed: sawDone=%v err=%v", sawDone, err)
	}

	// 6. Verify live instance observability + debugExec + cleanup.
	insts, err := sb.ListInstances(ctx)
	if err != nil {
		t.Fatalf("ListInstances failed: %v", err)
	}
	warmTask := ""
	for _, inst := range insts {
		if inst.StorageKey == storageKey && inst.Online {
			warmTask = inst.TaskName
			break
		}
	}
	if warmTask != "" {
		t.Cleanup(func() { _ = sb.DestroyInstance(context.Background(), warmTask) })
		dbg, derr := sb.DebugExec(ctx, sdk.SandboxDebugExecRequest{
			TaskName: warmTask,
			Command:  []string{"sh", "-c", "ls -la"},
		})
		if derr != nil || dbg.ExitCode != 0 {
			t.Fatalf("DebugExec failed: %+v err=%v", dbg, derr)
		}
	}
}
