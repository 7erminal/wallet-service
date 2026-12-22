package controllers

import (
	"net/http"

	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// RuleController handles /v1/wallets/:walletId/allocation-rule.
type RuleController struct {
	BaseController
}

// Get handles GET /v1/wallets/:walletId/allocation-rule. Result is null when no rule is set.
func (c *RuleController) Get() {
	r, err := service().GetRule(c.ctx(), c.customer(), c.pathParam(":walletId"))
	if err != nil {
		c.fail(err)
		return
	}
	if r != nil {
		c.Ctx.Output.Header("ETag", versionTag(r.Version))
	}
	c.respondJSON(http.StatusOK, responses.AllocationRuleDetailResponseDTO{StatusCode: http.StatusOK, Result: r, StatusMessage: "OK"})
}

// Put handles PUT /v1/wallets/:walletId/allocation-rule. It replaces the rule
// with a new version (optional If-Match: <current rule version>).
func (c *RuleController) Put() {
	var req requests.PutAllocationRuleRequest
	if !c.bind(&req, false) {
		return
	}
	v, ok := c.ifMatch()
	if !ok {
		return
	}
	r, err := service().PutRule(c.ctx(), c.customer(), c.pathParam(":walletId"), v, &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.Ctx.Output.Header("ETag", versionTag(r.Version))
	c.respondJSON(http.StatusOK, responses.AllocationRuleDetailResponseDTO{StatusCode: http.StatusOK, Result: r, StatusMessage: "Allocation rule saved"})
}

// Preview handles POST /v1/wallets/:walletId/allocation-rule/preview.
func (c *RuleController) Preview() {
	var req requests.PreviewRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	p, err := service().PreviewAllocation(c.ctx(), c.customer(), c.pathParam(":walletId"), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.AllocationPreviewResponseDTO{StatusCode: http.StatusOK, Result: p, StatusMessage: "OK"})
}
