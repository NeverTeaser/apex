package httpapi

import (
	"net/http"
	"strings"
)

func (s *Server) handleUploadMemory(w http.ResponseWriter, r *http.Request) {
	up, err := readMultipartUpload(w, r, 2<<20, 512*1024)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	files := up.Files["file"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "file is required")
		return
	}
	if len(files[0].Data) > 512*1024 {
		writeError(w, http.StatusBadRequest, "Markdown 文件超过 512KB 限制")
		return
	}
	saved, err := s.svc.UploadMemoryMarkdown(
		r.Context(),
		files[0].Filename,
		string(files[0].Data),
		strings.TrimSpace(up.FormValue("category")),
		strings.TrimSpace(up.FormValue("inject_mode")),
		parseOptionalBoolForm(up.FormValue("is_shared")),
	)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handleBridgeMemoryBodies(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	keys, ok := decodeBody[[]string](w, r)
	if !ok {
		return
	}
	bodies, err := s.svc.ReadMountedMemories(r.Context(), keys)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	// Preserve request order without echoing read credentials.
	result := make([][]byte, len(keys))
	for i, k := range keys {
		result[i] = []byte(bodies[k])
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
