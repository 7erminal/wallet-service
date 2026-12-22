package responses

import (
	"encoding/json"
	"time"
)

// Views and envelopes for the wallet API. They follow the existing
// StatusCode / Result / StatusMessage envelope used by the other DTOs.
// Amounts are always integer minor units (never floats).

// RawEnvelope wraps an already-serialized Result. It is used when replaying a
// stored idempotent response, and has the same shape as the typed envelopes.
type RawEnvelope struct {
	StatusCode    int
	Result        json.RawMessage
	StatusMessage string
}

type WalletSummary struct {
	Id                string
	OwnerCustomerId   string
	Kind              string
	Name              string
	Currency          string
	Status            string
	Version           int
	MyRole            string
	MainBalanceMinor  int64
	TotalBalanceMinor int64 // main + all active pockets
	CreatedAt         time.Time
	UpdatedAt         time.Time
	ArchivedAt        *time.Time
}

type PocketWithBalance struct {
	Id              string
	WalletId        string
	Name            string
	Purpose         string
	Color           string
	GoalAmountMinor *int64
	SortOrder       int
	Status          string
	Version         int
	BalanceMinor    int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ArchivedAt      *time.Time
}

type WalletDetail struct {
	WalletSummary
	Pockets []*PocketWithBalance
}

type WalletSummaryResponseDTO struct {
	StatusCode    int
	Result        *WalletSummary
	StatusMessage string
}

type WalletSummariesResponseDTO struct {
	StatusCode    int
	Result        []*WalletSummary
	StatusMessage string
}

type WalletDetailResponseDTO struct {
	StatusCode    int
	Result        *WalletDetail
	StatusMessage string
}

type PocketWithBalanceResponseDTO struct {
	StatusCode    int
	Result        *PocketWithBalance
	StatusMessage string
}

type PocketsWithBalanceResponseDTO struct {
	StatusCode    int
	Result        []*PocketWithBalance
	StatusMessage string
}

// ---- allocation rules ----------------------------------------------------------------

type RuleItemView struct {
	PocketId         string
	PocketName       string
	Priority         int
	PercentBp        *int
	FixedAmountMinor *int64
	FillToGoal       bool
}

type AllocationRuleDetail struct {
	Id        string
	WalletId  string
	Mode      string
	Version   int
	Items     []*RuleItemView
	CreatedBy string
	CreatedAt time.Time
}

type AllocationRuleDetailResponseDTO struct {
	StatusCode    int
	Result        *AllocationRuleDetail // null when the wallet has no rule
	StatusMessage string
}

type PreviewLine struct {
	PocketId    string
	PocketName  string
	AmountMinor int64
}

type PreviewSkipped struct {
	PocketId string
	Reason   string
}

type AllocationPreview struct {
	AmountMinor int64
	RuleVersion *int
	Allocations []*PreviewLine
	MainMinor   int64
	Skipped     []*PreviewSkipped
}

type AllocationPreviewResponseDTO struct {
	StatusCode    int
	Result        *AllocationPreview
	StatusMessage string
}

// ---- transactions -----------------------------------------------------------------------

type TransactionItem struct {
	Id              string
	WalletId        string
	Type            string
	Status          string
	AmountMinor     int64
	Currency        string
	InitiatedBy     string
	FundingSourceId *string
	RuleId          *string
	RuleVersion     *int
	Description     string
	Metadata        json.RawMessage // allocation breakdown etc.
	PostedAt        *time.Time
	CreatedAt       time.Time
}

type PostingView struct {
	AccountKind       string // main, pocket, external_clearing
	PocketId          *string
	PocketName        *string
	AmountMinor       int64  // signed: + into the account, - out of it
	BalanceAfterMinor *int64 // null for the external account
}

type TransactionDetail struct {
	TransactionItem
	Postings []*PostingView
}

type TransactionDetailResponseDTO struct {
	StatusCode    int
	Result        *TransactionDetail
	StatusMessage string
}

// TransactionsPageResponseDTO is one page of history, newest first. Pass
// NextCursor back as ?cursor= to get the next page; it is empty on the last page.
type TransactionsPageResponseDTO struct {
	StatusCode    int
	Result        []*TransactionItem
	NextCursor    string
	StatusMessage string
}

// ---- members and invitations -------------------------------------------------------------

type MemberView struct {
	CustomerId string
	Role       string
	Status     string
	InvitedBy  *string
	JoinedAt   time.Time
}

type MemberViewResponseDTO struct {
	StatusCode    int
	Result        *MemberView
	StatusMessage string
}

type MemberViewsResponseDTO struct {
	StatusCode    int
	Result        []*MemberView
	StatusMessage string
}

type InvitationView struct {
	Id                string
	WalletId          string
	InvitedBy         string
	InviteeCustomerId *string
	Role              string
	Status            string
	ExpiresAt         time.Time
	CreatedAt         time.Time
}

type InvitationViewResponseDTO struct {
	StatusCode    int
	Result        *InvitationView
	StatusMessage string
}

type InvitationViewsResponseDTO struct {
	StatusCode    int
	Result        []*InvitationView
	StatusMessage string
}

// ---- funding sources (virtual) -----------------------------------------------------------

type FundingSourceView struct {
	Id        string
	Kind      string
	Label     string
	Provider  string
	Last4     *string
	Status    string
	CreatedAt time.Time
}

type FundingSourceViewResponseDTO struct {
	StatusCode    int
	Result        *FundingSourceView
	StatusMessage string
}

type FundingSourceViewsResponseDTO struct {
	StatusCode    int
	Result        []*FundingSourceView
	StatusMessage string
}
