package directory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvitesUnsupported  = errors.New("organisation invitations are not supported by the active directory")
	ErrWebhookUnsupported  = errors.New("membership webhooks are not supported by the active directory")
	ErrInvalidWebhookSig   = errors.New("invalid membership webhook signature")
	ErrOrgAccessDenied     = errors.New("user does not have access to this organisation")
)

// Membership represents a user's membership, role, and app entitlement in an organisation.
type Membership struct {
	OrgID      uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Role       string    `json:"role"`
	AppEnabled bool      `json:"app_enabled"`
}

// Member represents an existing person in an organisation from the directory.
type Member struct {
	Sub      string `json:"sub"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	JoinedAt string `json:"joined_at,omitempty"`
}

// InviteRequest asks the organisation directory to invite a person to an organisation.
type InviteRequest struct {
	OrgID      uuid.UUID
	InviterSub string
	Email      string
	OpenURL    string
}

// MembershipEvent represents a signed membership or app-entitlement webhook from a directory.
type MembershipEvent struct {
	EventID   string    `json:"id"`
	EventType string    `json:"type"`
	OrgID     uuid.UUID `json:"organisation_id"`
	Sub       string    `json:"sub"`
	Role      string    `json:"role"`
}

// OrganisationDirectory resolves which organisations a signed-in user belongs to,
// checks app entitlements, handles membership webhooks, and optionally delegates invitations.
type OrganisationDirectory interface {
	Name() string
	SupportsInvites() bool
	ListUserOrgs(ctx context.Context, sub string) ([]Membership, error)
	GetUserOrg(ctx context.Context, sub string, orgID uuid.UUID) (*Membership, error)
	ListOrgMembers(ctx context.Context, orgID uuid.UUID) ([]Member, error)
	InviteMember(ctx context.Context, req InviteRequest) error
	VerifyWebhook(sigHeader string, body []byte, now time.Time) (*MembershipEvent, error)
	InvalidateSub(sub string)
	InvalidateOrg(orgID uuid.UUID)
}
