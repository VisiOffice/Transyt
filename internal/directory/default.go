package directory

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// DefaultDirectory is the single-organisation directory used by self-hosted deployments.
type DefaultDirectory struct {
	orgID   uuid.UUID
	orgName string
	orgSlug string
}

// NewDefaultDirectory creates a single built-in organisation directory.
func NewDefaultDirectory(orgID uuid.UUID, orgName string) *DefaultDirectory {
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(orgName), " ", "-"))
	if slug == "" {
		slug = "default"
	}
	return &DefaultDirectory{
		orgID:   orgID,
		orgName: orgName,
		orgSlug: slug,
	}
}

func (d *DefaultDirectory) Name() string          { return "default" }
func (d *DefaultDirectory) SupportsInvites() bool { return false }

func (d *DefaultDirectory) ListUserOrgs(_ context.Context, _ string) ([]Membership, error) {
	return []Membership{{
		OrgID:      d.orgID,
		Name:       d.orgName,
		Slug:       d.orgSlug,
		Role:       "owner",
		AppEnabled: true,
	}}, nil
}

func (d *DefaultDirectory) GetUserOrg(_ context.Context, _ string, orgID uuid.UUID) (*Membership, error) {
	if orgID != uuid.Nil && orgID != d.orgID {
		return nil, ErrOrgAccessDenied
	}
	return &Membership{
		OrgID:      d.orgID,
		Name:       d.orgName,
		Slug:       d.orgSlug,
		Role:       "owner",
		AppEnabled: true,
	}, nil
}

func (d *DefaultDirectory) ListOrgMembers(_ context.Context, _ uuid.UUID) ([]Member, error) {
	return []Member{}, nil
}

func (d *DefaultDirectory) InviteMember(_ context.Context, _ InviteRequest) error {
	return ErrInvitesUnsupported
}

func (d *DefaultDirectory) VerifyWebhook(_ string, _ []byte, _ time.Time) (*MembershipEvent, error) {
	return nil, ErrWebhookUnsupported
}

func (d *DefaultDirectory) InvalidateSub(_ string)       {}
func (d *DefaultDirectory) InvalidateOrg(_ uuid.UUID)    {}
