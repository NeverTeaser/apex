package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func writeDomainError(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, domain.ErrInvalidArgument):
		code = http.StatusBadRequest
	case errors.Is(err, domain.ErrUnauthorized):
		code = http.StatusUnauthorized
	case errors.Is(err, domain.ErrForbidden):
		code = http.StatusForbidden
	case errors.Is(err, domain.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, domain.ErrConflict):
		code = http.StatusConflict
	case errors.Is(err, domain.ErrUnavailable):
		code = http.StatusServiceUnavailable
	case errors.Is(err, domain.ErrTimeout):
		code = http.StatusGatewayTimeout
	case errors.Is(err, domain.ErrUpstream):
		code = http.StatusBadGateway
	case errors.Is(err, domain.ErrRateLimited):
		code = http.StatusTooManyRequests
		if w.Header().Get("Retry-After") == "" {
			w.Header().Set("Retry-After", "60")
		}
	case errors.Is(err, domain.ErrQuotaExceeded):
		code = http.StatusTooManyRequests
	}
	writeError(w, code, err.Error())
}

func decodeJSON(r *http.Request, dst any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8*1024*1024)).Decode(dst)
}
func decodeBody[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	if err := decodeJSON(r, &v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return v, false
	}
	return v, true
}
func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func initSSE(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return nil, false
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	return flusher, true
}
func sendSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	b, _ := json.Marshal(payload)
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	flusher.Flush()
}
func handleDecode[Req, Res any](w http.ResponseWriter, r *http.Request, fn func(Req) (Res, error)) {
	if req, ok := decodeBody[Req](w, r); ok {
		res, err := fn(req)
		respond(w, res, err)
	}
}
func queryInt(r *http.Request, key string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(key)); err == nil && v > 0 {
		return v
	}
	return def
}
func rOK(fn func(*http.Request) any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, fn(r)) }
}

func parseFlexibleTime(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, http.ErrNotSupported
}

type uploadedPart struct {
	Filename    string
	ContentType string
	Data        []byte
}

type multipartUpload struct {
	Values map[string][]string
	Files  map[string][]uploadedPart
	req    *http.Request
}

func (u *multipartUpload) FormValue(key string) string {
	if vs := u.Values[key]; len(vs) > 0 {
		return vs[0]
	}
	if u.req != nil && u.req.URL != nil {
		return u.req.URL.Query().Get(key)
	}
	return ""
}

// readMultipartUpload streams a multipart/form-data request strictly bounded by
// http.MaxBytesReader and per-part io.LimitReader without buffering to temp files.
func readMultipartUpload(w http.ResponseWriter, r *http.Request, maxBodyBytes, maxFileBytes int64) (*multipartUpload, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	out := &multipartUpload{
		Values: make(map[string][]string),
		Files:  make(map[string][]uploadedPart),
		req:    r,
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		field := part.FormName()
		filename := part.FileName()
		limit := int64(64 * 1024)
		if filename != "" {
			limit = maxFileBytes + 1
		}
		data, rerr := io.ReadAll(io.LimitReader(part, limit))
		_ = part.Close()
		if rerr != nil {
			return nil, rerr
		}
		if filename != "" {
			out.Files[field] = append(out.Files[field], uploadedPart{Filename: filename, ContentType: part.Header.Get("Content-Type"), Data: data})
		} else {
			out.Values[field] = append(out.Values[field], string(data))
		}
	}
}

func parseOptionalBoolForm(raw string) *bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	v := strings.EqualFold(s, "true") || s == "1"
	return &v
}
