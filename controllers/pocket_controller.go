package controllers

import (
	"net/http"

	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// PocketController handles /v1/wallets/:walletId/pockets.
type PocketController struct {
	BaseController
}

// Create handles POST /v1/wallets/:walletId/pockets.
func (c *PocketController) Create() {
	var req requests.CreatePocketRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	p, err := service().CreatePocket(c.ctx(), c.customer(), c.pathParam(":walletId"), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusCreated, responses.PocketWithBalanceResponseDTO{StatusCode: http.StatusCreated, Result: p, StatusMessage: "Pocket created"})
}

// List handles GET /v1/wallets/:walletId/pockets[?include_archived=true].
func (c *PocketController) List() {
	list, err := service().ListPockets(c.ctx(), c.customer(), c.pathParam(":walletId"), c.GetString("include_archived") == "true")
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.PocketsWithBalanceResponseDTO{StatusCode: http.StatusOK, Result: list, StatusMessage: "OK"})
}

// Get handles GET /v1/wallets/:walletId/pockets/:pocketId.
func (c *PocketController) Get() {
	p, err := service().GetPocket(c.ctx(), c.customer(), c.pathParam(":walletId"), c.pathParam(":pocketId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.Ctx.Output.Header("ETag", versionTag(p.Version))
	c.respondJSON(http.StatusOK, responses.PocketWithBalanceResponseDTO{StatusCode: http.StatusOK, Result: p, StatusMessage: "OK"})
}

// Update handles PATCH /v1/wallets/:walletId/pockets/:pocketId (optional If-Match).
func (c *PocketController) Update() {
	var req requests.UpdatePocketRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	v, ok := c.ifMatch()
	if !ok {
		return
	}
	p, err := service().UpdatePocket(c.ctx(), c.customer(), c.pathParam(":walletId"), c.pathParam(":pocketId"), v, &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.Ctx.Output.Header("ETag", versionTag(p.Version))
	c.respondJSON(http.StatusOK, responses.PocketWithBalanceResponseDTO{StatusCode: http.StatusOK, Result: p, StatusMessage: "Pocket updated"})
}

// Archive handles POST /v1/wallets/:walletId/pockets/:pocketId/archive.
func (c *PocketController) Archive() {
	var req requests.ArchivePocketRequest
	if !c.bind(&req, true) {
		return
	}
	p, err := service().ArchivePocket(c.ctx(), c.customer(), c.pathParam(":walletId"), c.pathParam(":pocketId"), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.PocketWithBalanceResponseDTO{StatusCode: http.StatusOK, Result: p, StatusMessage: "Pocket archived"})
}
