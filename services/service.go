// Package services holds the wallet use cases. Each public method is one
// business operation and, for anything that changes data, exactly one database
// transaction: authorization, validation, ledger postings, idempotency record,
// audit row and outbox event all commit or roll back together.
//
// Lock order inside every transaction (this prevents deadlocks):
//
//	wallet row -> caller's member row -> ledger accounts sorted by ID
package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/observability"
	"wallet_service/repository"
)

// Config holds product limits. Zero values are replaced by DefaultConfig.
type Config struct {
	MaxWalletsPerCustomer int
	MaxPocketsPerWallet   int
	MaxMembersPerWallet   int
	MaxFundingSources     int
	InvitationTTL         time.Duration
	IdempotencyTTL        time.Duration
	DefaultPageSize       int
	MaxPageSize           int
	OutboxBatch           int
	OutboxInterval        time.Duration
	ReconcileInterval     time.Duration
	IdempotencyPurgeEvery time.Duration
}

func DefaultConfig() Config {
	return Config{
		MaxWalletsPerCustomer: 20,
		MaxPocketsPerWallet:   30,
		MaxMembersPerWallet:   20,
		MaxFundingSources:     10,
		InvitationTTL:         7 * 24 * time.Hour,
		IdempotencyTTL:        24 * time.Hour,
		DefaultPageSize:       50,
		MaxPageSize:           100,
		OutboxBatch:           50,
		OutboxInterval:        2 * time.Second,
		ReconcileInterval:     time.Hour,
		IdempotencyPurgeEvery: time.Hour,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.MaxWalletsPerCustomer > 0 {
		d.MaxWalletsPerCustomer = c.MaxWalletsPerCustomer
	}
	if c.MaxPocketsPerWallet > 0 {
		d.MaxPocketsPerWallet = c.MaxPocketsPerWallet
	}
	if c.MaxMembersPerWallet > 0 {
		d.MaxMembersPerWallet = c.MaxMembersPerWallet
	}
	if c.MaxFundingSources > 0 {
		d.MaxFundingSources = c.MaxFundingSources
	}
	if c.InvitationTTL > 0 {
		d.InvitationTTL = c.InvitationTTL
	}
	if c.IdempotencyTTL > 0 {
		d.IdempotencyTTL = c.IdempotencyTTL
	}
	if c.DefaultPageSize > 0 {
		d.DefaultPageSize = c.DefaultPageSize
	}
	if c.MaxPageSize > 0 {
		d.MaxPageSize = c.MaxPageSize
	}
	if c.OutboxBatch > 0 {
		d.OutboxBatch = c.OutboxBatch
	}
	if c.OutboxInterval > 0 {
		d.OutboxInterval = c.OutboxInterval
	}
	if c.ReconcileInterval > 0 {
		d.ReconcileInterval = c.ReconcileInterval
	}
	if c.IdempotencyPurgeEvery > 0 {
		d.IdempotencyPurgeEvery = c.IdempotencyPurgeEvery
	}
	return d
}

// Service is the wallet use-case layer. Create it with New.
type Service struct {
	cfg Config
	pub Publisher
	now func() time.Time
}

// New builds a Service. A nil publisher logs events instead of sending them.
func New(cfg Config, pub Publisher) *Service {
	if pub == nil {
		pub = LogPublisher{}
	}
	return &Service{cfg: cfg.withDefaults(), pub: pub, now: func() time.Time { return time.Now().UTC() }}
}

// SetClock replaces the time source (tests only).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Outcome is the result of an idempotent operation. Body is the JSON of the
// result object (not the response envelope); Replayed is true when the answer
// came from a previous identical request.
type Outcome struct {
	Status   int
	Body     json.RawMessage
	Replayed bool
}

// ---- transaction plumbing -------------------------------------------------------------

// inTx runs fn in a read-write transaction and translates database constraint
// failures into business errors.
func (s *Service) inTx(ctx context.Context, fn func(ctx context.Context, tx repository.Tx) error) error {
	return mapDBError(repository.InTx(ctx, fn))
}

func (s *Service) readTx(ctx context.Context, fn func(ctx context.Context, tx repository.Tx) error) error {
	return mapDBError(repository.InReadTx(ctx, fn))
}

// mapDBError turns the handful of constraint violations that mean something to
// a client into domain errors. Everything else passes through unchanged and
// becomes a logged 500.
func mapDBError(err error) error {
	if err == nil {
		return nil
	}
	var de *domain.Error
	if errors.As(err, &de) {
		return err
	}
	switch {
	case repository.IsUniqueViolation(err, "pockets_unique_active_name"):
		return domain.ErrDuplicatePocketName
	case repository.IsUniqueViolation(err, "wallet_invitations_one_pending"):
		return domain.ErrInvitationPending
	case repository.IsCheckViolation(err, "ledger_accounts_no_overdraft"):
		return domain.ErrInsufficientFunds
	}
	return err
}

// access loads and locks the caller's view of a wallet and checks the role.
// Non-members (and unknown wallet IDs) both get wallet_not_found.
func (s *Service) access(tx repository.Tx, walletID, customerID string, mode repository.AccessLock, action domain.Action) (*repository.Access, error) {
	if !domain.IsUUID(walletID) {
		return nil, domain.ErrWalletNotFound
	}
	a, err := repository.GetAccess(tx, walletID, customerID, mode)
	if repository.IsNoRows(err) {
		return nil, domain.ErrWalletNotFound
	}
	if err != nil {
		return nil, err
	}
	if !domain.Can(a.Role, action) {
		return nil, domain.ErrForbidden
	}
	return a, nil
}

func requireActive(a *repository.Access) error {
	if a.Status != models.WalletStatusActive {
		return domain.ErrWalletArchived
	}
	return nil
}

// runIdempotent executes fn at most once per (customer, operation, wallet, key).
//
// Inside ONE transaction it: locks the wallet and checks the role; claims the
// key (a concurrent request with the same key waits here for the first one to
// finish); replays the stored answer if the key was already used with the same
// request; otherwise runs fn, stores its result under the key, and commits.
// Failed attempts store nothing, so the client may retry them with the same key.
func (s *Service) runIdempotent(ctx context.Context, customerID, op, walletID, key string, req any,
	mode repository.AccessLock, action domain.Action,
	fn func(ctx context.Context, tx repository.Tx, a *repository.Access) (int, any, error)) (*Outcome, error) {

	if !domain.IsValidIdempotencyKey(key) {
		return nil, domain.ErrIdempotencyKeyRequired
	}
	hash, err := hashRequest(op, walletID, req)
	if err != nil {
		return nil, err
	}
	scope := customerID + "|" + op + "|" + walletID

	var out *Outcome
	err = s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, mode, action)
		if err != nil {
			return err
		}
		claimed, rec, err := repository.IdemClaim(tx, scope, key, hash, s.now().Add(s.cfg.IdempotencyTTL))
		if err != nil {
			return err
		}
		if !claimed {
			if rec.RequestHash != hash {
				return domain.ErrIdempotencyKeyReused
			}
			if rec.Status != models.IdempotencyCompleted || rec.ResponseBody == nil {
				return domain.ErrConcurrentUpdate
			}
			out = &Outcome{Status: rec.ResponseCode, Body: json.RawMessage(*rec.ResponseBody), Replayed: true}
			return nil
		}
		status, result, err := fn(ctx, tx, a)
		if err != nil {
			return err
		}
		body, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if err := repository.IdemComplete(tx, scope, key, status, body); err != nil {
			return err
		}
		out = &Outcome{Status: status, Body: body}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// hashRequest fingerprints the operation, wallet and request body so a reused
// key with different content is detected. Struct field order is fixed, so the
// JSON is deterministic.
func hashRequest(op, walletID string, req any) (string, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(op))
	h.Write([]byte{0})
	h.Write([]byte(walletID))
	h.Write([]byte{0})
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- audit and outbox helpers ---------------------------------------------------------------

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// audit records a non-money change. before/after may be nil.
func (s *Service) audit(ctx context.Context, tx repository.Tx, actor, walletID, action, targetType, targetID string, before, after any) error {
	var b, a []byte
	if before != nil {
		b = mustJSON(before)
	}
	if after != nil {
		a = mustJSON(after)
	}
	return repository.AuditInsert(tx, actor, walletID, action, targetType, targetID, b, a, observability.RequestIDFrom(ctx))
}

// emit writes an outbox event in the caller's transaction. The payload carries
// the trace IDs of the request that caused it, so a consumer's logs can be
// joined to this request's logs. Payloads hold IDs and amounts, never names or
// contact details.
func (s *Service) emit(ctx context.Context, tx repository.Tx, aggregateType, aggregateID, eventType string, data map[string]any) error {
	eventID := domain.NewUUID()
	payload := map[string]any{
		"event_id":    eventID,
		"event_type":  eventType,
		"occurred_at": s.now().Format(time.RFC3339Nano),
		"data":        data,
	}
	if ids, ok := observability.IDsFrom(ctx); ok {
		payload["trace"] = ids.ToMap()
	}
	return repository.OutboxInsert(tx, eventID, aggregateType, aggregateID, eventType, mustJSON(payload))
}

func (s *Service) pageSize(n int) int {
	if n <= 0 {
		return s.cfg.DefaultPageSize
	}
	if n > s.cfg.MaxPageSize {
		return s.cfg.MaxPageSize
	}
	return n
}

// entryKey is the journal's per-wallet unique idempotency key. It includes the
// operation so the same client key can be used for different operations.
func entryKey(customerID, op, key string) string { return fmt.Sprintf("%s:%s:%s", customerID, op, key) }

// errCode returns the business error code, or "internal" for unexpected errors
// (whose details are logged by the controller, not here).
func errCode(err error) string {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Code
	}
	return "internal"
}
