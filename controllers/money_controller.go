package controllers

import (
	"wallet_service/structs/requests"
)

// MoneyController handles deposits, withdrawals and transfers. All three need
// an Idempotency-Key header (8-64 characters: letters, digits, '-' or '_'):
// retrying a request with the same key and body returns the original result
// (header Idempotent-Replayed: true) instead of moving money again.
type MoneyController struct {
	BaseController
}

// Deposit handles POST /v1/wallets/:walletId/deposits.
func (c *MoneyController) Deposit() {
	var req requests.DepositRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	out, err := service().Deposit(c.ctx(), c.customer(), c.pathParam(":walletId"), c.idempotencyKey(), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondOutcome(out, "Deposit posted")
}

// Withdraw handles POST /v1/wallets/:walletId/withdrawals.
func (c *MoneyController) Withdraw() {
	var req requests.WithdrawalRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	out, err := service().Withdraw(c.ctx(), c.customer(), c.pathParam(":walletId"), c.idempotencyKey(), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondOutcome(out, "Withdrawal posted")
}

// Transfer handles POST /v1/wallets/:walletId/transfers.
func (c *MoneyController) Transfer() {
	var req requests.TransferRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	out, err := service().Transfer(c.ctx(), c.customer(), c.pathParam(":walletId"), c.idempotencyKey(), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondOutcome(out, "Transfer posted")
}
