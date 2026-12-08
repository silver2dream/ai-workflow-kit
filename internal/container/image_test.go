package container

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func repos(rs ...config.Repo) *config.Config { return &config.Config{Repos: rs} }

// Each repo's toolchain, at the version its own files ask for; of two repos
// of one toolchain, the later. Node is there for the agent CLIs, never
// before 22.
func TestDetect(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "server", "go.mod"), "module x\n\ngo 1.25.1\n\ntoolchain go1.27.3\n")
	write(t, filepath.Join(root, "tools", "go.mod"), "module y\n\ngo 1.26\n")
	write(t, filepath.Join(root, "game", "global.json"), `{"sdk": {"version": "9.0.100", "rollForward": "latestFeature"}}`)
	write(t, filepath.Join(root, "tool", "global.json"), `{"sdk": {"version": "6.0.400"}}`)
	write(t, filepath.Join(root, "web", ".nvmrc"), "v24.1.0\n")
	write(t, filepath.Join(root, "old", ".node-version"), "18\n")
	// The earlier of each first: the later is taken all the same.
	cfg := repos(
		config.Repo{Name: "tools", Path: "tools", Language: "golang"},
		config.Repo{Name: "server", Path: "server", Language: "go"},
		config.Repo{Name: "tool", Path: "tool", Language: "csharp"},
		config.Repo{Name: "game", Path: "game", Language: "godot"},
		config.Repo{Name: "web", Path: "web", Language: "typescript"},
		config.Repo{Name: "old", Path: "old", Language: "node"},
		config.Repo{Name: "ml", Path: "ml", Language: "python"},
		config.Repo{Name: "docs", Path: "docs", Language: "markdown"},
	)
	got, err := Detect(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got != (Toolchains{Go: "1.27", Node: 24, Dotnet: "9.0", Python: true}) {
		t.Errorf("toolchains %+v", got)
	}

	// Files that say nothing: the defaults. A name of a Node release is
	// no number.
	bare := t.TempDir()
	write(t, filepath.Join(bare, ".nvmrc"), "lts/*\n")
	write(t, filepath.Join(bare, "app", "go.mod"), "module z\n")
	got, err = Detect(bare, repos(config.Repo{Name: "a", Path: "app", Language: "go"}, config.Repo{Name: "w", Path: "", Language: "node"}, config.Repo{Name: "n", Path: "net", Language: "dotnet"}))
	if err != nil || got != (Toolchains{Go: DefaultGo, Node: NodeMajor, Dotnet: DefaultDotnet}) {
		t.Errorf("defaults %+v, %v", got, err)
	}
	// Generic: Node alone.
	if got, _ := Detect(bare, repos(config.Repo{Name: "x", Language: "rust"})); got != (Toolchains{Node: NodeMajor}) {
		t.Errorf("generic %+v", got)
	}
	// A global.json that cannot be read is said, with its repo.
	write(t, filepath.Join(bare, "bad", "global.json"), "{")
	if _, err := Detect(bare, repos(config.Repo{Name: "bad", Path: "bad", Language: "csharp"})); err == nil || !strings.Contains(err.Error(), "repo bad: global.json cannot be read") {
		t.Errorf("err %v", err)
	}
}

func TestLaterVersion(t *testing.T) {
	for _, c := range [][3]string{{"", "1.2", "1.2"}, {"1.2", "", "1.2"}, {"1.9", "1.10", "1.10"}, {"2.0", "1.30", "2.0"}, {"1.27", "1.27", "1.27"}} {
		if got := laterVersion(c[0], c[1]); got != c[2] {
			t.Errorf("laterVersion(%q, %q) = %q", c[0], c[1], got)
		}
	}
}

// The Dockerfile holds what the toolchains are, and only those: each copied
// from its official image, the agent CLIs at their pinned versions, an agent
// user that is not root, the caches under /cache.
func TestDockerfile(t *testing.T) {
	all := Dockerfile(Toolchains{Go: "1.27", Node: 24, Dotnet: "9.0", Python: true})
	for _, want := range []string{
		"FROM node:24-slim AS node\n",
		"FROM golang:1.27 AS go\n",
		"FROM mcr.microsoft.com/dotnet/sdk:9.0 AS dotnet\n",
		"FROM ghcr.io/astral-sh/uv:0.11 AS uv\n",
		"FROM debian:trixie-slim\n",
		"apt-get install -y --no-install-recommends ca-certificates git bash procps socat libicu76 libssl3t64 libstdc++6 zlib1g python3 python3-venv python3-pip",
		"COPY --from=go /usr/local/go /usr/local/go\n",
		"COPY --from=dotnet /usr/share/dotnet /usr/share/dotnet\n",
		"COPY --from=uv /uv /uvx /usr/local/bin/\n",
		"GOTOOLCHAIN=local",
		"GOMODCACHE=/cache/go/mod",
		"NUGET_PACKAGES=/cache/nuget",
		"UV_CACHE_DIR=/cache/uv",
		// pip installs into the lane's cache, as a user's packages, and
		// what it installed is found after the image's own tools.
		"PYTHONUSERBASE=/cache/python", "PIP_USER=1", "PIP_BREAK_SYSTEM_PACKAGES=1",
		":/usr/bin:/sbin:/bin:/cache/python/bin\n",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
		"PATH=/usr/local/go/bin:/usr/local/sbin:",
		"npm install -g @anthropic-ai/claude-code@" + ClaudeCodeVersion + " @openai/codex@" + CodexVersion,
		"useradd --create-home --uid 1000",
		"chown -R agent:agent /work /cache",
		"USER agent\nWORKDIR /work\n",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the Dockerfile has no %q:\n%s", want, all)
		}
	}
	generic := Dockerfile(Toolchains{Node: 22})
	for _, not := range []string{"golang", "dotnet", "uv", "python3", "libicu", "GOTOOLCHAIN", "PYTHONUSERBASE", "PIP_", "/cache/python"} {
		if strings.Contains(generic, not) {
			t.Errorf("a generic image has %q:\n%s", not, generic)
		}
	}
	if Dockerfile(Toolchains{Node: 22}) != generic {
		t.Error("the same toolchains make another Dockerfile")
	}
}

// An extension starts from the image awkit makes; it is read with every file
// beside it.
func TestReadExtension(t *testing.T) {
	root := t.TempDir()
	if ext, err := ReadExtension(root); ext != nil || err != nil {
		t.Errorf("none: %v, %v", ext, err)
	}
	dir := filepath.Join(root, ".ai", "agent")
	write(t, filepath.Join(dir, "Dockerfile"), "# Our tools.\n\nARG AWKIT_AGENT_BASE\nFROM ${AWKIT_AGENT_BASE}\nUSER root\nCOPY tools/ /opt/tools/\n")
	write(t, filepath.Join(dir, "tools", "lint.sh"), "echo lint\n")
	ext, err := ReadExtension(root)
	if err != nil || len(ext) != 2 || string(ext["tools/lint.sh"]) != "echo lint\n" {
		t.Fatalf("ext %v, %v", ext, err)
	}
	for _, good := range []string{"ARG AWKIT_AGENT_BASE\nFROM $AWKIT_AGENT_BASE\n", "arg  AWKIT_AGENT_BASE\nfrom ${AWKIT_AGENT_BASE}\n"} {
		if err := checkExtension([]byte(good)); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	for _, bad := range []string{"FROM debian\n", "ARG AWKIT_AGENT_BASE\nFROM debian:trixie\n", "ARG OTHER\nFROM ${OTHER}\n", ""} {
		if err := checkExtension([]byte(bad)); err == nil || !strings.Contains(err.Error(), `"ARG AWKIT_AGENT_BASE" and "FROM ${AWKIT_AGENT_BASE}"`) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	write(t, filepath.Join(dir, "Dockerfile"), "FROM node:22\n")
	if _, err := ReadExtension(root); err == nil || !strings.HasPrefix(err.Error(), ".ai/agent/Dockerfile: ") {
		t.Errorf("err %v", err)
	}
}

// The tag is of what the image is built of: the same files, the same tag;
// a change to the Dockerfile, an extension file or its name, another.
func TestTag(t *testing.T) {
	ext := Extension{"Dockerfile": []byte("ARG AWKIT_AGENT_BASE\nFROM ${AWKIT_AGENT_BASE}\n"), "a.sh": []byte("x")}
	tag := Tag("FROM x", ext)
	if len(tag) != 12 || Tag("FROM x", ext) != tag {
		t.Fatalf("tag %q", tag)
	}
	for name, other := range map[string]string{
		"the Dockerfile":     Tag("FROM y", ext),
		"no extension":       Tag("FROM x", nil),
		"a file's content":   Tag("FROM x", Extension{"Dockerfile": ext["Dockerfile"], "a.sh": []byte("y")}),
		"a file's name":      Tag("FROM x", Extension{"Dockerfile": ext["Dockerfile"], "b.sh": []byte("x")}),
		"content over names": Tag("FROM x", Extension{"Dockerfile": ext["Dockerfile"], "a.s": []byte("hx")}),
	} {
		if other == tag {
			t.Errorf("%s changed, and the tag did not", name)
		}
	}
}

func TestPlanOf(t *testing.T) {
	root := t.TempDir()
	cfg := repos(config.Repo{Name: "root", Language: "go"})
	p, err := PlanOf(root, cfg)
	if err != nil || p.Image != p.Base || !strings.HasPrefix(p.Base, "awkit-agent:") || p.Extension != nil {
		t.Fatalf("plan %+v, %v", p, err)
	}
	write(t, filepath.Join(root, ".ai", "agent", "Dockerfile"), "ARG AWKIT_AGENT_BASE\nFROM ${AWKIT_AGENT_BASE}\n")
	q, err := PlanOf(root, cfg)
	if err != nil || q.Base != p.Base || q.Image == q.Base {
		t.Errorf("with an extension %+v, %v", q, err)
	}
}

// fakeDocker answers as docker would, and keeps what it was asked.
type fakeDocker struct {
	calls  [][]string
	stdin  []string
	images map[string]bool
	run    string
	runErr error
	build  error
	noD    bool
}

func (f *fakeDocker) Run(_ context.Context, in io.Reader, _ io.Writer, args ...string) error {
	f.calls = append(f.calls, args)
	given := ""
	if in != nil {
		data, _ := io.ReadAll(in)
		given = string(data)
	}
	f.stdin = append(f.stdin, given)
	if args[0] == "build" {
		if f.build != nil {
			return f.build
		}
		for i, a := range args {
			if a == "--tag" {
				f.images[args[i+1]] = true
			}
		}
	}
	return nil
}

func (f *fakeDocker) Output(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, args)
	switch args[0] {
	case "version":
		if f.noD {
			return "", errors.New("cannot connect")
		}
		return "29.4.2\n", nil
	case "image":
		if f.images[args[len(args)-1]] {
			return "sha256:abc\n", nil
		}
		return "", nil
	case "run":
		return f.run, f.runErr
	}
	return "", nil
}

func (f *fakeDocker) said(verb string) [][]string {
	var out [][]string
	for _, c := range f.calls {
		if c[0] == verb {
			out = append(out, c)
		}
	}
	return out
}

const runs = "claude=2.1.332 (Claude Code)\ncodex=codex-cli 0.171.0\nnode=v22.23.5\ngit=git version 2.47.3\nsocat=socat version 1.8.0.3 on 2025\ngo=go version go1.27.2 linux/amd64\n"

// A build builds what is not there, tries it without a network as the agent
// user, and keeps what it found; what is there and was tried is left.
func TestBuild(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p, _ := PlanOf(root, repos(config.Repo{Name: "root", Language: "go"}))
	d := &fakeDocker{images: map[string]bool{}, run: runs}
	built, b, err := Build(context.Background(), d, root, p, BuildOptions{Now: func() time.Time { return at }})
	if err != nil || !built || b.Versions["go"] != "go version go1.27.2 linux/amd64" || b.Versions["claude"] != "2.1.332 (Claude Code)" || !b.At.Equal(at) {
		t.Fatalf("built %v %+v, %v", built, b, err)
	}
	builds := d.said("build")
	if len(builds) != 1 || !contains(builds[0], "--tag", p.Base) || contains(builds[0], "--pull") {
		t.Errorf("builds %v", builds)
	}
	run := d.said("run")
	if len(run) != 1 || !contains(run[0], "--network", "none") || !contains(run[0], "--user", "1000:1000") || !strings.Contains(strings.Join(run[0], " "), "go version") {
		t.Errorf("tried %v", run)
	}
	kept, err := ReadBuilt(root)
	if err != nil || kept.Image != p.Image || kept.Versions["codex"] != "codex-cli 0.171.0" {
		t.Errorf("kept %+v, %v", kept, err)
	}

	// Built and tried: left as it is.
	d.calls = nil
	built, b, err = Build(context.Background(), d, root, p, BuildOptions{})
	if err != nil || built || b.Image != p.Image || len(d.said("build")) != 0 || len(d.said("run")) != 0 {
		t.Errorf("again: built %v, %v; asked %v", built, err, d.calls)
	}
	// There, with nothing kept of it: tried, not built.
	os.Remove(filepath.Join(root, filepath.FromSlash(StateFile)))
	d.calls = nil
	if built, _, err := Build(context.Background(), d, root, p, BuildOptions{}); err != nil || built || len(d.said("build")) != 0 || len(d.said("run")) != 1 {
		t.Errorf("untried: built %v, %v; asked %v", built, err, d.calls)
	}
	// There, with what was kept of another image: tried, not built.
	write(t, filepath.Join(root, filepath.FromSlash(StateFile)), `{"image":"awkit-agent:other","versions":{}}`)
	d.calls = nil
	if built, b, err := Build(context.Background(), d, root, p, BuildOptions{}); err != nil || built || len(d.said("run")) != 1 || b.Image != p.Image {
		t.Errorf("another's: built %v, %+v, %v; asked %v", built, b, err, d.calls)
	}
	// --pull builds anew, pulling.
	d.calls = nil
	if built, _, err := Build(context.Background(), d, root, p, BuildOptions{Pull: true}); err != nil || !built || !contains(d.said("build")[0], "--pull") {
		t.Errorf("pull: built %v, %v; asked %v", built, err, d.calls)
	}
}

// An extension is built on awkit's image, from its folder.
func TestBuild_TheExtension(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".ai", "agent", "Dockerfile"), "ARG AWKIT_AGENT_BASE\nFROM ${AWKIT_AGENT_BASE}\n")
	p, _ := PlanOf(root, repos())
	d := &fakeDocker{images: map[string]bool{}, run: "claude=1\ncodex=1\nnode=v22\ngit=2\nsocat=1\n"}
	if _, _, err := Build(context.Background(), d, root, p, BuildOptions{}); err != nil {
		t.Fatal(err)
	}
	builds := d.said("build")
	if len(builds) != 2 || !contains(builds[1], "--tag", p.Image) || !contains(builds[1], "--build-arg", BaseArg+"="+p.Base) || !contains(builds[1], "--file", "-") || builds[1][len(builds[1])-1] != filepath.Join(root, ".ai", "agent") {
		t.Errorf("builds %v", builds)
	}
	// Its Dockerfile, on stdin, after the line that keeps docker from
	// warning of its ARG; the project's file as it is.
	if d.stdin[1] != "# check=skip=InvalidDefaultArgInFrom\nARG AWKIT_AGENT_BASE\nFROM ${AWKIT_AGENT_BASE}\n" || d.stdin[0] != "" {
		t.Errorf("given %q", d.stdin)
	}
	if run := d.said("run"); len(run) != 1 || !contains(run[0], p.Image) {
		t.Errorf("tried %v", run)
	}
}

// What does not run, or does not build, is a build that failed; nothing is
// kept of it.
func TestBuild_Fails(t *testing.T) {
	root := t.TempDir()
	p, _ := PlanOf(root, repos(config.Repo{Name: "root", Language: "go"}))
	d := &fakeDocker{images: map[string]bool{}, run: "claude=2.1.332\ncodex=0.171.0\nnode=v22\ngit=2\nsocat=1.8\n"}
	if _, _, err := Build(context.Background(), d, root, p, BuildOptions{}); err == nil || !strings.Contains(err.Error(), "go does not run in it") {
		t.Errorf("no go: %v", err)
	}
	if b, _ := ReadBuilt(root); b != nil {
		t.Errorf("kept %+v", b)
	}
	d = &fakeDocker{images: map[string]bool{}, run: runs, runErr: errors.New("exit status 127")}
	if _, _, err := Build(context.Background(), d, root, p, BuildOptions{}); err == nil || !strings.Contains(err.Error(), "does not run what its agents need") {
		t.Errorf("a run that fails: %v", err)
	}
	d = &fakeDocker{images: map[string]bool{}, build: errors.New("exit status 1")}
	if _, _, err := Build(context.Background(), d, root, p, BuildOptions{}); err == nil || !strings.Contains(err.Error(), "the image could not be built") {
		t.Errorf("a build that fails: %v", err)
	}
}

// Where the image is, without starting a container.
func TestStatusOf(t *testing.T) {
	root := t.TempDir()
	p, _ := PlanOf(root, repos())
	d := &fakeDocker{images: map[string]bool{}, noD: true}
	if s := StatusOf(context.Background(), d, root, p); !strings.Contains(s.Docker, "docker does not answer") {
		t.Errorf("no docker: %+v", s)
	}
	d.noD = false
	if s := StatusOf(context.Background(), d, root, p); s.Docker != "" || s.Built || s.Last != nil {
		t.Errorf("not built: %+v", s)
	}
	d.images[p.Image] = true
	write(t, filepath.Join(root, filepath.FromSlash(StateFile)), `{"image":"`+p.Image+`","versions":{"claude":"2.1.332"}}`)
	s := StatusOf(context.Background(), d, root, p)
	if !s.Built || s.Last == nil || s.Last.Versions["claude"] != "2.1.332" || len(d.said("run")) != 0 {
		t.Errorf("built: %+v; asked %v", s, d.calls)
	}
	// What was kept of another image is not this one's.
	write(t, filepath.Join(root, filepath.FromSlash(StateFile)), `{"image":"awkit-agent:other"}`)
	if s := StatusOf(context.Background(), d, root, p); s.Last != nil {
		t.Errorf("another's: %+v", s.Last)
	}
}

// contains says whether args hold the words in a row.
func contains(args []string, words ...string) bool {
	for i := 0; i+len(words) <= len(args); i++ {
		match := true
		for j, w := range words {
			if args[i+j] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// A project whose role with tools runs on agy has agy in its image (design.md
// §5.5, 5.2b): the version awkit pins, fetched for the image's architecture
// and held to its checksum before it is installed, and told not to update
// itself. A project that uses none has none of it.
func TestDockerfile_Agy(t *testing.T) {
	without := Dockerfile(Toolchains{Node: NodeMajor, Go: "1.27"})
	if strings.Contains(strings.ToLower(without), "agy") || strings.Contains(without, "antigravity") {
		t.Fatalf("an image with no agy names it:\n%s", without)
	}
	with := Dockerfile(Toolchains{Node: NodeMajor, Go: "1.27", Agy: true})
	for _, want := range []string{
		"FROM " + BaseImage + " AS agy\n",
		"apt-get install -y --no-install-recommends ca-certificates curl",
		`case "$(dpkg --print-architecture)" in`,
		"amd64) url=" + agyReleases["amd64"][0] + "; sum=" + agyReleases["amd64"][1] + " ;;",
		"arm64) url=" + agyReleases["arm64"][0] + "; sum=" + agyReleases["arm64"][1] + " ;;",
		`*) echo "agy ` + AgyVersion + ` has no build for $(dpkg --print-architecture)" >&2; exit 1 ;;`,
		`curl -fsSL -o /tmp/agy.tar.gz "$url"`,
		`echo "$sum  /tmp/agy.tar.gz" | sha512sum -c -`,
		"tar -xzf /tmp/agy.tar.gz -C /tmp antigravity",
		"install -m 0755 /tmp/antigravity /usr/local/bin/agy",
		"COPY --from=agy /usr/local/bin/agy /usr/local/bin/agy",
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
	} {
		if !strings.Contains(with, want) {
			t.Errorf("the Dockerfile lacks %q:\n%s", want, with)
		}
	}
	// The checksum is checked before the archive is opened, and each step
	// must hold for the next.
	sum, tar := strings.Index(with, "sha512sum -c -"), strings.Index(with, "tar -xzf /tmp/agy.tar.gz")
	if sum < 0 || tar < sum || !strings.Contains(with, "sha512sum -c - \\\n && tar -xzf") {
		t.Errorf("the archive is opened before its checksum holds:\n%s", with)
	}
	// The releases are the pinned version's, each with a SHA-512.
	for arch, r := range agyReleases {
		if !strings.Contains(r[0], "/antigravity-cli/"+AgyVersion+"-") || !strings.HasPrefix(r[0], "https://storage.googleapis.com/antigravity-public/") || len(r[1]) != 128 {
			t.Errorf("%s: %v", arch, r)
		}
	}
	if len(agyReleases) != 2 || Tag(with, nil) == Tag(without, nil) {
		t.Error("the releases, or an image with agy that has the tag of one without")
	}
}

// The image holds agy where the configuration has a role with tools on it.
func TestDetect_Agy(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.Repos = nil
	if got, err := Detect(root, cfg); err != nil || got.Agy {
		t.Errorf("a project with no agy: %+v, %v", got, err)
	}
	cfg.Agents.Reviewer.Backend = config.BackendAgy
	if got, err := Detect(root, cfg); err != nil || !got.Agy {
		t.Errorf("a reviewer on agy: %+v, %v", got, err)
	}
	cfg = config.Default()
	cfg.Repos = nil
	cfg.Agents.Judge.Backend = config.BackendAgy
	if got, _ := Detect(root, cfg); got.Agy {
		t.Error("a judge on agy, which has no tools and no container, put agy in the image")
	}
}

// An image with agy is tried with it: an agy that does not run there is a
// build that failed. One without is not asked for it.
func TestBuild_TriesAgy(t *testing.T) {
	root := t.TempDir()
	cfg := repos(config.Repo{Name: "root", Language: "go"})
	cfg.Agents.Implementer.Backend = config.BackendAgy
	p, err := PlanOf(root, cfg)
	if err != nil || !p.Toolchains.Agy {
		t.Fatalf("the plan: %+v, %v", p, err)
	}
	d := &fakeDocker{images: map[string]bool{}, run: runs + "agy=" + AgyVersion + "\n"}
	_, b, err := Build(context.Background(), d, root, p, BuildOptions{})
	if err != nil || b.Versions["agy"] != AgyVersion {
		t.Fatalf("built %+v, %v", b, err)
	}
	if run := d.said("run"); len(run) != 1 || !strings.Contains(strings.Join(run[0], " "), "printf '%s=' agy; agy --version") {
		t.Errorf("tried %v", run)
	}
	d = &fakeDocker{images: map[string]bool{}, run: runs}
	if _, _, err := Build(context.Background(), d, t.TempDir(), p, BuildOptions{}); err == nil || !strings.Contains(err.Error(), "agy does not run in it") {
		t.Errorf("an image whose agy does not run: %v", err)
	}
	// A project with no agy.
	plain, _ := PlanOf(root, repos(config.Repo{Name: "root", Language: "go"}))
	d = &fakeDocker{images: map[string]bool{}, run: runs}
	if _, _, err := Build(context.Background(), d, t.TempDir(), plain, BuildOptions{}); err != nil || strings.Contains(strings.Join(d.said("run")[0], " "), "agy") {
		t.Errorf("no agy: %v, tried %v", err, d.said("run"))
	}
	if plain.Image == p.Image {
		t.Error("the image with agy is the image without")
	}
}
