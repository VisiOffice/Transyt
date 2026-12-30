package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/netutil"
)

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	s.listAccounts(w, r, nil)
}

func (s *Server) handleListProjectAccounts(w http.ResponseWriter, r *http.Request) {
	projID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	s.listAccounts(w, r, &projID)
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request, projectID *uuid.UUID) {
	p := mustPrincipal(r)
	query := `
		SELECT pa.id, pa.provider, pa.account_slug, pa.enabled, pa.skip_signature_verification,
		       pa.project_id, COALESCE(pr.name, ''), COALESCE(pr.slug, ''), COALESCE(pr.delivery_url, ''),
		       pa.delivery_url, pa.created_at
		FROM provider_accounts pa
		LEFT JOIN projects pr ON pr.id = pa.project_id
		WHERE pa.org_id = $1
	`
	args := []any{p.OrgID}
	if projectID != nil {
		query += ` AND pa.project_id = $2`
		args = append(args, *projectID)
	}
	query += ` ORDER BY pa.provider ASC, pa.account_slug ASC`

	rows, err := s.pool.Query(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list provider accounts")
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                           uuid.UUID
			prov, slug                                   string
			enabled, skipSig                             bool
			projID                                       *uuid.UUID
			projName, projSlug, projDeliveryURL, delivURL string
			createdAt                                    time.Time
		)
		if err := rows.Scan(&id, &prov, &slug, &enabled, &skipSig, &projID, &projName, &projSlug, &projDeliveryURL, &delivURL, &createdAt); err != nil {
			continue
		}
		out = append(out, map[string]any{
			"id":                          id,
			"provider":                    prov,
			"account_slug":                slug,
			"webhook_url":                 fmt.Sprintf("%s/webhooks/%s/%s", s.cfg.IngestPublicURL, prov, slug),
			"enabled":                     enabled,
			"skip_signature_verification": skipSig,
			"project_id":                  projID,
			"project_name":                projName,
			"project_slug":                projSlug,
			"project_delivery_url":        projDeliveryURL,
			"delivery_url":                delivURL,
			"created_at":                  createdAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	s.renderAccountDetail(w, r, p.OrgID, id, http.StatusOK)
}

func (s *Server) renderAccountDetail(w http.ResponseWriter, r *http.Request, orgID, id uuid.UUID, status int) {
	var (
		prov, slug, sigCurEnc, delivSecretEnc         string
		enabled, skipSig                              bool
		projID                                        *uuid.UUID
		projName, projSlug, projDeliveryURL, delivURL string
		createdAt                                     time.Time
	)
	err := s.pool.QueryRow(r.Context(), `
		SELECT pa.provider, pa.account_slug, pa.signing_secret_current_enc, pa.delivery_secret_enc,
		       pa.enabled, pa.skip_signature_verification,
		       pa.project_id, COALESCE(pr.name, ''), COALESCE(pr.slug, ''), COALESCE(pr.delivery_url, ''),
		       pa.delivery_url, pa.created_at
		FROM provider_accounts pa
		LEFT JOIN projects pr ON pr.id = pa.project_id
		WHERE pa.id = $1 AND pa.org_id = $2
	`, id, orgID).Scan(
		&prov, &slug, &sigCurEnc, &delivSecretEnc, &enabled, &skipSig,
		&projID, &projName, &projSlug, &projDeliveryURL, &delivURL, &createdAt,
	)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "provider account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load provider account")
		return
	}

	webhookSecret, _ := s.box.Decrypt(sigCurEnc)
	deliverySecret, _ := s.box.Decrypt(delivSecretEnc)

	writeJSON(w, status, map[string]any{
		"id":                          id,
		"provider":                    prov,
		"account_slug":                slug,
		"webhook_url":                 fmt.Sprintf("%s/webhooks/%s/%s", s.cfg.IngestPublicURL, prov, slug),
		"enabled":                     enabled,
		"skip_signature_verification": skipSig,
		"project_id":                  projID,
		"project_name":                projName,
		"project_slug":                projSlug,
		"project_delivery_url":        projDeliveryURL,
		"delivery_url":                delivURL,
		"webhook_secret":              webhookSecret,
		"delivery_secret":             deliverySecret,
		"created_at":                  createdAt,
	})
}

func (s *Server) handleCreateProjectAccount(w http.ResponseWriter, r *http.Request) {
	projID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	s.createAccount(w, r, &projID)
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	s.createAccount(w, r, nil)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request, forcedProjectID *uuid.UUID) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	var body struct {
		Provider                  string  `json:"provider"`
		AccountSlug               string  `json:"account_slug"`
		WebhookSecret             string  `json:"webhook_secret"`
		SigningSecretCurrent      string  `json:"signing_secret_current"`
		SkipSignatureVerification bool    `json:"skip_signature_verification"`
		DeliveryURL               string  `json:"delivery_url"`
		ProjectID                 *string `json:"project_id"`
	}
	if err := decodeJSON(r, "provider_account", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	prov, err := s.registry.Get(body.Provider)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	slug := slugify(body.AccountSlug)
	if slug == "" {
		writeError(w, http.StatusUnprocessableEntity, "account_slug is required")
		return
	}
	if body.DeliveryURL != "" {
		if err := netutil.ValidateOutboundURL(body.DeliveryURL, s.cfg.AllowPrivateDeliveryURLs); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid delivery_url: "+err.Error())
			return
		}
	}

	projectID := forcedProjectID
	if projectID == nil && body.ProjectID != nil && *body.ProjectID != "" {
		parsed, err := uuid.Parse(*body.ProjectID)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid project_id")
			return
		}
		projectID = &parsed
	}
	if projectID != nil {
		var exists bool
		_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM projects WHERE id = $1 AND org_id = $2)`, *projectID, p.OrgID).Scan(&exists)
		if !exists {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
	}

	signingSecret := strings.TrimSpace(body.SigningSecretCurrent)
	if signingSecret == "" {
		signingSecret = strings.TrimSpace(body.WebhookSecret)
	}
	if signingSecret == "" {
		signingSecret, _ = crypto.RandomHex(32)
	}
	deliverySecret, _ := crypto.RandomHex(32)

	sigEnc, err := s.box.Encrypt(signingSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt signing secret")
		return
	}
	delivEnc, err := s.box.Encrypt(deliverySecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt delivery secret")
		return
	}

	var id uuid.UUID
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO provider_accounts (
			org_id, project_id, provider, account_slug,
			signing_secret_current_enc, skip_signature_verification,
			delivery_url, delivery_secret_enc
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, p.OrgID, projectID, prov.Name(), slug, sigEnc, body.SkipSignatureVerification, body.DeliveryURL, delivEnc).Scan(&id)
	if err != nil {
		writeError(w, http.StatusConflict, "provider account slug already exists for this provider")
		return
	}

	s.renderAccountDetail(w, r, p.OrgID, id, http.StatusCreated)
}

// encryptPastedSecret trims the whitespace pasted secrets often carry, which
// would otherwise break every signature check, and encrypts the result.
func (s *Server) encryptPastedSecret(raw string) (string, error) {
	return s.box.Encrypt(strings.TrimSpace(raw))
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	var body struct {
		Enabled                   *bool   `json:"enabled"`
		SkipSignatureVerification *bool   `json:"skip_signature_verification"`
		DeliveryURL               *string `json:"delivery_url"`
		WebhookSecret             *string `json:"webhook_secret"`
		SigningSecretCurrent      *string `json:"signing_secret_current"`
	}
	if err := decodeJSON(r, "provider_account", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.DeliveryURL != nil && *body.DeliveryURL != "" {
		if err := netutil.ValidateOutboundURL(*body.DeliveryURL, s.cfg.AllowPrivateDeliveryURLs); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid delivery_url: "+err.Error())
			return
		}
	}

	var newSigEnc *string
	if body.SigningSecretCurrent != nil {
		enc, err := s.encryptPastedSecret(*body.SigningSecretCurrent)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt signing secret")
			return
		}
		newSigEnc = &enc
	} else if body.WebhookSecret != nil {
		enc, err := s.encryptPastedSecret(*body.WebhookSecret)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt signing secret")
			return
		}
		newSigEnc = &enc
	}

	// When updating signing secret, preserve previous secret for zero-downtime rotation.
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE provider_accounts
		SET enabled                     = COALESCE($3, enabled),
		    skip_signature_verification = COALESCE($4, skip_signature_verification),
		    delivery_url                = COALESCE($5, delivery_url),
		    signing_secret_previous_enc = CASE WHEN $6::text IS NOT NULL THEN signing_secret_current_enc ELSE signing_secret_previous_enc END,
		    signing_secret_current_enc  = COALESCE($6, signing_secret_current_enc),
		    updated_at                  = NOW()
		WHERE id = $1 AND org_id = $2
	`, id, p.OrgID, body.Enabled, body.SkipSignatureVerification, body.DeliveryURL, newSigEnc)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "provider account not found")
		return
	}
	s.renderAccountDetail(w, r, p.OrgID, id, http.StatusOK)
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM provider_accounts WHERE id = $1 AND org_id = $2`, id, p.OrgID)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "provider account not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRotateAccountSecret shifts signing_secret_current -> signing_secret_previous for zero-downtime rotation.
func (s *Server) handleRotateAccountSecret(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	newSecret, _ := crypto.RandomHex(32)
	enc, err := s.box.Encrypt(newSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt secret")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE provider_accounts
		SET signing_secret_previous_enc = signing_secret_current_enc,
		    signing_secret_current_enc  = $3,
		    updated_at                  = NOW()
		WHERE id = $1 AND org_id = $2
	`, id, p.OrgID, enc)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "provider account not found")
		return
	}
	s.renderAccountDetail(w, r, p.OrgID, id, http.StatusOK)
}

func (s *Server) handleRotateAccountDeliverySecret(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	newSecret, _ := crypto.RandomHex(32)
	enc, err := s.box.Encrypt(newSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt secret")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE provider_accounts
		SET delivery_secret_enc = $3, updated_at = NOW()
		WHERE id = $1 AND org_id = $2
	`, id, p.OrgID, enc)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "provider account not found")
		return
	}
	s.renderAccountDetail(w, r, p.OrgID, id, http.StatusOK)
}

func (s *Server) handleTestDelivery(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider account id")
		return
	}
	res, err := s.worker.TestDelivery(r.Context(), p.OrgID, id)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "provider account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
