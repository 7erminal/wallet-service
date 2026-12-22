package services

import (
	"encoding/json"

	"wallet_service/models"
	"wallet_service/repository"
	"wallet_service/structs/responses"
)

func summaryView(r *repository.SummaryRow) *responses.WalletSummary {
	return &responses.WalletSummary{
		Id: r.Id, OwnerCustomerId: r.OwnerCustomerId, Kind: r.Kind, Name: r.Name, Currency: r.Currency,
		Status: r.Status, Version: r.Version, MyRole: r.Role,
		MainBalanceMinor: r.MainBalanceMinor, TotalBalanceMinor: r.TotalBalanceMinor,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ArchivedAt: r.ArchivedAt,
	}
}

func pocketView(p *repository.PocketRow) *responses.PocketWithBalance {
	return &responses.PocketWithBalance{
		Id: p.Id, WalletId: p.WalletId, Name: p.Name, Purpose: p.Purpose, Color: p.Color,
		GoalAmountMinor: p.GoalAmountMinor, SortOrder: p.SortOrder, Status: p.Status, Version: p.Version,
		BalanceMinor: p.BalanceMinor, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, ArchivedAt: p.ArchivedAt,
	}
}

func entryItem(e *repository.EntryRow) *responses.TransactionItem {
	it := &responses.TransactionItem{
		Id: e.Id, WalletId: e.WalletId, Type: e.Type, Status: e.Status, AmountMinor: e.AmountMinor,
		Currency: e.Currency, InitiatedBy: e.InitiatedBy, FundingSourceId: e.FundingSourceId,
		RuleId: e.RuleId, RuleVersion: e.RuleVersion, Description: e.Description,
		PostedAt: e.PostedAt, CreatedAt: e.CreatedAt,
	}
	if e.Metadata != nil && *e.Metadata != "" {
		it.Metadata = json.RawMessage(*e.Metadata)
	}
	return it
}

func memberView(m *models.WalletMember) *responses.MemberView {
	return &responses.MemberView{
		CustomerId: m.CustomerId, Role: m.Role, Status: m.Status, InvitedBy: m.InvitedBy, JoinedAt: m.JoinedAt,
	}
}

func invitationView(i *models.WalletInvitation) *responses.InvitationView {
	return &responses.InvitationView{
		Id: i.Id, WalletId: i.WalletId, InvitedBy: i.InvitedBy, InviteeCustomerId: i.InviteeCustomerId,
		Role: i.Role, Status: i.Status, ExpiresAt: i.ExpiresAt, CreatedAt: i.CreatedAt,
	}
}

func fundingView(f *models.FundingSource) *responses.FundingSourceView {
	return &responses.FundingSourceView{
		Id: f.Id, Kind: f.Kind, Label: f.Label, Provider: f.Provider, Last4: f.Last4,
		Status: f.Status, CreatedAt: f.CreatedAt,
	}
}
