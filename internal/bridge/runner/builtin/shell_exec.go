package builtin

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	maxStreamEmitBytes  = 128 * 1024
	shellDefaultTimeout = 60
	shellMaxTimeout     = 600
	shellInlineMaxBytes = 16 * 1024
	shellHeadKeepBytes  = 4 * 1024
	shellTailKeepBytes  = 12 * 1024
	shellSpillMaxBytes  = 16 << 20
	shellSpillMaxFiles  = 80
)

var (
	shellBinOnce sync.Once
	shellBinPath = "sh"
)

func resolveShellBinary() string {
	shellBinOnce.Do(func() {
		if p, err := exec.LookPath("bash"); err == nil && p != "" {
			shellBinPath = p
		}
	})
	return shellBinPath
}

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

type shellOutputCapture struct {
	spillDir       string
	spillBaseName  string
	spillPath      string
	spillFile      *os.File
	spillRoot      *os.Root
	spillWritten   int64
	spillTruncated bool
	spilled        bool

	inline     []byte
	head       []byte
	tail       []byte
	totalBytes int64
	totalLines int
	lastByte   byte
}

func newShellOutputCapture(workspaceDir, execID string) *shellOutputCapture {
	return newShellOutputCaptureInDir(filepath.Join(filepath.Clean(workspaceDir), ".state", "shell_out"), execID)
}

func newShellOutputCaptureInDir(spillDir, execID string) *shellOutputCapture {
	base := sanitizeShellLogID(execID)
	if base == "" {
		base = fmt.Sprintf("cmd-%d", time.Now().UnixNano())
	}
	return &shellOutputCapture{
		spillDir:      spillDir,
		spillBaseName: base + ".log",
	}
}

func sanitizeShellLogID(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
			if b.Len() >= 64 {
				break
			}
		}
	}
	return b.String()
}

func (c *shellOutputCapture) WriteChunk(p []byte) {
	if len(p) == 0 {
		return
	}
	c.totalBytes += int64(len(p))
	c.lastByte = p[len(p)-1]
	for _, b := range p {
		if b == '\n' {
			c.totalLines++
		}
	}
	if !c.spilled {
		if len(c.inline)+len(p) <= shellInlineMaxBytes {
			c.inline = append(c.inline, p...)
			return
		}
		c.transitionToSpill()
	}
	if rem := shellHeadKeepBytes - len(c.head); rem > 0 {
		c.head = append(c.head, p[:min(len(p), rem)]...)
	}
	c.appendTail(p)
	c.writeSpill(p)
}

func (c *shellOutputCapture) transitionToSpill() {
	c.spilled = true
	if len(c.inline) > 0 {
		headLen := min(len(c.inline), shellHeadKeepBytes)
		c.head = append(c.head, c.inline[:headLen]...)
		c.appendTail(c.inline)
	}
	c.openSpillFile()
	if len(c.inline) > 0 {
		c.writeSpill(c.inline)
	}
	c.inline = nil
}

func (c *shellOutputCapture) openSpillFile() {
	if c.spillDir == "" || c.spillBaseName == "" {
		return
	}
	if err := os.MkdirAll(c.spillDir, 0o750); err != nil {
		return
	}
	pruneShellSpillDir(c.spillDir, shellSpillMaxFiles-1)
	root, err := os.OpenRoot(c.spillDir)
	if err != nil {
		return
	}
	f, err := root.OpenFile(c.spillBaseName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = root.Close()
		return
	}
	c.spillRoot = root
	c.spillFile = f
	c.spillPath = filepath.Join(c.spillDir, c.spillBaseName)
}

func pruneShellSpillDir(dir string, maxKeep int) {
	if maxKeep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxKeep {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	items := make([]item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if info, ierr := e.Info(); ierr == nil {
			items = append(items, item{name: e.Name(), mod: info.ModTime()})
		}
	}
	if len(items) <= maxKeep {
		return
	}
	slices.SortFunc(items, func(a, b item) int { return a.mod.Compare(b.mod) })
	for _, old := range items[:len(items)-maxKeep] {
		_ = os.Remove(filepath.Join(dir, old.name))
	}
}

func (c *shellOutputCapture) appendTail(p []byte) {
	if len(p) >= shellTailKeepBytes {
		c.tail = append(c.tail[:0], p[len(p)-shellTailKeepBytes:]...)
		return
	}
	c.tail = append(c.tail, p...)
	if len(c.tail) > shellTailKeepBytes {
		excess := len(c.tail) - shellTailKeepBytes
		copy(c.tail, c.tail[excess:])
		c.tail = c.tail[:shellTailKeepBytes]
	}
}

func (c *shellOutputCapture) writeSpill(p []byte) {
	if c.spillFile == nil || len(p) == 0 {
		return
	}
	rem := int64(shellSpillMaxBytes) - c.spillWritten
	if rem <= 0 {
		c.spillTruncated = true
		return
	}
	take := p
	if int64(len(take)) > rem {
		take = take[:rem]
		c.spillTruncated = true
	}
	if n, err := c.spillFile.Write(take); err == nil {
		c.spillWritten += int64(n)
	}
}

func (c *shellOutputCapture) Close() {
	if c.spillFile != nil {
		_ = c.spillFile.Close()
		c.spillFile = nil
	}
	if c.spillRoot != nil {
		_ = c.spillRoot.Close()
		c.spillRoot = nil
	}
}

func trimHeadBoundary(b []byte) []byte {
	for dropped := 0; len(b) > 0 && dropped < 3; dropped++ {
		r, sz := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || sz != 1 {
			break
		}
		b = b[:len(b)-1]
	}
	if idx := bytes.LastIndexByte(b, '\n'); idx >= len(b)/2 {
		return b[:idx]
	}
	return b
}

func trimTailBoundary(b []byte) []byte {
	for dropped := 0; len(b) > 0 && dropped < 3 && (b[0]&0xC0) == 0x80; dropped++ {
		b = b[1:]
	}
	if idx := bytes.IndexByte(b, '\n'); idx >= 0 && idx <= len(b)/2 {
		return b[idx+1:]
	}
	return b
}

func (c *shellOutputCapture) Format() string {
	c.Close()
	if !c.spilled {
		return sanitizeShellOutput(string(c.inline))
	}
	head := trimHeadBoundary(c.head)
	tail := trimTailBoundary(c.tail)
	omitted := max(int64(0), c.totalBytes-int64(len(head))-int64(len(tail)))
	lines := c.totalLines
	if c.totalBytes > 0 && c.lastByte != '\n' {
		lines++
	}
	var note strings.Builder
	fmt.Fprintf(&note, "\n\n... [output truncated: %d bytes omitted (%d total bytes, %d lines)", omitted, c.totalBytes, lines)
	if c.spillPath != "" {
		fmt.Fprintf(&note, "; full output saved to %s", filepath.ToSlash(c.spillPath))
		if c.spillTruncated {
			note.WriteString(" (log capped at 16 MiB)")
		}
	}
	note.WriteString("] ...\n\n")
	return sanitizeShellOutput(string(head)) + note.String() + sanitizeShellOutput(string(tail))
}

func (t *ToolExecutor) resolveShellWorkDir(workDir string) (string, error) {
	if strings.TrimSpace(workDir) == "" {
		return runtime.EffectiveWorkDir(t.workspaceDir), nil
	}
	resolved, err := t.resolvePath(workDir)
	if err != nil {
		return "", err
	}
	info, serr := os.Stat(resolved)
	if serr != nil {
		return "", fmt.Errorf("invalid workdir %q: %w", workDir, serr)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("invalid workdir %q: not a directory", workDir)
	}
	return resolved, nil
}

func (t *ToolExecutor) execRunShellStream(ctx context.Context, sessionEnv map[string]string, reqID, execID, sid, command, workDir string, timeoutSec int, emit runtime.EmitFunc) (string, int) {
	if blocked := checkRestrictedShellCommand(command); blocked != "" {
		return blocked, 1
	}
	effectiveDir, err := t.resolveShellWorkDir(workDir)
	if err != nil {
		return err.Error(), 1
	}
	effectiveTimeout := min(cmp.Or(max(timeoutSec, 0), shellDefaultTimeout), shellMaxTimeout)
	tctx, cancel := context.WithTimeout(ctx, time.Duration(effectiveTimeout)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, resolveShellBinary(), "-c", command)
	cmd.Dir = effectiveDir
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

	capture := newShellOutputCapture(t.workspaceDir, execID)
	defer capture.Close()

	var (
		mu          sync.Mutex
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
		capture.WriteChunk(p)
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

	err = cmd.Run()

	mu.Lock()
	flushLocked(true)
	text := capture.Format()
	mu.Unlock()

	if errors.Is(tctx.Err(), context.DeadlineExceeded) && !errors.Is(ctx.Err(), context.Canceled) {
		msg := fmt.Sprintf("[command timed out after %ds]", effectiveTimeout)
		if text != "" {
			return text + "\n" + msg, 124
		}
		return msg, 124
	}
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return cmp.Or(text, "(command succeeded with empty output)"), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return cmp.Or(text, err.Error()), exitCodeOf(err, 1)
	} else if err != nil {
		return cmp.Or(text, err.Error()), 1
	}
	return cmp.Or(text, "(command succeeded with empty output)"), 0
}

func readJobLogTail(logPath string, maxLines, maxBytes int) (string, int64, bool) {
	dir, base := filepath.Dir(logPath), filepath.Base(logPath)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", 0, false
	}
	defer root.Close()
	f, err := root.Open(base)
	if err != nil {
		return "", 0, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return "", 0, false
	}
	total := info.Size()
	readSize := min(total, int64(maxBytes))
	startOff := total - readSize
	if startOff > 0 {
		if _, err := f.Seek(startOff, io.SeekStart); err != nil {
			return "", total, false
		}
	}
	raw := make([]byte, readSize)
	n, _ := io.ReadFull(f, raw)
	raw = raw[:n]
	truncated := startOff > 0
	if truncated {
		raw = trimTailBoundary(raw)
	}
	if maxLines > 0 {
		if idx := tailLineStartIndex(raw, maxLines); idx > 0 {
			raw = raw[idx:]
			truncated = true
		}
	}
	return sanitizeShellOutput(string(raw)), total, truncated
}

func tailLineStartIndex(b []byte, maxLines int) int {
	if len(b) == 0 || maxLines <= 0 {
		return 0
	}
	end := len(b)
	if b[end-1] == '\n' {
		end--
	}
	lines := 0
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			lines++
			if lines >= maxLines {
				return i + 1
			}
		}
	}
	return 0
}
