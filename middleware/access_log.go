package middleware

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"time"

	"wallet_service/observability"
)

// AccessLog is the outermost HTTP middleware. It:
//   - establishes the request IDs (sanitized from the gateway headers, or
//     generated) before Beego sees the request, so even 404s, 405s and static
//     files have them;
//   - sets X-Request-Id / X-Trace-Id on the response;
//   - writes exactly ONE access-log line per request, in a deferred call, so
//     it also runs for panics and for responses written before routing.
//
// The line contains method, path (never query values), route pattern, status,
// duration and response bytes. Nothing from headers or bodies is logged.
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		ids := observability.FromHeaders(r.Header)
		st := &requestState{}
		ctx := withState(observability.WithIDs(r.Context(), ids), st)
		r = r.WithContext(ctx)
		ids.SetResponseHeaders(w.Header())

		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			rv := recover()

			status := rec.status
			if status == 0 {
				status = http.StatusOK
				if rv != nil {
					status = http.StatusInternalServerError
				}
			}
			level := slog.LevelInfo
			switch {
			case status >= 500:
				level = slog.LevelError
			case status >= 400:
				level = slog.LevelWarn
			}
			route := st.route
			if route == "" {
				route = "unmatched"
			}
			observability.Log(ctx, level, "http_request",
				"method", r.Method,
				"path", r.URL.Path,
				"route", route,
				"status", status,
				"duration_ms", float64(time.Since(start).Microseconds())/1000,
				"bytes", rec.bytes,
			)

			if rv != nil {
				panic(rv) // not recovered by Beego (e.g. http.ErrAbortHandler): let net/http handle it
			}
		}()

		next.ServeHTTP(rec, r)
	})
}

// statusRecorder captures the status code and number of bytes written.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status = code
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.status = http.StatusOK
		r.wroteHeader = true
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return h.Hijack()
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
