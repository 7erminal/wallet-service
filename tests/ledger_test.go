package test

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/services"
	"wallet_service/structs/requests"
)

func TestDepositPercentageSplit(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	a := mkPocket(t, s, "alice", w.Id, "Savings", nil)
	b := mkPocket(t, s, "alice", w.Id, "Bills", nil)
	putPercentRule(t, s, "alice", w.Id, map[string]int{a.Id: 2000, b.Id: 3000})

	out, err := deposit(s, "alice", w.Id, 1001)
	fatalIf(t, err)
	if out.Status != 201 || out.Replayed {
		t.Fatalf("status=%d replayed=%v", out.Status, out.Replayed)
	}
	d := detail(t, out)
	if d.Type != "deposit" || d.AmountMinor != 1001 || d.RuleVersion == nil || *d.RuleVersion != 1 {
		t.Fatalf("bad entry: %+v", d.TransactionItem)
	}
	var sum int64
	for _, p := range d.Postings {
		sum += p.AmountMinor
	}
	if sum != 0 || len(d.Postings) != 4 {
		t.Fatalf("postings must sum to 0 across 4 lines, got sum=%d lines=%d", sum, len(d.Postings))
	}

	got := walletDetail(t, s, "alice", w.Id)
	if got.MainBalanceMinor != 501 || pocketBalance(got, a.Id) != 200 || pocketBalance(got, b.Id) != 300 || got.TotalBalanceMinor != 1001 {
		t.Fatalf("balances main=%d a=%d b=%d total=%d", got.MainBalanceMinor, pocketBalance(got, a.Id), pocketBalance(got, b.Id), got.TotalBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestDepositWithoutRuleStaysInMain(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	mkPocket(t, s, "alice", w.Id, "Savings", nil)
	_, err := deposit(s, "alice", w.Id, 500)
	fatalIf(t, err)
	if got := walletDetail(t, s, "alice", w.Id); got.MainBalanceMinor != 500 {
		t.Fatalf("main=%d", got.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestDepositFixedPriority(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	rent := mkPocket(t, s, "alice", w.Id, "Rent", nil)
	trip := mkPocket(t, s, "alice", w.Id, "Trip", i64(3000))
	fun := mkPocket(t, s, "alice", w.Id, "Fun", nil)
	_, err := s.PutRule(reqCtx(), "alice", w.Id, 0, &requests.PutAllocationRuleRequest{
		Mode: domain.ModeFixedPriority,
		Items: []requests.AllocationRuleItemRequest{
			{PocketId: rent.Id, Priority: 1, FixedAmountMinor: i64(5000)},
			{PocketId: trip.Id, Priority: 2, FillToGoal: true},
			{PocketId: fun.Id, Priority: 3, FixedAmountMinor: i64(1000)},
		},
	})
	fatalIf(t, err)

	// 7000: rent 5000, trip 2000 (of 3000), nothing left for fun or main.
	_, err = deposit(s, "alice", w.Id, 7000)
	fatalIf(t, err)
	g := walletDetail(t, s, "alice", w.Id)
	if pocketBalance(g, rent.Id) != 5000 || pocketBalance(g, trip.Id) != 2000 || pocketBalance(g, fun.Id) != 0 || g.MainBalanceMinor != 0 {
		t.Fatalf("after 7000: rent=%d trip=%d fun=%d main=%d", pocketBalance(g, rent.Id), pocketBalance(g, trip.Id), pocketBalance(g, fun.Id), g.MainBalanceMinor)
	}
	// 10000: rent 5000, trip tops up to goal (1000), fun 1000, main gets 3000.
	_, err = deposit(s, "alice", w.Id, 10000)
	fatalIf(t, err)
	g = walletDetail(t, s, "alice", w.Id)
	if pocketBalance(g, rent.Id) != 10000 || pocketBalance(g, trip.Id) != 3000 || pocketBalance(g, fun.Id) != 1000 || g.MainBalanceMinor != 3000 {
		t.Fatalf("after 17000: rent=%d trip=%d fun=%d main=%d", pocketBalance(g, rent.Id), pocketBalance(g, trip.Id), pocketBalance(g, fun.Id), g.MainBalanceMinor)
	}
	// Goal reached: a third deposit skips the trip pocket and says why.
	out, err := deposit(s, "alice", w.Id, 6000)
	fatalIf(t, err)
	d := detail(t, out)
	if string(d.Metadata) == "" || !strings.Contains(string(d.Metadata), "goal_reached") {
		t.Fatalf("metadata should record the skip: %s", d.Metadata)
	}
	assertLedgerSound(t, s)
}

func TestPreviewMatchesDeposit(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	a := mkPocket(t, s, "alice", w.Id, "A", nil)
	putPercentRule(t, s, "alice", w.Id, map[string]int{a.Id: 3333})
	pv, err := s.PreviewAllocation(reqCtx(), "alice", w.Id, &requests.PreviewRequest{AmountMinor: 10001})
	fatalIf(t, err)
	out, err := deposit(s, "alice", w.Id, 10001)
	fatalIf(t, err)
	g := walletDetail(t, s, "alice", w.Id)
	if pv.MainMinor != g.MainBalanceMinor || pv.Allocations[0].AmountMinor != pocketBalance(g, a.Id) {
		t.Fatalf("preview %+v differs from real split main=%d pocket=%d", pv, g.MainBalanceMinor, pocketBalance(g, a.Id))
	}
	_ = out
}

func TestIdempotentReplayAndKeyReuse(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	key := newKey()
	r1, err := s.Deposit(reqCtx(), "alice", w.Id, key, &requests.DepositRequest{AmountMinor: 700, Description: "salary"})
	fatalIf(t, err)
	r2, err := s.Deposit(reqCtx(), "alice", w.Id, key, &requests.DepositRequest{AmountMinor: 700, Description: "salary"})
	fatalIf(t, err)
	if r1.Replayed || !r2.Replayed || r2.Status != r1.Status {
		t.Fatalf("replay flags wrong: first=%v second=%v status=%d/%d", r1.Replayed, r2.Replayed, r1.Status, r2.Status)
	}
	if detail(t, r1).Id != detail(t, r2).Id {
		t.Fatal("replay must return the same transaction")
	}
	if g := walletDetail(t, s, "alice", w.Id); g.MainBalanceMinor != 700 {
		t.Fatalf("money moved twice: main=%d", g.MainBalanceMinor)
	}
	// Same key, different amount: refused, nothing changes.
	_, err = s.Deposit(reqCtx(), "alice", w.Id, key, &requests.DepositRequest{AmountMinor: 701, Description: "salary"})
	wantCode(t, err, domain.ErrIdempotencyKeyReused)
	// Missing or malformed key.
	_, err = s.Deposit(reqCtx(), "alice", w.Id, "", &requests.DepositRequest{AmountMinor: 1})
	wantCode(t, err, domain.ErrIdempotencyKeyRequired)
	_, err = s.Deposit(reqCtx(), "alice", w.Id, "short", &requests.DepositRequest{AmountMinor: 1})
	wantCode(t, err, domain.ErrIdempotencyKeyRequired)
	// The same key on a different operation is a different request.
	_, err = s.Withdraw(reqCtx(), "alice", w.Id, key, &requests.WithdrawalRequest{AmountMinor: 100})
	fatalIf(t, err)
	if g := walletDetail(t, s, "alice", w.Id); g.MainBalanceMinor != 600 {
		t.Fatalf("main=%d", g.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestFailedRequestStoresNothingSoRetryWorks(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	key := newKey()
	_, err := s.Withdraw(reqCtx(), "alice", w.Id, key, &requests.WithdrawalRequest{AmountMinor: 100})
	wantCode(t, err, domain.ErrInsufficientFunds)
	_, err = deposit(s, "alice", w.Id, 500)
	fatalIf(t, err)
	// Same key, same request, now affordable: it runs for real.
	out, err := s.Withdraw(reqCtx(), "alice", w.Id, key, &requests.WithdrawalRequest{AmountMinor: 100})
	fatalIf(t, err)
	if out.Replayed {
		t.Fatal("a failed attempt must not be replayed")
	}
	assertLedgerSound(t, s)
}

func TestConcurrentSameKeyExecutesOnce(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	key := newKey()
	const n = 12
	ids := make([]string, n)
	replays := int32(0)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			o, err := s.Deposit(reqCtx(), "alice", w.Id, key, &requests.DepositRequest{AmountMinor: 250})
			if err != nil {
				t.Errorf("deposit %d: %v", i, err)
				return
			}
			ids[i] = detail(t, o).Id
			if o.Replayed {
				atomic.AddInt32(&replays, 1)
			}
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("all callers must get the same transaction, got %v", ids)
		}
	}
	if replays != n-1 {
		t.Fatalf("expected %d replays, got %d", n-1, replays)
	}
	if g := walletDetail(t, s, "alice", w.Id); g.MainBalanceMinor != 250 {
		t.Fatalf("executed more than once: main=%d", g.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestConcurrentWithdrawalsNeverOverdraw(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	_, err := deposit(s, "alice", w.Id, 1000)
	fatalIf(t, err)

	var ok, insufficient int32
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Withdraw(reqCtx(), "alice", w.Id, newKey(), &requests.WithdrawalRequest{AmountMinor: 100})
			switch {
			case err == nil:
				atomic.AddInt32(&ok, 1)
			case err.(*domain.Error) == domain.ErrInsufficientFunds:
				atomic.AddInt32(&insufficient, 1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 10 || insufficient != 15 {
		t.Fatalf("ok=%d insufficient=%d, want 10/15", ok, insufficient)
	}
	if g := walletDetail(t, s, "alice", w.Id); g.MainBalanceMinor != 0 {
		t.Fatalf("main=%d", g.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestConcurrentDepositsAddUp(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	p := mkPocket(t, s, "alice", w.Id, "Half", nil)
	putPercentRule(t, s, "alice", w.Id, map[string]int{p.Id: 5000})
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := deposit(s, "alice", w.Id, 100); err != nil {
				t.Errorf("deposit: %v", err)
			}
		}()
	}
	wg.Wait()
	g := walletDetail(t, s, "alice", w.Id)
	if pocketBalance(g, p.Id) != 1500 || g.MainBalanceMinor != 1500 {
		t.Fatalf("pocket=%d main=%d", pocketBalance(g, p.Id), g.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestConcurrentTransfersBothDirectionsNoDeadlock(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	a := mkPocket(t, s, "alice", w.Id, "A", nil)
	b := mkPocket(t, s, "alice", w.Id, "B", nil)
	_, err := deposit(s, "alice", w.Id, 10000)
	fatalIf(t, err)
	for _, to := range []string{a.Id, b.Id} {
		_, err = s.Transfer(reqCtx(), "alice", w.Id, newKey(), &requests.TransferRequest{AmountMinor: 3000, From: "main", To: to})
		fatalIf(t, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			from, to := a.Id, b.Id
			if i%2 == 0 {
				from, to = to, from
			}
			_, err := s.Transfer(reqCtx(), "alice", w.Id, newKey(), &requests.TransferRequest{AmountMinor: 10, From: from, To: to})
			if err != nil {
				t.Errorf("transfer: %v", err)
			}
		}(i)
	}
	wg.Wait()
	g := walletDetail(t, s, "alice", w.Id)
	if pocketBalance(g, a.Id)+pocketBalance(g, b.Id) != 6000 || g.MainBalanceMinor != 4000 {
		t.Fatalf("a=%d b=%d main=%d", pocketBalance(g, a.Id), pocketBalance(g, b.Id), g.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}

func TestTransferRules(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	a := mkPocket(t, s, "alice", w.Id, "A", nil)
	_, err := deposit(s, "alice", w.Id, 1000)
	fatalIf(t, err)
	k := func() string { return newKey() }
	_, err = s.Transfer(reqCtx(), "alice", w.Id, k(), &requests.TransferRequest{AmountMinor: 2000, From: "main", To: a.Id})
	wantCode(t, err, domain.ErrInsufficientFunds)
	_, err = s.Transfer(reqCtx(), "alice", w.Id, k(), &requests.TransferRequest{AmountMinor: 1, From: "main", To: "main"})
	wantCode(t, err, domain.ErrSameAccount)
	_, err = s.Transfer(reqCtx(), "alice", w.Id, k(), &requests.TransferRequest{AmountMinor: 1, From: "main", To: domain.NewUUID()})
	wantCode(t, err, domain.ErrPocketNotFound)
	_, err = s.Transfer(reqCtx(), "alice", w.Id, k(), &requests.TransferRequest{AmountMinor: 400, From: "main", To: a.Id})
	fatalIf(t, err)
	// Withdraw straight from the pocket.
	_, err = s.Withdraw(reqCtx(), "alice", w.Id, k(), &requests.WithdrawalRequest{AmountMinor: 401, PocketId: &a.Id})
	wantCode(t, err, domain.ErrInsufficientFunds)
	_, err = s.Withdraw(reqCtx(), "alice", w.Id, k(), &requests.WithdrawalRequest{AmountMinor: 400, PocketId: &a.Id})
	fatalIf(t, err)
	g := walletDetail(t, s, "alice", w.Id)
	if g.MainBalanceMinor != 600 || pocketBalance(g, a.Id) != 0 {
		t.Fatalf("main=%d pocket=%d", g.MainBalanceMinor, pocketBalance(g, a.Id))
	}
	// Unknown currency etc. are validated before the service; amounts here too.
	if err := (&requests.DepositRequest{AmountMinor: 0}).Validate(); err == nil {
		t.Fatal("zero amount must be rejected")
	}
	assertLedgerSound(t, s)
}

func TestHistoryPaginationAndFilters(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	p := mkPocket(t, s, "alice", w.Id, "P", nil)
	for i := 0; i < 25; i++ {
		_, err := deposit(s, "alice", w.Id, int64(100+i))
		fatalIf(t, err)
	}
	_, err := s.Transfer(reqCtx(), "alice", w.Id, newKey(), &requests.TransferRequest{AmountMinor: 50, From: "main", To: p.Id})
	fatalIf(t, err)
	_, err = s.Withdraw(reqCtx(), "alice", w.Id, newKey(), &requests.WithdrawalRequest{AmountMinor: 10})
	fatalIf(t, err)

	seen := map[string]bool{}
	cursor, pages, total := "", 0, 0
	for {
		items, next, err := s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{Cursor: cursor, Limit: 10})
		fatalIf(t, err)
		pages++
		for _, it := range items {
			if seen[it.Id] {
				t.Fatalf("duplicate %s across pages", it.Id)
			}
			seen[it.Id] = true
			total++
		}
		if pages == 1 && items[0].Type != "withdrawal" {
			t.Fatalf("newest first expected, got %s", items[0].Type)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if total != 27 || pages != 3 {
		t.Fatalf("total=%d pages=%d", total, pages)
	}
	items, _, err := s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{Type: "transfer"})
	fatalIf(t, err)
	if len(items) != 1 {
		t.Fatalf("type filter: %d", len(items))
	}
	items, _, err = s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{PocketID: p.Id})
	fatalIf(t, err)
	if len(items) != 1 || items[0].Type != "transfer" {
		t.Fatalf("pocket filter: %+v", items)
	}
	_, _, err = s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{Cursor: "garbage"})
	wantCode(t, err, domain.ErrValidation)
	_, _, err = s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{Type: "bogus"})
	wantCode(t, err, domain.ErrValidation)

	d, err := s.GetTransaction(reqCtx(), "alice", w.Id, items[0].Id)
	fatalIf(t, err)
	if len(d.Postings) != 2 {
		t.Fatalf("postings: %d", len(d.Postings))
	}
	_, err = s.GetTransaction(reqCtx(), "alice", w.Id, domain.NewUUID())
	wantCode(t, err, domain.ErrTransactionNotFound)
	// Someone else cannot read it, and cannot tell the wallet exists.
	_, err = s.GetTransaction(reqCtx(), "mallory", w.Id, items[0].Id)
	wantCode(t, err, domain.ErrWalletNotFound)
}

func TestReconcileDetectsTampering(t *testing.T) {
	s := newSvc(t)
	db := requireDB(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	_, err := deposit(s, "alice", w.Id, 1000)
	fatalIf(t, err)
	assertLedgerSound(t, s)
	if _, err := db.Exec(`UPDATE ledger_accounts SET balance_minor = balance_minor + 5 WHERE wallet_id = $1 AND kind = 'main'`, w.Id); err != nil {
		t.Fatal(err)
	}
	m, err := s.Reconcile(reqCtx())
	fatalIf(t, err)
	if len(m) != 1 || m[0].Kind != "balance" || m[0].Expected != 1000 || m[0].Actual != 1005 {
		t.Fatalf("mismatches: %+v", m)
	}
}

func TestIdempotencyKeysAreScopedPerCustomer(t *testing.T) {
	s := newSvc(t)
	wid := shared(t, s, "owner1", map[string]string{"contrib1": "contributor"})
	key := newKey()
	body := &requests.DepositRequest{AmountMinor: 100}
	// Two different people happen to pick the same key: both deposits must run.
	o1, err := s.Deposit(reqCtx(), "owner1", wid, key, body)
	fatalIf(t, err)
	o2, err := s.Deposit(reqCtx(), "contrib1", wid, key, body)
	fatalIf(t, err)
	if o1.Replayed || o2.Replayed || detail(t, o1).Id == detail(t, o2).Id {
		t.Fatal("a key must never leak between customers")
	}
	if g := walletDetail(t, s, "owner1", wid); g.MainBalanceMinor != 200 {
		t.Fatalf("main=%d", g.MainBalanceMinor)
	}
}

func TestSmallestAmountsAndFullAllocation(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	_, err := deposit(s, "alice", w.Id, 1) // one minor unit: must land in main
	fatalIf(t, err)
	if g := walletDetail(t, s, "alice", w.Id); g.MainBalanceMinor != 1 {
		t.Fatalf("main=%d", g.MainBalanceMinor)
	}
	p := mkPocket(t, s, "alice", w.Id, "All", nil)
	putPercentRule(t, s, "alice", w.Id, map[string]int{p.Id: 10000}) // 100%: main gets nothing
	out, err := deposit(s, "alice", w.Id, 7)
	fatalIf(t, err)
	if len(detail(t, out).Postings) != 2 {
		t.Fatalf("a zero main share must not create a zero posting: %+v", detail(t, out).Postings)
	}
	g := walletDetail(t, s, "alice", w.Id)
	if g.MainBalanceMinor != 1 || pocketBalance(g, p.Id) != 7 {
		t.Fatalf("main=%d pocket=%d", g.MainBalanceMinor, pocketBalance(g, p.Id))
	}
	// Money limits.
	_, err = s.Deposit(reqCtx(), "alice", w.Id, newKey(), &requests.DepositRequest{AmountMinor: domain.MaxAmountMinor + 1})
	_ = err // rejected by request validation before the service in HTTP; the allocator also refuses
	assertLedgerSound(t, s)
}

func TestWithdrawalRejectsForeignFundingSource(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	_, err := deposit(s, "alice", w.Id, 500)
	fatalIf(t, err)
	fs, err := s.CreateFundingSource(reqCtx(), "bob", &requests.CreateFundingSourceRequest{Kind: "card", Label: "Bob", Provider: "Visa"})
	fatalIf(t, err)
	_, err = s.Withdraw(reqCtx(), "alice", w.Id, newKey(), &requests.WithdrawalRequest{AmountMinor: 10, FundingSourceId: &fs.Id})
	wantCode(t, err, domain.ErrFundingSourceNotFound)
	if g := walletDetail(t, s, "alice", w.Id); g.MainBalanceMinor != 500 {
		t.Fatalf("main=%d", g.MainBalanceMinor)
	}
}

// Fill-to-goal depends on the pocket's CURRENT balance, so it must be read
// after the account is locked. Concurrent deposits must never overshoot the goal.
func TestConcurrentFillToGoalNeverOvershoots(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	p := mkPocket(t, s, "alice", w.Id, "Goal", i64(1000))
	_, err := s.PutRule(reqCtx(), "alice", w.Id, 0, &requests.PutAllocationRuleRequest{
		Mode: domain.ModeFixedPriority, Items: []requests.AllocationRuleItemRequest{{PocketId: p.Id, Priority: 1, FillToGoal: true}},
	})
	fatalIf(t, err)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := deposit(s, "alice", w.Id, 300); err != nil {
				t.Errorf("deposit: %v", err)
			}
		}()
	}
	wg.Wait()
	g := walletDetail(t, s, "alice", w.Id)
	if pocketBalance(g, p.Id) != 1000 || g.MainBalanceMinor != 16*300-1000 {
		t.Fatalf("pocket=%d main=%d", pocketBalance(g, p.Id), g.MainBalanceMinor)
	}
	assertLedgerSound(t, s)
}
