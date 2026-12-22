package domain

// Wallet roles. A personal wallet has exactly one member: its owner.
const (
	RoleOwner       = "owner"
	RoleAdmin       = "admin"
	RoleContributor = "contributor"
	RoleViewer      = "viewer"
)

// Action is something a member may try to do in a wallet.
type Action int

const (
	ActionView Action = iota
	ActionDeposit
	ActionTransfer // between main and pockets, or pocket to pocket
	ActionWithdraw
	ActionManagePockets
	ActionManageRule
	ActionManageMembers // invite, change roles, remove
	ActionArchiveWallet
	ActionTransferOwnership
)

// permissions is the role matrix. Withdrawing from a shared wallet is the
// riskiest permission, so it is owner-only by default; change it here (and
// in the tests) if the product decides admins may withdraw.
var permissions = map[string]map[Action]bool{
	RoleOwner: {
		ActionView: true, ActionDeposit: true, ActionTransfer: true, ActionWithdraw: true,
		ActionManagePockets: true, ActionManageRule: true, ActionManageMembers: true,
		ActionArchiveWallet: true, ActionTransferOwnership: true,
	},
	RoleAdmin: {
		ActionView: true, ActionDeposit: true, ActionTransfer: true,
		ActionManagePockets: true, ActionManageRule: true, ActionManageMembers: true,
	},
	RoleContributor: {ActionView: true, ActionDeposit: true},
	RoleViewer:      {ActionView: true},
}

// Can reports whether role may perform action.
func Can(role string, a Action) bool { return permissions[role][a] }

// IsValidRole reports whether s is a known role.
func IsValidRole(s string) bool { _, ok := permissions[s]; return ok }

// CanAssignRole reports whether an actor with actorRole may grant (or
// revoke) targetRole to somebody else. Nobody becomes owner this way:
// ownership only changes through an ownership transfer.
func CanAssignRole(actorRole, targetRole string) bool {
	switch actorRole {
	case RoleOwner:
		return targetRole == RoleAdmin || targetRole == RoleContributor || targetRole == RoleViewer
	case RoleAdmin:
		return targetRole == RoleContributor || targetRole == RoleViewer
	}
	return false
}
