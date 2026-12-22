package repository

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"wallet_service/domain"
	"wallet_service/models"
)

// Account is a locked ledger account row.
type Account struct {
	Id           string
	WalletId     *string
	Kind         string
	Currency     string
	BalanceMinor int64
	Status       string
}

func InsertAccount(tx Tx, id, walletID, kind, currency string) error {
	_, err := exec(tx, `INSERT INTO ledger_accounts (id, wallet_id, kind, currency, status)
	                    VALUES (?,?,?,?, 'active')`, id, nstr(walletID), kind, currency)
	return err
}

func CloseAccount(tx Tx, id string) error {
	_, err := exec(tx, `UPDATE ledger_accounts SET status = 'closed', updated_at = now() WHERE id = ?`, id)
	return err
}

// MainAccountID returns the wallet's main account.
func MainAccountID(tx Tx, walletID string) (string, error) {
	var id string
	err := tx.Raw(`SELECT id FROM ledger_accounts WHERE wallet_id = ? AND kind = 'main'`, walletID).QueryRow(&id)
	return id, err
}

// EnsureExternalAccount returns the per-currency system account that stands
// for "the outside world". It is created on first use. It is never locked and
// has no cached balance (see the migration for why).
func EnsureExternalAccount(tx Tx, currency string) (string, error) {
	code := "external_clearing:" + currency
	_, err := exec(tx, `INSERT INTO ledger_accounts (id, wallet_id, kind, currency, system_code, status)
	                    VALUES (?, NULL, 'external_clearing', ?, ?, 'active')
	                    ON CONFLICT (system_code) DO NOTHING`, domain.NewUUID(), currency, code)
	if err != nil {
		return "", err
	}
	var id string
	err = tx.Raw(`SELECT id FROM ledger_accounts WHERE system_code = ?`, code).QueryRow(&id)
	return id, err
}

// LockAccounts locks the given accounts FOR UPDATE in ascending ID order and
// returns them keyed by ID. Always lock every account a movement touches in a
// single call: one consistent order is what prevents deadlocks.
func LockAccounts(tx Tx, ids []string) (map[string]*Account, error) {
	uniq := map[string]bool{}
	var sorted []string
	for _, id := range ids {
		if !uniq[id] {
			uniq[id] = true
			sorted = append(sorted, id)
		}
	}
	sort.Strings(sorted)

	var rows []Account
	_, err := tx.Raw(`SELECT id, wallet_id, kind, currency, balance_minor, status
	                  FROM ledger_accounts WHERE id IN (`+placeholders(len(sorted))+`)
	                  ORDER BY id FOR UPDATE`, idsToArgs(sorted)...).QueryRows(&rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*Account, len(rows))
	for i := range rows {
		out[rows[i].Id] = &rows[i]
	}
	if len(out) != len(sorted) {
		return nil, fmt.Errorf("locked %d of %d accounts: %w", len(out), len(sorted), errors.New("account missing"))
	}
	return out, nil
}

// NewPosting is a ledger line to write. AmountMinor is signed.
type NewPosting struct {
	AccountID   string
	AmountMinor int64
}

// NewEntry describes a journal entry to post.
type NewEntry struct {
	ID              string
	WalletID        string
	Type            string
	Currency        string
	AmountMinor     int64 // gross amount shown in history; always positive
	InitiatedBy     string
	IdempotencyKey  string
	FundingSourceID *string
	RuleID          *string
	RuleVersion     *int
	Description     string
	Metadata        []byte // JSON, optional
}

// PostEntry writes a journal entry, its postings, and the matching balance
// updates, all inside the caller's transaction. locked must contain the
// already-locked account rows for every non-system account the postings touch;
// accounts not in locked (the external clearing account) are written without a
// cached balance.
//
// It refuses entries whose postings do not sum to zero. The database enforces
// the same rule at COMMIT, and also refuses negative balances, so a bug here
// cannot silently corrupt money.
func PostEntry(tx Tx, e NewEntry, postings []NewPosting, locked map[string]*Account) error {
	var sum int64
	for _, p := range postings {
		if p.AmountMinor == 0 {
			return errors.New("posting amount must not be zero")
		}
		sum += p.AmountMinor
	}
	if sum != 0 {
		return fmt.Errorf("postings sum to %d, must be 0", sum)
	}

	if _, err := exec(tx, `INSERT INTO journal_entries
	      (id, wallet_id, type, status, amount_minor, currency, initiated_by, idempotency_key,
	       funding_source_id, rule_id, rule_version, description, metadata, posted_at)
	    VALUES (?,?,?, 'posted', ?,?,?,?, ?,?,?, ?, ?::jsonb, now())`,
		e.ID, e.WalletID, e.Type, e.AmountMinor, e.Currency, e.InitiatedBy, e.IdempotencyKey,
		nsp(e.FundingSourceID), nsp(e.RuleID), nip(e.RuleVersion), e.Description, njson(e.Metadata)); err != nil {
		return err
	}

	delta := map[string]int64{}
	for _, p := range postings {
		var balanceAfter any // NULL for system accounts
		if acc, tracked := locked[p.AccountID]; tracked {
			acc.BalanceMinor += p.AmountMinor
			balanceAfter = acc.BalanceMinor
			delta[p.AccountID] += p.AmountMinor
		}
		if _, err := exec(tx, `INSERT INTO postings (entry_id, account_id, wallet_id, amount_minor, currency, balance_after_minor)
		                       VALUES (?,?,?,?,?,?)`,
			e.ID, p.AccountID, e.WalletID, p.AmountMinor, e.Currency, balanceAfter); err != nil {
			return err
		}
	}

	ids := make([]string, 0, len(delta))
	for id := range delta {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := exec(tx, `UPDATE ledger_accounts SET balance_minor = balance_minor + ?, updated_at = now()
		                       WHERE id = ?`, delta[id], id); err != nil {
			return err
		}
	}
	return nil
}

// ---- history -------------------------------------------------------------------

// EntryRow is a journal entry as stored.
type EntryRow = models.JournalEntry

const entryColumns = `e.id, e.wallet_id, e.type, e.status, e.amount_minor, e.currency, e.initiated_by,
       e.idempotency_key, e.funding_source_id, e.external_ref, e.reverses_entry_id, e.rule_id,
       e.rule_version, e.description, e.metadata::text AS metadata, e.posted_at, e.created_at`

// HistoryFilter narrows a history query. Zero values mean "no filter".
type HistoryFilter struct {
	Type            string
	PocketAccountID string // entries that moved money in this pocket's account
	From, To        *time.Time
	AfterCreatedAt  *time.Time // cursor: continue strictly after this row (newest first)
	AfterID         string
	Limit           int
}

// ListEntries returns entries newest first, for keyset pagination on
// (created_at, id). It returns up to Limit rows.
func ListEntries(tx Tx, walletID string, f HistoryFilter) ([]EntryRow, error) {
	q := `SELECT ` + entryColumns + ` FROM journal_entries e WHERE e.wallet_id = ?`
	args := []any{walletID}
	if f.Type != "" {
		q += ` AND e.type = ?`
		args = append(args, f.Type)
	}
	if f.PocketAccountID != "" {
		q += ` AND EXISTS (SELECT 1 FROM postings p WHERE p.entry_id = e.id AND p.account_id = ?)`
		args = append(args, f.PocketAccountID)
	}
	if f.From != nil {
		q += ` AND e.created_at >= ?::timestamptz`
		args = append(args, ts(*f.From))
	}
	if f.To != nil {
		q += ` AND e.created_at < ?::timestamptz`
		args = append(args, ts(*f.To))
	}
	if f.AfterCreatedAt != nil {
		q += ` AND (e.created_at, e.id) < (?::timestamptz, ?)`
		args = append(args, ts(*f.AfterCreatedAt), f.AfterID)
	}
	q += ` ORDER BY e.created_at DESC, e.id DESC LIMIT ?`
	args = append(args, f.Limit)

	var rows []EntryRow
	_, err := tx.Raw(q, args...).QueryRows(&rows)
	return rows, err
}

func GetEntry(tx Tx, walletID, entryID string) (*EntryRow, error) {
	var e EntryRow
	err := tx.Raw(`SELECT `+entryColumns+` FROM journal_entries e WHERE e.wallet_id = ? AND e.id = ?`,
		walletID, entryID).QueryRow(&e)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// PostingLine is a posting with its account's kind and, for pockets, the pocket's name.
type PostingLine struct {
	Id                int64
	EntryId           string
	AccountId         string
	AccountKind       string
	PocketId          *string
	PocketName        *string
	AmountMinor       int64
	Currency          string
	BalanceAfterMinor *int64
	CreatedAt         time.Time
}

func ListPostings(tx Tx, entryIDs []string) ([]PostingLine, error) {
	if len(entryIDs) == 0 {
		return nil, nil
	}
	var rows []PostingLine
	_, err := tx.Raw(`SELECT p.id, p.entry_id, p.account_id, a.kind AS account_kind,
	                         k.id AS pocket_id, k.name AS pocket_name,
	                         p.amount_minor, p.currency, p.balance_after_minor, p.created_at
	                  FROM postings p
	                  JOIN ledger_accounts a ON a.id = p.account_id
	                  LEFT JOIN pockets k ON k.account_id = p.account_id
	                  WHERE p.entry_id IN (`+placeholders(len(entryIDs))+`)
	                  ORDER BY p.entry_id, p.id`, idsToArgs(entryIDs)...).QueryRows(&rows)
	return rows, err
}

// ---- reconciliation ----------------------------------------------------------------

// Mismatch describes an invariant violation found by reconciliation.
type Mismatch struct {
	Kind     string // "balance", "entry_sum" or "global_sum"
	Ref      string // account ID or entry ID
	Expected int64
	Actual   int64
	WalletId string
}

// FindMismatches checks the ledger's invariants:
//  1. every wallet account's cached balance equals the sum of its postings;
//  2. every entry's postings sum to zero;
//  3. all postings together sum to zero (nothing created or lost).
func FindMismatches(tx Tx) ([]Mismatch, error) {
	var out []Mismatch

	var bal []struct {
		Id       string
		WalletId string
		Cached   int64
		Summed   int64
	}
	if _, err := tx.Raw(`SELECT a.id, a.wallet_id, a.balance_minor AS cached,
	                            COALESCE(SUM(p.amount_minor), 0)::bigint AS summed
	                     FROM ledger_accounts a LEFT JOIN postings p ON p.account_id = a.id
	                     WHERE a.wallet_id IS NOT NULL
	                     GROUP BY a.id, a.wallet_id, a.balance_minor
	                     HAVING a.balance_minor <> COALESCE(SUM(p.amount_minor), 0)`).QueryRows(&bal); err != nil {
		return nil, err
	}
	for _, b := range bal {
		out = append(out, Mismatch{Kind: "balance", Ref: b.Id, WalletId: b.WalletId, Expected: b.Summed, Actual: b.Cached})
	}

	var sums []struct {
		EntryId string
		Total   int64
	}
	if _, err := tx.Raw(`SELECT entry_id, SUM(amount_minor)::bigint AS total FROM postings
	                     GROUP BY entry_id HAVING SUM(amount_minor) <> 0`).QueryRows(&sums); err != nil {
		return nil, err
	}
	for _, s := range sums {
		out = append(out, Mismatch{Kind: "entry_sum", Ref: s.EntryId, Expected: 0, Actual: s.Total})
	}

	var total int64
	if err := tx.Raw(`SELECT COALESCE(SUM(amount_minor), 0)::bigint FROM postings`).QueryRow(&total); err != nil {
		return nil, err
	}
	if total != 0 {
		out = append(out, Mismatch{Kind: "global_sum", Ref: "all", Expected: 0, Actual: total})
	}
	return out, nil
}
