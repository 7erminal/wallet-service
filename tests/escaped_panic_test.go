package test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"wallet_service/middleware"
)

// Panics that escape Beego (Recover never sees them) must still produce
// exactly one access-log line, with the request IDs, and then be re-raised so
// net/http can close the connection.
func TestAccessLogRunsForPanicsThatEscapeBeego(t *testing.T) {
	cases := []struct {
		name      string
		panicWith any
		level     string
	}{
		{"unexpected panic", "escaped", "ERROR"},
		{"deliberate abort", http.ErrAbortHandler, "ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := middleware.AccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				panic(tc.panicWith)
			}))
			logBuf.Reset()
			req := httptest.NewRequest("GET", "/x?token=zzz-secret-query", nil)
			req.Header.Set("X-Request-Id", validReq)
			rr := httptest.NewRecorder()

			var reraised any
			func() {
				defer func() { reraised = recover() }()
				h.ServeHTTP(rr, req)
			}()
			if reraised != tc.panicWith {
				t.Errorf("panic should be re-raised, got %v", reraised)
			}

			lines := parseLines(t, logBuf.String())
			access := linesWithMsg(lines, "http_request")
			if len(lines) != 1 || len(access) != 1 {
				t.Fatalf("want exactly one access line, got %d lines:\n%s", len(lines), logBuf.String())
			}
			a := access[0]
			if int(a["status"].(float64)) != 500 || a.str("level") != tc.level ||
				a.str("request_id") != validReq || a.str("path") != "/x" {
				t.Errorf("access line wrong: %v", a)
			}
			if rr.Header().Get("X-Request-Id") != validReq {
				t.Errorf("response header missing: %v", rr.Header())
			}
			if contains(logBuf.String(), "zzz-secret-query") {
				t.Errorf("query value leaked: %s", logBuf.String())
			}
		})
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
