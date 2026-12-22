package responses

import "time"

type Wallet struct {
	Id              string     `orm:"pk;size(36)"`
	OwnerCustomerId string     `orm:"size(36);index"`
	Kind            string     `orm:"size(16)"`
	Name            string     `orm:"size(100)"`
	Currency        string     `orm:"size(3)"`
	Status          string     `orm:"size(16);default(active)"`
	Version         int        `orm:"default(1)"` // optimistic concurrency for edits
	CreatedAt       time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt       time.Time  `orm:"auto_now;type(datetime)"`
	ArchivedAt      *time.Time `orm:"null;type(datetime)"`
}

type WalletResponseDTO struct {
	StatusCode    int
	Result        *Wallet
	StatusMessage string
}

type WalletsResponseDTO struct {
	StatusCode    int
	Result        []*Wallet
	StatusMessage string
}

type LedgerAccount struct {
	Id           string    `orm:"pk;size(36)"`
	WalletId     *string   `orm:"null;size(36);index"` // nil for system accounts
	Kind         string    `orm:"size(24)"`
	Currency     string    `orm:"size(3)"`
	BalanceMinor int64     `orm:"default(0)"`
	SystemCode   *string   `orm:"null;size(64);unique"` // e.g. "external_clearing:GHS"
	Status       string    `orm:"size(16);default(active)"`
	CreatedAt    time.Time `orm:"auto_now_add;type(datetime)"`
	UpdatedAt    time.Time `orm:"auto_now;type(datetime)"`
}

type LedgerAccountResponseDTO struct {
	StatusCode    int
	Result        *LedgerAccount
	StatusMessage string
}

type LedgerAccountsResponseDTO struct {
	StatusCode    int
	Result        []*LedgerAccount
	StatusMessage string
}

type Pocket struct {
	Id              string     `orm:"pk;size(36)"`
	WalletId        string     `orm:"size(36)"`
	AccountId       string     `orm:"size(36);unique"`
	Name            string     `orm:"size(60)"`
	Purpose         string     `orm:"size(255)"`
	Color           string     `orm:"size(16)"`   // hex like "#3B82F6" or a palette token
	GoalAmountMinor *int64     `orm:"null"`       // optional savings goal
	SortOrder       int        `orm:"default(0)"` // display order in the UI
	Status          string     `orm:"size(16);default(active)"`
	Version         int        `orm:"default(1)"`
	CreatedAt       time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt       time.Time  `orm:"auto_now;type(datetime)"`
	ArchivedAt      *time.Time `orm:"null;type(datetime)"`
}

type PocketResponseDTO struct {
	StatusCode    int
	Result        *Pocket
	StatusMessage string
}

type PocketsResponseDTO struct {
	StatusCode    int
	Result        []*Pocket
	StatusMessage string
}

type WalletMember struct {
	Id         string     `orm:"pk;size(36)"`
	WalletId   string     `orm:"size(36)"`
	CustomerId string     `orm:"size(36);index"` // "list wallets I belong to"
	Role       string     `orm:"size(16)"`
	Status     string     `orm:"size(16);default(active)"`
	InvitedBy  *string    `orm:"null;size(36)"`
	JoinedAt   time.Time  `orm:"type(datetime)"`
	RemovedAt  *time.Time `orm:"null;type(datetime)"`
	Version    int        `orm:"default(1)"`
	CreatedAt  time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt  time.Time  `orm:"auto_now;type(datetime)"`
}

type WalletMemberResponseDTO struct {
	StatusCode    int
	Result        *WalletMember
	StatusMessage string
}

type WalletMembersResponseDTO struct {
	StatusCode    int
	Result        []*WalletMember
	StatusMessage string
}

type WalletInvitation struct {
	Id                string     `orm:"pk;size(36)"`
	WalletId          string     `orm:"size(36);index"`
	InvitedBy         string     `orm:"size(36)"`
	InviteeCustomerId *string    `orm:"null;size(36)"`        // set when the invitee is a known customer
	InviteeContact    *string    `orm:"null;size(255)"`       // normalized phone/email as entered
	TokenHash         *string    `orm:"null;size(64);unique"` // for shareable invite links; store a hash, never the token
	Role              string     `orm:"size(16)"`
	Status            string     `orm:"size(16);default(pending)"`
	ExpiresAt         time.Time  `orm:"type(datetime)"`
	RespondedAt       *time.Time `orm:"null;type(datetime)"`
	CreatedAt         time.Time  `orm:"auto_now_add;type(datetime)"`
}

type WalletInvitationResponseDTO struct {
	StatusCode    int
	Result        *WalletInvitation
	StatusMessage string
}

type WalletInvitationsResponseDTO struct {
	StatusCode    int
	Result        []*WalletInvitation
	StatusMessage string
}

type AllocationRule struct {
	Id        string    `orm:"pk;size(36)"`
	WalletId  string    `orm:"size(36)"`
	Mode      string    `orm:"size(24)"`
	IsActive  bool      `orm:"default(true)"`
	Version   int       `orm:"default(1)"` // increments per wallet
	CreatedBy string    `orm:"size(36)"`
	CreatedAt time.Time `orm:"auto_now_add;type(datetime)"`
}

type AllocationRuleResponseDTO struct {
	StatusCode    int
	Result        *AllocationRule
	StatusMessage string
}

type AllocationRulesResponseDTO struct {
	StatusCode    int
	Result        []*AllocationRule
	StatusMessage string
}

type AllocationRuleItem struct {
	Id               int64  `orm:"auto;pk"`
	RuleId           string `orm:"size(36);index"`
	PocketId         string `orm:"size(36)"`
	Priority         int    `orm:"default(0)"`
	PercentBp        *int   `orm:"null"`
	FixedAmountMinor *int64 `orm:"null"`
	FillToGoal       bool   `orm:"default(false)"`
}

type AllocationRuleItemResponseDTO struct {
	StatusCode    int
	Result        *AllocationRuleItem
	StatusMessage string
}

type AllocationRuleItemsResponseDTO struct {
	StatusCode    int
	Result        []*AllocationRuleItem
	StatusMessage string
}

// JournalEntry is one business transaction (a deposit, a transfer, ...).
// Its Postings always sum to zero. Rows are never deleted; mistakes are
// corrected with a new entry of type "reversal" that sets ReversesEntryId.
// This is also what the app shows as a line in transaction history.
type JournalEntry struct {
	Id              string     `orm:"pk;size(36)"`
	WalletId        string     `orm:"size(36)"`
	Type            string     `orm:"size(24)"`
	Status          string     `orm:"size(16)"`
	AmountMinor     int64      // gross amount shown in history (always positive)
	Currency        string     `orm:"size(3)"`
	InitiatedBy     string     `orm:"size(36)"` // customer ID, or "system"
	IdempotencyKey  string     `orm:"size(100)"`
	FundingSourceId *string    `orm:"null;size(36)"`
	ExternalRef     *string    `orm:"null;size(100);index"` // payment intent / provider reference
	ReversesEntryId *string    `orm:"null;size(36)"`
	RuleId          *string    `orm:"null;size(36)"` // allocation rule applied, if any
	RuleVersion     *int       `orm:"null"`
	Description     string     `orm:"size(255)"`
	Metadata        *string    `orm:"null;type(jsonb)"` // e.g. pocket name snapshots, skipped pockets
	PostedAt        *time.Time `orm:"null;type(datetime)"`
	CreatedAt       time.Time  `orm:"auto_now_add;type(datetime)"`
}

type JournalEntryResponseDTO struct {
	StatusCode    int
	Result        *JournalEntry
	StatusMessage string
}

type JournalEntriesResponseDTO struct {
	StatusCode    int
	Result        []*JournalEntry
	StatusMessage string
}

// Posting is one ledger line: money in (+) or out (-) of one account.
// Append-only: the application's DB role should have no UPDATE or DELETE on
// this table.
type Posting struct {
	Id                int64     `orm:"auto;pk"`
	EntryId           string    `orm:"size(36);index"`
	AccountId         string    `orm:"size(36)"`
	WalletId          string    `orm:"size(36)"` // copied from the entry for fast history queries
	AmountMinor       int64     // signed; never zero
	Currency          string    `orm:"size(3)"`
	BalanceAfterMinor *int64    `orm:"null"` // nil for system accounts (not balance-tracked)
	CreatedAt         time.Time `orm:"auto_now_add;type(datetime)"`
}

type PostingResponseDTO struct {
	StatusCode    int
	Result        *Posting
	StatusMessage string
}

type PostingsResponseDTO struct {
	StatusCode    int
	Result        []*Posting
	StatusMessage string
}
