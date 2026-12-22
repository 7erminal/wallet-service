package test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/observability"
	"wallet_service/services"
	"wallet_service/structs/requests"
)

// shared builds a shared wallet owned by "owner" and adds the given members
// (customerID -> role) through the real invitation flow.
func shared(t *testing.T, s *services.Service, owner string, members map[string]string) string {
	t.Helper()
	w := mkWallet(t, s, owner, models.WalletKindShared)
	for who, role := range members {
		inv, err := s.Invite(reqCtx(), owner, w.Id, &requests.InviteRequest{InviteeCustomerId: who, Role: role})
		fatalIf(t, err)
		_, err = s.AcceptInvitation(reqCtx(), who, inv.Id)
		fatalIf(t, err)
	}
	return w.Id
}

func TestRolesMatrixEndToEnd(t *testing.T) {
	s := newSvc(t)
	wid := shared(t, s, "owner1", map[string]string{"admin1": "admin", "contrib1": "contributor", "viewer1": "viewer"})
	p := mkPocket(t, s, "owner1", wid, "Holiday", nil)
	_, err := deposit(s, "owner1", wid, 10000)
	fatalIf(t, err)

	key := newKey
	// Everyone who can see the wallet sees it.
	for _, who := range []string{"owner1", "admin1", "contrib1", "viewer1"} {
		if _, err := s.GetWallet(reqCtx(), who, wid); err != nil {
			t.Fatalf("%s should see the wallet: %v", who, err)
		}
	}
	// Strangers cannot tell it exists.
	_, err = s.GetWallet(reqCtx(), "stranger", wid)
	wantCode(t, err, domain.ErrWalletNotFound)

	// Deposit: owner, admin, contributor yes; viewer no.
	for _, who := range []string{"owner1", "admin1", "contrib1"} {
		if _, err := deposit(s, who, wid, 100); err != nil {
			t.Fatalf("%s deposit: %v", who, err)
		}
	}
	_, err = deposit(s, "viewer1", wid, 100)
	wantCode(t, err, domain.ErrForbidden)

	// Transfer and pocket management: owner/admin yes; contributor/viewer no.
	tr := &requests.TransferRequest{AmountMinor: 10, From: "main", To: p.Id}
	if _, err := s.Transfer(reqCtx(), "admin1", wid, key(), tr); err != nil {
		t.Fatalf("admin transfer: %v", err)
	}
	for _, who := range []string{"contrib1", "viewer1"} {
		_, err := s.Transfer(reqCtx(), who, wid, key(), tr)
		wantCode(t, err, domain.ErrForbidden)
		_, err = s.CreatePocket(reqCtx(), who, wid, &requests.CreatePocketRequest{Name: "X", Color: "red"})
		wantCode(t, err, domain.ErrForbidden)
	}
	if _, err := s.CreatePocket(reqCtx(), "admin1", wid, &requests.CreatePocketRequest{Name: "AdminMade", Color: "red"}); err != nil {
		t.Fatalf("admin create pocket: %v", err)
	}

	// Withdrawal: owner only by default.
	wd := &requests.WithdrawalRequest{AmountMinor: 10}
	for _, who := range []string{"admin1", "contrib1", "viewer1"} {
		_, err := s.Withdraw(reqCtx(), who, wid, key(), wd)
		wantCode(t, err, domain.ErrForbidden)
	}
	if _, err := s.Withdraw(reqCtx(), "owner1", wid, key(), wd); err != nil {
		t.Fatalf("owner withdraw: %v", err)
	}

	// Archiving and ownership transfer: owner only.
	_, err = s.ArchiveWallet(reqCtx(), "admin1", wid)
	wantCode(t, err, domain.ErrForbidden)
	_, err = s.TransferOwnership(reqCtx(), "admin1", wid, &requests.OwnershipTransferRequest{NewOwnerCustomerId: "admin1"})
	wantCode(t, err, domain.ErrForbidden)

	// Rules: owner/admin only.
	_, err = s.PutRule(reqCtx(), "contrib1", wid, 0, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage})
	wantCode(t, err, domain.ErrForbidden)
	assertLedgerSound(t, s)
}

func TestMemberManagementRules(t *testing.T) {
	s := newSvc(t)
	wid := shared(t, s, "owner1", map[string]string{"admin1": "admin", "admin2": "admin", "contrib1": "contributor"})

	// Admin cannot invite another admin, but can invite contributors/viewers.
	_, err := s.Invite(reqCtx(), "admin1", wid, &requests.InviteRequest{InviteeCustomerId: "new1", Role: "admin"})
	wantCode(t, err, domain.ErrForbidden)
	if _, err := s.Invite(reqCtx(), "admin1", wid, &requests.InviteRequest{InviteeCustomerId: "new1", Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	// Contributors cannot invite.
	_, err = s.Invite(reqCtx(), "contrib1", wid, &requests.InviteRequest{InviteeCustomerId: "new2", Role: "viewer"})
	wantCode(t, err, domain.ErrForbidden)
	// Already a member / already pending.
	_, err = s.Invite(reqCtx(), "owner1", wid, &requests.InviteRequest{InviteeCustomerId: "contrib1", Role: "viewer"})
	wantCode(t, err, domain.ErrAlreadyMember)
	_, err = s.Invite(reqCtx(), "owner1", wid, &requests.InviteRequest{InviteeCustomerId: "new1", Role: "viewer"})
	wantCode(t, err, domain.ErrInvitationPending)

	// An admin cannot demote or remove a peer admin, nor touch the owner.
	_, err = s.ChangeRole(reqCtx(), "admin1", wid, "admin2", &requests.ChangeRoleRequest{Role: "viewer"})
	wantCode(t, err, domain.ErrForbidden)
	wantCode(t, s.RemoveMember(reqCtx(), "admin1", wid, "admin2"), domain.ErrForbidden)
	_, err = s.ChangeRole(reqCtx(), "admin1", wid, "owner1", &requests.ChangeRoleRequest{Role: "viewer"})
	wantCode(t, err, domain.ErrCannotModifyOwner)
	wantCode(t, s.RemoveMember(reqCtx(), "admin1", wid, "owner1"), domain.ErrCannotModifyOwner)
	// The owner cannot leave.
	wantCode(t, s.RemoveMember(reqCtx(), "owner1", wid, "owner1"), domain.ErrOwnerCannotLeave)
	// Nobody can be promoted to owner through a role change.
	_, err = s.ChangeRole(reqCtx(), "owner1", wid, "admin1", &requests.ChangeRoleRequest{Role: "owner"})
	wantCode(t, err, domain.ErrForbidden)

	// Owner can change roles; the member's rights change immediately.
	m, err := s.ChangeRole(reqCtx(), "owner1", wid, "contrib1", &requests.ChangeRoleRequest{Role: "viewer"})
	fatalIf(t, err)
	if m.Role != "viewer" {
		t.Fatalf("role=%s", m.Role)
	}
	_, err = deposit(s, "contrib1", wid, 10)
	wantCode(t, err, domain.ErrForbidden)

	// A member may leave on their own, and then loses all access.
	fatalIf(t, s.RemoveMember(reqCtx(), "contrib1", wid, "contrib1"))
	_, err = s.GetWallet(reqCtx(), "contrib1", wid)
	wantCode(t, err, domain.ErrWalletNotFound)
	_, err = deposit(s, "contrib1", wid, 10)
	wantCode(t, err, domain.ErrWalletNotFound)

	// Removing an unknown member.
	wantCode(t, s.RemoveMember(reqCtx(), "owner1", wid, "ghost"), domain.ErrMemberNotFound)

	// The removed member can be invited again and rejoins.
	inv, err := s.Invite(reqCtx(), "owner1", wid, &requests.InviteRequest{InviteeCustomerId: "contrib1", Role: "contributor"})
	fatalIf(t, err)
	_, err = s.AcceptInvitation(reqCtx(), "contrib1", inv.Id)
	fatalIf(t, err)
	if _, err := deposit(s, "contrib1", wid, 10); err != nil {
		t.Fatalf("rejoined member deposit: %v", err)
	}
	ms, err := s.ListMembers(reqCtx(), "owner1", wid)
	fatalIf(t, err)
	if len(ms) != 4 {
		t.Fatalf("members=%d", len(ms))
	}

	// Personal wallets cannot be shared.
	pw := mkWallet(t, s, "owner1", models.WalletKindPersonal)
	_, err = s.Invite(reqCtx(), "owner1", pw.Id, &requests.InviteRequest{InviteeCustomerId: "x1", Role: "viewer"})
	wantCode(t, err, domain.ErrNotSharedWallet)
}

func TestInvitationLifecycle(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "owner1", models.WalletKindShared)
	invite := func(who string) string {
		inv, err := s.Invite(reqCtx(), "owner1", w.Id, &requests.InviteRequest{InviteeCustomerId: who, Role: "viewer"})
		fatalIf(t, err)
		return inv.Id
	}

	// Only the invitee can see/answer it.
	id := invite("bob")
	mine, err := s.ListMyInvitations(reqCtx(), "bob")
	fatalIf(t, err)
	if len(mine) != 1 || mine[0].Id != id {
		t.Fatalf("bob's invitations: %+v", mine)
	}
	other, _ := s.ListMyInvitations(reqCtx(), "eve")
	if len(other) != 0 {
		t.Fatal("eve must not see bob's invitation")
	}
	_, err = s.AcceptInvitation(reqCtx(), "eve", id)
	wantCode(t, err, domain.ErrInvitationNotFound)
	_, err = s.DeclineInvitation(reqCtx(), "eve", id)
	wantCode(t, err, domain.ErrInvitationNotFound)

	// Accept once; a second answer is refused.
	_, err = s.AcceptInvitation(reqCtx(), "bob", id)
	fatalIf(t, err)
	_, err = s.AcceptInvitation(reqCtx(), "bob", id)
	wantCode(t, err, domain.ErrInvitationNotPending)
	_, err = s.DeclineInvitation(reqCtx(), "bob", id)
	wantCode(t, err, domain.ErrInvitationNotPending)

	// Decline.
	id2 := invite("carol")
	v, err := s.DeclineInvitation(reqCtx(), "carol", id2)
	fatalIf(t, err)
	if v.Status != models.InvitationDeclined {
		t.Fatalf("status=%s", v.Status)
	}
	_, err = s.GetWallet(reqCtx(), "carol", w.Id)
	wantCode(t, err, domain.ErrWalletNotFound)

	// Expiry: after the TTL the invitation cannot be accepted, and the owner can invite again.
	id3 := invite("dave")
	later := time.Now().UTC().Add(8 * 24 * time.Hour)
	s.SetClock(func() time.Time { return later })
	_, err = s.AcceptInvitation(reqCtx(), "dave", id3)
	wantCode(t, err, domain.ErrInvitationExpired)
	left, _ := s.ListMyInvitations(reqCtx(), "dave")
	if len(left) != 0 {
		t.Fatal("expired invitation must not be listed")
	}
	_, err = s.AcceptInvitation(reqCtx(), "dave", id3)
	wantCode(t, err, domain.ErrInvitationNotPending) // the expiry was committed
	id4 := invite("dave")
	_, err = s.AcceptInvitation(reqCtx(), "dave", id4)
	fatalIf(t, err)

	// Bad IDs are plain 404s.
	_, err = s.AcceptInvitation(reqCtx(), "bob", "nope")
	wantCode(t, err, domain.ErrInvitationNotFound)
}

func TestOwnershipTransfer(t *testing.T) {
	s := newSvc(t)
	wid := shared(t, s, "owner1", map[string]string{"admin1": "admin", "viewer1": "viewer"})
	_, err := s.TransferOwnership(reqCtx(), "owner1", wid, &requests.OwnershipTransferRequest{NewOwnerCustomerId: "nobody"})
	wantCode(t, err, domain.ErrMemberNotFound)
	_, err = s.TransferOwnership(reqCtx(), "owner1", wid, &requests.OwnershipTransferRequest{NewOwnerCustomerId: "owner1"})
	wantCode(t, err, domain.ErrValidation)

	got, err := s.TransferOwnership(reqCtx(), "owner1", wid, &requests.OwnershipTransferRequest{NewOwnerCustomerId: "admin1"})
	fatalIf(t, err)
	if got.OwnerCustomerId != "admin1" || got.MyRole != domain.RoleAdmin {
		t.Fatalf("after transfer: owner=%s myRole=%s", got.OwnerCustomerId, got.MyRole)
	}
	// New owner can withdraw and archive; old owner (now admin) cannot.
	_, err = deposit(s, "admin1", wid, 500)
	fatalIf(t, err)
	_, err = s.Withdraw(reqCtx(), "owner1", wid, newKey(), &requests.WithdrawalRequest{AmountMinor: 1})
	wantCode(t, err, domain.ErrForbidden)
	_, err = s.Withdraw(reqCtx(), "admin1", wid, newKey(), &requests.WithdrawalRequest{AmountMinor: 500})
	fatalIf(t, err)
	// Personal wallets have no ownership transfer.
	pw := mkWallet(t, s, "owner1", models.WalletKindPersonal)
	_, err = s.TransferOwnership(reqCtx(), "owner1", pw.Id, &requests.OwnershipTransferRequest{NewOwnerCustomerId: "admin1"})
	wantCode(t, err, domain.ErrNotSharedWallet)
}

func TestMemberRemovalVersusConcurrentDeposits(t *testing.T) {
	s := newSvc(t)
	wid := shared(t, s, "owner1", map[string]string{"c1": "contributor"})
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := deposit(s, "c1", wid, 100)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else if de, isDomain := err.(*domain.Error); !isDomain || de != domain.ErrWalletNotFound {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(15 * time.Millisecond)
		if err := s.RemoveMember(reqCtx(), "owner1", wid, "c1"); err != nil {
			t.Errorf("remove: %v", err)
		}
	}()
	wg.Wait()
	// After removal, nothing more gets in; whatever got in is fully accounted for.
	_, err := deposit(s, "c1", wid, 100)
	wantCode(t, err, domain.ErrWalletNotFound)
	g := walletDetail(t, s, "owner1", wid)
	if g.MainBalanceMinor != int64(ok)*100 {
		t.Fatalf("balance %d does not match %d successful deposits", g.MainBalanceMinor, ok)
	}
	assertLedgerSound(t, s)
}

func TestPocketLifecycle(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	p := mkPocket(t, s, "alice", w.Id, "Savings", i64(5000))

	// Names are unique among active pockets, ignoring case.
	_, err := s.CreatePocket(reqCtx(), "alice", w.Id, &requests.CreatePocketRequest{Name: "savings", Color: "red"})
	wantCode(t, err, domain.ErrDuplicatePocketName)

	// Update: version check and goal rules.
	up, err := s.UpdatePocket(reqCtx(), "alice", w.Id, p.Id, p.Version, &requests.UpdatePocketRequest{Name: sp("Rainy day")})
	fatalIf(t, err)
	if up.Name != "Rainy day" || up.Version != p.Version+1 {
		t.Fatalf("update: %+v", up)
	}
	_, err = s.UpdatePocket(reqCtx(), "alice", w.Id, p.Id, p.Version, &requests.UpdatePocketRequest{Name: sp("Stale")})
	wantCode(t, err, domain.ErrPreconditionFailed)
	_, err = s.UpdatePocket(reqCtx(), "bob", w.Id, p.Id, 0, &requests.UpdatePocketRequest{Name: sp("Nope")})
	wantCode(t, err, domain.ErrWalletNotFound)

	// Fund it through a rule, then try to archive.
	_, err = s.PutRule(reqCtx(), "alice", w.Id, 0, &requests.PutAllocationRuleRequest{
		Mode: domain.ModeFixedPriority, Items: []requests.AllocationRuleItemRequest{{PocketId: p.Id, Priority: 1, FillToGoal: true}},
	})
	fatalIf(t, err)
	// The goal cannot be removed while fill-to-goal uses it.
	_, err = s.UpdatePocket(reqCtx(), "alice", w.Id, p.Id, 0, &requests.UpdatePocketRequest{ClearGoal: true})
	wantCode(t, err, domain.ErrGoalRequired)

	_, err = deposit(s, "alice", w.Id, 800)
	fatalIf(t, err)
	_, err = s.ArchivePocket(reqCtx(), "alice", w.Id, p.Id, &requests.ArchivePocketRequest{})
	wantCode(t, err, domain.ErrPocketInActiveRule)

	// Drop the rule, then archive: needs a sweep because it holds 800.
	_, err = s.PutRule(reqCtx(), "alice", w.Id, 0, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage})
	fatalIf(t, err)
	_, err = s.ArchivePocket(reqCtx(), "alice", w.Id, p.Id, &requests.ArchivePocketRequest{})
	wantCode(t, err, domain.ErrPocketNotEmpty)
	arch, err := s.ArchivePocket(reqCtx(), "alice", w.Id, p.Id, &requests.ArchivePocketRequest{SweepToMain: true})
	fatalIf(t, err)
	if arch.Status != models.PocketStatusArchived {
		t.Fatalf("status=%s", arch.Status)
	}
	g := walletDetail(t, s, "alice", w.Id)
	if g.MainBalanceMinor != 800 || len(g.Pockets) != 0 {
		t.Fatalf("main=%d pockets=%d", g.MainBalanceMinor, len(g.Pockets))
	}
	sweeps, _, _ := s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{Type: "pocket_sweep"})
	if len(sweeps) != 1 || sweeps[0].AmountMinor != 800 {
		t.Fatalf("sweep entry: %+v", sweeps)
	}
	// An archived pocket accepts no money and no edits, and its name is free again.
	_, err = s.Transfer(reqCtx(), "alice", w.Id, newKey(), &requests.TransferRequest{AmountMinor: 1, From: "main", To: p.Id})
	wantCode(t, err, domain.ErrPocketArchived)
	_, err = s.UpdatePocket(reqCtx(), "alice", w.Id, p.Id, 0, &requests.UpdatePocketRequest{Name: sp("Again")})
	wantCode(t, err, domain.ErrPocketArchived)
	mkPocket(t, s, "alice", w.Id, "Rainy day", nil)
	all, _ := s.ListPockets(reqCtx(), "alice", w.Id, true)
	if len(all) != 2 {
		t.Fatalf("with archived: %d", len(all))
	}
	assertLedgerSound(t, s)
}

func TestRuleValidationAndVersioning(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	a := mkPocket(t, s, "alice", w.Id, "A", nil)
	b := mkPocket(t, s, "alice", w.Id, "B", nil)
	put := func(v int, r *requests.PutAllocationRuleRequest) (int, error) {
		d, err := s.PutRule(reqCtx(), "alice", w.Id, v, r)
		if err != nil {
			return 0, err
		}
		return d.Version, nil
	}
	pct := func(id string, bp int) requests.AllocationRuleItemRequest {
		return requests.AllocationRuleItemRequest{PocketId: id, Priority: 1, PercentBp: ip(bp)}
	}
	_, err := put(0, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage, Items: []requests.AllocationRuleItemRequest{pct(a.Id, 6000), pct(b.Id, 5000)}})
	wantCode(t, err, domain.ErrRuleInvalid)
	_, err = put(0, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage, Items: []requests.AllocationRuleItemRequest{pct(domain.NewUUID(), 100)}})
	wantCode(t, err, domain.ErrRuleInvalid)
	_, err = put(0, &requests.PutAllocationRuleRequest{Mode: domain.ModeFixedPriority, Items: []requests.AllocationRuleItemRequest{{PocketId: a.Id, Priority: 1, FillToGoal: true}}})
	wantCode(t, err, domain.ErrGoalRequired)

	v1, err := put(0, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage, Items: []requests.AllocationRuleItemRequest{pct(a.Id, 1000)}})
	fatalIf(t, err)
	// If-Match: a stale rule version is refused.
	_, err = put(5, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage})
	wantCode(t, err, domain.ErrPreconditionFailed)
	v2, err := put(v1, &requests.PutAllocationRuleRequest{Mode: domain.ModePercentage, Items: []requests.AllocationRuleItemRequest{pct(a.Id, 2000), {PocketId: b.Id, Priority: 2, PercentBp: ip(500)}}})
	fatalIf(t, err)
	if v1 != 1 || v2 != 2 {
		t.Fatalf("versions %d %d", v1, v2)
	}
	r, err := s.GetRule(reqCtx(), "alice", w.Id)
	fatalIf(t, err)
	if r == nil || r.Version != 2 || len(r.Items) != 2 || r.Items[0].PocketName == "" {
		t.Fatalf("rule: %+v", r)
	}
	// A deposit records the rule version it used.
	out, err := deposit(s, "alice", w.Id, 10000)
	fatalIf(t, err)
	if d := detail(t, out); d.RuleVersion == nil || *d.RuleVersion != 2 {
		t.Fatalf("rule version on entry: %+v", d.RuleVersion)
	}
	none := mkWallet(t, s, "alice", models.WalletKindPersonal)
	r, err = s.GetRule(reqCtx(), "alice", none.Id)
	fatalIf(t, err)
	if r != nil {
		t.Fatal("a wallet without a rule returns no rule")
	}
}

func TestWalletLifecycleAndLimits(t *testing.T) {
	s := services.New(services.Config{MaxWalletsPerCustomer: 2, MaxPocketsPerWallet: 2}, nil)
	requireDB(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	mkWallet(t, s, "alice", models.WalletKindPersonal)
	_, err := s.CreateWallet(reqCtx(), "alice", &requests.CreateWalletRequest{Name: "Third", Currency: "GHS", Kind: "personal"})
	wantCode(t, err, domain.ErrWalletLimit)
	// Limits are per kind and per customer.
	mkWallet(t, s, "alice", models.WalletKindShared)
	mkWallet(t, s, "bob", models.WalletKindPersonal)

	mkPocket(t, s, "alice", w.Id, "P1", nil)
	mkPocket(t, s, "alice", w.Id, "P2", nil)
	_, err = s.CreatePocket(reqCtx(), "alice", w.Id, &requests.CreatePocketRequest{Name: "P3", Color: "red"})
	wantCode(t, err, domain.ErrPocketLimit)

	// Listing shows only my wallets.
	list, err := s.ListWallets(reqCtx(), "alice", false)
	fatalIf(t, err)
	if len(list) != 3 {
		t.Fatalf("alice wallets: %d", len(list))
	}
	bobs, _ := s.ListWallets(reqCtx(), "bob", false)
	if len(bobs) != 1 {
		t.Fatalf("bob wallets: %d", len(bobs))
	}

	// Rename with If-Match.
	up, err := s.UpdateWallet(reqCtx(), "alice", w.Id, w.Version, &requests.UpdateWalletRequest{Name: "Renamed"})
	fatalIf(t, err)
	if up.Name != "Renamed" || up.Version != w.Version+1 {
		t.Fatalf("rename: %+v", up)
	}
	_, err = s.UpdateWallet(reqCtx(), "alice", w.Id, w.Version, &requests.UpdateWalletRequest{Name: "Stale"})
	wantCode(t, err, domain.ErrPreconditionFailed)

	// Archive needs an empty wallet.
	_, err = deposit(s, "alice", w.Id, 300)
	fatalIf(t, err)
	_, err = s.ArchiveWallet(reqCtx(), "alice", w.Id)
	wantCode(t, err, domain.ErrWalletNotEmpty)
	_, err = s.Withdraw(reqCtx(), "alice", w.Id, newKey(), &requests.WithdrawalRequest{AmountMinor: 300})
	fatalIf(t, err)
	ar, err := s.ArchiveWallet(reqCtx(), "alice", w.Id)
	fatalIf(t, err)
	if ar.Status != models.WalletStatusArchived {
		t.Fatalf("status=%s", ar.Status)
	}
	_, err = deposit(s, "alice", w.Id, 1)
	wantCode(t, err, domain.ErrWalletArchived)
	_, err = s.CreatePocket(reqCtx(), "alice", w.Id, &requests.CreatePocketRequest{Name: "Z", Color: "red"})
	wantCode(t, err, domain.ErrWalletArchived)
	_, err = s.ArchiveWallet(reqCtx(), "alice", w.Id)
	wantCode(t, err, domain.ErrWalletArchived)
	// History is still readable; the archived wallet leaves the default list but not the full one.
	items, _, err := s.ListTransactions(reqCtx(), "alice", w.Id, services.HistoryQuery{})
	fatalIf(t, err)
	if len(items) != 2 {
		t.Fatalf("history after archive: %d", len(items))
	}
	list, _ = s.ListWallets(reqCtx(), "alice", false)
	all, _ := s.ListWallets(reqCtx(), "alice", true)
	if len(list) != 2 || len(all) != 3 {
		t.Fatalf("list=%d all=%d", len(list), len(all))
	}
	// Archiving frees the slot.
	mkWallet(t, s, "alice", models.WalletKindPersonal)
	assertLedgerSound(t, s)
}

func TestFundingSources(t *testing.T) {
	s := newSvc(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	fs, err := s.CreateFundingSource(reqCtx(), "alice", &requests.CreateFundingSourceRequest{Kind: "mobile_money", Label: "MoMo", Provider: "MTN", Last4: sp("1234")})
	fatalIf(t, err)
	list, _ := s.ListFundingSources(reqCtx(), "alice")
	if len(list) != 1 {
		t.Fatalf("list=%d", len(list))
	}
	if other, _ := s.ListFundingSources(reqCtx(), "bob"); len(other) != 0 {
		t.Fatal("bob must not see alice's sources")
	}
	// Used on a deposit; someone else's source is refused.
	out, err := s.Deposit(reqCtx(), "alice", w.Id, newKey(), &requests.DepositRequest{AmountMinor: 100, FundingSourceId: &fs.Id})
	fatalIf(t, err)
	if d := detail(t, out); d.FundingSourceId == nil || *d.FundingSourceId != fs.Id {
		t.Fatalf("funding source not recorded: %+v", d.FundingSourceId)
	}
	bw := mkWallet(t, s, "bob", models.WalletKindPersonal)
	_, err = s.Deposit(reqCtx(), "bob", bw.Id, newKey(), &requests.DepositRequest{AmountMinor: 100, FundingSourceId: &fs.Id})
	wantCode(t, err, domain.ErrFundingSourceNotFound)
	// Removed sources are no longer usable but history keeps the reference.
	fatalIf(t, s.DeleteFundingSource(reqCtx(), "alice", fs.Id))
	_, err = s.Deposit(reqCtx(), "alice", w.Id, newKey(), &requests.DepositRequest{AmountMinor: 100, FundingSourceId: &fs.Id})
	wantCode(t, err, domain.ErrFundingSourceNotFound)
	wantCode(t, s.DeleteFundingSource(reqCtx(), "alice", fs.Id), domain.ErrFundingSourceNotFound)
	// Validation: only four digits.
	if err := (&requests.CreateFundingSourceRequest{Kind: "card", Label: "Visa", Provider: "Visa", Last4: sp("4111111111111111")}).Validate(); err == nil {
		t.Fatal("a full card number must be rejected")
	}
}

type capturePublisher struct {
	mu     sync.Mutex
	events []services.Event
	traces []string
	fail   bool
}

func (c *capturePublisher) Publish(ctx context.Context, e services.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return errors.New("broker down")
	}
	c.events = append(c.events, e)
	c.traces = append(c.traces, observability.IDsFromOrEmpty(ctx).TraceID)
	return nil
}

func TestOutboxRelay(t *testing.T) {
	requireDB(t)
	pub := &capturePublisher{fail: true}
	s := services.New(services.Config{}, pub)
	ids := observability.NewIDs("sess-12345678", "trace-12345678", "req-123456789")
	ctx := observability.WithIDs(context.Background(), ids)
	w, err := s.CreateWallet(ctx, "alice", &requests.CreateWalletRequest{Name: "W", Currency: "GHS", Kind: "personal"})
	fatalIf(t, err)
	_, err = s.Deposit(ctx, "alice", w.Id, newKey(), &requests.DepositRequest{AmountMinor: 100})
	fatalIf(t, err)

	// Broker down: nothing is published, nothing is lost.
	n, err := s.RelayOnce(reqCtx())
	fatalIf(t, err)
	if n != 0 || len(pub.events) != 0 {
		t.Fatalf("published %d while failing", n)
	}
	var attempts int
	fatalIf(t, admin.QueryRow(`SELECT max(attempts) FROM outbox_events`).Scan(&attempts))
	if attempts != 1 {
		t.Fatalf("attempts=%d", attempts)
	}
	// Broker back: everything goes out once, under the original trace ID.
	pub.fail = false
	n, err = s.RelayOnce(reqCtx())
	fatalIf(t, err)
	if n != 2 || len(pub.events) != 2 {
		t.Fatalf("published=%d events=%d", n, len(pub.events))
	}
	types := pub.events[0].Type + "," + pub.events[1].Type
	if !strings.Contains(types, "wallet.created") || !strings.Contains(types, "deposit.posted") {
		t.Fatalf("types: %s", types)
	}
	for _, tr := range pub.traces {
		if tr != "trace-12345678" {
			t.Fatalf("trace ID not restored on publish: %q", tr)
		}
	}
	n, _ = s.RelayOnce(reqCtx())
	if n != 0 {
		t.Fatalf("events must not be published twice, got %d", n)
	}
	// Event payloads never contain personal text.
	for _, e := range pub.events {
		if strings.Contains(string(e.Payload), "Test wallet") || strings.Contains(string(e.Payload), `"W"`) {
			t.Fatalf("payload leaks a name: %s", e.Payload)
		}
	}
}

func TestAuditAndPurge(t *testing.T) {
	s := newSvc(t)
	db := requireDB(t)
	w := mkWallet(t, s, "alice", models.WalletKindPersonal)
	mkPocket(t, s, "alice", w.Id, "P", nil)
	var n int
	fatalIf(t, db.QueryRow(`SELECT count(*) FROM audit_logs WHERE wallet_id = $1 AND request_id <> ''`, w.Id).Scan(&n))
	if n != 2 {
		t.Fatalf("audit rows with request IDs: %d", n)
	}
	// Idempotency records expire and are purged.
	_, err := deposit(s, "alice", w.Id, 10)
	fatalIf(t, err)
	s.SetClock(func() time.Time { return time.Now().UTC().Add(48 * time.Hour) })
	_, err = deposit(s, "alice", w.Id, 10) // stores a record already expired relative to DB now()? (clock is ahead)
	fatalIf(t, err)
	if _, err := db.Exec(`UPDATE idempotency_records SET expires_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	purged, err := s.PurgeIdempotency(reqCtx())
	fatalIf(t, err)
	if purged != 2 {
		t.Fatalf("purged=%d", purged)
	}
}
