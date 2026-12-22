package controllers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"wallet_service/domain"
	"wallet_service/middleware"
	"wallet_service/observability"
	"wallet_service/services"
	"wallet_service/structs/responses"
)

const maxBodyBytes = 64 << 10

var (
	svcMu sync.RWMutex
	svc   *services.Service
)

// SetService wires the wallet use cases into the controllers. Call it once at
// startup (and from tests) before serving requests.
func SetService(s *services.Service) {
	svcMu.Lock()
	defer svcMu.Unlock()
	svc = s
}

func service() *services.Service {
	svcMu.RLock()
	defer svcMu.RUnlock()
	return svc
}

// customer returns the authenticated caller. The /v1 filter guarantees it is set.
func (c *BaseController) customer() string {
	return middleware.CustomerIDFrom(c.ctx())
}

// pathParam reads a route parameter such as ":walletId".
func (c *BaseController) pathParam(name string) string {
	return c.Ctx.Input.Param(name)
}

// bind decodes the JSON request body into dst, rejecting unknown fields,
// trailing data and oversized bodies. It returns false after writing the error
// response (callers just return).
func (c *BaseController) bind(dst any, optional bool) bool {
	body := c.Ctx.Input.RequestBody
	if len(body) > maxBodyBytes {
		c.respondError(http.StatusRequestEntityTooLarge, "payload_too_large", "request body is too large")
		return false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		if optional {
			return true
		}
		c.fail(domain.ErrInvalidRequest.With("a JSON request body is required"))
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || dec.More() {
		// The decoder's message can quote the offending value, so it is not echoed or logged.
		c.fail(domain.ErrInvalidRequest)
		return false
	}
	return true
}

// idempotencyKey returns the Idempotency-Key header ("" when absent).
func (c *BaseController) idempotencyKey() string {
	return strings.TrimSpace(c.Ctx.Input.Header("Idempotency-Key"))
}

// ifMatch parses an optional If-Match header holding a resource version
// (e.g. `3` or `"3"`). Absent means 0 ("do not check").
func (c *BaseController) ifMatch() (int, bool) {
	raw := strings.TrimSpace(c.Ctx.Input.Header("If-Match"))
	if raw == "" {
		return 0, true
	}
	raw = strings.TrimPrefix(raw, "W/")
	raw = strings.Trim(raw, `"`)
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		c.fail(domain.ErrInvalidRequest.With("If-Match must hold a resource version number"))
		return 0, false
	}
	return v, true
}

// queryTime parses an optional RFC 3339 query parameter.
func (c *BaseController) queryTime(name string) (*time.Time, bool) {
	raw := c.GetString(name)
	if raw == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		c.fail(domain.ErrValidation.With(name + " must be an RFC 3339 timestamp"))
		return nil, false
	}
	return &t, true
}

// fail answers with the standard error body. Business errors map to their own
// status and code. Anything else is a bug or an outage: it is logged once at
// ERROR (database errors reduced to code/constraint, never the offending
// values) and the client gets a generic 500 carrying the request ID.
func (c *BaseController) fail(err error) {
	var de *domain.Error
	if errors.As(err, &de) {
		c.respondError(de.Status, de.Code, de.Message)
		return
	}
	attrs := []any{"error_type", typeName(err)}
	var pe *pq.Error
	if errors.As(err, &pe) {
		attrs = append(attrs, "pg_code", string(pe.Code), "pg_constraint", pe.Constraint, "pg_table", pe.Table)
	} else {
		attrs = append(attrs, "error", err.Error())
	}
	observability.Error(c.ctx(), "unexpected_error", attrs...)
	c.respondError(http.StatusInternalServerError, "internal_error",
		"something went wrong; quote the request ID when contacting support")
}

func typeName(err error) string { return fmt.Sprintf("%T", err) }

// respondOutcome writes a stored/new idempotent result inside the standard envelope.
func (c *BaseController) respondOutcome(out *services.Outcome, message string) {
	if out.Replayed {
		c.Ctx.Output.Header("Idempotent-Replayed", "true")
	}
	c.respondJSON(out.Status, responses.RawEnvelope{StatusCode: out.Status, Result: out.Body, StatusMessage: message})
}
