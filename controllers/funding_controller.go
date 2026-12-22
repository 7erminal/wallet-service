package controllers

import (
	"net/http"

	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// FundingController handles /v1/funding-sources (labels only; nothing is charged).
type FundingController struct {
	BaseController
}

// Create handles POST /v1/funding-sources.
func (c *FundingController) Create() {
	var req requests.CreateFundingSourceRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	f, err := service().CreateFundingSource(c.ctx(), c.customer(), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusCreated, responses.FundingSourceViewResponseDTO{StatusCode: http.StatusCreated, Result: f, StatusMessage: "Funding source added"})
}

// List handles GET /v1/funding-sources.
func (c *FundingController) List() {
	list, err := service().ListFundingSources(c.ctx(), c.customer())
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.FundingSourceViewsResponseDTO{StatusCode: http.StatusOK, Result: list, StatusMessage: "OK"})
}

// Delete handles DELETE /v1/funding-sources/:fundingSourceId.
func (c *FundingController) Delete() {
	if err := service().DeleteFundingSource(c.ctx(), c.customer(), c.pathParam(":fundingSourceId")); err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.FundingSourceViewResponseDTO{StatusCode: http.StatusOK, StatusMessage: "Funding source removed"})
}
