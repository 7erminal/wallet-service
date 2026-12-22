package repository

import (
	"time"

	"wallet_service/models"
)

const memberColumns = `id, wallet_id, customer_id, role, status, invited_by, joined_at, removed_at,
       version, created_at, updated_at`

func InsertMember(tx Tx, m *models.WalletMember) error {
	_, err := exec(tx, `INSERT INTO wallet_members (id, wallet_id, customer_id, role, status, invited_by, version)
	                    VALUES (?,?,?,?, 'active', ?, 1)`,
		m.Id, m.WalletId, m.CustomerId, m.Role, nsp(m.InvitedBy))
	return err
}

// UpsertMember adds a member, or re-activates a previously removed one with a
// new role. It never touches an active member's row (callers check first).
func UpsertMember(tx Tx, m *models.WalletMember) error {
	_, err := exec(tx, `INSERT INTO wallet_members (id, wallet_id, customer_id, role, status, invited_by, version)
	                    VALUES (?,?,?,?, 'active', ?, 1)
	                    ON CONFLICT (wallet_id, customer_id) DO UPDATE
	                      SET role = EXCLUDED.role, status = 'active', invited_by = EXCLUDED.invited_by,
	                          joined_at = now(), removed_at = NULL,
	                          version = wallet_members.version + 1, updated_at = now()`,
		m.Id, m.WalletId, m.CustomerId, m.Role, nsp(m.InvitedBy))
	return err
}

// GetMember returns orm.ErrNoRows when the customer was never a member.
// Removed members are returned too (check Status). With forUpdate the row is locked.
func GetMember(tx Tx, walletID, customerID string, forUpdate bool) (*models.WalletMember, error) {
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	var m models.WalletMember
	err := tx.Raw(`SELECT `+memberColumns+` FROM wallet_members WHERE wallet_id = ? AND customer_id = ?`+lock,
		walletID, customerID).QueryRow(&m)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func ListActiveMembers(tx Tx, walletID string) ([]models.WalletMember, error) {
	var rows []models.WalletMember
	_, err := tx.Raw(`SELECT `+memberColumns+` FROM wallet_members
	                  WHERE wallet_id = ? AND status = 'active'
	                  ORDER BY CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'contributor' THEN 2 ELSE 3 END,
	                           joined_at, customer_id`, walletID).QueryRows(&rows)
	return rows, err
}

func CountActiveMembers(tx Tx, walletID string) (int, error) {
	var n int
	err := tx.Raw(`SELECT count(*) FROM wallet_members WHERE wallet_id = ? AND status = 'active'`, walletID).QueryRow(&n)
	return n, err
}

func SetMemberRole(tx Tx, walletID, customerID, role string) error {
	_, err := exec(tx, `UPDATE wallet_members SET role = ?, version = version + 1, updated_at = now()
	                    WHERE wallet_id = ? AND customer_id = ? AND status = 'active'`, role, walletID, customerID)
	return err
}

func RemoveMember(tx Tx, walletID, customerID string) error {
	_, err := exec(tx, `UPDATE wallet_members SET status = 'removed', removed_at = now(),
	                           version = version + 1, updated_at = now()
	                    WHERE wallet_id = ? AND customer_id = ? AND status = 'active'`, walletID, customerID)
	return err
}

// ---- invitations --------------------------------------------------------------------------

const invitationColumns = `id, wallet_id, invited_by, invitee_customer_id, invitee_contact, token_hash,
       role, status, expires_at, responded_at, created_at`

func InsertInvitation(tx Tx, i *models.WalletInvitation) error {
	_, err := exec(tx, `INSERT INTO wallet_invitations
	      (id, wallet_id, invited_by, invitee_customer_id, invitee_contact, role, status, expires_at)
	    VALUES (?,?,?,?,?,?, 'pending', ?::timestamptz)`,
		i.Id, i.WalletId, i.InvitedBy, nsp(i.InviteeCustomerId), nsp(i.InviteeContact), i.Role, ts(i.ExpiresAt))
	return err
}

func GetInvitation(tx Tx, id string, forUpdate bool) (*models.WalletInvitation, error) {
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	var i models.WalletInvitation
	err := tx.Raw(`SELECT `+invitationColumns+` FROM wallet_invitations WHERE id = ?`+lock, id).QueryRow(&i)
	if err != nil {
		return nil, err
	}
	return &i, nil
}

func SetInvitationStatus(tx Tx, id, status string) error {
	_, err := exec(tx, `UPDATE wallet_invitations SET status = ?, responded_at = now() WHERE id = ?`, status, id)
	return err
}

// ListPendingInvitationsFor lists unexpired pending invitations addressed to a customer.
func ListPendingInvitationsFor(tx Tx, customerID string, now time.Time) ([]models.WalletInvitation, error) {
	var rows []models.WalletInvitation
	_, err := tx.Raw(`SELECT `+invitationColumns+` FROM wallet_invitations
	                  WHERE invitee_customer_id = ? AND status = 'pending' AND expires_at > ?::timestamptz
	                  ORDER BY created_at, id`, customerID, ts(now)).QueryRows(&rows)
	return rows, err
}

// ExpireInvitation marks a pending invitation whose time has passed.
func ExpireInvitation(tx Tx, id string) error {
	_, err := exec(tx, `UPDATE wallet_invitations SET status = 'expired', responded_at = now()
	                    WHERE id = ? AND status = 'pending'`, id)
	return err
}
