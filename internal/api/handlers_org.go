package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/VisiOffice/Transyt/internal/auth"
	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/directory"
	"github.com/VisiOffice/Transyt/internal/netutil"
)

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	orgs, _ := s.dir.ListUserOrgs(r.Context(), p.Sub)

	var tz string
	_ = s.pool.QueryRow(r.Context(), `SELECT timezone FROM tenant_settings WHERE org_id = $1`, p.OrgID).Scan(&tz)
	if tz == "" {
		tz = "America/Chicago"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sub":              p.Sub,
		"email":            p.Email,
		"name":             p.Name,
		"role":             p.Role,
		"auth_method":      p.AuthMethod,
		"signin_mode":      s.cfg.SignInMode,
		"supports_invites": s.dir.SupportsInvites(),
		"organization": map[string]any{
			"id":       p.OrgID,
			"name":     p.OrgName,
			"timezone": tz,
		},
		"organizations": orgs,
	})
}

func (s *Server) handleSwitchOrg(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if p.AuthMethod != "session" {
		writeError(w, http.StatusBadRequest, "organisation switching requires an interactive session")
		return
	}
	var body struct {
		OrganisationID string `json:"organisation_id"`
		OrganizationID string `json:"organization_id"`
	}
	if err := decodeJSON(r, "", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	idStr := body.OrganisationID
	if idStr == "" {
		idStr = body.OrganizationID
	}
	orgID, err := uuid.Parse(idStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid organisation_id")
		return
	}

	membership, err := auth.SwitchActiveOrg(r.Context(), s.pool, s.dir, p.SessionID, p.Sub, orgID)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, membership)
}

func (s *Server) handleGetOrganization(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	var name, tz string
	var appEnabled bool
	var createdAt time.Time
	err := s.pool.QueryRow(r.Context(), `
		SELECT name, timezone, app_enabled, created_at
		FROM tenant_settings WHERE org_id = $1
	`, p.OrgID).Scan(&name, &tz, &appEnabled, &createdAt)
	if err != nil {
		writeError(w, http.StatusNotFound, "organisation not found")
		return
	}
	if name == "" {
		name = p.OrgName
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          p.OrgID,
		"name":        name,
		"timezone":    tz,
		"app_enabled": appEnabled,
		"created_at":  createdAt,
	})
}

func (s *Server) handleUpdateOrganization(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.IsAdmin() || !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "admin permission required")
		return
	}
	var body struct {
		Name     *string `json:"name"`
		Timezone *string `json:"timezone"`
	}
	if err := decodeJSON(r, "organization", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Timezone != nil {
		if _, err := time.LoadLocation(*body.Timezone); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid IANA timezone")
			return
		}
	}

	var name, tz string
	var appEnabled bool
	err := s.pool.QueryRow(r.Context(), `
		UPDATE tenant_settings
		SET name = COALESCE($2, name),
		    timezone = COALESCE($3, timezone),
		    updated_at = NOW()
		WHERE org_id = $1
		RETURNING name, timezone, app_enabled
	`, p.OrgID, body.Name, body.Timezone).Scan(&name, &tz, &appEnabled)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update organisation")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          p.OrgID,
		"name":        name,
		"timezone":    tz,
		"app_enabled": appEnabled,
	})
}

func (s *Server) handleListOrgMembers(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	members, err := s.dir.ListOrgMembers(r.Context(), p.OrgID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"members": members,
	})
}

// handleCreateInvitation delegates teammate invitations to the active OrganisationDirectory
// (for Visi Accounts: POST /api/apps/organisation-invitations), restricted strictly to
// existing members already in the organisation's Accounts roster.
func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.IsAdmin() {
		writeError(w, http.StatusForbidden, "admin permission required to invite teammates")
		return
	}
	if !s.dir.SupportsInvites() {
		writeError(w, http.StatusNotImplemented, directory.ErrInvitesUnsupported.Error())
		return
	}
	var body struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
	}
	if err := decodeJSON(r, "invitation", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	members, err := s.dir.ListOrgMembers(r.Context(), p.OrgID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to verify organisation members: "+err.Error())
		return
	}

	var matched *directory.Member
	targetSub := strings.TrimSpace(body.Sub)
	targetEmail := strings.TrimSpace(body.Email)
	for i := range members {
		if targetSub != "" && members[i].Sub == targetSub {
			matched = &members[i]
			break
		}
		if targetEmail != "" && strings.EqualFold(members[i].Email, targetEmail) {
			matched = &members[i]
			break
		}
	}
	if matched == nil || matched.Email == "" {
		writeError(w, http.StatusUnprocessableEntity, "member must be selected from existing Visi Accounts organisation members")
		return
	}

	err = s.dir.InviteMember(r.Context(), directory.InviteRequest{
		OrgID:      p.OrgID,
		InviterSub: p.Sub,
		Email:      matched.Email,
		OpenURL:    s.cfg.AppPublicURL,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"status": "invited",
		"sub":    matched.Sub,
		"name":   matched.Name,
		"email":  matched.Email,
	})
}

func (s *Server) handleGetAlertSettings(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	var (
		emailEnabled, slackEnabled, alertOnExhausted, dailyDigestEnabled bool
		emailAddrs                                                       []string
		slackURL                                                         string
		alertAfterAttempts, dailyDigestHour                              int
	)
	err := s.pool.QueryRow(r.Context(), `
		SELECT alert_email_enabled, alert_email_addresses, alert_slack_enabled,
		       alert_slack_webhook_url, alert_after_attempts, alert_on_exhausted,
		       daily_digest_enabled, daily_digest_hour
		FROM tenant_settings WHERE org_id = $1
	`, p.OrgID).Scan(
		&emailEnabled, &emailAddrs, &slackEnabled, &slackURL,
		&alertAfterAttempts, &alertOnExhausted, &dailyDigestEnabled, &dailyDigestHour,
	)
	if err != nil {
		writeError(w, http.StatusNotFound, "alert settings not found")
		return
	}
	if emailAddrs == nil {
		emailAddrs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"alert_email_enabled":     emailEnabled,
		"alert_email_addresses":   emailAddrs,
		"alert_slack_enabled":     slackEnabled,
		"alert_slack_webhook_url": slackURL,
		"alert_after_attempts":    alertAfterAttempts,
		"alert_on_exhausted":      alertOnExhausted,
		"daily_digest_enabled":    dailyDigestEnabled,
		"daily_digest_hour":       dailyDigestHour,
	})
}

func (s *Server) handleUpdateAlertSettings(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.IsAdmin() || !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "admin permission required")
		return
	}
	var body struct {
		AlertEmailEnabled    *bool     `json:"alert_email_enabled"`
		AlertEmailAddresses  *[]string `json:"alert_email_addresses"`
		AlertSlackEnabled    *bool     `json:"alert_slack_enabled"`
		AlertSlackWebhookURL *string   `json:"alert_slack_webhook_url"`
		AlertAfterAttempts   *int      `json:"alert_after_attempts"`
		AlertOnExhausted     *bool     `json:"alert_on_exhausted"`
		DailyDigestEnabled   *bool     `json:"daily_digest_enabled"`
		DailyDigestHour      *int      `json:"daily_digest_hour"`
	}
	if err := decodeJSON(r, "alert_settings", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.AlertSlackWebhookURL != nil && *body.AlertSlackWebhookURL != "" {
		if err := netutil.ValidateOutboundURL(*body.AlertSlackWebhookURL, s.cfg.AllowPrivateDeliveryURLs); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid Slack webhook URL: "+err.Error())
			return
		}
	}
	if body.AlertAfterAttempts != nil && (*body.AlertAfterAttempts < 1 || *body.AlertAfterAttempts > 10) {
		writeError(w, http.StatusUnprocessableEntity, "alert_after_attempts must be between 1 and 10")
		return
	}
	if body.DailyDigestHour != nil && (*body.DailyDigestHour < 0 || *body.DailyDigestHour > 23) {
		writeError(w, http.StatusUnprocessableEntity, "daily_digest_hour must be between 0 and 23")
		return
	}

	var addrsParam []string
	if body.AlertEmailAddresses != nil {
		addrsParam = *body.AlertEmailAddresses
	}

	_, err := s.pool.Exec(r.Context(), `
		UPDATE tenant_settings
		SET alert_email_enabled     = COALESCE($2, alert_email_enabled),
		    alert_email_addresses   = COALESCE($3, alert_email_addresses),
		    alert_slack_enabled     = COALESCE($4, alert_slack_enabled),
		    alert_slack_webhook_url = COALESCE($5, alert_slack_webhook_url),
		    alert_after_attempts    = COALESCE($6, alert_after_attempts),
		    alert_on_exhausted      = COALESCE($7, alert_on_exhausted),
		    daily_digest_enabled    = COALESCE($8, daily_digest_enabled),
		    daily_digest_hour       = COALESCE($9, daily_digest_hour),
		    updated_at              = NOW()
		WHERE org_id = $1
	`, p.OrgID, body.AlertEmailEnabled, addrsParam, body.AlertSlackEnabled, body.AlertSlackWebhookURL,
		body.AlertAfterAttempts, body.AlertOnExhausted, body.DailyDigestEnabled, body.DailyDigestHour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update alert settings")
		return
	}
	s.handleGetAlertSettings(w, r)
}

func (s *Server) handleTestSlack(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	var slackURL string
	if err := s.pool.QueryRow(r.Context(), `SELECT alert_slack_webhook_url FROM tenant_settings WHERE org_id = $1`, p.OrgID).Scan(&slackURL); err != nil || slackURL == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"success": false, "error": "No Slack webhook URL configured"})
		return
	}
	if err := s.monitor.SendSlackMessage(r.Context(), slackURL, "[Transyt] Test alert notification — your Slack integration is working."); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Test Slack notification sent"})
}

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, name, key_prefix, scopes, last_used_at, expires_at, created_at
		FROM api_keys
		WHERE org_id = $1
		ORDER BY created_at DESC
	`, p.OrgID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list api keys")
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id              uuid.UUID
			name, prefix    string
			scopes          []string
			lastUsed, expAt *time.Time
			createdAt       time.Time
		)
		if err := rows.Scan(&id, &name, &prefix, &scopes, &lastUsed, &expAt, &createdAt); err != nil {
			continue
		}
		out = append(out, map[string]any{
			"id":           id,
			"name":         name,
			"key_prefix":   prefix,
			"scopes":       strings.Join(scopes, ","),
			"last_used_at": lastUsed,
			"expires_at":   expAt,
			"created_at":   createdAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.IsAdmin() || !p.HasScope("admin") {
		writeError(w, http.StatusForbidden, "admin permission required")
		return
	}
	var body struct {
		Name      string  `json:"name"`
		Scopes    string  `json:"scopes"`
		ExpiresAt *string `json:"expires_at"`
	}
	if err := decodeJSON(r, "api_key", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusUnprocessableEntity, "name is required")
		return
	}

	scopes := []string{"read", "write"}
	if strings.TrimSpace(body.Scopes) != "" {
		scopes = nil
		for _, part := range strings.Split(body.Scopes, ",") {
			if s := strings.TrimSpace(part); s != "" {
				scopes = append(scopes, s)
			}
		}
	}

	var expiresAt *time.Time
	if body.ExpiresAt != nil && *body.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, *body.ExpiresAt)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "expires_at must be RFC3339")
			return
		}
		expiresAt = &t
	}

	tok, err := crypto.RandomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate api key")
		return
	}
	rawKey := "tr_" + tok
	prefix := rawKey[:11]
	hash := crypto.SHA256Hex(rawKey)

	var id uuid.UUID
	var createdAt time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO api_keys (org_id, name, key_prefix, key_hash, scopes, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at
	`, p.OrgID, strings.TrimSpace(body.Name), prefix, hash, scopes, expiresAt).Scan(&id, &createdAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create api key")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         id,
		"name":       strings.TrimSpace(body.Name),
		"key_prefix": prefix,
		"key":        rawKey, // Shown once on creation
		"scopes":     strings.Join(scopes, ","),
		"expires_at": expiresAt,
		"created_at": createdAt,
	})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.IsAdmin() || !p.HasScope("admin") {
		writeError(w, http.StatusForbidden, "admin permission required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid api key id")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM api_keys WHERE id = $1 AND org_id = $2`, id, p.OrgID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete api key")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "api key not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func isNotFound(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}
