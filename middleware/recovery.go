package middleware

import (
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/beego/beego/v2/server/web"
	"github.com/beego/beego/v2/server/web/context"

	"wallet_service/observability"
)

// Recover replaces Beego's default panic handler (web.BConfig.RecoverFunc).
// It logs the panic with the request IDs and a stack trace, then returns a
// generic 500 in the standard error shape. The stack never reaches the client.
//
// It must be used as the deferred function itself, because it calls recover().
func Recover(ctx *context.Context, _ *web.Config) {
	rv := recover()
	if rv == nil {
		return
	}
	if rv == web.ErrAbort { // controller called StopRun(); not an error
		return
	}
	if rv == http.ErrAbortHandler { // net/http's deliberate abort signal
		panic(rv)
	}

	reqCtx := ctx.Request.Context()
	ids, ok := observability.IDsFrom(reqCtx)
	if !ok { // neither AccessLog nor TraceFilter ran
		ids = observability.FromHeaders(ctx.Request.Header)
		reqCtx = observability.WithIDs(reqCtx, ids)
	}

	route, _ := ctx.Input.GetData("RouterPattern").(string)
	observability.Error(reqCtx, "panic_recovered",
		"method", ctx.Request.Method,
		"path", ctx.Request.URL.Path,
		"route", route,
		"panic", fmt.Sprint(rv),
		"stack", string(debug.Stack()),
	)

	if ctx.ResponseWriter.Started {
		return // headers already sent; nothing more can be written
	}
	ids.SetResponseHeaders(ctx.ResponseWriter.Header())
	writeJSONError(ctx.ResponseWriter, http.StatusInternalServerError,
		"internal_error", "internal server error", ids.RequestID)
}
