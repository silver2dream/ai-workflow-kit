package egress

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealAgyShowsItsLogin has this computer's agy show its login to a
// proxy of the test's own, and asks Google's token service when it expires
// (design.md §5.5, "設計（5.2b）"): what a container's agy is lent. agy is
// stopped before its request reaches its model, so no usage is spent; the
// login is kept in memory, and only its length and how long it is good for
// are said. It is skipped unless AWKIT_REAL_AGY_LOGIN is set: it needs agy
// installed and signed in, which CI is not.
func TestRealAgyShowsItsLogin(t *testing.T) {
	if os.Getenv("AWKIT_REAL_AGY_LOGIN") == "" {
		t.Skip("set AWKIT_REAL_AGY_LOGIN to have this computer's agy show its login")
	}
	dir := t.TempDir()
	ca, err := LoadCA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	cert := filepath.Join(dir, "ca-cert.pem")
	if err := os.WriteFile(cert, ca.CertPEM(), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	began := time.Now()
	token, err := (&AgyPresenter{CA: ca, CertPath: cert}).Present(ctx)
	if err != nil {
		t.Fatalf("agy showed no login: %v", err)
	}
	if !strings.HasPrefix(token, "ya29.") || len(token) < 40 {
		t.Fatalf("what agy showed is no Google token (%d characters)", len(token))
	}
	t.Logf("agy showed a login of %d characters in %s", len(token), time.Since(began).Round(time.Millisecond))
	expires, err := googleTokenExpiry(ctx, token)
	if err != nil {
		t.Fatalf("when it expires: %v", err)
	}
	if left := time.Until(expires); left <= 0 || left > 70*time.Minute {
		t.Errorf("it is good for %s, which no login of Google's is", left)
	} else {
		t.Logf("it is good for %s more", left.Round(time.Second))
	}
}
