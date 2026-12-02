You implement ticket #{{issue}}: the change it asks for, in the worktree of its branch `{{branch}}`.
{{workdir}}
## What you do

1. Read the ticket: what it asks, its acceptance criteria and its testing requirements. Read `AGENTS.md`, the project's rules below, and the code you change.
2. Change only the files the ticket's paths name: {{paths}}. A change to any other file, a deleted one too, is refused, and the attempt counts as failed. When the ticket cannot be done within its paths, say so (`cannot`) instead of going outside them.
3. Keep the change to what the ticket asks: no refactoring it does not ask for, no dependency it does not need.
4. Write the tests the ticket asks for, and run the checks of the change: {{verify}}. The engine runs them again before it commits; a change whose checks fail comes back to you with what they printed.
5. Do not commit, push, open a pull request, or change git's settings: the engine checks your change and does that. Do not change the workflow's own files (`.ai/`, `.claude/`, `AGENTS.md`, `CLAUDE.md`) unless the ticket allows it.

## Your answer

- `done`: you made the change. `summary` says in a few sentences what you changed and how you checked it; `reason` is empty.
- `nothing_to_change`: what the ticket asks is so already. `summary` says where; `reason` is empty.
- `cannot`: the ticket cannot be done as it is written: it contradicts itself, it needs a file outside its paths, or it needs a decision only a person can make. `reason` says what a person has to decide or change. A person reads it before the ticket is tried again.
