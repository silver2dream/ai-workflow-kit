package container

import (
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// netDocker answers as docker would about networks and containers.
type netDocker struct {
	calls   [][]string
	answers map[string]string // the first word or two of a call → what it says
	fail    map[string]error
}

func (d *netDocker) key(args []string) string {
	if len(args) > 1 && (args[0] == "network" || args[0] == "image") {
		return args[0] + " " + args[1]
	}
	return args[0]
}

func (d *netDocker) Run(_ context.Context, _ io.Reader, _ io.Writer, args ...string) error {
	d.calls = append(d.calls, args)
	return d.fail[d.key(args)]
}

func (d *netDocker) Output(_ context.Context, args ...string) (string, error) {
	d.calls = append(d.calls, args)
	k := d.key(args)
	return d.answers[k], d.fail[k]
}

func (d *netDocker) said() []string {
	var out []string
	for _, c := range d.calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func TestProxyHost(t *testing.T) {
	ctx := context.Background()
	desktop := &netDocker{answers: map[string]string{"info": "Docker Desktop\n"}}
	if host, add, err := ProxyHost(ctx, desktop); err != nil || host != "127.0.0.1" || add {
		t.Fatalf("Docker Desktop: %q, %v, %v", host, add, err)
	}
	linux := &netDocker{answers: map[string]string{"info": "Ubuntu 24.04 LTS\n", "network inspect": "172.17.0.1\n"}}
	if host, add, err := ProxyHost(ctx, linux); err != nil || host != "172.17.0.1" || !add {
		t.Fatalf("Linux: %q, %v, %v", host, add, err)
	}
	odd := &netDocker{answers: map[string]string{"info": "Fedora", "network inspect": "<no value>"}}
	if _, _, err := ProxyHost(ctx, odd); err == nil {
		t.Fatal("a default network with no gateway was taken")
	}
	down := &netDocker{fail: map[string]error{"info": errors.New("cannot connect")}}
	if _, _, err := ProxyHost(ctx, down); err == nil || !strings.Contains(err.Error(), "docker does not answer") {
		t.Fatalf("docker down: %v", err)
	}
}

func TestOpenEgress(t *testing.T) {
	d := &netDocker{}
	o := EgressOptions{Project: "p1", Dispatch: "p1-abcd", Owner: 42, Image: "awkit-agent:t", ProxyHost: "127.0.0.1", ProxyPort: 51000}
	e, err := OpenEgress(context.Background(), d, o)
	if err != nil {
		t.Fatal(err)
	}
	if e.Network != "awkit-net-p1-abcd" || e.Relay != "awkit-relay-p1-abcd" {
		t.Fatalf("names %+v", e)
	}
	said := d.said()
	if len(said) != 3 {
		t.Fatalf("calls %q", said)
	}
	if said[0] != "network create --internal --label awkit.project=p1 --label awkit.owner=42 awkit-net-p1-abcd" {
		t.Fatalf("network: %q", said[0])
	}
	relay := d.calls[1]
	for _, want := range [][]string{
		{"--network", "bridge"}, {"--user", "1000:1000"}, {"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"},
		{"--read-only"}, {"--entrypoint", "socat"}, {"--label", "awkit.owner=42"},
	} {
		if !containsRun(relay, want) {
			t.Fatalf("the relay lacks %v: %q", want, said[1])
		}
	}
	if slices.Contains(relay, "--add-host") {
		t.Fatal("Docker Desktop's relay was given host-gateway")
	}
	if !strings.HasSuffix(said[1], "awkit-agent:t TCP-LISTEN:3128,fork,reuseaddr TCP:host.docker.internal:51000") {
		t.Fatalf("the relay forwards elsewhere: %q", said[1])
	}
	if said[2] != "network connect --alias egress awkit-net-p1-abcd awkit-relay-p1-abcd" {
		t.Fatalf("connect: %q", said[2])
	}

	o.AddGateway = true
	d = &netDocker{}
	if _, err := OpenEgress(context.Background(), d, o); err != nil {
		t.Fatal(err)
	}
	if !containsRun(d.calls[1], []string{"--add-host", "host.docker.internal:host-gateway"}) {
		t.Fatalf("Linux's relay was not given host-gateway: %q", d.said()[1])
	}
}

// containsRun reports whether args holds want, side by side.
func containsRun(args, want []string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// What a step that fails made is removed again.
func TestOpenEgress_FailsClean(t *testing.T) {
	for _, step := range []string{"run", "network connect"} {
		d := &netDocker{fail: map[string]error{step: errors.New("boom")}}
		if _, err := OpenEgress(context.Background(), d, EgressOptions{Dispatch: "x", Image: "i"}); err == nil {
			t.Fatalf("%s failed, and the network opened", step)
		}
		said := strings.Join(d.said(), "\n")
		if !strings.Contains(said, "rm --force awkit-relay-x") || !strings.Contains(said, "network rm awkit-net-x") {
			t.Fatalf("%s failed, and what was made stays:\n%s", step, said)
		}
	}
	d := &netDocker{fail: map[string]error{"network create": errors.New("boom")}}
	if _, err := OpenEgress(context.Background(), d, EgressOptions{Dispatch: "x"}); err == nil || len(d.calls) != 1 {
		t.Fatalf("no network: %v, calls %q", err, d.said())
	}
}

func TestEgressClose(t *testing.T) {
	gone := &netDocker{fail: map[string]error{"rm": errors.New("Error: No such container: awkit-relay-x"), "network rm": errors.New("network awkit-net-x not found")}}
	if err := (&Egress{Network: "awkit-net-x", Relay: "awkit-relay-x", d: gone}).Close(context.Background()); err != nil {
		t.Fatalf("what is gone already: %v", err)
	}
	busy := &netDocker{fail: map[string]error{"network rm": errors.New("network has active endpoints")}}
	if err := (&Egress{Network: "n", Relay: "r", d: busy}).Close(context.Background()); err == nil {
		t.Fatal("a network that stays was taken for removed")
	}
}

func TestEgressCheck(t *testing.T) {
	d := &netDocker{}
	e := &Egress{Relay: "awkit-relay-x", d: d}
	if err := e.Check(context.Background(), 51000); err != nil {
		t.Fatal(err)
	}
	if got := d.said()[0]; got != "exec awkit-relay-x bash -c exec 3<>/dev/tcp/host.docker.internal/51000" {
		t.Fatalf("the check: %q", got)
	}
	d.fail = map[string]error{"exec": errors.New("exit status 1")}
	err := e.Check(context.Background(), 51000)
	if err == nil || !strings.Contains(err.Error(), "cannot reach the egress proxy") || !strings.Contains(err.Error(), "51000") {
		t.Fatalf("a relay that cannot reach the proxy: %v", err)
	}
}

func TestRelayAddress(t *testing.T) {
	d := &netDocker{answers: map[string]string{"inspect": "172.17.0.5\n"}}
	ip, err := (&Egress{Relay: "r", d: d}).RelayAddress(context.Background())
	if err != nil || ip.String() != "172.17.0.5" {
		t.Fatalf("%v, %v", ip, err)
	}
	d.answers["inspect"] = "\n"
	if _, err := (&Egress{Relay: "r", d: d}).RelayAddress(context.Background()); err == nil {
		t.Fatal("a relay with no address")
	}
}

func TestSweepEgress(t *testing.T) {
	d := &netDocker{answers: map[string]string{
		"ps":         "c1 100\nc2 200\nc3 \n",
		"network ls": "n1 100\nn2 200\n",
	}}
	alive := func(pid int) bool { return pid == 200 }
	removed, err := SweepEgress(context.Background(), d, "p1", alive)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{"c1", "c3", "n1"}) {
		t.Fatalf("removed %v", removed)
	}
	said := d.said()
	if said[0] != `ps --all --filter label=awkit.project=p1 --format {{.ID}} {{.Label "awkit.owner"}}` {
		t.Fatalf("the list: %q", said[0])
	}
	first := slices.Index(said, "rm --force c1")
	net := slices.Index(said, "network rm n1")
	if first < 0 || net < first {
		t.Fatalf("a network was removed before its containers: %q", said)
	}
	for _, s := range said {
		if strings.Contains(s, "c2") || strings.Contains(s, "n2") {
			t.Fatalf("what a live awkit has was removed: %q", said)
		}
	}
}

func TestAgentEnv(t *testing.T) {
	env := map[string]string{}
	for _, kv := range AgentEnv() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		if env[k] != "http://egress:3128" {
			t.Errorf("%s = %q", k, env[k])
		}
	}
	for _, k := range []string{"SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "CODEX_CA_CERTIFICATE", "REQUESTS_CA_BUNDLE", "PIP_CERT", "CURL_CA_BUNDLE", "GIT_SSL_CAINFO"} {
		if env[k] != CAPath {
			t.Errorf("%s = %q", k, env[k])
		}
	}
	if env["NUGET_CERT_REVOCATION_MODE"] != "offline" {
		t.Errorf("NuGet checks revocation over plain HTTP, which the proxy refuses")
	}
	if v, ok := env["NO_PROXY"]; !ok || v != "" {
		t.Errorf("NO_PROXY = %q, %v: nothing goes around the proxy", v, ok)
	}
}

func TestProjectKeyAndDispatchID(t *testing.T) {
	a, b := ProjectKey("C:/Work/Proj"), ProjectKey("c:/work/proj")
	if a != b || !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(a) {
		t.Fatalf("keys %q %q", a, b)
	}
	if ProjectKey("C:/Work/Other") == a {
		t.Fatal("two projects share a key")
	}
	x, y := DispatchID(a), DispatchID(a)
	if x == y || !strings.HasPrefix(x, a+"-") {
		t.Fatalf("dispatch ids %q %q", x, y)
	}
}
