// Package repository holds every SQL statement in wallet-service. Functions
// take the open transaction (Tx) so that a use case, owned by the services
// package, is exactly one database transaction.
//
// Rules this package follows:
//   - Nullable values are converted to untyped nil before reaching Raw():
//     Beego panics on typed nil pointers (see nsp, nip, n64, ntime).
//   - Locks are always taken in the same order: wallet row, then member row,
//     then ledger accounts sorted by ID. That order prevents deadlocks.
//   - Ledger postings are never updated or deleted (the database refuses).
package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/beego/beego/v2/client/orm"
	"github.com/lib/pq"
)

// Tx is an open database transaction.
type Tx = orm.TxOrmer

// InTx runs fn in a transaction (READ COMMITTED). It commits when fn returns
// nil and rolls back on any error or panic.
func InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
	return orm.NewOrm().DoTxWithCtx(ctx, fn)
}

func ormNew() orm.Ormer { return orm.NewOrm() }

// IsNoRows reports whether err means "the query matched no row".
func IsNoRows(err error) bool { return errors.Is(err, orm.ErrNoRows) }

func pgErr(err error) *pq.Error {
	var pe *pq.Error
	if errors.As(err, &pe) {
		return pe
	}
	return nil
}

// IsUniqueViolation reports a unique-constraint failure; constraint "" matches any.
func IsUniqueViolation(err error, constraint string) bool {
	pe := pgErr(err)
	return pe != nil && pe.Code == "23505" && (constraint == "" || pe.Constraint == constraint)
}

// IsCheckViolation reports a CHECK-constraint failure; constraint "" matches any.
func IsCheckViolation(err error, constraint string) bool {
	pe := pgErr(err)
	return pe != nil && pe.Code == "23514" && (constraint == "" || pe.Constraint == constraint)
}

// Nullable-argument helpers.
func nsp(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nip(p *int) any {
	if p == nil {
		return nil
	}
	return int64(*p)
}

func n64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func ntime(p *time.Time) any {
	if p == nil {
		return nil
	}
	return *p
}

// ts formats a time for a "?::timestamptz" placeholder with microsecond
// precision. Beego sends time.Time arguments with whole seconds only, which
// silently breaks cursor comparisons and expiry checks, so times are always
// passed as text and cast in SQL.
func ts(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05.999999-07") }

// nstr turns "" into NULL.
func nstr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// njson turns an empty JSON byte slice into NULL, otherwise a string for a ?::jsonb cast.
func njson(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

func exec(tx Tx, query string, args ...any) (int64, error) {
	res, err := tx.Raw(query, args...).Exec()
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// placeholders returns "?,?,?" for n arguments.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func idsToArgs(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// AccessLock says how GetAccess locks the wallet and caller's membership.
type AccessLock int

const (
	// AccessRead takes no lock (plain reads).
	AccessRead AccessLock = iota
	// AccessShare locks the wallet row and caller's member row FOR SHARE: many
	// money movements can run together, but archiving the wallet or removing
	// the caller must wait for them (and vice versa).
	AccessShare
	// AccessExclusive locks the wallet row FOR UPDATE (wallet-level changes
	// such as archiving, rule replacement, ownership transfer).
	AccessExclusive
)
