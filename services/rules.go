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

func pocketStates(rows []repository.PocketRow) map[string]domain.PocketState {
	m := make(map[string]domain.PocketState, len(rows))
	for _, p := range rows {
		m[p.Id] = domain.PocketState{ID: p.Id, Balance: p.BalanceMinor, Goal: p.GoalAmountMinor}
	}
	return m
}

func domainRule(r *models.AllocationRule, items []models.AllocationRuleItem) *domain.Rule {
	if r == nil {
		return nil
	}
	out := &domain.Rule{Mode: r.Mode}
	for _, it := range items {
		out.Items = append(out.Items, domain.RuleItem{
			PocketID: it.PocketId, Priority: it.Priority, PercentBp: it.PercentBp,
			FixedAmountMinor: it.FixedAmountMinor, FillToGoal: it.FillToGoal,
		})
	}
	return out
}

func ruleView(r *models.AllocationRule, items []models.AllocationRuleItem, names map[string]string) *responses.AllocationRuleDetail {
	out := &responses.AllocationRuleDetail{
		Id: r.Id, WalletId: r.WalletId, Mode: r.Mode, Version: r.Version, CreatedBy: r.CreatedBy,
		CreatedAt: r.CreatedAt, Items: []*responses.RuleItemView{},
	}
	for _, it := range items {
		out.Items = append(out.Items, &responses.RuleItemView{
			PocketId: it.PocketId, PocketName: names[it.PocketId], Priority: it.Priority,
			PercentBp: it.PercentBp, FixedAmountMinor: it.FixedAmountMinor, FillToGoal: it.FillToGoal,
		})
	}
	return out
}

// GetRule returns the wallet's active allocation rule, or nil when none is set
// (deposits then stay entirely in main).
func (s *Service) GetRule(ctx context.Context, customerID, walletID string) (*responses.AllocationRuleDetail, error) {
	var out *responses.AllocationRuleDetail
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		r, items, err := repository.GetActiveRule(tx, walletID)
		if err != nil {
			return err
		}
		if r == nil {
			return nil
		}
		pockets, err := repository.ListPockets(tx, walletID, true)
		if err != nil {
			return err
		}
		names := map[string]string{}
		for _, p := range pockets {
			names[p.Id] = p.Name
		}
		out = ruleView(r, items, names)
		return nil
	})
	return out, err
}

// PutRule replaces the wallet's allocation rule with a new version. The old
// version stays in the database so past deposits still point at the rule they used.
// expectedVersion is the rule version the client last saw (0 = no If-Match).
func (s *Service) PutRule(ctx context.Context, customerID, walletID string, expectedVersion int, req *requests.PutAllocationRuleRequest) (*responses.AllocationRuleDetail, error) {
	var out *responses.AllocationRuleDetail
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManageRule)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		current, _, err := repository.GetActiveRule(tx, walletID)
		if err != nil {
			return err
		}
		if expectedVersion != 0 {
			cur := 0
			if current != nil {
				cur = current.Version
			}
			if expectedVersion != cur {
				return domain.ErrPreconditionFailed
			}
		}
		pockets, err := repository.ListPockets(tx, walletID, false)
		if err != nil {
			return err
		}
		rule := req.ToDomain()
		if derr := domain.ValidateRule(rule, pocketStates(pockets)); derr != nil {
			return derr
		}
		items := make([]models.AllocationRuleItem, 0, len(rule.Items))
		for _, it := range rule.Items {
			items = append(items, models.AllocationRuleItem{
				PocketId: it.PocketID, Priority: it.Priority, PercentBp: it.PercentBp,
				FixedAmountMinor: it.FixedAmountMinor, FillToGoal: it.FillToGoal,
			})
		}
		ruleID := domain.NewUUID()
		version, err := repository.ReplaceRule(tx, walletID, rule.Mode, customerID, ruleID, items)
		if err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "allocation_rule.replaced", "allocation_rule", ruleID, nil,
			map[string]any{"mode": rule.Mode, "version": version, "items": len(items)}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "allocation_rule.replaced",
			map[string]any{"wallet_id": walletID, "rule_id": ruleID, "version": version}); err != nil {
			return err
		}
		r, stored, err := repository.GetActiveRule(tx, walletID)
		if err != nil {
			return err
		}
		names := map[string]string{}
		for _, p := range pockets {
			names[p.Id] = p.Name
		}
		out = ruleView(r, stored, names)
		return nil
	})
	if err == nil {
		observability.Info(ctx, "allocation_rule_replaced", "wallet_id", walletID, "rule_version", out.Version, "mode", out.Mode)
	}
	return out, err
}

// PreviewAllocation shows how a deposit of the given amount would be split by
// the current rule and pocket balances. It changes nothing; the real deposit
// recomputes the split under locks, so the final numbers can differ if
// balances change in between.
func (s *Service) PreviewAllocation(ctx context.Context, customerID, walletID string, req *requests.PreviewRequest) (*responses.AllocationPreview, error) {
	var out *responses.AllocationPreview
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		r, items, err := repository.GetActiveRule(tx, walletID)
		if err != nil {
			return err
		}
		pockets, err := repository.ListPockets(tx, walletID, false)
		if err != nil {
			return err
		}
		split, derr := domain.Allocate(req.AmountMinor, domainRule(r, items), pocketStates(pockets))
		if derr != nil {
			return derr
		}
		names := map[string]string{}
		for _, p := range pockets {
			names[p.Id] = p.Name
		}
		out = &responses.AllocationPreview{
			AmountMinor: req.AmountMinor, MainMinor: split.MainMinor,
			Allocations: []*responses.PreviewLine{}, Skipped: []*responses.PreviewSkipped{},
		}
		if r != nil {
			v := r.Version
			out.RuleVersion = &v
		}
		for _, al := range split.Allocations {
			out.Allocations = append(out.Allocations, &responses.PreviewLine{
				PocketId: al.PocketID, PocketName: names[al.PocketID], AmountMinor: al.AmountMinor,
			})
		}
		for _, sk := range split.Skipped {
			out.Skipped = append(out.Skipped, &responses.PreviewSkipped{PocketId: sk.PocketID, Reason: sk.Reason})
		}
		return nil
	})
	return out, err
}
