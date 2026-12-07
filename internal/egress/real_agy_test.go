package egress

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealAgyShowsItsLogin borrows this computer's agy's login as a
// container's run would (design.md §5.5, "設計（5.2b）"): agy is asked to
// renew it by its own use (agy usage), then to show it to a proxy of the
// test's own, and Google's token service says when it expires. agy is
// stopped before its request reaches its model, so no usage is spent; the
// login is kept in memory, and only its length and how long it is good for
// are said. Run when agy's login has expired, it shows that the renewing
// comes first: an agy asked to show an expired login asks to be signed in
// again.
//
// It is skipped unless AWKIT_REAL_AGY_LOGIN is set: it needs agy installed
// and signed in, which CI is not.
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	h := &HostLogins{
		Agy:     &AgyPresenter{CA: ca, CertPath: cert},
		Renewer: CLIRenewer{},
		OnRenew: func(backend string, err error) { t.Logf("asked %s to renew its login: %v", backend, err) },
		OnAgyPresent: func(err error) {
			t.Logf("asked agy to show its login: %v", err)
		},
	}
	began := time.Now()
	secret, err := h.Login(ctx, LoginAgy)
	if err != nil {
		t.Fatalf("no login of agy's: %v", err)
	}
	if !strings.HasPrefix(secret.Token, "ya29.") || len(secret.Token) < 40 || secret.Kind != KindToken {
		t.Fatalf("what agy showed is no Google token (%d characters)", len(secret.Token))
	}
	t.Logf("a login of %d characters in %s", len(secret.Token), time.Since(began).Round(time.Millisecond))
	status := h.AgyStatus()
	if left := time.Until(status.Expires); left <= agyUnknown || left > 70*time.Minute {
		t.Errorf("it is good for %s: Google's token service did not say, or said what no login of Google's is", left.Round(time.Second))
	} else {
		t.Logf("it is good for %s more", left.Round(time.Second))
	}
	// The next asking is answered from memory.
	again, err := h.Login(ctx, LoginAgy)
	if err != nil || again.Token != secret.Token {
		t.Errorf("the login is not lent from memory: %v", err)
	}
}
