package builtin

import (
	"bytes"
	"cmp"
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
	"path/filepath"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	InternalToolStorageSync   = "__apex_storage_sync"
	InternalToolStorageCommit = "__apex_storage_commit"

	defaultStorageMaxSingleBytes = 100 << 20
	defaultStorageMaxTotalBytes  = 1 << 30
	defaultStorageMaxFiles       = 10000
)

type StorageSyncEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Mode   int    `json:"mode"`
	SHA256 string `json:"sha256"`
}

type StorageSyncArgs struct {
	StorageID   string             `json:"storage_id"`
	Version     int64              `json:"version"`
	BlobBaseURL string             `json:"blob_base_url"`
	Entries     []StorageSyncEntry `json:"entries"`
	MountPaths  []string           `json:"mount_paths,omitempty"`
	CleanExtra  bool               `json:"clean_extra"`
}

type StorageCommitArgs struct {
	StorageID      string            `json:"storage_id"`
	BlobUploadURL  string            `json:"blob_upload_url"`
	Baseline       map[string]string `json:"baseline"`
	MountPaths     []string          `json:"mount_paths,omitempty"`
	MaxSingleBytes int64             `json:"max_single_bytes"`
	MaxTotalBytes  int64             `json:"max_total_bytes"`
	MaxFiles       int               `json:"max_files"`
}

type StorageCommitResult struct {
	Changed       bool               `json:"changed"`
	UploadedBlobs int                `json:"uploaded_blobs"`
	TotalBytes    int64              `json:"total_bytes"`
	FileCount     int                `json:"file_count"`
	Entries       []StorageSyncEntry `json:"entries"`
}

type localStorageState struct {
	StorageID string            `json:"storage_id"`
	Version   int64             `json:"version"`
	Files     map[string]string `json:"files"`
}

func pathMatchesMountScope(rel string, mountPaths []string) bool {
	if len(mountPaths) == 0 {
		return true
	}
	for _, raw := range mountPaths {
		p := strings.TrimSuffix(strings.TrimLeft(strings.TrimSpace(raw), "/"), "/")
		if p == "" || p == "." || rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}

func hashRootFileSHA256(wsRoot *os.Root, rel string) (string, int64, error) {
	f, err := wsRoot.Open(rel)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (t *ToolExecutor) loadLocalStorageState() localStorageState {
	var st localStorageState
	if raw, err := os.ReadFile(filepath.Join(t.internalDir, "storage_state.json")); err == nil {
		_ = json.Unmarshal(raw, &st)
	}
	if st.Files == nil {
		st.Files = map[string]string{}
	}
	return st
}

func (t *ToolExecutor) saveLocalStorageState(st localStorageState) {
	if b, err := json.Marshal(st); err == nil {
		_ = os.WriteFile(filepath.Join(t.internalDir, "storage_state.json"), b, 0o600)
	}
}

func (t *ToolExecutor) appendBlobSHAQuery(baseURL, sha string) (string, error) {
	target, err := t.resolveInternalPlatformURL(baseURL, "")
	if err != nil {
		return "", err
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	if sha != "" {
		q := u.Query()
		q.Set("sha", sha)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func (t *ToolExecutor) downloadStorageBlob(ctx context.Context, baseURL, wantSHA string) ([]byte, error) {
	u, err := t.appendBlobSHAQuery(baseURL, wantSHA)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if t.bridgeToken != "" {
		req.Header.Set("X-Bridge-Token", t.bridgeToken)
	}
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("download blob http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, defaultStorageMaxSingleBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > defaultStorageMaxSingleBytes {
		return nil, fmt.Errorf("downloaded blob exceeds %d byte limit", defaultStorageMaxSingleBytes)
	}
	if wantSHA != "" {
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, wantSHA) {
			return nil, fmt.Errorf("blob sha256 mismatch: want %s got %s", wantSHA, got)
		}
	}
	return data, nil
}

func (t *ToolExecutor) uploadStorageBlob(ctx context.Context, baseURL, sha string, data []byte) error {
	u, err := t.appendBlobSHAQuery(baseURL, sha)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if t.bridgeToken != "" {
		req.Header.Set("X-Bridge-Token", t.bridgeToken)
	}
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("upload blob http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (t *ToolExecutor) writeSafeWorkspaceFile(rel string, data []byte, mode int) error {
	clean, ok := sanitizeSnapshotEntryPath(rel)
	if !ok || strings.ContainsRune(clean, '\x00') {
		return fmt.Errorf("invalid relative path %q", rel)
	}
	root := filepath.Clean(t.workspaceDir)
	wsRoot, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer wsRoot.Close()

	parts := strings.Split(clean, "/")
	cur := ""
	for i := 0; i < len(parts)-1; i++ {
		cur = cmp.Or(cur, parts[i])
		if i > 0 {
			cur = cur + "/" + parts[i]
		}
		if fi, serr := wsRoot.Lstat(cur); serr == nil {
			if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
				if rerr := wsRoot.Remove(cur); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
					return fmt.Errorf("conflicting path %q: %w", cur, rerr)
				}
				if merr := wsRoot.Mkdir(cur, 0o750); merr != nil && !errors.Is(merr, fs.ErrExist) {
					return merr
				}
			}
		} else if merr := wsRoot.Mkdir(cur, 0o750); merr != nil {
			if !errors.Is(merr, fs.ErrExist) {
				return merr
			}
			if fi2, serr2 := wsRoot.Lstat(cur); serr2 != nil || fi2.Mode()&os.ModeSymlink != 0 || !fi2.IsDir() {
				return merr
			}
		}
	}
	if fi, serr := wsRoot.Lstat(clean); serr == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			_ = wsRoot.Remove(clean)
		} else if fi.IsDir() {
			if rerr := wsRoot.RemoveAll(clean); rerr != nil {
				return rerr
			}
		}
	}
	perm := os.FileMode(mode) & 0o777
	if perm == 0 {
		perm = 0o644
	}
	f, err := wsRoot.OpenFile(clean, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil {
		_ = f.Chmod(perm)
	}
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	if cerr != nil {
		return cerr
	}
	return nil
}

func (t *ToolExecutor) cleanExtraWorkspaceEntries(root string, desired map[string]StorageSyncEntry, mountPaths []string) int {
	wsRoot, err := os.OpenRoot(root)
	if err != nil {
		return 0
	}
	defer wsRoot.Close()

	deleted := 0
	var dirs []string
	queue := []string{"."}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		dirEntries, rerr := fs.ReadDir(wsRoot.FS(), dir)
		if rerr != nil {
			continue
		}
		for _, d := range dirEntries {
			name := d.Name()
			rel := name
			if dir != "." {
				rel = dir + "/" + name
			}
			if d.IsDir() {
				if rel == ".ax" {
					continue
				}
				queue = append(queue, rel)
				if pathMatchesMountScope(rel, mountPaths) {
					dirs = append(dirs, rel)
				}
				continue
			}
			if rel == ".ax" || strings.HasPrefix(rel, ".ax/") || !pathMatchesMountScope(rel, mountPaths) {
				continue
			}
			if _, keep := desired[rel]; !keep && wsRoot.Remove(rel) == nil {
				deleted++
			}
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = wsRoot.Remove(dirs[i])
	}
	return deleted
}

func (t *ToolExecutor) execStorageSync(ctx context.Context, m protocol.DownlinkMessage) (string, int) {
	var args StorageSyncArgs
	if err := json.Unmarshal([]byte(m.ToolArgs), &args); err != nil {
		return "invalid storage sync args: " + err.Error(), 1
	}
	prevState := t.loadLocalStorageState()
	cleanExtra := args.CleanExtra || (prevState.StorageID != "" && prevState.StorageID != args.StorageID)

	root := filepath.Clean(t.workspaceDir)
	desired := make(map[string]StorageSyncEntry, len(args.Entries))
	for _, e := range args.Entries {
		clean, ok := sanitizeSnapshotEntryPath(e.Path)
		if !ok {
			return fmt.Sprintf("invalid sync entry path %q", e.Path), 1
		}
		if !pathMatchesMountScope(clean, args.MountPaths) {
			continue
		}
		e.Path = clean
		desired[clean] = e
	}
	deleted := 0
	if cleanExtra {
		deleted = t.cleanExtraWorkspaceEntries(root, desired, args.MountPaths)
	}

	wsRoot, rerr := os.OpenRoot(root)
	if rerr != nil {
		return "open workspace root failed: " + rerr.Error(), 1
	}
	defer wsRoot.Close()

	var toDownload []StorageSyncEntry
	reused := 0
	for _, e := range desired {
		if fi, err := wsRoot.Lstat(e.Path); err == nil && fi.Mode().IsRegular() && fi.Size() == e.Size {
			if gotSHA, _, herr := hashRootFileSHA256(wsRoot, e.Path); herr == nil && strings.EqualFold(gotSHA, e.SHA256) {
				if e.Mode > 0 && fi.Mode().Perm() != os.FileMode(e.Mode)&0o777 {
					_ = wsRoot.Chmod(e.Path, os.FileMode(e.Mode)&0o777)
				}
				reused++
				continue
			}
		}
		toDownload = append(toDownload, e)
	}

	if len(toDownload) > 0 {
		dlCtx, dlCancel := context.WithCancel(ctx)
		defer dlCancel()
		var (
			wg       sync.WaitGroup
			firstErr error
			errOnce  sync.Once
			sem      = make(chan struct{}, 4)
		)
		for _, entry := range toDownload {
			wg.Add(1)
			go func(e StorageSyncEntry) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-dlCtx.Done():
					return
				}
				defer func() { <-sem }()
				data, derr := t.downloadStorageBlob(dlCtx, args.BlobBaseURL, e.SHA256)
				if derr != nil {
					errOnce.Do(func() { firstErr = derr; dlCancel() })
					return
				}
				if werr := t.writeSafeWorkspaceFile(e.Path, data, e.Mode); werr != nil {
					errOnce.Do(func() { firstErr = werr; dlCancel() })
				}
			}(entry)
		}
		wg.Wait()
		if firstErr != nil {
			return fmt.Sprintf("storage sync failed: %v", firstErr), 1
		}
	}

	filesMap := make(map[string]string, len(desired))
	for p, e := range desired {
		filesMap[p] = e.SHA256
	}
	t.saveLocalStorageState(localStorageState{StorageID: args.StorageID, Version: args.Version, Files: filesMap})
	out, _ := json.Marshal(map[string]any{"synced": true, "downloaded": len(toDownload), "reused": reused, "deleted": deleted})
	return string(out), 0
}
