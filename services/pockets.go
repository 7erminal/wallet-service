package services

import (
	"context"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/observability"
	"wallet_service/repository"
	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

func (s *Service) CreatePocket(ctx context.Context, customerID, walletID string, req *requests.CreatePocketRequest) (*responses.PocketWithBalance, error) {
	var out *responses.PocketWithBalance
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		// Exclusive: serializes pocket creation so the pocket limit cannot be raced.
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManagePockets)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		n, err := repository.CountActivePockets(tx, walletID)
		if err != nil {
			return err
		}
		if n >= s.cfg.MaxPocketsPerWallet {
			return domain.ErrPocketLimit
		}
		order, err := repository.NextSortOrder(tx, walletID)
		if err != nil {
			return err
		}
		accountID := domain.NewUUID()
		if err := repository.InsertAccount(tx, accountID, walletID, models.AccountKindPocket, a.Currency); err != nil {
			return err
		}
		p := &models.Pocket{
			Id: domain.NewUUID(), WalletId: walletID, AccountId: accountID, Name: req.Name,
			Purpose: req.Purpose, Color: req.Color, GoalAmountMinor: req.GoalAmountMinor, SortOrder: order,
		}
		if err := repository.InsertPocket(tx, p); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "pocket.created", "pocket", p.Id, nil,
			map[string]any{"goal_amount_minor": p.GoalAmountMinor}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "pocket.created",
			map[string]any{"wallet_id": walletID, "pocket_id": p.Id}); err != nil {
			return err
		}
		row, err := repository.GetPocket(tx, walletID, p.Id)
		if err != nil {
			return err
		}
		out = pocketView(row)
		return nil
	})
	if err == nil {
		observability.Info(ctx, "pocket_created", "wallet_id", walletID, "pocket_id", out.Id)
	}
	return out, err
}

func (s *Service) ListPockets(ctx context.Context, customerID, walletID string, includeArchived bool) ([]*responses.PocketWithBalance, error) {
	out := []*responses.PocketWithBalance{}
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		rows, err := repository.ListPockets(tx, walletID, includeArchived)
		if err != nil {
			return err
		}
		for i := range rows {
			out = append(out, pocketView(&rows[i]))
		}
		return nil
	})
	return out, err
}

func (s *Service) GetPocket(ctx context.Context, customerID, walletID, pocketID string) (*responses.PocketWithBalance, error) {
	var out *responses.PocketWithBalance
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		if !domain.IsUUID(pocketID) {
			return domain.ErrPocketNotFound
		}
		row, err := repository.GetPocket(tx, walletID, pocketID)
		if repository.IsNoRows(err) {
			return domain.ErrPocketNotFound
		}
		if err != nil {
			return err
		}
		out = pocketView(row)
		return nil
	})
	return out, err
}

// UpdatePocket changes the fields present in req. expectedVersion 0 means no If-Match.
func (s *Service) UpdatePocket(ctx context.Context, customerID, walletID, pocketID string, expectedVersion int, req *requests.UpdatePocketRequest) (*responses.PocketWithBalance, error) {
	var out *responses.PocketWithBalance
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManagePockets)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		if !domain.IsUUID(pocketID) {
			return domain.ErrPocketNotFound
		}
		p, err := repository.GetPocket(tx, walletID, pocketID)
		if repository.IsNoRows(err) {
			return domain.ErrPocketNotFound
		}
		if err != nil {
			return err
		}
		if p.Status != models.PocketStatusActive {
			return domain.ErrPocketArchived
		}
		if expectedVersion != 0 && expectedVersion != p.Version {
			return domain.ErrPreconditionFailed
		}
		before := map[string]any{"name": p.Name, "goal_amount_minor": p.GoalAmountMinor}

		if req.Name != nil {
			p.Name = *req.Name
		}
		if req.Purpose != nil {
			p.Purpose = *req.Purpose
		}
		if req.Color != nil {
			p.Color = *req.Color
		}
		if req.GoalAmountMinor != nil {
			g := *req.GoalAmountMinor
			p.GoalAmountMinor = &g
		}
		if req.ClearGoal {
			p.GoalAmountMinor = nil
		}
		if req.SortOrder != nil {
			p.SortOrder = *req.SortOrder
		}

		// A fill-to-goal rule item cannot lose its goal.
		if p.GoalAmountMinor == nil {
			_, items, err := repository.GetActiveRule(tx, walletID)
			if err != nil {
				return err
			}
			for _, it := range items {
				if it.PocketId == p.Id && it.FillToGoal {
					return domain.ErrGoalRequired
				}
			}
		}

		ok, err := repository.UpdatePocket(tx, p, p.Version)
		if err != nil {
			return err
		}
		if !ok {
			return domain.ErrConcurrentUpdate
		}
		if err := s.audit(ctx, tx, customerID, walletID, "pocket.updated", "pocket", p.Id, before,
			map[string]any{"name": p.Name, "goal_amount_minor": p.GoalAmountMinor}); err != nil {
			return err
		}
		row, err := repository.GetPocket(tx, walletID, p.Id)
		if err != nil {
			return err
		}
		out = pocketView(row)
		return nil
	})
	return out, err
}

// ArchivePocket retires a pocket. If it still holds money, the caller must ask
// for SweepToMain, which moves the balance to main in a posted "pocket_sweep"
// entry so history shows where the money went.
func (s *Service) ArchivePocket(ctx context.Context, customerID, walletID, pocketID string, req *requests.ArchivePocketRequest) (*responses.PocketWithBalance, error) {
	var out *responses.PocketWithBalance
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManagePockets)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		if !domain.IsUUID(pocketID) {
			return domain.ErrPocketNotFound
		}
		p, err := repository.GetPocket(tx, walletID, pocketID)
		if repository.IsNoRows(err) {
			return domain.ErrPocketNotFound
		}
		if err != nil {
			return err
		}
		if p.Status != models.PocketStatusActive {
			return domain.ErrPocketArchived
		}
		used, err := repository.RuleReferencesPocket(tx, walletID, p.Id)
		if err != nil {
			return err
		}
		if used {
			return domain.ErrPocketInActiveRule
		}

		mainID, err := repository.MainAccountID(tx, walletID)
		if err != nil {
			return err
		}
		locked, err := repository.LockAccounts(tx, []string{mainID, p.AccountId})
		if err != nil {
			return err
		}
		balance := locked[p.AccountId].BalanceMinor
		if balance > 0 {
			if !req.SweepToMain {
				return domain.ErrPocketNotEmpty
			}
			entryID := domain.NewUUID()
			if err := repository.PostEntry(tx, repository.NewEntry{
				ID: entryID, WalletID: walletID, Type: models.EntryTypePocketSweep, Currency: a.Currency,
				AmountMinor: balance, InitiatedBy: customerID,
				IdempotencyKey: "sweep:" + p.Id, // a pocket is archived once, so this is unique
				Description:    "Pocket archived: balance moved to main",
				Metadata:       mustJSON(map[string]any{"pocket_id": p.Id, "request_id": observability.RequestIDFrom(ctx)}),
			}, []repository.NewPosting{
				{AccountID: p.AccountId, AmountMinor: -balance},
				{AccountID: mainID, AmountMinor: balance},
			}, locked); err != nil {
				return err
			}
		}
		if err := repository.ArchivePocket(tx, p.Id); err != nil {
			return err
		}
		if err := repository.CloseAccount(tx, p.AccountId); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "pocket.archived", "pocket", p.Id, nil,
			map[string]any{"swept_minor": balance}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "pocket.archived",
			map[string]any{"wallet_id": walletID, "pocket_id": p.Id, "swept_minor": balance}); err != nil {
			return err
		}
		row, err := repository.GetPocket(tx, walletID, p.Id)
		if err != nil {
			return err
		}
		out = pocketView(row)
		return nil
	})
	if err == nil {
		observability.Info(ctx, "pocket_archived", "wallet_id", walletID, "pocket_id", pocketID)
	}
	return out, err
}
