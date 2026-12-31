package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/NeverTeaser/apex/internal/service"
)

func (s *Server) handleGetStorageBlob(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ns, storageID, sha := strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("storage_id")), strings.TrimSpace(q.Get("sha"))
	if storageID == "" || sha == "" {
		writeError(w, http.StatusBadRequest, "storage_id and sha are required")
		return
	}
	if !claims.Global && (claims.Kind != service.BridgeTokenKindSandbox || !strings.EqualFold(claims.Atespace, s.svc.NormalizeAtespace(ns))) {
		writeError(w, http.StatusForbidden, "bridge token scope mismatch")
		return
	}
	scope := strings.TrimSpace(q.Get("scope"))
	ver, ok := s.svc.VerifyStorageBlobGetSignature(ns, storageID, q.Get("version"), scope, q.Get("exp"), q.Get("sig"))
	if !ok {
		writeError(w, http.StatusForbidden, "invalid or expired storage blob signature")
		return
	}
	data, err := s.svc.GetAuthorizedStorageBlob(r.Context(), ns, storageID, ver, sha, scope)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // internal bridge signed blob transfer
}

func (s *Server) handlePutStorageBlob(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ns, storageID, owner, sha := strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("storage_id")), strings.TrimSpace(q.Get("owner")), strings.TrimSpace(q.Get("sha"))
	if storageID == "" || owner == "" || sha == "" {
		writeError(w, http.StatusBadRequest, "storage_id, owner, and sha are required")
		return
	}
	if !claims.Global && (claims.Kind != service.BridgeTokenKindSandbox || !strings.EqualFold(claims.Atespace, s.svc.NormalizeAtespace(ns))) {
		writeError(w, http.StatusForbidden, "bridge token scope mismatch")
		return
	}
	gen, ok := s.svc.VerifyStorageBlobPutSignature(ns, storageID, owner, q.Get("lease_gen"), q.Get("exp"), q.Get("sig"))
	if !ok {
		writeError(w, http.StatusForbidden, "invalid or expired storage blob signature")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, service.DefaultStorageMaxSingleBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "storage blob exceeds 100 MiB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "read storage blob failed: "+err.Error())
		return
	}
	if err := s.svc.PutAuthorizedStorageBlob(r.Context(), ns, storageID, owner, gen, sha, data); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetSandboxInput(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	key := strings.TrimSpace(q.Get("key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "key is required")
		return
	}
	if !claims.Global && (claims.Kind != service.BridgeTokenKindSandbox || !s.svc.SandboxInputBelongsToTenant(key, claims.Atespace)) {
		writeError(w, http.StatusForbidden, "bridge token scope mismatch")
		return
	}
	if !s.svc.VerifySandboxInputSignature(key, q.Get("exp"), q.Get("sig")) {
		writeError(w, http.StatusForbidden, "invalid or expired sandbox input signature")
		return
	}
	data, err := s.svc.GetSandboxInputData(r.Context(), key)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // internal bridge signed input transfer
}

func (s *Server) handleUploadSandboxInputFile(w http.ResponseWriter, r *http.Request) {
	up, err := readMultipartUpload(w, r, service.MaxStorageUploadInputBytes+(2<<20), service.MaxStorageUploadInputBytes)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "临时输入文件超过 50 MiB 上限")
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
	res, err := s.svc.UploadSandboxInputFile(r.Context(), s.atespaceOf(r), files[0].Filename, files[0].ContentType, files[0].Data)
	if err != nil {
		writeRPCDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rpcEnvelope{OK: true, RequestID: w.Header().Get("X-Request-ID"), Data: res})
}
