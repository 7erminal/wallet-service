package domain_test

import (
	"math/rand"
	"testing"

	"wallet_service/domain"
)

func i64(v int64) *int64 { return &v }
func in(v int) *int      { return &v }

func pockets(ps ...domain.PocketState) map[string]domain.PocketState {
	m := map[string]domain.PocketState{}
	for _, p := range ps {
		m[p.ID] = p
	}
	return m
}

func alloc(s domain.Split) map[string]int64 {
	m := map[string]int64{}
	for _, a := range s.Allocations {
		m[a.PocketID] = a.AmountMinor
	}
	return m
}

// ---- percentage mode ------------------------------------------------------

func TestAllocatePercentage(t *testing.T) {
	rule := &domain.Rule{Mode: domain.ModePercentage, Items: []domain.RuleItem{
		{PocketID: "rent", PercentBp: in(3000)},    // 30%
		{PocketID: "savings", PercentBp: in(2000)}, // 20%
	}}
	ps := pockets(domain.PocketState{ID: "rent"}, domain.PocketState{ID: "savings"})

	tests := []struct {
		name         string
		amount       int64
		rent, saving int64
		main         int64
	}{
		{"round numbers", 1000, 300, 200, 500},
		{"remainder from rounding stays in main", 1001, 300, 200, 501}, // 300.3 and 200.2 floored
		{"tiny deposit floors to zero", 3, 0, 0, 3},
		{"one minor unit", 1, 0, 0, 1},
		{"large amount no overflow", domain.MaxAmountMinor, 300_000_000_000, 200_000_000_000, 500_000_000_000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := domain.Allocate(tc.amount, rule, ps)
			if err != nil {
				t.Fatal(err)
			}
			a := alloc(s)
			if a["rent"] != tc.rent || a["savings"] != tc.saving || s.MainMinor != tc.main {
				t.Errorf("got rent=%d savings=%d main=%d, want %d/%d/%d", a["rent"], a["savings"], s.MainMinor, tc.rent, tc.saving, tc.main)
			}
		})
	}
}

func TestAllocateFullHundredPercentLeavesNothingInMain(t *testing.T) {
	rule := &domain.Rule{Mode: domain.ModePercentage, Items: []domain.RuleItem{
		{PocketID: "a", PercentBp: in(3333)}, {PocketID: "b", PercentBp: in(3333)}, {PocketID: "c", PercentBp: in(3334)},
	}}
	s, err := domain.Allocate(100, rule, pockets(domain.PocketState{ID: "a"}, domain.PocketState{ID: "b"}, domain.PocketState{ID: "c"}))
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, a := range s.Allocations {
		sum += a.AmountMinor
	}
	if sum+s.MainMinor != 100 || s.MainMinor < 0 {
		t.Errorf("not conserved: allocations=%d main=%d", sum, s.MainMinor)
	}
}

// ---- fixed priority mode --------------------------------------------------

func TestAllocateFixedPriority(t *testing.T) {
	rule := &domain.Rule{Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{
		{PocketID: "emergency", Priority: 2, FillToGoal: true},
		{PocketID: "rent", Priority: 1, FixedAmountMinor: i64(200)},
		{PocketID: "fun", Priority: 3, FixedAmountMinor: i64(100)},
	}}
	ps := pockets(
		domain.PocketState{ID: "rent"},
		domain.PocketState{ID: "emergency", Balance: 700, Goal: i64(1000)}, // needs 300
		domain.PocketState{ID: "fun"},
	)

	tests := []struct {
		name                       string
		amount                     int64
		rent, emergency, fun, main int64
	}{
		{"everything fits", 1000, 200, 300, 100, 400},
		{"runs out in priority order", 450, 200, 250, 0, 0},
		{"only first priority funded", 150, 150, 0, 0, 0},
		{"exact fit", 600, 200, 300, 100, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := domain.Allocate(tc.amount, rule, ps)
			if err != nil {
				t.Fatal(err)
			}
			a := alloc(s)
			if a["rent"] != tc.rent || a["emergency"] != tc.emergency || a["fun"] != tc.fun || s.MainMinor != tc.main {
				t.Errorf("got rent=%d emergency=%d fun=%d main=%d; want %d/%d/%d/%d",
					a["rent"], a["emergency"], a["fun"], s.MainMinor, tc.rent, tc.emergency, tc.fun, tc.main)
			}
		})
	}
}

func TestAllocateSkipsAndRecordsWhy(t *testing.T) {
	rule := &domain.Rule{Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{
		{PocketID: "gone", Priority: 1, FixedAmountMinor: i64(50)}, // archived after the rule was saved
		{PocketID: "nogoal", Priority: 2, FillToGoal: true},        // goal removed since
		{PocketID: "full", Priority: 3, FillToGoal: true},          // already at goal
		{PocketID: "ok", Priority: 4, FixedAmountMinor: i64(10)},
	}}
	ps := pockets(
		domain.PocketState{ID: "nogoal"},
		domain.PocketState{ID: "full", Balance: 500, Goal: i64(500)},
		domain.PocketState{ID: "ok"},
	)
	s, err := domain.Allocate(100, rule, ps)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, sk := range s.Skipped {
		got[sk.PocketID] = sk.Reason
	}
	want := map[string]string{"gone": domain.SkipPocketUnavailable, "nogoal": domain.SkipNoGoal, "full": domain.SkipGoalReached}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("skip reason for %s = %q, want %q", k, got[k], v)
		}
	}
	if alloc(s)["ok"] != 10 || s.MainMinor != 90 {
		t.Errorf("unexpected split: %+v", s)
	}
}

func TestAllocateNoRuleOrEmptyRuleGoesToMain(t *testing.T) {
	for _, rule := range []*domain.Rule{nil, {Mode: domain.ModePercentage}} {
		s, err := domain.Allocate(500, rule, nil)
		if err != nil || s.MainMinor != 500 || len(s.Allocations) != 0 {
			t.Errorf("rule=%v: %+v %v", rule, s, err)
		}
	}
}

func TestAllocateRejectsBadInput(t *testing.T) {
	if _, err := domain.Allocate(0, nil, nil); err == nil {
		t.Error("zero amount accepted")
	}
	if _, err := domain.Allocate(-5, nil, nil); err == nil {
		t.Error("negative amount accepted")
	}
	if _, err := domain.Allocate(domain.MaxAmountMinor+1, nil, nil); err == nil {
		t.Error("over-max amount accepted")
	}
	over := &domain.Rule{Mode: domain.ModePercentage, Items: []domain.RuleItem{
		{PocketID: "a", PercentBp: in(6000)}, {PocketID: "b", PercentBp: in(5000)}}}
	if _, err := domain.Allocate(100, over, pockets(domain.PocketState{ID: "a"}, domain.PocketState{ID: "b"})); err == nil {
		t.Error("percentages over 100% accepted")
	}
	if _, err := domain.Allocate(100, &domain.Rule{Mode: "weird", Items: []domain.RuleItem{{PocketID: "a"}}}, nil); err == nil {
		t.Error("unknown mode accepted")
	}
}

// The property that matters most: whatever the rule and amount, money is
// neither created nor destroyed, and no part is negative.
func TestAllocateConservesMoneyRandomized(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	ids := []string{"p1", "p2", "p3", "p4", "p5"}

	for n := 0; n < 20000; n++ {
		ps := map[string]domain.PocketState{}
		for _, id := range ids {
			if rng.Intn(5) == 0 {
				continue // archived / missing
			}
			st := domain.PocketState{ID: id, Balance: rng.Int63n(5000)}
			if rng.Intn(3) > 0 {
				st.Goal = i64(rng.Int63n(8000))
			}
			ps[id] = st
		}

		var rule domain.Rule
		if rng.Intn(2) == 0 {
			rule.Mode = domain.ModePercentage
			left := domain.TotalBasisPoints
			for _, id := range ids {
				if left == 0 || rng.Intn(3) == 0 {
					continue
				}
				bp := 1 + rng.Intn(left)
				left -= bp
				rule.Items = append(rule.Items, domain.RuleItem{PocketID: id, PercentBp: in(bp)})
			}
		} else {
			rule.Mode = domain.ModeFixedPriority
			for pri, id := range ids {
				it := domain.RuleItem{PocketID: id, Priority: pri}
				if rng.Intn(2) == 0 {
					it.FillToGoal = true
				} else {
					it.FixedAmountMinor = i64(1 + rng.Int63n(3000))
				}
				rule.Items = append(rule.Items, it)
			}
		}

		amount := 1 + rng.Int63n(domain.MaxAmountMinor)
		if rng.Intn(3) == 0 {
			amount = 1 + rng.Int63n(2000)
		}
		s, err := domain.Allocate(amount, &rule, ps)
		if err != nil {
			t.Fatalf("iteration %d: %v (rule %+v)", n, err, rule)
		}
		sum := s.MainMinor
		if s.MainMinor < 0 {
			t.Fatalf("iteration %d: negative main %d", n, s.MainMinor)
		}
		seen := map[string]bool{}
		for _, a := range s.Allocations {
			if a.AmountMinor <= 0 {
				t.Fatalf("iteration %d: non-positive allocation %+v", n, a)
			}
			if _, ok := ps[a.PocketID]; !ok {
				t.Fatalf("iteration %d: allocated to unavailable pocket %s", n, a.PocketID)
			}
			if seen[a.PocketID] {
				t.Fatalf("iteration %d: pocket %s allocated twice", n, a.PocketID)
			}
			seen[a.PocketID] = true
			sum += a.AmountMinor
		}
		if sum != amount {
			t.Fatalf("iteration %d: money not conserved: parts=%d amount=%d", n, sum, amount)
		}
	}
}

// ---- rule validation --------------------------------------------------------

func TestValidateRule(t *testing.T) {
	active := pockets(
		domain.PocketState{ID: "a", Goal: i64(1000)},
		domain.PocketState{ID: "b"}, // no goal
	)
	valid := []domain.Rule{
		{Mode: domain.ModePercentage},
		{Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(10000)}}},
		{Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(4000)}, {PocketID: "b", PercentBp: in(6000)}}},
		{Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a", FillToGoal: true, Priority: 1}, {PocketID: "b", FixedAmountMinor: i64(5), Priority: 2}}},
	}
	for i, r := range valid {
		if err := domain.ValidateRule(r, active); err != nil {
			t.Errorf("valid[%d] rejected: %v", i, err)
		}
	}

	invalid := map[string]domain.Rule{
		"bad mode":               {Mode: "x"},
		"unknown pocket":         {Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "zzz", PercentBp: in(100)}}},
		"duplicate pocket":       {Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(100)}, {PocketID: "a", PercentBp: in(100)}}},
		"over 100 percent":       {Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(6000)}, {PocketID: "b", PercentBp: in(4001)}}},
		"zero percent":           {Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(0)}}},
		"missing percent":        {Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a"}}},
		"percent with fixed":     {Mode: domain.ModePercentage, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(100), FixedAmountMinor: i64(5)}}},
		"fixed with percent":     {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a", PercentBp: in(100), FixedAmountMinor: i64(5)}}},
		"fixed and fill":         {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a", FixedAmountMinor: i64(5), FillToGoal: true}}},
		"neither fixed nor fill": {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a"}}},
		"zero fixed":             {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a", FixedAmountMinor: i64(0)}}},
		"negative priority":      {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a", FixedAmountMinor: i64(5), Priority: -1}}},
		"duplicate priority":     {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "a", FixedAmountMinor: i64(5), Priority: 1}, {PocketID: "b", FixedAmountMinor: i64(5), Priority: 1}}},
		"fill without goal":      {Mode: domain.ModeFixedPriority, Items: []domain.RuleItem{{PocketID: "b", FillToGoal: true}}},
	}
	for name, r := range invalid {
		if err := domain.ValidateRule(r, active); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := domain.ValidateRule(invalid["fill without goal"], active); err != domain.ErrGoalRequired {
		t.Errorf("fill without goal should be ErrGoalRequired, got %v", err)
	}
}

// ---- roles ------------------------------------------------------------------

func TestRoleMatrix(t *testing.T) {
	type row struct {
		role                                                  string
		view, deposit, transfer, withdraw, pockets, rule, mem bool
		archive, owner                                        bool
	}
	rows := []row{
		{domain.RoleOwner, true, true, true, true, true, true, true, true, true},
		{domain.RoleAdmin, true, true, true, false, true, true, true, false, false},
		{domain.RoleContributor, true, true, false, false, false, false, false, false, false},
		{domain.RoleViewer, true, false, false, false, false, false, false, false, false},
		{"stranger", false, false, false, false, false, false, false, false, false},
		{"", false, false, false, false, false, false, false, false, false},
	}
	for _, r := range rows {
		got := []bool{
			domain.Can(r.role, domain.ActionView), domain.Can(r.role, domain.ActionDeposit),
			domain.Can(r.role, domain.ActionTransfer), domain.Can(r.role, domain.ActionWithdraw),
			domain.Can(r.role, domain.ActionManagePockets), domain.Can(r.role, domain.ActionManageRule),
			domain.Can(r.role, domain.ActionManageMembers), domain.Can(r.role, domain.ActionArchiveWallet),
			domain.Can(r.role, domain.ActionTransferOwnership),
		}
		want := []bool{r.view, r.deposit, r.transfer, r.withdraw, r.pockets, r.rule, r.mem, r.archive, r.owner}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("role %q action #%d = %v, want %v", r.role, i, got[i], want[i])
			}
		}
	}
}

func TestCanAssignRole(t *testing.T) {
	cases := []struct {
		actor, target string
		want          bool
	}{
		{domain.RoleOwner, domain.RoleAdmin, true},
		{domain.RoleOwner, domain.RoleViewer, true},
		{domain.RoleOwner, domain.RoleOwner, false}, // only via ownership transfer
		{domain.RoleAdmin, domain.RoleContributor, true},
		{domain.RoleAdmin, domain.RoleAdmin, false},
		{domain.RoleAdmin, domain.RoleOwner, false},
		{domain.RoleContributor, domain.RoleViewer, false},
		{domain.RoleViewer, domain.RoleViewer, false},
	}
	for _, c := range cases {
		if got := domain.CanAssignRole(c.actor, c.target); got != c.want {
			t.Errorf("CanAssignRole(%s,%s) = %v, want %v", c.actor, c.target, got, c.want)
		}
	}
}

// ---- amounts, currencies, validators ------------------------------------------

func TestValidateAmountAndCurrency(t *testing.T) {
	for _, a := range []int64{0, -1, domain.MaxAmountMinor + 1} {
		if domain.ValidateAmount(a) == nil {
			t.Errorf("amount %d accepted", a)
		}
	}
	for _, a := range []int64{1, 100, domain.MaxAmountMinor} {
		if err := domain.ValidateAmount(a); err != nil {
			t.Errorf("amount %d rejected: %v", a, err)
		}
	}
	if e, ok := domain.CurrencyExponent("JPY"); !ok || e != 0 {
		t.Errorf("JPY exponent = %d,%v", e, ok)
	}
	if e, ok := domain.CurrencyExponent("KWD"); !ok || e != 3 {
		t.Errorf("KWD exponent = %d,%v", e, ok)
	}
	for _, c := range []string{"", "ghs", "GHSS", "XXX", "12$"} {
		if domain.ValidateCurrency(c) == nil {
			t.Errorf("currency %q accepted", c)
		}
	}
	if domain.ValidateCurrency("GHS") != nil {
		t.Error("GHS rejected")
	}
}

func TestValidators(t *testing.T) {
	u := domain.NewUUID()
	if !domain.IsUUID(u) || domain.NewUUID() == u {
		t.Errorf("NewUUID produced %q", u)
	}
	for _, bad := range []string{"", "not-a-uuid", "00000000-0000-0000-0000-00000000000G", "' OR 1=1 --", u + "x"} {
		if domain.IsUUID(bad) {
			t.Errorf("IsUUID(%q) = true", bad)
		}
	}
	if !domain.IsValidIdempotencyKey("abcd1234") || domain.IsValidIdempotencyKey("short") || domain.IsValidIdempotencyKey("has space 123") {
		t.Error("idempotency key validation wrong")
	}
	if !domain.IsValidColor("#3B82F6") || !domain.IsValidColor("teal") || domain.IsValidColor("#12345") || domain.IsValidColor("red; drop") {
		t.Error("color validation wrong")
	}
	if v, ok := domain.CleanText("  Rent  ", 1, 60); !ok || v != "Rent" {
		t.Errorf("CleanText = %q,%v", v, ok)
	}
	for _, bad := range []string{"", "   ", "line\nbreak", "tab\there", "\x00"} {
		if _, ok := domain.CleanText(bad, 1, 60); ok {
			t.Errorf("CleanText accepted %q", bad)
		}
	}
	if _, ok := domain.CleanText("é", 1, 1); !ok { // counts characters, not bytes
		t.Error("CleanText should count runes")
	}
}
