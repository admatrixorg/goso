// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"strings"

	"github.com/mqglobal/goso/gateway/internal/auth"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

// SessionIdentity resolves a session token into the user as they are now, not
// as they were at sign-in. A session ends as soon as its account is suspended
// or deleted, its tenant is deactivated, or the tenant no longer lists the
// user; a changed role applies to the next request. A failed read refuses the
// session.
func SessionIdentity(st store.StoreIface, token string) (auth.Identity, bool) {
	token = strings.TrimSpace(token)
	sessions := store.AuthSessions(st)
	if token == "" || sessions == nil {
		return auth.Identity{}, false
	}
	sess, err := sessions.LookupAuthSession(token)
	if err != nil || sess == nil {
		return auth.Identity{}, false
	}
	if operatorSession(sess) {
		return auth.Identity{
			UserID: sess.UserID, Email: sess.Email, TenantID: sess.TenantID,
			Role: tenant.RoleOwner, Owner: true,
		}, true
	}
	users := store.AuthUsers(st)
	if users == nil {
		return auth.Identity{}, false
	}
	u, err := users.GetAuthUser(sess.UserID)
	if err != nil || u == nil || u.Status != store.AuthUserActive {
		return auth.Identity{}, false
	}
	row, err := tenant.DefaultRegistry().Fresh(sess.TenantID)
	if err != nil || row.Status != tenant.StatusActive {
		return auth.Identity{}, false
	}
	role := rosterRole(row, u.Email, u.ID)
	if role == "" {
		return auth.Identity{}, false
	}
	return auth.Identity{
		UserID: u.ID, Email: u.Email, TenantID: sess.TenantID, Role: role,
		Owner: role == tenant.RoleOwner && tenant.IsSystem(sess.TenantID),
	}, true
}

// operatorSession reports a session of an account configured through the
// environment. Those accounts have no row in the store, so the configuration
// is what keeps the session valid.
func operatorSession(sess *store.AuthSession) bool {
	if sess.Role != tenant.RoleOwner || !tenant.IsSystem(sess.TenantID) {
		return false
	}
	for _, acc := range configuredLoginAccounts() {
		if strings.TrimSpace(acc.id) == sess.UserID && acc.email == sess.Email {
			return true
		}
	}
	return false
}

// memberIs reports the membership row of a user, by email or by user id.
func memberIs(m tenant.Member, email, userID string) bool {
	return (email != "" && tenant.SameSubject(m.Subject, email)) || (userID != "" && m.Subject == userID)
}

// rosterRole is the highest role a tenant's member list gives a user, or ""
// when the list has neither their email nor their id.
func rosterRole(row tenant.Public, email, userID string) string {
	best := ""
	for _, m := range row.Members {
		if memberIs(m, email, userID) && roleRank(m.Role) > roleRank(best) {
			best = m.Role
		}
	}
	return best
}
