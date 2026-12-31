package artifact

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const maxArtifactBytes = 32 << 20

var extCT = map[string]string{".md": "text/markdown; charset=utf-8", ".json": "application/json; charset=utf-8", ".yaml": "text/yaml; charset=utf-8", ".yml": "text/yaml; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".html": "text/html; charset=utf-8", ".txt": "text/plain; charset=utf-8", ".log": "text/plain; charset=utf-8", ".go": "text/plain; charset=utf-8", ".py": "text/plain; charset=utf-8", ".ts": "text/plain; charset=utf-8", ".js": "text/plain; charset=utf-8", ".sh": "text/plain; charset=utf-8"}

type (
	statRec struct {
		sz, mt int64
		h      string
	}
	Publisher struct {
		mu                                                                                              sync.Mutex
		platformURL, bridgeToken, atespace, taskName, workspaceDir, resolvedBase, outputsDir, stateFile string
		uploadedHash                                                                                    map[string]string
		syncedStat                                                                                      map[string]statRec
		inFlight                                                                                        map[string]chan struct{}
		httpClient                                                                                      *http.Client
	}
)

func NewPublisher(platformURL, bridgeToken, atespace, taskName, workspaceDir string) *Publisher {
	base := filepath.Clean(cmp.Or(workspaceDir, "/workspace"))
	outDir, axDir := filepath.Join(base, "outputs"), filepath.Join(base, ".ax")
	_ = os.MkdirAll(outDir, 0o750)
	_ = os.MkdirAll(axDir, 0o750)
	rb, _ := filepath.EvalSymlinks(base)
	p := &Publisher{
		platformURL: strings.TrimRight(platformURL, "/"), bridgeToken: bridgeToken, atespace: atespace, taskName: taskName,
		workspaceDir: base, resolvedBase: cmp.Or(rb, base), outputsDir: outDir, stateFile: filepath.Join(axDir, "artifacts-state.json"),
		uploadedHash: map[string]string{}, syncedStat: map[string]statRec{}, inFlight: map[string]chan struct{}{},
		httpClient: &http.Client{Timeout: 60 * time.Second, Transport: runtime.NewBridgeHTTPTransport()},
	}
	if b, err := os.ReadFile(p.stateFile); err == nil {
		_ = json.Unmarshal(b, &p.uploadedHash)
	}
	return p
}
func (p *Publisher) saveStateLocked() {
	if b, err := json.Marshal(p.uploadedHash); err == nil && os.WriteFile(p.stateFile+".tmp", b, 0o600) == nil {
		_ = os.Rename(p.stateFile+".tmp", p.stateFile)
	}
}
func (p *Publisher) resolvePath(fp string) (string, error) {
	clean, sep := filepath.Clean(runtime.If(filepath.IsAbs(fp), fp, filepath.Join(p.workspaceDir, fp))), string(os.PathSeparator)
	res, err := filepath.EvalSymlinks(clean)
	if err != nil || (clean != p.workspaceDir && !strings.HasPrefix(clean, p.workspaceDir+sep)) || (res != p.resolvedBase && !strings.HasPrefix(res, p.resolvedBase+sep)) {
		return "", fmt.Errorf("artifact path %q escapes workspace or symlink invalid (%w)", fp, err)
	}
	relClean := strings.TrimPrefix(clean, p.workspaceDir+sep)
	relRes := strings.TrimPrefix(res, p.resolvedBase+sep)
	if relClean == ".ax" || strings.HasPrefix(relClean, ".ax"+sep) || relRes == ".ax" || strings.HasPrefix(relRes, ".ax"+sep) {
		return "", fmt.Errorf("artifact path %q targets restricted internal directory", fp)
	}
	return clean, nil
}
func (p *Publisher) PublishFile(ctx context.Context, reqID, filePath, customName string) (*protocol.ArtifactInfo, error) {
	return p.publishFileInternal(ctx, reqID, "", filePath, customName, "", "", true)
}
func (p *Publisher) PublishFileForTask(ctx context.Context, reqID, overrideTask, filePath, customName string) (*protocol.ArtifactInfo, error) {
	return p.publishFileInternal(ctx, reqID, overrideTask, filePath, customName, "", "", false)
}
func (p *Publisher) PublishFileForTaskSigned(ctx context.Context, reqID, overrideTask, filePath, customName, exp, sig string) (*protocol.ArtifactInfo, error) {
	return p.publishFileInternal(ctx, reqID, overrideTask, filePath, customName, exp, sig, false)
}
func (p *Publisher) readRegularWorkspaceFile(clean string) ([]byte, os.FileInfo, error) {
	rel, err := filepath.Rel(p.workspaceDir, clean)
	if err != nil {
		return nil, nil, err
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == "." || strings.HasPrefix(relSlash, "../") {
		return nil, nil, fmt.Errorf("artifact path %q escapes workspace", clean)
	}
	root, err := os.OpenRoot(p.workspaceDir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	info, err := root.Stat(relSlash)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid artifact %q: %w", clean, err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("artifact %q is not a regular file", clean)
	}
	if info.Size() > maxArtifactBytes {
		return nil, nil, fmt.Errorf("artifact %q exceeds %d bytes", clean, maxArtifactBytes)
	}
	f, err := root.Open(relSlash)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxArtifactBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxArtifactBytes {
		return nil, nil, fmt.Errorf("artifact %q exceeds %d bytes", clean, maxArtifactBytes)
	}
	return data, info, nil
}
func (p *Publisher) publishFileInternal(ctx context.Context, reqID, overrideTask, filePath, customName, exp, sig string, emitEvent bool) (*protocol.ArtifactInfo, error) {
	clean, err := p.resolvePath(filePath)
	if err != nil {
		return nil, err
	}
	data, info, err := p.readRegularWorkspaceFile(clean)
	if err != nil {
		return nil, err
	}
	return p.publishBytes(ctx, reqID, overrideTask, clean, customName, data, fmt.Sprintf("%x", sha256.Sum256(data)), info, exp, sig, true, emitEvent)
}
func (p *Publisher) publishBytes(ctx context.Context, reqID, overrideTask, clean, customName string, data []byte, hashHex string, info os.FileInfo, exp, sig string, saveNow, emitEvent bool) (*protocol.ArtifactInfo, error) {
	rel, rerr := filepath.Rel(p.outputsDir, clean)
	fn := strings.TrimLeft(filepath.ToSlash(filepath.Clean("/"+cmp.Or(strings.TrimSpace(customName), runtime.If(rerr == nil && !strings.HasPrefix(rel, ".."), rel, filepath.Base(clean))))), "/")
	q := url.Values{"atespace": {p.atespace}, "task": {cmp.Or(strings.TrimSpace(overrideTask), p.taskName)}, "req_id": {reqID}, "filename": {fn}, "sha256": {hashHex}}
	if !emitEvent {
		q.Set("emit", "0")
	}
	if strings.TrimSpace(exp) != "" && strings.TrimSpace(sig) != "" {
		q.Set("exp", strings.TrimSpace(exp))
		q.Set("sig", strings.TrimSpace(sig))
	}
	hdr := map[string]string{"Content-Type": cmp.Or(extCT[strings.ToLower(filepath.Ext(fn))], http.DetectContentType(data)), "X-Bridge-Token": p.bridgeToken}
	resp, err := runtime.PostWithRetry(ctx, p.httpClient, p.platformURL+"/internal/bridge/artifacts?"+q.Encode(), hdr, data, 8, 0, 500*time.Millisecond, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("upload artifact: %w", err)
	}
	defer resp.Body.Close()
	var art protocol.ArtifactInfo
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("upload artifact HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if err := json.NewDecoder(resp.Body).Decode(&art); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.uploadedHash[clean], p.syncedStat[clean] = hashHex, statRec{info.Size(), info.ModTime().UnixNano(), hashHex}
	if saveNow {
		p.saveStateLocked()
	}
	p.mu.Unlock()
	return &art, nil
}
func shouldSkipOutputDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "__pycache__" || name == "node_modules"
}

func shouldSkipOutputFile(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || strings.EqualFold(name, "Thumbs.db") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pyc", ".pyo", ".pyd", ".swp", ".swo":
		return true
	}
	return false
}

func (p *Publisher) SyncOutputs(ctx context.Context, reqID string) {
	_ = p.syncOutputsInternal(ctx, reqID, "", true)
}

func (p *Publisher) SyncOutputsForTask(ctx context.Context, reqID, overrideTask string) (uploaded []protocol.ArtifactInfo) {
	return p.syncOutputsInternal(ctx, reqID, overrideTask, false)
}

func (p *Publisher) syncOutputsInternal(ctx context.Context, reqID, overrideTask string, emitEvent bool) (uploaded []protocol.ArtifactInfo) {
	dirty := false
	_ = filepath.WalkDir(p.outputsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != p.outputsDir && shouldSkipOutputDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if shouldSkipOutputFile(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if d.Type()&os.ModeSymlink != 0 {
			if _, err = p.resolvePath(path); err == nil {
				info, err = os.Stat(path)
			}
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxArtifactBytes {
			return nil
		}
		mtime := info.ModTime().UnixNano()
		var doneCh chan struct{}
		for {
			p.mu.Lock()
			if waitCh, busy := p.inFlight[path]; busy {
				p.mu.Unlock()
				select {
				case <-waitCh:
					continue
				case <-ctx.Done():
					return nil
				}
			}
			st, ok := p.syncedStat[path]
			if ok && st.sz == info.Size() && st.mt == mtime && p.uploadedHash[path] == st.h {
				p.mu.Unlock()
				return nil
			}
			doneCh = make(chan struct{})
			p.inFlight[path] = doneCh
			p.mu.Unlock()
			break
		}
		defer func() {
			p.mu.Lock()
			delete(p.inFlight, path)
			p.mu.Unlock()
			close(doneCh)
		}()
		if data, _, rerr := p.readRegularWorkspaceFile(path); rerr == nil {
			h := fmt.Sprintf("%x", sha256.Sum256(data))
			p.mu.Lock()
			same := p.uploadedHash[path] == h
			if same && int64(len(data)) == info.Size() {
				p.syncedStat[path] = statRec{info.Size(), mtime, h}
			}
			p.mu.Unlock()
			if !same {
				art, uerr := p.publishBytes(ctx, reqID, overrideTask, path, "", data, h, info, "", "", false, emitEvent)
				if uerr == nil && art != nil {
					dirty = true
					uploaded = append(uploaded, *art)
				}
			}
		}
		return nil
	})
	if dirty {
		p.mu.Lock()
		p.saveStateLocked()
		p.mu.Unlock()
	}
	return uploaded
}
func (p *Publisher) DownloadInputs(ctx context.Context, keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	inDir, usedDst, res, sem := filepath.Join(p.workspaceDir, "inputs"), map[string]bool{}, make([]string, len(keys)), make(chan struct{}, 8)
	_ = os.MkdirAll(inDir, 0o750)
	var wg sync.WaitGroup
	for i, raw := range keys {
		key, base := strings.TrimSpace(raw), filepath.Base(strings.TrimSpace(raw))
		if key == "" || base == "" || base == "." || base == "/" {
			continue
		}
		ext := filepath.Ext(base)
		stem, cand := strings.TrimSuffix(base, ext), base
		for n := 2; usedDst[cand]; n++ {
			cand = fmt.Sprintf("%s_%d%s", stem, n, ext)
		}
		usedDst[cand] = true
		dst := filepath.Join(inDir, cand)
		wg.Add(1)
		go func() {
			sem <- struct{}{}
			defer func() { <-sem; wg.Done() }()
			if data, code, err := runtime.ReadHTTP(ctx, p.httpClient, http.MethodGet, p.platformURL+"/internal/bridge/artifact?key="+url.QueryEscape(key), map[string]string{"X-Bridge-Token": p.bridgeToken}, nil, maxArtifactBytes); err == nil && code == http.StatusOK && os.WriteFile(dst, data, 0o600) == nil {
				res[i] = dst
			}
		}()
	}
	wg.Wait()
	return slices.DeleteFunc(res, func(s string) bool { return s == "" })
}
