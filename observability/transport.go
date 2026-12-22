package observability

import (
	"net/http"
	"time"
)

// NewHTTPClient returns an HTTP client for calling other services. Requests
// built with http.NewRequestWithContext(ctx, ...) automatically forward the
// SAME X-Request-Id, X-Trace-Id and X-Session-Id the current request arrived
// with. It never generates new request IDs.
//
// Always build outbound requests from the incoming request's context:
//
//	req, _ := http.NewRequestWithContext(c.ctx(), http.MethodGet, url, nil)
//	resp, err := client.Do(req)
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &propagatingTransport{base: http.DefaultTransport},
	}
}

// WrapTransport adds ID propagation and outbound debug logging to an existing
// RoundTripper (for example one that already has custom TLS or pooling).
func WrapTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &propagatingTransport{base: base}
}

type propagatingTransport struct{ base http.RoundTripper }

func (t *propagatingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	out := req
	if ids, ok := IDsFrom(ctx); ok {
		// A RoundTripper must not modify the caller's request.
		out = req.Clone(ctx)
		out.Header.Set(HeaderRequestID, ids.RequestID)
		out.Header.Set(HeaderTraceID, ids.TraceID)
		if ids.SessionID != "" {
			out.Header.Set(HeaderSessionID, ids.SessionID)
		}
	}

	start := time.Now()
	resp, err := t.base.RoundTrip(out)
	elapsed := float64(time.Since(start).Microseconds()) / 1000

	// Host and path only: never the query string, headers or bodies.
	if err != nil {
		Warn(ctx, "outbound_request_failed",
			"method", req.Method, "host", req.URL.Host, "path", req.URL.Path,
			"duration_ms", elapsed, "error", err.Error())
		return nil, err
	}
	Debug(ctx, "outbound_request",
		"method", req.Method, "host", req.URL.Host, "path", req.URL.Path,
		"status", resp.StatusCode, "duration_ms", elapsed)
	return resp, nil
}
