package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *Server) requireBridgeAuthClaims(w http.ResponseWriter, r *http.Request) (service.BridgeAuthClaims, bool) {
	claims, ok := s.svc.ParseBridgeToken(r.Header.Get("X-Bridge-Token"))
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return service.BridgeAuthClaims{}, false
	}
	return claims, true
}
func (s *Server) requireAgentBridgeAuth(w http.ResponseWriter, r *http.Request) bool {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return false
	}
	if !claims.Global && claims.Kind != service.BridgeTokenKindAgent {
		writeError(w, http.StatusForbidden, "forbidden")
		return false
	}
	return true
}
func (s *Server) serveBinary(w http.ResponseWriter, r *http.Request, path, missingMsg string) {
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, missingMsg)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, path)
}
func (s *Server) handleDownloadBridge(w http.ResponseWriter, r *http.Request) {
	s.serveBinary(w, r, s.svc.Config().BridgeBinaryPath, "runtime binary not found")
}
func (s *Server) handleDownloadOMP(w http.ResponseWriter, r *http.Request) {
	s.serveBinary(w, r, strings.TrimSuffix(s.svc.Config().BridgeBinaryPath, "agent-bridge")+"omp", "omp binary not found")
}

func (s *Server) handleBridgeStream(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	task, atespace, runner := strings.TrimSpace(q.Get("task")), strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("runner"))
	if task == "" {
		writeError(w, http.StatusBadRequest, "missing task")
		return
	}
	if atespace == "" {
		atespace = s.svc.Config().DefaultAtespace
	}
	if !claims.Global {
		if claims.Kind == service.BridgeTokenKindMCP || !strings.EqualFold(claims.Atespace, s.svc.NormalizeAtespace(atespace)) || claims.TaskName != task {
			writeError(w, http.StatusForbidden, "bridge token scope mismatch")
			return
		}
	}
	if s.svc.IsTaskDeleted(r.Context(), atespace, task) {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	flusher, ok := initSSE(w)
	if !ok {
		return
	}
	sess, cleanup := s.svc.Hub().RegisterBridge(atespace, task, runner)
	defer cleanup()
	s.log.Info("sandbox bridge connected", "atespace", atespace, "task", task, "runner", runner)
	defer s.log.Info("sandbox bridge disconnected", "atespace", atespace, "task", task)

	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	s.svc.BridgeReady(r.Context(), atespace, task, runner)

	keepalive := time.NewTicker(12 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sess.Done:
			return
		case <-keepalive.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case msg := <-sess.Downlink:
			b, _ := json.Marshal(msg)
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func (s *Server) handleBridgeEvent(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	if ev, ok := decodeBody[protocol.BridgeEvent](w, r); ok {
		if !claims.Global {
			evNS := s.svc.NormalizeAtespace(ev.Atespace)
			if claims.Kind == service.BridgeTokenKindMCP || !strings.EqualFold(claims.Atespace, evNS) || strings.TrimSpace(ev.Task) != claims.TaskName {
				writeError(w, http.StatusForbidden, "bridge event scope mismatch")
				return
			}
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Now()
		}
		s.svc.RecordBridgeEvent(r.Context(), ev)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleBridgeEventsBatch(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	if events, ok := decodeBody[[]protocol.BridgeEvent](w, r); ok {
		now := time.Now()
		for i := range events {
			if !claims.Global {
				evNS := s.svc.NormalizeAtespace(events[i].Atespace)
				if claims.Kind == service.BridgeTokenKindMCP || !strings.EqualFold(claims.Atespace, evNS) || strings.TrimSpace(events[i].Task) != claims.TaskName {
					writeError(w, http.StatusForbidden, "bridge event scope mismatch")
					return
				}
			}
			if events[i].Timestamp.IsZero() {
				events[i].Timestamp = now
			}
		}
		s.svc.RecordBridgeEventsBatch(r.Context(), events)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleGitProxy(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/internal/git-proxy/"), "/", 4)
	if len(parts) < 4 {
		writeError(w, http.StatusBadRequest, "invalid git proxy path")
		return
	}
	sig, repoPath := parts[0], parts[3]
	secretName, err1 := url.PathUnescape(parts[1])
	host, err2 := url.PathUnescape(parts[2])
	if err1 != nil || err2 != nil || secretName == "" || host == "" || repoPath == "" {
		writeError(w, http.StatusBadRequest, "invalid git proxy parameters")
		return
	}
	if !s.svc.VerifyGitProxySignature(secretName, host, sig) {
		writeError(w, http.StatusForbidden, "invalid git proxy signature")
		return
	}
	gitAuth, err := s.svc.GetCredentialSecret(r.Context(), "default", secretName, "git-auth")
	if err != nil {
		writeError(w, http.StatusBadGateway, "load git credential failed: "+err.Error())
		return
	}
	target := &url.URL{Scheme: "http", Host: host}
	(&httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path, pr.Out.URL.RawPath, pr.Out.Host = "/"+repoPath, "", host
			pr.Out.Header.Set("Authorization", "Basic "+strings.TrimSpace(gitAuth))
		},
	}).ServeHTTP(w, r)
}

func (s *Server) handleDownloadWorkspaceBundle(w http.ResponseWriter, r *http.Request) {
	sig, id := r.PathValue("sig"), r.PathValue("id")
	if !s.svc.VerifyWorkspaceBundleSignature(id, sig) {
		writeError(w, http.StatusForbidden, "invalid workspace bundle signature")
		return
	}
	data, err := s.svc.GetWorkspaceBundle(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.tar.gz"`, id))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // gzip archive download with attachment + nosniff
}

func (s *Server) handleDownloadSkillBundle(w http.ResponseWriter, r *http.Request) {
	sig, id := r.PathValue("sig"), r.PathValue("id")
	if !s.svc.VerifySkillBundleSignature(id, sig) {
		writeError(w, http.StatusForbidden, "invalid skill bundle signature")
		return
	}
	data, err := s.svc.GetSkillBundle(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.tar.gz"`, id))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // gzip archive download with attachment + nosniff
}

func (s *Server) handlePutSessionSnapshot(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ns, task, sid := strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("task")), strings.TrimSpace(q.Get("session_id"))
	if !claims.Global && (claims.Kind == service.BridgeTokenKindMCP || !strings.EqualFold(claims.Atespace, s.svc.NormalizeAtespace(ns))) {
		writeError(w, http.StatusForbidden, "bridge token scope mismatch")
		return
	}
	if task == "" {
		writeError(w, http.StatusBadRequest, "task is required")
		return
	}
	if !s.svc.VerifySessionSnapshotSignature("put", ns, task, sid, q.Get("exp"), q.Get("sig")) {
		writeError(w, http.StatusForbidden, "invalid or expired session snapshot signature")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, service.MaxSessionSnapshotBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "snapshot exceeds 256 MiB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "read snapshot failed: "+err.Error())
		return
	}
	res, err := s.svc.PutSessionSnapshot(r.Context(), ns, task, sid, data)
	respond(w, res, err)
}

func (s *Server) handleGetSessionSnapshot(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ns, task, sid := strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("task")), strings.TrimSpace(q.Get("session_id"))
	if !claims.Global && (claims.Kind == service.BridgeTokenKindMCP || !strings.EqualFold(claims.Atespace, s.svc.NormalizeAtespace(ns))) {
		writeError(w, http.StatusForbidden, "bridge token scope mismatch")
		return
	}
	if task == "" {
		writeError(w, http.StatusBadRequest, "task is required")
		return
	}
	if !s.svc.VerifySessionSnapshotSignature("get", ns, task, sid, q.Get("exp"), q.Get("sig")) {
		writeError(w, http.StatusForbidden, "invalid or expired session snapshot signature")
		return
	}
	data, _, err := s.svc.GetSessionSnapshot(r.Context(), ns, task, sid)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // internal bridge gzip download
}

func (s *Server) handleGetMountArchive(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ns, ws, mnt := strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("workspace")), strings.TrimSpace(q.Get("mount"))
	if !claims.Global && (claims.Kind == service.BridgeTokenKindMCP || !strings.EqualFold(claims.Atespace, s.svc.NormalizeAtespace(ns))) {
		writeError(w, http.StatusForbidden, "bridge token scope mismatch")
		return
	}
	if !s.svc.VerifyMountArchiveSignature(ns, ws, mnt, q.Get("exp"), q.Get("sig")) {
		writeError(w, http.StatusForbidden, "invalid or expired mount archive signature")
		return
	}
	data, err := s.svc.BuildWorkspaceMountArchive(r.Context(), ns, ws, mnt)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // internal bridge mount archive
}
