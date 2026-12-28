package directory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/VisiOffice/Transyt/internal/crypto"
)

const (
	visiCacheTTL              = 60 * time.Second
	visiWebhookToleranceSecs  = 300.0
)

// VisiDirectory integrates with Visi Accounts' trusted-app organisation directory,
// invitation endpoint, and signed membership webhooks.
// It is only active when ORG_DIRECTORY_MODE=visi.
type VisiDirectory struct {
	baseURL       string
	clientID      string
	clientSecret  string
	webhookSecret string
	httpClient    *http.Client

	mu    sync.RWMutex
	cache map[string]cachedMemberships
}

type cachedMemberships struct {
	items     []Membership
	expiresAt time.Time
}

// NewVisiDirectory creates a Visi Accounts organisation directory client.
func NewVisiDirectory(baseURL, clientID, clientSecret, webhookSecret string, httpClient *http.Client) *VisiDirectory {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &VisiDirectory{
		baseURL:       strings.TrimRight(baseURL, "/"),
		clientID:      clientID,
		clientSecret:  clientSecret,
		webhookSecret: webhookSecret,
		httpClient:    httpClient,
		cache:         make(map[string]cachedMemberships),
	}
}

func (v *VisiDirectory) Name() string          { return "visi" }
func (v *VisiDirectory) SupportsInvites() bool { return true }

// ListUserOrgs queries GET /api/apps/organisations?sub=<sub> using HTTP Basic client credentials.
func (v *VisiDirectory) ListUserOrgs(ctx context.Context, sub string) ([]Membership, error) {
	v.mu.RLock()
	if entry, ok := v.cache[sub]; ok && time.Now().Before(entry.expiresAt) {
		items := append([]Membership(nil), entry.items...)
		v.mu.RUnlock()
		return items, nil
	}
	v.mu.RUnlock()

	items, err := v.fetchOrgs(ctx, sub, uuid.Nil)
	if err != nil {
		return nil, err
	}

	v.mu.Lock()
	v.cache[sub] = cachedMemberships{
		items:     items,
		expiresAt: time.Now().Add(visiCacheTTL),
	}
	v.mu.Unlock()
	return append([]Membership(nil), items...), nil
}

// GetUserOrg checks membership and entitlement for a specific organisation.
func (v *VisiDirectory) GetUserOrg(ctx context.Context, sub string, orgID uuid.UUID) (*Membership, error) {
	orgs, err := v.ListUserOrgs(ctx, sub)
	if err == nil {
		for i := range orgs {
			if orgs[i].OrgID == orgID {
				m := orgs[i]
				return &m, nil
			}
		}
	}

	// Fallback to targeted lookup in case the user has >20 orgs or cache is cold.
	direct, err := v.fetchOrgs(ctx, sub, orgID)
	if err != nil {
		return nil, err
	}
	for i := range direct {
		if direct[i].OrgID == orgID {
			m := direct[i]
			return &m, nil
		}
	}
	return nil, ErrOrgAccessDenied
}

func (v *VisiDirectory) fetchOrgs(ctx context.Context, sub string, orgID uuid.UUID) ([]Membership, error) {
	q := url.Values{}
	q.Set("sub", sub)
	if orgID != uuid.Nil {
		q.Set("organisation_id", orgID.String())
	}
	endpoint := fmt.Sprintf("%s/api/apps/organisations?%s", v.baseURL, q.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(v.clientID, v.clientSecret)
	req.Header.Set("Accept", "application/json")

	resp, err := v.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query visi accounts organisations: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("visi accounts organisations returned http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return parseVisiOrganisations(body)
}

type visiOrgWire struct {
	ID             string `json:"id"`
	OrganisationID string `json:"organisation_id"`
	Name           string `json:"name"`
	Slug           string `json:"slug"`
	Role           string `json:"role"`
	Entitled       *bool  `json:"entitled"`
	AppEnabled     *bool  `json:"app_enabled"`
	Enabled        *bool  `json:"enabled"`
}

func parseVisiOrganisations(body []byte) ([]Membership, error) {
	var rawList []visiOrgWire
	if err := json.Unmarshal(body, &rawList); err != nil {
		var wrapped struct {
			Organisations []visiOrgWire `json:"organisations"`
			Organizations []visiOrgWire `json:"organizations"`
			Data          []visiOrgWire `json:"data"`
		}
		if err2 := json.Unmarshal(body, &wrapped); err2 != nil {
			return nil, fmt.Errorf("parse visi accounts organisations: %w", err)
		}
		switch {
		case len(wrapped.Organisations) > 0:
			rawList = wrapped.Organisations
		case len(wrapped.Organizations) > 0:
			rawList = wrapped.Organizations
		default:
			rawList = wrapped.Data
		}
	}

	out := make([]Membership, 0, len(rawList))
	for _, w := range rawList {
		idStr := w.ID
		if idStr == "" {
			idStr = w.OrganisationID
		}
		orgID, err := uuid.Parse(idStr)
		if err != nil {
			continue
		}
		enabled := true
		switch {
		case w.Entitled != nil:
			enabled = *w.Entitled
		case w.AppEnabled != nil:
			enabled = *w.AppEnabled
		case w.Enabled != nil:
			enabled = *w.Enabled
		}
		role := w.Role
		if role == "" {
			role = "member"
		}
		out = append(out, Membership{
			OrgID:      orgID,
			Name:       w.Name,
			Slug:       w.Slug,
			Role:       role,
			AppEnabled: enabled,
		})
	}
	return out, nil
}

// ListOrgMembers queries GET /api/apps/organisations/{org_id}/members using HTTP Basic.
func (v *VisiDirectory) ListOrgMembers(ctx context.Context, orgID uuid.UUID) ([]Member, error) {
	endpoint := fmt.Sprintf("%s/api/apps/organisations/%s/members", v.baseURL, orgID.String())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(v.clientID, v.clientSecret)
	req.Header.Set("Accept", "application/json")

	resp, err := v.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query visi accounts organisation members: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("visi accounts members returned http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var wrapped struct {
		Members []Member `json:"members"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		var bare []Member
		if err2 := json.Unmarshal(body, &bare); err2 != nil {
			return nil, fmt.Errorf("parse visi accounts members: %w", err)
		}
		return bare, nil
	}
	if wrapped.Members == nil {
		return []Member{}, nil
	}
	return wrapped.Members, nil
}

// InviteMember delegates team invitations to Accounts via POST /api/apps/organisation-invitations.
func (v *VisiDirectory) InviteMember(ctx context.Context, req InviteRequest) error {
	payload := map[string]any{
		"organisation_id": req.OrgID.String(),
		"inviter_sub":     req.InviterSub,
		"email":           req.Email,
		"open_url":        req.OpenURL,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/api/apps/organisation-invitations", v.baseURL)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.SetBasicAuth(v.clientID, v.clientSecret)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := v.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("invite via visi accounts: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("visi accounts invitation returned http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

// VerifyWebhook validates the Visi-Webhook-Signature header (HMAC-SHA256 over "<timestamp>.<body>", ±5m)
// and parses the membership event payload.
func (v *VisiDirectory) VerifyWebhook(sigHeader string, body []byte, now time.Time) (*MembershipEvent, error) {
	if v.webhookSecret == "" {
		return nil, fmt.Errorf("%w: membership webhook secret not configured", ErrInvalidWebhookSig)
	}
	tsStr, sigs := parseVisiSignatureHeader(sigHeader)
	if tsStr == "" || len(sigs) == 0 {
		return nil, ErrInvalidWebhookSig
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return nil, ErrInvalidWebhookSig
	}
	if math.Abs(float64(now.Unix()-ts)) > visiWebhookToleranceSecs {
		return nil, fmt.Errorf("%w: timestamp outside tolerance", ErrInvalidWebhookSig)
	}

	expected := crypto.SignTimestampPayload(v.webhookSecret, tsStr, body)
	matched := false
	for _, s := range sigs {
		if crypto.ConstantTimeEqual(expected, strings.ToLower(s)) {
			matched = true
			break
		}
	}
	if !matched {
		return nil, ErrInvalidWebhookSig
	}

	var wire struct {
		ID             string `json:"id"`
		EventID        string `json:"event_id"`
		Type           string `json:"type"`
		EventType      string `json:"event_type"`
		OrganisationID string `json:"organisation_id"`
		OrganizationID string `json:"organization_id"`
		Sub            string `json:"sub"`
		UserSub        string `json:"user_sub"`
		Role           string `json:"role"`
		Data           struct {
			OrganisationID string `json:"organisation_id"`
			OrganizationID string `json:"organization_id"`
			Sub            string `json:"sub"`
			UserSub        string `json:"user_sub"`
			Role           string `json:"role"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, fmt.Errorf("parse membership webhook json: %w", err)
	}

	evID := firstNonEmpty(wire.ID, wire.EventID)
	evType := firstNonEmpty(wire.Type, wire.EventType)
	orgIDStr := firstNonEmpty(wire.OrganisationID, wire.OrganizationID, wire.Data.OrganisationID, wire.Data.OrganizationID)
	sub := firstNonEmpty(wire.Sub, wire.UserSub, wire.Data.Sub, wire.Data.UserSub)
	role := firstNonEmpty(wire.Role, wire.Data.Role)

	if evID == "" || evType == "" {
		return nil, fmt.Errorf("membership webhook missing id or type")
	}
	var orgID uuid.UUID
	if orgIDStr != "" {
		orgID, err = uuid.Parse(orgIDStr)
		if err != nil {
			return nil, fmt.Errorf("invalid organisation_id %q: %w", orgIDStr, err)
		}
	}

	return &MembershipEvent{
		EventID:   evID,
		EventType: evType,
		OrgID:     orgID,
		Sub:       sub,
		Role:      role,
	}, nil
}

// parseVisiSignatureHeader supports "t=<ts>,v1=<sig>" (and "s=<sig>" or "<ts>.<sig>").
func parseVisiSignatureHeader(header string) (string, []string) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", nil
	}
	if strings.Contains(header, "=") {
		var ts string
		var sigs []string
		for _, part := range strings.Split(header, ",") {
			k, val, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			val = strings.TrimSpace(val)
			switch k {
			case "t", "timestamp":
				ts = val
			case "v1", "s", "sig", "signature":
				sigs = append(sigs, val)
			}
		}
		return ts, sigs
	}
	if ts, sig, ok := strings.Cut(header, "."); ok {
		return strings.TrimSpace(ts), []string{strings.TrimSpace(sig)}
	}
	return "", nil
}

func (v *VisiDirectory) InvalidateSub(sub string) {
	v.mu.Lock()
	delete(v.cache, sub)
	v.mu.Unlock()
}

func (v *VisiDirectory) InvalidateOrg(orgID uuid.UUID) {
	v.mu.Lock()
	for sub, entry := range v.cache {
		for _, m := range entry.items {
			if m.OrgID == orgID {
				delete(v.cache, sub)
				break
			}
		}
	}
	v.mu.Unlock()
}

func firstNonEmpty(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
