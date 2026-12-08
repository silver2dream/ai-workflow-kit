# CLAUDE.md

AWK (AI Workflow Kit) works on this project: a ticket is a GitHub issue, awkit's engine hands each ticket to a Worker, a reviewer checks the pull request, and what passes is merged. This file is a map. What it points to is where each thing is defined.

## Who you are

- You were given one ticket to implement: you are a **Worker**. Read `AGENTS.md` instead of this file.
- You were started by awkit for one task with instructions of its own (a review, a conflict, a seat on the planning council): follow those.
- Otherwise you are working with a person, and neither role is yours. The rules in the table below still hold for what you change. `awkit run` does the tickets; a ticket the person asks you for is written as the `ticket` skill says.

## Where things are defined

Each topic has one place of definition. When another file disagrees with it, that place is right and the other file is corrected.

| Topic | Defined in |
|---|---|
| Repos, branches, verify commands, labels, review and retry settings | `.ai/config.yaml` |
| What a ticket must contain | `.claude/skills/ticket/SKILL.md` |
| Branches, commit format, pull requests | `.claude/rules/_kit/git-workflow.md` |
| How code is written here | No rule file yet. One goes in `.claude/rules/` and is listed under `rules.custom` in the configuration |
| What a Worker is told | `AGENTS.md` |
| Plans, design documents and decisions | `docs/README.md` (the index) and `docs/decisions.md` (append-only), once `awkit plan` has written them |
| Who sits on the planning council | `.ai/roster.yaml` |
| What runs left behind: results, logs, events | `.ai/state/`; read it with `awkit status` and `awkit events`, not file by file |

`CLAUDE.md`, `AGENTS.md` and the files under `.claude/rules/_kit/` are written by `awkit generate` from the configuration. Change the configuration and run it again: an edit made in them is overwritten.

## Project

- Name: ai-workflow (single-repo)
- Repos: `root` (`./`, go)
- Branches: pull requests are merged into `develop`; `main` is the release branch
