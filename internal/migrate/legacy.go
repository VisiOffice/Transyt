package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/crypto"
)

// LegacyOptions configures the one-time migration from legacy transyt-rails + webhook-gateway
// databases into the unified Go PostgreSQL database.
type LegacyOptions struct {
	RailsDBURL            string
	GatewayDBURL          string
	TargetDBURL           string
	OrgMapPath            string // JSON file: { "<legacy_rails_org_id>": "<accounts_org_uuid>" }
	EncryptionKey         string // New AES-256-GCM key for target DB
	LegacyFernetKey       string // Legacy Python Fernet key for decrypting gateway DB secrets
	IncludeEvents         bool
	EventsDays            int  // If > 0 and IncludeEvents is true, only import events from the last N days
	SkipPendingRedelivery bool // If true, mark historical 'pending' events as 'failed' so they don't re-fire
}

type gwAccountRow struct {
	ID                        uuid.UUID
	Provider                  string
	AccountSlug               string
	AppKey                    string
	SigningSecretCurrent      string
	SigningSecretPrevious     string
	SkipSignatureVerification bool
	DeliveryURL               string
	DeliverySecret            string
	ProjectDeliveryURL        string
	ProjectDeliverySecret     string
	Enabled                   bool
}

func decryptLegacySecret(fernetKey, val string) (string, error) {
	if val == "" {
		return "", nil
	}
	if strings.HasPrefix(val, "gAAAAA") {
		if strings.TrimSpace(fernetKey) == "" {
			return "", fmt.Errorf("encountered Fernet-encrypted legacy secret but --legacy-fernet-key is empty")
		}
		return crypto.DecryptFernet(fernetKey, val)
	}
	return val, nil
}

// RunLegacy executes an idempotent, non-destructive migration into the unified database.
// Legacy databases are opened read-only (SELECT only). Never writes to Visi Accounts' DB.
func RunLegacy(ctx context.Context, opts LegacyOptions) error {
	rawMap, err := os.ReadFile(opts.OrgMapPath)
	if err != nil {
		return fmt.Errorf("read org map %s: %w", opts.OrgMapPath, err)
	}
	var orgMapRaw map[string]string
	if err := json.Unmarshal(rawMap, &orgMapRaw); err != nil {
		return fmt.Errorf("parse org map: %w", err)
	}
	orgMap := make(map[int64]uuid.UUID, len(orgMapRaw))
	var defaultMappedOrg uuid.UUID
	for k, v := range orgMapRaw {
		var oldID int64
		if _, err := fmt.Sscanf(k, "%d", &oldID); err != nil {
			return fmt.Errorf("invalid legacy org id %q: %w", k, err)
		}
		newID, err := uuid.Parse(v)
		if err != nil {
			return fmt.Errorf("invalid target org uuid %q for legacy org %d: %w", v, oldID, err)
		}
		orgMap[oldID] = newID
		if defaultMappedOrg == uuid.Nil {
			defaultMappedOrg = newID
		}
	}

	box, err := crypto.NewBox(opts.EncryptionKey)
	if err != nil {
		return err
	}

	railsPool, err := pgxpool.New(ctx, opts.RailsDBURL)
	if err != nil {
		return fmt.Errorf("connect rails db: %w", err)
	}
	defer railsPool.Close()

	targetPool, err := pgxpool.New(ctx, opts.TargetDBURL)
	if err != nil {
		return fmt.Errorf("connect target db: %w", err)
	}
	defer targetPool.Close()

	var gwPool *pgxpool.Pool
	gwAccountsByID := make(map[uuid.UUID]gwAccountRow)
	if opts.GatewayDBURL != "" {
		gwPool, err = pgxpool.New(ctx, opts.GatewayDBURL)
		if err != nil {
			return fmt.Errorf("connect gateway db: %w", err)
		}
		defer gwPool.Close()

		slog.Info("loading live runtime provider_accounts from gateway db")
		gwRows, err := gwPool.Query(ctx, `
			SELECT id, LOWER(provider::text), account_slug, COALESCE(app_key, ''),
			       COALESCE(signing_secret_current, ''), COALESCE(signing_secret_previous, ''),
			       COALESCE(skip_signature_verification, FALSE),
			       COALESCE(delivery_url, ''), COALESCE(delivery_secret, ''),
			       COALESCE(project_delivery_url, ''), COALESCE(project_delivery_secret, ''),
			       COALESCE(enabled, TRUE)
			FROM provider_accounts
		`)
		if err != nil {
			return fmt.Errorf("query gateway provider_accounts: %w", err)
		}
		for gwRows.Next() {
			var row gwAccountRow
			if err := gwRows.Scan(
				&row.ID, &row.Provider, &row.AccountSlug, &row.AppKey,
				&row.SigningSecretCurrent, &row.SigningSecretPrevious,
				&row.SkipSignatureVerification,
				&row.DeliveryURL, &row.DeliverySecret,
				&row.ProjectDeliveryURL, &row.ProjectDeliverySecret,
				&row.Enabled,
			); err != nil {
				gwRows.Close()
				return fmt.Errorf("scan gateway provider_account: %w", err)
			}
			var decErr error
			if row.SigningSecretCurrent, decErr = decryptLegacySecret(opts.LegacyFernetKey, row.SigningSecretCurrent); decErr != nil {
				gwRows.Close()
				return fmt.Errorf("decrypt gateway signing_secret_current for %s/%s: %w", row.Provider, row.AccountSlug, decErr)
			}
			if row.SigningSecretPrevious, decErr = decryptLegacySecret(opts.LegacyFernetKey, row.SigningSecretPrevious); decErr != nil {
				gwRows.Close()
				return fmt.Errorf("decrypt gateway signing_secret_previous for %s/%s: %w", row.Provider, row.AccountSlug, decErr)
			}
			if row.DeliverySecret, decErr = decryptLegacySecret(opts.LegacyFernetKey, row.DeliverySecret); decErr != nil {
				gwRows.Close()
				return fmt.Errorf("decrypt gateway delivery_secret for %s/%s: %w", row.Provider, row.AccountSlug, decErr)
			}
			if row.ProjectDeliverySecret, decErr = decryptLegacySecret(opts.LegacyFernetKey, row.ProjectDeliverySecret); decErr != nil {
				gwRows.Close()
				return fmt.Errorf("decrypt gateway project_delivery_secret for %s/%s: %w", row.Provider, row.AccountSlug, decErr)
			}
			gwAccountsByID[row.ID] = row
		}
		gwRows.Close()
		slog.Info("loaded gateway runtime accounts", "count", len(gwAccountsByID))
	}

	// 1. Migrate organizations -> tenant_settings
	slog.Info("migrating organizations -> tenant_settings")
	orgRows, err := railsPool.Query(ctx, `
		SELECT id, COALESCE(name, ''), COALESCE(timezone, 'America/Chicago'),
		       COALESCE(alert_email_enabled, FALSE), COALESCE(alert_slack_enabled, FALSE),
		       COALESCE(alert_slack_webhook_url, ''), COALESCE(alert_after_attempts, 3),
		       COALESCE(alert_on_exhausted, TRUE), COALESCE(daily_digest_enabled, FALSE),
		       COALESCE(daily_digest_hour, 9)
		FROM organizations
	`)
	if err != nil {
		return fmt.Errorf("query legacy organizations: %w", err)
	}
	for orgRows.Next() {
		var (
			oldID                                   int64
			name, tz, slackURL                      string
			emailEn, slackEn, onExhausted, digestEn bool
			afterAttempts, digestHour               int
		)
		if err := orgRows.Scan(&oldID, &name, &tz, &emailEn, &slackEn, &slackURL, &afterAttempts, &onExhausted, &digestEn, &digestHour); err != nil {
			orgRows.Close()
			return err
		}
		newOrgID, ok := orgMap[oldID]
		if !ok {
			slog.Warn("skipping unmapped legacy organization", "legacy_org_id", oldID, "name", name)
			continue
		}
		_, err := targetPool.Exec(ctx, `
			INSERT INTO tenant_settings (
				org_id, name, timezone, app_enabled,
				alert_email_enabled, alert_slack_enabled, alert_slack_webhook_url,
				alert_after_attempts, alert_on_exhausted, daily_digest_enabled, daily_digest_hour
			)
			VALUES ($1, $2, $3, TRUE, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (org_id) DO NOTHING
		`, newOrgID, name, tz, emailEn, slackEn, slackURL, afterAttempts, onExhausted, digestEn, digestHour)
		if err != nil {
			orgRows.Close()
			return fmt.Errorf("insert tenant_settings for org %d: %w", oldID, err)
		}
	}
	orgRows.Close()

	// 2. Migrate projects (track old_project_id -> new_project_uuid and slug -> new_project_uuid)
	slog.Info("migrating projects")
	projectMap := make(map[int64]uuid.UUID)
	projectBySlug := make(map[string]uuid.UUID)
	projRows, err := railsPool.Query(ctx, `
		SELECT id, organization_id, name, slug, COALESCE(description, ''),
		       COALESCE(delivery_url, ''), COALESCE(delivery_secret, '')
		FROM projects
	`)
	if err != nil {
		return fmt.Errorf("query legacy projects: %w", err)
	}
	for projRows.Next() {
		var (
			oldProjID, oldOrgID                  int64
			name, slug, desc, delivURL, delivSec string
		)
		if err := projRows.Scan(&oldProjID, &oldOrgID, &name, &slug, &desc, &delivURL, &delivSec); err != nil {
			projRows.Close()
			return err
		}
		newOrgID, ok := orgMap[oldOrgID]
		if !ok {
			continue
		}
		secEnc, err := box.Encrypt(delivSec)
		if err != nil {
			projRows.Close()
			return err
		}
		var newProjID uuid.UUID
		err = targetPool.QueryRow(ctx, `
			INSERT INTO projects (org_id, name, slug, description, delivery_url, delivery_secret_enc)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (org_id, slug) DO UPDATE SET
				name = EXCLUDED.name,
				description = EXCLUDED.description,
				delivery_url = EXCLUDED.delivery_url,
				delivery_secret_enc = EXCLUDED.delivery_secret_enc,
				updated_at = NOW()
			RETURNING id
		`, newOrgID, name, slug, desc, delivURL, secEnc).Scan(&newProjID)
		if err != nil {
			projRows.Close()
			return fmt.Errorf("insert project %d: %w", oldProjID, err)
		}
		projectMap[oldProjID] = newProjID
		projectBySlug[strings.ToLower(slug)] = newProjID
	}
	projRows.Close()
	slog.Info("migrated projects", "count", len(projectMap))

	// 3. Migrate provider_accounts (preserving gateway_id as UUID where available)
	slog.Info("migrating provider_accounts")
	accountMap := make(map[int64]uuid.UUID)
	gwAccountToNew := make(map[uuid.UUID]uuid.UUID)
	gwAccountToOrg := make(map[uuid.UUID]uuid.UUID)
	seenGWIDs := make(map[uuid.UUID]bool)

	acctRows, err := railsPool.Query(ctx, `
		SELECT pa.id, COALESCE(pa.organization_id, p.organization_id), pa.project_id,
		       LOWER(pa.provider), pa.account_slug,
		       COALESCE(pa.signing_secret_current, ''), COALESCE(pa.signing_secret_previous, ''),
		       COALESCE(pa.skip_signature_verification, FALSE),
		       COALESCE(pa.delivery_url, ''), COALESCE(pa.delivery_secret, ''),
		       COALESCE(pa.enabled, TRUE), pa.gateway_id
		FROM provider_accounts pa
		LEFT JOIN projects p ON p.id = pa.project_id
	`)
	if err != nil {
		return fmt.Errorf("query legacy provider_accounts: %w", err)
	}
	for acctRows.Next() {
		var (
			oldID                                           int64
			oldOrgID                                        *int64
			oldProjID                                       *int64
			prov, slug, sigCur, sigPrev, delivURL, delivSec string
			skipSig, enabled                                bool
			gwID                                            *uuid.UUID
		)
		if err := acctRows.Scan(&oldID, &oldOrgID, &oldProjID, &prov, &slug, &sigCur, &sigPrev, &skipSig, &delivURL, &delivSec, &enabled, &gwID); err != nil {
			acctRows.Close()
			return err
		}
		if oldOrgID == nil {
			slog.Warn("skipping provider_account with no org or project", "legacy_id", oldID, "provider", prov, "slug", slug)
			continue
		}
		newOrgID, ok := orgMap[*oldOrgID]
		if !ok {
			continue
		}
		var newProjID *uuid.UUID
		if oldProjID != nil {
			if pid, ok := projectMap[*oldProjID]; ok {
				newProjID = &pid
			}
		}

		// Decrypt Rails values if Fernet-encrypted.
		if sigCur, err = decryptLegacySecret(opts.LegacyFernetKey, sigCur); err != nil {
			acctRows.Close()
			return err
		}
		if sigPrev, err = decryptLegacySecret(opts.LegacyFernetKey, sigPrev); err != nil {
			acctRows.Close()
			return err
		}
		if delivSec, err = decryptLegacySecret(opts.LegacyFernetKey, delivSec); err != nil {
			acctRows.Close()
			return err
		}

		// Merge live runtime fields from Gateway DB when available (Gateway is the live source of truth).
		if gwID != nil {
			if gw, ok := gwAccountsByID[*gwID]; ok {
				seenGWIDs[*gwID] = true
				if gw.SigningSecretCurrent != "" {
					sigCur = gw.SigningSecretCurrent
				}
				if gw.SigningSecretPrevious != "" {
					sigPrev = gw.SigningSecretPrevious
				}
				if gw.DeliveryURL != "" {
					delivURL = gw.DeliveryURL
				}
				if gw.DeliverySecret != "" {
					delivSec = gw.DeliverySecret
				}
				skipSig = gw.SkipSignatureVerification
				enabled = gw.Enabled
			}
		}

		sigCurEnc, err := box.Encrypt(sigCur)
		if err != nil {
			acctRows.Close()
			return err
		}
		sigPrevEnc, err := box.Encrypt(sigPrev)
		if err != nil {
			acctRows.Close()
			return err
		}
		delivSecEnc, err := box.Encrypt(delivSec)
		if err != nil {
			acctRows.Close()
			return err
		}

		targetID := uuid.New()
		if gwID != nil {
			targetID = *gwID
		}

		var persistedID uuid.UUID
		err = targetPool.QueryRow(ctx, `
			INSERT INTO provider_accounts (
				id, org_id, project_id, provider, account_slug,
				signing_secret_current_enc, signing_secret_previous_enc,
				skip_signature_verification, delivery_url, delivery_secret_enc, enabled
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (provider, account_slug) DO UPDATE SET
				org_id = EXCLUDED.org_id,
				project_id = EXCLUDED.project_id,
				signing_secret_current_enc = EXCLUDED.signing_secret_current_enc,
				signing_secret_previous_enc = EXCLUDED.signing_secret_previous_enc,
				skip_signature_verification = EXCLUDED.skip_signature_verification,
				delivery_url = EXCLUDED.delivery_url,
				delivery_secret_enc = EXCLUDED.delivery_secret_enc,
				enabled = EXCLUDED.enabled,
				updated_at = NOW()
			RETURNING id
		`, targetID, newOrgID, newProjID, prov, slug, sigCurEnc, sigPrevEnc, skipSig, delivURL, delivSecEnc, enabled).Scan(&persistedID)
		if err != nil {
			acctRows.Close()
			return fmt.Errorf("insert provider_account %s/%s: %w", prov, slug, err)
		}
		accountMap[oldID] = persistedID
		if gwID != nil {
			gwAccountToNew[*gwID] = persistedID
			gwAccountToOrg[*gwID] = newOrgID
		}
	}
	acctRows.Close()

	// 3b. Import any Gateway-only provider_accounts not linked from Rails (keeps 100% live parity).
	if defaultMappedOrg != uuid.Nil {
		for gwID, gw := range gwAccountsByID {
			if seenGWIDs[gwID] {
				continue
			}
			var newProjID *uuid.UUID
			if pid, ok := projectBySlug[strings.ToLower(gw.AppKey)]; ok {
				newProjID = &pid
			} else if pid, ok := projectBySlug[strings.ToLower(gw.AccountSlug)]; ok {
				newProjID = &pid
			}
			sigCurEnc, err := box.Encrypt(gw.SigningSecretCurrent)
			if err != nil {
				return err
			}
			sigPrevEnc, err := box.Encrypt(gw.SigningSecretPrevious)
			if err != nil {
				return err
			}
			delivSecEnc, err := box.Encrypt(gw.DeliverySecret)
			if err != nil {
				return err
			}
			var persistedID uuid.UUID
			err = targetPool.QueryRow(ctx, `
				INSERT INTO provider_accounts (
					id, org_id, project_id, provider, account_slug,
					signing_secret_current_enc, signing_secret_previous_enc,
					skip_signature_verification, delivery_url, delivery_secret_enc, enabled
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (provider, account_slug) DO UPDATE SET
					signing_secret_current_enc = EXCLUDED.signing_secret_current_enc,
					signing_secret_previous_enc = EXCLUDED.signing_secret_previous_enc,
					skip_signature_verification = EXCLUDED.skip_signature_verification,
					delivery_url = EXCLUDED.delivery_url,
					delivery_secret_enc = EXCLUDED.delivery_secret_enc,
					enabled = EXCLUDED.enabled,
					updated_at = NOW()
				RETURNING id
			`, gwID, defaultMappedOrg, newProjID, gw.Provider, gw.AccountSlug, sigCurEnc, sigPrevEnc, gw.SkipSignatureVerification, gw.DeliveryURL, delivSecEnc, gw.Enabled).Scan(&persistedID)
			if err != nil {
				return fmt.Errorf("insert gateway-only provider_account %s/%s: %w", gw.Provider, gw.AccountSlug, err)
			}
			gwAccountToNew[gwID] = persistedID
			gwAccountToOrg[gwID] = defaultMappedOrg
			slog.Info("migrated gateway-only provider_account", "provider", gw.Provider, "account_slug", gw.AccountSlug)
		}
	}
	slog.Info("migrated provider_accounts", "rails_count", len(accountMap), "gateway_mapped", len(gwAccountToNew))

	// 4. Migrate destinations
	slog.Info("migrating destinations")
	destRows, err := railsPool.Query(ctx, `
		SELECT provider_account_id, destination_type, name, COALESCE(enabled, TRUE),
		       COALESCE(config, '{}'::jsonb), COALESCE(condition, ''), COALESCE(position, 0),
		       COALESCE(alert_mode, 'immediate'), COALESCE(failure_threshold, 1), time_threshold_minutes,
		       gateway_id
		FROM destinations
	`)
	if err != nil {
		return fmt.Errorf("query legacy destinations: %w", err)
	}
	for destRows.Next() {
		var (
			oldAcctID                            int64
			destType, name, condition, alertMode string
			enabled                              bool
			cfgRaw                               []byte
			pos, failThreshold                   int
			timeThreshold                        *int
			gwID                                 *uuid.UUID
		)
		if err := destRows.Scan(&oldAcctID, &destType, &name, &enabled, &cfgRaw, &condition, &pos, &alertMode, &failThreshold, &timeThreshold, &gwID); err != nil {
			destRows.Close()
			return err
		}
		newAcctID, ok := accountMap[oldAcctID]
		if !ok {
			continue
		}
		var orgID uuid.UUID
		if err := targetPool.QueryRow(ctx, `SELECT org_id FROM provider_accounts WHERE id = $1`, newAcctID).Scan(&orgID); err != nil {
			continue
		}

		var cfg map[string]any
		_ = json.Unmarshal(cfgRaw, &cfg)
		var secretEnc string
		if destType == "webhook" {
			if rawSec, ok := cfg["secret"].(string); ok && rawSec != "" {
				secretEnc, _ = box.Encrypt(rawSec)
				delete(cfg, "secret")
			}
		}
		cleanCfg, _ := json.Marshal(cfg)
		destID := uuid.New()
		if gwID != nil {
			destID = *gwID
		}

		_, err = targetPool.Exec(ctx, `
			INSERT INTO destinations (
				id, org_id, provider_account_id, destination_type, name, enabled,
				config, secret_enc, condition, position,
				alert_mode, failure_threshold, time_threshold_minutes
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11, $12, $13)
			ON CONFLICT (id) DO NOTHING
		`, destID, orgID, newAcctID, destType, name, enabled, cleanCfg, secretEnc, condition, pos, alertMode, failThreshold, timeThreshold)
		if err != nil {
			destRows.Close()
			return fmt.Errorf("insert destination %q: %w", name, err)
		}
	}
	destRows.Close()

	// 5. Optionally migrate historical events from gateway DB
	if opts.IncludeEvents && gwPool != nil {
		slog.Info("migrating historical events from gateway db", "events_days", opts.EventsDays, "skip_pending_redelivery", opts.SkipPendingRedelivery)
		var (
			evRows pgx.Rows
			err    error
		)
		if opts.EventsDays > 0 {
			evRows, err = gwPool.Query(ctx, `
				SELECT e.id, e.provider_account_id, LOWER(e.provider::text), pa.account_slug,
				       e.external_id, e.event_type_raw, COALESCE(e.event_type, ''),
				       e.payload_raw, COALESCE(e.headers_raw, '{}'::jsonb),
				       LOWER(e.status::text), LOWER(e.delivery_status::text),
				       COALESCE(e.delivery_attempts, 0), COALESCE(e.delivery_last_error, ''),
				       e.delivery_response_code, COALESCE(e.delivery_response_body, ''),
				       COALESCE(e.delivery_history, '[]'::jsonb),
				       e.received_at, e.delivered_at
				FROM integration_events e
				JOIN provider_accounts pa ON pa.id = e.provider_account_id
				WHERE e.received_at >= NOW() - ($1::int * INTERVAL '1 day')
				ORDER BY e.received_at ASC
			`, opts.EventsDays)
		} else {
			evRows, err = gwPool.Query(ctx, `
				SELECT e.id, e.provider_account_id, LOWER(e.provider::text), pa.account_slug,
				       e.external_id, e.event_type_raw, COALESCE(e.event_type, ''),
				       e.payload_raw, COALESCE(e.headers_raw, '{}'::jsonb),
				       LOWER(e.status::text), LOWER(e.delivery_status::text),
				       COALESCE(e.delivery_attempts, 0), COALESCE(e.delivery_last_error, ''),
				       e.delivery_response_code, COALESCE(e.delivery_response_body, ''),
				       COALESCE(e.delivery_history, '[]'::jsonb),
				       e.received_at, e.delivered_at
				FROM integration_events e
				JOIN provider_accounts pa ON pa.id = e.provider_account_id
				ORDER BY e.received_at ASC
			`)
		}
		if err != nil {
			return fmt.Errorf("query legacy integration_events: %w", err)
		}
		var count, suppressedPending int
		for evRows.Next() {
			var (
				evID, gwAcctID                                            uuid.UUID
				prov, slug, extID, evTypeRaw, evType, status, delivStatus string
				payloadRaw, headersRaw, historyRaw                        []byte
				attempts                                                  int
				lastErr, respBody                                         string
				respCode                                                  *int
				receivedAt                                                time.Time
				deliveredAt                                               *time.Time
			)
			if err := evRows.Scan(
				&evID, &gwAcctID, &prov, &slug, &extID, &evTypeRaw, &evType,
				&payloadRaw, &headersRaw, &status, &delivStatus, &attempts, &lastErr,
				&respCode, &respBody, &historyRaw, &receivedAt, &deliveredAt,
			); err != nil {
				evRows.Close()
				return err
			}
			newAcctID, ok := gwAccountToNew[gwAcctID]
			if !ok {
				continue
			}
			orgID := gwAccountToOrg[gwAcctID]

			if opts.SkipPendingRedelivery && delivStatus == "pending" {
				delivStatus = "failed"
				if lastErr == "" {
					lastErr = "imported from legacy while pending (auto-redelivery suppressed)"
				}
				suppressedPending++
			}

			_, err := targetPool.Exec(ctx, `
				INSERT INTO events (
					id, org_id, provider_account_id, provider, account_slug,
					external_id, event_type_raw, event_type,
					payload_raw, headers_raw, status, delivery_status,
					delivery_attempts, delivery_last_error,
					delivery_response_code, delivery_response_body, delivery_history,
					received_at, delivered_at
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10::jsonb, $11, $12, $13, $14, $15, $16, $17::jsonb, $18, $19)
				ON CONFLICT DO NOTHING
			`, evID, orgID, newAcctID, strings.ToLower(prov), slug,
				extID, evTypeRaw, evType,
				payloadRaw, headersRaw, status, delivStatus,
				attempts, lastErr, respCode, respBody, historyRaw,
				receivedAt, deliveredAt)
			if err != nil {
				evRows.Close()
				return fmt.Errorf("insert event %s: %w", evID, err)
			}
			count++
		}
		evRows.Close()
		slog.Info("migrated historical events", "count", count, "suppressed_pending", suppressedPending)
	}

	slog.Info("legacy migration completed successfully")
	return nil
}
