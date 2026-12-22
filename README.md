# wallet-service

Money-management backend: wallets, pockets, allocation rules, deposits, withdrawals,
transfers, shared wallets, history. Go, Beego v2, PostgreSQL, double-entry ledger.

## Run it

```bash
go get github.com/lib/pq && go mod tidy          # one time: adds the Postgres driver

createdb wallet_service
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/20261213_001_init.up.sql

export DATABASE_URL="postgres://user:pass@127.0.0.1:5432/wallet_service?sslmode=disable"
go run .                                          # or set sqlconn in conf/app.conf
```

Tests (need an EMPTY, disposable Postgres database; every table is truncated per test):

```bash
WALLET_TEST_DB_URL="postgres://user:pass@127.0.0.1:5432/wallet_test?sslmode=disable" go test -race ./...
```

Without `WALLET_TEST_DB_URL` the database tests are skipped.

## Layout

| Folder | What lives there |
|---|---|
| `domain/` | Pure business rules: errors, money/currency, allocation maths, roles. No DB, no HTTP. |
| `models/` | Beego ORM models (match the migration). |
| `migrations/` | The authoritative schema, with CHECKs and triggers that enforce the ledger rules. |
| `repository/` | Every SQL statement. Takes the open transaction. |
| `services/` | Use cases. One public method = one transaction. Idempotency, locking, audit, outbox. |
| `structs/requests`, `structs/responses` | Your DTO style: `StatusCode / Result / StatusMessage`. |
| `controllers/`, `routers/` | Thin HTTP layer. |
| `middleware/`, `observability/` | Tracing, access log, panic recovery, caller identity. |

## Calling it

Every `/v1` request needs the header `X-Customer-Id` (set by the gateway after it has authenticated
the caller; the gateway must strip any client-supplied value). Money movements also need
`Idempotency-Key` (8-64 characters: letters, digits, `-`, `_`). Amounts are whole **minor units**
(pesewas/cents). Percentages are **basis points** (10000 = 100%).

| Method and path | Purpose |
|---|---|
| `POST /v1/wallets` | `{"Name","Currency","Kind":"personal\|shared"}` |
| `GET /v1/wallets[?include_archived=true]` | My wallets with balances |
| `GET /v1/wallets/:walletId` | Wallet + active pockets + balances (ETag = version) |
| `PATCH /v1/wallets/:walletId` | Rename (optional `If-Match: <version>`) |
| `POST /v1/wallets/:walletId/archive` | Only when empty |
| `POST /v1/wallets/:walletId/pockets` | `{"Name","Color","Purpose","GoalAmountMinor"}` |
| `GET /v1/wallets/:walletId/pockets[?include_archived=true]`, `GET .../pockets/:pocketId` | |
| `PATCH .../pockets/:pocketId` | Partial update (optional `If-Match`) |
| `POST .../pockets/:pocketId/archive` | `{"SweepToMain":true}` if it holds money |
| `GET/PUT /v1/wallets/:walletId/allocation-rule` | See below |
| `POST .../allocation-rule/preview` | `{"AmountMinor"}` shows the split without moving money |
| `POST /v1/wallets/:walletId/deposits` | `{"AmountMinor","FundingSourceId?","Description?"}` |
| `POST /v1/wallets/:walletId/withdrawals` | `{"AmountMinor","PocketId?","FundingSourceId?","Description?"}` |
| `POST /v1/wallets/:walletId/transfers` | `{"AmountMinor","From":"main\|<pocketId>","To":"main\|<pocketId>"}` |
| `GET .../transactions?type=&pocket_id=&from=&to=&limit=&cursor=` | Newest first, cursor paging |
| `GET .../transactions/:transactionId` | With ledger postings |
| `GET .../members`, `PATCH .../members/:customerId`, `DELETE .../members/:customerId` | Delete on yourself = leave |
| `POST .../invitations` | `{"InviteeCustomerId","Role":"admin\|contributor\|viewer"}` (shared wallets) |
| `GET /v1/invitations`, `POST /v1/invitations/:id/accept`, `POST .../decline` | Invitations addressed to me |
| `POST .../ownership-transfer` | `{"NewOwnerCustomerId"}` |
| `POST/GET /v1/funding-sources`, `DELETE /v1/funding-sources/:id` | Labels only (last 4 digits at most) |

Allocation rule bodies:

```json
{"Mode":"percentage","Items":[{"PocketId":"…","Priority":1,"PercentBp":2000}]}
{"Mode":"fixed_priority","Items":[
  {"PocketId":"…","Priority":1,"FixedAmountMinor":50000},
  {"PocketId":"…","Priority":2,"FillToGoal":true}]}
```

Whatever the rule does not allocate stays in the main balance.

Errors always look like

```json
{"StatusCode":422,"Result":null,"StatusMessage":"insufficient funds","ErrorCode":"insufficient_funds","RequestId":"…"}
```

`ErrorCode` is stable for programs; quote `RequestId` to find the log lines.

## Roles

| | view | deposit | transfer / pockets / rule / members | withdraw | archive wallet, transfer ownership |
|---|---|---|---|---|---|
| owner | yes | yes | yes | yes | yes |
| admin | yes | yes | yes | no | no |
| contributor | yes | yes | no | no | no |
| viewer | yes | no | no | no | no |

Change it in `domain/roles.go` (and its test) if admins should be able to withdraw.

## How the money is kept safe

* Every movement is one **journal entry** whose **postings sum to zero**, written in a single transaction.
  The database refuses an unbalanced entry (checked at COMMIT) and a negative balance, and refuses
  UPDATE/DELETE on postings.
* **Idempotency**: the key is claimed inside the same transaction as the money movement. A repeat with
  the same key and body returns the original response (`Idempotent-Replayed: true`); a different body with
  the same key gets `idempotency_key_reused`; two simultaneous retries execute once. Failed attempts store
  nothing, so they can be retried. Records expire after 24 hours.
* **Locking**: wallet row, then member row, then ledger accounts in sorted ID order, so concurrent
  transfers cannot deadlock and removing a member waits for their in-flight movement.
* **Reconciliation** runs hourly and logs `reconciliation_mismatch` at ERROR if a cached balance differs
  from its postings, an entry does not sum to zero, or the whole ledger does not.
* **Outbox**: events are written with the change and published by a relay (default: logged). Plug a broker
  in by implementing `services.Publisher` and passing it to `services.New` in `main.go`.

## Troubleshooting

Every log line is JSON with `service`, `session_id`, `trace_id`, `request_id`. Take the `RequestId` from
an error response and filter the logs on it. Money operations log `deposit_posted`, `deposit_replayed`,
`withdrawal_rejected` (with the reason code), and so on. Logs never contain customer IDs, wallet or pocket
names, descriptions, idempotency keys, request bodies or query values. Unexpected errors log one
`unexpected_error` line with the PostgreSQL error code and constraint name (never the offending values).
