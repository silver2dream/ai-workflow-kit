// Package egress is the proxy every connection of an agent's container goes
// through (design.md §5.8, "設計（3.2）"). It runs in awkit on the host, not
// in a container: the logins it puts into requests never leave the host.
//
// Each dispatch gets a listener of its own, and the listener is what tells
// the proxy whose connection it is: which role's rules hold and which lane
// the events go to. A container may only open tunnels (CONNECT) to the hosts
// its role is allowed. The proxy opens each tunnel's TLS with a certificate
// of its own authority, which only the containers trust, so it sees every
// request: it lets one through by its method and path, takes out whatever
// login the container put in, and puts in the real one. A host that only
// allows reading is how a package source is kept from taking an upload.
package egress

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DirEnv names a folder that holds the authority instead of the user's
// configuration folder.
const DirEnv = "AWKIT_EGRESS_DIR"

// CAFile is the authority's certificate and key, in one file that only the
// user can read. It is never mounted into a container: what a container
// gets is CertPEM.
const CAFile = "ca.pem"

const (
	caLife   = 5 * 365 * 24 * time.Hour
	caRenew  = 30 * 24 * time.Hour // made again when less than this is left
	leafLife = 24 * time.Hour
	leafKeep = time.Hour // a host's certificate is made again when less is left
	backdate = time.Hour // clocks of the host and a container may differ
)

// Dir is where the authority of this computer is kept: a folder of the
// user's configuration, outside every project.
func Dir() (string, error) {
	if dir := os.Getenv(DirEnv); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("the user's configuration folder: %w", err)
	}
	return filepath.Join(base, "awkit", "egress"), nil
}

// CA is the authority the proxy signs each host's certificate with.
type CA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
	now  func() time.Time

	mu     sync.Mutex
	leaves map[string]*tls.Certificate
}

// LoadCA reads the authority kept in dir, and makes a new one when there is
// none, it cannot be read, or it is about to expire. Two processes that make
// one at the same time each keep their own: each gives its containers the
// certificate of the key it signs with.
func LoadCA(dir string, now func() time.Time) (*CA, error) {
	if now == nil {
		now = time.Now
	}
	path := filepath.Join(dir, CAFile)
	if data, err := os.ReadFile(path); err == nil {
		if ca, err := parseCA(data, now); err == nil && now().Add(caRenew).Before(ca.cert.NotAfter) {
			return ca, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read the egress authority: %w", err)
	}
	ca, data, err := newCA(now)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the folder of the egress authority: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ca-*")
	if err != nil {
		return nil, fmt.Errorf("write the egress authority: %w", err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return nil, fmt.Errorf("write the egress authority: %w", werr)
	}
	return ca, nil
}

func newCA(now func() time.Time) (*CA, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("make the egress authority's key: %w", err)
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, nil, err
	}
	t := now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "awkit egress authority", Organization: []string{"awkit"}},
		NotBefore:             t.Add(-backdate),
		NotAfter:              t.Add(caLife),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("make the egress authority: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("make the egress authority: %w", err)
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})...)
	ca, err := parseCA(data, now)
	return ca, data, err
}

func parseCA(data []byte, now func() time.Time) (*CA, error) {
	var cert *x509.Certificate
	var key *ecdsa.PrivateKey
	for block, rest := pem.Decode(data); block != nil; block, rest = pem.Decode(rest) {
		switch block.Type {
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			cert = c
		case "EC PRIVATE KEY":
			k, err := x509.ParseECPrivateKey(block.Bytes)
			if err != nil {
				return nil, err
			}
			key = k
		}
	}
	if cert == nil || key == nil || !cert.IsCA {
		return nil, errors.New("not an authority with its key")
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || !pub.Equal(&key.PublicKey) {
		return nil, errors.New("the key is not the certificate's")
	}
	return &CA{
		cert:   cert,
		key:    key,
		pem:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}),
		now:    now,
		leaves: map[string]*tls.Certificate{},
	}, nil
}

// CertPEM is the authority's certificate, without its key: what a container
// is given to trust.
func (c *CA) CertPEM() []byte { return append([]byte(nil), c.pem...) }

// Certificate is the authority's certificate.
func (c *CA) Certificate() *x509.Certificate { return c.cert }

// leaf is the certificate the proxy shows a container for host, made when
// there is none or the one there is about to expire.
func (c *CA) leaf(host string) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.now()
	if cert, ok := c.leaves[host]; ok && t.Add(leafKeep).Before(cert.Leaf.NotAfter) {
		return cert, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    t.Add(-backdate),
		NotAfter:     t.Add(leafLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	cert := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}
	c.leaves[host] = cert
	return cert, nil
}

func serialNumber() (*big.Int, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, fmt.Errorf("make a certificate's serial number: %w", err)
	}
	return serial, nil
}
