// Package auth handles passwords, sessions, TOTP and role checks.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/pquerna/otp/totp"

	"labhub/internal/store"
)

const (
	CookieName   = "labhub_session"
	sessionTTL   = 7 * 24 * time.Hour
	challengeTTL = 5 * time.Minute
	maxFailures  = 10 // per IP per window
	failWindow   = 15 * time.Minute
)

var (
	ErrBadCredentials = errors.New("wrong username or password")
	ErrBadCode        = errors.New("wrong or expired code")
	ErrTooMany        = errors.New("too many attempts, try again later")
)

// Roles in increasing power.
var roleRank = map[string]int{"viewer": 1, "operator": 2, "owner": 3}

func ValidRole(r string) bool { _, ok := roleRank[r]; return ok }

type Service struct {
	store  *store.Store
	secure bool // set the Secure cookie flag (TLS)

	mu         sync.Mutex
	challenges map[string]challenge // pending 2FA logins
	failures   map[string][]time.Time
}

type challenge struct {
	userID  int64
	expires time.Time
}

func New(s *store.Store, secureCookies bool) *Service {
	return &Service{store: s, secure: secureCookies, challenges: map[string]challenge{}, failures: map[string][]time.Time{}}
}

// Login checks the password. If the user has 2FA it returns a challenge id
// instead of a user; finish with CompleteTOTP.
func (a *Service) Login(ctx context.Context, ip, username, password string) (*store.User, string, error) {
	if a.limited(ip) {
		return nil, "", ErrTooMany
	}
	u, err := a.store.UserByName(ctx, username)
	if err != nil {
		VerifyPassword(dummyHash, password) // same cost as a real check
		a.fail(ip)
		return nil, "", ErrBadCredentials
	}
	if !VerifyPassword(u.PasswordHash, password) {
		a.fail(ip)
		return nil, "", ErrBadCredentials
	}
	if !u.TOTPEnabled() {
		return u, "", nil
	}
	id := randomHex(16)
	a.mu.Lock()
	a.challenges[id] = challenge{userID: u.ID, expires: time.Now().Add(challengeTTL)}
	a.mu.Unlock()
	return nil, id, nil
}

func (a *Service) CompleteTOTP(ctx context.Context, ip, challengeID, code string) (*store.User, error) {
	if a.limited(ip) {
		return nil, ErrTooMany
	}
	a.mu.Lock()
	c, ok := a.challenges[challengeID]
	a.mu.Unlock()
	if !ok || time.Now().After(c.expires) {
		return nil, ErrBadCode
	}
	u, err := a.store.UserByID(ctx, c.userID)
	if err != nil || !totp.Validate(code, u.TOTPSecret) {
		a.fail(ip)
		return nil, ErrBadCode
	}
	a.mu.Lock()
	delete(a.challenges, challengeID) // one use
	a.mu.Unlock()
	return u, nil
}

// cookieName: where both HTTP and HTTPS are served, each has its own. Browsers
// won't let a page without encryption touch a cookie set with it.
func (a *Service) cookieName(r *http.Request) string {
	if r.TLS != nil && !a.secure {
		return CookieName + "_tls"
	}
	return CookieName
}

// StartSession creates a session and sets the cookie.
func (a *Service) StartSession(w http.ResponseWriter, r *http.Request, u *store.User) error {
	token := randomHex(32)
	if err := a.store.CreateSession(r.Context(), hashToken(token), u.ID, sessionTTL, ClientIP(r), r.UserAgent()); err != nil {
		return err
	}
	a.store.TouchUser(r.Context(), u.ID)
	http.SetCookie(w, &http.Cookie{
		Name: a.cookieName(r), Value: token, Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: a.secure || r.TLS != nil, SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func (a *Service) EndSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(a.cookieName(r)); err == nil {
		a.store.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(r), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.secure || r.TLS != nil, SameSite: http.SameSiteStrictMode})
}

// ---- middleware ----

type ctxKey struct{}

func UserFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(ctxKey{}).(*store.User)
	return u
}

// Require lets the request through only with a live session and at least minRole.
func (a *Service) Require(minRole string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(a.cookieName(r))
		if err != nil {
			http.Error(w, `{"error":"not signed in"}`, http.StatusUnauthorized)
			return
		}
		u, err := a.store.SessionUser(r.Context(), hashToken(c.Value))
		if err != nil {
			http.Error(w, `{"error":"not signed in"}`, http.StatusUnauthorized)
			return
		}
		if roleRank[u.Role] < roleRank[minRole] {
			http.Error(w, `{"error":"your role can't do this"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	})
}

// ---- TOTP enrolment ----

// SetupTOTP stores a new pending secret and returns it with an otpauth:// URL.
func (a *Service) SetupTOTP(ctx context.Context, u *store.User) (secret, url string, err error) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "labhub", AccountName: u.Username})
	if err != nil {
		return "", "", err
	}
	if err := a.store.SetTOTPPending(ctx, u.ID, key.Secret()); err != nil {
		return "", "", err
	}
	return key.Secret(), key.URL(), nil
}

func (a *Service) EnableTOTP(ctx context.Context, u *store.User, code string) error {
	fresh, err := a.store.UserByID(ctx, u.ID)
	if err != nil {
		return err
	}
	if fresh.TOTPPending == "" || !totp.Validate(code, fresh.TOTPPending) {
		return ErrBadCode
	}
	return a.store.EnableTOTP(ctx, u.ID)
}

// ---- rate limiting (in memory, per IP) ----

func (a *Service) limited(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cut := time.Now().Add(-failWindow)
	recent := a.failures[ip][:0]
	for _, t := range a.failures[ip] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	a.failures[ip] = recent
	return len(recent) >= maxFailures
}

func (a *Service) fail(ip string) {
	a.mu.Lock()
	a.failures[ip] = append(a.failures[ip], time.Now())
	a.mu.Unlock()
}

// Sweep drops expired challenges and sessions; call it periodically.
func (a *Service) Sweep(ctx context.Context) {
	now := time.Now()
	a.mu.Lock()
	for id, c := range a.challenges {
		if now.After(c.expires) {
			delete(a.challenges, id)
		}
	}
	a.mu.Unlock()
	a.store.DeleteExpiredSessions(ctx)
}

// ---- helpers ----

// HashToken is the stored form of any bearer secret (sessions, join tokens, agent secrets).
func HashToken(t string) string { return hashToken(t) }

// NewSecret returns a random secret with a readable prefix, e.g. "jt_9f2c...".
func NewSecret(prefix string) string { return prefix + randomHex(24) }

// Limited and Failed expose the per-IP lockout to other endpoints (agent enrollment).
func (a *Service) Limited(ip string) bool { return a.limited(ip) }
func (a *Service) Failed(ip string)       { a.fail(ip) }

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failing means the system is unusable
	}
	return hex.EncodeToString(b)
}

// RandomPassword is used for bootstrap and invited accounts.
func RandomPassword() string { return randomHex(12) }

// ClientIP is the TCP peer address. We don't trust X-Forwarded-For by default.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
