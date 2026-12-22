package test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/beego/beego/v2/core/logs"

	"wallet_service/observability"
)

// ---- ID handling ----------------------------------------------------------

func TestSanitizeID(t *testing.T) {
	ok := []string{"abcdefgh", "ABCDEFGH", "a-b_c-d_1234", strings.Repeat("x", 64)}
	bad := []string{"", "short", strings.Repeat("x", 65), "has space 1234", "semi;colon123", "new\nline1234", "tab\t12345678", "emoji-😀-12345"}
	for _, v := range ok {
		if got, valid := observability.SanitizeID(v); !valid || got != v {
			t.Errorf("SanitizeID(%q) = %q, %v; want valid", v, got, valid)
		}
	}
	for _, v := range bad {
		if got, valid := observability.SanitizeID(v); valid || got != "" {
			t.Errorf("SanitizeID(%q) = %q, %v; want rejected with empty value", v, got, valid)
		}
	}
}

func TestNewIDsFallbacks(t *testing.T) {
	ids := observability.NewIDs("", "", "")
	if !isValidID(ids.RequestID) || ids.TraceID != ids.RequestID || ids.SessionID != "" {
		t.Errorf("all missing: %+v", ids)
	}
	ids = observability.NewIDs(validSess, "bad", validReq)
	if ids.SessionID != validSess || ids.RequestID != validReq || ids.TraceID != validReq {
		t.Errorf("invalid trace should fall back to request: %+v", ids)
	}
}

// ---- Queue / background job metadata --------------------------------------

func TestCarrierRoundTripAndSanitizing(t *testing.T) {
	in := observability.IDs{SessionID: validSess, TraceID: validTrace, RequestID: validReq}
	out := observability.FromMap(in.ToMap())
	if out != in {
		t.Errorf("round trip: got %+v, want %+v", out, in)
	}

	// Metadata is outside data: hostile values are discarded again.
	hostile := observability.FromMap(map[string]string{
		"request_id": "bad id\r\nX: y", "trace_id": "<x>", "session_id": "nope",
	})
	if !isValidID(hostile.RequestID) || hostile.TraceID != hostile.RequestID || hostile.SessionID != "" {
		t.Errorf("hostile carrier not sanitized: %+v", hostile)
	}

	// Scheduler-created work has no IDs: a fresh request ID is generated.
	if fresh := observability.FromMap(nil); !isValidID(fresh.RequestID) {
		t.Errorf("missing carrier should generate an ID: %+v", fresh)
	}
}

func TestConsumerContextRestoresIDsInLogs(t *testing.T) {
	logBuf.Reset()
	ctx := observability.ContextFromMap(context.Background(), observability.IDs{
		SessionID: validSess, TraceID: validTrace, RequestID: validReq,
	}.ToMap())
	observability.Info(ctx, "outbox_event_handled", "event_type", "wallet.deposit.posted")

	l := parseLines(t, logBuf.String())
	if len(l) != 1 || l[0].str("request_id") != validReq || l[0].str("trace_id") != validTrace ||
		l[0].str("session_id") != validSess || l[0].str("service") != "wallet-service" {
		t.Errorf("consumer log line wrong: %v", l)
	}
}

// ---- Outbound calls --------------------------------------------------------

func TestOutboundCallsForwardTheSameIDs(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer srv.Close()
	client := observability.NewHTTPClient(2 * time.Second)

	ctx := observability.WithIDs(context.Background(),
		observability.IDs{SessionID: validSess, TraceID: validTrace, RequestID: validReq})
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/customers/42?lookup=secret-lookup-value", nil)
	logBuf.Reset()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	for h, want := range map[string]string{"X-Request-Id": validReq, "X-Trace-Id": validTrace, "X-Session-Id": validSess} {
		if got.Get(h) != want {
			t.Errorf("outbound %s = %q, want %q (must be forwarded unchanged)", h, got.Get(h), want)
		}
	}
	if req.Header.Get("X-Request-Id") != "" {
		t.Error("the caller's request was mutated")
	}
	if strings.Contains(logBuf.String(), "secret-lookup-value") {
		t.Errorf("outbound log leaked a query value: %s", logBuf.String())
	}
	out := linesWithMsg(parseLines(t, logBuf.String()), "outbound_request")
	if len(out) != 1 || out[0].str("request_id") != validReq || out[0].str("path") != "/customers/42" {
		t.Errorf("outbound log line wrong: %v", out)
	}
}

func TestOutboundWithoutIDsAddsNothingAndEmptySessionIsOmitted(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer srv.Close()
	client := observability.NewHTTPClient(2 * time.Second)

	resp, err := client.Get(srv.URL) // no IDs in context
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, h := range []string{"X-Request-Id", "X-Trace-Id", "X-Session-Id"} {
		if got.Get(h) != "" {
			t.Errorf("%s was generated for a context-less call: %q", h, got.Get(h))
		}
	}

	ctx := observability.WithIDs(context.Background(), observability.IDs{TraceID: validTrace, RequestID: validReq})
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.Get("X-Session-Id") != "" || got.Get("X-Request-Id") != validReq {
		t.Errorf("headers = %v", got)
	}
}

func TestOutboundFailureIsLoggedWithoutQueryValues(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL + "/x?token=outbound-secret-999"
	srv.Close() // connection will be refused

	ctx := observability.WithIDs(context.Background(), observability.IDs{TraceID: validTrace, RequestID: validReq})
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	logBuf.Reset()
	if resp, err := observability.NewHTTPClient(time.Second).Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("expected a connection error")
	}

	raw := logBuf.String()
	if strings.Contains(raw, "outbound-secret-999") {
		t.Errorf("failure log leaked a query value: %s", raw)
	}
	failed := linesWithMsg(parseLines(t, raw), "outbound_request_failed")
	if len(failed) != 1 || failed[0].str("level") != "WARN" || failed[0].str("request_id") != validReq {
		t.Errorf("failure log wrong: %v", failed)
	}
}

// ---- Logger behaviour ------------------------------------------------------

func TestSensitiveAttributesAreRedacted(t *testing.T) {
	logBuf.Reset()
	observability.Info(context.Background(), "probe",
		"authorization", "Bearer abc-secret", "Password", "pw-secret", "cookie", "c-secret",
		"sqlconn", "root:dbpass@tcp(x)/db", "wallet_id", "w-1")
	raw := logBuf.String()
	for _, s := range []string{"abc-secret", "pw-secret", "c-secret", "dbpass"} {
		if strings.Contains(raw, s) {
			t.Errorf("%q was not redacted: %s", s, raw)
		}
	}
	if !strings.Contains(raw, "[REDACTED]") || !strings.Contains(raw, `"wallet_id":"w-1"`) {
		t.Errorf("expected redaction marker and untouched business ID: %s", raw)
	}
}

func TestParseLevelAndLevelFiltering(t *testing.T) {
	for in, want := range map[string]slog.Level{
		"debug": slog.LevelDebug, "INFO": slog.LevelInfo, " warn ": slog.LevelWarn,
		"warning": slog.LevelWarn, "error": slog.LevelError, "": slog.LevelInfo, "nonsense": slog.LevelInfo,
	} {
		if got := observability.ParseLevel(in); got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}

	// Setup at "warn" drops info; restore the shared test logger afterwards.
	var warnBuf syncBuffer
	observability.Setup("wallet-service", "warn", &warnBuf)
	defer observability.Setup("wallet-service", "debug", logBuf)
	observability.Info(context.Background(), "dropped")
	observability.Warn(context.Background(), "kept")
	if strings.Contains(warnBuf.String(), "dropped") || !strings.Contains(warnBuf.String(), "kept") {
		t.Errorf("level filtering wrong: %s", warnBuf.String())
	}
}

// Beego's own log calls go through the same JSON stream, and its per-request
// dev debug line is silenced.
func TestBeegoLogsAreBridgedAndDebugIsSilenced(t *testing.T) {
	logBuf.Reset()
	logs.Info("hello %s", "world")
	logs.Debug("dev-access-line")
	_ = io.Discard

	lines := parseLines(t, logBuf.String())
	if strings.Contains(logBuf.String(), "dev-access-line") {
		t.Error("beego debug output should be suppressed")
	}
	if len(lines) != 1 || lines[0].str("msg") != "hello world" ||
		lines[0].str("source") != "beego" || lines[0].str("service") != "wallet-service" {
		t.Errorf("bridged beego line wrong: %v", lines)
	}
}
