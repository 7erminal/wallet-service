// Package models contains the Beego ORM models for wallet-service (PostgreSQL).
//
// The authoritative schema, including every constraint, index and trigger, is
// migrations/20261213_001_init.up.sql. These structs describe the same tables
// for Beego; do not use orm.RunSyncdb to create or alter tables.
//
// Conventions:
//   - IDs are application-generated UUID strings (ledger lines and log-style
//     tables use BIGSERIAL int64 IDs).
//   - Money is ALWAYS int64 minor units plus an ISO 4217 currency code.
//   - Percentages are basis points: 10000 = 100%.
//   - Relationships are plain ID columns, not rel(fk): the ledger uses
//     explicit SQL with row locks, and plain IDs keep the ORM from lazy-loading
//     or cascading anything. Foreign keys live in the migration.
//   - Nullable columns are pointers. When passing them to Raw(), convert them
//     to untyped nil first (see repository helpers): Beego panics on typed nil
//     pointer arguments.
package models

import (
	"time"

	"github.com/beego/beego/v2/client/orm"
)

func init() {
	orm.DefaultTimeLoc = time.UTC
	orm.RegisterModel(
		new(Wallet),
		new(LedgerAccount),
		new(Pocket),
		new(WalletMember),
		new(WalletInvitation),
		new(AllocationRule),
		new(AllocationRuleItem),
		new(JournalEntry),
		new(Posting),
		new(IdempotencyRecord),
		new(OutboxEvent),
		new(AuditLog),
		new(FundingSource),
	)
}

// Enum values (stored as short strings; the migration has matching CHECKs).
const (
	WalletKindPersonal = "personal"
	WalletKindShared   = "shared"

	WalletStatusActive   = "active"
	WalletStatusArchived = "archived"

	AccountKindMain             = "main"
	AccountKindPocket           = "pocket"
	AccountKindWithdrawalHold   = "withdrawal_hold"
	AccountKindExternalClearing = "external_clearing"

	AccountStatusActive = "active"
	AccountStatusClosed = "closed"

	PocketStatusActive   = "active"
	PocketStatusArchived = "archived"

	MemberStatusActive  = "active"
	MemberStatusRemoved = "removed"

	InvitationPending  = "pending"
	InvitationAccepted = "accepted"
	InvitationDeclined = "declined"
	InvitationRevoked  = "revoked"
	InvitationExpired  = "expired"

	EntryTypeDeposit           = "deposit"
	EntryTypeWithdrawal        = "withdrawal"
	EntryTypeWithdrawalSettle  = "withdrawal_settle"
	EntryTypeWithdrawalRelease = "withdrawal_release"
	EntryTypeTransfer          = "transfer"
	EntryTypePocketSweep       = "pocket_sweep"
	EntryTypeReversal          = "reversal"

	EntryStatusPending  = "pending"
	EntryStatusPosted   = "posted"
	EntryStatusReversed = "reversed"

	IdempotencyCompleted = "completed"

	FundingKindCard        = "card"
	FundingKindMobileMoney = "mobile_money"
	FundingKindBankAccount = "bank_account"
)

// Wallet is a personal or shared container for a main balance and pockets.
// Authorization comes from WalletMember; OwnerCustomerId is a convenience copy
// kept in step with the owner membership by ownership transfers.
type Wallet struct {
	Id              string     `orm:"pk;size(36)"`
	OwnerCustomerId string     `orm:"size(36);index"`
	Kind            string     `orm:"size(16)"`
	Name            string     `orm:"size(100)"`
	Currency        string     `orm:"size(3)"`
	Status          string     `orm:"size(16);default(active)"`
	Version         int        `orm:"default(1)"`
	CreatedAt       time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt       time.Time  `orm:"auto_now;type(datetime)"`
	ArchivedAt      *time.Time `orm:"null;type(datetime)"`
}

func (w *Wallet) TableName() string { return "wallets" }

// LedgerAccount is a bucket that holds money: one "main" per wallet, one per
// pocket, and one "external_clearing" system account per currency.
// BalanceMinor is the cached running total of the account's postings.
type LedgerAccount struct {
	Id           string    `orm:"pk;size(36)"`
	WalletId     *string   `orm:"null;size(36);index"`
	Kind         string    `orm:"size(24)"`
	Currency     string    `orm:"size(3)"`
	BalanceMinor int64     `orm:"default(0)"`
	SystemCode   *string   `orm:"null;size(64);unique"`
	Status       string    `orm:"size(16);default(active)"`
	CreatedAt    time.Time `orm:"auto_now_add;type(datetime)"`
	UpdatedAt    time.Time `orm:"auto_now;type(datetime)"`
}

func (a *LedgerAccount) TableName() string { return "ledger_accounts" }

// Pocket holds the display details; the money lives in AccountId's account.
type Pocket struct {
	Id              string     `orm:"pk;size(36)"`
	WalletId        string     `orm:"size(36)"`
	AccountId       string     `orm:"size(36);unique"`
	Name            string     `orm:"size(60)"`
	Purpose         string     `orm:"size(255)"`
	Color           string     `orm:"size(16)"`
	GoalAmountMinor *int64     `orm:"null"`
	SortOrder       int        `orm:"default(0)"`
	Status          string     `orm:"size(16);default(active)"`
	Version         int        `orm:"default(1)"`
	CreatedAt       time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt       time.Time  `orm:"auto_now;type(datetime)"`
	ArchivedAt      *time.Time `orm:"null;type(datetime)"`
}

func (p *Pocket) TableName() string { return "pockets" }

// WalletMember grants a customer a role on a wallet. Removed members keep their
// row (Status = removed) so history can still say who did what.
type WalletMember struct {
	Id         string     `orm:"pk;size(36)"`
	WalletId   string     `orm:"size(36)"`
	CustomerId string     `orm:"size(36);index"`
	Role       string     `orm:"size(16)"`
	Status     string     `orm:"size(16);default(active)"`
	InvitedBy  *string    `orm:"null;size(36)"`
	JoinedAt   time.Time  `orm:"type(datetime)"`
	RemovedAt  *time.Time `orm:"null;type(datetime)"`
	Version    int        `orm:"default(1)"`
	CreatedAt  time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt  time.Time  `orm:"auto_now;type(datetime)"`
}

func (m *WalletMember) TableName() string { return "wallet_members" }

func (m *WalletMember) TableUnique() [][]string { return [][]string{{"WalletId", "CustomerId"}} }

// WalletInvitation is a pending offer to join a shared wallet.
type WalletInvitation struct {
	Id                string     `orm:"pk;size(36)"`
	WalletId          string     `orm:"size(36);index"`
	InvitedBy         string     `orm:"size(36)"`
	InviteeCustomerId *string    `orm:"null;size(36)"`
	InviteeContact    *string    `orm:"null;size(255)"`
	TokenHash         *string    `orm:"null;size(64);unique"`
	Role              string     `orm:"size(16)"`
	Status            string     `orm:"size(16);default(pending)"`
	ExpiresAt         time.Time  `orm:"type(datetime)"`
	RespondedAt       *time.Time `orm:"null;type(datetime)"`
	CreatedAt         time.Time  `orm:"auto_now_add;type(datetime)"`
}

func (i *WalletInvitation) TableName() string { return "wallet_invitations" }

// AllocationRule is immutable once written: replacing a wallet's rule
// deactivates the old row and inserts a new one with Version+1, so every
// journal entry points at the exact rule it used.
type AllocationRule struct {
	Id        string    `orm:"pk;size(36)"`
	WalletId  string    `orm:"size(36)"`
	Mode      string    `orm:"size(24)"`
	IsActive  bool      `orm:"default(true)"`
	Version   int       `orm:"default(1)"`
	CreatedBy string    `orm:"size(36)"`
	CreatedAt time.Time `orm:"auto_now_add;type(datetime)"`
}

func (r *AllocationRule) TableName() string { return "allocation_rules" }

func (r *AllocationRule) TableUnique() [][]string { return [][]string{{"WalletId", "Version"}} }

// AllocationRuleItem is one pocket's share of a rule (see domain.RuleItem).
type AllocationRuleItem struct {
	Id               int64  `orm:"auto;pk"`
	RuleId           string `orm:"size(36);index"`
	PocketId         string `orm:"size(36)"`
	Priority         int    `orm:"default(0)"`
	PercentBp        *int   `orm:"null"`
	FixedAmountMinor *int64 `orm:"null"`
	FillToGoal       bool   `orm:"default(false)"`
}

func (it *AllocationRuleItem) TableName() string { return "allocation_rule_items" }

func (it *AllocationRuleItem) TableUnique() [][]string { return [][]string{{"RuleId", "PocketId"}} }

// JournalEntry is one business transaction (a deposit, a transfer, ...) and is
// what transaction history shows. Its postings always sum to zero. Rows are
// never deleted; mistakes are corrected with a "reversal" entry.
type JournalEntry struct {
	Id              string     `orm:"pk;size(36)"`
	WalletId        string     `orm:"size(36)"`
	Type            string     `orm:"size(24)"`
	Status          string     `orm:"size(16)"`
	AmountMinor     int64      // gross amount shown in history, always positive
	Currency        string     `orm:"size(3)"`
	InitiatedBy     string     `orm:"size(36)"`
	IdempotencyKey  string     `orm:"size(128)"` // "<customer_id>:<Idempotency-Key>"
	FundingSourceId *string    `orm:"null;size(36)"`
	ExternalRef     *string    `orm:"null;size(100);index"`
	ReversesEntryId *string    `orm:"null;size(36)"`
	RuleId          *string    `orm:"null;size(36)"`
	RuleVersion     *int       `orm:"null"`
	Description     string     `orm:"size(255)"`
	Metadata        *string    `orm:"null;type(jsonb)"`
	PostedAt        *time.Time `orm:"null;type(datetime)"`
	CreatedAt       time.Time  `orm:"auto_now_add;type(datetime)"`
}

func (e *JournalEntry) TableName() string { return "journal_entries" }

func (e *JournalEntry) TableUnique() [][]string { return [][]string{{"WalletId", "IdempotencyKey"}} }

// Posting is one immutable ledger line: money in (+) or out (-) of an account.
// The database rejects UPDATE and DELETE on this table.
type Posting struct {
	Id                int64     `orm:"auto;pk"`
	EntryId           string    `orm:"size(36);index"`
	AccountId         string    `orm:"size(36)"`
	WalletId          string    `orm:"size(36)"`
	AmountMinor       int64     // signed, never zero
	Currency          string    `orm:"size(3)"`
	BalanceAfterMinor *int64    `orm:"null"` // nil for system accounts (not balance-tracked)
	CreatedAt         time.Time `orm:"auto_now_add;type(datetime)"`
}

func (p *Posting) TableName() string { return "postings" }

// IdempotencyRecord remembers the response to a request so a retry with the
// same key gets the same answer instead of a second effect.
type IdempotencyRecord struct {
	Id           int64     `orm:"auto;pk"`
	Scope        string    `orm:"size(150)"`
	IdemKey      string    `orm:"size(100)"`
	RequestHash  string    `orm:"size(64)"`
	Status       string    `orm:"size(16)"`
	ResponseCode int       `orm:"default(0)"`
	ResponseBody *string   `orm:"null;type(jsonb)"`
	CreatedAt    time.Time `orm:"auto_now_add;type(datetime)"`
	ExpiresAt    time.Time `orm:"type(datetime);index"`
}

func (r *IdempotencyRecord) TableName() string { return "idempotency_records" }

func (r *IdempotencyRecord) TableUnique() [][]string { return [][]string{{"Scope", "IdemKey"}} }

// OutboxEvent is written in the same transaction as the change it describes
// and published later by the relay. EventId lets consumers drop duplicates.
type OutboxEvent struct {
	Id            int64      `orm:"auto;pk"`
	EventId       string     `orm:"size(36);unique"`
	AggregateType string     `orm:"size(32)"`
	AggregateId   string     `orm:"size(36)"`
	EventType     string     `orm:"size(100)"`
	Payload       string     `orm:"type(jsonb)"`
	Attempts      int        `orm:"default(0)"`
	LastError     *string    `orm:"null;type(text)"`
	CreatedAt     time.Time  `orm:"auto_now_add;type(datetime)"`
	PublishedAt   *time.Time `orm:"null;type(datetime)"`
}

func (o *OutboxEvent) TableName() string { return "outbox_events" }

// AuditLog records non-money changes (rename, rule replaced, role changed...).
// Money movements are audited by the ledger itself.
type AuditLog struct {
	Id              int64     `orm:"auto;pk"`
	ActorCustomerId string    `orm:"size(36);index"`
	WalletId        *string   `orm:"null;size(36)"`
	Action          string    `orm:"size(64)"`
	TargetType      string    `orm:"size(32)"`
	TargetId        string    `orm:"size(36)"`
	Before          *string   `orm:"null;type(jsonb)"`
	After           *string   `orm:"null;type(jsonb)"`
	RequestId       string    `orm:"size(64)"`
	CreatedAt       time.Time `orm:"auto_now_add;type(datetime)"`
}

func (a *AuditLog) TableName() string { return "audit_logs" }

// FundingSource is for VIRTUAL budgeting only: a user-entered label for a card
// or mobile-money wallet. Never store card numbers. When real payments arrive,
// payment instruments move to payment-service and this table goes away.
type FundingSource struct {
	Id         string     `orm:"pk;size(36)"`
	CustomerId string     `orm:"size(36);index"`
	Kind       string     `orm:"size(24)"`
	Label      string     `orm:"size(100)"`
	Provider   string     `orm:"size(50)"`
	Last4      *string    `orm:"null;size(4)"`
	Status     string     `orm:"size(16);default(active)"`
	CreatedAt  time.Time  `orm:"auto_now_add;type(datetime)"`
	UpdatedAt  time.Time  `orm:"auto_now;type(datetime)"`
	ArchivedAt *time.Time `orm:"null;type(datetime)"`
}

func (f *FundingSource) TableName() string { return "funding_sources" }
