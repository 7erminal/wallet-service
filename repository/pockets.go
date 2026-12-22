package repository

import (
	"time"

	"wallet_service/models"
)

// PocketRow is a pocket with its account's current balance.
type PocketRow struct {
	Id              string
	WalletId        string
	AccountId       string
	Name            string
	Purpose         string
	Color           string
	GoalAmountMinor *int64
	SortOrder       int
	Status          string
	Version         int
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ArchivedAt      *time.Time
	BalanceMinor    int64
}

const pocketColumns = `p.id, p.wallet_id, p.account_id, p.name, p.purpose, p.color, p.goal_amount_minor,
       p.sort_order, p.status, p.version, p.created_at, p.updated_at, p.archived_at, a.balance_minor`

func InsertPocket(tx Tx, p *models.Pocket) error {
	_, err := exec(tx, `INSERT INTO pockets
	      (id, wallet_id, account_id, name, purpose, color, goal_amount_minor, sort_order, status, version)
	    VALUES (?,?,?,?,?,?,?,?, 'active', 1)`,
		p.Id, p.WalletId, p.AccountId, p.Name, p.Purpose, p.Color, n64(p.GoalAmountMinor), int64(p.SortOrder))
	return err
}

// GetPocket returns orm.ErrNoRows when the pocket is not in this wallet.
func GetPocket(tx Tx, walletID, pocketID string) (*PocketRow, error) {
	var p PocketRow
	err := tx.Raw(`SELECT `+pocketColumns+` FROM pockets p JOIN ledger_accounts a ON a.id = p.account_id
	               WHERE p.wallet_id = ? AND p.id = ?`, walletID, pocketID).QueryRow(&p)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func ListPockets(tx Tx, walletID string, includeArchived bool) ([]PocketRow, error) {
	var rows []PocketRow
	_, err := tx.Raw(`SELECT `+pocketColumns+` FROM pockets p JOIN ledger_accounts a ON a.id = p.account_id
	                  WHERE p.wallet_id = ? AND (? OR p.status = 'active')
	                  ORDER BY p.sort_order, p.created_at, p.id`, walletID, includeArchived).QueryRows(&rows)
	return rows, err
}

func CountActivePockets(tx Tx, walletID string) (int, error) {
	var n int
	err := tx.Raw(`SELECT count(*) FROM pockets WHERE wallet_id = ? AND status = 'active'`, walletID).QueryRow(&n)
	return n, err
}

func NextSortOrder(tx Tx, walletID string) (int, error) {
	var n int
	err := tx.Raw(`SELECT COALESCE(MAX(sort_order), 0) + 1 FROM pockets WHERE wallet_id = ?`, walletID).QueryRow(&n)
	return n, err
}

// UpdatePocket writes the editable fields if the version still matches.
func UpdatePocket(tx Tx, p *PocketRow, expectedVersion int) (bool, error) {
	n, err := exec(tx, `UPDATE pockets SET name = ?, purpose = ?, color = ?, goal_amount_minor = ?,
	                           sort_order = ?, version = version + 1, updated_at = now()
	                    WHERE id = ? AND version = ? AND status = 'active'`,
		p.Name, p.Purpose, p.Color, n64(p.GoalAmountMinor), int64(p.SortOrder), p.Id, expectedVersion)
	return n == 1, err
}

func ArchivePocket(tx Tx, pocketID string) error {
	_, err := exec(tx, `UPDATE pockets SET status = 'archived', archived_at = now(),
	                           version = version + 1, updated_at = now() WHERE id = ?`, pocketID)
	return err
}

// ---- allocation rules ----------------------------------------------------------------

// GetActiveRule returns the wallet's active rule and items, or (nil, nil, nil)
// when the wallet has none.
func GetActiveRule(tx Tx, walletID string) (*models.AllocationRule, []models.AllocationRuleItem, error) {
	var r models.AllocationRule
	err := tx.Raw(`SELECT id, wallet_id, mode, is_active, version, created_by, created_at
	               FROM allocation_rules WHERE wallet_id = ? AND is_active`, walletID).QueryRow(&r)
	if IsNoRows(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var items []models.AllocationRuleItem
	if _, err := tx.Raw(`SELECT id, rule_id, pocket_id, priority, percent_bp, fixed_amount_minor, fill_to_goal
	                     FROM allocation_rule_items WHERE rule_id = ? ORDER BY priority, pocket_id`,
		r.Id).QueryRows(&items); err != nil {
		return nil, nil, err
	}
	return &r, items, nil
}

// ReplaceRule deactivates the current rule (if any) and writes a new version.
// The caller must hold the wallet row FOR UPDATE, which serializes replacements.
func ReplaceRule(tx Tx, walletID, mode, createdBy string, ruleID string, items []models.AllocationRuleItem) (int, error) {
	var next int
	if err := tx.Raw(`SELECT COALESCE(MAX(version), 0) + 1 FROM allocation_rules WHERE wallet_id = ?`,
		walletID).QueryRow(&next); err != nil {
		return 0, err
	}
	if _, err := exec(tx, `UPDATE allocation_rules SET is_active = FALSE WHERE wallet_id = ? AND is_active`, walletID); err != nil {
		return 0, err
	}
	if _, err := exec(tx, `INSERT INTO allocation_rules (id, wallet_id, mode, is_active, version, created_by)
	                       VALUES (?,?,?, TRUE, ?, ?)`, ruleID, walletID, mode, int64(next), createdBy); err != nil {
		return 0, err
	}
	for _, it := range items {
		if _, err := exec(tx, `INSERT INTO allocation_rule_items
		      (rule_id, pocket_id, priority, percent_bp, fixed_amount_minor, fill_to_goal)
		    VALUES (?,?,?,?,?,?)`,
			ruleID, it.PocketId, int64(it.Priority), nip(it.PercentBp), n64(it.FixedAmountMinor), it.FillToGoal); err != nil {
			return 0, err
		}
	}
	return next, nil
}

// RuleReferencesPocket reports whether the wallet's ACTIVE rule uses the pocket.
func RuleReferencesPocket(tx Tx, walletID, pocketID string) (bool, error) {
	var n int
	err := tx.Raw(`SELECT count(*) FROM allocation_rule_items i
	               JOIN allocation_rules r ON r.id = i.rule_id
	               WHERE r.wallet_id = ? AND r.is_active AND i.pocket_id = ?`, walletID, pocketID).QueryRow(&n)
	return n > 0, err
}
