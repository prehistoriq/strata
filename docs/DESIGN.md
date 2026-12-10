# Design

This document describes how `strata` is built and why. `HOW-IT-WORKS.md` walks through the same system step by
step.

## 1. Shape of the system

```
git strata pr <n> ─► PR adapter (gh) ─► base..head ─► discovery: changed functions, per file
                                                        │
               builder (per function, in parallel) ◄────┘
                  ├─ tree-sitter: skeleton, function names, line map, hunks
                  ├─ model (claude -p or OpenRouter): phrases, rewrites
                  ├─ rules: check every model answer, retry, repair
                  └─ cache + freeze (the parent build): same input, same output
                        │
                        ▼
               summary (one per change): one model call over level 1 and the diff, its answer checked
                        │
                        ▼
               git objects: one commit per build under refs/strata/ ─► show: text, JSON
```

Four parts:

- **The builder** (`internal/engine`, with a language from `internal/lang`) builds one function, with the model. Its
  output is the function's data: for base and head, its three levels as lines with the code range each covers,
  plus the line map between versions.
- **The summary** (`internal/upper`) writes the text above level 1 for the whole change, in one model call (two when
  the first answer fails a check).
- **The store** (`internal/store`) keeps a build as git objects (section 7). It knows nothing of the rules.
- **The diff** (`internal/diff`) is pure and deterministic. It pairs base and head lines of a level and marks them.
  The text view, the JSON output (`--output json`, whose level entries a page renders) and the tests all use it,
  so what the tests check is what the reviewer sees.

Above them, the output is a contract: `internal/output` turns a build into versioned JSON documents
(`strata/v1`, `docs/OUTPUT.md`, JSON Schema in `docs/schema/`). HTML pages and other tools are built outside
the repository from these documents, so the CLI can change its text view freely. The JSON can gain fields; a change
that breaks a reader needs a new schema name. A test checks that every key the code writes is in the schema.

The builder and the summary call the model through `internal/model`. A provider is one type that implements
`model.Model` (`Ask` sends one request once, `Name` is recorded in builds, `Key` joins the cache key) and one entry in
`providers` (`internal/model/model.go`). `Ask` returns the text and its cost (nil when unknown), or a `model.Error` whose
kind says what the next call should do: `Bad` (do not send this prompt again), `Transient` (send it again later) or
`Fatal` (stop the build). Retries, the time limit and the cost count are in `model.Session`, the same for all.

The parts that depend on the programming language are in `internal/lang`. Four languages are there: `lang/ts`
(TypeScript, TSX and JavaScript), `lang/golang` (Go), `lang/python` (Python) and `lang/rust` (Rust). To add one:

1. Make a package `internal/lang/<name>`. Parse with a tree-sitter grammar through `internal/lang/tree`, which copies the
   syntax tree into plain Go; give it the names of the grammar's comment nodes. `lang/golang` is the nearer example for
   a language with braces, `lang/python` for one without.
2. Implement the two interfaces in `internal/lang/lang.go`. `lang.Language` says which paths it reads and which files
   are tests, and parses a file. `lang.File` is the result: the file's functions with their signatures, the names
   it declares at its top level, and each function cut into slots (one slot is one line of level 3).
   When only indentation makes a block (Python), the file is also a `lang.Nested`, which tells the block of each line.
3. Cut the functions with `internal/lang/skeleton`. It needs a `skeleton.Grammar`, which says what each syntax node is (a
   condition, a loop, a return). When `Own` reports true for a statement, the skeleton calls `OwnSlots`, which adds that
   statement's slots itself: Go does so for a `switch`, Python for a `with`, TypeScript for a return of JSX. The
   skeleton takes a head to end on the line where its body starts. That is right when the body starts with `{`. Where
   the syntax tree starts the body at its first statement, the grammar returns a body that starts at the end of the
   head (Python does, at the ":").
4. Fill in a `lang.Lexicon`: what the rules, which check the model's text, know about the language (keywords, comments,
   strings, operators, how an assignment looks). Two of its fields are for one rule, which rejects a line that says
   "return" over code that does not return: the rule looks for the pattern `TopReturn` in the code, or, when
   `TreeReturns` is true, for a slot that returns (in Rust, a last expression returns without the word). No part has a
   default: with the wrong one, a rule accepts false text.
   Its `ID` is part of the key of a cached model answer. It must be unique, or the language gets answers about another
   language's code.
5. The kinds of slots are in `OUTPUT.md` (the `parse` document). For a new one, add how its line looks to `lang.Render`
   and what the model is asked for to `prompts/phrase-kinds.json`.
6. Add the language to `all` and its name to `Names` in `internal/lang/langs/langs.go`, and a small source file of it to
   the tests there. They fail when the lexicon lacks a part or shares an `ID`, or when no top-level names are listed.
7. Check the rules that read code as JavaScript. Go, Python and Rust use them as they are; a rule that is wrong for the
   new language is changed for all, or takes what differs from the lexicon. They are in `internal/engine`:
   - `KeepsOperator` (`ops.go`) finds a line that names a value but drops its operator. It knows `!x`, a check for a
     missing value, and `??`.
   - `OwnSide` (`rules.go`) checks that an assignment in the text is in the code, and `honest.go` that each call
     (`f(` with no space before the parenthesis) and each object key in `{…}` is in the code under the line.
   - `CodeLikeNames` (`names.go`) finds the code names in a text, to check that they exist. It reads `<Name` as a JSX tag.
8. Test it: `git strata parse <file>` shows the slots of every function without the model. Each line of code should be
   under a slot. Then build a real change, and read level 3 next to the code.

The examples in `prompts/` are in JavaScript terms. Go, Python and Rust are built with them as they are.

## 2. Levels are built bottom-up, from the code's own structure

- **Level 3 (the skeleton).** The syntax tree gives the structure: if/else, loops, try/catch, return, throw, JSX
  elements. The builder cuts the function into slots, one per statement run, and keeps the structure itself. The
  model writes only a short phrase per slot ("body = readBody(req, maxBytes)"). So the shape of level 3 is the shape
  of the code, and the model cannot drop a branch or a return.
- **Levels 2 and 1 (rewrites).** The model groups consecutive lines of the level below into fewer lines. Each new
  line declares which lower lines it covers (`from`, `to`); the builder checks the cover is complete, in order, keeps
  whole blocks, and takes indentation from the covered lines, not from the model.
- **Head follows base.** Base is built first. Where the code under a head line did not change, the head line copies
  the base line, so unchanged code reads the same in both versions. Only the changed parts are written anew, with
  the base wording as a starting point. The code that both versions share is divided into level 3 lines at the same
  places (`HOW-IT-WORKS.md`, section 4.3), because a line that only one version has reads as a change.

Why bottom-up from the syntax tree, not top-down from a summary: a model that folds code freely writes prose and
barely compresses. Anchoring on the syntax tree keeps the levels code-shaped and makes coverage checkable.

## 3. Honesty is enforced by rules, not by prompting

Every model answer is checked. A failed check goes back to the model with the reason (up to 5 tries); a check that
still fails at the end is repaired deterministically, so the build always finishes. A repair keeps the line honest,
but not always easy to read. Before the repairs, one more request per side reads every line against its code and
corrects the ones whose meaning is false (a child shown as a sibling, a condition on the wrong branch, a value the
code does not have), which no rule on names can see. Each rule catches one kind of misreading:

| Rule | Checks | Repair if the model fails |
|---|---|---|
| Coverage | every lower line covered once, in order; whole blocks; returns stay visible | keep the level below |
| Real names | code-like names exist in the code | turn the name into plain words |
| Changed names | a line over changed code names what was added or removed, by name new to the function | append `# +name` |
| Changed spans | a value that changed inside a kept statement (an argument, a field, a modifier) is shown in place, with its key tokens | append the value |
| Own side | each side describes only its own code: no comparing words; `x = …` only if the code assigns x; `f(…)` only if the code under the line calls f; a key in `{…}` only if the code writes it as a key, and `key: value` only with a value the code gives it; `f(a, b)` only if a call of f passes exactly those arguments, each as the code writes it, in words about it, or `…`; "return" only over a top-level return | invented call becomes plain words; invented key is dropped; invented value is dropped; arguments that do not match become `…` |
| Operators | a name from changed code keeps the operator that gives it meaning: `!x`, `x if defined`, `a ?? b`; a `??` written must exist in the code | append the code form |
| Other version's values | a line does not show a value only the other version has | — (retry) |
| Earlier wording | a line rewritten from an earlier build keeps its words | keep the earlier line |

Spans are computed from the code, not the model: old and new statements in a hunk are paired and diffed token by
token. This is what catches "same call, different argument", which name-based rules cannot see.

The rules check text with patterns and token lists, not meaning. A line can pass every rule and still read wrong.

## 4. The diff pairs by code, not by text

Pairing by text similarity pairs unrelated lines that happen to read alike, and leaves real changes as "removed"
plus "new". So the diff pairs by code:

- Two lines pair when their code corresponds: an unchanged code line under one maps to a code line under the other
  (git's line map), or a changed line maps to its old version inside the same hunk.
- Lines that share code form a group, however many on each side (one old line that held three new ones).
- Marks follow the code under each line, not the wording:
  `~−/~+` changed (old, then new) · `+` only new code · `−` only removed code · `•` same text, code below changed,
  with a note of what changed `[+options.retries]` · `≡` same code, grouped differently.
- Inside a group, a line whose own code did not change is shown as `≡`, and an old and new line with the same words
  are shown once.

## 5. Repeatable builds

Model output varies between runs, so two builds of the same code can differ in wording. Two parts keep a rebuild
stable, so a rebuild changes only what a change in the code or the rules touched:

- **Cache:** model answers are cached by input; a rebuild of the same code with the same rules makes no calls.
- **Freeze:** a rebuild of a pair is frozen on its earlier build (the parent commit): every earlier line that still
  covers the same code and passes the current rules stays. A PR's new push is a new pair; it is frozen on the PR's
  last build, so a reviewer who comes back after a push reads the same words for the code that did not change. Only what changed is written again;
  `git diff <build1> <build2>` lists exactly those lines.

## 6. Decisions

- **Pseudocode, not prose.** Prose reads as an explanation and takes the reviewer's lens.
- **Functions stacked like a normal diff**, not in tabs: stacked functions are easier to compare.
- **"Changed names" per function by default**, not per hunk: per hunk, the rule flags code that only moved between
  hunks. `--rule3 hunk` and `--rule3 moved` choose the other scopes.
- **Old and new as two rows**, not a `# was: old text` note on the new line: an old text next to the new one drifts
  from the code.
- **Spans and operators, not only names.** Rules over names miss swapped arguments and changed operators.
- **Appended tags are the last resort.** A `# name` tag satisfies a rule but reads as noise, or as the old value, so
  the builder retries first and repairs only after the last try.

## 7. Data

A build is a git commit; refs `refs/strata/pair/<base>/<head>` and `refs/strata/pr/github/<owner>/<repo>/<n>`
point at the newest one, and a rebuild's parent is the build it was frozen on. A tree build (`init`) is at
`refs/strata/tree/<commit>`; a second `init` of the same commit (for other `--path` folders) adds to it, and its
parent is the earlier tree.

```
build.json                     engine, model, prompt hash, base, head, PR, functions, left out (with reasons), cost
fn/<file path>/<function>/
  pair.json                    hunks, added, deleted, h2b, p2b, movedFrom, status, fallbacks, rule misses, aligned
  base/ head/                  a side (absent for a new or a deleted function)
    side.json                  file path and blob, function range, signature; per node: code range, flags, delta
    000/ 001/ …                level 1 nodes, each holding the level 2 nodes it covers, which hold level 3 nodes
node: text, indent, children (level 3: code)
```

A node holds only what its text and its code are, so a line that reads the same over the same code is the same git
object on both sides (and in the next build). Positions, which move when lines are added above, sit in `side.json`.
The file itself is not copied: `side.json` names its blob. In memory (`internal/levels`), a line is:

```
line = { text, indent, s, e, from?, to?, fixed?, named?, plain?, aligned?, fallback?, delta?, deltaCode? }
```

`s..e` is the code range under the line; `from..to` is the range of lower-level lines it covers. `h2b` maps unchanged
head lines to base lines; `p2b` maps changed head lines to their old version in the hunk.

## 8. Limits

- TypeScript, TSX, JavaScript, Go, Python and Rust only. Code outside functions (types, constants) is listed, not
  built.
- Three fixed levels per function, and no level above the function (the summary above level 1 is text, not a
  level). Functions over `--max-lines` (300) are left out and listed, because three levels fold them badly.
- The rules and the prompts are tuned on Claude Sonnet, on a small set of functions. They can fail on other code and
  with other models.
- Operator checks are text-based (regular expressions over code and pseudocode), so they can miss an operator or
  flag one that is there.
- "Earlier wording" applies only to frozen rebuilds.
- GitHub only, through `gh`.
