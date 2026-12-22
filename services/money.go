package services

import (
	"context"
	"net/http"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/observability"
	"wallet_service/repository"
	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// loadDetail reads a posted entry and its postings back (inside the same
// transaction) to build the response. The response is therefore exactly what
// was stored, and is what an idempotent replay returns.
func loadDetail(tx repository.Tx, walletID, entryID string) (*responses.TransactionDetail, error) {
	e, err := repository.GetEntry(tx, walletID, entryID)
	if repository.IsNoRows(err) {
		return nil, domain.ErrTransactionNotFound
	}
	if err != nil {
		return nil, err
	}
	lines, err := repository.ListPostings(tx, []string{entryID})
	if err != nil {
		return nil, err
	}
	d := &responses.TransactionDetail{TransactionItem: *entryItem(e), Postings: []*responses.PostingView{}}
	for _, l := range lines {
		d.Postings = append(d.Postings, &responses.PostingView{
			AccountKind: l.AccountKind, PocketId: l.PocketId, PocketName: l.PocketName,
			AmountMinor: l.AmountMinor, BalanceAfterMinor: l.BalanceAfterMinor,
		})
	}
	return d, nil
}

// checkFundingSource verifies an optional funding source belongs to the caller.
func checkFundingSource(tx repository.Tx, customerID string, id *string) error {
	if id == nil {
		return nil
	}
	f, err := repository.GetFundingSource(tx, customerID, *id)
	if repository.IsNoRows(err) {
		return domain.ErrFundingSourceNotFound
	}
	if err != nil {
		return err
	}
	if f.Status != "active" {
		return domain.ErrFundingSourceNotFound
	}
	return nil
}

type allocationMeta struct {
	PocketId    string `json:"pocket_id"`
	AmountMinor int64  `json:"amount_minor"`
}

type skippedMeta struct {
	PocketId string `json:"pocket_id"`
	Reason   string `json:"reason"`
}

// Deposit adds money to a wallet and splits it by the wallet's allocation rule.
//
// Postings (net form, one entry, sums to zero):
//
//	external_clearing   -A
//	main                +(A - sum of pocket shares)   (omitted when 0)
//	pocket_i            +share_i
func (s *Service) Deposit(ctx context.Context, customerID, walletID, idemKey string, req *requests.DepositRequest) (*Outcome, error) {
	out, err := s.runIdempotent(ctx, customerID, "deposit", walletID, idemKey, req,
		repository.AccessShare, domain.ActionDeposit,
		func(ctx context.Context, tx repository.Tx, a *repository.Access) (int, any, error) {
			if err := requireActive(a); err != nil {
				return 0, nil, err
			}
			if err := checkFundingSource(tx, customerID, req.FundingSourceId); err != nil {
				return 0, nil, err
			}

			rule, ruleItems, err := repository.GetActiveRule(tx, walletID)
			if err != nil {
				return 0, nil, err
			}
			pockets, err := repository.ListPockets(tx, walletID, false)
			if err != nil {
				return 0, nil, err
			}
			mainID, err := repository.MainAccountID(tx, walletID)
			if err != nil {
				return 0, nil, err
			}
			accountOf := map[string]string{}
			for _, p := range pockets {
				accountOf[p.Id] = p.AccountId
			}

			// Lock main plus every pocket the rule mentions, in one sorted call.
			lockIDs := []string{mainID}
			if rule != nil {
				for _, it := range ruleItems {
					if acc, ok := accountOf[it.PocketId]; ok {
						lockIDs = append(lockIDs, acc)
					}
				}
			}
			locked, err := repository.LockAccounts(tx, lockIDs)
			if err != nil {
				return 0, nil, err
			}
			// Balances read before locking may be stale; fill-to-goal needs the locked ones.
			states := pocketStates(pockets)
			for id, st := range states {
				if acc, ok := locked[accountOf[id]]; ok {
					st.Balance = acc.BalanceMinor
					states[id] = st
				}
			}

			split, err := domain.Allocate(req.AmountMinor, domainRule(rule, ruleItems), states)
			if err != nil {
				return 0, nil, err
			}
			extID, err := repository.EnsureExternalAccount(tx, a.Currency)
			if err != nil {
				return 0, nil, err
			}

			postings := []repository.NewPosting{{AccountID: extID, AmountMinor: -req.AmountMinor}}
			if split.MainMinor > 0 {
				postings = append(postings, repository.NewPosting{AccountID: mainID, AmountMinor: split.MainMinor})
			}
			meta := map[string]any{
				"request_id":  observability.RequestIDFrom(ctx),
				"main_minor":  split.MainMinor,
				"allocations": []allocationMeta{},
				"skipped":     []skippedMeta{},
			}
			allocs := []allocationMeta{}
			for _, al := range split.Allocations {
				postings = append(postings, repository.NewPosting{AccountID: accountOf[al.PocketID], AmountMinor: al.AmountMinor})
				allocs = append(allocs, allocationMeta{al.PocketID, al.AmountMinor})
			}
			skips := []skippedMeta{}
			for _, sk := range split.Skipped {
				skips = append(skips, skippedMeta{sk.PocketID, sk.Reason})
			}
			meta["allocations"], meta["skipped"] = allocs, skips

			entry := repository.NewEntry{
				ID: domain.NewUUID(), WalletID: walletID, Type: models.EntryTypeDeposit, Currency: a.Currency,
				AmountMinor: req.AmountMinor, InitiatedBy: customerID, IdempotencyKey: entryKey(customerID, "deposit", idemKey),
				FundingSourceID: req.FundingSourceId, Description: req.Description, Metadata: mustJSON(meta),
			}
			if rule != nil {
				entry.RuleID, entry.RuleVersion = &rule.Id, &rule.Version
			}
			if err := repository.PostEntry(tx, entry, postings, locked); err != nil {
				return 0, nil, err
			}
			if err := s.emit(ctx, tx, "wallet", walletID, "deposit.posted", map[string]any{
				"wallet_id": walletID, "entry_id": entry.ID, "amount_minor": req.AmountMinor,
				"currency": a.Currency, "main_minor": split.MainMinor, "pockets_funded": len(split.Allocations),
			}); err != nil {
				return 0, nil, err
			}
			d, err := loadDetail(tx, walletID, entry.ID)
			if err != nil {
				return 0, nil, err
			}
			return http.StatusCreated, d, nil
		})
	s.logMoney(ctx, "deposit", walletID, out, err)
	return out, err
}

// resolveAccount maps "main" or a pocket ID to a ledger account, checking the
// pocket is active. It returns the pocket ID ("" for main).
func resolveAccount(tx repository.Tx, walletID, mainID, ref string) (accountID, pocketID string, err error) {
	if ref == "main" {
		return mainID, "", nil
	}
	if !domain.IsUUID(ref) {
		return "", "", domain.ErrPocketNotFound
	}
	p, err := repository.GetPocket(tx, walletID, ref)
	if repository.IsNoRows(err) {
		return "", "", domain.ErrPocketNotFound
	}
	if err != nil {
		return "", "", err
	}
	if p.Status != models.PocketStatusActive {
		return "", "", domain.ErrPocketArchived
	}
	return p.AccountId, p.Id, nil
}

// Withdraw takes money out of main (or out of one pocket) to the outside world.
// Only roles with the withdraw permission (the owner by default) may do this.
func (s *Service) Withdraw(ctx context.Context, customerID, walletID, idemKey string, req *requests.WithdrawalRequest) (*Outcome, error) {
	out, err := s.runIdempotent(ctx, customerID, "withdrawal", walletID, idemKey, req,
		repository.AccessShare, domain.ActionWithdraw,
		func(ctx context.Context, tx repository.Tx, a *repository.Access) (int, any, error) {
			if err := requireActive(a); err != nil {
				return 0, nil, err
			}
			if err := checkFundingSource(tx, customerID, req.FundingSourceId); err != nil {
				return 0, nil, err
			}
			mainID, err := repository.MainAccountID(tx, walletID)
			if err != nil {
				return 0, nil, err
			}
			ref := "main"
			if req.PocketId != nil {
				ref = *req.PocketId
			}
			srcID, pocketID, err := resolveAccount(tx, walletID, mainID, ref)
			if err != nil {
				return 0, nil, err
			}
			locked, err := repository.LockAccounts(tx, []string{srcID})
			if err != nil {
				return 0, nil, err
			}
			if locked[srcID].BalanceMinor < req.AmountMinor {
				return 0, nil, domain.ErrInsufficientFunds
			}
			extID, err := repository.EnsureExternalAccount(tx, a.Currency)
			if err != nil {
				return 0, nil, err
			}
			entry := repository.NewEntry{
				ID: domain.NewUUID(), WalletID: walletID, Type: models.EntryTypeWithdrawal, Currency: a.Currency,
				AmountMinor: req.AmountMinor, InitiatedBy: customerID, IdempotencyKey: entryKey(customerID, "withdrawal", idemKey),
				FundingSourceID: req.FundingSourceId, Description: req.Description,
				Metadata: mustJSON(map[string]any{"request_id": observability.RequestIDFrom(ctx), "pocket_id": pocketID}),
			}
			if err := repository.PostEntry(tx, entry, []repository.NewPosting{
				{AccountID: srcID, AmountMinor: -req.AmountMinor},
				{AccountID: extID, AmountMinor: req.AmountMinor},
			}, locked); err != nil {
				return 0, nil, err
			}
			if err := s.emit(ctx, tx, "wallet", walletID, "withdrawal.posted", map[string]any{
				"wallet_id": walletID, "entry_id": entry.ID, "amount_minor": req.AmountMinor,
				"currency": a.Currency, "pocket_id": pocketID,
			}); err != nil {
				return 0, nil, err
			}
			d, err := loadDetail(tx, walletID, entry.ID)
			if err != nil {
				return 0, nil, err
			}
			return http.StatusCreated, d, nil
		})
	s.logMoney(ctx, "withdrawal", walletID, out, err)
	return out, err
}

// Transfer moves money between main and pockets, or between two pockets, of one wallet.
func (s *Service) Transfer(ctx context.Context, customerID, walletID, idemKey string, req *requests.TransferRequest) (*Outcome, error) {
	out, err := s.runIdempotent(ctx, customerID, "transfer", walletID, idemKey, req,
		repository.AccessShare, domain.ActionTransfer,
		func(ctx context.Context, tx repository.Tx, a *repository.Access) (int, any, error) {
			if err := requireActive(a); err != nil {
				return 0, nil, err
			}
			mainID, err := repository.MainAccountID(tx, walletID)
			if err != nil {
				return 0, nil, err
			}
			fromID, fromPocket, err := resolveAccount(tx, walletID, mainID, req.From)
			if err != nil {
				return 0, nil, err
			}
			toID, toPocket, err := resolveAccount(tx, walletID, mainID, req.To)
			if err != nil {
				return 0, nil, err
			}
			if fromID == toID {
				return 0, nil, domain.ErrSameAccount
			}
			locked, err := repository.LockAccounts(tx, []string{fromID, toID})
			if err != nil {
				return 0, nil, err
			}
			if locked[fromID].BalanceMinor < req.AmountMinor {
				return 0, nil, domain.ErrInsufficientFunds
			}
			entry := repository.NewEntry{
				ID: domain.NewUUID(), WalletID: walletID, Type: models.EntryTypeTransfer, Currency: a.Currency,
				AmountMinor: req.AmountMinor, InitiatedBy: customerID, IdempotencyKey: entryKey(customerID, "transfer", idemKey),
				Description: req.Description,
				Metadata: mustJSON(map[string]any{
					"request_id": observability.RequestIDFrom(ctx), "from_pocket_id": fromPocket, "to_pocket_id": toPocket,
				}),
			}
			if err := repository.PostEntry(tx, entry, []repository.NewPosting{
				{AccountID: fromID, AmountMinor: -req.AmountMinor},
				{AccountID: toID, AmountMinor: req.AmountMinor},
			}, locked); err != nil {
				return 0, nil, err
			}
			if err := s.emit(ctx, tx, "wallet", walletID, "transfer.posted", map[string]any{
				"wallet_id": walletID, "entry_id": entry.ID, "amount_minor": req.AmountMinor, "currency": a.Currency,
			}); err != nil {
				return 0, nil, err
			}
			d, err := loadDetail(tx, walletID, entry.ID)
			if err != nil {
				return 0, nil, err
			}
			return http.StatusCreated, d, nil
		})
	s.logMoney(ctx, "transfer", walletID, out, err)
	return out, err
}

func (s *Service) logMoney(ctx context.Context, op, walletID string, out *Outcome, err error) {
	switch {
	case err != nil:
		// Business rejections are expected; the controller logs unexpected errors.
		observability.Info(ctx, op+"_rejected", "wallet_id", walletID, "reason", errCode(err))
	case out.Replayed:
		observability.Info(ctx, op+"_replayed", "wallet_id", walletID)
	default:
		observability.Info(ctx, op+"_posted", "wallet_id", walletID)
	}
}
