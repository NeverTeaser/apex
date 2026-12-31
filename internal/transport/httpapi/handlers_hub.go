package httpapi

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/docs"
	"github.com/NeverTeaser/apex/internal/service"
)

var (
	scalarJSOnce sync.Once
	scalarJSRaw  []byte
	scalarJSErr  error
)

func (s *Server) handleGetScalarJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(docs.ScalarStandaloneJSGz)
		return
	}
	scalarJSOnce.Do(func() {
		gz, err := gzip.NewReader(bytes.NewReader(docs.ScalarStandaloneJSGz))
		if err != nil {
			scalarJSErr = err
			return
		}
		defer gz.Close()
		scalarJSRaw, scalarJSErr = io.ReadAll(gz)
	})
	if scalarJSErr != nil {
		writeError(w, http.StatusInternalServerError, "failed to decompress scalar bundle")
		return
	}
	_, _ = w.Write(scalarJSRaw)
}

func (s *Server) handleUploadInputFile(w http.ResponseWriter, r *http.Request) {
	up, err := readMultipartUpload(w, r, service.MaxInputFileUploadBytes+(2<<20), service.MaxInputFileUploadBytes)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "上传文件超过 20 MiB 限制")
			return
		}
		writeRPCError(w, http.StatusBadRequest, "invalid_argument", "解析上传文件失败: "+err.Error())
		return
	}
	files := up.Files["file"]
	if len(files) == 0 {
		writeRPCError(w, http.StatusBadRequest, "invalid_argument", "请上传文件，字段名为 file")
		return
	}
	art, err := s.svc.UploadInputFile(r.Context(), s.atespaceOf(r), strings.TrimSpace(up.FormValue("task")), files[0].Filename, files[0].ContentType, files[0].Data)
	respond(w, art, err)
}

func (s *Server) handleUploadWorkspaceBundle(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.RequireTenantAccess(r.Context(), s.atespaceOf(r), "developer"); err != nil {
		writeRPCDomainError(w, err)
		return
	}
	up, err := readMultipartUpload(w, r, service.MaxWSBundleBytes+(4<<20), service.MaxWSBundleBytes)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "上传文件超过 100 MiB 限制")
			return
		}
		writeRPCError(w, http.StatusBadRequest, "invalid_argument", "解析上传文件失败，单次最大 100 MiB: "+err.Error())
		return
	}
	files := up.Files["files"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "请至少选择一个文件或目录")
		return
	}
	relPaths := up.Values["paths"]
	extractZip := strings.EqualFold(strings.TrimSpace(up.FormValue("extract_archives")), "true") || strings.TrimSpace(up.FormValue("extract_archives")) == "1"
	inputs := make([]service.BundleInputFile, 0, len(files))
	for i, f := range files {
		rel := f.Filename
		if i < len(relPaths) && strings.TrimSpace(relPaths[i]) != "" {
			rel = relPaths[i]
		}
		inputs = append(inputs, service.BundleInputFile{RelPath: rel, Content: f.Data})
	}
	bundle, err := s.svc.CreateWorkspaceBundle(r.Context(), inputs, extractZip)
	respond(w, bundle, err)
}

func (s *Server) handleDownloadArtifact(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	data, ct, err := s.svc.DownloadArtifact(r.Context(), key)
	if err != nil {
		writeRPCDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("inline") == "1" {
		w.Header().Set("Content-Security-Policy", "sandbox") // INV-27
	} else {
		cd := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(key)})
		if cd == "" {
			cd = "attachment"
		}
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data) //nolint:gosec // artifact download protected by nosniff + attachment or CSP sandbox
}
func (s *Server) handleBridgeUploadArtifact(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	atespace := strings.TrimSpace(q.Get("atespace"))
	task := strings.TrimSpace(q.Get("task"))
	rawReqID := strings.TrimSpace(q.Get("req_id"))
	filename := strings.TrimSpace(q.Get("filename"))
	if err := s.svc.AuthorizeBridgeArtifactUpload(r.Context(), claims, atespace, task, rawReqID, filename, q.Get("exp"), q.Get("sig")); err != nil {
		writeDomainError(w, err)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 33*1024*1024))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	emitReqID := rawReqID
	if q.Get("emit") == "0" || (emitReqID != "" && s.svc.IsHarnessAgent(r.Context(), atespace, task)) {
		emitReqID = ""
	}
	art, err := s.svc.StoreArtifact(r.Context(), atespace, task, emitReqID, filename, r.Header.Get("Content-Type"), data)
	respond(w, art, err)
}
