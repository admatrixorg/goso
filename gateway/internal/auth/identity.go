package auth

import (
	"context"
	"strings"
)

// Identity is the signed-in user a session token resolves to. TenantID is
// the tenant that user chose at login and Role is the role in that tenant.
// Owner marks a gateway operator, who may switch to another tenant through the
// tenant header. The role "owner" alone does not: it covers one tenant.
type Identity struct {
	UserID   string
	Email    string
	TenantID string
	Role     string
	Owner    bool
}

type identityKey struct{}

// WithIdentity stores the signed-in identity on ctx.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// IdentityFrom reads the signed-in identity, if any.
func IdentityFrom(ctx context.Context) (Identity, bool) {
	if ctx == nil {
		return Identity{}, false
	}
	id, ok := ctx.Value(identityKey{}).(Identity)
	if !ok {
		return Identity{}, false
	}
	id.TenantID = strings.TrimSpace(id.TenantID)
	return id, true
}

// IsOwner reports a gateway operator, who may read and change every tenant.
func (i Identity) IsOwner() bool {
	return i.Owner
}

// SessionGate resolves a session token into an Identity.
type SessionGate interface {
	Accept(token string) (Identity, bool)
}
