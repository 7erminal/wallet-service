// Package requests holds the JSON request bodies. Each has a Validate method
// that trims and checks its fields and returns a *domain.Error (422) with a
// fixed, developer-authored message; user input is never echoed back.
package requests

import (
	"regexp"

	"wallet_service/domain"
	"wallet_service/models"
)

var last4Re = regexp.MustCompile(`^[0-9]{4}$`)

func invalid(msg string) *domain.Error { return domain.ErrValidation.With(msg) }

// ---- wallets ---------------------------------------------------------------------

type CreateWalletRequest struct {
	Name     string
	Currency string
	Kind     string // "personal" (default) or "shared"
}

func (r *CreateWalletRequest) Validate() *domain.Error {
	name, ok := domain.CleanText(r.Name, 1, 100)
	if !ok {
		return invalid("Name must be 1-100 characters without control characters")
	}
	r.Name = name
	if err := domain.ValidateCurrency(r.Currency); err != nil {
		return err
	}
	if r.Kind == "" {
		r.Kind = models.WalletKindPersonal
	}
	if r.Kind != models.WalletKindPersonal && r.Kind != models.WalletKindShared {
		return invalid("Kind must be 'personal' or 'shared'")
	}
	return nil
}

type UpdateWalletRequest struct {
	Name string
}

func (r *UpdateWalletRequest) Validate() *domain.Error {
	name, ok := domain.CleanText(r.Name, 1, 100)
	if !ok {
		return invalid("Name must be 1-100 characters without control characters")
	}
	r.Name = name
	return nil
}

// ---- pockets ---------------------------------------------------------------------

type CreatePocketRequest struct {
	Name            string
	Purpose         string
	Color           string
	GoalAmountMinor *int64
}

func (r *CreatePocketRequest) Validate() *domain.Error {
	name, ok := domain.CleanText(r.Name, 1, 60)
	if !ok {
		return invalid("Name must be 1-60 characters without control characters")
	}
	r.Name = name
	if r.Purpose != "" {
		p, ok := domain.CleanText(r.Purpose, 0, 255)
		if !ok {
			return invalid("Purpose must be at most 255 characters without control characters")
		}
		r.Purpose = p
	}
	if !domain.IsValidColor(r.Color) {
		return invalid("Color must be #RRGGBB or a lowercase palette name")
	}
	if r.GoalAmountMinor != nil {
		if err := domain.ValidateAmount(*r.GoalAmountMinor); err != nil {
			return invalid("GoalAmountMinor must be a positive amount within the allowed maximum")
		}
	}
	return nil
}

// UpdatePocketRequest changes only the fields that are present.
type UpdatePocketRequest struct {
	Name            *string
	Purpose         *string
	Color           *string
	GoalAmountMinor *int64
	ClearGoal       bool
	SortOrder       *int
}

func (r *UpdatePocketRequest) Validate() *domain.Error {
	if r.Name == nil && r.Purpose == nil && r.Color == nil && r.GoalAmountMinor == nil && !r.ClearGoal && r.SortOrder == nil {
		return invalid("nothing to update")
	}
	if r.Name != nil {
		n, ok := domain.CleanText(*r.Name, 1, 60)
		if !ok {
			return invalid("Name must be 1-60 characters without control characters")
		}
		r.Name = &n
	}
	if r.Purpose != nil {
		p, ok := domain.CleanText(*r.Purpose, 0, 255)
		if !ok {
			return invalid("Purpose must be at most 255 characters without control characters")
		}
		r.Purpose = &p
	}
	if r.Color != nil && !domain.IsValidColor(*r.Color) {
		return invalid("Color must be #RRGGBB or a lowercase palette name")
	}
	if r.GoalAmountMinor != nil {
		if r.ClearGoal {
			return invalid("set GoalAmountMinor or ClearGoal, not both")
		}
		if err := domain.ValidateAmount(*r.GoalAmountMinor); err != nil {
			return invalid("GoalAmountMinor must be a positive amount within the allowed maximum")
		}
	}
	if r.SortOrder != nil && (*r.SortOrder < 0 || *r.SortOrder > 10_000) {
		return invalid("SortOrder must be between 0 and 10000")
	}
	return nil
}

type ArchivePocketRequest struct {
	// SweepToMain moves any remaining balance to the main balance while archiving.
	SweepToMain bool
}

// ---- allocation rules ------------------------------------------------------------

type AllocationRuleItemRequest struct {
	PocketId         string
	Priority         int
	PercentBp        *int   // percentage mode: basis points, 10000 = 100%
	FixedAmountMinor *int64 // fixed_priority mode: per-deposit amount
	FillToGoal       bool   // fixed_priority mode: top up to the pocket's goal
}

type PutAllocationRuleRequest struct {
	Mode  string
	Items []AllocationRuleItemRequest
}

// ToDomain converts the request to a domain rule (full validation happens in
// domain.ValidateRule, which also needs the wallet's pockets).
func (r *PutAllocationRuleRequest) ToDomain() domain.Rule {
	rule := domain.Rule{Mode: r.Mode}
	for _, it := range r.Items {
		rule.Items = append(rule.Items, domain.RuleItem{
			PocketID: it.PocketId, Priority: it.Priority, PercentBp: it.PercentBp,
			FixedAmountMinor: it.FixedAmountMinor, FillToGoal: it.FillToGoal,
		})
	}
	return rule
}

type PreviewRequest struct {
	AmountMinor int64
}

func (r *PreviewRequest) Validate() *domain.Error { return domain.ValidateAmount(r.AmountMinor) }

// ---- money movement --------------------------------------------------------------

type DepositRequest struct {
	AmountMinor     int64
	FundingSourceId *string
	Description     string
}

func (r *DepositRequest) Validate() *domain.Error {
	if err := domain.ValidateAmount(r.AmountMinor); err != nil {
		return err
	}
	return validateOptionalRef(r.FundingSourceId, &r.Description)
}

type WithdrawalRequest struct {
	AmountMinor     int64
	PocketId        *string // withdraw straight from this pocket instead of main
	FundingSourceId *string // where the money is going (a label in virtual mode)
	Description     string
}

func (r *WithdrawalRequest) Validate() *domain.Error {
	if err := domain.ValidateAmount(r.AmountMinor); err != nil {
		return err
	}
	if r.PocketId != nil && !domain.IsUUID(*r.PocketId) {
		return domain.ErrPocketNotFound
	}
	return validateOptionalRef(r.FundingSourceId, &r.Description)
}

type TransferRequest struct {
	AmountMinor int64
	From        string // "main" or a pocket ID
	To          string // "main" or a pocket ID
	Description string
}

func (r *TransferRequest) Validate() *domain.Error {
	if err := domain.ValidateAmount(r.AmountMinor); err != nil {
		return err
	}
	for _, ref := range []string{r.From, r.To} {
		if ref != "main" && !domain.IsUUID(ref) {
			return invalid("From and To must be 'main' or a pocket ID")
		}
	}
	if r.From == r.To {
		return domain.ErrSameAccount
	}
	return validateOptionalRef(nil, &r.Description)
}

func validateOptionalRef(fundingSourceID *string, description *string) *domain.Error {
	if fundingSourceID != nil && !domain.IsUUID(*fundingSourceID) {
		return domain.ErrFundingSourceNotFound
	}
	if *description != "" {
		d, ok := domain.CleanText(*description, 0, 255)
		if !ok {
			return invalid("Description must be at most 255 characters without control characters")
		}
		*description = d
	}
	return nil
}

// ---- members ---------------------------------------------------------------------

type InviteRequest struct {
	InviteeCustomerId string
	Role              string // admin, contributor or viewer
}

func (r *InviteRequest) Validate() *domain.Error {
	if !domain.IsValidCustomerID(r.InviteeCustomerId) {
		return invalid("InviteeCustomerId is not a valid customer ID")
	}
	if r.Role != domain.RoleAdmin && r.Role != domain.RoleContributor && r.Role != domain.RoleViewer {
		return invalid("Role must be admin, contributor or viewer")
	}
	return nil
}

type ChangeRoleRequest struct {
	Role string
}

func (r *ChangeRoleRequest) Validate() *domain.Error {
	if r.Role != domain.RoleAdmin && r.Role != domain.RoleContributor && r.Role != domain.RoleViewer {
		return invalid("Role must be admin, contributor or viewer")
	}
	return nil
}

type OwnershipTransferRequest struct {
	NewOwnerCustomerId string
}

func (r *OwnershipTransferRequest) Validate() *domain.Error {
	if !domain.IsValidCustomerID(r.NewOwnerCustomerId) {
		return invalid("NewOwnerCustomerId is not a valid customer ID")
	}
	return nil
}

// ---- funding sources (virtual) ----------------------------------------------------

type CreateFundingSourceRequest struct {
	Kind     string // card, mobile_money, bank_account
	Label    string
	Provider string
	Last4    *string
}

func (r *CreateFundingSourceRequest) Validate() *domain.Error {
	switch r.Kind {
	case models.FundingKindCard, models.FundingKindMobileMoney, models.FundingKindBankAccount:
	default:
		return invalid("Kind must be card, mobile_money or bank_account")
	}
	label, ok := domain.CleanText(r.Label, 1, 100)
	if !ok {
		return invalid("Label must be 1-100 characters without control characters")
	}
	provider, ok := domain.CleanText(r.Provider, 1, 50)
	if !ok {
		return invalid("Provider must be 1-50 characters without control characters")
	}
	r.Label, r.Provider = label, provider
	if r.Last4 != nil && !last4Re.MatchString(*r.Last4) {
		return invalid("Last4 must be exactly four digits (never send a full card or account number)")
	}
	return nil
}
