package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/delivery"
	"github.com/VisiOffice/Transyt/internal/netutil"
)

func (s *Server) handleListDestinations(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	accountID, err := parseUUIDParam(r, "account_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, provider_account_id, destination_type, name, enabled, config,
		       condition, position, alert_mode, failure_threshold, time_threshold_minutes,
		       payload_template, signing_scheme,
		       created_at, updated_at
		FROM destinations
		WHERE provider_account_id = $1 AND org_id = $2
		ORDER BY position ASC, created_at ASC
	`, accountID, p.OrgID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list destinations")
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id, acctID                                                     uuid.UUID
			destType, name, condition, alertMode, payloadTmpl, signScheme string
			enabled                                                        bool
			cfgRaw                                                         []byte
			pos, failThreshold                                             int
			timeThreshold                                                  *int
			createdAt, updatedAt                                           time.Time
		)
		if err := rows.Scan(
			&id, &acctID, &destType, &name, &enabled, &cfgRaw, &condition, &pos,
			&alertMode, &failThreshold, &timeThreshold, &payloadTmpl, &signScheme,
			&createdAt, &updatedAt,
		); err != nil {
			continue
		}
		var cfg map[string]any
		_ = json.Unmarshal(cfgRaw, &cfg)
		out = append(out, map[string]any{
			"id":                     id,
			"provider_account_id":    acctID,
			"destination_type":       destType,
			"name":                   name,
			"enabled":                enabled,
			"config":                 cfg,
			"condition":              condition,
			"position":               pos,
			"alert_mode":             alertMode,
			"failure_threshold":      failThreshold,
			"time_threshold_minutes": timeThreshold,
			"payload_template":       payloadTmpl,
			"signing_scheme":         signScheme,
			"created_at":             createdAt,
			"updated_at":             updatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetDestination(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	accountID, err := parseUUIDParam(r, "account_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	destID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid destination id")
		return
	}
	s.renderDestination(w, r, p.OrgID, accountID, destID, http.StatusOK)
}

func (s *Server) renderDestination(w http.ResponseWriter, r *http.Request, orgID, accountID, destID uuid.UUID, status int) {
	var (
		destType, name, condition, alertMode, payloadTmpl, signScheme string
		enabled                                                        bool
		cfgRaw                                                         []byte
		pos, failThreshold                                             int
		timeThreshold                                                  *int
		createdAt, updatedAt                                           time.Time
	)
	err := s.pool.QueryRow(r.Context(), `
		SELECT destination_type, name, enabled, config, condition, position,
		       alert_mode, failure_threshold, time_threshold_minutes,
		       payload_template, signing_scheme,
		       created_at, updated_at
		FROM destinations
		WHERE id = $1 AND provider_account_id = $2 AND org_id = $3
	`, destID, accountID, orgID).Scan(
		&destType, &name, &enabled, &cfgRaw, &condition, &pos,
		&alertMode, &failThreshold, &timeThreshold,
		&payloadTmpl, &signScheme,
		&createdAt, &updatedAt,
	)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "destination not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load destination")
		return
	}
	var cfg map[string]any
	_ = json.Unmarshal(cfgRaw, &cfg)
	writeJSON(w, status, map[string]any{
		"id":                     destID,
		"provider_account_id":    accountID,
		"destination_type":       destType,
		"name":                   name,
		"enabled":                enabled,
		"config":                 cfg,
		"condition":              condition,
		"position":               pos,
		"alert_mode":             alertMode,
		"failure_threshold":      failThreshold,
		"time_threshold_minutes": timeThreshold,
		"payload_template":       payloadTmpl,
		"signing_scheme":         signScheme,
		"created_at":             createdAt,
		"updated_at":             updatedAt,
	})
}

func (s *Server) handleCreateDestination(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	accountID, err := parseUUIDParam(r, "account_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}

	var exists bool
	_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM provider_accounts WHERE id = $1 AND org_id = $2)`, accountID, p.OrgID).Scan(&exists)
	if !exists {
		writeError(w, http.StatusNotFound, "provider account not found")
		return
	}

	var body struct {
		DestinationType      string         `json:"destination_type"`
		Name                 string         `json:"name"`
		Enabled              *bool          `json:"enabled"`
		Config               map[string]any `json:"config"`
		Condition            string         `json:"condition"`
		Position             int            `json:"position"`
		AlertMode            string         `json:"alert_mode"`
		FailureThreshold     int            `json:"failure_threshold"`
		TimeThresholdMinutes *int           `json:"time_threshold_minutes"`
		PayloadTemplate      string         `json:"payload_template"`
		SigningScheme        string         `json:"signing_scheme"`
	}
	if err := decodeJSON(r, "destination", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	destType := strings.ToLower(strings.TrimSpace(body.DestinationType))
	if body.Config == nil {
		body.Config = map[string]any{}
	}
	if err := s.validateDestinationConfig(destType, body.Config); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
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
		signScheme = "transyt"
	}
	if signScheme != "transyt" && signScheme != "standard_webhooks" {
		writeError(w, http.StatusUnprocessableEntity, "signing_scheme must be transyt or standard_webhooks")
		return
	}

	// Store signing secret encrypted in secret_enc rather than plaintext JSONB.
	var secretEnc string
	if destType == "webhook" || destType == "awen" {
		rawSecret, _ := body.Config["secret"].(string)
		if rawSecret == "" && destType == "webhook" {
			rawSecret, _ = crypto.RandomHex(32)
		}
		delete(body.Config, "secret")
		if rawSecret != "" {
			secretEnc, err = s.box.Encrypt(rawSecret)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to encrypt destination secret")
				return
			}
		}
	}

	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	alertMode := strings.ToLower(strings.TrimSpace(body.AlertMode))
	if alertMode == "" {
		alertMode = "immediate"
	}
	failThreshold := body.FailureThreshold
	if failThreshold <= 0 {
		failThreshold = 1
	}

	cfgBytes, _ := json.Marshal(body.Config)
	var destID uuid.UUID
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO destinations (
			org_id, provider_account_id, destination_type, name, enabled,
			config, secret_enc, condition, position,
			alert_mode, failure_threshold, time_threshold_minutes,
			payload_template, signing_scheme
		)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING id
	`, p.OrgID, accountID, destType, strings.TrimSpace(body.Name), enabled,
		cfgBytes, secretEnc, body.Condition, body.Position,
		alertMode, failThreshold, body.TimeThresholdMinutes,
		body.PayloadTemplate, signScheme).Scan(&destID)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "failed to create destination")
		return
	}
	s.renderDestination(w, r, p.OrgID, accountID, destID, http.StatusCreated)
}

func (s *Server) handleUpdateDestination(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	accountID, err := parseUUIDParam(r, "account_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	destID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid destination id")
		return
	}

	var destType string
	if err := s.pool.QueryRow(r.Context(), `
		SELECT destination_type FROM destinations WHERE id = $1 AND provider_account_id = $2 AND org_id = $3
	`, destID, accountID, p.OrgID).Scan(&destType); err != nil {
		writeError(w, http.StatusNotFound, "destination not found")
		return
	}

	var body struct {
		Name                 *string        `json:"name"`
		Enabled              *bool          `json:"enabled"`
		Config               map[string]any `json:"config"`
		Condition            *string        `json:"condition"`
		Position             *int           `json:"position"`
		AlertMode            *string        `json:"alert_mode"`
		FailureThreshold     *int           `json:"failure_threshold"`
		TimeThresholdMinutes *int           `json:"time_threshold_minutes"`
		PayloadTemplate      *string        `json:"payload_template"`
		SigningScheme        *string        `json:"signing_scheme"`
	}
	if err := decodeJSON(r, "destination", &body); err != nil {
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
			writeError(w, http.StatusUnprocessableEntity, "signing_scheme must be transyt or standard_webhooks")
			return
		}
		body.SigningScheme = &sc
	}

	var cfgJSON []byte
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

	_, err = s.pool.Exec(r.Context(), `
		UPDATE destinations
		SET name                   = COALESCE($4, name),
		    enabled                = COALESCE($5, enabled),
		    config                 = COALESCE($6::jsonb, config),
		    secret_enc             = COALESCE($7, secret_enc),
		    condition              = COALESCE($8, condition),
		    position               = COALESCE($9, position),
		    alert_mode             = COALESCE($10, alert_mode),
		    failure_threshold      = COALESCE($11, failure_threshold),
		    time_threshold_minutes = COALESCE($12, time_threshold_minutes),
		    payload_template       = COALESCE($13, payload_template),
		    signing_scheme         = COALESCE($14, signing_scheme),
		    updated_at             = NOW()
		WHERE id = $1 AND provider_account_id = $2 AND org_id = $3
	`, destID, accountID, p.OrgID, body.Name, body.Enabled, cfgJSON, newSecretEnc,
		body.Condition, body.Position, body.AlertMode, body.FailureThreshold, body.TimeThresholdMinutes,
		body.PayloadTemplate, body.SigningScheme)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update destination")
		return
	}
	s.renderDestination(w, r, p.OrgID, accountID, destID, http.StatusOK)
}

func (s *Server) handleDeleteDestination(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	accountID, err := parseUUIDParam(r, "account_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	destID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid destination id")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		DELETE FROM destinations WHERE id = $1 AND provider_account_id = $2 AND org_id = $3
	`, destID, accountID, p.OrgID)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "destination not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestDestination(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	accountID, err := parseUUIDParam(r, "account_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	destID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid destination id")
		return
	}
	var (
		destType, destName, secretEnc, payloadTmpl, signScheme, prov, slug string
		cfgRaw                                                             []byte
	)
	err = s.pool.QueryRow(r.Context(), `
		SELECT d.destination_type, d.name, d.config, d.secret_enc, d.payload_template, d.signing_scheme,
		       pa.provider, pa.account_slug
		FROM destinations d
		JOIN provider_accounts pa ON pa.id = d.provider_account_id
		WHERE d.id = $1 AND d.provider_account_id = $2 AND d.org_id = $3
	`, destID, accountID, p.OrgID).Scan(&destType, &destName, &cfgRaw, &secretEnc, &payloadTmpl, &signScheme, &prov, &slug)
	if err != nil {
		writeError(w, http.StatusNotFound, "destination not found")
		return
	}

	env := delivery.DeliveryPayload{
		EventID:     "test-" + destID.String()[:8],
		Provider:    prov,
		AccountSlug: slug,
		EventType:   "transyt.destination_test",
		ExternalID:  "destination-test",
		Payload:     map[string]any{"message": "Test notification from Transyt"},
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
		"message":     "Test notification delivered",
	})
}

func (s *Server) validateDestinationConfig(destType string, cfg map[string]any) error {
	switch destType {
	case "webhook":
		u, _ := cfg["url"].(string)
		return netutil.ValidateOutboundURL(u, s.cfg.AllowPrivateDeliveryURLs)
	case "slack", "discord", "awen":
		u, _ := cfg["webhook_url"].(string)
		if u == "" && destType == "awen" {
			u, _ = cfg["url"].(string)
		}
		return netutil.ValidateOutboundURL(u, s.cfg.AllowPrivateDeliveryURLs)
	case "email":
		raw, _ := cfg["addresses"].([]any)
		if len(raw) == 0 {
			return errValidation("email destination requires at least one address")
		}
		return nil
	default:
		return errValidation("destination_type must be webhook, email, slack, discord, or awen")
	}
}

type errValidation string

func (e errValidation) Error() string { return string(e) }
