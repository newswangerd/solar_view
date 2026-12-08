package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/store"
)

func newService(t *testing.T) *Service {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return New(s)
}

func TestSetupLoginLogout(t *testing.T) {
	ctx := context.Background()
	svc := newService(t)

	if _, err := svc.Login(ctx, "whatever"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("login before setup = %v, want ErrBadPassword", err)
	}

	token, err := svc.Setup(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := svc.Check(ctx, token); err != nil || !ok {
		t.Fatalf("Check = %v, %v", ok, err)
	}
	if _, err := svc.Setup(ctx, "another password"); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("second setup = %v, want ErrAlreadySetUp", err)
	}

	if _, err := svc.Login(ctx, "wrong password"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("bad login = %v", err)
	}
	token2, err := svc.Login(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if token2 == token {
		t.Fatal("login should create a new token")
	}

	if err := svc.Logout(ctx, token2); err != nil {
		t.Fatal(err)
	}
	if ok, _ := svc.Check(ctx, token2); ok {
		t.Fatal("logged-out session still valid")
	}
	if ok, _ := svc.Check(ctx, token); !ok {
		t.Fatal("other session should still be valid")
	}
}

func TestLoginThrottling(t *testing.T) {
	ctx := context.Background()
	svc := newService(t)
	if _, err := svc.Setup(ctx, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	svc.Now = func() time.Time { return now }
	for i := 0; i < MaxFailedLogins; i++ {
		if _, err := svc.Login(ctx, "nope"); !errors.Is(err, ErrBadPassword) {
			t.Fatalf("attempt %d = %v", i, err)
		}
	}
	if _, err := svc.Login(ctx, "correct horse battery"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after %d failures = %v, want ErrTooManyAttempts", MaxFailedLogins, err)
	}
	now = now.Add(61 * time.Second)
	if _, err := svc.Login(ctx, "correct horse battery"); err != nil {
		t.Fatalf("after a minute = %v", err)
	}
}

func TestChangePasswordDeletesOtherSessions(t *testing.T) {
	ctx := context.Background()
	svc := newService(t)
	token1, err := svc.Setup(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	token2, err := svc.Login(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ChangePassword(ctx, token1, "wrong", "new password 123"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("wrong current password = %v", err)
	}
	if err := svc.ChangePassword(ctx, token1, "correct horse battery", "new password 123"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := svc.Check(ctx, token1); !ok {
		t.Fatal("current session should survive")
	}
	if ok, _ := svc.Check(ctx, token2); ok {
		t.Fatal("other session should be deleted")
	}
	if _, err := svc.Login(ctx, "new password 123"); err != nil {
		t.Fatalf("login with new password: %v", err)
	}
}

func TestPasswordLength(t *testing.T) {
	if _, err := HashPassword("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short password = %v", err)
	}
	long := make([]byte, MaxPasswordLength+1)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := HashPassword(string(long)); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("long password = %v", err)
	}
}
