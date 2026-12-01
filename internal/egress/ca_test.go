package egress

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLoadCA_MadeOnceAndKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "egress")
	first, err := LoadCA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Certificate().IsCA || !first.Certificate().BasicConstraintsValid {
		t.Fatalf("the authority is not an authority: %+v", first.Certificate())
	}
	second, err := LoadCA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Certificate().Equal(second.Certificate()) {
		t.Fatal("a second load made a new authority instead of reading the one kept")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, CAFile))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("the authority's file is %v; only the user may read its key", info.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("the folder has %d files; the temporary one is left behind", len(entries))
	}
}

// What a container is given is the certificate alone, never the key.
func TestCertPEM_HasNoKey(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadCA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if kept, _ := os.ReadFile(filepath.Join(dir, CAFile)); !strings.Contains(string(kept), "PRIVATE KEY") {
		t.Fatal("the authority's own file has no key")
	}
	data := ca.CertPEM()
	if strings.Contains(string(data), "PRIVATE KEY") {
		t.Fatal("the certificate a container gets carries the key")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(strings.TrimSpace(string(rest))) != 0 {
		t.Fatalf("CertPEM is not one certificate: %q", data)
	}
}

func TestLoadCA_MadeAgain(t *testing.T) {
	cases := map[string]func(dir string, made *CA) time.Time{
		"about to expire": func(dir string, made *CA) time.Time {
			return made.Certificate().NotAfter.Add(-caRenew + time.Hour)
		},
		"unreadable": func(dir string, made *CA) time.Time {
			os.WriteFile(filepath.Join(dir, CAFile), []byte("not a certificate"), 0o600)
			return time.Now()
		},
		"a key that is not the certificate's": func(dir string, made *CA) time.Time {
			other, _, err := newCA(time.Now)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(filepath.Join(dir, CAFile))
			cert, _ := pem.Decode(data)
			keyOf := func(ca *CA) []byte {
				der, _ := x509.MarshalECPrivateKey(ca.key)
				return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
			}
			os.WriteFile(filepath.Join(dir, CAFile), append(pem.EncodeToMemory(cert), keyOf(other)...), 0o600)
			return time.Now()
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			made, err := LoadCA(dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			at := spoil(dir, made)
			again, err := LoadCA(dir, func() time.Time { return at })
			if err != nil {
				t.Fatal(err)
			}
			if again.Certificate().Equal(made.Certificate()) {
				t.Fatal("the authority was kept")
			}
			reread, err := LoadCA(dir, func() time.Time { return at })
			if err != nil {
				t.Fatal(err)
			}
			if !reread.Certificate().Equal(again.Certificate()) {
				t.Fatal("the new authority was not written")
			}
		})
	}
}

func TestLeaf_SignedForTheHost(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	ca, err := LoadCA(t.TempDir(), clock)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.Certificate())
	for _, host := range []string{"api.anthropic.com", "127.0.0.1"} {
		cert, err := ca.leaf(host)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			t.Fatalf("%s: the certificate does not verify against the authority: %v", host, err)
		}
		if cert.Leaf.IsCA {
			t.Fatalf("%s: a host's certificate is an authority", host)
		}
		if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: "evil.example", Roots: roots, CurrentTime: now}); err == nil {
			t.Fatalf("%s: the certificate is good for another host", host)
		}
	}
}

func TestLeaf_KeptUntilItIsAboutToExpire(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ca, err := LoadCA(t.TempDir(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first, _ := ca.leaf("pypi.org")
	now = now.Add(leafLife - leafKeep - time.Minute)
	kept, _ := ca.leaf("pypi.org")
	if kept != first {
		t.Fatal("a certificate with time left was made again")
	}
	now = now.Add(2 * time.Minute)
	renewed, _ := ca.leaf("pypi.org")
	if renewed == first {
		t.Fatal("a certificate about to expire was kept")
	}
	if !renewed.Leaf.NotAfter.After(now.Add(leafKeep)) {
		t.Fatalf("the new certificate ends at %v", renewed.Leaf.NotAfter)
	}
}

func TestDir_FromTheEnvironment(t *testing.T) {
	t.Setenv(DirEnv, filepath.Join("x", "y"))
	if dir, err := Dir(); err != nil || dir != filepath.Join("x", "y") {
		t.Fatalf("Dir() = %q, %v", dir, err)
	}
	t.Setenv(DirEnv, "")
	dir, err := Dir()
	if err != nil {
		t.Skip("no configuration folder here:", err)
	}
	if filepath.Base(dir) != "egress" || filepath.Base(filepath.Dir(dir)) != "awkit" {
		t.Fatalf("Dir() = %q, want <config>/awkit/egress", dir)
	}
}
