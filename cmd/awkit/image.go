package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

func usageImage() {
	fmt.Fprint(os.Stderr, `The agent image of this project: what its agents run in, in container mode

Usage:
  awkit image              Say which image it is, whether it is built, what is in it
  awkit image dockerfile   Print the Dockerfile awkit makes of the project
  awkit image build        Build it, unless it is built already
  awkit image build --pull Pull the images it is made of again, and build anew

The image holds git, Node, the agent CLIs (Claude Code `+container.ClaudeCodeVersion+`, Codex `+container.CodexVersion+`)
and the toolchain of each repo's language, at the version the repo's own
files ask for (go.mod, global.json, .nvmrc). A project adds to it in
`+container.ExtensionDir+`/Dockerfile, which starts
  ARG `+container.BaseArg+`
  FROM ${`+container.BaseArg+`}
The image is tagged by what it is built of: a change to either builds a new
one. Docker must be installed and running.
`)
}

// imageDocker is the docker the command asks; a test gives its own.
var imageDocker container.Docker = container.CLI{}

func cmdImage(args []string) int {
	return runImage(args, os.Stdout, os.Stderr)
}

func runImage(args []string, stdout, stderr io.Writer) int {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("image", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usageImage
	pull := fs.Bool("pull", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !slices.Contains([]string{"", "dockerfile", "build"}, what) {
		fmt.Fprintf(stderr, "awkit image: there is no %q (dockerfile, build)\n", what)
		return 2
	}
	if *pull && what != "build" {
		fmt.Fprintln(stderr, "awkit image: --pull goes with build")
		return 2
	}
	cfg, err := config.Load(".")
	if err != nil {
		fmt.Fprintf(stderr, "awkit image: %v\n", err)
		return 1
	}
	plan, err := container.PlanOf(".", cfg)
	if err != nil {
		fmt.Fprintf(stderr, "awkit image: %v\n", err)
		return 1
	}
	switch what {
	case "dockerfile":
		fmt.Fprint(stdout, plan.Dockerfile)
		return 0
	case "build":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		fmt.Fprintf(stdout, "The agent image of this project is %s.\n", plan.Image)
		built, b, err := container.Build(ctx, imageDocker, ".", plan, container.BuildOptions{Pull: *pull, Out: stdout})
		if err != nil {
			fmt.Fprintf(stderr, "awkit image build: %v\n", err)
			return 1
		}
		if built {
			fmt.Fprintf(stdout, "\nBuilt %s, and it runs:\n", plan.Image)
		} else {
			fmt.Fprintf(stdout, "It is built already (awkit image build --pull builds it anew). It runs:\n")
		}
		printVersions(stdout, b)
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s := container.StatusOf(ctx, imageDocker, ".", plan)
	fmt.Fprintf(stdout, "Image     %s\n", plan.Image)
	if plan.Extension != nil {
		fmt.Fprintf(stdout, "          awkit's %s, with %s/Dockerfile\n", plan.Base, container.ExtensionDir)
	}
	fmt.Fprintf(stdout, "Holds     %s\n", toolchainWords(plan.Toolchains))
	switch {
	case s.Docker != "":
		fmt.Fprintf(stdout, "Docker    %s\n", s.Docker)
		return 1
	case !s.Built:
		fmt.Fprintln(stdout, "Built     no: awkit image build builds it (a few minutes the first time)")
	case s.Last != nil:
		fmt.Fprintf(stdout, "Built     yes, tried %s:\n", s.Last.At.Local().Format("2006-01-02 15:04"))
		printVersions(stdout, s.Last)
	default:
		fmt.Fprintln(stdout, "Built     yes; awkit image build tries what it runs")
	}
	return 0
}

// toolchainWords say what an image holds beside git and Node's agent CLIs.
func toolchainWords(t container.Toolchains) string {
	parts := []string{fmt.Sprintf("Node %d", t.Node)}
	if t.Go != "" {
		parts = append(parts, "Go "+t.Go)
	}
	if t.Dotnet != "" {
		parts = append(parts, ".NET "+t.Dotnet)
	}
	if t.Python {
		parts = append(parts, "Python 3 and uv")
	}
	return strings.Join(parts, ", ") + fmt.Sprintf("; Claude Code %s, Codex %s", container.ClaudeCodeVersion, container.CodexVersion)
}

func printVersions(w io.Writer, b *container.Built) {
	if b == nil {
		return
	}
	names := make([]string, 0, len(b.Versions))
	for name := range b.Versions {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(w, "          %-7s %s\n", name, b.Versions[name])
	}
}
