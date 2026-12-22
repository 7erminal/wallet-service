-- Reverts 20261213_001_init.up.sql. DESTROYS ALL WALLET DATA. Never run in production.
BEGIN;
DROP TABLE IF EXISTS audit_logs, outbox_events, idempotency_records, postings, journal_entries,
    funding_sources, allocation_rule_items, allocation_rules, wallet_invitations, wallet_members,
    pockets, ledger_accounts, wallets CASCADE;
DROP FUNCTION IF EXISTS postings_must_sum_to_zero();
DROP FUNCTION IF EXISTS postings_append_only();
COMMIT;
