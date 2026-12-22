package repository

import (
	"time"

	"wallet_service/models"
)

// ---- idempotency ----------------------------------------------------------------------

// IdemRecord is a stored idempotent response.
type IdemRecord struct {
	RequestHash  string
	Status       string
	ResponseCode int
	ResponseBody *string
}

// IdemClaim reserves (scope, key) inside the caller's transaction. If another
// transaction is concurrently claiming the same key, the INSERT waits for it to
// commit or roll back, so two simultaneous retries can never both execute.
//
// claimed=true means the caller now owns the key and must do the work and call
// IdemComplete. claimed=false returns the committed record to replay.
func IdemClaim(tx Tx, scope, key, hash string, expires time.Time) (bool, *IdemRecord, error) {
	// An expired record no longer protects anything; clear it so the key can be reused.
	if _, err := exec(tx, `DELETE FROM idempotency_records WHERE scope = ? AND idem_key = ? AND expires_at < now()`,
		scope, key); err != nil {
		return false, nil, err
	}
	n, err := exec(tx, `INSERT INTO idempotency_records (scope, idem_key, request_hash, status, expires_at)
	                    VALUES (?,?,?, 'processing', ?::timestamptz)
	                    ON CONFLICT (scope, idem_key) DO NOTHING`, scope, key, hash, ts(expires))
	if err != nil {
		return false, nil, err
	}
	if n == 1 {
		return true, nil, nil
	}
	var rec IdemRecord
	err = tx.Raw(`SELECT request_hash, status, response_code, response_body::text AS response_body
	              FROM idempotency_records WHERE scope = ? AND idem_key = ?`, scope, key).QueryRow(&rec)
	return false, &rec, err
}

// IdemComplete stores the response so retries get the same answer.
func IdemComplete(tx Tx, scope, key string, code int, body []byte) error {
	_, err := exec(tx, `UPDATE idempotency_records
	                    SET status = 'completed', response_code = ?, response_body = ?::jsonb
	                    WHERE scope = ? AND idem_key = ?`, int64(code), string(body), scope, key)
	return err
}

// PurgeExpiredIdempotency deletes expired records and returns how many.
func PurgeExpiredIdempotency(tx Tx) (int64, error) {
	return exec(tx, `DELETE FROM idempotency_records WHERE expires_at < now()`)
}

// ---- outbox ------------------------------------------------------------------------------

func OutboxInsert(tx Tx, eventID, aggregateType, aggregateID, eventType string, payload []byte) error {
	_, err := exec(tx, `INSERT INTO outbox_events (event_id, aggregate_type, aggregate_id, event_type, payload)
	                    VALUES (?,?,?,?,?::jsonb)`, eventID, aggregateType, aggregateID, eventType, string(payload))
	return err
}

// OutboxRow is an unpublished event.
type OutboxRow struct {
	Id            int64
	EventId       string
	AggregateType string
	AggregateId   string
	EventType     string
	Payload       string
	Attempts      int
}

// OutboxFetch locks up to limit unpublished events. SKIP LOCKED lets several
// relay instances run without blocking or double-publishing.
func OutboxFetch(tx Tx, limit int) ([]OutboxRow, error) {
	var rows []OutboxRow
	_, err := tx.Raw(`SELECT id, event_id, aggregate_type, aggregate_id, event_type,
	                         payload::text AS payload, attempts
	                  FROM outbox_events WHERE published_at IS NULL
	                  ORDER BY id LIMIT ? FOR UPDATE SKIP LOCKED`, limit).QueryRows(&rows)
	return rows, err
}

func OutboxMarkPublished(tx Tx, id int64) error {
	_, err := exec(tx, `UPDATE outbox_events SET published_at = now(), last_error = NULL WHERE id = ?`, id)
	return err
}

func OutboxMarkFailed(tx Tx, id int64, message string) error {
	_, err := exec(tx, `UPDATE outbox_events SET attempts = attempts + 1, last_error = ? WHERE id = ?`, message, id)
	return err
}

// ---- audit -----------------------------------------------------------------------------------

// AuditInsert records a non-money change. before/after are optional JSON.
func AuditInsert(tx Tx, actor, walletID, action, targetType, targetID string, before, after []byte, requestID string) error {
	_, err := exec(tx, `INSERT INTO audit_logs
	      (actor_customer_id, wallet_id, action, target_type, target_id, before, after, request_id)
	    VALUES (?,?,?,?,?, ?::jsonb, ?::jsonb, ?)`,
		actor, nstr(walletID), action, targetType, targetID, njson(before), njson(after), requestID)
	return err
}

// ---- funding sources (virtual budgeting) -------------------------------------------------------

const fundingColumns = `id, customer_id, kind, label, provider, last4, status, created_at, updated_at, archived_at`

func InsertFundingSource(tx Tx, f *models.FundingSource) error {
	_, err := exec(tx, `INSERT INTO funding_sources (id, customer_id, kind, label, provider, last4, status)
	                    VALUES (?,?,?,?,?,?, 'active')`,
		f.Id, f.CustomerId, f.Kind, f.Label, f.Provider, nsp(f.Last4))
	return err
}

func GetFundingSource(tx Tx, customerID, id string) (*models.FundingSource, error) {
	var f models.FundingSource
	err := tx.Raw(`SELECT `+fundingColumns+` FROM funding_sources WHERE id = ? AND customer_id = ?`,
		id, customerID).QueryRow(&f)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func ListFundingSources(tx Tx, customerID string) ([]models.FundingSource, error) {
	var rows []models.FundingSource
	_, err := tx.Raw(`SELECT `+fundingColumns+` FROM funding_sources
	                  WHERE customer_id = ? AND status = 'active' ORDER BY created_at, id`, customerID).QueryRows(&rows)
	return rows, err
}

func CountFundingSources(tx Tx, customerID string) (int, error) {
	var n int
	err := tx.Raw(`SELECT count(*) FROM funding_sources WHERE customer_id = ? AND status = 'active'`, customerID).QueryRow(&n)
	return n, err
}

func ArchiveFundingSource(tx Tx, customerID, id string) (bool, error) {
	n, err := exec(tx, `UPDATE funding_sources SET status = 'archived', archived_at = now(), updated_at = now()
	                    WHERE id = ? AND customer_id = ? AND status = 'active'`, id, customerID)
	return n == 1, err
}
