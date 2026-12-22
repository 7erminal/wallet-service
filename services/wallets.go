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

// CreateWallet creates a wallet owned by the caller, with its main account.
// Both personal and shared wallets start with one member: the owner.
func (s *Service) CreateWallet(ctx context.Context, customerID string, req *requests.CreateWalletRequest) (*responses.WalletSummary, error) {
	var out *responses.WalletSummary
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if err := repository.LockCustomer(tx, customerID); err != nil {
			return err
		}
		n, err := repository.CountActiveWallets(tx, customerID, req.Kind)
		if err != nil {
			return err
		}
		if n >= s.cfg.MaxWalletsPerCustomer {
			return domain.ErrWalletLimit
		}
		w := &models.Wallet{
			Id: domain.NewUUID(), OwnerCustomerId: customerID, Kind: req.Kind, Name: req.Name,
			Currency: req.Currency, Status: models.WalletStatusActive,
		}
		if err := repository.InsertWallet(tx, w); err != nil {
			return err
		}
		if err := repository.InsertMember(tx, &models.WalletMember{
			Id: domain.NewUUID(), WalletId: w.Id, CustomerId: customerID, Role: domain.RoleOwner,
			Status: models.MemberStatusActive, JoinedAt: s.now(),
		}); err != nil {
			return err
		}
		if err := repository.InsertAccount(tx, domain.NewUUID(), w.Id, models.AccountKindMain, w.Currency); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, w.Id, "wallet.created", "wallet", w.Id, nil,
			map[string]any{"kind": w.Kind, "currency": w.Currency}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", w.Id, "wallet.created",
			map[string]any{"wallet_id": w.Id, "kind": w.Kind, "currency": w.Currency}); err != nil {
			return err
		}
		row, err := repository.GetSummary(tx, w.Id, customerID)
		if err != nil {
			return err
		}
		out = summaryView(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	observability.Info(ctx, "wallet_created", "wallet_id", out.Id, "kind", out.Kind, "currency", out.Currency)
	return out, nil
}

// ListWallets returns the caller's wallets (owned and shared with them).
func (s *Service) ListWallets(ctx context.Context, customerID string, includeArchived bool) ([]*responses.WalletSummary, error) {
	out := []*responses.WalletSummary{}
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		rows, err := repository.ListSummaries(tx, customerID, includeArchived)
		if err != nil {
			return err
		}
		for i := range rows {
			out = append(out, summaryView(&rows[i]))
		}
		return nil
	})
	return out, err
}

// GetWallet returns a wallet with its active pockets and balances, read from
// one consistent snapshot.
func (s *Service) GetWallet(ctx context.Context, customerID, walletID string) (*responses.WalletDetail, error) {
	var out *responses.WalletDetail
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if !domain.IsUUID(walletID) {
			return domain.ErrWalletNotFound
		}
		row, err := repository.GetSummary(tx, walletID, customerID)
		if repository.IsNoRows(err) {
			return domain.ErrWalletNotFound
		}
		if err != nil {
			return err
		}
		pockets, err := repository.ListPockets(tx, walletID, false)
		if err != nil {
			return err
		}
		out = &responses.WalletDetail{WalletSummary: *summaryView(row), Pockets: []*responses.PocketWithBalance{}}
		for i := range pockets {
			out.Pockets = append(out.Pockets, pocketView(&pockets[i]))
		}
		return nil
	})
	return out, err
}

// UpdateWallet renames a wallet. expectedVersion 0 means "no If-Match given".
func (s *Service) UpdateWallet(ctx context.Context, customerID, walletID string, expectedVersion int, req *requests.UpdateWalletRequest) (*responses.WalletSummary, error) {
	var out *responses.WalletSummary
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		// Renaming is a wallet-settings change: owner and admins (same as managing members).
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManageMembers)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		if expectedVersion != 0 && expectedVersion != a.Version {
			return domain.ErrPreconditionFailed
		}
		ok, err := repository.RenameWallet(tx, walletID, req.Name, a.Version)
		if err != nil {
			return err
		}
		if !ok {
			return domain.ErrConcurrentUpdate
		}
		if err := s.audit(ctx, tx, customerID, walletID, "wallet.renamed", "wallet", walletID,
			map[string]any{"name": a.Name}, map[string]any{"name": req.Name}); err != nil {
			return err
		}
		row, err := repository.GetSummary(tx, walletID, customerID)
		if err != nil {
			return err
		}
		out = summaryView(row)
		return nil
	})
	return out, err
}

// ArchiveWallet retires an empty wallet. Money history stays readable by members.
func (s *Service) ArchiveWallet(ctx context.Context, customerID, walletID string) (*responses.WalletSummary, error) {
	var out *responses.WalletSummary
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionArchiveWallet)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		// All money operations hold the wallet row FOR SHARE, which this
		// FOR UPDATE excludes, so balances cannot change under this check.
		funded, err := repository.WalletHasFunds(tx, walletID)
		if err != nil {
			return err
		}
		if funded {
			return domain.ErrWalletNotEmpty
		}
		if err := repository.CloseWalletStructures(tx, walletID); err != nil {
			return err
		}
		if err := repository.ArchiveWallet(tx, walletID); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "wallet.archived", "wallet", walletID, nil, nil); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "wallet.archived", map[string]any{"wallet_id": walletID}); err != nil {
			return err
		}
		row, err := repository.GetSummary(tx, walletID, customerID)
		if err != nil {
			return err
		}
		out = summaryView(row)
		return nil
	})
	if err == nil {
		observability.Info(ctx, "wallet_archived", "wallet_id", walletID)
	}
	return out, err
}
