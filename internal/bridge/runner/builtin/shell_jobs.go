package builtin

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	bgJobDefaultTimeoutSec = 600
	bgJobMaxTimeoutSec     = 1800
	bgJobMaxConcurrent     = 16
	bgJobMaxRetained       = 64
	bgJobMaxLogBytes       = 16 << 20
	bgJobDefaultWaitSec    = 15
	bgJobMaxWaitSec        = 60
	bgJobDefaultTailLines  = 80
	bgJobMaxTailLines      = 400
	bgJobOutputMaxBytes    = 16 * 1024
)

type cappedJobLogWriter struct {
	mu        sync.Mutex
	file      *os.File
	written   int64
	truncated bool
}

func (w *cappedJobLogWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return len(p), nil
	}
	rem := int64(bgJobMaxLogBytes) - w.written
	if rem <= 0 {
		w.truncated = true
		return len(p), nil
	}
	take := p
	if int64(len(take)) > rem {
		take = take[:rem]
		w.truncated = true
	}
	if n, err := w.file.Write(take); err == nil {
		w.written += int64(n)
	}
	return len(p), nil
}

func (w *cappedJobLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *cappedJobLogWriter) Truncated() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.truncated
}

type shellJob struct {
	id         string
	command    string
	workDir    string
	logPath    string
	startedAt  time.Time
	timeoutSec int
	pid        int
	done       chan struct{}
	cancel     context.CancelFunc

	mu            sync.Mutex
	status        string
	exitCode      int
	finishedAt    time.Time
	stopRequested bool
	logTruncated  bool
}

type shellJobManager struct {
	mu            sync.Mutex
	workspaceDir  string
	jobs          map[string]*shellJob
	order         []string
	pendingStarts int
	baseCtx       context.Context
	baseCancel    context.CancelFunc
}

func newShellJobManager(workspaceDir string) *shellJobManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &shellJobManager{
		workspaceDir: filepath.Clean(workspaceDir),
		jobs:         map[string]*shellJob{},
		baseCtx:      ctx,
		baseCancel:   cancel,
	}
}

func newShellJobID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "job-" + hex.EncodeToString(b[:])
}

func (m *shellJobManager) ActiveCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runningJobIDsLocked()) + m.pendingStarts
}

func (m *shellJobManager) runningJobIDsLocked() []string {
	var running []string
	for _, id := range m.order {
		if j := m.jobs[id]; j != nil {
			j.mu.Lock()
			if j.status == "running" {
				running = append(running, id)
			}
			j.mu.Unlock()
		}
	}
	return running
}

func (m *shellJobManager) evictFinishedLocked() {
	for len(m.order) > bgJobMaxRetained {
		evicted := false
		for i, id := range m.order {
			j := m.jobs[id]
			if j == nil {
				m.order = append(m.order[:i], m.order[i+1:]...)
				evicted = true
				break
			}
			j.mu.Lock()
			running, logPath := j.status == "running", j.logPath
			j.mu.Unlock()
			if !running {
				delete(m.jobs, id)
				m.order = append(m.order[:i], m.order[i+1:]...)
				if logPath != "" {
					_ = os.Remove(logPath)
				}
				evicted = true
				break
			}
		}
		if !evicted {
			break
		}
	}
}

func (m *shellJobManager) Start(t *ToolExecutor, sessionEnv map[string]string, command, workDir string, timeoutSec int) (string, int) {
	if blocked := checkRestrictedShellCommand(command); blocked != "" {
		return blocked, 1
	}
	effectiveDir, err := t.resolveShellWorkDir(workDir)
	if err != nil {
		return err.Error(), 1
	}

	m.mu.Lock()
	if running := m.runningJobIDsLocked(); len(running)+m.pendingStarts >= bgJobMaxConcurrent {
		m.mu.Unlock()
		return fmt.Sprintf("too many running background jobs (limit %d): active=%s; stop or wait for existing jobs first", bgJobMaxConcurrent, strings.Join(running, ", ")), 1
	}
	m.pendingStarts++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.pendingStarts--
		m.mu.Unlock()
	}()

	jobID := newShellJobID()
	jobDir := filepath.Join(m.workspaceDir, ".state", "shell_jobs")
	if err := os.MkdirAll(jobDir, 0o750); err != nil {
		return fmt.Sprintf("failed to prepare shell_jobs dir: %v", err), 1
	}
	root, err := os.OpenRoot(jobDir)
	if err != nil {
		return fmt.Sprintf("failed to open shell_jobs root: %v", err), 1
	}
	logName := jobID + ".log"
	logFile, err := root.OpenFile(logName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = root.Close()
		return fmt.Sprintf("failed to create job log file: %v", err), 1
	}
	logPath := filepath.Join(jobDir, logName)

	effectiveTimeout := min(cmp.Or(max(timeoutSec, 0), bgJobDefaultTimeoutSec), bgJobMaxTimeoutSec)
	jctx, jcancel := context.WithTimeout(m.baseCtx, time.Duration(effectiveTimeout)*time.Second)
	cmd := exec.CommandContext(jctx, resolveShellBinary(), "-c", command)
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

	writer := &cappedJobLogWriter{file: logFile}
	cmd.Stdout = writer
	cmd.Stderr = writer

	if err := cmd.Start(); err != nil {
		jcancel()
		_ = logFile.Close()
		_ = root.Close()
		return fmt.Sprintf("failed to start background job: %v", err), 1
	}

	job := &shellJob{
		id:         jobID,
		command:    strings.TrimSpace(command),
		workDir:    effectiveDir,
		logPath:    logPath,
		startedAt:  time.Now(),
		timeoutSec: effectiveTimeout,
		pid:        cmd.Process.Pid,
		done:       make(chan struct{}),
		cancel:     jcancel,
		status:     "running",
	}

	m.mu.Lock()
	m.jobs[jobID] = job
	m.order = append(m.order, jobID)
	m.evictFinishedLocked()
	m.mu.Unlock()

	go m.watchJob(jctx, jcancel, job, cmd, root, writer)
	return fmt.Sprintf(
		"Started background job %s\npid: %d\nstatus: running\nworkdir: %s\ntimeout_seconds: %d\nlog_file: %s\nUse shell_job(action=\"wait\", job_id=%q, wait_seconds=15) or shell_job(action=\"status\", job_id=%q) to inspect output, or shell_job(action=\"stop\", job_id=%q) to stop it.",
		jobID, job.pid, filepath.ToSlash(effectiveDir), effectiveTimeout, filepath.ToSlash(logPath), jobID, jobID, jobID,
	), 0
}

func exitCodeOf(err error, fallback int) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
	}
	return fallback
}

func (j *shellJob) snapshotState() (status string, exitCode int, elapsed time.Duration, logTruncated bool) {
	j.mu.Lock()
	status, exitCode, fin, logTruncated := j.status, j.exitCode, j.finishedAt, j.logTruncated
	j.mu.Unlock()
	if !fin.IsZero() {
		return status, exitCode, fin.Sub(j.startedAt), logTruncated
	}
	return status, exitCode, time.Since(j.startedAt), logTruncated
}

func (m *shellJobManager) watchJob(jctx context.Context, jcancel context.CancelFunc, job *shellJob, cmd *exec.Cmd, root *os.Root, writer *cappedJobLogWriter) {
	waitErr := cmd.Wait()
	jcancel()
	_ = writer.Close()
	_ = root.Close()

	job.mu.Lock()
	job.finishedAt = time.Now()
	job.logTruncated = writer.Truncated()
	switch {
	case job.stopRequested:
		job.status, job.exitCode = "stopped", exitCodeOf(waitErr, 143)
	case errors.Is(jctx.Err(), context.DeadlineExceeded):
		job.status, job.exitCode = "timed_out", 124
	case waitErr == nil || (errors.Is(waitErr, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success()):
		job.status, job.exitCode = "completed", 0
	default:
		job.status, job.exitCode = "failed", exitCodeOf(waitErr, 1)
	}
	job.mu.Unlock()
	close(job.done)
}

func (m *shellJobManager) HandleAction(ctx context.Context, action, jobID string, waitSec, tailLines int) (string, int) {
	act := strings.ToLower(cmp.Or(strings.TrimSpace(action), "status"))
	if act == "list" {
		return m.formatJobList(), 0
	}
	id := strings.TrimSpace(jobID)
	if id == "" {
		return "shell_job requires job_id (or use action=\"list\")", 1
	}
	m.mu.Lock()
	job := m.jobs[id]
	m.mu.Unlock()
	if job == nil {
		return fmt.Sprintf("background job %q not found", id), 1
	}
	lines := min(cmp.Or(max(tailLines, 0), bgJobDefaultTailLines), bgJobMaxTailLines)
	switch act {
	case "status", "logs":
		return formatJobSnapshot(job, lines), 0
	case "wait":
		dur := time.Duration(min(cmp.Or(max(waitSec, 0), bgJobDefaultWaitSec), bgJobMaxWaitSec)) * time.Second
		timer := time.NewTimer(dur)
		select {
		case <-job.done:
			timer.Stop()
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return fmt.Sprintf("wait canceled for job %s: %v\n\n%s", id, ctx.Err(), formatJobSnapshot(job, lines)), 1
		}
		return formatJobSnapshot(job, lines), 0
	case "stop", "kill":
		stopShellJob(job)
		return formatJobSnapshot(job, lines), 0
	default:
		return fmt.Sprintf("unsupported shell_job action %q (allowed: status, logs, wait, stop, list)", action), 1
	}
}

func stopShellJob(job *shellJob) {
	job.mu.Lock()
	alreadyDone, pid := job.status != "running", job.pid
	if !alreadyDone {
		job.stopRequested = true
	}
	job.mu.Unlock()
	if alreadyDone {
		return
	}
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	grace := time.NewTimer(500 * time.Millisecond)
	defer grace.Stop()
	select {
	case <-job.done:
		return
	case <-grace.C:
	}
	job.cancel()
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	killWait := time.NewTimer(time.Second)
	defer killWait.Stop()
	select {
	case <-job.done:
	case <-killWait.C:
	}
}

func (m *shellJobManager) formatJobList() string {
	m.mu.Lock()
	jobs := make([]*shellJob, 0, len(m.order))
	for _, id := range m.order {
		if j := m.jobs[id]; j != nil {
			jobs = append(jobs, j)
		}
	}
	m.mu.Unlock()
	if len(jobs) == 0 {
		return "(no background shell jobs)"
	}
	var sb strings.Builder
	for i, j := range jobs {
		st, ec, elapsed, _ := j.snapshotState()
		cmdPreview := strings.Join(strings.Fields(j.command), " ")
		if r := []rune(cmdPreview); len(r) > 80 {
			cmdPreview = string(r[:80]) + "..."
		}
		if i > 0 {
			sb.WriteByte('\n')
		}
		if st == "running" {
			fmt.Fprintf(&sb, "%s | status=running | pid=%d | elapsed=%s | log=%s | cmd=%s", j.id, j.pid, elapsed.Round(100*time.Millisecond), filepath.ToSlash(j.logPath), cmdPreview)
		} else {
			fmt.Fprintf(&sb, "%s | status=%s | exit_code=%d | elapsed=%s | log=%s | cmd=%s", j.id, st, ec, elapsed.Round(100*time.Millisecond), filepath.ToSlash(j.logPath), cmdPreview)
		}
	}
	return sb.String()
}

func formatJobSnapshot(job *shellJob, tailLines int) string {
	st, ec, elapsed, logTrunc := job.snapshotState()
	var sb strings.Builder
	fmt.Fprintf(&sb, "job_id: %s\nstatus: %s\npid: %d\nelapsed: %s\nlog_file: %s", job.id, st, job.pid, elapsed.Round(100*time.Millisecond), filepath.ToSlash(job.logPath))
	if st != "running" {
		fmt.Fprintf(&sb, "\nexit_code: %d", ec)
	}
	if logTrunc {
		sb.WriteString("\nlog_note: log file reached 16 MiB cap")
	}
	tailText, totalBytes, truncated := readJobLogTail(job.logPath, tailLines, bgJobOutputMaxBytes)
	if totalBytes == 0 {
		sb.WriteString("\n\n(no output yet)")
		return sb.String()
	}
	if truncated {
		fmt.Fprintf(&sb, "\n\n--- latest output (showing last %d lines / capped at %d bytes of %d total bytes) ---\n%s", tailLines, bgJobOutputMaxBytes, totalBytes, tailText)
	} else {
		fmt.Fprintf(&sb, "\n\n--- output (%d bytes) ---\n%s", totalBytes, tailText)
	}
	return sb.String()
}

func (m *shellJobManager) Close() error {
	m.baseCancel()
	m.mu.Lock()
	jobs := make([]*shellJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		j.mu.Lock()
		running := j.status == "running"
		if running {
			j.stopRequested = true
		}
		pid := j.pid
		j.mu.Unlock()
		if running {
			j.cancel()
			if pid > 0 {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	}
	deadline := time.NewTimer(1500 * time.Millisecond)
	defer deadline.Stop()
	for _, j := range jobs {
		select {
		case <-j.done:
		case <-deadline.C:
			return nil
		}
	}
	return nil
}
