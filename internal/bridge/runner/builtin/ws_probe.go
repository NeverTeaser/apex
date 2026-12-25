package builtin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	maxStreamEmitBytes = 128 * 1024
	maxWSTreeEntries   = 500
	maxWSReadBytes     = 256 * 1024
	maxWSDiffBytes     = 512 * 1024
)

type shellStreamWriter struct {
	kind  string
	write func(kind string, p []byte)
}

func (w shellStreamWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.write(w.kind, p)
	}
	return len(p), nil
}

func (t *ToolExecutor) execRunShellStream(ctx context.Context, sessionEnv map[string]string, reqID, execID, sid, command string, timeoutSec int, emit runtime.EmitFunc) (string, int) {
	if blocked := checkRestrictedShellCommand(command); blocked != "" {
		return blocked, 1
	}
	tctx, cancel := context.WithTimeout(ctx, time.Duration(min(cmp.Or(max(timeoutSec, 0), 45), 180))*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "sh", "-c", command)
	cmd.Dir = runtime.EffectiveWorkDir(t.workspaceDir)
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = sanitizeShellEnv(os.Environ(), sessionEnv)

	var (
		mu          sync.Mutex
		combined    bytes.Buffer
		pending     strings.Builder
		emitted     int
		lastFlush   = time.Now()
		pendingKind = "stdout"
	)
	flushLocked := func(force bool) {
		if emit == nil || pending.Len() == 0 {
			return
		}
		if !force && pending.Len() < 2048 && time.Since(lastFlush) < 200*time.Millisecond {
			return
		}
		chunk := pending.String()
		pending.Reset()
		lastFlush = time.Now()
		emit(protocol.BridgeEvent{
			ReqID:     reqID,
			ExecID:    execID,
			SessionID: sid,
			Type:      protocol.EventToolOutput,
			Tool:      "run_shell",
			Content:   chunk,
			Meta:      map[string]any{"stream": pendingKind},
			Timestamp: time.Now(),
		})
	}
	onChunk := func(kind string, p []byte) {
		mu.Lock()
		if combined.Len() < maxStreamEmitBytes {
			rem := maxStreamEmitBytes - combined.Len()
			combined.Write(p[:min(len(p), rem)])
		}
		if emit != nil && emitted < maxStreamEmitBytes {
			take := min(len(p), maxStreamEmitBytes-emitted)
			if pending.Len() > 0 && pendingKind != kind {
				flushLocked(true)
			}
			pendingKind = kind
			pending.WriteString(sanitizeShellChunk(p[:take]))
			emitted += take
			flushLocked(false)
		}
		mu.Unlock()
	}
	cmd.Stdout = shellStreamWriter{kind: "stdout", write: onChunk}
	cmd.Stderr = shellStreamWriter{kind: "stderr", write: onChunk}

	err := cmd.Run()

	mu.Lock()
	flushLocked(true)
	rawOut := sanitizeShellOutput(combined.String())
	mu.Unlock()

	text := runtime.TruncateToolText(rawOut, 16*1024)
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return cmp.Or(text, "(command succeeded with empty output)"), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return cmp.Or(text, err.Error()), ee.ExitCode()
	} else if err != nil {
		return cmp.Or(text, err.Error()), 1
	}
	return cmp.Or(text, "(command succeeded with empty output)"), 0
}

type wsTreeNode struct {
	Path      string    `json:"path"`
	Name      string    `json:"name"`
	IsDir     bool      `json:"is_dir"`
	Size      int64     `json:"size,omitempty"`
	ModTime   time.Time `json:"mod_time,omitempty"`
	GitStatus string    `json:"git_status,omitempty"`
}

func (t *ToolExecutor) execWSTree(ctx context.Context, rawArgs string) (string, int) {
	var args struct {
		Path       string `json:"path"`
		MaxEntries int    `json:"max_entries"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	root, err := t.resolvePath(args.Path)
	if err != nil {
		return err.Error(), 1
	}
	limit := min(cmp.Or(max(args.MaxEntries, 0), maxWSTreeEntries), 1000)
	gitMap, isGit := t.gitStatusMap(ctx)
	wsBase := filepath.Clean(t.workspaceDir)

	var entries []wsTreeNode
	truncated := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || p == root {
			return nil
		}
		if d.IsDir() && skipWalkDirs[d.Name()] {
			return filepath.SkipDir
		}
		if len(entries) >= limit {
			truncated = true
			return fs.SkipAll
		}
		rel, rerr := filepath.Rel(wsBase, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == ".ax" || strings.HasPrefix(rel, ".ax/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		var sz int64
		var mt time.Time
		if info, ierr := d.Info(); ierr == nil {
			if !d.IsDir() {
				sz = info.Size()
			}
			mt = info.ModTime().UTC()
		}
		entries = append(entries, wsTreeNode{
			Path:      rel,
			Name:      d.Name(),
			IsDir:     d.IsDir(),
			Size:      sz,
			ModTime:   mt,
			GitStatus: gitMap[rel],
		})
		return nil
	})
	slices.SortFunc(entries, func(a, b wsTreeNode) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	out, _ := json.Marshal(map[string]any{
		"root":      cmp.Or(strings.TrimSpace(args.Path), "."),
		"is_git":    isGit,
		"truncated": truncated,
		"entries":   entries,
	})
	return string(out), 0
}

func (t *ToolExecutor) execWSRead(rawArgs string) (string, int) {
	var args struct {
		Path     string `json:"path"`
		MaxBytes int    `json:"max_bytes"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return "path is required", 1
	}
	target, err := t.resolvePath(args.Path)
	if err != nil {
		return err.Error(), 1
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		return fmt.Sprintf("cannot read file %q", args.Path), 1
	}
	limit := min(cmp.Or(max(args.MaxBytes, 0), maxWSReadBytes), maxWSReadBytes)
	f, err := os.Open(target)
	if err != nil {
		return err.Error(), 1
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit+1)))
	if err != nil {
		return err.Error(), 1
	}
	truncated := len(raw) > limit
	if truncated {
		raw = raw[:limit]
	}
	binary := isBinaryData(raw[:min(len(raw), 8192)])
	content := ""
	if !binary {
		content = string(raw)
	}
	out, _ := json.Marshal(map[string]any{
		"path":      filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(args.Path), "/")),
		"size":      info.Size(),
		"binary":    binary,
		"truncated": truncated,
		"content":   content,
	})
	return string(out), 0
}

func (t *ToolExecutor) gitStatusMap(ctx context.Context) (map[string]string, bool) {
	workDir := runtime.EffectiveWorkDir(t.workspaceDir)
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	chk := exec.CommandContext(tctx, "git", "rev-parse", "--is-inside-work-tree")
	chk.Dir = workDir
	if out, err := chk.Output(); err != nil || strings.TrimSpace(string(out)) != "true" {
		return nil, false
	}
	st := exec.CommandContext(tctx, "git", "status", "--porcelain")
	st.Dir = workDir
	raw, err := st.Output()
	if err != nil {
		return nil, true
	}
	relPrefix := ""
	if r, rerr := filepath.Rel(filepath.Clean(t.workspaceDir), workDir); rerr == nil && r != "." && !strings.HasPrefix(r, "..") {
		relPrefix = filepath.ToSlash(r) + "/"
	}
	res := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if len(line) < 4 {
			continue
		}
		code := strings.TrimSpace(line[:2])
		fp := strings.TrimSpace(line[3:])
		if idx := strings.LastIndex(fp, " -> "); idx >= 0 {
			fp = strings.TrimSpace(fp[idx+4:])
		}
		fp = strings.Trim(fp, `"`)
		res[relPrefix+filepath.ToSlash(fp)] = code
	}
	return res, true
}

func (t *ToolExecutor) execWSDiff(ctx context.Context, rawArgs string) (string, int) {
	var args struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	workDir := runtime.EffectiveWorkDir(t.workspaceDir)
	statusMap, isGit := t.gitStatusMap(ctx)
	if !isGit {
		out, _ := json.Marshal(map[string]any{
			"is_git": false,
			"files":  []any{},
			"diff":   "",
		})
		return string(out), 0
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	gitArgs := []string{"diff", "HEAD"}
	if p := strings.TrimSpace(args.Path); p != "" {
		gitArgs = append(gitArgs, "--", p)
	}
	cmd := exec.CommandContext(tctx, "git", gitArgs...)
	cmd.Dir = workDir
	rawDiff, err := cmd.Output()
	if err != nil {
		// Fallback when repository has no HEAD commit yet.
		fallbackArgs := []string{"diff"}
		if p := strings.TrimSpace(args.Path); p != "" {
			fallbackArgs = append(fallbackArgs, "--", p)
		}
		cmd2 := exec.CommandContext(tctx, "git", fallbackArgs...)
		cmd2.Dir = workDir
		rawDiff, _ = cmd2.Output()
	}
	truncated := len(rawDiff) > maxWSDiffBytes
	if truncated {
		rawDiff = rawDiff[:maxWSDiffBytes]
	}
	type diffFile struct {
		Path   string `json:"path"`
		Status string `json:"status"`
	}
	files := make([]diffFile, 0, len(statusMap))
	for p, st := range statusMap {
		files = append(files, diffFile{Path: p, Status: st})
	}
	slices.SortFunc(files, func(a, b diffFile) int { return strings.Compare(a.Path, b.Path) })
	out, _ := json.Marshal(map[string]any{
		"is_git":    true,
		"truncated": truncated,
		"files":     files,
		"diff":      string(rawDiff),
	})
	return string(out), 0
}

func (t *ToolExecutor) execMountSync(ctx context.Context, m protocol.DownlinkMessage) (string, int) {
	var args struct {
		URL       string `json:"url"`
		MountPath string `json:"mount_path"`
	}
	if err := json.Unmarshal([]byte(m.ToolArgs), &args); err != nil || strings.TrimSpace(args.URL) == "" {
		return "mount sync url is required", 1
	}
	targetURL, uerr := t.resolveInternalPlatformURL(args.URL, "")
	if uerr != nil {
		return uerr.Error(), 1
	}
	targetDir, err := t.resolvePath(cmp.Or(strings.TrimSpace(args.MountPath), "mounts/default"))
	if err != nil {
		return err.Error(), 1
	}
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return err.Error(), 1
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err.Error(), 1
	}
	if t.bridgeToken != "" {
		req.Header.Set("X-Bridge-Token", t.bridgeToken)
	}
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return err.Error(), 1
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Sprintf("mount sync http %d", resp.StatusCode), 1
	}
	subExec := &ToolExecutor{workspaceDir: targetDir, resolvedWorkspaceDir: targetDir, internalDir: t.internalDir}
	n, err := subExec.extractWorkspaceTarGz(resp.Body)
	if err != nil {
		return err.Error(), 1
	}
	res, _ := json.Marshal(map[string]any{"synced": true, "file_count": n, "mount_path": targetDir})
	return string(res), 0
}
