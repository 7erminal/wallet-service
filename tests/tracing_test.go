package test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"wallet_service/structs/responses"
)

const (
	validReq   = "req-1234567890"
	validTrace = "trace-abcdef123456"
	validSess  = "sess_12345678"
)

func TestValidHeadersAreUsedEchoedAndLogged(t *testing.T) {
	rr, lines := do(t, fullApp(), "GET", "/health", map[string]string{
		"X-Request-Id": validReq, "X-Trace-Id": validTrace, "X-Session-Id": validSess,
	}, "")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if got := rr.Header().Get("X-Request-Id"); got != validReq {
		t.Errorf("response X-Request-Id = %q, want %q", got, validReq)
	}
	if got := rr.Header().Get("X-Trace-Id"); got != validTrace {
		t.Errorf("response X-Trace-Id = %q, want %q", got, validTrace)
	}
	if len(lines) == 0 {
		t.Fatal("no log lines written")
	}
	for _, l := range lines {
		if l.str("service") != "wallet-service" || l.str("request_id") != validReq ||
			l.str("trace_id") != validTrace || l.str("session_id") != validSess {
			t.Errorf("log line missing/incorrect IDs: %v", l)
		}
	}
}

func TestMissingHeadersStillWork(t *testing.T) {
	// Health checks and direct calls send no tracing headers at all.
	rr, lines := do(t, fullApp(), "GET", "/health", nil, "")

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	var body responses.HealthResponseDTO
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body.Result == nil || body.Result.Status != "ok" || body.Result.Service != "wallet-service" {
		t.Errorf("unexpected health body: %s", rr.Body.String())
	}

	rid := rr.Header().Get("X-Request-Id")
	if !isValidID(rid) {
		t.Errorf("generated request ID %q is not valid", rid)
	}
	if tid := rr.Header().Get("X-Trace-Id"); tid != rid {
		t.Errorf("trace ID should fall back to request ID: trace=%q request=%q", tid, rid)
	}
	for _, l := range lines {
		if l.str("request_id") != rid {
			t.Errorf("log request_id = %q, want %q", l.str("request_id"), rid)
		}
		if v, ok := l["session_id"]; !ok || v != "" {
			t.Errorf("session_id should be present and empty, got %v (present=%v)", v, ok)
		}
	}
}

func TestTraceProvidedWithoutRequestID(t *testing.T) {
	rr, _ := do(t, fullApp(), "GET", "/health", map[string]string{"X-Trace-Id": validTrace}, "")
	rid := rr.Header().Get("X-Request-Id")
	if !isValidID(rid) || rid == validTrace {
		t.Errorf("request ID should be newly generated, got %q", rid)
	}
	if got := rr.Header().Get("X-Trace-Id"); got != validTrace {
		t.Errorf("trace ID = %q, want %q", got, validTrace)
	}
}

func TestInvalidAndHostileHeadersAreDiscarded(t *testing.T) {
	cases := []struct{ name, value, marker string }{
		{"too short", "abc", ""},
		{"too long", strings.Repeat("a", 65), ""},
		{"spaces", "bad value with spaces", "bad value with spaces"},
		{"crlf cookie injection", "abc12345\r\nSet-Cookie: pwned=1", "pwned"},
		{"lf header injection", "abc12345\nX-Injected: 1", "X-Injected"},
		{"markup", "<script>alert(1)</script>", "alert(1)"},
		{"unicode", "ünïcödé-12345", "ünïcödé"},
		{"punctuation", "a;b'c\"d,e=f/g", "a;b"},
		{"null byte", "abcdefgh\x00ijk", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr, _ := do(t, fullApp(), "GET", "/health", map[string]string{
				"X-Request-Id": tc.value, "X-Trace-Id": tc.value, "X-Session-Id": tc.value,
			}, "")
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rr.Code)
			}
			rid := rr.Header().Get("X-Request-Id")
			if rid == tc.value || !isValidID(rid) {
				t.Errorf("request ID %q was not replaced by a valid generated one", rid)
			}
			if rr.Header().Get("X-Trace-Id") != rid {
				t.Errorf("trace ID should fall back to the new request ID")
			}
			for _, h := range []string{"Set-Cookie", "X-Injected"} {
				if rr.Header().Get(h) != "" {
					t.Errorf("injected response header %s present", h)
				}
			}
			raw := logBuf.String()
			if tc.marker != "" && strings.Contains(raw, tc.marker) {
				t.Errorf("raw invalid value leaked into logs: %s", raw)
			}
			if strings.Contains(raw, `"session_id":"`+tc.value) && tc.value != "" {
				t.Errorf("invalid session ID logged")
			}
		})
	}
}

// Response headers and error bodies on success, error, early response and panic.
func TestResponseHeadersAndErrorBodies(t *testing.T) {
	cases := []struct {
		name, method, path string
		status             int
		errCode            string // "" = success body
		route              string
		totalLines         int // access line, plus the panic line when one is recovered
	}{
		{"success", "GET", "/health", 200, "", "/health", 1},
		{"not found", "GET", "/does-not-exist", 404, "not_found", "unmatched", 1},
		{"early 405 before filters", "BREW", "/health", 405, "method_not_allowed", "unmatched", 1},
		{"panic", "GET", "/__test/panic", 500, "internal_error", "/__test/panic", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr, lines := do(t, fullApp(), tc.method, tc.path,
				map[string]string{"X-Request-Id": validReq, "X-Trace-Id": validTrace}, "")

			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rr.Code, tc.status, rr.Body.String())
			}
			if rr.Header().Get("X-Request-Id") != validReq || rr.Header().Get("X-Trace-Id") != validTrace {
				t.Errorf("tracing headers missing on %s response: %v", tc.name, rr.Header())
			}

			if tc.errCode != "" {
				if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
					t.Errorf("Content-Type = %q, want JSON", ct)
				}
				var body responses.ErrorResponseDTO
				if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
					t.Fatalf("error body is not JSON: %v", err)
				}
				if body.RequestId != validReq {
					t.Errorf("body RequestId = %q, want %q", body.RequestId, validReq)
				}
				if body.ErrorCode != tc.errCode || body.StatusCode != tc.status || body.StatusMessage == "" || body.Result != nil {
					t.Errorf("unexpected error body: %s", rr.Body.String())
				}
			}

			// No duplicate lines from Beego's built-in access/dev logging.
			if len(lines) != tc.totalLines {
				t.Fatalf("got %d log lines, want %d (duplicate built-in access log?):\n%s", len(lines), tc.totalLines, logBuf.String())
			}
			// Exactly one access-log line, with the right status and route.
			access := linesWithMsg(lines, "http_request")
			if len(access) != 1 {
				t.Fatalf("got %d access-log lines, want exactly 1:\n%s", len(access), logBuf.String())
			}
			a := access[0]
			if int(a["status"].(float64)) != tc.status {
				t.Errorf("access log status = %v, want %d", a["status"], tc.status)
			}
			if a.str("route") != tc.route {
				t.Errorf("access log route = %q, want %q", a.str("route"), tc.route)
			}
			for _, k := range []string{"method", "path", "route", "status", "duration_ms", "bytes"} {
				if _, ok := a[k]; !ok {
					t.Errorf("access log missing field %q", k)
				}
			}
			if a["bytes"].(float64) <= 0 {
				t.Errorf("access log bytes = %v, want > 0", a["bytes"])
			}
			// Every line (not just the access line) carries the IDs.
			for _, l := range lines {
				if l.str("request_id") != validReq || l.str("trace_id") != validTrace || l.str("service") != "wallet-service" {
					t.Errorf("line missing IDs/service: %v", l)
				}
			}
		})
	}
}

func TestPanicIsLoggedWithStackButNotReturned(t *testing.T) {
	rr, lines := do(t, fullApp(), "GET", "/__test/panic", map[string]string{"X-Request-Id": validReq}, "")

	body := rr.Body.String()
	for _, leak := range []string{"boom", "kaboom", "goroutine", ".go:", "runtime/debug"} {
		if strings.Contains(body, leak) {
			t.Errorf("client response leaks %q: %s", leak, body)
		}
	}

	p := linesWithMsg(lines, "panic_recovered")
	if len(p) != 1 {
		t.Fatalf("got %d panic_recovered lines, want 1", len(p))
	}
	if p[0].str("level") != "ERROR" || p[0].str("request_id") != validReq {
		t.Errorf("panic line level/request_id wrong: %v", p[0])
	}
	if !strings.Contains(p[0].str("stack"), "goroutine") {
		t.Errorf("panic line has no stack: %v", p[0])
	}
}

// Without the outer middleware (Beego handler alone) the BeforeRouter filter
// and Recover still provide IDs, headers and a request_id in error bodies.
func TestFilterOnlyMode(t *testing.T) {
	rr, _ := do(t, beegoOnly(), "GET", "/health", nil, "")
	rid := rr.Header().Get("X-Request-Id")
	if rr.Code != 200 || !isValidID(rid) || rr.Header().Get("X-Trace-Id") != rid {
		t.Errorf("filter-only success: code=%d headers=%v", rr.Code, rr.Header())
	}

	rr, _ = do(t, beegoOnly(), "GET", "/__test/panic", map[string]string{"X-Request-Id": validReq}, "")
	var body responses.ErrorResponseDTO
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if rr.Code != 500 || body.RequestId != validReq || rr.Header().Get("X-Request-Id") != validReq {
		t.Errorf("filter-only panic: code=%d body=%s headers=%v", rr.Code, rr.Body.String(), rr.Header())
	}
}

func TestAccessLogNeverContainsQueryValuesOrSensitiveRequestData(t *testing.T) {
	secrets := []string{"super-secret-token-123", "cookie-secret-456", "qs-secret-789", "0244000111", "body-secret-000", "apikey-secret-111"}

	for _, method := range []string{"GET", "POST"} {
		rr, lines := do(t, fullApp(), method, "/health?token=qs-secret-789&phone=0244000111",
			map[string]string{
				"Authorization": "Bearer super-secret-token-123",
				"Cookie":        "session=cookie-secret-456",
				"X-Api-Key":     "apikey-secret-111",
				"X-Request-Id":  validReq,
			}, "body-secret-000")
		_ = rr

		raw := logBuf.String()
		for _, s := range secrets {
			if strings.Contains(raw, s) {
				t.Errorf("%s: sensitive value %q found in logs:\n%s", method, s, raw)
			}
		}
		access := linesWithMsg(lines, "http_request")
		if len(access) != 1 {
			t.Fatalf("%s: got %d access lines, want 1", method, len(access))
		}
		if access[0].str("path") != "/health" {
			t.Errorf("%s: path = %q, want /health (no query)", method, access[0].str("path"))
		}
	}
}
