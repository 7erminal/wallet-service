package controllers

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/beego/beego/v2/server/web"

	"wallet_service/observability"
	"wallet_service/structs/responses"
)

// BaseController is embedded by every controller. It provides the request
// context (carrying the trace IDs) and the standard JSON/error responses.
type BaseController struct {
	web.Controller
}

// ctx returns the request's context. Pass it to every service, repository,
// DB (QueryRowContext, DoTxWithCtx, ...) and outbound call so cancellation,
// logging IDs and ID forwarding all work.
func (c *BaseController) ctx() context.Context {
	return c.Ctx.Request.Context()
}

// requestID returns the current request ID, falling back to the response
// header and finally generating one, so error bodies always have one.
func (c *BaseController) requestID() string {
	if id := observability.RequestIDFrom(c.ctx()); id != "" {
		return id
	}
	h := c.Ctx.ResponseWriter.Header()
	if id := h.Get(observability.HeaderRequestID); id != "" {
		return id
	}
	ids := observability.FromHeaders(c.Ctx.Request.Header)
	ids.SetResponseHeaders(h)
	return ids.RequestID
}

// respondJSON writes status and body as JSON.
func (c *BaseController) respondJSON(status int, body any) {
	c.Ctx.Output.SetStatus(status)
	c.Data["json"] = body
	if err := c.ServeJSON(); err != nil {
		observability.Error(c.ctx(), "serve_json_failed", "status", status, "error", err.Error())
	}
}

// respondError writes the standard error body (always including request_id)
// and logs the failure with its code. Call it and then return from the
// controller method. Only the status and code are logged, never the message
// text (which may be built from user input).
func (c *BaseController) respondError(status int, code, message string) {
	level := slog.LevelWarn
	if status >= http.StatusInternalServerError {
		level = slog.LevelError
	}
	observability.Log(c.ctx(), level, "request_failed", "status", status, "error_code", code)
	c.respondJSON(status, responses.NewErrorResponse(status, code, message, c.requestID()))
}
