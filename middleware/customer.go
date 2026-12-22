package middleware

import (
	"context"
	"net/http"

	beectx "github.com/beego/beego/v2/server/web/context"

	"wallet_service/domain"
)

// HeaderCustomerID is set by the API gateway after it has authenticated the
// caller. wallet-service TRUSTS it, so the service must only be reachable
// through the gateway (network policy / private subnet), and the gateway must
// strip any X-Customer-Id the client sends and replace it with the verified one.
const HeaderCustomerID = "X-Customer-Id"

type customerKey struct{}

// CustomerIDFrom returns the authenticated customer ID, or "" when none.
func CustomerIDFrom(ctx context.Context) string {
	s, _ := ctx.Value(customerKey{}).(string)
	return s
}

// WithCustomerID attaches a customer ID to ctx (used by tests and the filter).
func WithCustomerID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, customerKey{}, id)
}

// CustomerFilter is a BeforeRouter filter for /v1/*. It rejects requests
// without a valid caller identity (401) and otherwise stores the ID in the
// request context. The ID is never logged: logs identify requests by their
// trace/request IDs.
func CustomerFilter(c *beectx.Context) {
	id := c.Request.Header.Get(HeaderCustomerID)
	if !domain.IsValidCustomerID(id) {
		writeJSONError(c.ResponseWriter, http.StatusUnauthorized, domain.ErrUnauthenticated.Code,
			domain.ErrUnauthenticated.Message, requestIDFor(c.ResponseWriter, c.Request))
		return
	}
	c.Request = c.Request.WithContext(WithCustomerID(c.Request.Context(), id))
}
