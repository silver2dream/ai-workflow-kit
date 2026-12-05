package classifier

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/container"
)

// A sidecar's image is built by `awkit classifier build`: a slim Python,
// PyTorch for the CPU and transformers at versions said here, the model at a
// revision said here, and the server that reads requests on standard input
// (server.py). The model is fetched while the image is built, which is the
// only time any of it reaches a network: the container that runs it has
// none.

// Model is a classification model a sidecar runs.
type Model struct {
	// Kind is the name a project gives it.
	Kind string
	// Repo is its repository on Hugging Face, and Revision the commit of
	// it the image holds.
	Repo, Revision string
	// Gated says the repository gives its files only to an account its
	// owner approved: the build needs that account's token (TokenEnv).
	Gated bool
	// License names the terms the model is under, for a person.
	License string
	// Files are the files of the repository the image holds.
	Files []string
}

// Models are the models awkit builds sidecars of, by kind. The revisions
// were read from the repositories on 2026-12-05.
var Models = map[string]Model{
	KindPromptGuard: {
		Kind: KindPromptGuard, Repo: "meta-llama/Llama-Prompt-Guard-2-86M", Revision: "a8ded8e697ce7c355e395a0df51f94adb4a2fd27",
		Gated: true, License: "Llama 4 Community License",
		Files: []string{"config.json", "model.safetensors", "special_tokens_map.json", "tokenizer.json", "tokenizer_config.json"},
	},
	KindQwenGuard: {
		Kind: KindQwenGuard, Repo: "Qwen/Qwen3Guard-Gen-0.6B", Revision: "fada3b2f655b89601929198343c94cd2f64d93cc",
		License: "Apache-2.0",
		Files:   []string{"config.json", "generation_config.json", "merges.txt", "model.safetensors", "tokenizer.json", "tokenizer_config.json", "vocab.json"},
	},
}

// What the images are built of. They are said here, not left to whatever is
// newest on the day of a build: an image is known by what it holds.
const (
	// PythonImage is the image a sidecar's is built from.
	PythonImage = "python:3.12-slim-bookworm"
	// TorchVersion is PyTorch's, from its index of CPU builds.
	TorchVersion = "2.15.0"
	// TransformersVersion and HubVersion are Hugging Face's libraries'.
	TransformersVersion = "5.26.0"
	HubVersion          = "2.6.0"
)

// TokenEnv is the variable a Hugging Face token is read from when a gated
// model's image is built. docker reads it, as a secret of the build: awkit
// does not, and it is in no layer of the image.
const TokenEnv = "HF_TOKEN"

// Repository is the name of the sidecars' images; a tag follows.
const Repository = "awkit-classifier"

//go:embed server.py
var serverScript []byte

// Dockerfile is the image of a model's sidecar.
func Dockerfile(m Model) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("# syntax=docker/dockerfile:1")
	w("# The image of awkit's classifier %s (awkit classifier build).", m.Kind)
	w("FROM %s", PythonImage)
	w("ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1")
	w("RUN pip install --index-url https://download.pytorch.org/whl/cpu torch==%s \\", TorchVersion)
	w(" && pip install transformers==%s huggingface_hub==%s", TransformersVersion, HubVersion)
	// The model, at its revision, and only the files that are read. A gated
	// repository's token is the build's secret: it is in no layer.
	patterns := make([]string, len(m.Files))
	for i, f := range m.Files {
		patterns[i] = "'" + f + "'"
	}
	w("RUN --mount=type=secret,id=hf_token,required=false \\")
	w("    if [ -s /run/secrets/hf_token ]; then export HF_TOKEN=\"$(cat /run/secrets/hf_token)\"; fi; \\")
	w("    python -c \"from huggingface_hub import snapshot_download; snapshot_download('%s', revision='%s', local_dir='/model', allow_patterns=[%s])\" \\", m.Repo, m.Revision, strings.Join(patterns, ", "))
	w(" && rm -rf /model/.cache /root/.cache")
	w("RUN useradd --create-home --uid 1000 --shell /usr/sbin/nologin agent \\")
	w(" && mkdir -p /work /srv/awkit && chown agent:agent /work")
	w("COPY server.py /srv/awkit/server.py")
	w("ENV HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 HF_HOME=/tmp/hf TOKENIZERS_PARALLELISM=false \\")
	w("    AWKIT_CLASSIFIER=%s AWKIT_MODEL=%s AWKIT_MODEL_REVISION=%s", m.Kind, m.Repo, m.Revision)
	w("USER agent")
	w("WORKDIR /work")
	w("ENTRYPOINT [\"python\", \"/srv/awkit/server.py\"]")
	return b.String()
}

// Image is the image of a model's sidecar: its tag is the first 12 hex
// digits of the sha256 of its Dockerfile and its server, so that a change
// to either is another image.
func Image(m Model) string {
	h := sha256.New()
	dockerfile := Dockerfile(m)
	fmt.Fprintf(h, "dockerfile %d\n%s\nserver %d\n", len(dockerfile), dockerfile, len(serverScript))
	h.Write(serverScript)
	return Repository + "-" + m.Kind + ":" + hex.EncodeToString(h.Sum(nil))[:12]
}

// Built says whether docker has a model's image.
func Built(ctx context.Context, d container.Docker, m Model) (bool, error) {
	return container.Exists(ctx, d, Image(m))
}

// BuildOptions are how a build goes: Pull pulls the image it is made from
// again, Force builds what is there already, Out is where docker's words go.
type BuildOptions struct {
	Pull, Force bool
	Out         io.Writer
	// Getenv reads the environment; nil is os.Getenv.
	Getenv func(string) string
}

// Build builds a model's image, unless it is there already, and says
// whether it built. A gated model needs a token in TokenEnv, which docker
// reads: without one the build is not started, and the error says what the
// model's owner asks.
func Build(ctx context.Context, d container.Docker, m Model, o BuildOptions) (bool, error) {
	out := o.Out
	if out == nil {
		out = io.Discard
	}
	getenv := o.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	image := Image(m)
	if !o.Pull && !o.Force {
		there, err := container.Exists(ctx, d, image)
		if err != nil {
			return false, fmt.Errorf("docker cannot be asked for its images: %w", err)
		}
		if there {
			return false, nil
		}
	}
	token := strings.TrimSpace(getenv(TokenEnv)) != ""
	if m.Gated && !token {
		return false, fmt.Errorf("%s is given only to accounts its owner approved (%s): ask for it at https://huggingface.co/%s with your own account, and build with a token of that account in the variable %s. awkit does not read the token: docker gives it to the build as a secret, and it is in no layer of the image",
			m.Kind, m.License, m.Repo, TokenEnv)
	}
	dir, err := os.MkdirTemp("", "awkit-classifier-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(Dockerfile(m)), 0o644); err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(dir, "server.py"), serverScript, 0o644); err != nil {
		return false, err
	}
	args := []string{"build", "--tag", image, "--label", "org.awkit.image=classifier", "--label", "org.awkit.classifier=" + m.Kind}
	if o.Pull {
		args = append(args, "--pull")
	}
	if token {
		args = append(args, "--secret", "id=hf_token,env="+TokenEnv)
	}
	if err := d.Run(ctx, nil, out, append(args, dir)...); err != nil {
		return false, fmt.Errorf("the image of the classifier %s could not be built: %w", m.Kind, err)
	}
	return true, nil
}
