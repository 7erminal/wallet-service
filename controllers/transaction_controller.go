package controllers

import (
	"net/http"

	"wallet_service/domain"
	"wallet_service/services"
	"wallet_service/structs/responses"
)

// TransactionController handles /v1/wallets/:walletId/transactions.
type TransactionController struct {
	BaseController
}

// List handles GET /v1/wallets/:walletId/transactions
// with optional query parameters type, pocket_id, from, to (RFC 3339), limit, cursor.
func (c *TransactionController) List() {
	q := services.HistoryQuery{Type: c.GetString("type"), PocketID: c.GetString("pocket_id"), Cursor: c.GetString("cursor")}
	var ok bool
	if q.From, ok = c.queryTime("from"); !ok {
		return
	}
	if q.To, ok = c.queryTime("to"); !ok {
		return
	}
	if raw := c.GetString("limit"); raw != "" {
		n, err := c.GetInt("limit")
		if err != nil || n < 1 {
			c.fail(domain.ErrValidation.With("limit must be a positive whole number"))
			return
		}
		q.Limit = n
	}
	items, next, err := service().ListTransactions(c.ctx(), c.customer(), c.pathParam(":walletId"), q)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.TransactionsPageResponseDTO{StatusCode: http.StatusOK, Result: items, NextCursor: next, StatusMessage: "OK"})
}

// Get handles GET /v1/wallets/:walletId/transactions/:transactionId.
func (c *TransactionController) Get() {
	d, err := service().GetTransaction(c.ctx(), c.customer(), c.pathParam(":walletId"), c.pathParam(":transactionId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.TransactionDetailResponseDTO{StatusCode: http.StatusOK, Result: d, StatusMessage: "OK"})
}
