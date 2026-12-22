package repository

import (
	"time"

	"wallet_service/models"
)

// Access is the caller's view of a wallet: the wallet's key facts plus the
// caller's role, read (and locked) in one statement. A caller who is not an
// active member gets no row, which services report as "wallet not found" so
// wallet IDs cannot be probed.
type Access struct {
	WalletId        string
	Kind            string
	Currency        string
	Status          string
	OwnerCustomerId string
	Name            string
	Version         int
	Role            string
}

// GetAccess returns orm.ErrNoRows when the wallet does not exist or the caller
// is not an active member.
func GetAccess(tx Tx, walletID, customerID string, mode AccessLock) (*Access, error) {
	lock := ""
	switch mode {
	case AccessShare:
		lock = " FOR SHARE OF w, m"
	case AccessExclusive:
		lock = " FOR UPDATE OF w FOR SHARE OF m"
	}
	var a Access
	err := tx.Raw(`SELECT w.id AS wallet_id, w.kind, w.currency, w.status, w.owner_customer_id,
	                      w.name, w.version, m.role
	               FROM wallets w
	               JOIN wallet_members m ON m.wallet_id = w.id AND m.customer_id = ? AND m.status = 'active'
	               WHERE w.id = ?`+lock, customerID, walletID).QueryRow(&a)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func InsertWallet(tx Tx, w *models.Wallet) error {
	_, err := exec(tx, `INSERT INTO wallets (id, owner_customer_id, kind, name, currency, status, version)
	                    VALUES (?,?,?,?,?,?,1)`,
		w.Id, w.OwnerCustomerId, w.Kind, w.Name, w.Currency, w.Status)
	return err
}

func GetWallet(tx Tx, id string) (*models.Wallet, error) {
	var w models.Wallet
	err := tx.Raw(`SELECT id, owner_customer_id, kind, name, currency, status, version,
	                      created_at, updated_at, archived_at
	               FROM wallets WHERE id = ?`, id).QueryRow(&w)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// CountActiveWallets counts the customer's active wallets of a kind that they own.
func CountActiveWallets(tx Tx, customerID, kind string) (int, error) {
	var n int
	err := tx.Raw(`SELECT count(*) FROM wallets
	               WHERE owner_customer_id = ? AND kind = ? AND status = 'active'`, customerID, kind).QueryRow(&n)
	return n, err
}

// RenameWallet changes the name if the version still matches. It returns
// false when the version is stale.
func RenameWallet(tx Tx, id, name string, expectedVersion int) (bool, error) {
	n, err := exec(tx, `UPDATE wallets SET name = ?, version = version + 1, updated_at = now()
	                    WHERE id = ? AND version = ?`, name, id, expectedVersion)
	return n == 1, err
}

func ArchiveWallet(tx Tx, id string) error {
	_, err := exec(tx, `UPDATE wallets SET status = 'archived', archived_at = now(),
	                           version = version + 1, updated_at = now() WHERE id = ?`, id)
	return err
}

func SetWalletOwner(tx Tx, id, ownerCustomerID string) error {
	_, err := exec(tx, `UPDATE wallets SET owner_customer_id = ?, version = version + 1, updated_at = now()
	                    WHERE id = ?`, ownerCustomerID, id)
	return err
}

// SummaryRow is one line of "my wallets".
type SummaryRow struct {
	Id                string
	OwnerCustomerId   string
	Kind              string
	Name              string
	Currency          string
	Status            string
	Version           int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	ArchivedAt        *time.Time
	Role              string
	MainBalanceMinor  int64
	TotalBalanceMinor int64
}

// ListSummaries returns the wallets the customer is an active member of, with
// balances computed in one statement (so they are consistent with each other).
func ListSummaries(tx Tx, customerID string, includeArchived bool) ([]SummaryRow, error) {
	var rows []SummaryRow
	_, err := tx.Raw(`
	  SELECT w.id, w.owner_customer_id, w.kind, w.name, w.currency, w.status, w.version,
	         w.created_at, w.updated_at, w.archived_at, m.role,
	         COALESCE(SUM(a.balance_minor) FILTER (WHERE a.kind = 'main'), 0)::bigint AS main_balance_minor,
	         COALESCE(SUM(a.balance_minor) FILTER (WHERE a.kind IN ('main', 'pocket')), 0)::bigint AS total_balance_minor
	  FROM wallet_members m
	  JOIN wallets w ON w.id = m.wallet_id
	  LEFT JOIN ledger_accounts a ON a.wallet_id = w.id AND a.status = 'active'
	  WHERE m.customer_id = ? AND m.status = 'active' AND (? OR w.status = 'active')
	  GROUP BY w.id, m.role
	  ORDER BY w.created_at, w.id`, customerID, includeArchived).QueryRows(&rows)
	return rows, err
}
