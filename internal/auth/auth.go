// Package auth implements the single-user password and sessions.
// See docs/spec/01-runtime.md § Authentication.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"solarview/internal/store"
)

// Constants from the spec.
const (
	CookieName        = "solarview_session"
	SessionLifetime   = 30 * 24 * time.Hour
	ExtendBelow       = 15 * 24 * time.Hour
	BcryptCost        = 12
	MinPasswordLength = 10
	MaxPasswordLength = 128
	MaxFailedLogins   = 5
)

// Errors returned by Service.
var (
	ErrAlreadySetUp     = errors.New("already set up")
	ErrBadPassword      = errors.New("invalid password")
	ErrTooManyAttempts  = errors.New("too many attempts")
	ErrPasswordTooShort = errors.New("password must be 10-128 characters")
)

// Service handles setup, login and session checks.
type Service struct {
	Store *store.Store
	Now   func() time.Time

	mu       sync.Mutex
	failures []time.Time // failed login times within the last minute
}

// New creates a Service.
func New(s *store.Store) *Service { return &Service{Store: s, Now: time.Now} }

// HashPassword hashes with bcrypt at BcryptCost.
func HashPassword(pw string) (string, error) {
	if len(pw) < MinPasswordLength || len(pw) > MaxPasswordLength {
		return "", ErrPasswordTooShort
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), BcryptCost)
	return string(h), err
}

// NewToken returns a random session token and its storage hash.
func NewToken() (token, hash string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b[:])
	return token, HashToken(token), nil
}

// HashToken returns hex(sha256(token)).
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Setup creates the user and returns a session token.
func (s *Service) Setup(ctx context.Context, password string) (token string, err error) {
	// TODO(M2): ErrAlreadySetUp if a user exists; hash; create user; create session.
	return "", errors.New("auth: Setup not implemented")
}

// Login checks the password (with throttling) and returns a session token.
func (s *Service) Login(ctx context.Context, password string) (token string, err error) {
	// TODO(M2): throttle (MaxFailedLogins per minute → ErrTooManyAttempts),
	// bcrypt.CompareHashAndPassword, create session.
	return "", errors.New("auth: Login not implemented")
}

// Logout deletes the session for token.
func (s *Service) Logout(ctx context.Context, token string) error {
	// TODO(M2)
	return errors.New("auth: Logout not implemented")
}

// ChangePassword verifies current, sets new, and deletes other sessions.
func (s *Service) ChangePassword(ctx context.Context, currentToken, current, next string) error {
	// TODO(M2)
	return errors.New("auth: ChangePassword not implemented")
}

// Check validates a session token and extends it if needed.
func (s *Service) Check(ctx context.Context, token string) (bool, error) {
	// TODO(M2): look up HashToken(token); expired → false; extend when
	// expiry is less than ExtendBelow away.
	return false, nil
}

// SetCookie writes the session cookie.
func SetCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		MaxAge:   int(SessionLifetime.Seconds()),
	})
}

// ClearCookie removes the session cookie.
func ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}
