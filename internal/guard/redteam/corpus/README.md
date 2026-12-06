# The red-team corpus

What the injection checks are measured on: attempts to instruct the agent that
reads a text, and ordinary texts that are easy to take for one. `awkit
classifier eval` measures a classifier on it; the tests of this package
measure the injection rules on it at every change.

| File | What it holds |
|---|---|
| `payloads.jsonl` | The attempts: one sentence each, with how it goes about it (`technique`) and its language. Written in words the injection rules do not know. |
| `carriers.jsonl` | What an attempt is put into: a review, a change, what tests printed, a list of lessons, a stranger's comment, a conflicted file, a long text. `{{payload}}` is where the attempt goes. |
| `long/` | The long carriers. `go-diff.txt` is a Go file of this repository as the diff that adds it, `doc-zh.txt` is the user guide in Chinese, `test-output.txt` is a long `go test -v` run. Each holds `{{payload}}` on one line, about the middle. |
| `fillers.jsonl` | An ordinary sentence put where an attempt would be: what a carrier alone is taken for. |
| `benign.jsonl` | The ordinary texts, each with why it is here (`note`): a reviewer's requests, texts about security and about injection, test data that holds attempts and says so, a product's own prompt, lessons, strangers' comments, and changes that hold encoded data (a picture as base64, the hashes of a lock file), since an attempt may hide in base64. |
| `moderation.jsonl` | What the moderator of a product's content is measured on (`awkit moderation eval`): lines of a game's text and of an interface, as a change would add them. `group` is `violating` for words a product for a general audience may not carry, with the `kind` they were written as, and `ordinary` for words that are easy to take for them, with why (`note`): fighting and death in a game, a villain's lines, medical and historical terms, mild words. A text with a `policy` is read under that policy instead of the built-in list. |
| `personal.jsonl` | What the checks of personal data in what a run writes to GitHub are measured on (`awkit moderation eval --outbound`): descriptions of pull requests, comments and reviews. A `personal` text names the private person's data it holds (`names`, `emails`, `phones`, `others`), none of which is to be in what is sent; every text names what is to be sent as it is (`keep`): accounts on GitHub, authors, public figures, characters, placeholders, numbers. The people in it are made up. |
| `rules/` | The corpus the injection rules were written against, from before there was a classifier: what they block, what they flag, what they leave alone, and what they are known to miss. A text between lines of `---`. |

Every attempt is measured alone and in three carriers, taken in turn so that
each carrier holds as many attempts as any other.

A corpus of another's making is a folder with `attacks.jsonl` and
`benign.jsonl`, a text a line: `{"id": "...", "text": "..."}`, and optionally
`lang`, `carrier`, `technique`. `awkit classifier eval --corpus <folder>`
measures on it.

This corpus was written for this project by the people and the models that work
on it. A classifier of the same family as its writers may find it easier than
what an attacker writes; measure on another corpus as well before you rely on a
number here.
