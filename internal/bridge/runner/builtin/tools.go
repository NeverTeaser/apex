package builtin

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

var (
	readBrPool   = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 16*1024) }}
	grepBufPool  = sync.Pool{New: func() any { b := make([]byte, 64*1024); return &b }}
	skipWalkDirs = map[string]bool{".git": true, "node_modules": true, ".ax": true, "shell_out": true, "shell_jobs": true, "vendor": true, "__pycache__": true, ".venv": true}
)

func isBadPath(base, target, sep string) bool {
	rel := strings.TrimPrefix(target, base+sep)
	return target != base && (!strings.HasPrefix(target, base+sep) || rel == ".ax" || strings.HasPrefix(rel, ".ax"+sep))
}
func (t *ToolExecutor) resolvePath(p string) (string, error) {
	p, base, sep := strings.TrimSpace(p), filepath.Clean(t.workspaceDir), string(os.PathSeparator)
	workDir := runtime.EffectiveWorkDir(base)
	if p == "" || p == "." {
		return workDir, nil
	}
	relRoot := workDir
	if p == "outputs" || strings.HasPrefix(p, "outputs/") || p == "inputs" || strings.HasPrefix(p, "inputs/") {
		relRoot = base
	}
	clean := filepath.Clean(runtime.If(filepath.IsAbs(p), p, filepath.Join(relRoot, p)))
	if isBadPath(base, clean, sep) {
		return "", fmt.Errorf("path %q escapes workspace or targets restricted .ax", p)
	}
	if fi, err := os.Lstat(clean); filepath.Dir(clean) == base && err == nil && fi.Mode()&os.ModeSymlink == 0 {
		return clean, nil
	}
	rb := cmp.Or(t.resolvedWorkspaceDir, base)
	for cur, tail := clean, ""; ; {
		if _, err := os.Lstat(cur); err == nil {
			if res, err := filepath.EvalSymlinks(cur); err != nil || isBadPath(rb, filepath.Clean(filepath.Join(res, tail)), sep) {
				return "", fmt.Errorf("path %q escapes workspace or targets .ax via symlink (%w)", p, err)
			}
			return clean, nil
		}
		if parent := filepath.Dir(cur); parent == cur {
			return clean, nil
		} else {
			tail, cur = filepath.Join(filepath.Base(cur), tail), parent
		}
	}
}
func (t *ToolExecutor) executeTool(ctx context.Context, sessionEnv map[string]string, reqID, name, rawArgs string) (string, int) {
	out, code, _ := t.executeToolStream(ctx, sessionEnv, reqID, "", "", "", name, rawArgs, nil)
	return out, code
}

func (t *ToolExecutor) executeToolStream(ctx context.Context, sessionEnv map[string]string, reqID, execID, logicalTask, sid, name, rawArgs string, emit runtime.EmitFunc) (string, int, *protocol.ArtifactInfo) {
	var a struct {
		Path, Content, Pattern, Include, Command, Name, Action string
		Workdir                                                string `json:"workdir"`
		JobID                                                  string `json:"job_id"`
		OldText                                                string `json:"old_text"`
		NewText                                                string `json:"new_text"`
		ReplaceAll                                             bool   `json:"replace_all"`
		Background                                             bool   `json:"background"`
		StartLine                                              int    `json:"start_line"`
		EndLine                                                int    `json:"end_line"`
		CaseInsensitive                                        bool   `json:"case_insensitive"`
		MaxResults                                             int    `json:"max_results"`
		TimeoutSeconds                                         int    `json:"timeout_seconds"`
		WaitSeconds                                            int    `json:"wait_seconds"`
		TailLines                                              int    `json:"tail_lines"`
	}
	if strings.TrimSpace(rawArgs) != "" && json.Unmarshal([]byte(rawArgs), &a) != nil {
		return "invalid arguments for " + name, 1, nil
	}
	switch name {
	case "run_shell":
		if strings.TrimSpace(a.Command) == "" {
			return "invalid arguments for run_shell: " + rawArgs, 1, nil
		}
		if a.Background {
			if t.jobs == nil {
				t.jobs = newShellJobManager(t.workspaceDir)
			}
			out, code := t.jobs.Start(t, sessionEnv, a.Command, a.Workdir, a.TimeoutSeconds)
			return out, code, nil
		}
		out, code := t.execRunShellStream(ctx, sessionEnv, reqID, execID, sid, a.Command, a.Workdir, a.TimeoutSeconds, emit)
		return out, code, nil
	case "shell_job":
		if t.jobs == nil {
			t.jobs = newShellJobManager(t.workspaceDir)
		}
		out, code := t.jobs.HandleAction(ctx, a.Action, a.JobID, a.WaitSeconds, a.TailLines)
		return out, code, nil
	case "read_file":
		out, code := t.execReadFile(a.Path, a.StartLine, a.EndLine)
		return out, code, nil
	case "write_file":
		if target, err := t.resolvePath(a.Path); err != nil {
			return err.Error(), 1, nil
		} else if os.MkdirAll(filepath.Dir(target), 0o750) != nil || os.WriteFile(target, []byte(a.Content), 0o600) != nil {
			return "write_file failed for " + a.Path, 1, nil
		} else {
			return fmt.Sprintf("wrote %d bytes (%d lines) to %s", len(a.Content), runtime.If(a.Content != "", strings.Count(a.Content, "\n")+1, 0), target), 0, nil
		}
	case "edit_file":
		out, code := t.execEditFile(a.Path, a.OldText, a.NewText, a.ReplaceAll)
		return out, code, nil
	case "find_files":
		out, code := t.execFindFiles(a.Path, a.Pattern, a.MaxResults)
		return out, code, nil
	case "grep_search":
		out, code := t.execGrepSearch(a.Pattern, a.Path, a.Include, a.CaseInsensitive, a.MaxResults)
		return out, code, nil
	case "publish_artifact":
		if t.publisher == nil {
			return "artifact publisher is not configured", 1, nil
		}
		if art, err := t.publisher.PublishFileForTask(ctx, reqID, logicalTask, a.Path, a.Name); err != nil {
			return "publish_artifact failed: " + err.Error(), 1, nil
		} else {
			return fmt.Sprintf("published artifact to MinIO: key=%s size=%d download=%s", art.Key, art.Size, art.DownloadPath), 0, art
		}
	}
	return "unknown tool: " + name, 1, nil
}
func (t *ToolExecutor) execReadFile(path string, startLine, endLine int) (string, int) {
	target, err := t.resolvePath(path)
	if err != nil {
		return err.Error(), 1
	}
	f, err := os.Open(target)
	if err != nil {
		return err.Error(), 1
	}
	defer f.Close()
	info, err := f.Stat()
	s := max(startLine, 1)
	if err != nil || info.IsDir() || info.Size() > 8<<20 {
		return fmt.Sprintf("cannot read %q (is a directory=%v): %v", path, err == nil && info.IsDir(), err), 1
	} else if info.Size() == 0 {
		return "(empty file)", 0
	} else if endLine > 0 && endLine < s {
		return fmt.Sprintf("end_line %d is less than start_line %d", endLine, s), 1
	}
	e, br := runtime.If(endLine > 0 && endLine < s+399, endLine, s+399), readBrPool.Get().(*bufio.Reader)
	br.Reset(f)
	defer func() { br.Reset(nil); readBrPool.Put(br) }()
	if head, _ := br.Peek(min(int(info.Size()), 8192)); isBinaryData(head) {
		return fmt.Sprintf("file %q appears to be binary (%d bytes)", path, info.Size()), 1
	}
	var sb strings.Builder
	var lineBuf []byte
	var tmp [24]byte
	sb.Grow(4096)
	lineNum, lastWritten, more := 0, s-1, false
	for {
		part, rerr := br.ReadSlice('\n')
		part = bytes.TrimSuffix(part, []byte{'\n'})
		if errors.Is(rerr, bufio.ErrBufferFull) {
			lineBuf = append(lineBuf, part...)
			continue
		}
		if len(lineBuf) > 0 {
			part, lineBuf = append(lineBuf, part...), lineBuf[:0]
		}
		if len(part) > 0 || rerr == nil {
			if lineNum++; lineNum >= s {
				pfx := strconv.AppendInt(tmp[:0], int64(lineNum), 10)
				if sb.Len()+len(pfx)+len(part)+3 > 24*1024 && sb.Len() > 0 {
					more = true
					break
				}
				sb.Write(pfx)
				sb.WriteString(": ")
				sb.Write(part)
				sb.WriteByte('\n')
				if lastWritten = lineNum; lineNum == e {
					_, pe := br.Peek(1)
					more = pe == nil
					break
				}
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				return rerr.Error(), 1
			}
			break
		}
	}
	if lastWritten < s {
		return fmt.Sprintf("start_line %d exceeds total lines (%d)", s, lineNum), 1
	}
	if more && info.Size() <= 128*1024 {
		tail, _ := io.ReadAll(br)
		fmt.Fprintf(&sb, "... [showing lines %d-%d of %d total; use start_line/end_line to read more]", s, lastWritten, lineNum+bytes.Count(tail, []byte{'\n'})+runtime.If(len(tail) > 0 && tail[len(tail)-1] != '\n', 1, 0))
	} else if more {
		fmt.Fprintf(&sb, "... [showing lines %d-%d; more lines follow; use start_line/end_line to read more]", s, lastWritten)
	}
	return strings.TrimRight(sb.String(), "\n"), 0
}
func (t *ToolExecutor) execEditFile(path, oldText, newText string, replaceAll bool) (string, int) {
	if oldText == "" {
		return "edit_file requires non-empty old_text", 1
	}
	target, err := t.resolvePath(path)
	if err != nil {
		return err.Error(), 1
	}
	b, err := os.ReadFile(target)
	if err != nil || isBinaryData(b) {
		return fmt.Sprintf("cannot edit binary/unreadable file %q: %v", path, err), 1
	}
	content, count := string(b), strings.Count(string(b), oldText)
	if count == 0 || (count > 1 && !replaceAll) {
		return fmt.Sprintf("old_text not found or ambiguous (%d matches) in %s", count, path), 1
	}
	updated := strings.Replace(content, oldText, newText, runtime.If(replaceAll, -1, 1))
	if err := os.WriteFile(target, []byte(updated), 0o600); err != nil { //nolint:gosec // target validated against workspace root via r.resolvePath above
		return err.Error(), 1
	}
	return fmt.Sprintf("edited %s (%d replacement(s), %d -> %d bytes)", path, runtime.If(replaceAll, count, 1), len(content), len(updated)), 0
}
func (t *ToolExecutor) execFindFiles(subPath, pattern string, maxResults int) (string, int) {
	root, err := t.resolvePath(subPath)
	if err != nil {
		return err.Error(), 1
	}
	maxResults, pattern = min(cmp.Or(max(maxResults, 0), 100), 200), strings.TrimSpace(pattern)
	if info, err := os.Stat(root); err != nil {
		return err.Error(), 1
	} else if !info.IsDir() {
		rel, _ := filepath.Rel(t.workspaceDir, root)
		return filepath.ToSlash(rel), 0
	}
	var matches []string
	trunc := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil || p == root {
			return nil //nolint:nilerr // skip unreadable entries during workspace walk
		}
		if d.IsDir() && skipWalkDirs[d.Name()] {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(t.workspaceDir, p)
		rel = filepath.ToSlash(cmp.Or(rel, p))
		if pattern != "" && (d.IsDir() || !matchGlob(pattern, rel, d.Name())) {
			return nil
		}
		if matches = append(matches, rel+runtime.If(pattern == "" && d.IsDir(), "/", "")); len(matches) >= maxResults {
			trunc = true
			return fs.SkipAll
		}
		return nil
	})
	if slices.Sort(matches); len(matches) == 0 {
		return "(no matching files found)", 0
	}
	return strings.Join(matches, "\n") + runtime.If(trunc, fmt.Sprintf("\n... [capped at %d results]", maxResults), ""), 0
}
func matchGlob(pattern, relPath, baseName string) bool {
	p := filepath.ToSlash(strings.TrimSpace(pattern))
	t := strings.TrimPrefix(p, "**/")
	ok1, _ := filepath.Match(t, baseName)
	ok2, _ := filepath.Match(t, relPath)
	if p == "" || ok1 || ok2 {
		return true
	}
	before, after, ok := strings.Cut(p, "/**/")
	m, _ := filepath.Match(after, baseName)
	return ok && strings.HasPrefix(relPath, strings.TrimSuffix(before, "/")+"/") && m
}
func (t *ToolExecutor) execGrepSearch(pattern, subPath, include string, caseInsensitive bool, maxResults int) (string, int) {
	re, err := regexp.Compile(runtime.If(caseInsensitive, "(?i)", "") + strings.TrimSpace(pattern))
	if strings.TrimSpace(pattern) == "" || err != nil {
		return fmt.Sprintf("invalid regex pattern: %v", err), 1
	}
	root, err := t.resolvePath(subPath)
	if err != nil {
		return err.Error(), 1
	}
	info, err := os.Stat(root)
	if err != nil {
		return err.Error(), 1
	}
	maxResults, include, wsPrefix := min(cmp.Or(max(maxResults, 0), 100), 200), strings.TrimSpace(include), filepath.Clean(t.workspaceDir)+string(os.PathSeparator)
	litPrefix, _ := re.LiteralPrefix()
	litBytes := []byte(litPrefix)
	type hit struct {
		rel, text string
		line      int
	}
	var mu sync.Mutex
	var hits []hit
	var hitCnt atomic.Int32
	scanFile := func(full string, buf []byte) {
		if int(hitCnt.Load()) >= maxResults {
			return
		}
		f, e := os.Open(full)
		if e != nil {
			return
		}
		defer f.Close()
		n, rerr := io.ReadFull(f, buf)
		data := buf[:n]
		if rerr == nil {
			rest, _ := io.ReadAll(io.LimitReader(f, (2<<20)-int64(n)+1))
			if n+len(rest) > 2<<20 {
				return
			}
			merged := make([]byte, n+len(rest))
			copy(merged, buf[:n])
			copy(merged[n:], rest)
			data = merged
		} else if rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
			return
		}
		if len(data) == 0 || (len(litBytes) > 0 && !bytes.Contains(data, litBytes)) || isBinaryData(data) {
			return
		}
		rel := filepath.ToSlash(strings.TrimPrefix(full, wsPrefix))
		var local []hit
		for off, ln := 0, 1; off < len(data); ln++ {
			nl := bytes.IndexByte(data[off:], '\n')
			end := len(data)
			if nl >= 0 {
				end = off + nl
			}
			line := bytes.TrimRight(data[off:end], "\r")
			off = end + 1
			if (len(litBytes) > 0 && !bytes.Contains(line, litBytes)) || !re.Match(line) {
				continue
			}
			s := string(line)
			if len(s) > 400 {
				s = s[:400] + "..."
			}
			if local = append(local, hit{rel, s, ln}); int(hitCnt.Add(1)) >= maxResults {
				break
			}
		}
		if len(local) > 0 {
			mu.Lock()
			hits = append(hits, local...)
			mu.Unlock()
		}
	}
	var walk func(dir string, buf []byte, top bool)
	walk = func(dir string, buf []byte, top bool) {
		entries, _ := os.ReadDir(dir)
		var dirs []string
		for _, d := range entries {
			if int(hitCnt.Load()) >= maxResults {
				break
			}
			name, full := d.Name(), filepath.Join(dir, d.Name())
			if d.IsDir() {
				if !skipWalkDirs[name] && top {
					dirs = append(dirs, full)
				} else if !skipWalkDirs[name] {
					walk(full, buf, false)
				}
			} else if (d.Type()&os.ModeSymlink == 0 || func() bool { _, e := t.resolvePath(full); return e == nil }()) && (include == "" || matchGlob(include, filepath.ToSlash(strings.TrimPrefix(full, wsPrefix)), name)) {
				scanFile(full, buf)
			}
		}
		var next atomic.Int32
		var wg sync.WaitGroup
		for w := 0; w < min(len(dirs), min(goruntime.GOMAXPROCS(0), 16)); w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				wb := grepBufPool.Get().(*[]byte)
				for i := int(next.Add(1)) - 1; i < len(dirs) && int(hitCnt.Load()) < maxResults; i = int(next.Add(1)) - 1 {
					walk(dirs[i], *wb, false)
				}
				grepBufPool.Put(wb)
			}()
		}
		wg.Wait()
	}
	bp := grepBufPool.Get().(*[]byte)
	if info.IsDir() {
		walk(root, *bp, true)
	} else {
		scanFile(root, *bp)
	}
	grepBufPool.Put(bp)
	if len(hits) == 0 {
		return "(no matches found)", 0
	}
	slices.SortFunc(hits, func(a, b hit) int { return cmp.Or(cmp.Compare(a.rel, b.rel), cmp.Compare(a.line, b.line)) })
	var sb strings.Builder
	for i, h := range hits[:min(len(hits), maxResults)] {
		fmt.Fprintf(&sb, "%s%s:%d: %s", runtime.If(i > 0, "\n", ""), h.rel, h.line, h.text)
	}
	return sb.String() + runtime.If(len(hits) >= maxResults, fmt.Sprintf("\n... [capped at %d matches]", maxResults), ""), 0
}
func isBinaryData(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8192)], 0) >= 0 }
