package services

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/repository"
	"wallet_service/structs/responses"
)

// HistoryQuery filters a wallet's transaction history. Zero values mean "any".
type HistoryQuery struct {
	Type     string
	PocketID string
	From, To *time.Time // From inclusive, To exclusive
	Cursor   string
	Limit    int
}

var validEntryTypes = map[string]bool{
	models.EntryTypeDeposit: true, models.EntryTypeWithdrawal: true, models.EntryTypeTransfer: true,
	models.EntryTypePocketSweep: true, models.EntryTypeReversal: true,
	models.EntryTypeWithdrawalSettle: true, models.EntryTypeWithdrawalRelease: true,
}

func encodeCursor(t time.Time, id string) string {
	raw := strconv.FormatInt(t.UTC().UnixMicro(), 10) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(c string) (time.Time, string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", false
	}
	parts := strings.SplitN(string(b), "|", 2)
	if len(parts) != 2 || !domain.IsUUID(parts[1]) {
		return time.Time{}, "", false
	}
	us, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, "", false
	}
	return time.UnixMicro(us).UTC(), parts[1], true
}

// ListTransactions returns one page of history, newest first. The page is
// keyset-paginated on (created_at, id), so new entries arriving while the
// client pages through never cause skipped or repeated rows.
func (s *Service) ListTransactions(ctx context.Context, customerID, walletID string, q HistoryQuery) ([]*responses.TransactionItem, string, error) {
	out := []*responses.TransactionItem{}
	next := ""
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		limit := s.pageSize(q.Limit)
		f := repository.HistoryFilter{Type: q.Type, From: q.From, To: q.To, Limit: limit + 1}
		if q.Type != "" && !validEntryTypes[q.Type] {
			return domain.ErrValidation.With("Type is not a known transaction type")
		}
		if q.PocketID != "" {
			if !domain.IsUUID(q.PocketID) {
				return domain.ErrPocketNotFound
			}
			p, err := repository.GetPocket(tx, walletID, q.PocketID)
			if repository.IsNoRows(err) {
				return domain.ErrPocketNotFound
			}
			if err != nil {
				return err
			}
			f.PocketAccountID = p.AccountId
		}
		if q.Cursor != "" {
			t, id, ok := decodeCursor(q.Cursor)
			if !ok {
				return domain.ErrValidation.With("cursor is not valid")
			}
			f.AfterCreatedAt, f.AfterID = &t, id
		}
		rows, err := repository.ListEntries(tx, walletID, f)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			last := rows[limit-1]
			next = encodeCursor(last.CreatedAt, last.Id)
			rows = rows[:limit]
		}
		for i := range rows {
			out = append(out, entryItem(&rows[i]))
		}
		return nil
	})
	return out, next, err
}

// GetTransaction returns one entry with its ledger postings.
func (s *Service) GetTransaction(ctx context.Context, customerID, walletID, entryID string) (*responses.TransactionDetail, error) {
	var out *responses.TransactionDetail
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		if !domain.IsUUID(entryID) {
			return domain.ErrTransactionNotFound
		}
		d, err := loadDetail(tx, walletID, entryID)
		if err != nil {
			return err
		}
		out = d
		return nil
	})
	return out, err
}
