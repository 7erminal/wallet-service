// Package domain holds the wallet service's business rules. It has no
// database, Beego or HTTP dependencies, so everything here is unit-testable
// without infrastructure.
package domain

import "net/http"

// Error is an expected business failure. Controllers turn it into the standard
// error response using Status and Code; Message is safe to show to clients
// and never contains user-supplied text.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// With returns a copy with a more specific, developer-authored message.
func (e *Error) With(message string) *Error {
	c := *e
	c.Message = message
	return &c
}

func newErr(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

var (
	// 400 / 401 / 403 / 404
	ErrInvalidRequest         = newErr(http.StatusBadRequest, "invalid_request", "request body is malformed or contains unknown fields")
	ErrIdempotencyKeyRequired = newErr(http.StatusBadRequest, "idempotency_key_required", "the Idempotency-Key header is required (8-64 characters: letters, digits, '-' or '_')")
	ErrUnauthenticated        = newErr(http.StatusUnauthorized, "unauthenticated", "missing or invalid caller identity")
	ErrForbidden              = newErr(http.StatusForbidden, "forbidden", "you do not have permission to do this")

	ErrWalletNotFound        = newErr(http.StatusNotFound, "wallet_not_found", "wallet not found")
	ErrPocketNotFound        = newErr(http.StatusNotFound, "pocket_not_found", "pocket not found")
	ErrMemberNotFound        = newErr(http.StatusNotFound, "member_not_found", "member not found")
	ErrInvitationNotFound    = newErr(http.StatusNotFound, "invitation_not_found", "invitation not found")
	ErrFundingSourceNotFound = newErr(http.StatusNotFound, "funding_source_not_found", "funding source not found")
	ErrTransactionNotFound   = newErr(http.StatusNotFound, "transaction_not_found", "transaction not found")

	// 409 state conflicts
	ErrWalletArchived       = newErr(http.StatusConflict, "wallet_archived", "wallet is archived")
	ErrWalletNotEmpty       = newErr(http.StatusConflict, "wallet_not_empty", "move all money out of the wallet and its pockets before archiving it")
	ErrPocketArchived       = newErr(http.StatusConflict, "pocket_archived", "pocket is archived")
	ErrPocketNotEmpty       = newErr(http.StatusConflict, "pocket_not_empty", "pocket still holds money; archive it with SweepToMain=true to move the balance to main")
	ErrPocketInActiveRule   = newErr(http.StatusConflict, "pocket_in_active_rule", "remove the pocket from the allocation rule before archiving it")
	ErrDuplicatePocketName  = newErr(http.StatusConflict, "duplicate_pocket_name", "an active pocket with this name already exists in the wallet")
	ErrAlreadyMember        = newErr(http.StatusConflict, "already_member", "customer is already a member of this wallet")
	ErrInvitationPending    = newErr(http.StatusConflict, "invitation_pending", "an invitation for this customer is already pending")
	ErrInvitationNotPending = newErr(http.StatusConflict, "invitation_not_pending", "invitation has already been answered or revoked")
	ErrInvitationExpired    = newErr(http.StatusConflict, "invitation_expired", "invitation has expired")
	ErrOwnerCannotLeave     = newErr(http.StatusConflict, "owner_cannot_leave", "the owner must transfer ownership before leaving the wallet")
	ErrCannotModifyOwner    = newErr(http.StatusConflict, "cannot_modify_owner", "the owner's membership cannot be changed this way; use an ownership transfer")
	ErrConcurrentUpdate     = newErr(http.StatusConflict, "concurrent_modification", "the resource was changed by another request; retry")

	// 412
	ErrPreconditionFailed = newErr(http.StatusPreconditionFailed, "precondition_failed", "the resource has changed since you last read it (If-Match version is stale)")

	// 422 validation and business rules
	ErrValidation           = newErr(http.StatusUnprocessableEntity, "validation_failed", "request validation failed")
	ErrInvalidAmount        = newErr(http.StatusUnprocessableEntity, "invalid_amount", "amount must be a positive whole number of minor units within the allowed maximum")
	ErrUnsupportedCurrency  = newErr(http.StatusUnprocessableEntity, "unsupported_currency", "currency is not supported")
	ErrInsufficientFunds    = newErr(http.StatusUnprocessableEntity, "insufficient_funds", "insufficient funds")
	ErrSameAccount          = newErr(http.StatusUnprocessableEntity, "same_account", "source and destination must be different")
	ErrNotSharedWallet      = newErr(http.StatusUnprocessableEntity, "not_shared_wallet", "this operation is only available on shared wallets")
	ErrWalletLimit          = newErr(http.StatusUnprocessableEntity, "wallet_limit_reached", "wallet limit reached")
	ErrPocketLimit          = newErr(http.StatusUnprocessableEntity, "pocket_limit_reached", "pocket limit reached for this wallet")
	ErrMemberLimit          = newErr(http.StatusUnprocessableEntity, "member_limit_reached", "member limit reached for this wallet")
	ErrRuleInvalid          = newErr(http.StatusUnprocessableEntity, "allocation_rule_invalid", "allocation rule is invalid")
	ErrGoalRequired         = newErr(http.StatusUnprocessableEntity, "goal_required", "fill-to-goal needs the pocket to have a goal amount")
	ErrIdempotencyKeyReused = newErr(http.StatusUnprocessableEntity, "idempotency_key_reused", "this Idempotency-Key was already used with a different request")
)
