package test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	_ "wallet_service/routers" // registers GET /health

	"github.com/beego/beego/v2/server/web"

	"wallet_service/middleware"
	"wallet_service/observability"
)

// syncBuffer collects the JSON log output of the whole process.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *syncBuffer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b.Reset()
}

type logLine map[string]any

func (l logLine) str(k string) string { s, _ := l[k].(string); return s }

var logBuf = &syncBuffer{}

// panicController exists only for tests: it lets us exercise panic recovery
// through the real router.
type panicController struct{ web.Controller }

func (c *panicController) Get() { panic("boom: kaboom-detail") }

func TestMain(m *testing.M) {
	observability.Setup("wallet-service", "debug", logBuf)
	middleware.Register()
	web.Router("/__test/panic", &panicController{}, "get:Get")
	os.Exit(m.Run())
}

// fullApp is how main.go runs the service: AccessLog around Beego.
func fullApp() http.Handler { return middleware.AccessLog(web.BeeApp.Handlers) }

// beegoOnly is Beego without the outer middleware (filter-only mode).
func beegoOnly() http.Handler { return web.BeeApp.Handlers }

// do sends one request and returns the response plus the log lines written
// while handling it. Every log line must be valid JSON.
func do(t *testing.T, h http.Handler, method, target string, hdr map[string]string, body string) (*httptest.ResponseRecorder, []logLine) {
	t.Helper()
	logBuf.Reset()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	for k, v := range hdr {
		req.Header[http.CanonicalHeaderKey(k)] = []string{v} // bypass Set so hostile values reach the service
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr, parseLines(t, logBuf.String())
}

func parseLines(t *testing.T, raw string) []logLine {
	t.Helper()
	var out []logLine
	for _, ln := range strings.Split(strings.TrimSpace(raw), "\n") {
		if ln == "" {
			continue
		}
		var l logLine
		if err := json.Unmarshal([]byte(ln), &l); err != nil {
			t.Fatalf("log line is not JSON: %q (%v)", ln, err)
		}
		out = append(out, l)
	}
	return out
}

func linesWithMsg(lines []logLine, msg string) []logLine {
	var out []logLine
	for _, l := range lines {
		if l.str("msg") == msg {
			out = append(out, l)
		}
	}
	return out
}

func isValidID(s string) bool { _, ok := observability.SanitizeID(s); return ok }
