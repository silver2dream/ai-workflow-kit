package container

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
)

// The network a dispatch's containers live on (design.md §5.8, "設計（3.2）"):
// a Docker internal network of its own, on which a container reaches nothing
// but the relay. The relay is on Docker's default network too, and carries
// every connection made to egress:3128 to the egress proxy, which runs in
// awkit on the host. Measured with Docker 29.4.2: a container on an internal
// network resolves no outside name and reaches no address.
const (
	// EgressAlias and RelayPort are where a container finds the proxy.
	EgressAlias = "egress"
	RelayPort   = 3128
	// CAPath is where a container finds the proxy's authority.
	CAPath = "/etc/awkit/ca.pem"
)

// The labels of what awkit starts for a dispatch, by which it finds what a
// process that died left behind.
const (
	LabelProject = "awkit.project"
	LabelOwner   = "awkit.owner"
)

// ProjectKey names a project in labels: its folder's hash, not its path.
func ProjectKey(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.ToSlash(abs))))
	return hex.EncodeToString(sum[:6])
}

// DispatchID is a new name for a dispatch's network and containers.
func DispatchID(project string) string {
	b := make([]byte, 4)
	rand.Read(b)
	return project + "-" + hex.EncodeToString(b)
}

// ProxyHost is where the egress proxy on the host listens for a relay to
// reach it, and whether the relay needs host.docker.internal added. Docker
// Desktop carries host.docker.internal to the host's loopback; Docker
// elsewhere reaches the host at the gateway of its default network, and only
// when the container is given host-gateway.
func ProxyHost(ctx context.Context, d Docker) (host string, addGateway bool, err error) {
	system, err := d.Output(ctx, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return "", false, fmt.Errorf("docker does not answer: %w", err)
	}
	if strings.Contains(system, "Docker Desktop") {
		return "127.0.0.1", false, nil
	}
	gw, err := d.Output(ctx, "network", "inspect", "bridge", "--format", "{{range .IPAM.Config}}{{.Gateway}}{{end}}")
	if err != nil {
		return "", false, fmt.Errorf("the gateway of docker's default network: %w", err)
	}
	gw = strings.TrimSpace(gw)
	if net.ParseIP(gw) == nil {
		return "", false, fmt.Errorf("docker's default network has no gateway awkit can listen on (%q)", gw)
	}
	return gw, true, nil
}

// EgressOptions is what a dispatch's network is made of.
type EgressOptions struct {
	// Project is the project's key; Dispatch the dispatch's ID.
	Project, Dispatch string
	// Owner is the process that starts it, so that what it leaves behind
	// when it dies is found.
	Owner int
	// Image is the relay's image: the project's agent image, which has
	// socat.
	Image string
	// ProxyHost and ProxyPort are where the proxy listens on the host.
	ProxyHost string
	ProxyPort int
	// AddGateway gives the relay host.docker.internal (Docker other than
	// Docker Desktop).
	AddGateway bool
}

// Egress is a dispatch's network and its relay.
type Egress struct {
	Network string
	Relay   string
	d       Docker
}

// OpenEgress makes a dispatch's internal network and starts its relay. What
// it made is removed again when a step fails.
func OpenEgress(ctx context.Context, d Docker, o EgressOptions) (*Egress, error) {
	e := &Egress{Network: "awkit-net-" + o.Dispatch, Relay: "awkit-relay-" + o.Dispatch, d: d}
	labels := []string{"--label", LabelProject + "=" + o.Project, "--label", LabelOwner + "=" + strconv.Itoa(o.Owner)}
	if _, err := d.Output(ctx, append(append([]string{"network", "create", "--internal"}, labels...), e.Network)...); err != nil {
		return nil, fmt.Errorf("make the dispatch's network: %w", err)
	}
	target := "host.docker.internal"
	args := append([]string{"run", "--detach", "--name", e.Relay}, labels...)
	args = append(args,
		"--network", "bridge",
		"--user", "1000:1000",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--read-only",
		"--memory", "64m",
		"--pids-limit", "256",
		"--entrypoint", "socat",
	)
	if o.AddGateway {
		args = append(args, "--add-host", target+":host-gateway")
	}
	args = append(args, o.Image,
		fmt.Sprintf("TCP-LISTEN:%d,fork,reuseaddr", RelayPort),
		fmt.Sprintf("TCP:%s:%d", target, o.ProxyPort))
	if _, err := d.Output(ctx, args...); err != nil {
		e.Close(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("start the dispatch's relay: %w", err)
	}
	if _, err := d.Output(ctx, "network", "connect", "--alias", EgressAlias, e.Network, e.Relay); err != nil {
		e.Close(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("put the relay on the dispatch's network: %w", err)
	}
	return e, nil
}

// Check says whether the relay reaches the proxy on the host: a connection
// the relay cannot carry fails every request of the dispatch, and the agent
// sees only that its requests fail. The check opens a connection and sends
// nothing, which the proxy does not record.
func (e *Egress) Check(ctx context.Context, proxyPort int) error {
	probe := fmt.Sprintf("exec 3<>/dev/tcp/host.docker.internal/%d", proxyPort)
	if _, err := e.d.Output(ctx, "exec", e.Relay, "bash", "-c", probe); err != nil {
		return fmt.Errorf("the relay cannot reach the egress proxy on this computer (port %d), so no request of the dispatch would go out: %w. A firewall may stop it, or awkit runs where Docker's host.docker.internal does not lead", proxyPort, err)
	}
	return nil
}

// RelayAddress is the relay's address on Docker's default network: the only
// address a connection to the proxy may come from, where the proxy can tell
// (Docker other than Docker Desktop).
func (e *Egress) RelayAddress(ctx context.Context) (net.IP, error) {
	out, err := e.d.Output(ctx, "inspect", "--format", "{{.NetworkSettings.Networks.bridge.IPAddress}}", e.Relay)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(strings.TrimSpace(out))
	if ip == nil {
		return nil, fmt.Errorf("the relay has no address on docker's default network (%q)", strings.TrimSpace(out))
	}
	return ip, nil
}

// Close removes the relay and the network.
func (e *Egress) Close(ctx context.Context) error {
	_, errRelay := e.d.Output(ctx, "rm", "--force", e.Relay)
	_, errNet := e.d.Output(ctx, "network", "rm", e.Network)
	if errNet != nil && !notFound(errNet) {
		return fmt.Errorf("remove the dispatch's network: %w", errNet)
	}
	if errRelay != nil && !notFound(errRelay) {
		return fmt.Errorf("remove the dispatch's relay: %w", errRelay)
	}
	return nil
}

func notFound(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no such") || strings.Contains(s, "not found")
}

// SweepEgress removes the containers and networks a dispatch of the project
// left behind when the awkit that started it died: those whose owner is not
// alive. It says what it removed.
func SweepEgress(ctx context.Context, d Docker, project string, alive func(pid int) bool) ([]string, error) {
	var removed []string
	var errs []error
	filter := "label=" + LabelProject + "=" + project
	format := "{{.ID}} {{.Label \"" + LabelOwner + "\"}}"
	sweep := func(list []string, remove func(id string) []string) {
		out, err := d.Output(ctx, list...)
		if err != nil {
			errs = append(errs, err)
			return
		}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			id, owner, _ := strings.Cut(strings.TrimSpace(line), " ")
			if id == "" {
				continue
			}
			if pid, err := strconv.Atoi(owner); err == nil && alive(pid) {
				continue
			}
			if _, err := d.Output(ctx, remove(id)...); err != nil && !notFound(err) {
				errs = append(errs, err)
				continue
			}
			removed = append(removed, id)
		}
	}
	// The containers first: a network with a container on it is not removed.
	sweep([]string{"ps", "--all", "--filter", filter, "--format", format}, func(id string) []string { return []string{"rm", "--force", id} })
	sweep([]string{"network", "ls", "--filter", filter, "--format", format}, func(id string) []string { return []string{"network", "rm", id} })
	return removed, errors.Join(errs...)
}

// AgentEnv is what a container on a dispatch's network is told: the proxy,
// and that the proxy's authority is the one to trust. Every TLS connection a
// container makes goes through the proxy, so the authority is the only one
// SSL_CERT_FILE holds. Which tool reads which variable was measured in the
// agent image (task 3.2c).
func AgentEnv() []string {
	proxy := fmt.Sprintf("http://%s:%d", EgressAlias, RelayPort)
	env := []string{}
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		env = append(env, name+"="+proxy)
	}
	for _, name := range []string{"SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "CODEX_CA_CERTIFICATE", "REQUESTS_CA_BUNDLE", "PIP_CERT", "CURL_CA_BUNDLE", "GIT_SSL_CAINFO"} {
		env = append(env, name+"="+CAPath)
	}
	// NuGet checks the revocation of the certificates its packages are
	// signed with over plain HTTP (DigiCert's CRL and OCSP, measured with
	// .NET 8): requests the proxy refuses, which would be verdicts the
	// agent did not make. Offline, NuGet still checks the signatures.
	env = append(env, "NUGET_CERT_REVOCATION_MODE=offline")
	return append(env, "UV_NATIVE_TLS=1", "NO_PROXY=", "no_proxy=")
}
