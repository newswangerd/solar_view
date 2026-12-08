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

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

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
	has, err := s.Store.HasUser(ctx)
	if err != nil {
		return "", err
	}
	if has {
		return "", ErrAlreadySetUp
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateUser(ctx, hash); err != nil {
		// Another request may have won the race.
		if has, _ := s.Store.HasUser(ctx); has {
			return "", ErrAlreadySetUp
		}
		return "", err
	}
	return s.createSession(ctx)
}

// Login checks the password (with throttling) and returns a session token.
func (s *Service) Login(ctx context.Context, password string) (token string, err error) {
	now := s.now()
	s.mu.Lock()
	kept := s.failures[:0]
	for _, t := range s.failures {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	s.failures = kept
	if len(s.failures) >= MaxFailedLogins {
		s.mu.Unlock()
		return "", ErrTooManyAttempts
	}
	s.mu.Unlock()

	hash, err := s.Store.PasswordHash(ctx)
	if err != nil {
		s.recordFailure(now)
		return "", ErrBadPassword
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		s.recordFailure(now)
		return "", ErrBadPassword
	}

	s.mu.Lock()
	s.failures = nil
	s.mu.Unlock()
	return s.createSession(ctx)
}

func (s *Service) recordFailure(now time.Time) {
	s.mu.Lock()
	s.failures = append(s.failures, now)
	s.mu.Unlock()
}

func (s *Service) createSession(ctx context.Context) (string, error) {
	token, hash, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateSession(ctx, hash, s.now().Add(SessionLifetime)); err != nil {
		return "", err
	}
	return token, nil
}

// Logout deletes the session for token.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.Store.DeleteSession(ctx, HashToken(token))
}

// ChangePassword verifies current, sets new, and deletes other sessions.
func (s *Service) ChangePassword(ctx context.Context, currentToken, current, next string) error {
	hash, err := s.Store.PasswordHash(ctx)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil {
		return ErrBadPassword
	}
	nextHash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.Store.SetPasswordHash(ctx, nextHash); err != nil {
		return err
	}
	return s.Store.DeleteOtherSessions(ctx, HashToken(currentToken))
}

// Check validates a session token and extends it if needed.
func (s *Service) Check(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	hash := HashToken(token)
	expiry, err := s.Store.SessionExpiry(ctx, hash)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := s.now()
	if !expiry.After(now) {
		_ = s.Store.DeleteSession(ctx, hash)
		return false, nil
	}
	if expiry.Sub(now) < ExtendBelow {
		if err := s.Store.ExtendSession(ctx, hash, now.Add(SessionLifetime)); err != nil {
			return false, err
		}
	}
	return true, nil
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
