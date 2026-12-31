package builtin

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const InternalToolExecArgv = "__apex_exec_argv"

type ExecArgvInput struct {
	Path       string `json:"path"`
	URL        string `json:"url,omitempty"`
	ContentB64 string `json:"content_base64,omitempty"`
}

type ExecArgvArgs struct {
	Command        []string        `json:"command"`
	Workdir        string          `json:"workdir,omitempty"`
	TimeoutSeconds int             `json:"timeout_seconds,omitempty"`
	Inputs         []ExecArgvInput `json:"inputs,omitempty"`
	Outputs        []string        `json:"outputs,omitempty"`
	OutputPrefix   string          `json:"output_prefix,omitempty"`
	OutputSigExp   string          `json:"output_sig_exp,omitempty"`
	OutputSig      string          `json:"output_sig,omitempty"`
}

func (t *ToolExecutor) resolveArgvWorkDir(workDir string) (string, error) {
	base := filepath.Clean(t.workspaceDir)
	clean := strings.TrimSpace(workDir)
	if clean == "" || clean == "." {
		return base, nil
	}
	rel, ok := sanitizeSnapshotEntryPath(clean)
	if !ok {
		return "", fmt.Errorf("invalid workdir %q", workDir)
	}
	candidate := filepath.Join(base, filepath.FromSlash(rel))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("workdir %q: %w", workDir, err)
	}
	rb := cmp.Or(t.resolvedWorkspaceDir, base)
	if isBadPath(rb, filepath.Clean(resolved), string(os.PathSeparator)) {
		return "", fmt.Errorf("workdir %q escapes workspace", workDir)
	}
	fi, serr := os.Stat(resolved)
	if serr != nil || !fi.IsDir() {
		return "", fmt.Errorf("workdir %q is not a directory", workDir)
	}
	return resolved, nil
}

func (t *ToolExecutor) execArgvStream(ctx context.Context, m protocol.DownlinkMessage, emit runtime.EmitFunc) (string, int, []protocol.ArtifactInfo) {
	var args ExecArgvArgs
	if err := json.Unmarshal([]byte(m.ToolArgs), &args); err != nil {
		return "invalid exec args: " + err.Error(), 1, nil
	}
	if len(args.Command) == 0 || strings.TrimSpace(args.Command[0]) == "" {
		return "command must be a non-empty argv array", 1, nil
	}
	for _, inp := range args.Inputs {
		var data []byte
		var err error
		if inp.ContentB64 != "" {
			data, err = base64.StdEncoding.DecodeString(inp.ContentB64)
		} else if inp.URL != "" {
			data, err = t.downloadStorageBlob(ctx, inp.URL, "")
		}
		if err != nil {
			return fmt.Sprintf("prepare input %q failed: %v", inp.Path, err), 1, nil
		}
		if werr := t.writeSafeWorkspaceFile(inp.Path, data, 0o644); werr != nil {
			return fmt.Sprintf("write input %q failed: %v", inp.Path, werr), 1, nil
		}
	}
	effectiveDir, err := t.resolveArgvWorkDir(args.Workdir)
	if err != nil {
		return err.Error(), 1, nil
	}
	effectiveTimeout := min(cmp.Or(max(args.TimeoutSeconds, 0), shellDefaultTimeout), shellMaxTimeout)
	tctx, cancel := context.WithTimeout(ctx, time.Duration(effectiveTimeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(tctx, args.Command[0], args.Command[1:]...) //nolint:gosec // sandboxed user argv execution inside isolated container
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
	cmd.Env = sanitizeShellEnv(os.Environ(), m.SessionEnv)

	capture := newShellOutputCaptureInDir(filepath.Join(t.internalDir, "shell_out"), m.ExecID)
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
			ReqID:     m.ReqID,
			ExecID:    m.ExecID,
			SessionID: m.SessionID,
			Type:      protocol.EventToolOutput,
			Tool:      InternalToolExecArgv,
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

	runErr := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	mu.Lock()
	flushLocked(true)
	text := capture.Format()
	mu.Unlock()

	code := 0
	if errors.Is(tctx.Err(), context.DeadlineExceeded) && !errors.Is(ctx.Err(), context.Canceled) {
		code = 124
		msg := fmt.Sprintf("[command timed out after %ds]", effectiveTimeout)
		text = cmp.Or(text, msg)
		if text != msg {
			text += "\n" + msg
		}
	} else if errors.Is(runErr, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		code = 0
	} else if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = 1
			if text == "" {
				text = runErr.Error()
			}
		}
	}

	var arts []protocol.ArtifactInfo
	if t.publisher != nil && len(args.Outputs) > 0 {
		for _, outPath := range args.Outputs {
			clean, ok := sanitizeSnapshotEntryPath(outPath)
			if !ok {
				continue
			}
			fullPath := filepath.Join(effectiveDir, filepath.FromSlash(clean))
			customName := clean
			if pfx := strings.Trim(strings.TrimSpace(args.OutputPrefix), "/"); pfx != "" {
				customName = path.Join(pfx, clean)
			}
			if art, perr := t.publisher.PublishFileForTaskSigned(ctx, m.ReqID, cmp.Or(m.LogicalTask, "_sandbox"), fullPath, customName, args.OutputSigExp, args.OutputSig); perr == nil && art != nil {
				arts = append(arts, *art)
			} else if perr != nil && code == 0 {
				text = strings.TrimSpace(text + fmt.Sprintf("\n[output publish failed for %s: %v]", clean, perr))
			}
		}
	}
	return text, code, arts
}
