// Package observability holds the tracing and logging building blocks for
// wallet-service. It has no dependency on Beego's web layer, so it can be
// swapped for the gateway's shared trace module later without touching
// controllers or services.
//
// The IDs it carries (session, trace, request) are for LOGGING AND
// PROPAGATION ONLY. They must never be used for authentication,
// authorization, idempotency keys or database keys.
package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

// Header names set by the API gateway and forwarded on outbound calls.
const (
	HeaderSessionID = "X-Session-Id"
	HeaderTraceID   = "X-Trace-Id"
	HeaderRequestID = "X-Request-Id"
)

const (
	minIDLen = 8
	maxIDLen = 64
)

// IDs are the correlation identifiers for one request.
type IDs struct {
	SessionID string // optional; empty when the caller did not send one
	TraceID   string // never empty
	RequestID string // never empty
}

// SanitizeID reports whether v is an acceptable ID: 8-64 characters, each one
// of [A-Za-z0-9_-]. Anything else (including whitespace, control characters
// and header-injection attempts) is rejected. The rejected value is never
// returned, so callers cannot accidentally log it.
func SanitizeID(v string) (string, bool) {
	if len(v) < minIDLen || len(v) > maxIDLen {
		return "", false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return "", false
		}
	}
	return v, true
}

// NewID returns a fresh random 32-character hex ID.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read does not fail on supported platforms
	return hex.EncodeToString(b[:])
}

// NewIDs applies the gateway contract to raw values:
//   - invalid values are discarded;
//   - a missing/invalid request ID is generated;
//   - a missing/invalid trace ID falls back to the request ID;
//   - a missing/invalid session ID stays empty.
func NewIDs(session, trace, request string) IDs {
	var ids IDs
	ids.SessionID, _ = SanitizeID(session)

	rid, ok := SanitizeID(request)
	if !ok {
		rid = NewID()
	}
	tid, ok := SanitizeID(trace)
	if !ok {
		tid = rid
	}
	ids.RequestID, ids.TraceID = rid, tid
	return ids
}

// FromHeaders builds IDs from inbound request headers. It never fails:
// requests without the headers (health checks, direct calls) get generated IDs.
func FromHeaders(h http.Header) IDs {
	return NewIDs(h.Get(HeaderSessionID), h.Get(HeaderTraceID), h.Get(HeaderRequestID))
}

// SetResponseHeaders echoes the request and trace IDs to the caller.
func (ids IDs) SetResponseHeaders(h http.Header) {
	h.Set(HeaderRequestID, ids.RequestID)
	h.Set(HeaderTraceID, ids.TraceID)
}

type ctxKey struct{}

// WithIDs returns a context carrying ids.
func WithIDs(ctx context.Context, ids IDs) context.Context {
	return context.WithValue(ctx, ctxKey{}, ids)
}

// IDsFrom returns the IDs stored in ctx, if any.
func IDsFrom(ctx context.Context) (IDs, bool) {
	ids, ok := ctx.Value(ctxKey{}).(IDs)
	return ids, ok
}

// RequestIDFrom returns the request ID in ctx, or "" when there is none.
func RequestIDFrom(ctx context.Context) string {
	ids, _ := IDsFrom(ctx)
	return ids.RequestID
}

// IDsFromOrEmpty returns the IDs stored in ctx, or the zero value when none are.
// Convenient where a log or test only wants to read a field.
func IDsFromOrEmpty(ctx context.Context) IDs {
	ids, _ := IDsFrom(ctx)
	return ids
}
