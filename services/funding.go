package services

import (
	"context"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/repository"
	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// Funding sources are user-entered labels for cards, mobile-money accounts and
// bank accounts. In this version nothing is charged: they only tag deposits and
// withdrawals. Only the last four digits are ever stored.

func (s *Service) CreateFundingSource(ctx context.Context, customerID string, req *requests.CreateFundingSourceRequest) (*responses.FundingSourceView, error) {
	var out *responses.FundingSourceView
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if err := repository.LockCustomer(tx, customerID); err != nil {
			return err
		}
		n, err := repository.CountFundingSources(tx, customerID)
		if err != nil {
			return err
		}
		if n >= s.cfg.MaxFundingSources {
			return domain.ErrValidation.With("funding source limit reached")
		}
		f := &models.FundingSource{
			Id: domain.NewUUID(), CustomerId: customerID, Kind: req.Kind, Label: req.Label,
			Provider: req.Provider, Last4: req.Last4,
		}
		if err := repository.InsertFundingSource(tx, f); err != nil {
			return err
		}
		got, err := repository.GetFundingSource(tx, customerID, f.Id)
		if err != nil {
			return err
		}
		out = fundingView(got)
		return nil
	})
	return out, err
}

func (s *Service) ListFundingSources(ctx context.Context, customerID string) ([]*responses.FundingSourceView, error) {
	out := []*responses.FundingSourceView{}
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		rows, err := repository.ListFundingSources(tx, customerID)
		if err != nil {
			return err
		}
		for i := range rows {
			out = append(out, fundingView(&rows[i]))
		}
		return nil
	})
	return out, err
}

func (s *Service) DeleteFundingSource(ctx context.Context, customerID, id string) error {
	return s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if !domain.IsUUID(id) {
			return domain.ErrFundingSourceNotFound
		}
		ok, err := repository.ArchiveFundingSource(tx, customerID, id)
		if err != nil {
			return err
		}
		if !ok {
			return domain.ErrFundingSourceNotFound
		}
		return nil
	})
}
