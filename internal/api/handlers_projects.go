package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/netutil"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	rows, err := s.pool.Query(r.Context(), `
		SELECT p.id, p.name, p.slug, p.description, p.delivery_url, p.created_at, p.updated_at,
		       COUNT(pa.id) AS account_count
		FROM projects p
		LEFT JOIN provider_accounts pa ON pa.project_id = p.id
		WHERE p.org_id = $1
		GROUP BY p.id
		ORDER BY p.created_at DESC
	`, p.OrgID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list projects")
		return
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                              uuid.UUID
			name, slug, desc, deliveryURL   string
			createdAt, updatedAt            time.Time
			accountCount                    int
		)
		if err := rows.Scan(&id, &name, &slug, &desc, &deliveryURL, &createdAt, &updatedAt, &accountCount); err != nil {
			continue
		}
		out = append(out, map[string]any{
			"id":                     id,
			"name":                   name,
			"slug":                   slug,
			"description":            desc,
			"delivery_url":           deliveryURL,
			"provider_account_count": accountCount,
			"created_at":             createdAt,
			"updated_at":             updatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project id")
		return
	}

	var (
		name, slug, desc, deliveryURL, secretEnc string
		createdAt, updatedAt                     time.Time
	)
	err = s.pool.QueryRow(r.Context(), `
		SELECT name, slug, description, delivery_url, delivery_secret_enc, created_at, updated_at
		FROM projects
		WHERE id = $1 AND org_id = $2
	`, id, p.OrgID).Scan(&name, &slug, &desc, &deliveryURL, &secretEnc, &createdAt, &updatedAt)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load project")
		return
	}

	deliverySecret, _ := s.box.Decrypt(secretEnc)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":              id,
		"name":            name,
		"slug":            slug,
		"description":     desc,
		"delivery_url":    deliveryURL,
		"delivery_secret": deliverySecret,
		"created_at":      createdAt,
		"updated_at":      updatedAt,
	})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	var body struct {
		Name        string `json:"name"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
		DeliveryURL string `json:"delivery_url"`
	}
	if err := decodeJSON(r, "project", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusUnprocessableEntity, "name is required")
		return
	}
	slug := slugify(body.Slug)
	if slug == "" {
		slug = slugify(name)
	}
	if body.DeliveryURL != "" {
		if err := netutil.ValidateOutboundURL(body.DeliveryURL, s.cfg.AllowPrivateDeliveryURLs); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid delivery_url: "+err.Error())
			return
		}
	}

	rawSecret, err := crypto.RandomHex(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate secret")
		return
	}
	secretEnc, err := s.box.Encrypt(rawSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt secret")
		return
	}

	var id uuid.UUID
	var createdAt, updatedAt time.Time
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO projects (org_id, name, slug, description, delivery_url, delivery_secret_enc)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at, updated_at
	`, p.OrgID, name, slug, body.Description, body.DeliveryURL, secretEnc).Scan(&id, &createdAt, &updatedAt)
	if err != nil {
		writeError(w, http.StatusConflict, "project slug already exists or invalid")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":              id,
		"name":            name,
		"slug":            slug,
		"description":     body.Description,
		"delivery_url":    body.DeliveryURL,
		"delivery_secret": rawSecret,
		"created_at":      createdAt,
		"updated_at":      updatedAt,
	})
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	var body struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		DeliveryURL *string `json:"delivery_url"`
	}
	if err := decodeJSON(r, "project", &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.DeliveryURL != nil && *body.DeliveryURL != "" {
		if err := netutil.ValidateOutboundURL(*body.DeliveryURL, s.cfg.AllowPrivateDeliveryURLs); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid delivery_url: "+err.Error())
			return
		}
	}

	var (
		name, slug, desc, deliveryURL string
		createdAt, updatedAt          time.Time
	)
	err = s.pool.QueryRow(r.Context(), `
		UPDATE projects
		SET name         = COALESCE($3, name),
		    description  = COALESCE($4, description),
		    delivery_url = COALESCE($5, delivery_url),
		    updated_at   = NOW()
		WHERE id = $1 AND org_id = $2
		RETURNING name, slug, description, delivery_url, created_at, updated_at
	`, id, p.OrgID, body.Name, body.Description, body.DeliveryURL).Scan(
		&name, &slug, &desc, &deliveryURL, &createdAt, &updatedAt,
	)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "project not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update project")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":           id,
		"name":         name,
		"slug":         slug,
		"description":  desc,
		"delivery_url": deliveryURL,
		"created_at":   createdAt,
		"updated_at":   updatedAt,
	})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM projects WHERE id = $1 AND org_id = $2`, id, p.OrgID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete project")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateProjectDeliverySecret(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	rawSecret, err := crypto.RandomHex(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate secret")
		return
	}
	secretEnc, err := s.box.Encrypt(rawSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt secret")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `
		UPDATE projects SET delivery_secret_enc = $3, updated_at = NOW()
		WHERE id = $1 AND org_id = $2
	`, id, p.OrgID, secretEnc)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	s.handleGetProject(w, r)
}
