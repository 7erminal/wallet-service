-- wallet-service initial schema (PostgreSQL 14+).
-- Apply with:  psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/20261213_001_init.up.sql
-- Money is BIGINT minor units. IDs are application-generated UUID text.

BEGIN;

-- ---------------------------------------------------------------------------
-- Wallets, ledger accounts, pockets
-- ---------------------------------------------------------------------------

CREATE TABLE wallets (
    id                VARCHAR(36)  PRIMARY KEY,
    owner_customer_id VARCHAR(36)  NOT NULL,
    kind              VARCHAR(16)  NOT NULL CHECK (kind IN ('personal', 'shared')),
    name              VARCHAR(100) NOT NULL,
    currency          CHAR(3)      NOT NULL,
    status            VARCHAR(16)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    version           INT          NOT NULL DEFAULT 1,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    archived_at       TIMESTAMPTZ  NULL
);
CREATE INDEX wallets_owner_idx ON wallets (owner_customer_id);

-- balance_minor is a cached running total of this account's postings, updated
-- in the same transaction as the postings. The postings are the source of truth.
-- System accounts (wallet_id IS NULL, kind = external_clearing) are not
-- balance-tracked: every deposit touches them, so updating them would
-- serialize all deposits. Their balance is computed from postings.
CREATE TABLE ledger_accounts (
    id            VARCHAR(36) PRIMARY KEY,
    wallet_id     VARCHAR(36) NULL REFERENCES wallets (id),
    kind          VARCHAR(24) NOT NULL CHECK (kind IN ('main', 'pocket', 'withdrawal_hold', 'external_clearing')),
    currency      CHAR(3)     NOT NULL,
    balance_minor BIGINT      NOT NULL DEFAULT 0,
    system_code   VARCHAR(64) NULL UNIQUE,
    status        VARCHAR(16) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'closed')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ledger_accounts_no_overdraft CHECK (kind = 'external_clearing' OR balance_minor >= 0),
    CONSTRAINT ledger_accounts_system_shape CHECK ((wallet_id IS NULL) = (kind = 'external_clearing'))
);
CREATE INDEX ledger_accounts_wallet_kind_idx ON ledger_accounts (wallet_id, kind);
CREATE UNIQUE INDEX ledger_accounts_one_main_per_wallet ON ledger_accounts (wallet_id) WHERE kind = 'main';
CREATE UNIQUE INDEX ledger_accounts_one_hold_per_wallet ON ledger_accounts (wallet_id) WHERE kind = 'withdrawal_hold';

CREATE TABLE pockets (
    id                VARCHAR(36)  PRIMARY KEY,
    wallet_id         VARCHAR(36)  NOT NULL REFERENCES wallets (id),
    account_id        VARCHAR(36)  NOT NULL UNIQUE REFERENCES ledger_accounts (id),
    name              VARCHAR(60)  NOT NULL,
    purpose           VARCHAR(255) NOT NULL DEFAULT '',
    color             VARCHAR(16)  NOT NULL,
    goal_amount_minor BIGINT       NULL CHECK (goal_amount_minor IS NULL OR goal_amount_minor > 0),
    sort_order        INT          NOT NULL DEFAULT 0,
    status            VARCHAR(16)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    version           INT          NOT NULL DEFAULT 1,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    archived_at       TIMESTAMPTZ  NULL
);
CREATE INDEX pockets_wallet_sort_idx ON pockets (wallet_id, sort_order);
CREATE UNIQUE INDEX pockets_unique_active_name ON pockets (wallet_id, lower(name)) WHERE status = 'active';

-- ---------------------------------------------------------------------------
-- Membership and invitations
-- ---------------------------------------------------------------------------

CREATE TABLE wallet_members (
    id          VARCHAR(36) PRIMARY KEY,
    wallet_id   VARCHAR(36) NOT NULL REFERENCES wallets (id),
    customer_id VARCHAR(36) NOT NULL,
    role        VARCHAR(16) NOT NULL CHECK (role IN ('owner', 'admin', 'contributor', 'viewer')),
    status      VARCHAR(16) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'removed')),
    invited_by  VARCHAR(36) NULL,
    joined_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    removed_at  TIMESTAMPTZ NULL,
    version     INT         NOT NULL DEFAULT 1,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (wallet_id, customer_id)
);
CREATE INDEX wallet_members_customer_idx ON wallet_members (customer_id);
-- A wallet always has exactly one active owner.
CREATE UNIQUE INDEX wallet_members_one_active_owner ON wallet_members (wallet_id)
    WHERE role = 'owner' AND status = 'active';

CREATE TABLE wallet_invitations (
    id                   VARCHAR(36)  PRIMARY KEY,
    wallet_id            VARCHAR(36)  NOT NULL REFERENCES wallets (id),
    invited_by           VARCHAR(36)  NOT NULL,
    invitee_customer_id  VARCHAR(36)  NULL,
    invitee_contact      VARCHAR(255) NULL,
    token_hash           VARCHAR(64)  NULL UNIQUE,
    role                 VARCHAR(16)  NOT NULL CHECK (role IN ('admin', 'contributor', 'viewer')),
    status               VARCHAR(16)  NOT NULL DEFAULT 'pending'
                         CHECK (status IN ('pending', 'accepted', 'declined', 'revoked', 'expired')),
    expires_at           TIMESTAMPTZ  NOT NULL,
    responded_at         TIMESTAMPTZ  NULL,
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT now()
);
CREATE INDEX wallet_invitations_wallet_idx ON wallet_invitations (wallet_id);
CREATE INDEX wallet_invitations_invitee_idx ON wallet_invitations (invitee_customer_id, status);
CREATE UNIQUE INDEX wallet_invitations_one_pending ON wallet_invitations (wallet_id, invitee_customer_id)
    WHERE status = 'pending';

-- ---------------------------------------------------------------------------
-- Allocation rules (immutable once written; a change creates a new version)
-- ---------------------------------------------------------------------------

CREATE TABLE allocation_rules (
    id         VARCHAR(36) PRIMARY KEY,
    wallet_id  VARCHAR(36) NOT NULL REFERENCES wallets (id),
    mode       VARCHAR(24) NOT NULL CHECK (mode IN ('percentage', 'fixed_priority')),
    is_active  BOOLEAN     NOT NULL DEFAULT TRUE,
    version    INT         NOT NULL DEFAULT 1,
    created_by VARCHAR(36) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (wallet_id, version)
);
CREATE UNIQUE INDEX allocation_rules_one_active ON allocation_rules (wallet_id) WHERE is_active;

CREATE TABLE allocation_rule_items (
    id                 BIGSERIAL   PRIMARY KEY,
    rule_id            VARCHAR(36) NOT NULL REFERENCES allocation_rules (id),
    pocket_id          VARCHAR(36) NOT NULL REFERENCES pockets (id),
    priority           INT         NOT NULL DEFAULT 0,
    percent_bp         INT         NULL CHECK (percent_bp IS NULL OR percent_bp BETWEEN 1 AND 10000),
    fixed_amount_minor BIGINT      NULL CHECK (fixed_amount_minor IS NULL OR fixed_amount_minor > 0),
    fill_to_goal       BOOLEAN     NOT NULL DEFAULT FALSE,
    UNIQUE (rule_id, pocket_id)
);
CREATE INDEX allocation_rule_items_rule_idx ON allocation_rule_items (rule_id);

-- ---------------------------------------------------------------------------
-- Funding sources (virtual budgeting: user-entered labels, never real card data)
-- ---------------------------------------------------------------------------

CREATE TABLE funding_sources (
    id          VARCHAR(36)  PRIMARY KEY,
    customer_id VARCHAR(36)  NOT NULL,
    kind        VARCHAR(24)  NOT NULL CHECK (kind IN ('card', 'mobile_money', 'bank_account')),
    label       VARCHAR(100) NOT NULL,
    provider    VARCHAR(50)  NOT NULL,
    last4       CHAR(4)      NULL,
    status      VARCHAR(16)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT now(),
    archived_at TIMESTAMPTZ  NULL
);
CREATE INDEX funding_sources_customer_idx ON funding_sources (customer_id);

-- ---------------------------------------------------------------------------
-- The ledger
-- ---------------------------------------------------------------------------

CREATE TABLE journal_entries (
    id                VARCHAR(36)  PRIMARY KEY,
    wallet_id         VARCHAR(36)  NOT NULL REFERENCES wallets (id),
    type              VARCHAR(24)  NOT NULL CHECK (type IN
                      ('deposit', 'withdrawal', 'withdrawal_settle', 'withdrawal_release',
                       'transfer', 'pocket_sweep', 'reversal')),
    status            VARCHAR(16)  NOT NULL CHECK (status IN ('pending', 'posted', 'reversed')),
    amount_minor      BIGINT       NOT NULL CHECK (amount_minor > 0),
    currency          CHAR(3)      NOT NULL,
    initiated_by      VARCHAR(36)  NOT NULL,
    idempotency_key   VARCHAR(128) NOT NULL,
    funding_source_id VARCHAR(36)  NULL REFERENCES funding_sources (id),
    external_ref      VARCHAR(100) NULL,
    reverses_entry_id VARCHAR(36)  NULL REFERENCES journal_entries (id),
    rule_id           VARCHAR(36)  NULL REFERENCES allocation_rules (id),
    rule_version      INT          NULL,
    description       VARCHAR(255) NOT NULL DEFAULT '',
    metadata          JSONB        NULL,
    posted_at         TIMESTAMPTZ  NULL,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    UNIQUE (wallet_id, idempotency_key)
);
CREATE INDEX journal_entries_history_idx ON journal_entries (wallet_id, created_at DESC, id DESC);
CREATE INDEX journal_entries_external_ref_idx ON journal_entries (external_ref);

-- Immutable ledger lines. Per entry they always sum to zero.
CREATE TABLE postings (
    id                  BIGSERIAL   PRIMARY KEY,
    entry_id            VARCHAR(36) NOT NULL REFERENCES journal_entries (id),
    account_id          VARCHAR(36) NOT NULL REFERENCES ledger_accounts (id),
    wallet_id           VARCHAR(36) NOT NULL,
    amount_minor        BIGINT      NOT NULL CHECK (amount_minor <> 0),
    currency            CHAR(3)     NOT NULL,
    balance_after_minor BIGINT      NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX postings_entry_idx ON postings (entry_id);
CREATE INDEX postings_account_idx ON postings (account_id, id);
CREATE INDEX postings_wallet_idx ON postings (wallet_id, id);

-- Postings are append-only, enforced by the database itself.
CREATE FUNCTION postings_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'postings are append-only (% blocked); post a reversal entry instead', TG_OP
        USING ERRCODE = 'integrity_constraint_violation';
END $$;
CREATE TRIGGER postings_no_update_delete BEFORE UPDATE OR DELETE ON postings
    FOR EACH ROW EXECUTE FUNCTION postings_append_only();

-- Every entry's postings must sum to zero when the transaction commits.
CREATE FUNCTION postings_must_sum_to_zero() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE s BIGINT;
BEGIN
    SELECT COALESCE(SUM(amount_minor), 0) INTO s FROM postings WHERE entry_id = NEW.entry_id;
    IF s <> 0 THEN
        RAISE EXCEPTION 'postings for entry % sum to % (must be 0)', NEW.entry_id, s
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER postings_sum_to_zero AFTER INSERT ON postings
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION postings_must_sum_to_zero();

-- ---------------------------------------------------------------------------
-- Infrastructure: idempotency, outbox, audit
-- ---------------------------------------------------------------------------

CREATE TABLE idempotency_records (
    id            BIGSERIAL    PRIMARY KEY,
    scope         VARCHAR(150) NOT NULL,
    idem_key      VARCHAR(100) NOT NULL,
    request_hash  VARCHAR(64)  NOT NULL,
    status        VARCHAR(16)  NOT NULL,
    response_code INT          NOT NULL DEFAULT 0,
    response_body JSONB        NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    expires_at    TIMESTAMPTZ  NOT NULL,
    UNIQUE (scope, idem_key)
);
CREATE INDEX idempotency_records_expires_idx ON idempotency_records (expires_at);

CREATE TABLE outbox_events (
    id             BIGSERIAL    PRIMARY KEY,
    event_id       VARCHAR(36)  NOT NULL UNIQUE,
    aggregate_type VARCHAR(32)  NOT NULL,
    aggregate_id   VARCHAR(36)  NOT NULL,
    event_type     VARCHAR(100) NOT NULL,
    payload        JSONB        NOT NULL,
    attempts       INT          NOT NULL DEFAULT 0,
    last_error     TEXT         NULL,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ  NULL
);
CREATE INDEX outbox_events_unpublished_idx ON outbox_events (id) WHERE published_at IS NULL;

CREATE TABLE audit_logs (
    id                BIGSERIAL   PRIMARY KEY,
    actor_customer_id VARCHAR(36) NOT NULL,
    wallet_id         VARCHAR(36) NULL,
    action            VARCHAR(64) NOT NULL,
    target_type       VARCHAR(32) NOT NULL,
    target_id         VARCHAR(36) NOT NULL,
    before            JSONB       NULL,
    after             JSONB       NULL,
    request_id        VARCHAR(64) NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_actor_idx ON audit_logs (actor_customer_id);
CREATE INDEX audit_logs_wallet_idx ON audit_logs (wallet_id, created_at);

COMMIT;
