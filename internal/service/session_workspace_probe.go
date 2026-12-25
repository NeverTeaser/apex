package service

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
)

type WorkspaceTreeEntry struct {
	Path      string    `json:"path"`
	Name      string    `json:"name"`
	IsDir     bool      `json:"is_dir"`
	Size      int64     `json:"size,omitempty"`
	ModTime   time.Time `json:"mod_time,omitempty"`
	GitStatus string    `json:"git_status,omitempty"`
}

type SessionWorkspaceTreeResult struct {
	Source    string               `json:"source"` // sandbox | snapshot | none
	Root      string               `json:"root"`
	IsGit     bool                 `json:"is_git"`
	Truncated bool                 `json:"truncated,omitempty"`
	Entries   []WorkspaceTreeEntry `json:"entries"`
}

type SessionWorkspaceFileResult struct {
	Source    string `json:"source"` // sandbox | snapshot
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated,omitempty"`
	Content   string `json:"content"`
}

type WorkspaceDiffFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type SessionWorkspaceDiffResult struct {
	Source    string              `json:"source"` // sandbox | snapshot | none
	IsGit     bool                `json:"is_git"`
	Truncated bool                `json:"truncated,omitempty"`
	Files     []WorkspaceDiffFile `json:"files"`
	Diff      string              `json:"diff"`
	Message   string              `json:"message,omitempty"`
}

// GetSessionWorkspaceTree returns the file tree for a session's workspace.
// When the sandbox is online it probes live; when suspended it inspects the MinIO snapshot with zero pod wake.
func (s *HubService) GetSessionWorkspaceTree(ctx context.Context, atespace, taskName, sessionID, subPath string, maxEntries int) (SessionWorkspaceTreeResult, error) {
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (SessionWorkspaceTreeResult, error) {
		_, mappedSID, err := MapEndUserSessionID(ctx, defaultStr(sessionID, "default"))
		if err != nil {
			return SessionWorkspaceTreeResult{}, err
		}
		limit := min(cmp.Or(max(maxEntries, 0), 500), 1000)
		sbTask, _ := s.resolveActiveSandboxForSession(ctx, ns, taskName, mappedSID)
		if sbTask != "" {
			if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
				args, _ := json.Marshal(map[string]any{"path": strings.TrimSpace(subPath), "max_entries": limit})
				out, code, derr := s.dispatchInternalToolExec(ctx, ns, sbTask, taskName, mappedSID, builtin.InternalToolWSTree, string(args), nil, 15)
				if derr == nil && code == 0 {
					var res SessionWorkspaceTreeResult
					if json.Unmarshal([]byte(out), &res) == nil {
						res.Source = "sandbox"
						res.Entries = nonNil(res.Entries)
						return res, nil
					}
				}
			}
		}
		if raw, _, serr := s.GetSessionSnapshot(ctx, ns, taskName, mappedSID); serr == nil && len(raw) > 0 {
			return readSnapshotTree(raw, subPath, limit)
		}
		return SessionWorkspaceTreeResult{Source: "none", Root: cmp.Or(strings.TrimSpace(subPath), "."), Entries: []WorkspaceTreeEntry{}}, nil
	})
}

// ReadSessionWorkspaceFile reads a single file from an online sandbox or persisted MinIO snapshot (zero pod wake).
func (s *HubService) ReadSessionWorkspaceFile(ctx context.Context, atespace, taskName, sessionID, filePath string, maxBytes int) (SessionWorkspaceFileResult, error) {
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (SessionWorkspaceFileResult, error) {
		cleanRel, ok := cleanProbeRelPath(filePath)
		if !ok {
			return SessionWorkspaceFileResult{}, errInvalid("invalid workspace file path %q", filePath)
		}
		_, mappedSID, err := MapEndUserSessionID(ctx, defaultStr(sessionID, "default"))
		if err != nil {
			return SessionWorkspaceFileResult{}, err
		}
		limit := min(cmp.Or(max(maxBytes, 0), 256*1024), 256*1024)
		sbTask, _ := s.resolveActiveSandboxForSession(ctx, ns, taskName, mappedSID)
		if sbTask != "" {
			if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
				args, _ := json.Marshal(map[string]any{"path": cleanRel, "max_bytes": limit})
				out, code, derr := s.dispatchInternalToolExec(ctx, ns, sbTask, taskName, mappedSID, builtin.InternalToolWSRead, string(args), nil, 15)
				if derr != nil {
					return SessionWorkspaceFileResult{}, errUp(derr)
				}
				if code != 0 {
					return SessionWorkspaceFileResult{}, errNotFound("%s", out)
				}
				var res SessionWorkspaceFileResult
				if err := json.Unmarshal([]byte(out), &res); err != nil {
					return SessionWorkspaceFileResult{}, errUp(err)
				}
				res.Source = "sandbox"
				return res, nil
			}
		}
		raw, _, serr := s.GetSessionSnapshot(ctx, ns, taskName, mappedSID)
		if serr != nil {
			return SessionWorkspaceFileResult{}, errNotFound("沙箱当前离线且无会话快照")
		}
		return readSnapshotFile(raw, cleanRel, limit)
	})
}

// GetSessionWorkspaceDiff returns live git status and unified diff from an online sandbox.
func (s *HubService) GetSessionWorkspaceDiff(ctx context.Context, atespace, taskName, sessionID, subPath string) (SessionWorkspaceDiffResult, error) {
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (SessionWorkspaceDiffResult, error) {
		_, mappedSID, err := MapEndUserSessionID(ctx, defaultStr(sessionID, "default"))
		if err != nil {
			return SessionWorkspaceDiffResult{}, err
		}
		sbTask, _ := s.resolveActiveSandboxForSession(ctx, ns, taskName, mappedSID)
		if sbTask != "" {
			if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
				args, _ := json.Marshal(map[string]any{"path": strings.TrimSpace(subPath)})
				out, code, derr := s.dispatchInternalToolExec(ctx, ns, sbTask, taskName, mappedSID, builtin.InternalToolWSDiff, string(args), nil, 15)
				if derr == nil && code == 0 {
					var res SessionWorkspaceDiffResult
					if json.Unmarshal([]byte(out), &res) == nil {
						res.Source = "sandbox"
						res.Files = nonNil(res.Files)
						return res, nil
					}
				}
			}
		}
		if raw, _, serr := s.GetSessionSnapshot(ctx, ns, taskName, mappedSID); serr == nil && len(raw) > 0 {
			tree, terr := readSnapshotTree(raw, subPath, 200)
			if terr == nil {
				files := make([]WorkspaceDiffFile, 0, len(tree.Entries))
				for _, e := range tree.Entries {
					if !e.IsDir {
						files = append(files, WorkspaceDiffFile{Path: e.Path, Status: "S"})
					}
				}
				return SessionWorkspaceDiffResult{
					Source:  "snapshot",
					IsGit:   false,
					Files:   files,
					Message: "沙箱已休眠，当前展示快照文件清单；发送任务唤醒沙箱后可查看实时 Git Diff",
				}, nil
			}
		}
		return SessionWorkspaceDiffResult{Source: "none", Files: []WorkspaceDiffFile{}, Message: "当前会话尚未启动沙箱"}, nil
	})
}

func cleanProbeRelPath(raw string) (string, bool) {
	p := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	c := path.Clean(p)
	if p == "" || c == "." || c == ".." || strings.HasPrefix(c, "../") || strings.Contains("/"+c+"/", "/../") || c == ".ax" || strings.HasPrefix(c, ".ax/") {
		return "", false
	}
	return c, true
}

func readSnapshotTree(raw []byte, subPath string, limit int) (SessionWorkspaceTreeResult, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return SessionWorkspaceTreeResult{}, errUp(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	prefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(subPath), "\\", "/"), "/")
	if prefix == "." {
		prefix = ""
	}
	dirSeen := map[string]bool{}
	var entries []WorkspaceTreeEntry
	truncated := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return SessionWorkspaceTreeResult{}, errUp(err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		rel, ok := cleanProbeRelPath(hdr.Name)
		if !ok {
			continue
		}
		if prefix != "" && rel != prefix && !strings.HasPrefix(rel, prefix+"/") {
			continue
		}
		// Synthesize parent directories so the frontend tree renders identically to live sandbox.
		parts := strings.Split(rel, "/")
		for i := 1; i < len(parts); i++ {
			dp := strings.Join(parts[:i], "/")
			if prefix != "" && !strings.HasPrefix(dp, prefix) {
				continue
			}
			if !dirSeen[dp] && len(entries) < limit {
				dirSeen[dp] = true
				entries = append(entries, WorkspaceTreeEntry{Path: dp, Name: parts[i-1], IsDir: true})
			}
		}
		if len(entries) >= limit {
			truncated = true
			break
		}
		entries = append(entries, WorkspaceTreeEntry{
			Path:    rel,
			Name:    path.Base(rel),
			IsDir:   false,
			Size:    hdr.Size,
			ModTime: hdr.ModTime.UTC(),
		})
	}
	slices.SortFunc(entries, func(a, b WorkspaceTreeEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return SessionWorkspaceTreeResult{
		Source:    "snapshot",
		Root:      cmp.Or(prefix, "."),
		IsGit:     false,
		Truncated: truncated,
		Entries:   nonNil(entries),
	}, nil
}

func readSnapshotFile(raw []byte, targetRel string, limit int) (SessionWorkspaceFileResult, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return SessionWorkspaceFileResult{}, errUp(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return SessionWorkspaceFileResult{}, errUp(err)
		}
		rel, ok := cleanProbeRelPath(hdr.Name)
		if !ok || rel != targetRel {
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(tr, int64(limit+1)))
		if rerr != nil {
			return SessionWorkspaceFileResult{}, errUp(rerr)
		}
		trunc := len(data) > limit
		if trunc {
			data = data[:limit]
		}
		binary := bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0
		content := ""
		if !binary {
			content = string(data)
		}
		return SessionWorkspaceFileResult{
			Source:    "snapshot",
			Path:      targetRel,
			Size:      hdr.Size,
			Binary:    binary,
			Truncated: trunc,
			Content:   content,
		}, nil
	}
	return SessionWorkspaceFileResult{}, errNotFound("file %q not found in session snapshot", targetRel)
}
