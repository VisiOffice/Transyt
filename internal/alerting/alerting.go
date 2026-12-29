package alerting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/delivery"
	"github.com/VisiOffice/Transyt/internal/netutil"
)

// Monitor runs periodic, deduplicated, org-scoped failure alerts and daily digests.
type Monitor struct {
	pool         *pgxpool.Pool
	worker       *delivery.Worker
	mailer       delivery.EmailSender
	httpClient   *http.Client
	appPublicURL string
	allowPrivate bool
	lastDigest   map[string]string // org_id -> YYYY-MM-DD in org timezone
}

// NewMonitor creates an alerting monitor.
func NewMonitor(
	pool *pgxpool.Pool,
	worker *delivery.Worker,
	mailer delivery.EmailSender,
	httpClient *http.Client,
	appPublicURL string,
	allowPrivate bool,
) *Monitor {
	return &Monitor{
		pool:         pool,
		worker:       worker,
		mailer:       mailer,
		httpClient:   httpClient,
		appPublicURL: appPublicURL,
		allowPrivate: allowPrivate,
		lastDigest:   make(map[string]string),
	}
}

// Run ticks every minute to evaluate org alerts, destination time thresholds, and daily digests.
func (m *Monitor) Run(ctx context.Context) {
	slog.Info("alerting monitor started")
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.Info("alerting monitor stopping")
			return
		case <-ticker.C:
			m.checkTimeThresholds(ctx)
			m.checkOrgAlerts(ctx)
			m.checkDailyDigests(ctx)
			m.cleanupExpiredAuthState(ctx)
		}
	}
}

// checkTimeThresholds fires destination alerts for events stuck pending longer than
// time_threshold_minutes, deduplicated via alerted_events so each event alerts at most once.
func (m *Monitor) checkTimeThresholds(ctx context.Context) {
	rows, err := m.pool.Query(ctx, `
		SELECT d.id, d.org_id, d.destination_type, d.name, d.config, d.secret_enc,
		       d.payload_template, d.signing_scheme, d.time_threshold_minutes,
		       e.id, e.provider, e.account_slug, e.event_type_raw, e.external_id,
		       e.payload_raw, e.received_at
		FROM destinations d
		JOIN events e ON e.provider_account_id = d.provider_account_id
		WHERE d.enabled = TRUE
		  AND d.provider_account_id IS NOT NULL
		  AND d.time_threshold_minutes IS NOT NULL
		  AND d.time_threshold_minutes > 0
		  AND e.delivery_status = 'pending'
		  AND e.received_at < NOW() - (d.time_threshold_minutes * INTERVAL '1 minute')
		  AND NOT EXISTS (
		      SELECT 1 FROM alerted_events ae
		      WHERE ae.org_id = d.org_id
		        AND ae.event_id = e.id
		        AND ae.destination_id = d.id
		        AND ae.alert_type = 'time_threshold'
		  )
		LIMIT 50
	`)
	if err != nil {
		slog.Error("query time threshold alerts", "error", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var (
			destID, orgID, eventID uuid.UUID
			destType, destName     string
			configRaw, payloadRaw  []byte
			secretEnc              string
			payloadTmpl, signSchm  string
			thresholdMins          int
			prov, slug, evType, extID string
			receivedAt             time.Time
		)
		if err := rows.Scan(
			&destID, &orgID, &destType, &destName, &configRaw, &secretEnc,
			&payloadTmpl, &signSchm, &thresholdMins,
			&eventID, &prov, &slug, &evType, &extID, &payloadRaw, &receivedAt,
		); err != nil {
			continue
		}

		// Record dedupe row first so concurrent instances never double-alert.
		tag, err := m.pool.Exec(ctx, `
			INSERT INTO alerted_events (org_id, event_id, destination_id, alert_type, channel)
			VALUES ($1, $2, $3, 'time_threshold', $4)
			ON CONFLICT DO NOTHING
		`, orgID, eventID, destID, destType)
		if err != nil || tag.RowsAffected() == 0 {
			continue
		}

		var payloadMap map[string]any
		_ = json.Unmarshal(payloadRaw, &payloadMap)
		env := delivery.DeliveryPayload{
			EventID:     eventID.String(),
			Provider:    prov,
			AccountSlug: slug,
			EventType:   evType,
			ExternalID:  extID,
			Payload:     payloadMap,
			ReceivedAt:  receivedAt.UTC().Format(time.RFC3339),
			AlertReason: fmt.Sprintf("pending_for_%d_minutes", thresholdMins),
		}
		outcome := m.worker.DeliverDestinationWithOutcome(ctx, delivery.DestinationSpec{
			Type:            destType,
			Name:            destName,
			ConfigRaw:       configRaw,
			SecretEnc:       secretEnc,
			PayloadTemplate: payloadTmpl,
			SigningScheme:   signSchm,
		}, env)
		if outcome.Err != nil {
			slog.Warn("time threshold alert delivery failed", "event_id", eventID, "destination_id", destID, "error", outcome.Err)
		}
	}
}

func (m *Monitor) checkOrgAlerts(ctx context.Context) {
	rows, err := m.pool.Query(ctx, `
		SELECT org_id, alert_email_enabled, alert_email_addresses,
		       alert_slack_enabled, alert_slack_webhook_url,
		       alert_after_attempts, alert_on_exhausted
		FROM tenant_settings
		WHERE app_enabled = TRUE
		  AND (alert_email_enabled = TRUE OR alert_slack_enabled = TRUE)
	`)
	if err != nil {
		slog.Error("query org alert settings", "error", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var (
			orgID                            uuid.UUID
			emailEnabled, slackEnabled       bool
			emailAddrs                       []string
			slackURL                         string
			alertAfterAttempts               int
			alertOnExhausted                 bool
		)
		if err := rows.Scan(&orgID, &emailEnabled, &emailAddrs, &slackEnabled, &slackURL, &alertAfterAttempts, &alertOnExhausted); err != nil {
			continue
		}

		if alertAfterAttempts > 0 {
			m.sendOrgFailureAlerts(ctx, orgID, "early_warning", alertAfterAttempts, emailEnabled, emailAddrs, slackEnabled, slackURL)
		}
		if alertOnExhausted {
			m.sendOrgFailureAlerts(ctx, orgID, "exhausted", 0, emailEnabled, emailAddrs, slackEnabled, slackURL)
		}
	}
}

func (m *Monitor) sendOrgFailureAlerts(
	ctx context.Context,
	orgID uuid.UUID,
	alertType string,
	minAttempts int,
	emailEnabled bool,
	emailAddrs []string,
	slackEnabled bool,
	slackURL string,
) {
	var query string
	var args []any
	if alertType == "exhausted" {
		query = `
			SELECT e.id, e.provider, e.account_slug, e.event_type_raw, e.delivery_attempts, e.delivery_last_error
			FROM events e
			WHERE e.org_id = $1
			  AND e.delivery_status = 'failed'
			  AND NOT EXISTS (
			      SELECT 1 FROM alerted_events ae
			      WHERE ae.org_id = $1 AND ae.event_id = e.id AND ae.destination_id IS NULL AND ae.alert_type = 'exhausted'
			  )
			LIMIT 25
		`
		args = []any{orgID}
	} else {
		query = `
			SELECT e.id, e.provider, e.account_slug, e.event_type_raw, e.delivery_attempts, e.delivery_last_error
			FROM events e
			WHERE e.org_id = $1
			  AND e.delivery_status = 'pending'
			  AND e.delivery_attempts >= $2
			  AND NOT EXISTS (
			      SELECT 1 FROM alerted_events ae
			      WHERE ae.org_id = $1 AND ae.event_id = e.id AND ae.destination_id IS NULL AND ae.alert_type = 'early_warning'
			  )
			LIMIT 25
		`
		args = []any{orgID, minAttempts}
	}

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return
	}
	defer rows.Close()

	for rows.Next() {
		var (
			eventID                   uuid.UUID
			prov, slug, evType, lastE string
			attempts                  int
		)
		if err := rows.Scan(&eventID, &prov, &slug, &evType, &attempts, &lastE); err != nil {
			continue
		}

		tag, err := m.pool.Exec(ctx, `
			INSERT INTO alerted_events (org_id, event_id, destination_id, alert_type, channel)
			VALUES ($1, $2, NULL, $3, 'org')
			ON CONFLICT DO NOTHING
		`, orgID, eventID, alertType)
		if err != nil || tag.RowsAffected() == 0 {
			continue
		}

		eventURL := fmt.Sprintf("%s/events/%s", m.appPublicURL, eventID)
		subject := fmt.Sprintf("[Transyt Alert] %s delivery %s (%s)", prov, alertType, evType)
		msg := fmt.Sprintf("Webhook delivery %s\nProvider: %s (%s)\nEvent: %s\nAttempts: %d\nError: %s\nView: %s\n",
			alertType, prov, slug, evType, attempts, lastE, eventURL)

		if emailEnabled && len(emailAddrs) > 0 {
			if err := m.mailer.Send(ctx, emailAddrs, subject, msg); err != nil {
				slog.Warn("org email alert failed", "org_id", orgID, "error", err)
			}
		}
		if slackEnabled && slackURL != "" {
			if err := m.SendSlackMessage(ctx, slackURL, msg); err != nil {
				slog.Warn("org slack alert failed", "org_id", orgID, "error", err)
			}
		}
	}
}

func (m *Monitor) checkDailyDigests(ctx context.Context) {
	rows, err := m.pool.Query(ctx, `
		SELECT org_id, timezone, daily_digest_hour,
		       alert_email_enabled, alert_email_addresses,
		       alert_slack_enabled, alert_slack_webhook_url
		FROM tenant_settings
		WHERE app_enabled = TRUE AND daily_digest_enabled = TRUE
	`)
	if err != nil {
		return
	}
	defer rows.Close()

	nowUTC := time.Now().UTC()
	for rows.Next() {
		var (
			orgID                      uuid.UUID
			tzName                     string
			digestHour                 int
			emailEnabled, slackEnabled bool
			emailAddrs                 []string
			slackURL                   string
		)
		if err := rows.Scan(&orgID, &tzName, &digestHour, &emailEnabled, &emailAddrs, &slackEnabled, &slackURL); err != nil {
			continue
		}

		loc, err := time.LoadLocation(tzName)
		if err != nil {
			loc = time.UTC
		}
		localNow := nowUTC.In(loc)
		if localNow.Hour() != digestHour {
			continue
		}
		dayKey := localNow.Format("2006-01-02")
		if m.lastDigest[orgID.String()] == dayKey {
			continue
		}

		var failedCount int
		err = m.pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM events
			WHERE org_id = $1
			  AND delivery_status = 'failed'
			  AND received_at >= NOW() - INTERVAL '24 hours'
		`, orgID).Scan(&failedCount)
		if err != nil || failedCount == 0 {
			m.lastDigest[orgID.String()] = dayKey
			continue
		}

		m.lastDigest[orgID.String()] = dayKey
		summary := fmt.Sprintf("[Transyt Daily Digest] %d webhook deliveries failed in the last 24 hours.\nReview & replay: %s/events?delivery_status=failed\n",
			failedCount, m.appPublicURL)

		if emailEnabled && len(emailAddrs) > 0 {
			_ = m.mailer.Send(ctx, emailAddrs, "[Transyt] Daily Webhook Failure Digest", summary)
		}
		if slackEnabled && slackURL != "" {
			_ = m.SendSlackMessage(ctx, slackURL, summary)
		}
	}
}

func (m *Monitor) cleanupExpiredAuthState(ctx context.Context) {
	_, _ = m.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < NOW()`)
	_, _ = m.pool.Exec(ctx, `DELETE FROM oidc_logout_jtis WHERE expires_at < NOW()`)
}

// SendSlackMessage posts a plain text message to an SSRF-validated Slack webhook URL.
func (m *Monitor) SendSlackMessage(ctx context.Context, webhookURL, text string) error {
	if err := netutil.ValidateOutboundURL(webhookURL, m.allowPrivate); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("slack webhook returned http %d", resp.StatusCode)
	}
	return nil
}
