// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/auth"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

// userScope is what one caller may do with login accounts. An account is
// shared by every tenant that lists it, so seeing it takes one common tenant
// while changing it takes administering all of them.
type userScope struct {
	all    bool            // gateway operator: every account
	selfID string          // the caller's own account
	see    map[string]bool // tenants whose people the caller may read
	manage map[string]int  // tenants the caller administers, with their rank there
	rows   []tenant.Public // every tenant with its members
}

// userScopeFor reads the stored tenant registry, so that a change saved by
// another gateway process counts. It fails when that read fails.
func userScopeFor(r *http.Request) (userScope, error) {
	reg := tenant.DefaultRegistry()
	if err := reg.Reload(); err != nil {
		return userScope{}, err
	}
	s := newUserScope(reg)
	who, signedIn := auth.IdentityFrom(r.Context())
	key, issued := auth.GrantFrom(r.Context())
	switch {
	case signedIn && !who.IsOwner():
		s.signIn(who)
	case !signedIn && issued && key.KeyTenant() != tenant.Default:
		rank := roleRank(roleMember)
		if key.Has("admin") {
			rank = roleRank(roleAdmin)
		}
		if reg.Writable(key.KeyTenant()) {
			s.grant(key.KeyTenant(), rank)
		}
	case !signedIn && issued && !key.Has("admin") && r.Method != http.MethodGet && r.Method != http.MethodHead:
		// A key of the whole gateway without the admin scope reads accounts
		// but changes none: it could otherwise make itself an operator.
	default:
		s.all = true
	}
	return s, nil
}

func newUserScope(reg *tenant.Registry) userScope {
	s := userScope{see: map[string]bool{}, manage: map[string]int{}}
	for _, t := range reg.List("") {
		if row, err := reg.Get(t.ID); err == nil {
			s.rows = append(s.rows, row)
		}
	}
	return s
}

// signIn gives a tenant user the reach of their memberships.
func (s *userScope) signIn(who auth.Identity) {
	s.selfID = who.UserID
	for _, row := range s.rows {
		if row.Status == tenant.StatusActive {
			s.grant(row.ID, roleRank(rosterRole(row, who.Email, who.UserID)))
		}
	}
}

func (s userScope) grant(tenantID string, rank int) {
	if rank > 0 {
		s.see[tenantID] = true
	}
	if rank >= roleRank(roleAdmin) {
		s.manage[tenantID] = rank
	}
}

func (s userScope) canSee(u *store.AuthUser) bool {
	if s.all || (s.selfID != "" && s.selfID == u.ID) {
		return true
	}
	for _, row := range s.rows {
		if s.see[row.ID] && rosterRole(row, u.Email, u.ID) != "" {
			return true
		}
	}
	return false
}

// canManage reports whether the caller may change or delete the account: they
// administer every tenant that lists it, deactivated ones included, and hold
// at least its role in each.
func (s userScope) canManage(u *store.AuthUser) bool {
	if s.all {
		return true
	}
	listed := false
	for _, row := range s.rows {
		role := rosterRole(row, u.Email, u.ID)
		if role == "" {
			continue
		}
		listed = true
		if rank, ok := s.manage[row.ID]; !ok || roleRank(role) > rank {
			return false
		}
	}
	return listed
}

// addressTaken reports an address the caller may not give to an account. A
// tenant's member list grants access by address, so an address another tenant
// lists, or one the caller's tenant lists with a role above their own, would
// hand that access over.
func (s userScope) addressTaken(email string) bool {
	if operatorLoginName(email) {
		return true
	}
	if s.all {
		return false
	}
	for _, row := range s.rows {
		role := rosterRole(row, email, "")
		if role == "" {
			continue
		}
		if rank, ok := s.manage[row.ID]; !ok || roleRank(role) > rank {
			return true
		}
	}
	return false
}

// mayList reports whether the caller may put a person on a member list. Being
// listed decides where someone signs in and who controls their account, so a
// person who has an account must already be the caller's to manage.
func (s userScope) mayList(users store.AuthUserStore, subject string) bool {
	if s.all {
		return true
	}
	subject = strings.TrimSpace(subject)
	if users != nil {
		u, err := users.GetAuthUserByEmail(strings.ToLower(subject))
		if err != nil {
			u, err = users.GetAuthUser(subject)
		}
		if err == nil && u != nil {
			return s.canManage(u)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false
		}
	}
	return !s.addressTaken(strings.ToLower(subject))
}

// validAddress reports a plain email address, not a user id or a display form.
func validAddress(email string) bool {
	a, err := mail.ParseAddress(email)
	return err == nil && a.Name == "" && a.Address == email
}

func writeEmailTaken(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]string{"code": "ALREADY_EXISTS", "error": "email already exists"})
}

func writeTenantsUnavailable(w http.ResponseWriter) {
	writeErr(w, http.StatusServiceUnavailable, "tenant registry unavailable")
}
