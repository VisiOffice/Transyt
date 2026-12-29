package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/delivery"
)

// matchEventTypePatterns checks whether eventType matches any pattern in patterns.
// An empty patterns slice matches all event types. Supports exact match, "*", and prefix wildcards ("invoice.*").
func matchEventTypePatterns(patterns []string, eventType string) bool {
	if len(patterns) == 0 {
		return true
	}
	ev := strings.ToLower(strings.TrimSpace(eventType))
	for _, raw := range patterns {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" || pat == "*" || pat == ev {
			return true
		}
		if strings.HasSuffix(pat, ".*") {
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(ev, prefix) {
				return true
			}
		} else if strings.HasSuffix(pat, "*") {
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(ev, prefix) {
				return true
			}
		}
	}
	return false
}

// matchSourceFilter checks whether an outbound event source matches a subscription's source_filter.
// Empty or "*" matches all sources in the organisation.
func matchSourceFilter(filter, source string) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	if f == "" || f == "*" {
		return true
	}
	return f == strings.ToLower(strings.TrimSpace(source))
}

// handlePublishEvent implements POST /api/v1/events for Outbound Webhooks-as-a-Service & Suite Event Bus.
func (s *Server) handlePublishEvent(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}

	var body struct {
		Source         string         `json:"source"`
		EventType      string         `json:"event_type"`
		Payload        map[string]any `json:"payload"`
		IdempotencyKey string         `json:"idempotency_key"`
		ExternalID     string         `json:"external_id"`
		ProjectID      *string        `json:"project_id"`
	}
	if err := decodeJSON(r, "event", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	source := slugify(body.Source)
	if source == "" {
		writeError(w, http.StatusUnprocessableEntity, "source is required (e.g. 'visibooks', 'visisign', 'billing')")
		return
	}
	eventType := strings.TrimSpace(body.EventType)
	if eventType == "" {
		writeError(w, http.StatusUnprocessableEntity, "event_type is required (e.g. 'invoice.paid')")
		return
	}
	if body.Payload == nil {
		body.Payload = map[string]any{}
	}

	var projectID *uuid.UUID
	if body.ProjectID != nil && strings.TrimSpace(*body.ProjectID) != "" {
		pid, err := uuid.Parse(strings.TrimSpace(*body.ProjectID))
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid project_id")
			return
		}
		var exists bool
		_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM projects WHERE id = $1 AND org_id = $2)`, pid, p.OrgID).Scan(&exists)
		if !exists {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		projectID = &pid
	}

	extID := strings.TrimSpace(body.IdempotencyKey)
	if extID == "" {
		extID = strings.TrimSpace(body.ExternalID)
	}
	if extID == "" {
		extID = "evt_" + uuid.NewString()
	}

	payloadBytes, err := json.Marshal(body.Payload)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid payload json")
		return
	}

	var eventID uuid.UUID
	var receivedAt time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO events (
			org_id, provider_account_id, project_id, direction, source,
			provider, account_slug, external_id, event_type_raw, event_type,
			payload_raw, headers_raw, status, delivery_status
		)
		VALUES ($1, NULL, $2, 'outbound', $3, $3, 'outbound', $4, $5, $5, $6::jsonb, '{}'::jsonb, 'enqueued', 'skipped')
		ON CONFLICT (org_id, source, external_id) WHERE direction = 'outbound' DO NOTHING
		RETURNING id, received_at
	`, p.OrgID, projectID, source, extID, eventType, payloadBytes).Scan(&eventID, &receivedAt)
	if err != nil {
		if isNotFound(err) {
			// Idempotent duplicate publish — return existing event ID cleanly.
			var existingID uuid.UUID
			if qerr := s.pool.QueryRow(r.Context(), `
				SELECT id FROM events
				WHERE org_id = $1 AND direction = 'outbound' AND source = $2 AND external_id = $3
			`, p.OrgID, source, extID).Scan(&existingID); qerr == nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"status":                "ok",
					"duplicate":             true,
					"event_id":              existingID,
					"source":                source,
					"event_type":            eventType,
					"idempotency_key":       extID,
					"matched_subscriptions": 0,
				})
				return
			}
		}
		slog.Error("publish outbound event", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to publish event")
		return
	}

	// Match all enabled outbound subscriptions in this organisation and enqueue independent event_deliveries.
	subRows, err := s.pool.Query(r.Context(), `
		SELECT id, source_filter, event_types, condition, project_id
		FROM destinations
		WHERE org_id = $1 AND scope = 'outbound' AND enabled = TRUE
		ORDER BY position ASC, created_at ASC
	`, p.OrgID)
	if err != nil {
		slog.Error("query outbound subscriptions", "event_id", eventID, "error", err)
		writeError(w, http.StatusInternalServerError, "event persisted but failed to match subscriptions")
		return
	}
	defer subRows.Close()

	type subCandidate struct {
		ID           uuid.UUID
		SourceFilter string
		EventTypes   []string
		Condition    string
		ProjectID    *uuid.UUID
	}
	var subs []subCandidate
	for subRows.Next() {
		var sc subCandidate
		if err := subRows.Scan(&sc.ID, &sc.SourceFilter, &sc.EventTypes, &sc.Condition, &sc.ProjectID); err == nil {
			subs = append(subs, sc)
		}
	}
	subRows.Close()

	condEnv := delivery.ConditionEnv{
		EventType:      eventType,
		EventTypeRaw:   eventType,
		Payload:        body.Payload,
		Provider:       source,
		AccountSlug:    "outbound",
		DeliveryFailed: false,
	}

	matched := 0
	for _, sub := range subs {
		if !matchSourceFilter(sub.SourceFilter, source) {
			continue
		}
		if sub.ProjectID != nil && (projectID == nil || *sub.ProjectID != *projectID) {
			continue
		}
		if !matchEventTypePatterns(sub.EventTypes, eventType) {
			continue
		}
		ok, cerr := delivery.EvaluateCondition(sub.Condition, condEnv)
		if cerr != nil {
			slog.Warn("outbound subscription condition error", "subscription_id", sub.ID, "error", cerr)
			continue
		}
		if !ok {
			continue
		}
		tag, ierr := s.pool.Exec(r.Context(), `
			INSERT INTO event_deliveries (org_id, event_id, destination_id, status, next_attempt_at)
			VALUES ($1, $2, $3, 'pending', NOW())
			ON CONFLICT (event_id, destination_id) DO NOTHING
		`, p.OrgID, eventID, sub.ID)
		if ierr != nil {
			slog.Error("enqueue outbound delivery", "event_id", eventID, "subscription_id", sub.ID, "error", ierr)
			continue
		}
		if tag.RowsAffected() > 0 {
			matched++
		}
	}

	if matched > 0 && s.worker != nil {
		s.worker.Notify()
	}

	slog.Info("published outbound event",
		"event_id", eventID,
		"org_id", p.OrgID,
		"source", source,
		"event_type", eventType,
		"matched_subscriptions", matched,
	)

	writeJSON(w, http.StatusCreated, map[string]any{
		"status":                "ok",
		"duplicate":             false,
		"event_id":              eventID,
		"source":                source,
		"event_type":            eventType,
		"idempotency_key":       extID,
		"matched_subscriptions": matched,
		"received_at":           receivedAt,
	})
}

func (s *Server) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	q := r.URL.Query()

	where := []string{"org_id = $1", "scope = 'outbound'"}
	args := []any{p.OrgID}
	argIdx := 2

	if v := strings.ToLower(strings.TrimSpace(q.Get("source"))); v != "" {
		where = append(where, fmt.Sprintf("(source_filter = '' OR source_filter = '*' OR source_filter = $%d)", argIdx))
		args = append(args, v)
		argIdx++
	}
	if v := strings.TrimSpace(q.Get("project_id")); v != "" {
		if pid, err := uuid.Parse(v); err == nil {
			where = append(where, fmt.Sprintf("project_id = $%d", argIdx))
			args = append(args, pid)
			argIdx++
		}
	}
	if v := strings.TrimSpace(q.Get("customer_id")); v != "" {
		where = append(where, fmt.Sprintf("metadata->>'customer_id' = $%d", argIdx))
		args = append(args, v)
		argIdx++
	}

	query := fmt.Sprintf(`
		SELECT id, destination_type, name, enabled, config, condition, position,
		       payload_template, signing_scheme, source_filter, event_types,
		       project_id, metadata, (secret_enc <> '') AS has_secret,
		       created_at, updated_at
		FROM destinations
		WHERE %s
		ORDER BY position ASC, created_at DESC
	`, strings.Join(where, " AND "))

	rows, err := s.pool.Query(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list subscriptions")
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                                        uuid.UUID
			destType, name, condition, payloadTmpl, signScheme, srcF  string
			enabled, hasSecret                                        bool
			cfgRaw, metaRaw                                           []byte
			pos                                                       int
			eventTypes                                                []string
			projectID                                                 *uuid.UUID
			createdAt, updatedAt                                      time.Time
		)
		if err := rows.Scan(
			&id, &destType, &name, &enabled, &cfgRaw, &condition, &pos,
			&payloadTmpl, &signScheme, &srcF, &eventTypes,
			&projectID, &metaRaw, &hasSecret,
			&createdAt, &updatedAt,
		); err != nil {
			continue
		}
		out = append(out, formatSubscriptionJSON(
			id, destType, name, enabled, cfgRaw, condition, pos,
			payloadTmpl, signScheme, srcF, eventTypes, projectID, metaRaw, hasSecret,
			"", createdAt, updatedAt,
		))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	subID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription id")
		return
	}
	s.renderSubscription(w, r, p.OrgID, subID, "", http.StatusOK)
}

func (s *Server) renderSubscription(w http.ResponseWriter, r *http.Request, orgID, subID uuid.UUID, plaintextSecret string, status int) {
	var (
		destType, name, condition, payloadTmpl, signScheme, srcF string
		enabled, hasSecret                                       bool
		cfgRaw, metaRaw                                          []byte
		pos                                                      int
		eventTypes                                               []string
		projectID                                                *uuid.UUID
		createdAt, updatedAt                                     time.Time
	)
	err := s.pool.QueryRow(r.Context(), `
		SELECT destination_type, name, enabled, config, condition, position,
		       payload_template, signing_scheme, source_filter, event_types,
		       project_id, metadata, (secret_enc <> '') AS has_secret,
		       created_at, updated_at
		FROM destinations
		WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, orgID).Scan(
		&destType, &name, &enabled, &cfgRaw, &condition, &pos,
		&payloadTmpl, &signScheme, &srcF, &eventTypes,
		&projectID, &metaRaw, &hasSecret,
		&createdAt, &updatedAt,
	)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "subscription not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load subscription")
		return
	}
	writeJSON(w, status, formatSubscriptionJSON(
		subID, destType, name, enabled, cfgRaw, condition, pos,
		payloadTmpl, signScheme, srcF, eventTypes, projectID, metaRaw, hasSecret,
		plaintextSecret, createdAt, updatedAt,
	))
}

func formatSubscriptionJSON(
	id uuid.UUID,
	destType, name string,
	enabled bool,
	cfgRaw []byte,
	condition string,
	pos int,
	payloadTmpl, signScheme, srcFilter string,
	eventTypes []string,
	projectID *uuid.UUID,
	metaRaw []byte,
	hasSecret bool,
	plaintextSecret string,
	createdAt, updatedAt time.Time,
) map[string]any {
	var cfg map[string]any
	_ = json.Unmarshal(cfgRaw, &cfg)
	if cfg == nil {
		cfg = map[string]any{}
	}
	var meta map[string]any
	_ = json.Unmarshal(metaRaw, &meta)
	if meta == nil {
		meta = map[string]any{}
	}
	if eventTypes == nil {
		eventTypes = []string{}
	}
	res := map[string]any{
		"id":               id,
		"destination_type": destType,
		"name":             name,
		"enabled":          enabled,
		"config":           cfg,
		"condition":        condition,
		"position":         pos,
		"payload_template": payloadTmpl,
		"signing_scheme":   signScheme,
		"source_filter":    srcFilter,
		"event_types":      eventTypes,
		"project_id":       projectID,
		"metadata":         meta,
		"has_secret":       hasSecret,
		"created_at":       createdAt,
		"updated_at":       updatedAt,
	}
	if plaintextSecret != "" {
		res["signing_secret"] = plaintextSecret
	}
	return res
}

func (s *Server) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}

	var body struct {
		DestinationType string         `json:"destination_type"`
		Name            string         `json:"name"`
		Enabled         *bool          `json:"enabled"`
		Config          map[string]any `json:"config"`
		Condition       string         `json:"condition"`
		Position        int            `json:"position"`
		PayloadTemplate string         `json:"payload_template"`
		SigningScheme   string         `json:"signing_scheme"`
		SourceFilter    string         `json:"source_filter"`
		EventTypes      []string       `json:"event_types"`
		ProjectID       *string        `json:"project_id"`
		Metadata        map[string]any `json:"metadata"`
	}
	if err := decodeJSON(r, "subscription", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	destType := strings.ToLower(strings.TrimSpace(body.DestinationType))
	if destType == "" {
		destType = "webhook"
	}
	if body.Config == nil {
		body.Config = map[string]any{}
	}
	if err := s.validateDestinationConfig(destType, body.Config); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusUnprocessableEntity, "name is required")
		return
	}
	if body.Condition != "" {
		if _, err := delivery.EvaluateCondition(body.Condition, delivery.ConditionEnv{}); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid condition expression: "+err.Error())
			return
		}
	}
	if body.PayloadTemplate != "" {
		if err := delivery.ValidateTemplate(body.PayloadTemplate); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid payload template: "+err.Error())
			return
		}
	}

	signScheme := strings.ToLower(strings.TrimSpace(body.SigningScheme))
	if signScheme == "" {
		// Default to Standard Webhooks for outbound subscriptions so external consumers get standard SDK support.
		signScheme = "standard_webhooks"
	}
	if signScheme != "transyt" && signScheme != "standard_webhooks" {
		writeError(w, http.StatusUnprocessableEntity, "signing_scheme must be standard_webhooks or transyt")
		return
	}

	var projectID *uuid.UUID
	if body.ProjectID != nil && strings.TrimSpace(*body.ProjectID) != "" {
		pid, err := uuid.Parse(strings.TrimSpace(*body.ProjectID))
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid project_id")
			return
		}
		projectID = &pid
	}

	var plaintextSecret, secretEnc string
	if destType == "webhook" || destType == "awen" {
		rawSecret, _ := body.Config["secret"].(string)
		delete(body.Config, "secret")
		if rawSecret == "" {
			var err error
			if signScheme == "standard_webhooks" {
				rawSecret, err = crypto.RandomStandardWebhookSecret()
			} else {
				rawSecret, err = crypto.RandomHex(32)
			}
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to generate signing secret")
				return
			}
		}
		var err error
		secretEnc, err = s.box.Encrypt(rawSecret)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt signing secret")
			return
		}
		plaintextSecret = rawSecret
	}

	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	srcFilter := strings.ToLower(strings.TrimSpace(body.SourceFilter))
	if srcFilter == "*" {
		srcFilter = ""
	}
	cleanTypes := make([]string, 0, len(body.EventTypes))
	for _, t := range body.EventTypes {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			cleanTypes = append(cleanTypes, trimmed)
		}
	}
	if body.Metadata == nil {
		body.Metadata = map[string]any{}
	}

	cfgBytes, _ := json.Marshal(body.Config)
	metaBytes, _ := json.Marshal(body.Metadata)

	var subID uuid.UUID
	err := s.pool.QueryRow(r.Context(), `
		INSERT INTO destinations (
			org_id, provider_account_id, scope, destination_type, name, enabled,
			config, secret_enc, condition, position,
			payload_template, signing_scheme, source_filter, event_types,
			project_id, metadata
		)
		VALUES ($1, NULL, 'outbound', $2, $3, $4, $5::jsonb, $6, $7, $8, $9, $10, $11, $12, $13, $14::jsonb)
		RETURNING id
	`, p.OrgID, destType, name, enabled, cfgBytes, secretEnc, body.Condition, body.Position,
		body.PayloadTemplate, signScheme, srcFilter, cleanTypes, projectID, metaBytes).Scan(&subID)
	if err != nil {
		slog.Error("create outbound subscription", "error", err)
		writeError(w, http.StatusUnprocessableEntity, "failed to create subscription")
		return
	}
	s.renderSubscription(w, r, p.OrgID, subID, plaintextSecret, http.StatusCreated)
}

func (s *Server) handleUpdateSubscription(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	subID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription id")
		return
	}

	var destType string
	if err := s.pool.QueryRow(r.Context(), `
		SELECT destination_type FROM destinations WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, p.OrgID).Scan(&destType); err != nil {
		writeError(w, http.StatusNotFound, "subscription not found")
		return
	}

	var body struct {
		Name            *string        `json:"name"`
		Enabled         *bool          `json:"enabled"`
		Config          map[string]any `json:"config"`
		Condition       *string        `json:"condition"`
		Position        *int           `json:"position"`
		PayloadTemplate *string        `json:"payload_template"`
		SigningScheme   *string        `json:"signing_scheme"`
		SourceFilter    *string        `json:"source_filter"`
		EventTypes      *[]string      `json:"event_types"`
		Metadata        map[string]any `json:"metadata"`
	}
	if err := decodeJSON(r, "subscription", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Condition != nil && *body.Condition != "" {
		if _, err := delivery.EvaluateCondition(*body.Condition, delivery.ConditionEnv{}); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid condition expression: "+err.Error())
			return
		}
	}
	if body.PayloadTemplate != nil && *body.PayloadTemplate != "" {
		if err := delivery.ValidateTemplate(*body.PayloadTemplate); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid payload template: "+err.Error())
			return
		}
	}
	if body.SigningScheme != nil {
		sc := strings.ToLower(strings.TrimSpace(*body.SigningScheme))
		if sc != "transyt" && sc != "standard_webhooks" {
			writeError(w, http.StatusUnprocessableEntity, "signing_scheme must be standard_webhooks or transyt")
			return
		}
		body.SigningScheme = &sc
	}
	if body.SourceFilter != nil {
		sf := strings.ToLower(strings.TrimSpace(*body.SourceFilter))
		if sf == "*" {
			sf = ""
		}
		body.SourceFilter = &sf
	}

	var cfgJSON, metaJSON []byte
	var newSecretEnc *string
	if body.Config != nil {
		if err := s.validateDestinationConfig(destType, body.Config); err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if destType == "webhook" || destType == "awen" {
			if rawSec, ok := body.Config["secret"].(string); ok && rawSec != "" {
				enc, err := s.box.Encrypt(rawSec)
				if err != nil {
					writeError(w, http.StatusInternalServerError, "failed to encrypt secret")
					return
				}
				newSecretEnc = &enc
			}
			delete(body.Config, "secret")
		}
		cfgJSON, _ = json.Marshal(body.Config)
	}
	if body.Metadata != nil {
		metaJSON, _ = json.Marshal(body.Metadata)
	}

	var eventTypesParam any
	if body.EventTypes != nil {
		clean := make([]string, 0, len(*body.EventTypes))
		for _, t := range *body.EventTypes {
			if trimmed := strings.TrimSpace(t); trimmed != "" {
				clean = append(clean, trimmed)
			}
		}
		eventTypesParam = clean
	}

	_, err = s.pool.Exec(r.Context(), `
		UPDATE destinations
		SET name             = COALESCE($3, name),
		    enabled          = COALESCE($4, enabled),
		    config           = COALESCE($5::jsonb, config),
		    secret_enc       = COALESCE($6, secret_enc),
		    condition        = COALESCE($7, condition),
		    position         = COALESCE($8, position),
		    payload_template = COALESCE($9, payload_template),
		    signing_scheme   = COALESCE($10, signing_scheme),
		    source_filter    = COALESCE($11, source_filter),
		    event_types      = COALESCE($12, event_types),
		    metadata         = COALESCE($13::jsonb, metadata),
		    updated_at       = NOW()
		WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, p.OrgID, body.Name, body.Enabled, cfgJSON, newSecretEnc,
		body.Condition, body.Position, body.PayloadTemplate, body.SigningScheme,
		body.SourceFilter, eventTypesParam, metaJSON)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update subscription")
		return
	}
	s.renderSubscription(w, r, p.OrgID, subID, "", http.StatusOK)
}

func (s *Server) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	subID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription id")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM destinations WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, p.OrgID)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "subscription not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateSubscriptionSecret(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	subID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription id")
		return
	}

	var signScheme string
	if err := s.pool.QueryRow(r.Context(), `
		SELECT signing_scheme FROM destinations WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, p.OrgID).Scan(&signScheme); err != nil {
		writeError(w, http.StatusNotFound, "subscription not found")
		return
	}

	var rawSecret string
	if signScheme == "standard_webhooks" {
		rawSecret, err = crypto.RandomStandardWebhookSecret()
	} else {
		rawSecret, err = crypto.RandomHex(32)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate signing secret")
		return
	}
	secretEnc, err := s.box.Encrypt(rawSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt signing secret")
		return
	}

	_, err = s.pool.Exec(r.Context(), `
		UPDATE destinations SET secret_enc = $3, updated_at = NOW()
		WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, p.OrgID, secretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to rotate signing secret")
		return
	}
	s.renderSubscription(w, r, p.OrgID, subID, rawSecret, http.StatusOK)
}

func (s *Server) handleTestSubscription(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	subID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription id")
		return
	}
	var (
		destType, destName, secretEnc, payloadTmpl, signScheme, srcFilter string
		cfgRaw                                                            []byte
	)
	err = s.pool.QueryRow(r.Context(), `
		SELECT destination_type, name, config, secret_enc, payload_template, signing_scheme, source_filter
		FROM destinations
		WHERE id = $1 AND org_id = $2 AND scope = 'outbound'
	`, subID, p.OrgID).Scan(&destType, &destName, &cfgRaw, &secretEnc, &payloadTmpl, &signScheme, &srcFilter)
	if err != nil {
		writeError(w, http.StatusNotFound, "subscription not found")
		return
	}

	src := srcFilter
	if src == "" {
		src = "transyt"
	}
	env := delivery.DeliveryPayload{
		EventID:     "test-" + subID.String()[:8],
		Provider:    src,
		AccountSlug: "outbound",
		EventType:   "transyt.subscription_test",
		ExternalID:  "subscription-test",
		Payload:     map[string]any{"message": "Test outbound event from Transyt"},
		ReceivedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	outcome := s.worker.DeliverDestinationWithOutcome(r.Context(), delivery.DestinationSpec{
		Type:            destType,
		Name:            destName,
		ConfigRaw:       cfgRaw,
		SecretEnc:       secretEnc,
		PayloadTemplate: payloadTmpl,
		SigningScheme:   signScheme,
	}, env)
	if outcome.Err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success":     false,
			"status_code": outcome.StatusCode,
			"message":     outcome.Err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":     true,
		"status_code": outcome.StatusCode,
		"message":     "Test outbound event delivered",
	})
}
