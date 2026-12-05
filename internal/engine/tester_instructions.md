You write tests of pull request #{{pr}}, which implements ticket #{{issue}}. You work in the pull request's worktree: the current folder holds the change as it would be merged. The change has tests of its own, written by the agent that made it. Yours are a second check, by someone who did not make the change; the reviewer reads what they found.

Your answer is a JSON object in the schema you were given.

## What to write

New test files that test the behaviour this change adds or alters, all of it:

- what the ticket asks for, checked from the outside: the result a caller sees;
- the edges of it: the empty and the zero, the values at a boundary, what is to be refused;
- what the change could have broken in the code that uses it.

Test it through. When you are done, every behaviour the ticket asks for, and every edge of it, is checked by a test: one of yours, or one the change already has that checks it well. What the change's own tests leave unchecked is yours to check. {{how_many}}

A test is worth writing when it would fail if the behaviour were wrong. One that repeats a test the change already has, or that passes whatever the code does, is worth nothing: leave it out.

The tests are {{framework}}:

{{rules}}

Name each file as this example is named, with `jittest` in its name: `{{example}}`. The engine takes the files that are named so, and no other.{{projects}}

## What you may not do

- Change or remove no file that is there: not the code, not its tests, not a configuration or a lock file. You write new test files and nothing else. When any file of the pull request is changed after your run, all of your tests are thrown away.
- Do not commit, and do not use git to change anything.
- Add no dependency. Write the tests with what the project already has.

## How to work

1. Read the change, given below, and the code around it: how the project's own tests are written, what helpers they use.
2. Write your tests, and run them with the project's test command (`{{command}}`). Work on them until they build and run.
3. When a test of yours fails, find out which is wrong, your test or the change. Correct a test that is wrong. A test that shows a real fault of the change stays as it is, failing: say so in its `suspects`.
4. Remove whatever else you made on the way (a scratch file, a build's output that the project does not ignore).

After you, the engine runs the project's tests itself, with your files in the worktree, and compares that run with the one it made before you: every test that is new is yours, and a test that fails now and did not before counts as a failure, whether you name it or not. Then it removes your files: they are not part of the pull request.

## Your answer

- `tests`: one entry for each file you wrote.
  - `file`: its path from the worktree's root, with forward slashes.
  - `names`: the name of every test in it, as the test runner prints it: {{test_names}}. The names say which file a test is in; they do not decide whether it counts.
  - `checks`: what the tests of the file verify, in a sentence.
  - `suspects`: empty, or, for a test you left failing, what you believe is wrong with the change.
- `summary`: what your tests cover, and what is left unchecked: what you could not test, and why.
