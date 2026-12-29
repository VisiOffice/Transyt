package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// All event endpoints are strictly scoped to p.OrgID — eliminating the legacy cross-tenant leak.

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)

	var activeAccounts, totalAccounts, totalProjects int
	_ = s.pool.QueryRow(r.Context(), `
		SELECT COUNT(*) FILTER (WHERE enabled), COUNT(*)
		FROM provider_accounts WHERE org_id = $1
	`, p.OrgID).Scan(&activeAccounts, &totalAccounts)
	_ = s.pool.QueryRow(r.Context(), `
		SELECT COUNT(*) FROM projects WHERE org_id = $1
	`, p.OrgID).Scan(&totalProjects)

	var total24h, delivered24h, failed24h, pending24h, rejected24h int
	_ = s.pool.QueryRow(r.Context(), `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE delivery_status = 'delivered'),
			COUNT(*) FILTER (WHERE delivery_status = 'failed'),
			COUNT(*) FILTER (WHERE delivery_status = 'pending'),
			COUNT(*) FILTER (WHERE status = 'rejected')
		FROM events
		WHERE org_id = $1 AND received_at >= NOW() - INTERVAL '24 hours'
	`, p.OrgID).Scan(&total24h, &delivered24h, &failed24h, &pending24h, &rejected24h)

	writeJSON(w, http.StatusOK, map[string]any{
		"active_accounts": activeAccounts,
		"total_accounts":  totalAccounts,
		"total_projects":  totalProjects,
		"events_24h":      total24h,
		"delivered_24h":   delivered24h,
		"failed_24h":      failed24h,
		"pending_24h":     pending24h,
		"rejected_24h":    rejected24h,
	})
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	q := r.URL.Query()

	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	if perPage < 1 {
		perPage = 50
	}
	if perPage > 500 {
		perPage = 500
	}
	offset := (page - 1) * perPage

	where := []string{"org_id = $1"}
	args := []any{p.OrgID}
	argIdx := 2

	addFilter := func(clause string, val any) {
		where = append(where, fmt.Sprintf(clause, argIdx))
		args = append(args, val)
		argIdx++
	}

	if v := strings.TrimSpace(q.Get("provider")); v != "" {
		addFilter("provider = $%d", strings.ToLower(v))
	}
	if v := strings.ToLower(strings.TrimSpace(q.Get("direction"))); v == "inbound" || v == "outbound" {
		addFilter("direction = $%d", v)
	}
	if v := strings.TrimSpace(q.Get("source")); v != "" {
		addFilter("source = $%d", strings.ToLower(v))
	}
	if v := strings.TrimSpace(q.Get("status")); v != "" {
		addFilter("status = $%d", strings.ToLower(v))
	}
	if v := strings.TrimSpace(q.Get("delivery_status")); v != "" {
		addFilter("delivery_status = $%d", strings.ToLower(v))
	}
	if v := strings.TrimSpace(q.Get("account_slug")); v != "" {
		addFilter("account_slug = $%d", v)
	}
	if v := strings.TrimSpace(q.Get("event_type")); v != "" {
		addFilter("event_type_raw ILIKE $%d", "%"+v+"%")
	}
	if v := strings.TrimSpace(q.Get("external_id")); v != "" {
		addFilter("external_id ILIKE $%d", "%"+v+"%")
	}
	if v := strings.TrimSpace(q.Get("since")); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			addFilter("received_at >= $%d", t)
		}
	}
	if v := strings.TrimSpace(q.Get("until")); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			addFilter("received_at <= $%d", t)
		}
	}

	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.pool.QueryRow(r.Context(), "SELECT COUNT(*) FROM events WHERE "+whereSQL, args...).Scan(&total); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to count events")
		return
	}

	query := fmt.Sprintf(`
		SELECT id, direction, source, provider, account_slug, external_id, event_type_raw, event_type,
		       status, delivery_status, delivery_attempts, delivery_last_error,
		       received_at, delivered_at
		FROM events
		WHERE %s
		ORDER BY received_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)
	args = append(args, perPage, offset)

	rows, err := s.pool.Query(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list events")
		return
	}
	defer rows.Close()

	events := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                                                       uuid.UUID
			direction, source, prov, slug, extID, evTypeRaw, evType, status, delivStatus string
			delivAttempts                                                            int
			lastErr                                                                  string
			receivedAt                                                               time.Time
			deliveredAt                                                              *time.Time
		)
		if err := rows.Scan(&id, &direction, &source, &prov, &slug, &extID, &evTypeRaw, &evType, &status, &delivStatus, &delivAttempts, &lastErr, &receivedAt, &deliveredAt); err != nil {
			continue
		}
		displayType := evType
		if displayType == "" {
			displayType = evTypeRaw
		}
		events = append(events, map[string]any{
			"id":                id,
			"direction":         direction,
			"source":            source,
			"provider":          prov,
			"account_slug":      slug,
			"external_id":       extID,
			"event_type":        displayType,
			"event_type_raw":    evTypeRaw,
			"status":            delivStatus,
			"ingest_status":     status,
			"delivery_status":   delivStatus,
			"delivery_attempts": delivAttempts,
			"last_error":        lastErr,
			"received_at":       receivedAt,
			"delivered_at":      deliveredAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"events":   events,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

func (s *Server) handleEventFilters(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	provFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))

	providers := make([]string, 0)
	if rows, err := s.pool.Query(r.Context(), `
		SELECT DISTINCT provider FROM events WHERE org_id = $1 ORDER BY provider ASC
	`, p.OrgID); err == nil {
		for rows.Next() {
			var v string
			if rows.Scan(&v) == nil {
				providers = append(providers, v)
			}
		}
		rows.Close()
	}

	eventTypes := make([]string, 0)
	{
		q := `SELECT DISTINCT event_type_raw FROM events WHERE org_id = $1`
		args := []any{p.OrgID}
		if provFilter != "" {
			q += ` AND provider = $2`
			args = append(args, provFilter)
		}
		q += ` ORDER BY event_type_raw ASC LIMIT 500`
		if rows, err := s.pool.Query(r.Context(), q, args...); err == nil {
			for rows.Next() {
				var v string
				if rows.Scan(&v) == nil {
					eventTypes = append(eventTypes, v)
				}
			}
			rows.Close()
		}
	}

	accountSlugs := make([]map[string]string, 0)
	{
		q := `SELECT DISTINCT account_slug, provider FROM events WHERE org_id = $1`
		args := []any{p.OrgID}
		if provFilter != "" {
			q += ` AND provider = $2`
			args = append(args, provFilter)
		}
		q += ` ORDER BY account_slug ASC LIMIT 200`
		if rows, err := s.pool.Query(r.Context(), q, args...); err == nil {
			for rows.Next() {
				var slug, prov string
				if rows.Scan(&slug, &prov) == nil {
					accountSlugs = append(accountSlugs, map[string]string{"slug": slug, "provider": prov})
				}
			}
			rows.Close()
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"providers":         providers,
		"event_types":       eventTypes,
		"account_slugs":     accountSlugs,
		"statuses":          []string{"received", "enqueued", "processed", "failed", "dead", "rejected"},
		"delivery_statuses": []string{"pending", "delivered", "failed", "skipped"},
	})
}

func (s *Server) handleGetEvent(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}

	var (
		direction, source, prov, slug, extID, evTypeRaw, evType, status, delivStatus string
		payloadRaw, headersRaw, historyRaw                                           []byte
		delivAttempts                                                                int
		lastErr, respBody, deliveryURL                                               string
		respCode                                                                     *int
		receivedAt                                                                   time.Time
		deliveredAt, nextDeliveryAt                                                  *time.Time
	)
	err = s.pool.QueryRow(r.Context(), `
		SELECT e.direction, e.source, e.provider, e.account_slug, e.external_id, e.event_type_raw, e.event_type,
		       e.payload_raw, e.headers_raw, e.status, e.delivery_status, e.delivery_attempts,
		       e.delivery_last_error, e.delivery_response_code, e.delivery_response_body,
		       e.delivery_history, e.received_at, e.delivered_at, e.next_delivery_at,
		       COALESCE(NULLIF(pa.delivery_url, ''), COALESCE(pr.delivery_url, ''))
		FROM events e
		LEFT JOIN provider_accounts pa ON pa.id = e.provider_account_id
		LEFT JOIN projects pr ON pr.id = COALESCE(pa.project_id, e.project_id)
		WHERE e.id = $1 AND e.org_id = $2
	`, id, p.OrgID).Scan(
		&direction, &source, &prov, &slug, &extID, &evTypeRaw, &evType,
		&payloadRaw, &headersRaw, &status, &delivStatus, &delivAttempts,
		&lastErr, &respCode, &respBody,
		&historyRaw, &receivedAt, &deliveredAt, &nextDeliveryAt,
		&deliveryURL,
	)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "event not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load event")
		return
	}

	var payload, headers any
	var history []any
	_ = json.Unmarshal(payloadRaw, &payload)
	_ = json.Unmarshal(headersRaw, &headers)
	_ = json.Unmarshal(historyRaw, &history)
	if history == nil {
		history = []any{}
	}
	displayType := evType
	if displayType == "" {
		displayType = evTypeRaw
	}

	destDeliveries := make([]map[string]any, 0)
	if dRows, derr := s.pool.Query(r.Context(), `
		SELECT ed.id, ed.destination_id, d.name, d.destination_type,
		       ed.status, ed.attempts, ed.last_error, ed.response_code, ed.response_body,
		       ed.history, ed.next_attempt_at, ed.delivered_at, ed.created_at
		FROM event_deliveries ed
		JOIN destinations d ON d.id = ed.destination_id
		WHERE ed.event_id = $1 AND ed.org_id = $2
		ORDER BY ed.created_at ASC
	`, id, p.OrgID); derr == nil {
		for dRows.Next() {
			var (
				did, destID                                       uuid.UUID
				destName, destType, dStatus, dLastErr, dRespBody  string
				dAttempts                                         int
				dRespCode                                         *int
				dHistRaw                                          []byte
				dNextAt, dDelivAt                                 *time.Time
				dCreatedAt                                        time.Time
			)
			if dRows.Scan(
				&did, &destID, &destName, &destType,
				&dStatus, &dAttempts, &dLastErr, &dRespCode, &dRespBody,
				&dHistRaw, &dNextAt, &dDelivAt, &dCreatedAt,
			) == nil {
				var dHist []any
				_ = json.Unmarshal(dHistRaw, &dHist)
				if dHist == nil {
					dHist = []any{}
				}
				destDeliveries = append(destDeliveries, map[string]any{
					"id":               did,
					"destination_id":   destID,
					"destination_name": destName,
					"destination_type": destType,
					"status":           dStatus,
					"attempts":         dAttempts,
					"last_error":       dLastErr,
					"response_code":    dRespCode,
					"response_body":    dRespBody,
					"history":          dHist,
					"next_attempt_at":  dNextAt,
					"delivered_at":     dDelivAt,
					"created_at":       dCreatedAt,
				})
			}
		}
		dRows.Close()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":                     id,
		"direction":              direction,
		"source":                 source,
		"external_id":            extID,
		"provider":               prov,
		"account_slug":           slug,
		"event_type":             displayType,
		"event_type_raw":         evTypeRaw,
		"received_at":            receivedAt,
		"headers":                headers,
		"payload":                payload,
		"status":                 delivStatus,
		"ingest_status":          status,
		"delivery_status":        delivStatus,
		"delivery_attempts":      delivAttempts,
		"delivered_at":           deliveredAt,
		"next_delivery_at":       nextDeliveryAt,
		"last_error":             lastErr,
		"delivery_url":           deliveryURL,
		"delivery_response_code": respCode,
		"delivery_response_body": respBody,
		"delivery_history":       history,
		"destination_deliveries": destDeliveries,
	})
}

func (s *Server) handleReplayDestinationDelivery(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	eventID, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	deliveryID, err := parseUUIDParam(r, "delivery_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid delivery id")
		return
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE event_deliveries
		SET status = 'pending',
		    attempts = 0,
		    last_error = '',
		    next_attempt_at = NOW(),
		    locked_until = NULL,
		    updated_at = NOW()
		WHERE id = $1 AND event_id = $2 AND org_id = $3
	`, deliveryID, eventID, p.OrgID)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "destination delivery not found")
		return
	}
	if s.worker != nil {
		s.worker.Notify()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "queued", "delivery_id": deliveryID})
}

func (s *Server) handleReplayEvent(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	var direction string
	if err := s.pool.QueryRow(r.Context(), `SELECT direction FROM events WHERE id = $1 AND org_id = $2`, id, p.OrgID).Scan(&direction); err != nil {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}

	if direction == "outbound" {
		_, err = s.pool.Exec(r.Context(), `
			UPDATE event_deliveries
			SET status = 'pending',
			    attempts = 0,
			    last_error = '',
			    next_attempt_at = NOW(),
			    locked_until = NULL,
			    updated_at = NOW()
			WHERE event_id = $1 AND org_id = $2
		`, id, p.OrgID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to replay outbound deliveries")
			return
		}
	} else {
		tag, err := s.pool.Exec(r.Context(), `
			UPDATE events
			SET delivery_status = 'pending',
			    delivery_attempts = 0,
			    delivery_last_error = '',
			    next_delivery_at = NOW(),
			    delivery_locked_until = NULL,
			    updated_at = NOW()
			WHERE id = $1 AND org_id = $2
		`, id, p.OrgID)
		if err != nil || tag.RowsAffected() == 0 {
			writeError(w, http.StatusNotFound, "event not found")
			return
		}
	}
	if s.worker != nil {
		s.worker.Notify()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "queued", "event_id": id})
}

func (s *Server) handleReplayFailedEvents(w http.ResponseWriter, r *http.Request) {
	p := mustPrincipal(r)
	if !p.HasScope("write") {
		writeError(w, http.StatusForbidden, "write scope required")
		return
	}
	var body struct {
		Provider string `json:"provider"`
	}
	_ = decodeJSON(r, "", &body)

	query := `
		UPDATE events
		SET delivery_status = 'pending',
		    delivery_attempts = 0,
		    delivery_last_error = '',
		    next_delivery_at = NOW(),
		    delivery_locked_until = NULL,
		    updated_at = NOW()
		WHERE org_id = $1 AND delivery_status = 'failed'
	`
	args := []any{p.OrgID}
	if prov := strings.ToLower(strings.TrimSpace(body.Provider)); prov != "" {
		query += ` AND provider = $2`
		args = append(args, prov)
	}

	tag, err := s.pool.Exec(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to replay events")
		return
	}
	if tag.RowsAffected() > 0 && s.worker != nil {
		s.worker.Notify()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "queued",
		"replayed": tag.RowsAffected(),
	})
}
