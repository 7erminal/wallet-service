package test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"sync"
	"testing"

	"github.com/beego/beego/v2/client/orm"
	_ "github.com/lib/pq"

	"wallet_service/domain"
	"wallet_service/observability"
	"wallet_service/services"
	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// These tests need a real PostgreSQL. Point WALLET_TEST_DB_URL at an EMPTY,
// disposable database, for example:
//
//	WALLET_TEST_DB_URL="postgres://wallet:wallet@127.0.0.1:5432/wallet_test?sslmode=disable" go test ./tests/...
//
// The schema is applied automatically when missing and every table is
// TRUNCATED before each test, so never point this at a database you care about.
// Without the variable the database tests are skipped.

var (
	dbOnce sync.Once
	dbErr  error
	admin  *sql.DB
)

func testDSN() string { return os.Getenv("WALLET_TEST_DB_URL") }

func requireDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := testDSN()
	if dsn == "" {
		t.Skip("WALLET_TEST_DB_URL not set; skipping database tests")
	}
	dbOnce.Do(func() {
		admin, dbErr = sql.Open("postgres", dsn)
		if dbErr != nil {
			return
		}
		if dbErr = admin.Ping(); dbErr != nil {
			return
		}
		var reg sql.NullString
		if dbErr = admin.QueryRow(`SELECT to_regclass('public.wallets')::text`).Scan(&reg); dbErr != nil {
			return
		}
		if !reg.Valid {
			var up []byte
			up, dbErr = os.ReadFile("../migrations/20261213_001_init.up.sql")
			if dbErr != nil {
				return
			}
			if _, dbErr = admin.Exec(string(up)); dbErr != nil {
				return
			}
		}
		dbErr = orm.RegisterDataBase("default", "postgres", dsn)
		if dbErr == nil {
			orm.SetMaxOpenConns("default", 40)
		}
	})
	if dbErr != nil {
		t.Fatalf("test database setup failed: %v", dbErr)
	}
	if _, err := admin.Exec(`TRUNCATE wallets, ledger_accounts, pockets, wallet_members, wallet_invitations,
	    allocation_rules, allocation_rule_items, funding_sources, journal_entries, postings,
	    idempotency_records, outbox_events, audit_logs RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return admin
}

func newSvc(t *testing.T) *services.Service {
	t.Helper()
	requireDB(t)
	return services.New(services.Config{}, nil)
}

func reqCtx() context.Context {
	return observability.WithIDs(context.Background(), observability.NewIDs("", "", ""))
}

func fatalIf(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func wantCode(t *testing.T, err error, e *domain.Error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %q, got success", e.Code)
	}
	de, ok := err.(*domain.Error)
	if !ok {
		t.Fatalf("expected domain error %q, got %T: %v", e.Code, err, err)
	}
	if de.Code != e.Code {
		t.Fatalf("expected error %q, got %q (%s)", e.Code, de.Code, de.Message)
	}
}

var keySeq int64
var keyMu sync.Mutex

func newKey() string {
	keyMu.Lock()
	defer keyMu.Unlock()
	keySeq++
	return "key-" + itoa(keySeq) + "-" + domain.NewUUID()[:8]
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func i64(v int64) *int64  { return &v }
func ip(v int) *int       { return &v }
func sp(v string) *string { return &v }

func mkWallet(t *testing.T, s *services.Service, owner, kind string) *responses.WalletSummary {
	t.Helper()
	w, err := s.CreateWallet(reqCtx(), owner, &requests.CreateWalletRequest{Name: "Test wallet", Currency: "GHS", Kind: kind})
	fatalIf(t, err)
	return w
}

func mkPocket(t *testing.T, s *services.Service, owner, wid, name string, goal *int64) *responses.PocketWithBalance {
	t.Helper()
	p, err := s.CreatePocket(reqCtx(), owner, wid, &requests.CreatePocketRequest{Name: name, Color: "teal", GoalAmountMinor: goal})
	fatalIf(t, err)
	return p
}

func deposit(s *services.Service, who, wid string, amount int64) (*services.Outcome, error) {
	return s.Deposit(reqCtx(), who, wid, newKey(), &requests.DepositRequest{AmountMinor: amount})
}

func detail(t *testing.T, o *services.Outcome) responses.TransactionDetail {
	t.Helper()
	var d responses.TransactionDetail
	if err := json.Unmarshal(o.Body, &d); err != nil {
		t.Fatalf("decode outcome: %v (%s)", err, o.Body)
	}
	return d
}

func walletDetail(t *testing.T, s *services.Service, who, wid string) *responses.WalletDetail {
	t.Helper()
	d, err := s.GetWallet(reqCtx(), who, wid)
	fatalIf(t, err)
	return d
}

func pocketBalance(d *responses.WalletDetail, id string) int64 {
	for _, p := range d.Pockets {
		if p.Id == id {
			return p.BalanceMinor
		}
	}
	return -1
}

// assertLedgerSound runs the reconciliation checks: cached balances equal the
// sum of postings, every entry sums to zero, and the whole ledger sums to zero.
func assertLedgerSound(t *testing.T, s *services.Service) {
	t.Helper()
	m, err := s.Reconcile(reqCtx())
	fatalIf(t, err)
	if len(m) != 0 {
		t.Fatalf("ledger mismatches: %+v", m)
	}
}

func putPercentRule(t *testing.T, s *services.Service, owner, wid string, items map[string]int) {
	t.Helper()
	var its []requests.AllocationRuleItemRequest
	prio := 1
	for id, bp := range items {
		b := bp
		its = append(its, requests.AllocationRuleItemRequest{PocketId: id, Priority: prio, PercentBp: &b})
		prio++
	}
	_, err := s.PutRule(reqCtx(), owner, wid, 0, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage, Items: its})
	fatalIf(t, err)
}

// controllersSvc returns a fresh service for assertions after HTTP calls.
func controllersSvc(t *testing.T) *services.Service {
	t.Helper()
	return services.New(services.Config{}, nil)
}
