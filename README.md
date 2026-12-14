# AWK - AI Workflow Kit

[![CI](https://img.shields.io/badge/GitHub%20Actions-CI-2088FF?logo=githubactions&logoColor=white)](.github/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/silver2dream/ai-workflow-kit/badge)](https://securityscorecards.dev/viewer/?uri=github.com/silver2dream/ai-workflow-kit)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

[English](README.md) | [繁體中文](README-zh-TW.md)

AWK turns a brief into merged pull requests. A council of model-played roles argues the brief into documents and a list of tickets; you approve the list; then awkit's **engine**, a program and not a model, hands each ticket to an **implementer** (Codex, Claude Code, or agy on Gemini's models), has the pull request reviewed, and merges what passes. The tickets are GitHub issues, and what counts as "passes" is checked by code, not taken from a model's word.

```
awkit plan "…"  ──►  documents + decisions + proposed tickets  ──►  you approve
                                                                        │
awkit run  ──►  next ticket ──► implementer writes the change ──► review ──► merge
                     ▲                                          │
                     └──────── sent back with what was found ───┘
```

## What you need

| | |
|---|---|
| `git`, and a GitHub repository as the project's `origin` | |
| [`gh`](https://cli.github.com/), logged in with write access to that repository | the workflow lives in its issues and pull requests |
| [`claude`](https://claude.com/claude-code) (Claude Code) | plays the reviewer and the council |
| `codex`, or `claude` again | plays the implementer (`agents.implementer.backend`, `codex` unless you change it) |
| Optional: [`agy`](https://antigravity.google/download) (Google Antigravity) | any role on Gemini's models, on its own login, in the agents' containers too |
| On Windows: Git for Windows | Claude Code needs its Git Bash, and the build and test commands run through it |
| Docker (Docker Desktop on Windows and macOS) | the agents, and the build and test commands, run in containers that reach only the files of their ticket and the hosts on a list (`awkit image build` builds the image). Without Docker, `isolation: host` in `.ai/config.yaml` runs them on your computer, with none of that |

`awkit doctor` checks all of this in a project and says what is missing.

## Install

```bash
curl -fsSL https://github.com/silver2dream/ai-workflow-kit/releases/latest/download/install.sh | bash
```

Windows (PowerShell):

```powershell
irm https://github.com/silver2dream/ai-workflow-kit/releases/latest/download/install.ps1 | iex
```

The command is `awkit`, so that it does not clash with the system's `awk`.

## The first run

In the repository you want worked on:

```bash
awkit init                       # or: awkit init --preset godot-go --scaffold
git add -A && git commit -m "[chore] set up AWK"
awkit connect --create <you>/<name>   # a private repository on GitHub; or --remote <url>
awkit image build                # the image the agents run in (needs Docker)
awkit doctor                     # the tools, the remote, the configuration, the image
awkit plan "A daily login reward: seven days, the reward grows, a missed day starts over"
awkit plan approve <plan>        # creates the issues
awkit run                        # works through them
```

| Preset | What you get |
|---|---|
| `generic` (default) | One repository of any stack. You set its build and test commands in `.ai/config.yaml`. |
| `godot-go` | `backend/` in Go and `frontend/` in Godot C#, with rules for both. `--scaffold` adds a skeleton that builds and passes its tests. |

At a terminal, `awkit init` asks a few questions first: what the project is built with, who writes the code, where pull requests go, and what is already decided about how each part is built. Enter takes the default, and `--yes` asks nothing.

It writes the configuration with the branches your repository has, the kit under `.claude/`, the rules the project starts with (where documents go, design before implementation, security, testing and more, with what you said is decided in your own words), the guides (`CLAUDE.md`, `AGENTS.md`) and a CI workflow for every repo that has build or test commands. It ends by saying what it wrote and what to do next.

`awkit connect` puts the project on GitHub: it makes a private repository with this computer's `gh` (or takes yours with `--remote`), and pushes the release and integration branches there. It never pushes by force, and a branch GitHub has already is left as it is.

The workbench (`awkit ui`) does all of this from a form too: New project, from a folder to a project on GitHub.

While it works:

```bash
awkit status     # the run, every ticket by its stage, what to do next
awkit stop       # ask the run to stop once the step it is on is done
```

A run ends when no ticket is left, or when something needs you: an implementer that failed on every attempt, a review that keeps turning a change back, a ticket that waits for an issue that will not be done. It says which, and `awkit status` shows the ticket.

Or follow it in a browser: `awkit ui` opens the workbench, a page on this computer that shows where every ticket is, what needs you, what each run did and what `awkit doctor` finds. Plans are made there too: start one, watch the council meet, speak up or pause it, change the agenda, answer its questions, edit the tickets and approve them. The first time, it offers a short tour, which you can skip. [The workbench](docs/user/workbench.md) says more.

[Getting started](docs/user/getting-started.md) goes through these steps one by one.

## Planning: the council

```bash
awkit plan "A daily login reward: seven days, the reward grows, a missed day starts over"
```

A moderator who takes no side sets the agenda: the topics the roles of `.ai/roster.yaml` take up one after another, and for each who speaks, in which order, and which documents it ends in. Each topic in turn: the role it is about proposes; the others speak after it, each shown what was said before; two roles that disagree argue it out; the moderator says where it stands; the deciding role rules; the owners write what was settled into their documents, which the next topic starts from. Then the planning role lays the plan out in milestones and tickets the first one; the table objects to the list once.

The order of play is in code, not in a prompt: awkit asks each role in turn, counts the rounds and the model calls, and is the only one that writes files, so a role cannot write a document another role owns.

The documents are written by your project's rules, not by a format of awkit's. Each role is given the rule files under `.claude/rules/` that hold for the files it writes; what it wrote is read against them by a reader who takes no side; the owner puts right what was found, once; the reader then says which of its findings still stand. Those are in the minutes and are told to you when the plan ends.

| What a plan leaves | |
|---|---|
| `docs/plans/<plan>/agenda.yaml` | the topics, in order: what each settles, who speaks, which documents it ends in; yours to change before the plan goes on |
| `docs/plans/<plan>/minutes.md`, `topics/*.md` | who said what, topic by topic: proposals, objections, each dispute and how it ended |
| `docs/decisions.md` | the decisions, each under a name that stays (`D7`), with who held otherwise, and what the plan assumes (`A3`); append-only |
| `docs/<area>/*.md`, `<repo>/docs/*.md` | the documents, each written by the one role that owns it: product and design under `docs/`, the engineering documents of a repo with that repo |
| `docs/plans/<plan>/tickets.yaml` | the milestones, and the proposed tickets of the first one, in working order |
| `gamedata/`, `docs/plans/<plan>/copy.md`, `tables.md` | a game's numbers and copy (Luban's tables and text tables), and two pages to review them on: the copy in every language side by side, each table with what its columns hold |

A game's numbers and the words its player reads are written in its game data, not in a document: the numerical designer writes the tables, the writer the text. awkit checks what was written by the rules of game data (a number left blank, a group left unmarked, a key the text tables lack, a translation out of date…) and gives what it finds back to the owner once; `awkit gamedata check` runs the same check at any time. See [configuration](docs/user/configuration.md#遊戲資料數值與文案).

Nothing is on GitHub yet. Read the work list, change what you want changed, then `awkit plan approve <plan>`.

- **What only you can answer.** A plan does not wait for a person: where the roles need an answer only you have, the deciding role states what the plan assumes, and the end of the plan lists the assumptions. To be asked instead, start with `awkit plan --ask "…"`: the council puts at most seven questions to you and argues from your answers.
- **Step in while it meets.** `awkit plan say <plan> "…"` (or the workbench) puts what you say to the meeting: the next role to speak is told, and it holds like the brief. When something was decided already, the deciding role first reads every decision of the plan again against what you said, and the owners read again, in full, every document that rests on what changed; the topics are not held again. `awkit plan pause <plan>` stops it after the step it is at, and `--now` at once (the calls under way are dropped and asked again); `--resume` goes on from there without asking for anything twice. `--review-agenda` stops it once the agenda is set, for you to change before the first topic.
- **The next plan builds on this one.** Every role reads the decisions on record and its own documents as they stand, and the planning role is shown what earlier plans ticketed.
- **The roster is yours to change:** the roles, what each stands for, the folders and documents each owns, the model that plays it, how many topics and model calls a plan may have. A plan that stopped half way goes on with `awkit plan --resume <plan>`, from its agenda as it stands.

## Tickets

A ticket is a GitHub issue with the `ai-task` label and a small block that says which repo it is for, what it waits for, what its work changes and how risky it is. `awkit plan approve` creates them; you can also write one yourself:

````markdown
## Summary
Add a health endpoint.

## Scope
- GET /healthz in the backend

## Acceptance Criteria
- [ ] GET /healthz answers 200 with the build version

## Testing Requirements
- A unit test covers the handler

```yaml awk-ticket
schema: 2
repo: backend          # a repo of .ai/config.yaml, or root
depends_on: [12]       # optional: issues that must be done first
paths:                 # what the work changes: globs from the project's root
  - "backend/internal/health/**"
risk: low              # low, medium or high
```
````

```bash
awkit create-task --title "[feat] add a health endpoint" --body-file ticket.md
awkit run --issue 42   # work on one ticket only
```

Tickets are taken in the order of their numbers, each once the issues it depends on are done. The block is read strictly: an unknown field, a repo the configuration does not have, or a path outside the repo's folder is refused before the issue is created. The full format is in `.claude/skills/ticket/SKILL.md`.

## What "passes" means

- **The review is a form, not prose.** The reviewer hands in a structured `review.json`; a mistake in its form is corrected in the same session, and only a mistake in its evidence costs a new review.
- **The evidence is checked.** awkit runs the tests again and checks that every acceptance criterion is tied to a test that ran and passed.
- **CI has to be green**, and the score and the findings have to agree with each other.
- **Your word outranks the review.** Review a pull request on GitHub while a run is going (with write access to the repository): it is not merged over your open review comments, the implementer is sent back with them, and they are kept as lessons. A merge never waits for you; what you write after it is picked up before the next ticket.
- Optional: several models review and their scores are combined (`review.multi_model`); tests are generated from the diff at review time (`review.jittest`).

What a review turned back is distilled, once the change is finally approved, into a short lesson that the implementer and the reviewer are shown later, when they touch the same files. Lessons are kept in `.ai/state/lessons.json`, which is local to a checkout and not committed; `awkit lessons list` shows them, and `awkit lessons promote` turns a proven one into an issue that asks for a rule. A distilled lesson is screened before the implementer sees it; one that fails is quarantined until you read it and decide, on the workbench's lessons page or with `awkit lessons approve` or `reject`.

## What it keeps in your project

```
.ai/
  config.yaml        the configuration: repos, branches, build and test commands
  roster.yaml        who sits on the planning council
  state/             what runs leave behind: results, logs, lessons (ignored by git)
.claude/
  rules/_kit/        the kit's rule (branches, commits, pull requests), generated
  rules/             your project's rules; awkit init starts you with a set to tighten
  skills/            the ticket format, the failure analysis, the release check
CLAUDE.md, AGENTS.md   what agents are told, generated from the configuration
docs/                  what the council writes: documents, decisions.md, plans/
<repo>/docs/           the engineering documents of a repo, written by the council too
gamedata/              a game's numbers and copy, for Luban (godot-go, with --scaffold)
.github/workflows/     CI, one workflow per repo, generated from the configuration
```

A CI workflow follows the configuration until you delete the comment at its top; from then on it is yours. Your own rules, skills and local Claude Code settings are never written over.

## Commands

| | |
|---|---|
| `awkit init` | set a project up |
| `awkit connect` | put the project on GitHub: a private repository made with your `gh` (or yours, `--remote`), the release and integration branches pushed |
| `awkit doctor` | check everything a run needs, and say how to fix what is missing |
| `awkit generate`, `awkit validate` | after the configuration changed: write the guides and the CI workflows again; check the file |
| `awkit plan` | plan with the council; `say` and `pause` while it meets; `awkit plan approve <plan>` creates the tickets |
| `awkit gamedata` | check the game data (`check`); print the copy or the tables for a person to review (`review copy`, `review tables`) |
| `awkit create-task` | add one ticket by hand |
| `awkit run` | work through the open tickets (`--issue N` for one, `--dry-run` for the checks only) |
| `awkit status` | where the work is |
| `awkit ui` | set projects up, follow the work and make plans in a browser |
| `awkit stop` | ask the run to stop |
| `awkit events`, `awkit lessons` | what a run did; what the reviews taught |
| `awkit calls` | every call to an AI model, by the engine, the council or anything else: what for, the model, the time, the tokens and the cost (`show`, `stats`, `--json`) |
| `awkit verdicts` | what the guardrails found, of every run; `allow` lets a piece they stopped through |
| `awkit upgrade` | bring a project's kit files up to the installed version |
| `awkit reset` | clear what earlier runs left behind |
| `awkit image` | the image the agents will run in, in container mode: show it, `build` it |
| `awkit login status` | which logins of this computer's Claude Code and Codex container mode borrows for its agents |
| `awkit provider` | what the council, the judge, the triage, the interpreter and the distiller may ask instead of the Claude CLI (agy, other vendors' APIs): list them, `try` one |
| `awkit uninstall` | take AWK out of a project |

`awkit help <command>` says more; `awkit help --all` lists every command.

## Configuration

`.ai/config.yaml`. A new project's file is this short, and a key that is left out has its default:

```yaml
version: "1.4"

project:
  name: "demo"
  type: "monorepo"              # or single-repo

repos:
  - name: backend
    path: backend/
    type: directory             # root | directory | submodule
    language: go
    verify:                     # what the implementer and the review run
      build: "go build ./..."
      test: "go test ./..."

git:
  integration_branch: "develop" # pull requests are merged here
  release_branch: "main"        # the same branch, in a project with one trunk

rules:
  custom: [backend]             # .claude/rules/backend.md

agents:
  implementer:
    backend: codex              # who writes the code; or claude-code

review:
  score_threshold: 7
  merge_strategy: squash
```

After changing it, `awkit generate` writes the guides and the CI workflows again, and `awkit validate` checks the file. It also names the keys in the file that nothing reads, so a setting that does nothing does not pass for one that does. Every key is described in [docs/user/configuration.md](docs/user/configuration.md).

## Upgrading

```bash
awkit check-update     # is a newer awkit out
awkit upgrade          # bring this project's kit files up to the installed awkit
```

`awkit upgrade` keeps your configuration, rules and skills, and commits what it changed. A project set up by an earlier awkit keeps its files elsewhere (`.ai/config/workflow.yaml`, `.ai/rules/`, `.ai/skills/`); the upgrade moves them, and `awkit upgrade --dry-run` shows every step first.

## Documentation

| | |
|---|---|
| [Getting started](docs/user/getting-started.md) | the first run, step by step |
| [Configuration](docs/user/configuration.md) | every key of `config.yaml`, and the roster |
| [The workbench](docs/user/workbench.md) | `awkit ui`: the work in a browser |
| [Skills and rules](docs/user/skills.md) | what agents are told, and how to add your own |
| [Troubleshooting](docs/user/troubleshooting.md), [FAQ](docs/user/faq.md) | when something does not work |
| [Architecture](docs/developer/architecture.md), [Contributing](docs/developer/contributing.md) | how awkit itself is built |

The documents under `docs/` are written in Traditional Chinese.

## License and security

[Apache License 2.0](LICENSE). Vulnerabilities are reported as [SECURITY.md](SECURITY.md) says; the repository is watched by [OpenSSF Scorecard](https://securityscorecards.dev/viewer/?uri=github.com/silver2dream/ai-workflow-kit).
