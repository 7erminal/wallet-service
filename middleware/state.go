// Package middleware wires request tracing, access logging and panic recovery
// into Beego. Call Register once at startup and wrap the server with
// AccessLog (see main.go).
package middleware

import (
	"context"
	"encoding/json"
	"net/http"

	"wallet_service/structs/responses"
)

type stateKey struct{}

// requestState is shared between the outer AccessLog middleware and the
// Beego filters running inside it. A request is handled by one goroutine from
// start to finish, so no locking is needed.
type requestState struct {
	route string // matched route pattern, e.g. "/v1/wallets/:id"
}

func withState(ctx context.Context, st *requestState) context.Context {
	return context.WithValue(ctx, stateKey{}, st)
}

func stateFrom(ctx context.Context) *requestState {
	st, _ := ctx.Value(stateKey{}).(*requestState)
	return st
}

// writeJSONError writes the standard error body without going through a
// controller (used for panics and Beego-generated 404/405 responses).
func writeJSONError(w http.ResponseWriter, status int, code, message, requestID string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(responses.NewErrorResponse(status, code, message, requestID))
}
