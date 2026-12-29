package httpapi

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/mqglobal/goso/gateway/internal/security"
	"github.com/mqglobal/goso/gateway/internal/store"
	"github.com/mqglobal/goso/gateway/internal/tenant"
)

const (
	loginLockThreshold = 6
	loginLockDuration  = 15 * time.Minute
	loginSessionTTL    = 7 * 24 * time.Hour
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginUser struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name,omitempty"`
}

type loginTenant struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name,omitempty"`
	Role string `json:"role"`
}

type loginResponse struct {
	AccessToken string      `json:"access_token"`
	TokenType   string      `json:"token_type"`
	ExpiresIn   int         `json:"expires_in"`
	User        loginUser   `json:"user"`
	Tenant      loginTenant `json:"tenant"`
}

type loginAccount struct {
	email string
	pass  string
	id    string
}

type loginFailState struct {
	count int
	until time.Time
}

var (
	loginFailMu sync.Mutex
	loginFails  = map[string]*loginFailState{}
)

func registerAuthLoginRoutes(mux *http.ServeMux, st store.StoreIface) {
	aliasAPI(mux, "POST /api/auth/login", handleAuthLogin(st))
}

func configuredLoginAccounts() []loginAccount {
	out := make([]loginAccount, 0, 4)
	add := func(email, pass, id string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email == "" || pass == "" {
			return
		}
		if id == "" {
			id = email
		}
		out = append(out, loginAccount{email: email, pass: pass, id: id})
	}
	add(os.Getenv("GOSO_LOGIN_EMAIL"), os.Getenv("GOSO_LOGIN_PASSWORD"), os.Getenv("GOSO_LOGIN_USER_ID"))
	add(os.Getenv("GOSO_LOGIN_EMAIL_2"), os.Getenv("GOSO_LOGIN_PASSWORD_2"), os.Getenv("GOSO_LOGIN_USER_ID_2"))
	add(os.Getenv("GOSO_LOGIN_EMAIL_3"), os.Getenv("GOSO_LOGIN_PASSWORD_3"), os.Getenv("GOSO_LOGIN_USER_ID_3"))
	return out
}

// loginTenantFor picks the active tenant a signed-in user works in: an owner
// membership first, then any membership. It reports false when the user
// belongs to no active tenant; the caller must then refuse the login.
func loginTenantFor(email, userID string) (loginTenant, bool) {
	reg := tenant.DefaultRegistry()
	if reg == nil {
		return loginTenant{}, false
	}
	var owned, listed *loginTenant
	for _, t := range reg.List("") {
		row, gerr := reg.Get(t.ID)
		if gerr != nil || row.Status != tenant.StatusActive {
			continue
		}
		role := rosterRole(row, email, userID)
		if role == "" {
			continue
		}
		candidate := loginTenant{ID: row.ID, Slug: row.ID, Name: row.Name, Role: role}
		switch {
		case role == tenant.RoleOwner && tenant.IsSystem(row.ID):
			// Owning a customer tenant as well must not take the gateway away.
			return candidate, true
		case role == tenant.RoleOwner && owned == nil:
			owned = &candidate
		case listed == nil:
			listed = &candidate
		}
	}
	if owned != nil {
		return *owned, true
	}
	if listed != nil {
		return *listed, true
	}
	return loginTenant{}, false
}

// operatorTenant is where accounts configured through the environment sign in.
// They run the gateway: no membership gives them that access or takes it away.
func operatorTenant() loginTenant {
	return loginTenant{ID: tenant.Operators, Slug: tenant.Operators, Name: "Master", Role: tenant.RoleOwner}
}

// matches reports a sign-in name of the account: its email, or the part of the
// email before the @.
func (a loginAccount) matches(name string) bool {
	return name == a.email || name == strings.Split(a.email, "@")[0]
}

// operatorLoginName reports a sign-in name that belongs to a configured
// account. No stored account may take one.
func operatorLoginName(name string) bool {
	for _, acc := range configuredLoginAccounts() {
		if acc.matches(name) {
			return true
		}
	}
	return false
}

// Login is rate limited per email+IP so password guessing cannot spin.
const (
	loginRateWindow = time.Minute
	loginRateMax    = 10
)

var (
	loginRateMu sync.Mutex
	loginRates  = map[string][]time.Time{}
)

func loginRateAllow(key string) bool {
	now := time.Now()
	loginRateMu.Lock()
	defer loginRateMu.Unlock()
	recent := loginRates[key][:0]
	for _, at := range loginRates[key] {
		if now.Sub(at) < loginRateWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) >= loginRateMax {
		loginRates[key] = recent
		return false
	}
	loginRates[key] = append(recent, now)
	return true
}

func loginClientIP(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); v != "" {
		if i := strings.Index(v, ","); i >= 0 {
			v = v[:i]
		}
		return strings.TrimSpace(v)
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}

// loginLockedByDB reports whether persisted failures keep the account locked.
func loginLockedByDB(u *store.AuthUser) bool {
	return u != nil && u.FailedCount >= loginLockThreshold && !u.UpdatedAt.IsZero() && time.Since(u.UpdatedAt) < loginLockDuration
}

// issueToken opens a session and returns its token. It reports false when the
// session cannot be written; the caller decides what that means.
func issueToken(st store.StoreIface, userID, email string, tn loginTenant) (string, bool) {
	sessions := store.AuthSessions(st)
	if sessions == nil {
		return "", false
	}
	token, _, err := sessions.CreateAuthSession(userID, email, tn.ID, tn.Role, loginSessionTTL)
	if err != nil || token == "" {
		log.Printf("goso login: session write failed")
		return "", false
	}
	return token, true
}

func handleAuthLogin(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req loginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "email and password required")
			return
		}
		email := strings.ToLower(strings.TrimSpace(req.Email))
		pass := req.Password
		if email == "" || pass == "" {
			writeErr(w, http.StatusBadRequest, "email and password required")
			return
		}

		if !loginRateAllow(strings.ToLower(email) + "|" + loginClientIP(r)) {
			w.Header().Set("Retry-After", "60")
			writeErr(w, http.StatusTooManyRequests, "too many login attempts")
			return
		}

		admin := strings.TrimSpace(os.Getenv("GOSO_ADMIN_TOKEN"))
		if admin == "" {
			writeErr(w, http.StatusUnauthorized, "invalid credentials")
			return
		}
		if loginIsLocked(email) {
			writeErr(w, http.StatusLocked, "account temporarily locked")
			return
		}

		// Configured operators come first, so a stored account with the same
		// address cannot keep them out.
		for _, acc := range configuredLoginAccounts() {
			if !acc.matches(email) || !security.Equal(pass, acc.pass) {
				continue
			}
			loginClearFail(email)
			tn := operatorTenant()
			token, ok := issueToken(st, acc.id, acc.email, tn)
			if !ok {
				// Break-glass: an operator already holds full access, and must
				// be able to sign in to repair a store that refuses writes.
				token = admin
			}
			writeJSON(w, http.StatusOK, loginResponse{
				AccessToken: token,
				TokenType:   "bearer",
				ExpiresIn:   int(loginSessionTTL.Seconds()),
				User:        loginUser{ID: acc.id, Email: acc.email},
				Tenant:      tn,
			})
			return
		}

		if users := store.AuthUsers(st); users != nil {
			if u, err := users.GetAuthUserByEmail(email); err == nil && u != nil {
				if u.Status != store.AuthUserActive {
					writeErr(w, http.StatusForbidden, "account not active")
					return
				}
				if loginLockedByDB(u) {
					writeErr(w, http.StatusLocked, "account temporarily locked")
					return
				}
				if u.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(pass)) != nil {
					count, _ := users.NoteAuthUserFailure(u.ID)
					if count >= loginLockThreshold || loginNoteFail(email) {
						writeErr(w, http.StatusLocked, "account temporarily locked")
						return
					}
					writeErr(w, http.StatusUnauthorized, "invalid credentials")
					return
				}
				_ = users.ResetAuthUserFailure(u.ID)
				loginClearFail(email)
				// Every request checks the session against the stored tenant, so
				// a failed reload here cannot grant access.
				_ = tenant.DefaultRegistry().Reload()
				membership, ok := loginTenantFor(u.Email, u.ID)
				if !ok {
					writeErr(w, http.StatusForbidden, "account has no active organization")
					return
				}
				token, ok := issueToken(st, u.ID, u.Email, membership)
				if !ok {
					writeErr(w, http.StatusServiceUnavailable, "cannot sign in right now, try again later")
					return
				}
				writeJSON(w, http.StatusOK, loginResponse{
					AccessToken: token,
					TokenType:   "bearer",
					ExpiresIn:   int(loginSessionTTL.Seconds()),
					User:        loginUser{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName},
					Tenant:      membership,
				})
				return
			}
		}

		if loginNoteFail(email) {
			writeErr(w, http.StatusLocked, "account temporarily locked")
			return
		}
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
	}
}

func loginIsLocked(email string) bool {
	loginFailMu.Lock()
	defer loginFailMu.Unlock()
	st := loginFails[email]
	return st != nil && !st.until.IsZero() && time.Now().Before(st.until)
}

func loginNoteFail(email string) bool {
	loginFailMu.Lock()
	defer loginFailMu.Unlock()
	st := loginFails[email]
	if st == nil {
		st = &loginFailState{}
		loginFails[email] = st
	}
	st.count++
	if st.count >= loginLockThreshold {
		st.until = time.Now().Add(loginLockDuration)
		return true
	}
	return false
}

func loginClearFail(email string) {
	loginFailMu.Lock()
	defer loginFailMu.Unlock()
	delete(loginFails, email)
}

func loginResetFailsForTest() {
	loginFailMu.Lock()
	defer loginFailMu.Unlock()
	loginFails = map[string]*loginFailState{}
}
