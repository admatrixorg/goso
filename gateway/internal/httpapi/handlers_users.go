package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

type gosoUserRec struct {
	Slug        string `json:"slug"`
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Email       string `json:"email"`
	Status      string `json:"status"`
}

var (
	gosoUsersOnce sync.Once
	gosoUsers     []gosoUserRec
)

func loadGosoUsers() []gosoUserRec {
	gosoUsersOnce.Do(func() {
		paths := []string{
			strings.TrimSpace(os.Getenv("GOSO_USERS_FILE")),
			"/data/goso_users.json",
			"/opt/omni/goso-full-deploy/goso_users.json",
		}
		for _, p := range paths {
			if p == "" {
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var recs []gosoUserRec
			if json.Unmarshal(raw, &recs) == nil && len(recs) > 0 {
				gosoUsers = recs
				return
			}
		}
	})
	return gosoUsers
}

func gosoUserLookup(userID, tenantID string) gosoUserRec {
	userID = strings.TrimSpace(userID)
	var fallback gosoUserRec
	for _, u := range loadGosoUsers() {
		if u.UserID != userID {
			continue
		}
		if tenantID == "" || u.Slug == tenantID {
			return u
		}
		if fallback.UserID == "" {
			fallback = u
		}
	}
	return fallback
}

func gosoUserDisplay(userID, tenantID string) string {
	u := gosoUserLookup(userID, tenantID)
	if n := strings.TrimSpace(u.DisplayName); n != "" {
		return n
	}
	if e := strings.TrimSpace(u.Email); e != "" {
		return e
	}
	return ""
}

// registerUserDirectoryRoutes serves GET|POST /api/users (alias /v1/users),
// GET|PATCH|DELETE /api/users/{id} and GET /api/tenant-users.
func registerUserDirectoryRoutes(mux *http.ServeMux, st store.StoreIface) {
	aliasAPI(mux, "GET /api/users", handleListDirectoryUsers(st))
	aliasAPI(mux, "POST /api/users", handleCreateDirectoryUser(st))
	aliasAPI(mux, "GET /api/users/{id}", handleGetDirectoryUser(st))
	aliasAPI(mux, "PATCH /api/users/{id}", handlePatchDirectoryUser(st))
	aliasAPI(mux, "DELETE /api/users/{id}", handleDeleteDirectoryUser(st))
	mux.HandleFunc("GET /v1/tenant-users", handleGoClawTenantUsers(st))
}

func userPublicView(u *store.AuthUser) map[string]any {
	out := map[string]any{
		"id":           u.ID,
		"user_id":      u.ID,
		"email":        u.Email,
		"display_name": u.DisplayName,
		"status":       u.Status,
		"created_at":   formatUserTime(u.CreatedAt),
		"updated_at":   formatUserTime(u.UpdatedAt),
	}
	return out
}

func formatUserTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func directoryMembership(u *store.AuthUser, slug string) map[string]any {
	label := u.DisplayName
	if strings.TrimSpace(label) == "" {
		label = u.Email
	}
	return map[string]any{"tenant_id": slug, "role": "member", "display_name": label}
}

func handleListDirectoryUsers(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tid := strings.TrimSpace(r.URL.Query().Get("tenant_id"))
		users := store.AuthUsers(st)
		if users == nil {
			writeJSON(w, http.StatusOK, map[string]any{"users": []any{}})
			return
		}
		list := users.ListAuthUsers()
		scope, err := userScopeFor(r)
		if err != nil {
			writeTenantsUnavailable(w)
			return
		}
		if !scope.all && tid != "" && !scope.see[tid] {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		out := []map[string]any{}
		for _, u := range list {
			view := userPublicView(u)
			memberships := []map[string]any{}
			for _, row := range scope.rows {
				if (tid != "" && row.ID != tid) || (!scope.all && !scope.see[row.ID]) {
					continue
				}
				if role := rosterRole(row, u.Email, u.ID); role != "" {
					memberships = append(memberships, map[string]any{
						"tenant_id": row.ID, "role": role,
						"display_name": firstNonEmpty(u.DisplayName, u.Email),
					})
				}
			}
			if len(memberships) == 0 && scope.all {
				// Directory rows carry display names for members that were
				// imported without an account (see goso_users.json).
				for _, rec := range loadGosoUsers() {
					if rec.Email != "" && tenant.SameSubject(rec.Email, u.Email) && (tid == "" || rec.Slug == tid) {
						memberships = append(memberships, map[string]any{
							"tenant_id": rec.Slug, "role": rec.Role,
							"display_name": firstNonEmpty(rec.DisplayName, u.DisplayName, u.Email),
						})
					}
				}
			}
			if len(memberships) == 0 && (tid != "" || !scope.all) {
				continue
			}
			view["memberships"] = memberships
			out = append(out, view)
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": out})
	}
}

func handleGetDirectoryUser(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		users := store.AuthUsers(st)
		if users == nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		scope, err := userScopeFor(r)
		if err != nil {
			writeTenantsUnavailable(w)
			return
		}
		u, err := users.GetAuthUser(r.PathValue("id"))
		if err != nil || !scope.canSee(u) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		writeJSON(w, http.StatusOK, userPublicView(u))
	}
}

type createUserBody struct {
	Email       string `json:"email"`
	TenantID    string `json:"tenant_id"`
	Role        string `json:"role"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

func handleCreateDirectoryUser(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		users := store.AuthUsers(st)
		if users == nil {
			writeErr(w, http.StatusNotImplemented, "user store unavailable")
			return
		}
		var body createUserBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		email := strings.ToLower(strings.TrimSpace(body.Email))
		if email == "" {
			writeErr(w, http.StatusBadRequest, "email is required")
			return
		}
		tid := strings.TrimSpace(body.TenantID)
		role := strings.ToLower(strings.TrimSpace(body.Role))
		if role == "" {
			role = tenant.RoleMember
		}
		if role == "operator" {
			role = tenant.RoleAdmin
		}
		scope, err := userScopeFor(r)
		if err != nil {
			writeTenantsUnavailable(w)
			return
		}
		if !scope.all {
			switch rank, ok := scope.manage[tid]; {
			case tid == "":
				writeErr(w, http.StatusBadRequest, "tenant_id is required")
				return
			case !ok:
				writeErr(w, http.StatusForbidden, "you do not administer this tenant")
				return
			case roleRank(role) == 0:
				writeErr(w, http.StatusBadRequest, "invalid role")
				return
			case roleRank(role) > rank:
				writeErr(w, http.StatusForbidden, "cannot grant a role above your own")
				return
			case !validAddress(email):
				writeErr(w, http.StatusBadRequest, "invalid email")
				return
			}
		}
		if scope.addressTaken(email) {
			writeEmailTaken(w)
			return
		}
		password := body.Password
		generated := false
		if len(password) < 8 {
			if password != "" {
				writeErr(w, http.StatusBadRequest, "password must be at least 8 characters")
				return
			}
			var err error
			if password, err = randomPassword(); err != nil {
				writeErr(w, http.StatusInternalServerError, "password generation failed")
				return
			}
			generated = true
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "hash failed")
			return
		}
		u, err := users.CreateAuthUser(store.AuthUser{
			Email: email, PasswordHash: string(hash),
			DisplayName: strings.TrimSpace(body.DisplayName), Status: store.AuthUserActive,
		})
		if err != nil {
			if err == store.ErrAuthUserExists {
				writeEmailTaken(w)
				return
			}
			writeErr(w, http.StatusInternalServerError, "create failed")
			return
		}
		if tid != "" {
			if reg := tenant.DefaultRegistry(); reg != nil {
				if _, _, err := reg.AddMember(tid, u.Email, role); err != nil && err != tenant.ErrMemberExists && (err != tenant.ErrNotFound || !scope.all) {
					// Without its membership the account is of no use, and it
					// would block the next attempt with the same address.
					_ = users.DeleteAuthUser(u.ID)
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
			}
			if store.AuthUsers(st) != nil {
				if f, ok := st.(interface {
					PutImportSource(string, string, string, string) error
				}); ok && f != nil {
					_ = f.PutImportSource(tid, "auth_user", u.Email, u.ID)
				}
			}
		}
		resp := map[string]any{"user": userPublicView(u)}
		if generated {
			resp["one_time_password"] = password
		}
		writeJSON(w, http.StatusCreated, resp)
	}
}

func handlePatchDirectoryUser(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		users := store.AuthUsers(st)
		if users == nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		var body struct {
			DisplayName *string `json:"display_name"`
			Status      *string `json:"status"`
			Password    *string `json:"password"`
			Email       *string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		hash := ""
		if body.Password != nil && *body.Password != "" {
			if len(*body.Password) < 8 {
				writeErr(w, http.StatusBadRequest, "password must be at least 8 characters")
				return
			}
			h, herr := bcrypt.GenerateFromPassword([]byte(*body.Password), 12)
			if herr != nil {
				writeErr(w, http.StatusInternalServerError, "hash failed")
				return
			}
			hash = string(h)
		}
		// Hashing is slow, so the account and the caller's reach are read after
		// it: an older copy would undo a suspension made in the meantime.
		scope, err := userScopeFor(r)
		if err != nil {
			writeTenantsUnavailable(w)
			return
		}
		cur, err := users.GetAuthUser(r.PathValue("id"))
		if err != nil || !scope.canSee(cur) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if !scope.canManage(cur) && cur.ID != scope.selfID {
			writeErr(w, http.StatusForbidden, "this account also belongs to a tenant or role you do not administer")
			return
		}
		next := *cur
		if hash != "" {
			next.PasswordHash = hash
		}
		if body.DisplayName != nil {
			next.DisplayName = strings.TrimSpace(*body.DisplayName)
		}
		if body.Status != nil {
			next.Status = strings.ToLower(strings.TrimSpace(*body.Status))
		}
		if body.Email != nil && strings.TrimSpace(*body.Email) != "" {
			next.Email = strings.ToLower(strings.TrimSpace(*body.Email))
			if next.Email != strings.ToLower(cur.Email) {
				if !scope.all && !validAddress(next.Email) {
					writeErr(w, http.StatusBadRequest, "invalid email")
					return
				}
				if scope.addressTaken(next.Email) {
					writeEmailTaken(w)
					return
				}
			}
		}
		updated, err := users.UpdateAuthUser(next)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if updated.Email != cur.Email {
			// Member lists name people by email: without this the user would
			// lose every tenant along with the old address.
			if rerr := tenant.DefaultRegistry().RenameSubject(cur.Email, updated.Email); rerr != nil {
				_, _ = users.UpdateAuthUser(*cur)
				if errors.Is(rerr, tenant.ErrMemberExists) {
					writeEmailTaken(w)
					return
				}
				writeTenantErr(w, rerr)
				return
			}
		}
		writeJSON(w, http.StatusOK, userPublicView(updated))
	}
}

func handleDeleteDirectoryUser(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		users := store.AuthUsers(st)
		if users == nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		scope, err := userScopeFor(r)
		if err != nil {
			writeTenantsUnavailable(w)
			return
		}
		u, err := users.GetAuthUser(r.PathValue("id"))
		if err != nil || !scope.canSee(u) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if !scope.canManage(u) {
			writeErr(w, http.StatusForbidden, "this account also belongs to a tenant or role you do not administer")
			return
		}
		if sessions := store.AuthSessions(st); sessions != nil {
			if err := sessions.DeleteAuthSessionsForUser(u.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, "delete failed")
				return
			}
		}
		if err := users.DeleteAuthUser(u.ID); err != nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		// A deleted account must not stay on any tenant roster.
		reg := tenant.DefaultRegistry()
		for _, row := range scope.rows {
			for _, m := range row.Members {
				if memberIs(m, u.Email, u.ID) {
					_, _, _ = reg.RemoveMember(row.ID, m.ID, m.Subject)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func handleGoClawTenantUsers(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tid := requestTenant(r)
		reg := tenant.DefaultRegistry()
		users := store.AuthUsers(st)
		out := []map[string]any{}
		if reg != nil {
			row, err := reg.Fresh(tid)
			if err == nil {
				for _, m := range row.Members {
					label := ""
					if users != nil {
						if u, uerr := users.GetAuthUserByEmail(m.Subject); uerr == nil {
							label = firstNonEmpty(u.DisplayName, u.Email)
						}
					}
					if label == "" {
						label = firstNonEmpty(gosoUserDisplay(m.Subject, tid), m.Subject)
					}
					out = append(out, map[string]any{
						"id": m.Subject, "tenant_id": tid, "user_id": m.Subject,
						"display_name": label, "role": m.Role,
					})
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": out})
	}
}

// randomPassword returns a one-time password drawn from the system's secure
// random source.
func randomPassword() (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b), nil
}
