package classifier

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A sidecar's image is known by what it holds: the versions of what it is
// built of and the revision of its model are said, not left to the day of
// the build, and the model is fetched while it is built and at no other
// time.
func TestDockerfile(t *testing.T) {
	for kind, m := range Models {
		if m.Kind != kind || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(m.Revision) || m.License == "" || !slices.Contains(m.Files, "model.safetensors") || !slices.Contains(m.Files, "config.json") {
			t.Errorf("the model %s: %+v", kind, m)
		}
		df := Dockerfile(m)
		for _, want := range []string{
			"FROM " + PythonImage,
			"--index-url https://download.pytorch.org/whl/cpu torch==" + TorchVersion,
			"transformers==" + TransformersVersion, "huggingface_hub==" + HubVersion,
			"snapshot_download('" + m.Repo + "', revision='" + m.Revision + "', local_dir='/model'",
			"'model.safetensors'", "--mount=type=secret,id=hf_token,required=false",
			"useradd --create-home --uid 1000", "COPY server.py /srv/awkit/server.py",
			"HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "AWKIT_CLASSIFIER=" + kind, "AWKIT_MODEL_REVISION=" + m.Revision,
			"USER agent", "WORKDIR /work", `ENTRYPOINT ["python", "/srv/awkit/server.py"]`,
		} {
			if !strings.Contains(df, want) {
				t.Errorf("the Dockerfile of %s lacks %q", kind, want)
			}
		}
		// The user is made after the model is fetched as root, and is the one
		// the container runs as; nothing of a token is written to a layer.
		if user, entry := strings.Index(df, "USER agent"), strings.Index(df, "ENTRYPOINT"); user < strings.Index(df, "snapshot_download") || entry < user {
			t.Errorf("the Dockerfile of %s runs as the agent user too early, or not at its end", kind)
		}
		if strings.Contains(df, "ENV HF_TOKEN") || strings.Contains(df, "ARG HF_TOKEN") {
			t.Errorf("the Dockerfile of %s keeps a token", kind)
		}
		image := Image(m)
		if !regexp.MustCompile(`^awkit-classifier-`+regexp.QuoteMeta(kind)+`:[0-9a-f]{12}$`).MatchString(image) || image != Image(m) {
			t.Errorf("the image of %s: %s", kind, image)
		}
	}
	if len(Models) != 1 || !Models[KindPromptGuard].Gated {
		t.Errorf("the models, and which is given only to approved accounts: %v", Models)
	}
	// Another revision, another file or another server is another image.
	m := Models[KindPromptGuard]
	other := m
	other.Revision = strings.Repeat("0", 40)
	if Image(other) == Image(m) {
		t.Error("another revision of the model has the same image")
	}
	other = m
	other.Files = append([]string{"extra.bin"}, m.Files...)
	if Image(other) == Image(m) {
		t.Error("another set of files has the same image")
	}
	was := serverScript
	serverScript = append([]byte("# changed\n"), was...)
	changed := Image(m)
	// One character of it, with nothing added or taken away.
	serverScript = append([]byte("?"), was[1:]...)
	edited := Image(m)
	serverScript = was
	if changed == Image(m) || edited == Image(m) || edited == changed {
		t.Error("another server has the same image")
	}
	// The server the image runs is the one of this package, and speaks the
	// protocol the client reads.
	for _, want := range []string{`MARK = "awkit-classify "`, `"prompt-guard-2-86m": load_prompt_guard`} {
		if !strings.Contains(string(serverScript), want) {
			t.Errorf("the server lacks %q", want)
		}
	}
	if mark != "awkit-classify " {
		t.Errorf("the client's mark is %q", mark)
	}
}

// A build is not made of an image that is there; a gated model's is not
// started without a token, and the token is docker's to read: awkit names
// the variable and never its value.
func TestBuild(t *testing.T) {
	ctx := t.Context()
	pg := Models[KindPromptGuard]
	// A model anyone may fetch: none is built now, and the build still knows one.
	open := Model{Kind: "open-model", Repo: "example/open-model", Revision: strings.Repeat("a", 40), License: "MIT", Files: []string{"config.json", "model.safetensors"}}
	noToken := func(string) string { return "" }
	token := func(name string) string {
		if name == TokenEnv {
			return "hf_secretvalue123"
		}
		return ""
	}

	d := newSideDocker()
	var out strings.Builder
	built, err := Build(ctx, d, open, BuildOptions{Out: &out, Getenv: noToken})
	if err != nil || !built || len(d.built) != 1 {
		t.Fatalf("a build: %v, %v", built, err)
	}
	if d.built[0]["Dockerfile"] != Dockerfile(open) || d.built[0]["server.py"] != string(serverScript) || len(d.built[0]) != 2 {
		t.Errorf("what the build was given: %v", slices.Collect(keys(d.built[0])))
	}
	said := d.said()
	for _, want := range []string{"build --tag " + Image(open), "--label org.awkit.image=classifier", "--label org.awkit.classifier=open-model"} {
		if !strings.Contains(said, want) {
			t.Errorf("docker was not asked %q:\n%s", want, said)
		}
	}
	if strings.Contains(said, "--secret") || strings.Contains(said, "--pull") || !strings.Contains(out.String(), "#1 building") {
		t.Errorf("a build with no token and no pull: %s; said %q", said, out.String())
	}
	if there, err := Built(ctx, d, open); err != nil || !there {
		t.Errorf("built: %v, %v", there, err)
	}
	if there, _ := Built(ctx, d, pg); there {
		t.Error("another model's image is there")
	}
	// It is there: nothing is built, unless asked.
	if built, err := Build(ctx, d, open, BuildOptions{Getenv: noToken}); err != nil || built || len(d.built) != 1 {
		t.Errorf("an image that is there: %v, %v", built, err)
	}
	if built, err := Build(ctx, d, open, BuildOptions{Force: true, Getenv: noToken}); err != nil || !built || len(d.built) != 2 {
		t.Errorf("built again when asked: %v, %v", built, err)
	}
	d.calls = nil
	if built, err := Build(ctx, d, open, BuildOptions{Pull: true, Getenv: noToken}); err != nil || !built || !strings.Contains(d.said(), "--pull") {
		t.Errorf("a build that pulls: %v, %v", built, err)
	}

	// A gated model.
	d = newSideDocker()
	built, err = Build(ctx, d, pg, BuildOptions{Getenv: noToken})
	if err == nil || built || len(d.built) != 0 {
		t.Fatalf("a gated model with no token: %v, %v", built, err)
	}
	for _, want := range []string{"https://huggingface.co/meta-llama/Llama-Prompt-Guard-2-86M", "HF_TOKEN", "Llama 4 Community License", "awkit does not read the token"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q: %v", want, err)
		}
	}
	if built, err := Build(ctx, d, pg, BuildOptions{Getenv: token}); err != nil || !built {
		t.Fatalf("a gated model with a token: %v, %v", built, err)
	}
	said = d.said()
	if !strings.Contains(said, "--secret id=hf_token,env=HF_TOKEN") || strings.Contains(said, "hf_secretvalue123") || strings.Contains(d.built[0]["Dockerfile"], "hf_secretvalue123") {
		t.Errorf("the token's variable is named, and its value nowhere:\n%s", said)
	}
	// A model that is not gated is given a token that is there too: a
	// download that is asked for by an account is not held to a stranger's
	// limits.
	d = newSideDocker()
	if _, err := Build(ctx, d, open, BuildOptions{Getenv: token}); err != nil || !strings.Contains(d.said(), "--secret id=hf_token,env=HF_TOKEN") {
		t.Errorf("an open model with a token: %v", err)
	}

	d = newSideDocker()
	d.failBuild = errors.New("exit status 1")
	if built, err := Build(ctx, d, open, BuildOptions{Getenv: noToken}); err == nil || built || !strings.Contains(err.Error(), "the image of the classifier open-model could not be built") {
		t.Errorf("a build that failed: %v, %v", built, err)
	}
}

func keys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
