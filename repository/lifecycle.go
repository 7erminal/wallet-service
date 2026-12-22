package repository

import (
	"context"
	"database/sql"
	"time"

	"wallet_service/models"
)

// InReadTx runs fn in a read-only REPEATABLE READ transaction, so several
// statements see one consistent snapshot (a wallet's balances and its pockets
// always add up).
func InReadTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
	opts := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	return ormNew().DoTxWithCtxAndOpts(ctx, opts, fn)
}

// LockCustomer takes a transaction-scoped advisory lock on the customer, so
// "count then insert" limit checks cannot race with each other.
func LockCustomer(tx Tx, customerID string) error {
	_, err := exec(tx, `SELECT pg_advisory_xact_lock(hashtext(?))`, "wallet-customer:"+customerID)
	return err
}

// GetSummary returns one wallet's summary for a member, in one statement.
func GetSummary(tx Tx, walletID, customerID string) (*SummaryRow, error) {
	var r SummaryRow
	err := tx.Raw(`
	  SELECT w.id, w.owner_customer_id, w.kind, w.name, w.currency, w.status, w.version,
	         w.created_at, w.updated_at, w.archived_at, m.role,
	         COALESCE(SUM(a.balance_minor) FILTER (WHERE a.kind = 'main'), 0)::bigint AS main_balance_minor,
	         COALESCE(SUM(a.balance_minor) FILTER (WHERE a.kind IN ('main', 'pocket')), 0)::bigint AS total_balance_minor
	  FROM wallet_members m
	  JOIN wallets w ON w.id = m.wallet_id
	  LEFT JOIN ledger_accounts a ON a.wallet_id = w.id AND a.status = 'active'
	  WHERE m.customer_id = ? AND m.status = 'active' AND w.id = ?
	  GROUP BY w.id, m.role`, customerID, walletID).QueryRow(&r)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// LockWallet locks the wallet row FOR UPDATE without checking membership.
// Used where the caller is not (yet) a member, e.g. accepting an invitation.
func LockWallet(tx Tx, id string) (*models.Wallet, error) {
	var w models.Wallet
	err := tx.Raw(`SELECT id, owner_customer_id, kind, name, currency, status, version,
	                      created_at, updated_at, archived_at
	               FROM wallets WHERE id = ? FOR UPDATE`, id).QueryRow(&w)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// WalletHasFunds reports whether any active account of the wallet is non-zero.
func WalletHasFunds(tx Tx, walletID string) (bool, error) {
	var n int
	err := tx.Raw(`SELECT count(*) FROM ledger_accounts
	               WHERE wallet_id = ? AND status = 'active' AND balance_minor <> 0`, walletID).QueryRow(&n)
	return n > 0, err
}

// CloseWalletStructures archives every pocket, closes every account, switches
// the allocation rule off and revokes pending invitations. Called when a wallet
// is archived (it must be empty and the wallet row must be locked).
func CloseWalletStructures(tx Tx, walletID string) error {
	stmts := []string{
		`UPDATE pockets SET status = 'archived', archived_at = now(), version = version + 1, updated_at = now()
		 WHERE wallet_id = ? AND status = 'active'`,
		`UPDATE ledger_accounts SET status = 'closed', updated_at = now() WHERE wallet_id = ? AND status = 'active'`,
		`UPDATE allocation_rules SET is_active = FALSE WHERE wallet_id = ? AND is_active`,
		`UPDATE wallet_invitations SET status = 'revoked', responded_at = now()
		 WHERE wallet_id = ? AND status = 'pending'`,
	}
	for _, s := range stmts {
		if _, err := exec(tx, s, walletID); err != nil {
			return err
		}
	}
	return nil
}

// ExpireStalePending marks overdue pending invitations for this invitee as
// expired, so they stop occupying the "one pending invitation" slot.
func ExpireStalePending(tx Tx, walletID, inviteeID string, now time.Time) error {
	_, err := exec(tx, `UPDATE wallet_invitations SET status = 'expired', responded_at = ?::timestamptz
	                    WHERE wallet_id = ? AND invitee_customer_id = ? AND status = 'pending' AND expires_at <= ?::timestamptz`,
		ts(now), walletID, inviteeID, ts(now))
	return err
}
