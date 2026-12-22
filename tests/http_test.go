package test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wallet_service/controllers"
)

// apiResp is a decoded response envelope; Result is kept generic.
type apiResp struct {
	rr   *httptest.ResponseRecorder
	body map[string]any
	logs []logLine
}

func (r apiResp) status() int { return r.rr.Code }

func (r apiResp) result() map[string]any {
	m, _ := r.body["Result"].(map[string]any)
	return m
}

func (r apiResp) str(k string) string { s, _ := r.body[k].(string); return s }

func (r apiResp) resultStr(k string) string { s, _ := r.result()[k].(string); return s }

func (r apiResp) resultNum(k string) float64 { f, _ := r.result()[k].(float64); return f }

func httpSetup(t *testing.T) http.Handler {
	t.Helper()
	controllers.SetService(newSvc(t))
	return fullApp()
}

func call(t *testing.T, h http.Handler, method, path, customer, idem, body string, extra ...string) apiResp {
	t.Helper()
	hdr := map[string]string{}
	if customer != "" {
		hdr["X-Customer-Id"] = customer
	}
	if idem != "" {
		hdr["Idempotency-Key"] = idem
	}
	for i := 0; i+1 < len(extra); i += 2 {
		hdr[extra[i]] = extra[i+1]
	}
	rr, logs := do(t, h, method, path, hdr, body)
	var m map[string]any
	if rr.Body.Len() > 0 {
		if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s %s: response is not JSON: %q", method, path, rr.Body.String())
		}
	}
	return apiResp{rr: rr, body: m, logs: logs}
}

func wantErr(t *testing.T, r apiResp, status int, code string) {
	t.Helper()
	if r.status() != status || r.str("ErrorCode") != code {
		t.Fatalf("want %d/%s, got %d/%s: %s", status, code, r.status(), r.str("ErrorCode"), r.rr.Body.String())
	}
	if r.body["Result"] != nil {
		t.Fatalf("error Result must be null: %s", r.rr.Body.String())
	}
	if r.str("RequestId") == "" || r.str("RequestId") != r.rr.Header().Get("X-Request-Id") {
		t.Fatalf("RequestId %q must equal X-Request-Id %q", r.str("RequestId"), r.rr.Header().Get("X-Request-Id"))
	}
}

func TestHTTPRequiresCaller(t *testing.T) {
	h := httpSetup(t)
	wantErr(t, call(t, h, "GET", "/v1/wallets", "", "", ""), 401, "unauthenticated")
	wantErr(t, call(t, h, "GET", "/v1/wallets", "bad id with spaces", "", ""), 401, "unauthenticated")
	wantErr(t, call(t, h, "GET", "/v1/wallets", "x\"; DROP TABLE wallets;--", "", ""), 401, "unauthenticated")
	// Health stays open.
	if r := call(t, h, "GET", "/health", "", "", ""); r.status() != 200 {
		t.Fatalf("health: %d", r.status())
	}
	// Unknown route and wrong method give JSON in the standard shape (still behind the gateway rule).
	wantErr(t, call(t, h, "GET", "/v1/nope", "alice", "", ""), 404, "not_found")
	// Beego answers an unregistered method on a /v1 route with 404; either way the body is the standard error shape.
	if r := call(t, h, "PUT", "/v1/wallets", "alice", "", ""); r.status() < 400 || r.str("ErrorCode") == "" || r.str("RequestId") == "" {
		t.Fatalf("wrong method: %d %s", r.status(), r.rr.Body.String())
	}
	wantErr(t, call(t, h, "BREW", "/health", "", "", ""), 405, "method_not_allowed")
}

func TestHTTPEndToEnd(t *testing.T) {
	h := httpSetup(t)
	const alice = "alice-1"

	// Create wallet.
	r := call(t, h, "POST", "/v1/wallets", alice, "", `{"Name":"My money","Currency":"GHS"}`)
	if r.status() != 201 || r.resultStr("Kind") != "personal" || r.resultStr("MyRole") != "owner" {
		t.Fatalf("create wallet: %d %s", r.status(), r.rr.Body.String())
	}
	wid := r.resultStr("Id")
	base := "/v1/wallets/" + wid

	// Pocket + rule.
	r = call(t, h, "POST", base+"/pockets", alice, "", `{"Name":"Savings","Color":"#00AA88","Purpose":"Rainy day"}`)
	if r.status() != 201 {
		t.Fatalf("create pocket: %d %s", r.status(), r.rr.Body.String())
	}
	pid := r.resultStr("Id")
	r = call(t, h, "PUT", base+"/allocation-rule", alice, "",
		`{"Mode":"percentage","Items":[{"PocketId":"`+pid+`","Priority":1,"PercentBp":2500}]}`)
	if r.status() != 200 || r.resultNum("Version") != 1 {
		t.Fatalf("put rule: %d %s", r.status(), r.rr.Body.String())
	}
	if r.rr.Header().Get("ETag") != `"1"` {
		t.Fatalf("ETag=%q", r.rr.Header().Get("ETag"))
	}
	r = call(t, h, "POST", base+"/allocation-rule/preview", alice, "", `{"AmountMinor":1000}`)
	if r.status() != 200 || r.resultNum("MainMinor") != 750 {
		t.Fatalf("preview: %d %s", r.status(), r.rr.Body.String())
	}

	// Deposit: needs a key, returns the transaction with postings, and replays.
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "", `{"AmountMinor":1000}`), 400, "idempotency_key_required")
	r = call(t, h, "POST", base+"/deposits", alice, "dep-key-0001", `{"AmountMinor":1000,"Description":"Salary"}`)
	if r.status() != 201 || r.resultStr("Type") != "deposit" || r.str("StatusMessage") == "" {
		t.Fatalf("deposit: %d %s", r.status(), r.rr.Body.String())
	}
	if posts, _ := r.result()["Postings"].([]any); len(posts) != 3 {
		t.Fatalf("postings: %s", r.rr.Body.String())
	}
	txID := r.resultStr("Id")
	if r.rr.Header().Get("Idempotent-Replayed") != "" {
		t.Fatal("first call is not a replay")
	}
	again := call(t, h, "POST", base+"/deposits", alice, "dep-key-0001", `{"AmountMinor":1000,"Description":"Salary"}`)
	if again.status() != 201 || again.resultStr("Id") != txID || again.rr.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d replayed=%q %s", again.status(), again.rr.Header().Get("Idempotent-Replayed"), again.rr.Body.String())
	}
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "dep-key-0001", `{"AmountMinor":999}`), 422, "idempotency_key_reused")

	// Balances.
	r = call(t, h, "GET", base, alice, "", "")
	if r.status() != 200 || r.resultNum("MainBalanceMinor") != 750 || r.resultNum("TotalBalanceMinor") != 1000 {
		t.Fatalf("get wallet: %d %s", r.status(), r.rr.Body.String())
	}

	// Transfer, withdrawal and their errors.
	r = call(t, h, "POST", base+"/transfers", alice, "xfer-key-001", `{"AmountMinor":100,"From":"main","To":"`+pid+`"}`)
	if r.status() != 201 {
		t.Fatalf("transfer: %d %s", r.status(), r.rr.Body.String())
	}
	wantErr(t, call(t, h, "POST", base+"/withdrawals", alice, "wd-key-0001", `{"AmountMinor":99999}`), 422, "insufficient_funds")
	wantErr(t, call(t, h, "POST", base+"/withdrawals", alice, "wd-key-0002", `{"AmountMinor":-5}`), 422, "invalid_amount")
	wantErr(t, call(t, h, "POST", base+"/transfers", alice, "xfer-key-002", `{"AmountMinor":5,"From":"main","To":"main"}`), 422, "same_account")
	r = call(t, h, "POST", base+"/withdrawals", alice, "wd-key-0003", `{"AmountMinor":50}`)
	if r.status() != 201 {
		t.Fatalf("withdraw: %d %s", r.status(), r.rr.Body.String())
	}

	// History: newest first, paged, detail view.
	r = call(t, h, "GET", base+"/transactions?limit=2", alice, "", "")
	items, _ := r.body["Result"].([]any)
	if r.status() != 200 || len(items) != 2 || r.str("NextCursor") == "" {
		t.Fatalf("history page 1: %d %s", r.status(), r.rr.Body.String())
	}
	r2 := call(t, h, "GET", base+"/transactions?limit=2&cursor="+r.str("NextCursor"), alice, "", "")
	items2, _ := r2.body["Result"].([]any)
	if len(items2) != 1 || r2.str("NextCursor") != "" {
		t.Fatalf("history page 2: %s", r2.rr.Body.String())
	}
	if g := call(t, h, "GET", base+"/transactions/"+txID, alice, "", ""); g.status() != 200 || g.resultStr("Id") != txID {
		t.Fatalf("detail: %d", g.status())
	}
	wantErr(t, call(t, h, "GET", base+"/transactions?limit=abc", alice, "", ""), 422, "validation_failed")
	wantErr(t, call(t, h, "GET", base+"/transactions?from=yesterday", alice, "", ""), 422, "validation_failed")
	wantErr(t, call(t, h, "GET", base+"/transactions?cursor=zzz", alice, "", ""), 422, "validation_failed")

	// Optimistic concurrency on edits.
	wantErr(t, call(t, h, "PATCH", base, alice, "", `{"Name":"Renamed"}`, "If-Match", `"99"`), 412, "precondition_failed")
	wantErr(t, call(t, h, "PATCH", base, alice, "", `{"Name":"Renamed"}`, "If-Match", `abc`), 400, "invalid_request")
	r = call(t, h, "GET", base, alice, "", "")
	etag := r.rr.Header().Get("ETag")
	if r = call(t, h, "PATCH", base, alice, "", `{"Name":"Renamed"}`, "If-Match", etag); r.status() != 200 || r.resultStr("Name") != "Renamed" {
		t.Fatalf("patch: %d %s", r.status(), r.rr.Body.String())
	}

	// Input handling.
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "dep-key-0009", `{"AmountMinor":5,"Surprise":1}`), 400, "invalid_request")
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "dep-key-0010", `{not json`), 400, "invalid_request")
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "dep-key-0011", ``), 400, "invalid_request")
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "dep-key-0012", `{"AmountMinor":5}{"AmountMinor":6}`), 400, "invalid_request")
	wantErr(t, call(t, h, "POST", base+"/deposits", alice, "dep-key-0013", `{"AmountMinor":5,"Description":"`+strings.Repeat("x", 70000)+`"}`), 413, "payload_too_large")
	wantErr(t, call(t, h, "POST", "/v1/wallets", alice, "", `{"Name":"","Currency":"GHS"}`), 422, "validation_failed")
	wantErr(t, call(t, h, "POST", "/v1/wallets", alice, "", `{"Name":"x","Currency":"XXX"}`), 422, "unsupported_currency")

	// Privacy: other customers and junk IDs both see 404, same as a missing wallet.
	wantErr(t, call(t, h, "GET", base, "mallory", "", ""), 404, "wallet_not_found")
	wantErr(t, call(t, h, "POST", base+"/deposits", "mallory", "dep-key-0020", `{"AmountMinor":5}`), 404, "wallet_not_found")
	wantErr(t, call(t, h, "GET", "/v1/wallets/not-a-uuid", alice, "", ""), 404, "wallet_not_found")
	wantErr(t, call(t, h, "GET", base+"/pockets/zzz", alice, "", ""), 404, "pocket_not_found")

	// Archive pocket then wallet.
	r = call(t, h, "POST", base+"/pockets/"+pid+"/archive", alice, "", `{}`)
	wantErr(t, r, 409, "pocket_in_active_rule")
	assertLedgerSound(t, controllersSvc(t))
}

func TestHTTPSharedWalletFlow(t *testing.T) {
	h := httpSetup(t)
	r := call(t, h, "POST", "/v1/wallets", "owner-1", "", `{"Name":"Family","Currency":"GHS","Kind":"shared"}`)
	wid := r.resultStr("Id")
	base := "/v1/wallets/" + wid

	r = call(t, h, "POST", base+"/invitations", "owner-1", "", `{"InviteeCustomerId":"viewer-1","Role":"viewer"}`)
	if r.status() != 201 {
		t.Fatalf("invite: %d %s", r.status(), r.rr.Body.String())
	}
	inv := r.resultStr("Id")
	wantErr(t, call(t, h, "POST", base+"/invitations", "owner-1", "", `{"InviteeCustomerId":"x","Role":"owner"}`), 422, "validation_failed")

	r = call(t, h, "GET", "/v1/invitations", "viewer-1", "", "")
	if l, _ := r.body["Result"].([]any); r.status() != 200 || len(l) != 1 {
		t.Fatalf("my invitations: %s", r.rr.Body.String())
	}
	wantErr(t, call(t, h, "POST", "/v1/invitations/"+inv+"/accept", "someone-else", "", ""), 404, "invitation_not_found")
	if r = call(t, h, "POST", "/v1/invitations/"+inv+"/accept", "viewer-1", "", ""); r.status() != 200 || r.resultStr("Role") != "viewer" {
		t.Fatalf("accept: %d %s", r.status(), r.rr.Body.String())
	}
	// A viewer can read but not move money; the error says so in the standard shape.
	if r = call(t, h, "GET", base, "viewer-1", "", ""); r.status() != 200 || r.resultStr("MyRole") != "viewer" {
		t.Fatalf("viewer get: %d", r.status())
	}
	wantErr(t, call(t, h, "POST", base+"/deposits", "viewer-1", "dep-key-0001", `{"AmountMinor":5}`), 403, "forbidden")
	if r = call(t, h, "GET", base+"/members", "owner-1", "", ""); r.status() != 200 {
		t.Fatalf("members: %d", r.status())
	}
	if r = call(t, h, "PATCH", base+"/members/viewer-1", "owner-1", "", `{"Role":"contributor"}`); r.status() != 200 || r.resultStr("Role") != "contributor" {
		t.Fatalf("role: %d %s", r.status(), r.rr.Body.String())
	}
	if r = call(t, h, "POST", base+"/deposits", "viewer-1", "dep-key-0002", `{"AmountMinor":5}`); r.status() != 201 {
		t.Fatalf("contributor deposit: %d %s", r.status(), r.rr.Body.String())
	}
	if r = call(t, h, "DELETE", base+"/members/viewer-1", "viewer-1", "", ""); r.status() != 200 {
		t.Fatalf("leave: %d %s", r.status(), r.rr.Body.String())
	}
	wantErr(t, call(t, h, "GET", base, "viewer-1", "", ""), 404, "wallet_not_found")
	wantErr(t, call(t, h, "DELETE", base+"/members/owner-1", "owner-1", "", ""), 409, "owner_cannot_leave")
}

func TestHTTPFundingSources(t *testing.T) {
	h := httpSetup(t)
	r := call(t, h, "POST", "/v1/funding-sources", "alice-1", "", `{"Kind":"card","Label":"Visa","Provider":"Visa","Last4":"4242"}`)
	if r.status() != 201 {
		t.Fatalf("create: %d %s", r.status(), r.rr.Body.String())
	}
	id := r.resultStr("Id")
	wantErr(t, call(t, h, "POST", "/v1/funding-sources", "alice-1", "", `{"Kind":"card","Label":"Visa","Provider":"Visa","Last4":"4111111111111111"}`), 422, "validation_failed")
	if r = call(t, h, "GET", "/v1/funding-sources", "alice-1", "", ""); r.status() != 200 {
		t.Fatal(r.rr.Body.String())
	}
	if r = call(t, h, "DELETE", "/v1/funding-sources/"+id, "alice-1", "", ""); r.status() != 200 {
		t.Fatal(r.rr.Body.String())
	}
	wantErr(t, call(t, h, "DELETE", "/v1/funding-sources/"+id, "alice-1", "", ""), 404, "funding_source_not_found")
}

// The logs must let us troubleshoot a request without exposing who or what.
func TestHTTPLogsAreSafeAndCorrelated(t *testing.T) {
	h := httpSetup(t)
	const alice = "alice-secret-id"
	r := call(t, h, "POST", "/v1/wallets", alice, "", `{"Name":"Private holiday fund","Currency":"GHS"}`)
	wid := r.resultStr("Id")
	hdr := []string{"X-Trace-Id", "trace-abcdef123456", "X-Session-Id", "session-abcdef123456"}
	r = call(t, h, "POST", "/v1/wallets/"+wid+"/deposits", alice, "dep-key-logs1", `{"AmountMinor":4242,"Description":"very private note"}`, hdr...)
	if r.status() != 201 {
		t.Fatalf("deposit: %s", r.rr.Body.String())
	}
	if len(r.logs) == 0 {
		t.Fatal("expected log lines")
	}
	raw := logBuf.String()
	for _, secret := range []string{alice, "Private holiday fund", "very private note", "dep-key-logs1"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("log output leaks %q:\n%s", secret, raw)
		}
	}
	for _, l := range r.logs {
		if l.str("trace_id") != "trace-abcdef123456" || l.str("request_id") != r.rr.Header().Get("X-Request-Id") || l.str("session_id") != "session-abcdef123456" {
			t.Fatalf("log line missing correlation IDs: %v", l)
		}
	}
	if len(linesWithMsg(r.logs, "deposit_posted")) != 1 || len(linesWithMsg(r.logs, "http_request")) != 1 {
		t.Fatalf("expected one deposit_posted and one access-log line: %s", raw)
	}
	// A rejected request logs the reason code but not the message.
	r = call(t, h, "POST", "/v1/wallets/"+wid+"/withdrawals", alice, "wd-key-logs1", `{"AmountMinor":999999}`)
	rej := linesWithMsg(r.logs, "withdrawal_rejected")
	if len(rej) != 1 || rej[0].str("reason") != "insufficient_funds" {
		t.Fatalf("rejection log: %s", logBuf.String())
	}
}

func TestHTTPUnexpectedErrorIs500WithoutLeaks(t *testing.T) {
	h := httpSetup(t)
	const alice = "alice-1"
	r := call(t, h, "POST", "/v1/wallets", alice, "", `{"Name":"W","Currency":"GHS"}`)
	wid := r.resultStr("Id")
	// Break the database under the service: the client must get a generic 500.
	if _, err := admin.Exec(`ALTER TABLE pockets RENAME TO pockets_gone`); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(`ALTER TABLE pockets_gone RENAME TO pockets`)
	r = call(t, h, "GET", "/v1/wallets/"+wid+"/pockets", alice, "", "")
	wantErr(t, r, 500, "internal_error")
	if strings.Contains(r.rr.Body.String(), "pockets") || strings.Contains(r.rr.Body.String(), "relation") {
		t.Fatalf("500 body leaks internals: %s", r.rr.Body.String())
	}
	if strings.Contains(logBuf.String(), alice) {
		t.Fatalf("logs must not contain the customer ID: %s", logBuf.String())
	}
	errs := linesWithMsg(r.logs, "unexpected_error")
	if len(errs) != 1 || errs[0].str("pg_code") != "42P01" {
		t.Fatalf("expected one unexpected_error with pg_code 42P01: %s", logBuf.String())
	}
}
