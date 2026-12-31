package builtin

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	InternalToolSnapshotSave    = "__apex_snapshot_save"
	InternalToolSnapshotRestore = "__apex_snapshot_restore"
	InternalToolRunStartup      = "__apex_run_startup"
	InternalToolWSTree          = "__apex_ws_tree"
	InternalToolWSRead          = "__apex_ws_read"
	InternalToolWSDiff          = "__apex_ws_diff"
	InternalToolMountSync       = "__apex_mount_sync"

	maxSnapshotArchiveBytes = 256 << 20
	maxSnapshotSingleFile   = 64 << 20
	maxSnapshotFiles        = 15000
)

var snapshotSkipDirs = map[string]bool{
	".ax": true, "shell_out": true, "shell_jobs": true, "node_modules": true, ".venv": true, "__pycache__": true,
	".cache": true, ".npm": true, ".pnpm-store": true, ".pytest_cache": true,
}

func (t *ToolExecutor) executeInternalOp(ctx context.Context, m protocol.DownlinkMessage, op string) (string, int) {
	switch op {
	case InternalToolSnapshotSave:
		return t.execSnapshotSave(ctx, m)
	case InternalToolSnapshotRestore:
		return t.execSnapshotRestore(ctx, m)
	case InternalToolRunStartup:
		return t.execRunStartup(ctx, m)
	case InternalToolWSTree:
		return t.execWSTree(ctx, m.ToolArgs)
	case InternalToolWSRead:
		return t.execWSRead(m.ToolArgs)
	case InternalToolWSDiff:
		return t.execWSDiff(ctx, m.ToolArgs)
	case InternalToolMountSync:
		return t.execMountSync(ctx, m)
	case InternalToolStorageSync:
		return t.execStorageSync(ctx, m)
	case InternalToolStorageCommit:
		return t.execStorageCommit(ctx, m)
	default:
		return "unknown internal op: " + op, 1
	}
}

func (t *ToolExecutor) snapshotEndpoint(m protocol.DownlinkMessage) string {
	logicalTask := cmp.Or(strings.TrimSpace(m.LogicalTask), t.taskName)
	sid := cmp.Or(strings.TrimSpace(m.SessionID), "default")
	q := url.Values{}
	q.Set("atespace", t.atespace)
	q.Set("task", logicalTask)
	q.Set("session_id", sid)
	return t.platformURL + "/internal/bridge/session-snapshot?" + q.Encode()
}

func (t *ToolExecutor) packWorkspaceTarGz() ([]byte, string, int, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	root := filepath.Clean(t.workspaceDir)
	wsRoot, err := os.OpenRoot(root)
	if err != nil {
		_ = tw.Close()
		_ = gw.Close()
		return nil, "", 0, err
	}
	defer wsRoot.Close()
	rb := cmp.Or(t.resolvedWorkspaceDir, root)
	sep := string(os.PathSeparator)

	var totalBytes int64
	fileCount := 0
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || p == root {
			return nil //nolint:nilerr // skip unreadable entries during snapshot walk
		}
		name := d.Name()
		if d.IsDir() {
			if snapshotSkipDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		res, rerr := filepath.EvalSymlinks(p)
		if rerr != nil || isBadPath(rb, filepath.Clean(res), sep) {
			return nil //nolint:nilerr // skip dangling or out-of-workspace symlinks
		}
		info, ierr := d.Info()
		if ierr != nil || info.Size() > maxSnapshotSingleFile {
			return nil //nolint:nilerr // skip vanished or oversized files
		}
		if fileCount >= maxSnapshotFiles || totalBytes+info.Size() > maxSnapshotArchiveBytes {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil //nolint:nilerr // skip non-relative path
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, ".ax/") {
			return nil
		}
		f, oerr := wsRoot.Open(rel)
		if oerr != nil {
			return nil //nolint:nilerr // skip unreadable file during snapshot walk
		}
		hdr := &tar.Header{
			Name:    rel,
			Mode:    int64(info.Mode().Perm()),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = f.Close()
			return err
		}
		_, cerr := io.CopyN(tw, f, info.Size())
		_ = f.Close()
		if cerr != nil && !errors.Is(cerr, io.EOF) {
			return cerr
		}
		totalBytes += info.Size()
		fileCount++
		return nil
	})
	if walkErr != nil {
		_ = tw.Close()
		_ = gw.Close()
		return nil, "", 0, walkErr
	}
	if err := tw.Close(); err != nil {
		_ = gw.Close()
		return nil, "", 0, err
	}
	if err := gw.Close(); err != nil {
		return nil, "", 0, err
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), fileCount, nil
}

func (t *ToolExecutor) resolveInternalPlatformURL(rawURL, fallback string) (string, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		u = fallback
	}
	if u == "" {
		return "", errors.New("platform URL not configured")
	}
	if t.platformURL != "" && !strings.HasPrefix(u, t.platformURL+"/") {
		return "", errors.New("internal transfer URL must target configured platform origin")
	}
	return u, nil
}

func (t *ToolExecutor) execSnapshotSave(ctx context.Context, m protocol.DownlinkMessage) (string, int) {
	var args struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal([]byte(m.ToolArgs), &args)
	targetURL, uerr := t.resolveInternalPlatformURL(args.URL, pickStr(t.platformURL != "", t.snapshotEndpoint(m)))
	if uerr != nil {
		return uerr.Error(), 1
	}
	raw, sha, count, err := t.packWorkspaceTarGz()
	if err != nil {
		return fmt.Sprintf("pack workspace snapshot failed: %v", err), 1
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(raw))
	if err != nil {
		return err.Error(), 1
	}
	req.Header.Set("Content-Type", "application/gzip")
	if t.bridgeToken != "" {
		req.Header.Set("X-Bridge-Token", t.bridgeToken)
	}
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return fmt.Sprintf("upload snapshot failed: %v", err), 1
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Sprintf("upload snapshot http %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), 1
	}
	out, _ := json.Marshal(map[string]any{
		"saved":      true,
		"size":       len(raw),
		"sha256":     sha,
		"file_count": count,
	})
	return string(out), 0
}

func sanitizeSnapshotEntryPath(raw string) (string, bool) {
	p := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	clean := path.Clean(p)
	if p == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains("/"+clean+"/", "/../") {
		return "", false
	}
	if clean == ".ax" || strings.HasPrefix(clean, ".ax/") {
		return "", false
	}
	return clean, true
}

func (t *ToolExecutor) extractWorkspaceTarGz(r io.Reader) (int, error) {
	gz, err := gzip.NewReader(io.LimitReader(r, maxSnapshotArchiveBytes+1))
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	root := filepath.Clean(t.workspaceDir)
	rb := cmp.Or(t.resolvedWorkspaceDir, root)
	sep := string(os.PathSeparator)

	count := 0
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return count, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		rel, ok := sanitizeSnapshotEntryPath(hdr.Name)
		if !ok || hdr.Size < 0 || hdr.Size > maxSnapshotSingleFile || total+hdr.Size > maxSnapshotArchiveBytes || count >= maxSnapshotFiles {
			continue
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		if isBadPath(root, target, sep) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return count, err
		}
		if resDir, rerr := filepath.EvalSymlinks(filepath.Dir(target)); rerr != nil || isBadPath(rb, filepath.Clean(resDir), sep) {
			continue
		}
		if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		mode := os.FileMode(hdr.Mode) & 0o777
		if mode == 0 {
			mode = 0o600
		}
		f, oerr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if oerr != nil {
			return count, oerr
		}
		n, cerr := io.CopyN(f, tr, hdr.Size)
		_ = f.Close()
		if cerr != nil && !errors.Is(cerr, io.EOF) {
			return count, cerr
		}
		total += n
		count++
	}
	return count, nil
}

func (t *ToolExecutor) execSnapshotRestore(ctx context.Context, m protocol.DownlinkMessage) (string, int) {
	var args struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal([]byte(m.ToolArgs), &args)
	targetURL, uerr := t.resolveInternalPlatformURL(args.URL, pickStr(t.platformURL != "", t.snapshotEndpoint(m)))
	if uerr != nil {
		return uerr.Error(), 1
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
		return fmt.Sprintf("download snapshot failed: %v", err), 1
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return `{"restored":false,"file_count":0}`, 0
	}
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Sprintf("download snapshot http %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), 1
	}
	count, err := t.extractWorkspaceTarGz(resp.Body)
	if err != nil {
		return fmt.Sprintf("extract snapshot failed: %v", err), 1
	}
	out, _ := json.Marshal(map[string]any{"restored": true, "file_count": count})
	return string(out), 0
}

func (t *ToolExecutor) execRunStartup(ctx context.Context, m protocol.DownlinkMessage) (string, int) {
	var args struct {
		Script         string `json:"script"`
		Force          bool   `json:"force"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := json.Unmarshal([]byte(m.ToolArgs), &args); err != nil {
		return "invalid startup_script args", 1
	}
	script := strings.TrimSpace(args.Script)
	if script == "" {
		return `{"ran":false}`, 0
	}
	marker := filepath.Join(t.internalDir, "startup.done")
	if !args.Force {
		if _, err := os.Stat(marker); err == nil {
			return `{"ran":false,"cached":true}`, 0
		}
	}
	timeout := min(cmp.Or(max(args.TimeoutSeconds, 0), 60), 180)
	tctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "sh", "-c", script)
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
	defaults := map[string]string{"DEBIAN_FRONTEND": "noninteractive", "CI": "true", "GIT_TERMINAL_PROMPT": "0", "TERM": "dumb"}
	for k, v := range m.SessionEnv {
		defaults[k] = v
	}
	cmd.Env = sanitizeShellEnv(os.Environ(), defaults)
	out, err := cmd.CombinedOutput()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err != nil && errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		err = nil
	}
	text := runtime.TruncateToolText(string(out), 8*1024)
	if err != nil {
		return fmt.Sprintf("startup_script failed: %v\n%s", err, text), 1
	}
	_ = os.WriteFile(marker, []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
	res, _ := json.Marshal(map[string]any{"ran": true, "output": text})
	return string(res), 0
}

func pickStr(cond bool, s string) string {
	if cond {
		return s
	}
	return ""
}

// Keep bufio import available for streaming helpers in adjacent files if needed.
var _ = bufio.ErrBufferFull
