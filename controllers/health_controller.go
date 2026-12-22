package controllers

import (
	"net/http"

	"wallet_service/observability"
	"wallet_service/structs/responses"
)

// HealthController answers load-balancer and gateway health checks. It needs
// no tracing headers, no authentication and no database.
type HealthController struct {
	BaseController
}

// Get handles GET /health.
func (c *HealthController) Get() {
	c.respondJSON(http.StatusOK, responses.HealthResponseDTO{
		StatusCode:    http.StatusOK,
		Result:        &responses.Health{Service: observability.ServiceName(), Status: "ok"},
		StatusMessage: "OK",
	})
}
