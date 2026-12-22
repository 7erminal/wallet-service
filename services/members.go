package services

import (
	"context"

	"wallet_service/domain"
	"wallet_service/models"
	"wallet_service/observability"
	"wallet_service/repository"
	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

func (s *Service) ListMembers(ctx context.Context, customerID, walletID string) ([]*responses.MemberView, error) {
	out := []*responses.MemberView{}
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if _, err := s.access(tx, walletID, customerID, repository.AccessRead, domain.ActionView); err != nil {
			return err
		}
		rows, err := repository.ListActiveMembers(tx, walletID)
		if err != nil {
			return err
		}
		for i := range rows {
			out = append(out, memberView(&rows[i]))
		}
		return nil
	})
	return out, err
}

// Invite offers a shared-wallet role to another customer, who must accept.
func (s *Service) Invite(ctx context.Context, customerID, walletID string, req *requests.InviteRequest) (*responses.InvitationView, error) {
	var out *responses.InvitationView
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManageMembers)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		if a.Kind != models.WalletKindShared {
			return domain.ErrNotSharedWallet
		}
		if !domain.CanAssignRole(a.Role, req.Role) {
			return domain.ErrForbidden
		}
		m, err := repository.GetMember(tx, walletID, req.InviteeCustomerId, false)
		if err != nil && !repository.IsNoRows(err) {
			return err
		}
		if m != nil && m.Status == models.MemberStatusActive {
			return domain.ErrAlreadyMember
		}
		n, err := repository.CountActiveMembers(tx, walletID)
		if err != nil {
			return err
		}
		if n >= s.cfg.MaxMembersPerWallet {
			return domain.ErrMemberLimit
		}
		now := s.now()
		if err := repository.ExpireStalePending(tx, walletID, req.InviteeCustomerId, now); err != nil {
			return err
		}
		invitee := req.InviteeCustomerId
		inv := &models.WalletInvitation{
			Id: domain.NewUUID(), WalletId: walletID, InvitedBy: customerID, InviteeCustomerId: &invitee,
			Role: req.Role, Status: models.InvitationPending, ExpiresAt: now.Add(s.cfg.InvitationTTL),
		}
		if err := repository.InsertInvitation(tx, inv); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "invitation.created", "invitation", inv.Id, nil,
			map[string]any{"role": inv.Role}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "invitation.created", map[string]any{
			"wallet_id": walletID, "invitation_id": inv.Id, "invitee_customer_id": invitee, "role": inv.Role,
		}); err != nil {
			return err
		}
		got, err := repository.GetInvitation(tx, inv.Id, false)
		if err != nil {
			return err
		}
		out = invitationView(got)
		return nil
	})
	if err == nil {
		observability.Info(ctx, "invitation_created", "wallet_id", walletID, "invitation_id", out.Id, "role", out.Role)
	}
	return out, err
}

// ListMyInvitations returns pending, unexpired invitations addressed to the caller.
func (s *Service) ListMyInvitations(ctx context.Context, customerID string) ([]*responses.InvitationView, error) {
	out := []*responses.InvitationView{}
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		rows, err := repository.ListPendingInvitationsFor(tx, customerID, s.now())
		if err != nil {
			return err
		}
		for i := range rows {
			out = append(out, invitationView(&rows[i]))
		}
		return nil
	})
	return out, err
}

// AcceptInvitation joins the wallet with the invited role.
func (s *Service) AcceptInvitation(ctx context.Context, customerID, invitationID string) (*responses.MemberView, error) {
	var out *responses.MemberView
	expired := false
	var joinedWallet string
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if !domain.IsUUID(invitationID) {
			return domain.ErrInvitationNotFound
		}
		// Peek first so the wallet row is locked BEFORE the invitation row,
		// the same order wallet archiving uses (no deadlock).
		peek, err := repository.GetInvitation(tx, invitationID, false)
		if repository.IsNoRows(err) {
			return domain.ErrInvitationNotFound
		}
		if err != nil {
			return err
		}
		if peek.InviteeCustomerId == nil || *peek.InviteeCustomerId != customerID {
			return domain.ErrInvitationNotFound
		}
		w, err := repository.LockWallet(tx, peek.WalletId)
		if err != nil {
			return err
		}
		inv, err := repository.GetInvitation(tx, invitationID, true)
		if err != nil {
			return err
		}
		if inv.Status != models.InvitationPending {
			return domain.ErrInvitationNotPending
		}
		if !inv.ExpiresAt.After(s.now()) {
			if err := repository.ExpireInvitation(tx, inv.Id); err != nil {
				return err
			}
			expired = true // committed, then reported below
			return nil
		}
		if w.Status != models.WalletStatusActive {
			return domain.ErrWalletArchived
		}
		n, err := repository.CountActiveMembers(tx, w.Id)
		if err != nil {
			return err
		}
		if n >= s.cfg.MaxMembersPerWallet {
			return domain.ErrMemberLimit
		}
		inviter := inv.InvitedBy
		m := &models.WalletMember{
			Id: domain.NewUUID(), WalletId: w.Id, CustomerId: customerID, Role: inv.Role,
			Status: models.MemberStatusActive, InvitedBy: &inviter, JoinedAt: s.now(),
		}
		if err := repository.UpsertMember(tx, m); err != nil {
			return err
		}
		if err := repository.SetInvitationStatus(tx, inv.Id, models.InvitationAccepted); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, w.Id, "invitation.accepted", "invitation", inv.Id, nil,
			map[string]any{"role": inv.Role}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", w.Id, "member.joined",
			map[string]any{"wallet_id": w.Id, "customer_id": customerID, "role": inv.Role}); err != nil {
			return err
		}
		got, err := repository.GetMember(tx, w.Id, customerID, false)
		if err != nil {
			return err
		}
		out = memberView(got)
		joinedWallet = w.Id
		return nil
	})
	if err != nil {
		return nil, err
	}
	if expired {
		return nil, domain.ErrInvitationExpired
	}
	observability.Info(ctx, "invitation_accepted", "invitation_id", invitationID, "wallet_id", joinedWallet)
	return out, nil
}

// DeclineInvitation turns an invitation down.
func (s *Service) DeclineInvitation(ctx context.Context, customerID, invitationID string) (*responses.InvitationView, error) {
	var out *responses.InvitationView
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		if !domain.IsUUID(invitationID) {
			return domain.ErrInvitationNotFound
		}
		inv, err := repository.GetInvitation(tx, invitationID, true)
		if repository.IsNoRows(err) {
			return domain.ErrInvitationNotFound
		}
		if err != nil {
			return err
		}
		if inv.InviteeCustomerId == nil || *inv.InviteeCustomerId != customerID {
			return domain.ErrInvitationNotFound
		}
		if inv.Status != models.InvitationPending {
			return domain.ErrInvitationNotPending
		}
		if err := repository.SetInvitationStatus(tx, inv.Id, models.InvitationDeclined); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, inv.WalletId, "invitation.declined", "invitation", inv.Id, nil, nil); err != nil {
			return err
		}
		got, err := repository.GetInvitation(tx, inv.Id, false)
		if err != nil {
			return err
		}
		out = invitationView(got)
		return nil
	})
	return out, err
}

// ChangeRole changes a member's role. Owners can set admin/contributor/viewer;
// admins can only manage contributors and viewers.
func (s *Service) ChangeRole(ctx context.Context, customerID, walletID, targetID string, req *requests.ChangeRoleRequest) (*responses.MemberView, error) {
	var out *responses.MemberView
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionManageMembers)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		t, err := s.activeMember(tx, walletID, targetID)
		if err != nil {
			return err
		}
		if t.Role == domain.RoleOwner {
			return domain.ErrCannotModifyOwner
		}
		if !domain.CanAssignRole(a.Role, t.Role) || !domain.CanAssignRole(a.Role, req.Role) {
			return domain.ErrForbidden
		}
		if err := repository.SetMemberRole(tx, walletID, targetID, req.Role); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "member.role_changed", "member", t.Id,
			map[string]any{"role": t.Role}, map[string]any{"role": req.Role}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "member.role_changed",
			map[string]any{"wallet_id": walletID, "customer_id": targetID, "role": req.Role}); err != nil {
			return err
		}
		got, err := repository.GetMember(tx, walletID, targetID, false)
		if err != nil {
			return err
		}
		out = memberView(got)
		return nil
	})
	return out, err
}

func (s *Service) activeMember(tx repository.Tx, walletID, customerID string) (*models.WalletMember, error) {
	if !domain.IsValidCustomerID(customerID) {
		return nil, domain.ErrMemberNotFound
	}
	m, err := repository.GetMember(tx, walletID, customerID, true)
	if repository.IsNoRows(err) {
		return nil, domain.ErrMemberNotFound
	}
	if err != nil {
		return nil, err
	}
	if m.Status != models.MemberStatusActive {
		return nil, domain.ErrMemberNotFound
	}
	return m, nil
}

// RemoveMember removes a member, or lets a non-owner leave (targetID == caller).
// The wallet row is locked exclusively, so any in-flight money movement by the
// removed member finishes first and none can start afterwards.
func (s *Service) RemoveMember(ctx context.Context, customerID, walletID, targetID string) error {
	return s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		// ActionView: leaving yourself needs no management right; removing others is checked below.
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionView)
		if err != nil {
			return err
		}
		t, err := s.activeMember(tx, walletID, targetID)
		if err != nil {
			return err
		}
		self := targetID == customerID
		if t.Role == domain.RoleOwner {
			if self {
				return domain.ErrOwnerCannotLeave
			}
			return domain.ErrCannotModifyOwner
		}
		if !self {
			if !domain.Can(a.Role, domain.ActionManageMembers) || !domain.CanAssignRole(a.Role, t.Role) {
				return domain.ErrForbidden
			}
		}
		if err := repository.RemoveMember(tx, walletID, targetID); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "member.removed", "member", t.Id,
			map[string]any{"role": t.Role}, nil); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "member.removed",
			map[string]any{"wallet_id": walletID, "customer_id": targetID, "left": self}); err != nil {
			return err
		}
		observability.Info(ctx, "member_removed", "wallet_id", walletID, "left", self)
		return nil
	})
}

// TransferOwnership hands the wallet to another active member; the previous
// owner becomes an admin. There is always exactly one owner.
func (s *Service) TransferOwnership(ctx context.Context, customerID, walletID string, req *requests.OwnershipTransferRequest) (*responses.WalletSummary, error) {
	var out *responses.WalletSummary
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		a, err := s.access(tx, walletID, customerID, repository.AccessExclusive, domain.ActionTransferOwnership)
		if err != nil {
			return err
		}
		if err := requireActive(a); err != nil {
			return err
		}
		if a.Kind != models.WalletKindShared {
			return domain.ErrNotSharedWallet
		}
		if req.NewOwnerCustomerId == customerID {
			return domain.ErrValidation.With("you already own this wallet")
		}
		t, err := s.activeMember(tx, walletID, req.NewOwnerCustomerId)
		if err != nil {
			return err
		}
		// Demote first: only one active owner may exist at any moment.
		if err := repository.SetMemberRole(tx, walletID, customerID, domain.RoleAdmin); err != nil {
			return err
		}
		if err := repository.SetMemberRole(tx, walletID, t.CustomerId, domain.RoleOwner); err != nil {
			return err
		}
		if err := repository.SetWalletOwner(tx, walletID, t.CustomerId); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, customerID, walletID, "wallet.ownership_transferred", "wallet", walletID,
			nil, map[string]any{"new_owner": t.CustomerId}); err != nil {
			return err
		}
		if err := s.emit(ctx, tx, "wallet", walletID, "wallet.ownership_transferred",
			map[string]any{"wallet_id": walletID, "previous_owner": customerID, "new_owner": t.CustomerId}); err != nil {
			return err
		}
		row, err := repository.GetSummary(tx, walletID, customerID)
		if err != nil {
			return err
		}
		out = summaryView(row)
		return nil
	})
	return out, err
}
