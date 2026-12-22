// @APIVersion 1.0.0
// @Title wallet-service API
// @Description Wallets, pockets, allocation rules, deposits, withdrawals, transfers, shared wallets and history.
package routers

import (
	"wallet_service/controllers"

	beego "github.com/beego/beego/v2/server/web"
)

func init() {
	beego.Router("/health", &controllers.HealthController{}, "get:Get")

	ns := beego.NewNamespace("/v1",
		// Wallets
		beego.NSRouter("/wallets", &controllers.WalletController{}, "post:Create;get:List"),
		beego.NSRouter("/wallets/:walletId", &controllers.WalletController{}, "get:Get;patch:Update"),
		beego.NSRouter("/wallets/:walletId/archive", &controllers.WalletController{}, "post:Archive"),
		beego.NSRouter("/wallets/:walletId/ownership-transfer", &controllers.WalletController{}, "post:TransferOwnership"),

		// Pockets
		beego.NSRouter("/wallets/:walletId/pockets", &controllers.PocketController{}, "post:Create;get:List"),
		beego.NSRouter("/wallets/:walletId/pockets/:pocketId", &controllers.PocketController{}, "get:Get;patch:Update"),
		beego.NSRouter("/wallets/:walletId/pockets/:pocketId/archive", &controllers.PocketController{}, "post:Archive"),

		// Allocation rule
		beego.NSRouter("/wallets/:walletId/allocation-rule", &controllers.RuleController{}, "get:Get;put:Put"),
		beego.NSRouter("/wallets/:walletId/allocation-rule/preview", &controllers.RuleController{}, "post:Preview"),

		// Money movement (Idempotency-Key header required)
		beego.NSRouter("/wallets/:walletId/deposits", &controllers.MoneyController{}, "post:Deposit"),
		beego.NSRouter("/wallets/:walletId/withdrawals", &controllers.MoneyController{}, "post:Withdraw"),
		beego.NSRouter("/wallets/:walletId/transfers", &controllers.MoneyController{}, "post:Transfer"),

		// History
		beego.NSRouter("/wallets/:walletId/transactions", &controllers.TransactionController{}, "get:List"),
		beego.NSRouter("/wallets/:walletId/transactions/:transactionId", &controllers.TransactionController{}, "get:Get"),

		// Shared wallets
		beego.NSRouter("/wallets/:walletId/members", &controllers.MemberController{}, "get:List"),
		beego.NSRouter("/wallets/:walletId/members/:customerId", &controllers.MemberController{}, "patch:ChangeRole;delete:Remove"),
		beego.NSRouter("/wallets/:walletId/invitations", &controllers.MemberController{}, "post:Invite"),
		beego.NSRouter("/invitations", &controllers.MemberController{}, "get:MyInvitations"),
		beego.NSRouter("/invitations/:invitationId/accept", &controllers.MemberController{}, "post:Accept"),
		beego.NSRouter("/invitations/:invitationId/decline", &controllers.MemberController{}, "post:Decline"),

		// Funding sources (virtual labels)
		beego.NSRouter("/funding-sources", &controllers.FundingController{}, "post:Create;get:List"),
		beego.NSRouter("/funding-sources/:fundingSourceId", &controllers.FundingController{}, "delete:Delete"),
	)
	beego.AddNamespace(ns)
}
