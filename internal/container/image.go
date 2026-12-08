// Package container is the agent image of a project (design.md §5.8, task
// 3.1): the Dockerfile awkit makes of the project's languages, the project's
// own extension of it, and the tag both are known by.
package container

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	awkrepo "github.com/silver2dream/ai-workflow-kit/internal/repo"
)

// The versions an image holds that awkit pins: the agent CLIs (the ones its
// real runs used), and what a project that says none gets.
const (
	ClaudeCodeVersion = "2.1.332"
	CodexVersion      = "0.171.0"
	// NodeMajor is the least Node: Claude Code wants 22 or later.
	NodeMajor     = 22
	DefaultGo     = "1.27"
	DefaultDotnet = "8.0"
)

// agy, Google Antigravity's CLI (design.md §5.5, 5.2b), is one program
// Google publishes by version, with its SHA-512, in a manifest for each
// platform (https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json):
// the version awkit pins, where it is fetched from for each architecture of
// Debian's, and the checksum the download must have. A container's agy
// keeps its login in a file of a form that is this version's.
const AgyVersion = "1.5.25"

var agyReleases = map[string][2]string{
	"amd64": {
		"https://storage.googleapis.com/antigravity-public/antigravity-cli/1.5.25-4542227695927296/linux-x64/cli_linux_x64.tar.gz",
		"b14aeb6be86ba4111ed327e18c6b7b624bb17d34dbf9d72b9e3abb77af7caf1108a45fe6f480764f1e95adeb684bc4112642bc0ce4d5a7637a6eef74edf85e0a",
	},
	"arm64": {
		"https://storage.googleapis.com/antigravity-public/antigravity-cli/1.5.25-4542227695927296/linux-arm/cli_linux_arm64.tar.gz",
		"dc0b974affde9623b159eec34d72fd48f0d220538a7fa60c68ff78615e65b732a3e02069f0c46c3c7d25493a19f9a6da6fe60dd71d35dc3eb1dc5718b747d446",
	},
}

// The images an agent image is made of.
const (
	BaseImage = "debian:trixie-slim"
	UVImage   = "ghcr.io/astral-sh/uv:0.11"
	// PythonUserBase is where pip installs in a container: the lane's
	// cache volume.
	PythonUserBase = "/cache/python"
	dotnetImage    = "mcr.microsoft.com/dotnet/sdk"
)

// Repository is the name every agent image has; its tag says which one.
const Repository = "awkit-agent"

// ExtensionDir is where a project extends the image, from its root.
const ExtensionDir = layout.AgentImageDir

// BaseArg is the build argument an extension starts FROM.
const BaseArg = "AWKIT_AGENT_BASE"

// Toolchains are what an image holds beside its base: the version of each
// toolchain the project's repos use, "" (0 for Node) for one none uses.
// Node is always there: the agent CLIs run on it. Agy says the image holds
// agy: a role with tools runs on it (it is 300 MB, and a project that uses
// none has none).
type Toolchains struct {
	Go     string
	Node   int
	Dotnet string
	Python bool
	Agy    bool
}

// Detect reads, of each repo the configuration names, the toolchain its
// language uses and the version its own files ask for: go.mod's toolchain
// or go directive, global.json's SDK, .nvmrc or .node-version. Of two repos
// of one toolchain the image takes the later version.
func Detect(root string, cfg *config.Config) (Toolchains, error) {
	t := Toolchains{Node: NodeMajor, Agy: cfg.AgyWithTools()}
	for _, repo := range cfg.Repos {
		dir := filepath.Join(root, filepath.FromSlash(repo.Path))
		switch awkrepo.ToolchainOf(repo.Language) {
		case awkrepo.ToolchainGo:
			v, err := goVersion(dir)
			if err != nil {
				return t, fmt.Errorf("repo %s: %w", repo.Name, err)
			}
			t.Go = laterVersion(t.Go, v)
		case awkrepo.ToolchainDotnet:
			v, err := dotnetVersion(dir)
			if err != nil {
				return t, fmt.Errorf("repo %s: %w", repo.Name, err)
			}
			t.Dotnet = laterVersion(t.Dotnet, v)
		case awkrepo.ToolchainNode:
			if v := nodeMajor(dir); v > t.Node {
				t.Node = v
			}
		case awkrepo.ToolchainPython:
			t.Python = true
		}
	}
	return t, nil
}

var (
	goDirective   = regexp.MustCompile(`(?m)^go\s+(\d+)\.(\d+)`)
	goToolchain   = regexp.MustCompile(`(?m)^toolchain\s+go(\d+)\.(\d+)`)
	majorMinor    = regexp.MustCompile(`^(\d+)\.(\d+)`)
	leadingNumber = regexp.MustCompile(`^v?(\d+)`)
)

// goVersion is the Go a module asks for, major.minor: its toolchain
// directive or its go directive, the later; the default without go.mod.
func goVersion(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultGo, nil
	}
	if err != nil {
		return "", err
	}
	v := ""
	for _, re := range []*regexp.Regexp{goDirective, goToolchain} {
		if m := re.FindSubmatch(data); m != nil {
			v = laterVersion(v, string(m[1])+"."+string(m[2]))
		}
	}
	if v == "" {
		return DefaultGo, nil
	}
	return v, nil
}

// dotnetVersion is the SDK global.json asks for, major.minor; the default
// without one.
func dotnetVersion(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "global.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultDotnet, nil
	}
	if err != nil {
		return "", err
	}
	var g struct {
		SDK struct {
			Version string `json:"version"`
		} `json:"sdk"`
	}
	if err := json.Unmarshal(data, &g); err != nil {
		return "", fmt.Errorf("global.json cannot be read: %w", err)
	}
	if m := majorMinor.FindStringSubmatch(g.SDK.Version); m != nil {
		return m[1] + "." + m[2], nil
	}
	return DefaultDotnet, nil
}

// nodeMajor is the major Node a repo's .nvmrc or .node-version asks for; 0
// when it asks for none, or for one by a name (lts/*).
func nodeMajor(dir string) int {
	for _, name := range []string{".nvmrc", ".node-version"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if m := leadingNumber.FindStringSubmatch(strings.TrimSpace(string(data))); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

// laterVersion is the later of two major.minor versions; "" is none.
func laterVersion(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	parse := func(v string) (int, int) {
		m := majorMinor.FindStringSubmatch(v)
		if m == nil {
			return 0, 0
		}
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		return major, minor
	}
	am, an := parse(a)
	bm, bn := parse(b)
	if bm > am || (bm == am && bn > an) {
		return b
	}
	return a
}

// Dockerfile is the image awkit makes of the toolchains (design.md §5.8): a
// Debian base with git, Node and the pinned agent CLIs, each toolchain
// copied from its official image, an agent user that is not root, and the
// caches under /cache.
func Dockerfile(t Toolchains) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("# The agent image of this project, as awkit makes it (awkit image dockerfile).")
	w("# Do not edit it: extend it in %s/Dockerfile, which starts", ExtensionDir)
	w("#   ARG %s", BaseArg)
	w("#   FROM ${%s}", BaseArg)
	w("")
	w("FROM node:%d-slim AS node", t.Node)
	if t.Go != "" {
		w("FROM golang:%s AS go", t.Go)
	}
	if t.Dotnet != "" {
		w("FROM %s:%s AS dotnet", dotnetImage, t.Dotnet)
	}
	if t.Python {
		w("FROM %s AS uv", UVImage)
	}
	if t.Agy {
		// agy is fetched by its version and held to its checksum: a download
		// that is not the one awkit pins builds no image.
		w("FROM %s AS agy", BaseImage)
		w("RUN apt-get update \\")
		w(" && apt-get install -y --no-install-recommends ca-certificates curl \\")
		w(" && rm -rf /var/lib/apt/lists/*")
		w("RUN case \"$(dpkg --print-architecture)\" in \\")
		for _, arch := range []string{"amd64", "arm64"} {
			w("      %s) url=%s; sum=%s ;; \\", arch, agyReleases[arch][0], agyReleases[arch][1])
		}
		w("      *) echo \"agy %s has no build for $(dpkg --print-architecture)\" >&2; exit 1 ;; \\", AgyVersion)
		w("    esac \\")
		w(" && curl -fsSL -o /tmp/agy.tar.gz \"$url\" \\")
		w(" && echo \"$sum  /tmp/agy.tar.gz\" | sha512sum -c - \\")
		w(" && tar -xzf /tmp/agy.tar.gz -C /tmp antigravity \\")
		w(" && install -m 0755 /tmp/antigravity /usr/local/bin/agy")
	}
	w("")
	w("FROM %s", BaseImage)
	// socat is the relay of a dispatch's network: it carries the agents'
	// connections to the egress proxy on the host (design.md §5.8).
	packages := []string{"ca-certificates", "git", "bash", "procps", "socat"}
	if t.Dotnet != "" {
		// What the .NET SDK loads: ICU for globalization, OpenSSL.
		packages = append(packages, "libicu76", "libssl3t64", "libstdc++6", "zlib1g")
	}
	if t.Python {
		packages = append(packages, "python3", "python3-venv", "python3-pip")
	}
	w("RUN apt-get update \\")
	w(" && apt-get install -y --no-install-recommends %s \\", strings.Join(packages, " "))
	w(" && rm -rf /var/lib/apt/lists/*")
	w("COPY --from=node /usr/local/bin/node /usr/local/bin/node")
	w("COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules")
	w("RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \\")
	w(" && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx")
	env := []string{
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
		"npm_config_cache=/cache/npm",
		"npm_config_update_notifier=false",
	}
	path := "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	if t.Go != "" {
		w("COPY --from=go /usr/local/go /usr/local/go")
		path = "/usr/local/go/bin:" + path
		// The module's Go, not one downloaded behind its back.
		env = append(env, "GOTOOLCHAIN=local", "GOPATH=/cache/go", "GOMODCACHE=/cache/go/mod", "GOCACHE=/cache/go/build")
	}
	if t.Dotnet != "" {
		w("COPY --from=dotnet /usr/share/dotnet /usr/share/dotnet")
		w("RUN ln -s /usr/share/dotnet/dotnet /usr/local/bin/dotnet")
		env = append(env, "DOTNET_ROOT=/usr/share/dotnet", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1", "NUGET_PACKAGES=/cache/nuget")
	}
	if t.Python {
		w("COPY --from=uv /uv /uvx /usr/local/bin/")
		env = append(env, "UV_CACHE_DIR=/cache/uv", "PIP_CACHE_DIR=/cache/pip")
		// The image's Python is Debian's, which lets no pip install into it
		// (PEP 668), and the agent is not root on a read-only root: what a
		// lane installs goes to its cache volume, as a user's packages, and
		// is there for the lane's next container (design.md §5.8, 3.3e).
		env = append(env, "PYTHONUSERBASE="+PythonUserBase, "PIP_USER=1", "PIP_BREAK_SYSTEM_PACKAGES=1")
		// After the image's own: what a lane installed is found (pytest),
		// and stands in for no tool of the image.
		path = path + ":" + PythonUserBase + "/bin"
	}
	if t.Agy {
		w("COPY --from=agy /usr/local/bin/agy /usr/local/bin/agy")
		// The image's agy is the one awkit pins: it does not update itself.
		env = append(env, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	}
	env = append(env, "PATH="+path)
	w("ENV %s", strings.Join(env, " \\\n    "))
	w("RUN npm install -g @anthropic-ai/claude-code@%s @openai/codex@%s \\", ClaudeCodeVersion, CodexVersion)
	w(" && npm cache clean --force")
	w("RUN useradd --create-home --uid 1000 --shell /bin/bash agent \\")
	w(" && mkdir -p /work /cache \\")
	// What was cached as root while the image was built is the agent's.
	w(" && chown -R agent:agent /work /cache")
	w("USER agent")
	w("WORKDIR /work")
	return b.String()
}

// Extension is a project's extension of the image: the files under
// ExtensionDir, by their path there (slashes), with the Dockerfile among
// them. Nil when the project has none.
type Extension map[string][]byte

// ReadExtension reads a project's extension, and checks that its Dockerfile
// starts from the image awkit makes.
func ReadExtension(root string) (Extension, error) {
	dir := filepath.Join(root, filepath.FromSlash(ExtensionDir))
	if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	ext := Extension{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		ext[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := checkExtension(ext["Dockerfile"]); err != nil {
		return nil, fmt.Errorf("%s/Dockerfile: %w", ExtensionDir, err)
	}
	return ext, nil
}

// checkExtension says what keeps an extension's Dockerfile from building on
// the image awkit makes: its first instructions are ARG AWKIT_AGENT_BASE and
// FROM ${AWKIT_AGENT_BASE}.
func checkExtension(dockerfile []byte) error {
	var instructions []string
	scanner := bufio.NewScanner(bytes.NewReader(dockerfile))
	for scanner.Scan() && len(instructions) < 2 {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		instructions = append(instructions, strings.Join(strings.Fields(line), " "))
	}
	want := []string{"ARG " + BaseArg, "FROM ${" + BaseArg + "}"}
	if len(instructions) < 2 || !strings.EqualFold(instructions[0], want[0]) || !strings.EqualFold(firstWord(instructions[1]), "FROM") ||
		(instructions[1][5:] != "${"+BaseArg+"}" && instructions[1][5:] != "$"+BaseArg) {
		return fmt.Errorf("it starts from awkit's image: its first two lines are %q and %q", want[0], want[1])
	}
	return nil
}

func firstWord(s string) string {
	if i := strings.IndexByte(s, ' '); i > 0 {
		return s[:i]
	}
	return s
}

// Tag is the tag of the image a Dockerfile and an extension build: the
// first 12 hex digits of the sha256 of both, every extension file by its
// path, in order.
func Tag(dockerfile string, ext Extension) string {
	h := sha256.New()
	fmt.Fprintf(h, "dockerfile %d\n%s", len(dockerfile), dockerfile)
	paths := make([]string, 0, len(ext))
	for p := range ext {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		fmt.Fprintf(h, "\nfile %s %d\n", p, len(ext[p]))
		h.Write(ext[p])
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Plan is what an image of a project is built of, and is known by.
type Plan struct {
	Toolchains Toolchains
	Dockerfile string
	Extension  Extension
	// Base is the image awkit's Dockerfile builds; Image is the one its
	// agents run: the extension's, or Base when there is none.
	Base, Image string
}

// PlanOf is the image of the project at root.
func PlanOf(root string, cfg *config.Config) (*Plan, error) {
	t, err := Detect(root, cfg)
	if err != nil {
		return nil, err
	}
	ext, err := ReadExtension(root)
	if err != nil {
		return nil, err
	}
	p := &Plan{Toolchains: t, Dockerfile: Dockerfile(t), Extension: ext}
	p.Base = Repository + ":" + Tag(p.Dockerfile, nil)
	p.Image = p.Base
	if ext != nil {
		p.Image = Repository + ":" + Tag(p.Dockerfile, ext)
	}
	return p, nil
}
