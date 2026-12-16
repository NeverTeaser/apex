package httpapi

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/NeverTeaser/apex/internal/service"
)

func (s *Server) handleUploadSkillZip(w http.ResponseWriter, r *http.Request) {
	up, err := readMultipartUpload(w, r, service.MaxSkillZipBytes+(4<<20), service.MaxSkillZipBytes)
	if err != nil {
		writeError(w, http.StatusBadRequest, "解析上传文件失败，单次最大 50 MiB: "+err.Error())
		return
	}
	files := up.Files["file"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "请上传 .zip 文件，字段名为 file")
		return
	}
	res, err := s.svc.UploadSkillZip(r.Context(), service.SkillZipUploadOptions{
		ID:          strings.TrimSpace(up.FormValue("id")),
		TenantID:    s.atespaceOf(r),
		Name:        strings.TrimSpace(up.FormValue("name")),
		Slug:        strings.TrimSpace(up.FormValue("slug")),
		Description: strings.TrimSpace(up.FormValue("description")),
		Category:    strings.TrimSpace(up.FormValue("category")),
		Version:     strings.TrimSpace(up.FormValue("version")),
		IsShared:    parseOptionalBoolForm(up.FormValue("is_shared")),
		Filename:    files[0].Filename,
		ZipData:     files[0].Data,
	})
	respond(w, res, err)
}
func (s *Server) handleInternalBridgeProfile(w http.ResponseWriter, r *http.Request) {
	if !s.requireBridgeAuth(w, r) {
		return
	}
	pid := strings.TrimSpace(r.URL.Query().Get("id"))
	if pid == "" {
		writeError(w, http.StatusBadRequest, "id query parameter is required")
		return
	}
	prof, err := s.svc.CompileBridgeProfile(r.Context(), pid, strings.TrimSpace(r.URL.Query().Get("team_id")))
	respond(w, prof, err)
}
func (s *Server) handleBridgeMCPProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requireBridgeAuth(w, r) {
		return
	}
	mcpID := strings.TrimSpace(r.PathValue("id"))
	if mcpID == "" {
		writeError(w, http.StatusBadRequest, "mcp id is required")
		return
	}
	targetStr, extraHeaders, err := s.svc.ResolveMCPServerForProxy(r.Context(), mcpID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	targetURL, err := url.Parse(targetStr)
	if err != nil || targetURL.Scheme == "" || targetURL.Host == "" {
		writeError(w, http.StatusBadGateway, "invalid MCP upstream endpoint")
		return
	}
	rest := strings.TrimLeft(r.PathValue("rest"), "/")
	(&httputil.ReverseProxy{
		Transport:     service.SafeOutboundTransport(),
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			pr.Out.Host = targetURL.Host
			if rest != "" {
				pr.Out.URL.Path = strings.TrimRight(targetURL.Path, "/") + "/" + rest
			} else {
				pr.Out.URL.Path = targetURL.Path
			}
			q := targetURL.Query()
			for k, vals := range pr.In.URL.Query() {
				q[k] = vals
			}
			pr.Out.URL.RawQuery = q.Encode()
			pr.Out.Header.Del("X-Bridge-Token")
			for k, v := range extraHeaders {
				pr.Out.Header.Set(k, v)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, perr error) {
			writeError(rw, http.StatusBadGateway, "upstream MCP proxy error: "+perr.Error())
		},
	}).ServeHTTP(w, r)
}
