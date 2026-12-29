package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/netutil"
)

const (
	baseRetryDelay = 10 * time.Second
	maxRetryDelay  = 4 * time.Hour
	leaseDuration  = 2 * time.Minute
)

// AttemptRecord captures one delivery attempt in events.delivery_history.
type AttemptRecord struct {
	Attempt      int    `json:"attempt"`
	Timestamp    string `json:"timestamp"`
	Success      bool   `json:"success"`
	StatusCode   *int   `json:"status_code,omitempty"`
	ResponseBody string `json:"response_body,omitempty"`
	Error        string `json:"error,omitempty"`
}

// DeliveryPayload is the JSON envelope pushed to consumer endpoints and fan-out destinations.
type DeliveryPayload struct {
	EventID     string         `json:"event_id"`
	Provider    string         `json:"provider"`
	AccountSlug string         `json:"account_slug"`
	EventType   string         `json:"event_type"`
	ExternalID  string         `json:"external_id"`
	Payload     map[string]any `json:"payload"`
	ReceivedAt  string         `json:"received_at,omitempty"`
	AlertReason string         `json:"alert_reason,omitempty"`
}

// TestResult is returned by TestDelivery and TestDestination.
type TestResult struct {
	Success      bool   `json:"success"`
	StatusCode   *int   `json:"status_code,omitempty"`
	Message      string `json:"message"`
	DeliveryURL  string `json:"delivery_url,omitempty"`
	ResponseBody string `json:"response_body,omitempty"`
}

// Worker claims pending events from PostgreSQL using SKIP LOCKED and pushes them concurrently.
type Worker struct {
	pool          *pgxpool.Pool
	box           *crypto.Box
	httpClient    *http.Client
	mailer        EmailSender
	appPublicURL  string
	concurrency   int
	pollInterval  time.Duration
	maxAttempts   int
	allowPrivate  bool

	notifyCh chan struct{}
}

// NewWorker constructs a delivery worker backed by Postgres SKIP LOCKED.
func NewWorker(
	pool *pgxpool.Pool,
	box *crypto.Box,
	httpClient *http.Client,
	mailer EmailSender,
	appPublicURL string,
	concurrency int,
	pollInterval time.Duration,
	maxAttempts int,
	allowPrivate bool,
) *Worker {
	if concurrency <= 0 {
		concurrency = 8
	}
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	if maxAttempts <= 0 {
		maxAttempts = 10
	}
	return &Worker{
		pool:         pool,
		box:          box,
		httpClient:   httpClient,
		mailer:       mailer,
		appPublicURL: appPublicURL,
		concurrency:  concurrency,
		pollInterval: pollInterval,
		maxAttempts:  maxAttempts,
		allowPrivate: allowPrivate,
		notifyCh:     make(chan struct{}, 1),
	}
}

// Notify signals the worker loop that new events are ready for immediate delivery.
func (w *Worker) Notify() {
	select {
	case w.notifyCh <- struct{}{}:
	default:
	}
}

// Run starts the delivery worker loop until ctx is canceled.
func (w *Worker) Run(ctx context.Context) {
	slog.Info("delivery worker started", "concurrency", w.concurrency, "poll_interval", w.pollInterval)
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		processedEvents := w.processBatch(ctx)
		processedDests := w.processDestinationBatch(ctx)
		if processedEvents >= w.concurrency || processedDests >= w.concurrency {
			// Drain immediately if either batch was full.
			select {
			case <-ctx.Done():
				return
			default:
				continue
			}
		}

		select {
		case <-ctx.Done():
			slog.Info("delivery worker stopping")
			return
		case <-w.notifyCh:
		case <-ticker.C:
		}
	}
}

type queuedEvent struct {
	ID                       uuid.UUID
	OrgID                    uuid.UUID
	ProviderAccountID        uuid.UUID
	Provider                 string
	AccountSlug              string
	ExternalID               string
	EventTypeRaw             string
	EventType                string
	PayloadRaw               []byte
	ReceivedAt               time.Time
	DeliveryAttempts         int
	DeliveryHistoryRaw       []byte
	AccountDeliveryURL       string
	AccountDeliverySecretEnc string
	ProjectDeliveryURL       string
	ProjectDeliverySecretEnc string
	ConsecutiveFailures      int
}

func (w *Worker) claimBatch(ctx context.Context, limit int) ([]queuedEvent, error) {
	rows, err := w.pool.Query(ctx, `
		WITH claimed AS (
			SELECT id
			FROM events
			WHERE delivery_status = 'pending'
			  AND provider_account_id IS NOT NULL
			  AND (next_delivery_at IS NULL OR next_delivery_at <= NOW())
			  AND (delivery_locked_until IS NULL OR delivery_locked_until <= NOW())
			ORDER BY next_delivery_at ASC NULLS FIRST, received_at ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE events e
		SET delivery_locked_until = NOW() + $2::interval,
		    updated_at = NOW()
		FROM claimed,
		     provider_accounts pa
		LEFT JOIN projects p ON p.id = pa.project_id
		WHERE e.id = claimed.id
		  AND pa.id = e.provider_account_id
		RETURNING e.id, e.org_id, e.provider_account_id, e.provider, e.account_slug,
		          e.external_id, e.event_type_raw, e.event_type, e.payload_raw, e.received_at,
		          e.delivery_attempts, e.delivery_history,
		          pa.delivery_url, pa.delivery_secret_enc,
		          COALESCE(p.delivery_url, ''), COALESCE(p.delivery_secret_enc, ''),
		          pa.consecutive_failures
	`, limit, fmt.Sprintf("%d seconds", int(leaseDuration.Seconds())))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var batch []queuedEvent
	for rows.Next() {
		var ev queuedEvent
		if err := rows.Scan(
			&ev.ID, &ev.OrgID, &ev.ProviderAccountID, &ev.Provider, &ev.AccountSlug,
			&ev.ExternalID, &ev.EventTypeRaw, &ev.EventType, &ev.PayloadRaw, &ev.ReceivedAt,
			&ev.DeliveryAttempts, &ev.DeliveryHistoryRaw,
			&ev.AccountDeliveryURL, &ev.AccountDeliverySecretEnc,
			&ev.ProjectDeliveryURL, &ev.ProjectDeliverySecretEnc,
			&ev.ConsecutiveFailures,
		); err != nil {
			return nil, err
		}
		batch = append(batch, ev)
	}
	return batch, rows.Err()
}

func (w *Worker) processBatch(ctx context.Context) int {
	batch, err := w.claimBatch(ctx, w.concurrency)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("failed to claim delivery batch", "error", err)
		}
		return 0
	}
	if len(batch) == 0 {
		return 0
	}

	var wg sync.WaitGroup
	for _, ev := range batch {
		wg.Add(1)
		go func(ev queuedEvent) {
			defer wg.Done()
			w.deliverOne(ctx, ev)
		}(ev)
	}
	wg.Wait()
	return len(batch)
}

func (w *Worker) deliverOne(ctx context.Context, ev queuedEvent) {
	// Cascading URL: provider account > project.
	deliveryURL := ev.AccountDeliveryURL
	if deliveryURL == "" {
		deliveryURL = ev.ProjectDeliveryURL
	}

	var payloadMap map[string]any
	_ = json.Unmarshal(ev.PayloadRaw, &payloadMap)

	envelope := DeliveryPayload{
		EventID:     ev.ID.String(),
		Provider:    ev.Provider,
		AccountSlug: ev.AccountSlug,
		EventType:   ev.EventTypeRaw,
		ExternalID:  ev.ExternalID,
		Payload:     payloadMap,
		ReceivedAt:  ev.ReceivedAt.UTC().Format(time.RFC3339),
	}

	// Notification-only mode: no primary URL configured, mark skipped & fan out immediately.
	if deliveryURL == "" {
		_, err := w.pool.Exec(ctx, `
			UPDATE events
			SET delivery_status = 'skipped',
			    delivered_at = NOW(),
			    next_delivery_at = NULL,
			    delivery_locked_until = NULL,
			    updated_at = NOW()
			WHERE id = $1
		`, ev.ID)
		if err != nil {
			slog.Error("failed to mark notification-only event skipped", "event_id", ev.ID, "error", err)
			return
		}
		w.fanOut(ctx, ev, envelope, false)
		return
	}

	// Cascading secret: project > provider account (matches existing Transyt semantics).
	secretEnc := ev.ProjectDeliverySecretEnc
	if secretEnc == "" {
		secretEnc = ev.AccountDeliverySecretEnc
	}
	deliverySecret, err := w.box.Decrypt(secretEnc)
	if err != nil || deliverySecret == "" {
		w.recordFailure(ctx, ev, nil, "", "no delivery secret configured")
		return
	}

	if err := netutil.ValidateOutboundURL(deliveryURL, w.allowPrivate); err != nil {
		w.recordFailure(ctx, ev, nil, "", fmt.Sprintf("blocked delivery url: %v", err))
		return
	}

	body, err := json.Marshal(envelope)
	if err != nil {
		w.recordFailure(ctx, ev, nil, "", fmt.Sprintf("marshal payload: %v", err))
		return
	}

	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := crypto.SignTimestampPayload(deliverySecret, ts, body)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deliveryURL, bytes.NewReader(body))
	if err != nil {
		w.recordFailure(ctx, ev, nil, "", fmt.Sprintf("build request: %v", err))
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Transyt-Signature", sig)
	req.Header.Set("X-Transyt-Timestamp", ts)

	resp, err := w.httpClient.Do(req)
	if err != nil {
		w.recordFailure(ctx, ev, nil, "", err.Error())
		return
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	respBody := string(respBytes)
	statusCode := resp.StatusCode

	if statusCode >= 200 && statusCode < 300 {
		w.recordSuccess(ctx, ev, statusCode, respBody)
		w.fanOut(ctx, ev, envelope, false)
		return
	}

	errMsg := fmt.Sprintf("HTTP %d: %s", statusCode, truncate(respBody, 200))
	exhausted := w.recordFailure(ctx, ev, &statusCode, respBody, errMsg)
	if exhausted {
		ev.ConsecutiveFailures++
		w.fanOut(ctx, ev, envelope, true)
	}
}

func (w *Worker) recordSuccess(ctx context.Context, ev queuedEvent, statusCode int, respBody string) {
	history := appendHistory(ev.DeliveryHistoryRaw, AttemptRecord{
		Attempt:      ev.DeliveryAttempts + 1,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Success:      true,
		StatusCode:   &statusCode,
		ResponseBody: truncate(respBody, 500),
	})

	tx, err := w.pool.Begin(ctx)
	if err != nil {
		slog.Error("begin tx on delivery success", "event_id", ev.ID, "error", err)
		return
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		UPDATE events
		SET delivery_status = 'delivered',
		    status = 'enqueued',
		    delivery_attempts = delivery_attempts + 1,
		    delivered_at = NOW(),
		    next_delivery_at = NULL,
		    delivery_locked_until = NULL,
		    delivery_last_error = '',
		    delivery_response_code = $2,
		    delivery_response_body = $3,
		    delivery_history = $4::jsonb,
		    updated_at = NOW()
		WHERE id = $1
	`, ev.ID, statusCode, truncate(respBody, 2000), history)
	if err != nil {
		slog.Error("update event on delivery success", "event_id", ev.ID, "error", err)
		return
	}

	_, err = tx.Exec(ctx, `
		UPDATE provider_accounts
		SET consecutive_failures = 0, last_failure_at = NULL, updated_at = NOW()
		WHERE id = $1 AND consecutive_failures > 0
	`, ev.ProviderAccountID)
	if err != nil {
		slog.Error("reset consecutive_failures", "account_id", ev.ProviderAccountID, "error", err)
		return
	}

	_ = tx.Commit(ctx)
	slog.Info("delivered event", "event_id", ev.ID, "attempt", ev.DeliveryAttempts+1, "status_code", statusCode)
}

func (w *Worker) recordFailure(ctx context.Context, ev queuedEvent, statusCode *int, respBody, errMsg string) bool {
	nextAttempt := ev.DeliveryAttempts + 1
	exhausted := nextAttempt >= w.maxAttempts

	history := appendHistory(ev.DeliveryHistoryRaw, AttemptRecord{
		Attempt:      nextAttempt,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Success:      false,
		StatusCode:   statusCode,
		ResponseBody: truncate(respBody, 500),
		Error:        truncate(errMsg, 500),
	})

	newStatus := "pending"
	var nextRetry *time.Time
	if exhausted {
		newStatus = "failed"
	} else {
		t := calculateNextRetry(nextAttempt)
		nextRetry = &t
	}

	tx, err := w.pool.Begin(ctx)
	if err != nil {
		slog.Error("begin tx on delivery failure", "event_id", ev.ID, "error", err)
		return exhausted
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		UPDATE events
		SET delivery_status = $2,
		    delivery_attempts = $3,
		    next_delivery_at = $4,
		    delivery_locked_until = NULL,
		    delivery_last_error = $5,
		    delivery_response_code = $6,
		    delivery_response_body = $7,
		    delivery_history = $8::jsonb,
		    updated_at = NOW()
		WHERE id = $1
	`, ev.ID, newStatus, nextAttempt, nextRetry, truncate(errMsg, 1000), statusCode, truncate(respBody, 2000), history)
	if err != nil {
		slog.Error("update event on delivery failure", "event_id", ev.ID, "error", err)
		return exhausted
	}

	_, err = tx.Exec(ctx, `
		UPDATE provider_accounts
		SET consecutive_failures = consecutive_failures + 1,
		    last_failure_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
	`, ev.ProviderAccountID)
	if err != nil {
		slog.Error("increment consecutive_failures", "account_id", ev.ProviderAccountID, "error", err)
		return exhausted
	}

	_ = tx.Commit(ctx)
	slog.Warn("delivery failed", "event_id", ev.ID, "attempt", nextAttempt, "exhausted", exhausted, "error", errMsg)
	return exhausted
}

type destinationRow struct {
	ID               uuid.UUID
	Type             string
	Name             string
	ConfigRaw        []byte
	SecretEnc        string
	Condition        string
	AlertMode        string
	FailureThreshold int
	PayloadTemplate  string
	SigningScheme    string
}

// DestinationSpec describes how to render, sign, and deliver to one destination.
type DestinationSpec struct {
	Type            string
	Name            string
	ConfigRaw       []byte
	SecretEnc       string
	PayloadTemplate string
	SigningScheme   string
}

// DestinationDeliveryOutcome holds the HTTP result of a destination delivery attempt.
type DestinationDeliveryOutcome struct {
	StatusCode   *int
	ResponseBody string
	Err          error
}

type queuedDestDelivery struct {
	DeliveryID      uuid.UUID
	OrgID           uuid.UUID
	EventID         uuid.UUID
	DestinationID   uuid.UUID
	Attempts        int
	HistoryRaw      []byte
	Provider        string
	AccountSlug     string
	ExternalID      string
	EventTypeRaw    string
	PayloadRaw      []byte
	ReceivedAt      time.Time
	DestType        string
	DestName        string
	ConfigRaw       []byte
	SecretEnc       string
	PayloadTemplate string
	SigningScheme   string
}

func (w *Worker) fanOut(ctx context.Context, ev queuedEvent, envelope DeliveryPayload, deliveryFailed bool) {
	rows, err := w.pool.Query(ctx, `
		SELECT id, destination_type, name, config, secret_enc, condition, alert_mode,
		       failure_threshold, payload_template, signing_scheme
		FROM destinations
		WHERE provider_account_id = $1 AND enabled = TRUE
		ORDER BY position ASC, created_at ASC
	`, ev.ProviderAccountID)
	if err != nil {
		slog.Error("query fan-out destinations", "event_id", ev.ID, "error", err)
		return
	}
	defer rows.Close()

	var dests []destinationRow
	for rows.Next() {
		var d destinationRow
		if err := rows.Scan(
			&d.ID, &d.Type, &d.Name, &d.ConfigRaw, &d.SecretEnc, &d.Condition,
			&d.AlertMode, &d.FailureThreshold, &d.PayloadTemplate, &d.SigningScheme,
		); err != nil {
			continue
		}
		dests = append(dests, d)
	}
	if len(dests) == 0 {
		return
	}

	env := ConditionEnv{
		EventType:      ev.EventTypeRaw,
		EventTypeRaw:   ev.EventTypeRaw,
		Payload:        envelope.Payload,
		Provider:       ev.Provider,
		AccountSlug:    ev.AccountSlug,
		DeliveryFailed: deliveryFailed,
	}

	enqueued := 0
	for _, d := range dests {
		matched, err := EvaluateCondition(d.Condition, env)
		if err != nil {
			slog.Warn("destination condition evaluation error", "destination_id", d.ID, "error", err)
			continue
		}
		if !matched {
			continue
		}
		switch d.AlertMode {
		case "threshold":
			if ev.ConsecutiveFailures < max(d.FailureThreshold, 1) {
				continue
			}
		case "digest":
			// Handled by the daily digest scheduler.
			continue
		}

		tag, err := w.pool.Exec(ctx, `
			INSERT INTO event_deliveries (org_id, event_id, destination_id, status, next_attempt_at)
			VALUES ($1, $2, $3, 'pending', NOW())
			ON CONFLICT (event_id, destination_id) DO NOTHING
		`, ev.OrgID, ev.ID, d.ID)
		if err != nil {
			slog.Error("enqueue destination delivery", "event_id", ev.ID, "destination_id", d.ID, "error", err)
			continue
		}
		if tag.RowsAffected() > 0 {
			enqueued++
		}
	}
	if enqueued > 0 {
		w.Notify()
	}
}

func (w *Worker) claimDestinationBatch(ctx context.Context, limit int) ([]queuedDestDelivery, error) {
	rows, err := w.pool.Query(ctx, `
		WITH claimed AS (
			SELECT ed.id
			FROM event_deliveries ed
			JOIN destinations d ON d.id = ed.destination_id
			WHERE ed.status = 'pending'
			  AND d.enabled = TRUE
			  AND (ed.next_attempt_at IS NULL OR ed.next_attempt_at <= NOW())
			  AND (ed.locked_until IS NULL OR ed.locked_until <= NOW())
			ORDER BY ed.next_attempt_at ASC NULLS FIRST, ed.created_at ASC
			LIMIT $1
			FOR UPDATE OF ed SKIP LOCKED
		)
		UPDATE event_deliveries ed
		SET locked_until = NOW() + $2::interval,
		    updated_at = NOW()
		FROM claimed,
		     events e,
		     destinations d
		WHERE ed.id = claimed.id
		  AND e.id = ed.event_id
		  AND d.id = ed.destination_id
		RETURNING ed.id, ed.org_id, ed.event_id, ed.destination_id, ed.attempts, ed.history,
		          e.provider, e.account_slug, e.external_id, e.event_type_raw, e.payload_raw, e.received_at,
		          d.destination_type, d.name, d.config, d.secret_enc, d.payload_template, d.signing_scheme
	`, limit, fmt.Sprintf("%d seconds", int(leaseDuration.Seconds())))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var batch []queuedDestDelivery
	for rows.Next() {
		var item queuedDestDelivery
		if err := rows.Scan(
			&item.DeliveryID, &item.OrgID, &item.EventID, &item.DestinationID, &item.Attempts, &item.HistoryRaw,
			&item.Provider, &item.AccountSlug, &item.ExternalID, &item.EventTypeRaw, &item.PayloadRaw, &item.ReceivedAt,
			&item.DestType, &item.DestName, &item.ConfigRaw, &item.SecretEnc, &item.PayloadTemplate, &item.SigningScheme,
		); err != nil {
			return nil, err
		}
		batch = append(batch, item)
	}
	return batch, rows.Err()
}

func (w *Worker) processDestinationBatch(ctx context.Context) int {
	batch, err := w.claimDestinationBatch(ctx, w.concurrency)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("failed to claim destination delivery batch", "error", err)
		}
		return 0
	}
	if len(batch) == 0 {
		return 0
	}

	var wg sync.WaitGroup
	for _, item := range batch {
		wg.Add(1)
		go func(item queuedDestDelivery) {
			defer wg.Done()
			w.deliverQueuedDestination(ctx, item)
		}(item)
	}
	wg.Wait()
	return len(batch)
}

func (w *Worker) deliverQueuedDestination(ctx context.Context, item queuedDestDelivery) {
	var payloadMap map[string]any
	_ = json.Unmarshal(item.PayloadRaw, &payloadMap)

	envelope := DeliveryPayload{
		EventID:     item.EventID.String(),
		Provider:    item.Provider,
		AccountSlug: item.AccountSlug,
		EventType:   item.EventTypeRaw,
		ExternalID:  item.ExternalID,
		Payload:     payloadMap,
		ReceivedAt:  item.ReceivedAt.UTC().Format(time.RFC3339),
	}

	outcome := w.DeliverDestinationWithOutcome(ctx, DestinationSpec{
		Type:            item.DestType,
		Name:            item.DestName,
		ConfigRaw:       item.ConfigRaw,
		SecretEnc:       item.SecretEnc,
		PayloadTemplate: item.PayloadTemplate,
		SigningScheme:   item.SigningScheme,
	}, envelope)

	nextAttempt := item.Attempts + 1
	if outcome.Err == nil {
		history := appendHistory(item.HistoryRaw, AttemptRecord{
			Attempt:      nextAttempt,
			Timestamp:    time.Now().UTC().Format(time.RFC3339),
			Success:      true,
			StatusCode:   outcome.StatusCode,
			ResponseBody: truncate(outcome.ResponseBody, 500),
		})
		_, err := w.pool.Exec(ctx, `
			UPDATE event_deliveries
			SET status = 'delivered',
			    attempts = $2,
			    delivered_at = NOW(),
			    next_attempt_at = NULL,
			    locked_until = NULL,
			    last_error = '',
			    response_code = $3,
			    response_body = $4,
			    history = $5::jsonb,
			    updated_at = NOW()
			WHERE id = $1
		`, item.DeliveryID, nextAttempt, outcome.StatusCode, truncate(outcome.ResponseBody, 2000), history)
		if err != nil {
			slog.Error("record destination delivery success", "delivery_id", item.DeliveryID, "error", err)
			return
		}
		slog.Info("delivered to destination", "delivery_id", item.DeliveryID, "event_id", item.EventID, "destination", item.DestName, "type", item.DestType, "attempt", nextAttempt)
		return
	}

	exhausted := nextAttempt >= w.maxAttempts
	newStatus := "pending"
	var nextRetry *time.Time
	if exhausted {
		newStatus = "failed"
	} else {
		t := calculateNextRetry(nextAttempt)
		nextRetry = &t
	}

	errMsg := outcome.Err.Error()
	history := appendHistory(item.HistoryRaw, AttemptRecord{
		Attempt:      nextAttempt,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Success:      false,
		StatusCode:   outcome.StatusCode,
		ResponseBody: truncate(outcome.ResponseBody, 500),
		Error:        truncate(errMsg, 500),
	})
	_, err := w.pool.Exec(ctx, `
		UPDATE event_deliveries
		SET status = $2,
		    attempts = $3,
		    next_attempt_at = $4,
		    locked_until = NULL,
		    last_error = $5,
		    response_code = $6,
		    response_body = $7,
		    history = $8::jsonb,
		    updated_at = NOW()
		WHERE id = $1
	`, item.DeliveryID, newStatus, nextAttempt, nextRetry, truncate(errMsg, 1000), outcome.StatusCode, truncate(outcome.ResponseBody, 2000), history)
	if err != nil {
		slog.Error("record destination delivery failure", "delivery_id", item.DeliveryID, "error", err)
		return
	}
	slog.Warn("destination delivery failed", "delivery_id", item.DeliveryID, "event_id", item.EventID, "destination", item.DestName, "attempt", nextAttempt, "exhausted", exhausted, "error", errMsg)
}

// DeliverToDestination sends an envelope to a single destination using default template/signing settings.
func (w *Worker) DeliverToDestination(ctx context.Context, destType, destName string, configRaw []byte, secretEnc string, envelope DeliveryPayload) error {
	return w.DeliverDestinationWithOutcome(ctx, DestinationSpec{
		Type:      destType,
		Name:      destName,
		ConfigRaw: configRaw,
		SecretEnc: secretEnc,
	}, envelope).Err
}

// DeliverDestinationWithOutcome renders any payload template, signs the request, and delivers to a destination.
func (w *Worker) DeliverDestinationWithOutcome(ctx context.Context, spec DestinationSpec, envelope DeliveryPayload) DestinationDeliveryOutcome {
	var cfg map[string]any
	_ = json.Unmarshal(spec.ConfigRaw, &cfg)

	eventURL := fmt.Sprintf("%s/events/%s", w.appPublicURL, envelope.EventID)
	tmplEnv := TemplateEnv{
		EventID:     envelope.EventID,
		Provider:    envelope.Provider,
		AccountSlug: envelope.AccountSlug,
		EventType:   envelope.EventType,
		ExternalID:  envelope.ExternalID,
		ReceivedAt:  envelope.ReceivedAt,
		EventURL:    eventURL,
		AlertReason: envelope.AlertReason,
		Payload:     envelope.Payload,
	}

	var rendered string
	if strings.TrimSpace(spec.PayloadTemplate) != "" {
		var err error
		rendered, err = RenderTemplate(spec.PayloadTemplate, tmplEnv)
		if err != nil {
			return DestinationDeliveryOutcome{Err: fmt.Errorf("render payload template: %w", err)}
		}
	}

	switch spec.Type {
	case "webhook":
		targetURL, _ := cfg["url"].(string)
		if err := netutil.ValidateOutboundURL(targetURL, w.allowPrivate); err != nil {
			return DestinationDeliveryOutcome{Err: err}
		}
		secret, _ := w.box.Decrypt(spec.SecretEnc)
		if secret == "" {
			if s, ok := cfg["secret"].(string); ok {
				secret = s
			}
		}
		var body []byte
		if rendered != "" {
			if !json.Valid([]byte(rendered)) {
				return DestinationDeliveryOutcome{Err: errors.New("webhook payload template did not produce valid JSON")}
			}
			body = []byte(rendered)
		} else {
			body, _ = json.Marshal(envelope)
		}
		return w.postSignedJSON(ctx, targetURL, body, secret, spec.SigningScheme, envelope.EventID, spec.Name)

	case "awen":
		webhookURL, _ := cfg["webhook_url"].(string)
		if webhookURL == "" {
			webhookURL, _ = cfg["url"].(string)
		}
		if err := netutil.ValidateOutboundURL(webhookURL, w.allowPrivate); err != nil {
			return DestinationDeliveryOutcome{Err: err}
		}
		secret, _ := w.box.Decrypt(spec.SecretEnc)
		if secret == "" {
			if s, ok := cfg["secret"].(string); ok {
				secret = s
			}
		}
		var body []byte
		if rendered != "" {
			trimmed := strings.TrimSpace(rendered)
			if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
				body = []byte(trimmed)
			} else {
				body, _ = json.Marshal(map[string]any{
					"source":       "transyt",
					"title":        fmt.Sprintf("[%s] %s", envelope.Provider, envelope.EventType),
					"text":         rendered,
					"event_id":     envelope.EventID,
					"provider":     envelope.Provider,
					"account_slug": envelope.AccountSlug,
					"event_type":   envelope.EventType,
					"external_id":  envelope.ExternalID,
					"event_url":    eventURL,
					"received_at":  envelope.ReceivedAt,
				})
			}
		} else {
			body, _ = json.Marshal(map[string]any{
				"source":       "transyt",
				"title":        fmt.Sprintf("[%s] %s", envelope.Provider, envelope.EventType),
				"text":         fmt.Sprintf("[%s] %s (%s) — %s", envelope.Provider, envelope.EventType, envelope.AccountSlug, eventURL),
				"event_id":     envelope.EventID,
				"provider":     envelope.Provider,
				"account_slug": envelope.AccountSlug,
				"event_type":   envelope.EventType,
				"external_id":  envelope.ExternalID,
				"event_url":    eventURL,
				"received_at":  envelope.ReceivedAt,
				"payload":      envelope.Payload,
			})
		}
		return w.postSignedJSON(ctx, webhookURL, body, secret, spec.SigningScheme, envelope.EventID, spec.Name)

	case "slack":
		webhookURL, _ := cfg["webhook_url"].(string)
		if err := netutil.ValidateOutboundURL(webhookURL, w.allowPrivate); err != nil {
			return DestinationDeliveryOutcome{Err: err}
		}
		var body []byte
		if rendered != "" {
			trimmed := strings.TrimSpace(rendered)
			if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
				body = []byte(trimmed)
			} else {
				body, _ = json.Marshal(map[string]any{"text": rendered})
			}
		} else {
			body, _ = json.Marshal(map[string]any{
				"text": fmt.Sprintf("[%s] %s (%s) — %s", envelope.Provider, envelope.EventType, envelope.AccountSlug, eventURL),
			})
		}
		return w.postRawJSON(ctx, webhookURL, body, spec.Name)

	case "discord":
		webhookURL, _ := cfg["webhook_url"].(string)
		if err := netutil.ValidateOutboundURL(webhookURL, w.allowPrivate); err != nil {
			return DestinationDeliveryOutcome{Err: err}
		}
		var body []byte
		if rendered != "" {
			trimmed := strings.TrimSpace(rendered)
			if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
				body = []byte(trimmed)
			} else {
				body, _ = json.Marshal(map[string]any{"content": rendered})
			}
		} else {
			body, _ = json.Marshal(map[string]any{
				"content": fmt.Sprintf("**[%s]** `%s` (%s)\n%s", envelope.Provider, envelope.EventType, envelope.AccountSlug, eventURL),
			})
		}
		return w.postRawJSON(ctx, webhookURL, body, spec.Name)

	case "email":
		rawAddrs, _ := cfg["addresses"].([]any)
		addrs := make([]string, 0, len(rawAddrs))
		for _, a := range rawAddrs {
			if s, ok := a.(string); ok && s != "" {
				addrs = append(addrs, s)
			}
		}
		if len(addrs) == 0 {
			return DestinationDeliveryOutcome{Err: errors.New("email destination has no addresses")}
		}
		subject := fmt.Sprintf("[Transyt] %s: %s", envelope.Provider, envelope.EventType)
		body := rendered
		if body == "" {
			body = fmt.Sprintf("Provider: %s\nAccount: %s\nEvent Type: %s\nExternal ID: %s\nView: %s\n",
				envelope.Provider, envelope.AccountSlug, envelope.EventType, envelope.ExternalID, eventURL)
			if inc, ok := cfg["include_payload"].(bool); !ok || inc {
				pretty, _ := json.MarshalIndent(envelope.Payload, "", "  ")
				body += "\nPayload:\n" + string(pretty) + "\n"
			}
		}
		return DestinationDeliveryOutcome{Err: w.mailer.Send(ctx, addrs, subject, body)}

	default:
		return DestinationDeliveryOutcome{Err: fmt.Errorf("unknown destination type %q", spec.Type)}
	}
}

func (w *Worker) postSignedJSON(ctx context.Context, targetURL string, body []byte, secret, signingScheme, eventID, destName string) DestinationDeliveryOutcome {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return DestinationDeliveryOutcome{Err: err}
	}
	req.Header.Set("Content-Type", "application/json")

	ts := strconv.FormatInt(time.Now().Unix(), 10)
	if signingScheme == "standard_webhooks" {
		msgID := "msg_" + eventID
		req.Header.Set("webhook-id", msgID)
		req.Header.Set("webhook-timestamp", ts)
		if secret != "" {
			req.Header.Set("webhook-signature", crypto.SignStandardWebhook(secret, msgID, ts, body))
		}
	} else {
		req.Header.Set("X-Transyt-Timestamp", ts)
		if secret != "" {
			req.Header.Set("X-Transyt-Signature", crypto.SignTimestampPayload(secret, ts, body))
		}
	}

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return DestinationDeliveryOutcome{Err: err}
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	respBody := string(respBytes)
	code := resp.StatusCode
	if code < 200 || code >= 300 {
		return DestinationDeliveryOutcome{
			StatusCode:   &code,
			ResponseBody: respBody,
			Err:          fmt.Errorf("destination %q returned HTTP %d: %s", destName, code, truncate(respBody, 200)),
		}
	}
	return DestinationDeliveryOutcome{StatusCode: &code, ResponseBody: respBody}
}

func (w *Worker) postRawJSON(ctx context.Context, targetURL string, body []byte, destName string) DestinationDeliveryOutcome {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return DestinationDeliveryOutcome{Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return DestinationDeliveryOutcome{Err: err}
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	respBody := string(respBytes)
	code := resp.StatusCode
	if code < 200 || code >= 300 {
		return DestinationDeliveryOutcome{
			StatusCode:   &code,
			ResponseBody: respBody,
			Err:          fmt.Errorf("destination %q returned HTTP %d: %s", destName, code, truncate(respBody, 200)),
		}
	}
	return DestinationDeliveryOutcome{StatusCode: &code, ResponseBody: respBody}
}

// TestDelivery sends a synthetic signed transyt.url_verification event to a provider account's effective delivery URL.
func (w *Worker) TestDelivery(ctx context.Context, orgID, accountID uuid.UUID) (*TestResult, error) {
	var acctSlug, acctURL, acctSecretEnc, projURL, projSecretEnc string
	err := w.pool.QueryRow(ctx, `
		SELECT pa.account_slug, pa.delivery_url, pa.delivery_secret_enc,
		       COALESCE(p.delivery_url, ''), COALESCE(p.delivery_secret_enc, '')
		FROM provider_accounts pa
		LEFT JOIN projects p ON p.id = pa.project_id
		WHERE pa.id = $1 AND pa.org_id = $2
	`, accountID, orgID).Scan(&acctSlug, &acctURL, &acctSecretEnc, &projURL, &projSecretEnc)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, pgx.ErrNoRows
		}
		return nil, err
	}

	targetURL := acctURL
	if targetURL == "" {
		targetURL = projURL
	}
	if targetURL == "" {
		return &TestResult{Success: false, Message: "No delivery URL configured"}, nil
	}
	if err := netutil.ValidateOutboundURL(targetURL, w.allowPrivate); err != nil {
		return &TestResult{Success: false, DeliveryURL: targetURL, Message: err.Error()}, nil
	}

	secretEnc := projSecretEnc
	if secretEnc == "" {
		secretEnc = acctSecretEnc
	}
	secret, err := w.box.Decrypt(secretEnc)
	if err != nil || secret == "" {
		return &TestResult{Success: false, DeliveryURL: targetURL, Message: "No delivery secret configured"}, nil
	}

	envelope := DeliveryPayload{
		EventID:     "test-" + accountID.String()[:8],
		Provider:    "transyt",
		AccountSlug: acctSlug,
		EventType:   "transyt.url_verification",
		ExternalID:  "verification-test",
		Payload: map[string]any{
			"message":   "This is a test webhook to verify your endpoint is configured correctly.",
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		},
	}
	body, _ := json.Marshal(envelope)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := crypto.SignTimestampPayload(secret, ts, body)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return &TestResult{Success: false, DeliveryURL: targetURL, Message: err.Error()}, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Transyt-Signature", sig)
	req.Header.Set("X-Transyt-Timestamp", ts)
	req.Header.Set("X-Gateway-Test", "true")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return &TestResult{Success: false, DeliveryURL: targetURL, Message: err.Error()}, nil
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	code := resp.StatusCode

	if code >= 200 && code < 300 {
		return &TestResult{
			Success:     true,
			StatusCode:  &code,
			DeliveryURL: targetURL,
			Message:     "Delivery URL is working correctly",
		}, nil
	}
	return &TestResult{
		Success:      false,
		StatusCode:   &code,
		DeliveryURL:  targetURL,
		Message:      fmt.Sprintf("Endpoint returned HTTP %d", code),
		ResponseBody: truncate(string(respBytes), 500),
	}, nil
}

func calculateNextRetry(attempts int) time.Time {
	delaySec := math.Min(maxRetryDelay.Seconds(), math.Pow(2, float64(attempts))*baseRetryDelay.Seconds())
	jitter := delaySec * 0.2 * (2*rand.Float64() - 1)
	delaySec = math.Max(baseRetryDelay.Seconds(), delaySec+jitter)
	return time.Now().UTC().Add(time.Duration(delaySec) * time.Second)
}

func appendHistory(existingRaw []byte, rec AttemptRecord) []byte {
	var history []AttemptRecord
	_ = json.Unmarshal(existingRaw, &history)
	history = append(history, rec)
	out, _ := json.Marshal(history)
	return out
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
