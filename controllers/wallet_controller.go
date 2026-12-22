package controllers

import (
	"net/http"
	"strconv"

	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// WalletController handles /v1/wallets.
type WalletController struct {
	BaseController
}

// Create handles POST /v1/wallets.
func (c *WalletController) Create() {
	var req requests.CreateWalletRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	w, err := service().CreateWallet(c.ctx(), c.customer(), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusCreated, responses.WalletSummaryResponseDTO{StatusCode: http.StatusCreated, Result: w, StatusMessage: "Wallet created"})
}

// List handles GET /v1/wallets[?include_archived=true].
func (c *WalletController) List() {
	list, err := service().ListWallets(c.ctx(), c.customer(), c.GetString("include_archived") == "true")
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.WalletSummariesResponseDTO{StatusCode: http.StatusOK, Result: list, StatusMessage: "OK"})
}

// Get handles GET /v1/wallets/:walletId.
func (c *WalletController) Get() {
	d, err := service().GetWallet(c.ctx(), c.customer(), c.pathParam(":walletId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.Ctx.Output.Header("ETag", versionTag(d.Version))
	c.respondJSON(http.StatusOK, responses.WalletDetailResponseDTO{StatusCode: http.StatusOK, Result: d, StatusMessage: "OK"})
}

// Update handles PATCH /v1/wallets/:walletId (optional If-Match: <version>).
func (c *WalletController) Update() {
	var req requests.UpdateWalletRequest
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
	w, err := service().UpdateWallet(c.ctx(), c.customer(), c.pathParam(":walletId"), v, &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.Ctx.Output.Header("ETag", versionTag(w.Version))
	c.respondJSON(http.StatusOK, responses.WalletSummaryResponseDTO{StatusCode: http.StatusOK, Result: w, StatusMessage: "Wallet updated"})
}

// Archive handles POST /v1/wallets/:walletId/archive.
func (c *WalletController) Archive() {
	w, err := service().ArchiveWallet(c.ctx(), c.customer(), c.pathParam(":walletId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.WalletSummaryResponseDTO{StatusCode: http.StatusOK, Result: w, StatusMessage: "Wallet archived"})
}

// TransferOwnership handles POST /v1/wallets/:walletId/ownership-transfer.
func (c *WalletController) TransferOwnership() {
	var req requests.OwnershipTransferRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	w, err := service().TransferOwnership(c.ctx(), c.customer(), c.pathParam(":walletId"), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.WalletSummaryResponseDTO{StatusCode: http.StatusOK, Result: w, StatusMessage: "Ownership transferred"})
}

func versionTag(v int) string { return `"` + strconv.Itoa(v) + `"` }
