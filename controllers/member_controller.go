package controllers

import (
	"net/http"

	"wallet_service/structs/requests"
	"wallet_service/structs/responses"
)

// MemberController handles shared-wallet members and invitations.
type MemberController struct {
	BaseController
}

// List handles GET /v1/wallets/:walletId/members.
func (c *MemberController) List() {
	list, err := service().ListMembers(c.ctx(), c.customer(), c.pathParam(":walletId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.MemberViewsResponseDTO{StatusCode: http.StatusOK, Result: list, StatusMessage: "OK"})
}

// ChangeRole handles PATCH /v1/wallets/:walletId/members/:customerId.
func (c *MemberController) ChangeRole() {
	var req requests.ChangeRoleRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	m, err := service().ChangeRole(c.ctx(), c.customer(), c.pathParam(":walletId"), c.pathParam(":customerId"), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.MemberViewResponseDTO{StatusCode: http.StatusOK, Result: m, StatusMessage: "Role updated"})
}

// Remove handles DELETE /v1/wallets/:walletId/members/:customerId (also "leave" when it is you).
func (c *MemberController) Remove() {
	if err := service().RemoveMember(c.ctx(), c.customer(), c.pathParam(":walletId"), c.pathParam(":customerId")); err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.MemberViewResponseDTO{StatusCode: http.StatusOK, StatusMessage: "Member removed"})
}

// Invite handles POST /v1/wallets/:walletId/invitations.
func (c *MemberController) Invite() {
	var req requests.InviteRequest
	if !c.bind(&req, false) {
		return
	}
	if err := req.Validate(); err != nil {
		c.fail(err)
		return
	}
	inv, err := service().Invite(c.ctx(), c.customer(), c.pathParam(":walletId"), &req)
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusCreated, responses.InvitationViewResponseDTO{StatusCode: http.StatusCreated, Result: inv, StatusMessage: "Invitation sent"})
}

// MyInvitations handles GET /v1/invitations (pending invitations addressed to me).
func (c *MemberController) MyInvitations() {
	list, err := service().ListMyInvitations(c.ctx(), c.customer())
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.InvitationViewsResponseDTO{StatusCode: http.StatusOK, Result: list, StatusMessage: "OK"})
}

// Accept handles POST /v1/invitations/:invitationId/accept.
func (c *MemberController) Accept() {
	m, err := service().AcceptInvitation(c.ctx(), c.customer(), c.pathParam(":invitationId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.MemberViewResponseDTO{StatusCode: http.StatusOK, Result: m, StatusMessage: "Invitation accepted"})
}

// Decline handles POST /v1/invitations/:invitationId/decline.
func (c *MemberController) Decline() {
	inv, err := service().DeclineInvitation(c.ctx(), c.customer(), c.pathParam(":invitationId"))
	if err != nil {
		c.fail(err)
		return
	}
	c.respondJSON(http.StatusOK, responses.InvitationViewResponseDTO{StatusCode: http.StatusOK, Result: inv, StatusMessage: "Invitation declined"})
}
