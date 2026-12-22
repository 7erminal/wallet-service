package services

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"wallet_service/observability"
	"wallet_service/repository"
)

// Event is an outbox event handed to a Publisher.
type Event struct {
	ID            string
	AggregateType string
	AggregateID   string
	Type          string
	Payload       json.RawMessage
}

// Publisher delivers outbox events to the outside world (a broker, a webhook,
// the notification service...). Publish must be safe to repeat: events are
// delivered at least once, and Event.ID lets consumers drop duplicates.
type Publisher interface {
	Publish(ctx context.Context, e Event) error
}

// LogPublisher just logs each event. It is the default until a real broker is
// plugged in, so the outbox pipeline works end to end from day one.
type LogPublisher struct{}

func (LogPublisher) Publish(ctx context.Context, e Event) error {
	observability.Info(ctx, "event_published", "event_id", e.ID, "event_type", e.Type,
		"aggregate_type", e.AggregateType, "aggregate_id", e.AggregateID)
	return nil
}

// RelayOnce publishes up to one batch of pending events and returns how many
// were published. Rows are locked with SKIP LOCKED, so several instances can
// run the relay at the same time without sending an event twice at once.
func (s *Service) RelayOnce(ctx context.Context) (int, error) {
	published := 0
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		rows, err := repository.OutboxFetch(tx, s.cfg.OutboxBatch)
		if err != nil {
			return err
		}
		for _, r := range rows {
			// Run the publish under the trace IDs of the request that caused the event.
			evCtx := ctx
			var env struct {
				Trace map[string]string `json:"trace"`
			}
			if json.Unmarshal([]byte(r.Payload), &env) == nil && len(env.Trace) > 0 {
				evCtx = observability.ContextFromMap(ctx, env.Trace)
			}
			perr := s.pub.Publish(evCtx, Event{
				ID: r.EventId, AggregateType: r.AggregateType, AggregateID: r.AggregateId,
				Type: r.EventType, Payload: json.RawMessage(r.Payload),
			})
			if perr != nil {
				observability.Warn(evCtx, "event_publish_failed", "event_id", r.EventId, "attempts", r.Attempts+1, "error", perr.Error())
				if err := repository.OutboxMarkFailed(tx, r.Id, perr.Error()); err != nil {
					return err
				}
				continue
			}
			if err := repository.OutboxMarkPublished(tx, r.Id); err != nil {
				return err
			}
			published++
		}
		return nil
	})
	return published, err
}

// Reconcile checks the ledger's invariants and logs every violation at ERROR
// level as "reconciliation_mismatch". It changes nothing: a mismatch needs a
// human, not an automatic "fix" that could hide the real bug.
func (s *Service) Reconcile(ctx context.Context) ([]repository.Mismatch, error) {
	var out []repository.Mismatch
	err := s.readTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		m, err := repository.FindMismatches(tx)
		out = m
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, m := range out {
		observability.Error(ctx, "reconciliation_mismatch", "kind", m.Kind, "ref", m.Ref,
			"wallet_id", m.WalletId, "expected_minor", m.Expected, "actual_minor", m.Actual)
	}
	if len(out) == 0 {
		observability.Info(ctx, "reconciliation_ok")
	}
	return out, nil
}

// PurgeIdempotency deletes expired idempotency records.
func (s *Service) PurgeIdempotency(ctx context.Context) (int64, error) {
	var n int64
	err := s.inTx(ctx, func(ctx context.Context, tx repository.Tx) error {
		var err error
		n, err = repository.PurgeExpiredIdempotency(tx)
		return err
	})
	return n, err
}

// StartBackground runs the outbox relay, the reconciler and the idempotency
// purge until ctx is cancelled. Each loop recovers from panics and logs errors,
// so a bad iteration never stops the service.
func (s *Service) StartBackground(ctx context.Context) {
	go s.loop(ctx, "outbox_relay", s.cfg.OutboxInterval, func(ctx context.Context) error {
		for { // drain: keep going while full batches come back
			n, err := s.RelayOnce(ctx)
			if err != nil || n < s.cfg.OutboxBatch {
				return err
			}
		}
	})
	go s.loop(ctx, "reconciler", s.cfg.ReconcileInterval, func(ctx context.Context) error {
		_, err := s.Reconcile(ctx)
		return err
	})
	go s.loop(ctx, "idempotency_purge", s.cfg.IdempotencyPurgeEvery, func(ctx context.Context) error {
		n, err := s.PurgeIdempotency(ctx)
		if err == nil && n > 0 {
			observability.Info(ctx, "idempotency_purged", "deleted", n)
		}
		return err
	})
}

func (s *Service) loop(ctx context.Context, name string, every time.Duration, fn func(context.Context) error) {
	ids := observability.NewIDs("", "", "")
	jobCtx := observability.WithIDs(ctx, ids)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			func() {
				defer func() {
					if r := recover(); r != nil {
						observability.Error(jobCtx, "background_job_panic", "job", name, "panic", fmt.Sprint(r))
					}
				}()
				// A fresh request ID per run keeps each run's logs separable.
				runCtx := observability.WithIDs(ctx, observability.NewIDs("", "", ""))
				if err := fn(runCtx); err != nil {
					observability.Error(runCtx, "background_job_failed", "job", name, "error", err.Error())
				}
			}()
		}
	}
}
