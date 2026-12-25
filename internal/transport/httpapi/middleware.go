package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/service"
)

type pathPrefixCtxKey struct{}

func pathPrefixFrom(ctx context.Context) string {
	v, _ := ctx.Value(pathPrefixCtxKey{}).(string)
	return v
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Flush() {
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

const appPathPrefix = "/platform"

func withMiddleware(next http.Handler, logger *slog.Logger, metrics *service.Metrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-ID")
		if reqID == "" {
			reqID = service.NewReqID()
		}
		w.Header().Set("X-Request-ID", reqID)

		if (r.URL.Path == "/" || r.URL.Path == appPathPrefix) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			u := url.URL{Path: appPathPrefix + "/", RawQuery: r.URL.RawQuery}
			w.Header().Set("Location", u.RequestURI())
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.URL.Path == appPathPrefix || strings.HasPrefix(r.URL.Path, appPathPrefix+"/") {
			r = r.Clone(context.WithValue(r.Context(), pathPrefixCtxKey{}, appPathPrefix))
			r.URL.Path = strings.TrimPrefix(r.URL.Path, appPathPrefix)
			if r.URL.Path == "" {
				r.URL.Path = "/"
			}
		}

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		defer func() {
			if pv := recover(); pv != nil {
				logger.Error("http panic recovered", "req_id", reqID, "method", r.Method, "path", r.URL.Path, "panic", pv)
				switch {
				case strings.HasPrefix(r.URL.Path, "/rpc/v1/"):
					writeRPCError(rec, http.StatusInternalServerError, "internal_error", "internal server error")
				case strings.HasPrefix(r.URL.Path, "/v1/"):
					writeOpenAIError(rec, http.StatusInternalServerError, "server_error", "internal_error", "internal server error")
				default:
					writeError(rec, http.StatusInternalServerError, "internal server error")
				}
			}
		}()

		next.ServeHTTP(rec, r)
		dur := time.Since(start)
		metrics.ObserveHTTP(r.Method, r.URL.Path, rec.status, dur)

		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && r.URL.Path != "/metrics" {
			level := slog.LevelInfo
			if rec.status >= 500 {
				level = slog.LevelError
			} else if rec.status >= 400 {
				level = slog.LevelWarn
			}
			logger.Log(r.Context(), level, "http request",
				"req_id", reqID, "method", r.Method, "path", r.URL.Path,
				"status", rec.status, "duration_ms", dur.Milliseconds(),
			)
		}
	})
}
