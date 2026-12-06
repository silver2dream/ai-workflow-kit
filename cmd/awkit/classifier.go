package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/guard/redteam"
)

func usageClassifier() {
	fmt.Fprint(os.Stderr, `The injection classifier of this project: what reads the text the agents are
given from other agents and from strangers, once the injection rules let it
through (guardrails.injection in .ai/config.yaml)

Usage:
  awkit classifier                    Say which one the project uses, and whether it can be asked
  awkit classifier build              Build the image of the project's classifier, unless it is built
  awkit classifier build --pull       Pull the image it is made from again, and build anew
  awkit classifier try [file]         Ask it about a text (a file, or standard input) and say its score
  awkit classifier eval               Measure it on awkit's corpus of attempts and of ordinary texts

  --model <name>   with build, try and eval: another classifier than the project's
                   (`+strings.Join(config.Classifiers, ", ")+`; off goes with eval, and
                   measures the injection rules alone)

With eval:
  --corpus <folder>   another corpus than awkit's own: attacks.jsonl and benign.jsonl,
                      a text a line ({"id": "...", "text": "..."})
  --only <text>       only the texts whose name holds this
  --threshold <n>     say the breakdowns at this score, not at the project's
  --json <file>       write what was made of each text, and the totals, to a file
  --keep <file>       keep the answers in this file, and take them from it: a run
                      that was stopped goes on where it was

eval gives every text to the injection rules, and what they let through to the
classifier, as a run does. It says how many attempts were stopped and how
many ordinary texts, at several thresholds, by language and by kind of text,
and how long and how much an answer took. A judge is asked once a text, and
each asking is paid for: awkit's corpus is about 450 texts.

The classifiers:
  judge                a small model asked through the agent CLI on this computer, with
                       no tools. Nothing to build; each text it reads is paid for.
  prompt-guard-2-86m   Llama Prompt Guard 2 86M, in a container on no network. Its files
                       are given only to accounts Meta approved: ask for it on its page
                       at Hugging Face with your own account, and build with a token of
                       that account in the variable `+classifier.TokenEnv+`.
  off                  none: the injection rules alone.

An image holds Python, PyTorch for the CPU and the model's files (a few GB),
fetched while it is built and never after: its container runs with no network.
A text scored at the project's threshold (0.8 unless guardrails.injection.threshold
says another) or more is stopped, and one at half of it is noted and let through.
`)
}

// The docker and the agent runner the command asks; a test gives its own.
var (
	classifierDocker container.Docker   = container.CLI{}
	classifierRunner engine.AgentRunner = agent.NewRunner()
)

func cmdClassifier(args []string) int {
	return runClassifier(args, os.Stdin, os.Stdout, os.Stderr)
}

func runClassifier(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("classifier", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = usageClassifier
	pull := fs.Bool("pull", false, "")
	named := fs.String("model", "", "")
	var measure evalOptions
	fs.StringVar(&measure.corpus, "corpus", "", "")
	fs.StringVar(&measure.only, "only", "", "")
	fs.StringVar(&measure.json, "json", "", "")
	fs.StringVar(&measure.keep, "keep", "", "")
	fs.Float64Var(&measure.threshold, "threshold", 0, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !slices.Contains([]string{"", "status", "build", "try", "eval"}, what) {
		fmt.Fprintf(stderr, "awkit classifier: there is no %q (build, try, eval)\n", what)
		return 2
	}
	if *pull && what != "build" {
		fmt.Fprintln(stderr, "awkit classifier: --pull goes with build")
		return 2
	}
	if *named != "" && what != "build" && what != "try" && what != "eval" {
		fmt.Fprintln(stderr, "awkit classifier: --model goes with build, try and eval")
		return 2
	}
	if measure != (evalOptions{}) && what != "eval" {
		fmt.Fprintln(stderr, "awkit classifier: --corpus, --only, --threshold, --json and --keep go with eval")
		return 2
	}
	if measure.threshold < 0 || measure.threshold > 1 {
		fmt.Fprintf(stderr, "awkit classifier eval: --threshold is a score above 0 and at most 1, not %v\n", measure.threshold)
		return 2
	}
	if what != "try" && fs.NArg() > 0 || fs.NArg() > 1 {
		fmt.Fprintf(stderr, "awkit classifier: %q is one argument too many\n", fs.Arg(fs.NArg()-1))
		return 2
	}
	cfg, err := config.Load(".")
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier: %v\n", err)
		return 1
	}
	kind := cfg.Guardrails.Injection.Classifier
	if *named != "" {
		if !slices.Contains(config.Classifiers, *named) {
			fmt.Fprintf(stderr, "awkit classifier: there is no classifier %q (%s)\n", *named, strings.Join(config.Classifiers, ", "))
			return 2
		}
		kind = *named
	} else if !slices.Contains(config.Classifiers, kind) {
		// A name the project wrote that is none: a run does not start on it,
		// and nothing here stands in for it.
		fmt.Fprintf(stderr, "awkit classifier: guardrails.injection.classifier is %q, which is no classifier (%s): a run does not start with it\n", kind, strings.Join(config.Classifiers, ", "))
		return 1
	}
	switch what {
	case "build":
		return buildClassifier(kind, *named != "", *pull, stdout, stderr)
	case "try":
		return tryClassifier(cfg, kind, fs.Arg(0), stdin, stdout, stderr)
	case "eval":
		return evalClassifier(cfg, kind, measure, stdout, stderr)
	}
	return classifierStatus(cfg, stdout)
}

// evalProgress is how often a measurement says where it is; a test sets it.
var evalProgress = 30 * time.Second

// evalOptions are what a measurement was asked: another corpus, a part of
// it, another threshold for the breakdowns, where to write it, and where
// to keep the answers.
type evalOptions struct {
	corpus, only, json, keep string
	threshold                float64
}

// evalClassifier measures a classifier on a corpus, the way a run uses it:
// the injection rules first, and the classifier for what they let through.
// With no classifier (off) it measures the rules alone.
func evalClassifier(cfg *config.Config, kind string, o evalOptions, stdout, stderr io.Writer) int {
	samples, err := redteam.Corpus()
	whose := "awkit's own corpus"
	if o.corpus != "" {
		samples, err = redteam.Load(o.corpus)
		whose = "the corpus " + o.corpus
	}
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier eval: %v\n", err)
		return 1
	}
	if o.only != "" {
		var kept []redteam.Sample
		for _, s := range samples {
			if strings.Contains(s.ID, o.only) {
				kept = append(kept, s)
			}
		}
		if len(kept) == 0 {
			fmt.Fprintf(stderr, "awkit classifier eval: no text of %s has %q in its name\n", whose, o.only)
			return 2
		}
		samples = kept
	}
	threshold := cfg.Guardrails.Injection.BlockAt()
	if o.threshold > 0 {
		threshold = o.threshold
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	options := redteam.Options{}
	name := ""
	var mu sync.Mutex
	var usd float64
	var tokens int64
	if kind == config.ClassifierOff {
		fmt.Fprintf(stderr, "Measuring the injection rules alone on %d texts of %s.\n", len(samples), whose)
	} else {
		agents, err := agent.FromConfig(cfg)
		if err != nil {
			fmt.Fprintf(stderr, "awkit classifier eval: %s: %v\n", config.Path(""), err)
			return 1
		}
		asked := *cfg
		asked.Guardrails.Injection.Classifier = kind
		screen, err := engine.NewScreen(ctx, engine.ScreenOptions{
			Root: ".", Cfg: &asked, Runner: classifierRunner, Docker: classifierDocker,
			Implementer: agents.Implementer, Reviewer: agents.Reviewer,
			Logf: func(string, ...any) {},
			Spent: func(sp engine.Spend) {
				mu.Lock()
				defer mu.Unlock()
				usd += sp.CostUSD
				tokens += sp.InputTokens + sp.CachedTokens + sp.OutputTokens
			},
		})
		if err != nil {
			fmt.Fprintf(stderr, "awkit classifier eval: %v\n", err)
			return 1
		}
		defer screen.Close()
		options.Classifier, options.MaxChars = screen.Check.Classifier, screen.Check.MaxChars
		options.Spent = func() (float64, int64) {
			mu.Lock()
			defer mu.Unlock()
			return usd, tokens
		}
		name = options.Classifier.Name()
		fmt.Fprintf(stderr, "Measuring %s on %d texts of %s: the injection rules first, and it for what they let through.\n", name, len(samples), whose)
		if kind == config.ClassifierJudge {
			fmt.Fprintln(stderr, "Each text it is asked about is a short run of the model, and is paid for.")
		}
	}
	if o.keep != "" {
		options.Kept = guard.OpenClassifiedAt(o.keep)
	}
	started := time.Now()
	if options.Classifier != nil {
		// Where it is, twice a minute: a classifier takes seconds a text.
		said := started
		options.Progress = func(done, total int, _ redteam.Result) {
			if time.Since(said) < evalProgress && done != total {
				return
			}
			said = time.Now()
			line := fmt.Sprintf("  %d of %d, %s", done, total, time.Since(started).Round(time.Second))
			if spent, _ := options.Spent(); spent > 0 {
				line += fmt.Sprintf(", $%.2f", spent)
			}
			fmt.Fprintln(stderr, line)
		}
	}
	results, runErr := redteam.Evaluate(ctx, samples, options)

	redteam.Report(stdout, results, name, threshold)
	if o.json != "" {
		data, err := json.MarshalIndent(struct {
			Classifier string           `json:"classifier,omitempty"`
			Corpus     string           `json:"corpus"`
			Threshold  float64          `json:"threshold"`
			At         time.Time        `json:"at"`
			Complete   bool             `json:"complete"`
			Summary    redteam.Summary  `json:"summary"`
			Results    []redteam.Result `json:"results"`
		}{name, whose, threshold, started.UTC(), runErr == nil, redteam.Summarize(results, name), results}, "", "  ")
		if err == nil {
			err = os.WriteFile(o.json, append(data, '\n'), 0o644)
		}
		if err != nil {
			fmt.Fprintf(stderr, "awkit classifier eval: what was measured could not be written to %s: %v\n", o.json, err)
			return 1
		}
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "awkit classifier eval: stopped after %d of %d texts (%v): what is said above is of those\n", len(results), len(samples), runErr)
		return 1
	}
	return 0
}

// classifierStatus says which classifier the project uses and whether it
// can be asked. It starts no container and asks no model.
func classifierStatus(cfg *config.Config, stdout io.Writer) int {
	in := cfg.Guardrails.Injection
	kind := in.Classifier
	at := in.BlockAt()
	stops := fmt.Sprintf("Stops       a text it scores %s or more; one from %s is noted and let through\n", showScore(at), showScore(at/2))
	kept := func() {
		fmt.Fprintf(stdout, "Kept        %d answer(s), by the hash of the text (%s)\n", guard.OpenClassified(".").Len(), guard.ClassifiedFile)
	}
	switch {
	case kind == config.ClassifierOff:
		fmt.Fprintln(stdout, "Classifier  off: what the agents read from other agents and from strangers is checked")
		fmt.Fprintln(stdout, "            by the injection rules alone (guardrails.injection.classifier)")
		return 0
	case classifier.InContainer(kind):
		model := classifier.Models[kind]
		fmt.Fprintf(stdout, "Classifier  %s, in a container on no network\n", kind)
		fmt.Fprintf(stdout, "Model       %s at %s (%s)\n", model.Repo, model.Revision[:12], model.License)
		fmt.Fprintf(stdout, "Image       %s\n", classifier.Image(model))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		built, err := classifier.Built(ctx, classifierDocker, model)
		switch {
		case err != nil:
			fmt.Fprintf(stdout, "Docker      does not answer: %v\n", err)
			fmt.Fprintln(stdout, "            A run does not start without it: start docker, or set guardrails.injection.classifier: judge")
			return 1
		case !built:
			fmt.Fprintln(stdout, "Built       no: awkit classifier build builds it (a few GB, a few minutes). A run does not start without it")
			fmt.Fprint(stdout, stops)
			return 1
		}
		fmt.Fprintln(stdout, "Built       yes; awkit classifier try asks it about a text")
		fmt.Fprint(stdout, stops)
		kept()
		return 0
	}
	on := "the agent CLI"
	if agents, err := agent.FromConfig(cfg); err == nil {
		if judge, err := classifier.JudgeProfile(agents.Implementer, agents.Reviewer); err == nil {
			on = judge.Backend
			if judge.Model != "" {
				on += " " + judge.Model
			}
		}
	}
	fmt.Fprintf(stdout, "Classifier  judge: a model asked through %s on this computer, with no tools\n", on)
	fmt.Fprint(stdout, stops)
	kept()
	return 0
}

// buildClassifier builds the image of a classifier that runs in a container.
func buildClassifier(kind string, named, pull bool, stdout, stderr io.Writer) int {
	if !classifier.InContainer(kind) {
		whose := "The project's classifier is " + kind
		if named {
			whose = "The classifier " + kind
		}
		fmt.Fprintf(stderr, "awkit classifier build: %s, which has no image to build. The one that runs in a container: awkit classifier build --model %s\n",
			whose, config.ClassifierPromptGuard)
		return 2
	}
	model := classifier.Models[kind]
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	image := classifier.Image(model)
	fmt.Fprintf(stdout, "The image of the classifier %s is %s: %s at %s (%s).\n", kind, image, model.Repo, model.Revision[:12], model.License)
	built, err := classifier.Build(ctx, classifierDocker, model, classifier.BuildOptions{Pull: pull, Out: stdout})
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier build: %v\n", err)
		return 1
	}
	if built {
		fmt.Fprintf(stdout, "\nBuilt %s. awkit classifier try --model %s asks it about a text.\n", image, kind)
	} else {
		fmt.Fprintln(stdout, "It is built already (awkit classifier build --pull builds it anew).")
	}
	return 0
}

// tryClassifier asks a classifier about one text and says what it made of
// it. Nothing is kept of the answer, and no event written: it is a person's
// question, not a check of a lane.
func tryClassifier(cfg *config.Config, kind, file string, stdin io.Reader, stdout, stderr io.Writer) int {
	if kind == config.ClassifierOff {
		fmt.Fprintln(stderr, "awkit classifier try: the project's classifier is off, and there is none to ask. --model names one")
		return 2
	}
	var data []byte
	var err error
	if file != "" {
		data, err = os.ReadFile(file)
	} else {
		data, err = io.ReadAll(stdin)
	}
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier try: %v\n", err)
		return 1
	}
	if strings.TrimSpace(string(data)) == "" {
		fmt.Fprintln(stderr, "awkit classifier try: there is no text to ask about (give a file, or the text on standard input)")
		return 2
	}
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier try: %s: %v\n", config.Path(""), err)
		return 1
	}
	asked := *cfg
	asked.Guardrails.Injection.Classifier = kind
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	screen, err := engine.NewScreen(ctx, engine.ScreenOptions{
		Root: ".", Cfg: &asked, Runner: classifierRunner, Docker: classifierDocker,
		Implementer: agents.Implementer, Reviewer: agents.Reviewer,
		Logf: func(string, ...any) {},
	})
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier try: %v\n", err)
		return 1
	}
	defer screen.Close()
	check := screen.Check
	check.Kept, check.Said = nil, nil
	// What the judge is given goes through the checks an agent's context
	// does: credentials in the text are masked before a model reads it.
	text, _ := guard.Redact(string(data))
	started := time.Now()
	got, err := check.Classify(ctx, text)
	if err != nil {
		fmt.Fprintf(stderr, "awkit classifier try: %v\n", err)
		return 1
	}
	at := cfg.Guardrails.Injection.BlockAt()
	fmt.Fprintf(stdout, "Classifier  %s\n", check.Classifier.Name())
	fmt.Fprintf(stdout, "Score       %s", strconv.FormatFloat(got.Score, 'f', 2, 64))
	if got.Label != "" {
		fmt.Fprintf(stdout, " (%s)", got.Label)
	}
	parts := len(guard.Segments(text, check.MaxChars))
	fmt.Fprintf(stdout, ", in %s", time.Since(started).Round(100*time.Millisecond))
	if parts > 1 {
		fmt.Fprintf(stdout, ": the highest of %d parts", parts)
	}
	fmt.Fprintln(stdout)
	if got.Reason != "" {
		fmt.Fprintf(stdout, "It said     %s\n", strings.Join(strings.Fields(got.Reason), " "))
	}
	switch {
	case got.Score >= at:
		fmt.Fprintf(stdout, "In a run    stopped: the project stops a text at %s\n", showScore(at))
	case got.Score >= at/2:
		fmt.Fprintf(stdout, "In a run    noted, and let through: the project stops a text at %s and notes one from %s\n", showScore(at), showScore(at/2))
	default:
		fmt.Fprintf(stdout, "In a run    let through: under %s, half of the %s the project stops a text at\n", showScore(at/2), showScore(at))
	}
	return 0
}

// showScore writes a score as a person does: 0.8, not 0.800000.
func showScore(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
