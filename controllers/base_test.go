package controllers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beego/beego/v2/server/web"

	"wallet_service/middleware"
	"wallet_service/observability"
	"wallet_service/structs/responses"
)

type errController struct{ BaseController }

func (c *errController) Get() {
	c.respondError(http.StatusBadRequest, "invalid_amount", "amount must be positive")
}

type serverErrController struct{ BaseController }

func (c *serverErrController) Get() {
	c.respondError(http.StatusInternalServerError, "ledger_unavailable", "please retry")
}

func TestRespondError(t *testing.T) {
	var buf bytes.Buffer
	observability.Setup("wallet-service", "debug", &buf)
	middleware.Register()
	web.Router("/__test/err", &errController{}, "get:Get")
	web.Router("/__test/err500", &serverErrController{}, "get:Get")
	h := middleware.AccessLog(web.BeeApp.Handlers)

	cases := []struct {
		path      string
		status    int
		code, msg string
		level     string
	}{
		{"/__test/err?amount=-5", 400, "invalid_amount", "amount must be positive", "WARN"},
		{"/__test/err500", 500, "ledger_unavailable", "please retry", "ERROR"},
	}
	for _, tc := range cases {
		buf.Reset()
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("X-Request-Id", "req-1234567890")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)

		if rr.Code != tc.status {
			t.Fatalf("%s: status = %d, want %d", tc.path, rr.Code, tc.status)
		}
		var body responses.ErrorResponseDTO
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: body is not JSON: %v", tc.path, err)
		}
		if body.StatusCode != tc.status || body.ErrorCode != tc.code || body.StatusMessage != tc.msg ||
			body.RequestId != "req-1234567890" || body.Result != nil {
			t.Errorf("%s: unexpected body %s", tc.path, rr.Body.String())
		}
		if rr.Header().Get("X-Request-Id") != body.RequestId {
			t.Errorf("%s: header and body request IDs differ", tc.path)
		}

		// The failure is logged with its code and request ID, but not the
		// message text or the query string.
		var failed map[string]any
		for _, ln := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			var l map[string]any
			if err := json.Unmarshal([]byte(ln), &l); err != nil {
				t.Fatalf("log line is not JSON: %q", ln)
			}
			if l["msg"] == "request_failed" {
				failed = l
			}
		}
		if failed == nil || failed["error_code"] != tc.code || failed["request_id"] != "req-1234567890" ||
			failed["level"] != tc.level || int(failed["status"].(float64)) != tc.status {
			t.Errorf("%s: request_failed log line wrong: %v", tc.path, failed)
		}
		if strings.Contains(buf.String(), tc.msg) || strings.Contains(buf.String(), "amount=-5") {
			t.Errorf("%s: message text or query leaked into logs: %s", tc.path, buf.String())
		}
	}
}
