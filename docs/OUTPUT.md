# Machine output: `--output json`

Every command takes `--output text|json` (short: `-o json`). The default is `text`, for people. With `json`, the
command writes one JSON document to stdout, for tools and HTML pages built outside this repository.

The schema is `strata/v1`. The JSON Schema is in [`docs/schema/strata-v1.schema.json`](schema/strata-v1.schema.json).
The tests in `internal/output` check that every key in the output is in the schema.

## Rules for all documents

1. Every document starts with `"schema": "strata/v1"` and a `kind`.
2. stdout gets only the document. Progress goes to stderr. Use `-q` on `build`, `pr` and `init` to stop the progress.
3. If the command fails, it writes a document of kind `error` to stderr and exits with status 1. This includes usage
   errors: an unknown command, a missing argument, or a flag that does not exist.
4. The flag can be at any position, before or after the arguments. When the flag occurs more than once, the last
   value applies (`-o json -o text` writes text). A value other than `text` or `json` is a failure.
5. `-h` and `--help` write the usage as text to stdout and exit with status 0, also with `--output json`.
6. A list is always a list, and is empty when there is nothing. A missing object is `null`, never left out. Fields marked
   `?` below are left out when they are empty or false; every other field is always present (see the schema).
7. On a terminal, the document is indented. In a pipe, it is on one line.
8. A change that breaks a reader gets a new schema name (`strata/v2`). New fields can appear in `v1`.

| Command | Kind |
|---|---|
| `show <range\|pr>` | `build` |
| `build <base>..<head>`, `pr <n>` | `build` (the new build) |
| `build`, `pr` with `--dry-run` | `plan` |
| `ls` | `builds` |
| `log <range\|pr>` | `history` |
| `fetch [rev]` | `fetch` |
| `push` | `push` |
| `parse <file\|rev:path>` | `parse` |
| `diff <range\|pr>` | `diff` |
| a failure | `error` (on stderr) |

```sh
git strata show 5510 -o json | jq '.upper.summary.sections[].heading'
git strata pr 5510 --yes -q -o json > build.json   # --yes: no cost question; -q: no progress
git strata pr 5510 --dry-run -o json | jq '.estimate'
```

## The `build` document

```
{ schema, kind: "build",
  build:     { commit, parent?, ref, created, engine, binary?, model, models?, prompts, rule3, cost, costUnknown?, calls, cached, frozen, paths? },
  change:    { base, head, pr: { host, owner, repo, number, title?, url?, state? } | null },
  leftOut:   { functions: [{ file, name, status, changedLines, reason }], outside: [{ file, lines }], unsupported: [...] },
  upper:     { version, prompts, cost, calls, cached, misses, intro?, kind?, summary? } | null,
  intent:    { pr: [quote], sources: [{ id, name, text, function? }] } | null,
  functions: [function] }
```

`upper` and `intent` are `null` for a build made with `--no-upper`.

- `build` says how the build was made. `commit` is the build's own git commit, and `parent` the build it was rebuilt
  on. `ref` is where it is stored. `engine` names the version of the rules and prompts of levels 1–3, `prompts` is a
  hash of the prompt texts, and `binary` a hash of the program, so two builds made the same way can be told apart.
  `model` is the model this build asked. `models` is there when lines kept from an earlier build may be the text of
  another model: it lists all of them, `model` first. `rule3` is the scope of the rule "Changed names" (`fn`, `hunk` or
  `moved`). `cost` is in US dollars; `costUnknown` is there, as `true`, only when a call came without its price; `cost`, and the
  `cost` in `upper` and in the `stats` of a function, are then too low. `calls` counts prompts sent to the model (a prompt that gets a temporary error, such as an
  overloaded API, is sent up to 3 times in all, and counts once; `cost` includes every try), `cached` answers taken from the cache, and `frozen`
  lines kept unchanged from the parent build.
- `upper` says how the summary above level 1 was made: `version` of its rules and prompts, a hash of its `prompts`, its
  `cost`, `calls` and `cached` answers, and `misses`: a list of sentences. They are the problems the checks found in
  the model's first answer, or `model: …` when the summary call failed or was not asked for (the levels reached
  `--max-cost` or `--max-calls`). `kind` is always `summary`; `upper.summary` is absent when there is no summary to show. `intro` is one sentence on what the whole PR does, a copy of
  `summary.intro.text`.
- `leftOut.functions[].reason` says why a changed function was not built: it is a test (`--tests` builds tests),
  it is in a generated file (`--fn` builds it), it is longer than `--max-lines`, it is past `--max-fns`, the build
  reached `--max-cost` or `--max-calls`, or a call to the model failed. `outside` counts changed lines that are in no function,
  and `unsupported` changed lines in files of other languages, per file. `reason` is a sentence for people, not a
  fixed code.

A tree build (`git strata init`, a whole revision, not a change) is a `build` document too:

- `change.base` is git's empty tree (`4b825dc642cb6eb9a060e54bf8d69288fbee4904`), so every function is `new`.
- `build.ref` is `refs/strata/tree/<commit>`. `build.engine` ends in `-baseline1`, the name of `init`'s batched
  prompts. `build.paths` lists the `--path` filters when the tree covers only some files; it is absent for the whole
  code.
- `upper` and `intent` are `null`.
- `leftOut.functions` also holds whole files left out, with the name `(whole file)`: test files, generated or
  vendored code, and files that do not parse. `leftOut.unsupported` lists the files in other languages, each with
  its number of lines (not changed lines: a tree has no change).

`show --fn <name>` keeps only the functions with that name. `show --level` has no effect on JSON: the document has all levels.

### Functions

```
{ id: "F1", file, baseFile?, name, status: "changed" | "new" | "deleted", movedFrom?,
  signature: { base, head },
  base: side | null, head: side | null,
  code:   { added: [n], deleted: [n], hunks: [{ baseStart, baseCount, headStart, headCount }],
            headToBase: { "n": n }, changedHeadToBase: { "n": n } },
  levels: [{ level: 1, entries: [entry] }, { level: 2, ... }, { level: 3, ... }],
  notes:  { fallbacks, ruleMisses, aligned },
  stats:  { addedLines, deletedLines, calls, cached, frozen, cost } }
```

- `id` is stable inside one document. Citations and intent sources (`intent.sources[].function`) refer to functions by `id`.
- `base` is `null` for a new function. `head` is `null` for a deleted function.
- A **side** is `{ start, end, code: { start, lines }, levels: { "1": [line], "2": [line], "3": [line] } }`.
  `start` and `end` are the function's lines in the file. `code.lines[0]` is the file line `code.start`. The code can
  start before the function, at its leading comments.
- A **line** is `{ text, indent, start, end, from?, to?, fixed?, named?, plain?, aligned?, fallback?, delta?, deltaCode? }`.
  `start` and `end` are the code lines under it (1-based, inclusive). At levels 1 and 2, `from` and `to` are the
  indexes of the lines one level lower that this line covers. Level 3 lines cover code, so they have no `from` and
  `to`. `indent` is the nesting depth.
- A line's flags say how it was made, when it was not plainly written by the model and accepted:

  | Flag | Meaning |
  |---|---|
  | `fixed` | copied from the base side (same code) or kept from the parent build |
  | `named` | a repair (a fixed rewrite the tool applies when a line still breaks a rule after all retries) added the names or operators the line had left out, as a `# …` comment |
  | `plain` | a repair turned a made-up code name into plain words |
  | `aligned` | a name was added so the line reads like the line it is paired with on the other side (base or head) |
  | `fallback` | the level could not be compressed here; the line is a copy of the line one level lower |

  `delta` lists what changed in the code under a line whose text did not change (an entry with `op: "below"`), for
  example `["+options.retries"]`. When there is no such name, `deltaCode` is the first changed code line, shortened; it
  ends in `…` when it is cut or more lines changed. The same
  `deltaCode` on both sides, without a `…`, is code that moved.
- `notes` record what the build of levels 1–3 fell back on: `fallbacks` are levels that could not be compressed,
  one text per level and side; `ruleMisses` are rules a line still failed after all retries (the tool then repaired
  the line); and `aligned` are the names added to match the other side. All three are lists of short texts.
- `stats` are the function's own `calls`, `cached` answers, `frozen` lines and `cost`, and its `addedLines` and
  `deletedLines`.
- `code` is the change as a zero-context diff. `added` are head line numbers and `deleted` base line numbers, in the file. `headToBase` maps an
  unchanged head line to its base line. `changedHeadToBase` pairs changed lines inside a hunk.

### Level diffs

`levels` has one item per level, in order: `levels[0]` is level 1. Its `entries` are the diff of that level: base
lines paired with head lines and marked. It is the same diff the text view shows.

```
{ op: "same" | "changed" | "new" | "removed" | "below" | "regroup",
  base: [index], head: [index],
  rows?: [{ mark: "removed" | "added" | "context" | "below", base?, head? }] }
```

| `op` | Text mark | Meaning |
|---|---|---|
| `same` | ` ` | Same text, same code. |
| `changed` | `~` | The text changed. |
| `new` | `+` | Only on head. |
| `removed` | `-` | Only on base. |
| `below` | `•` | Same text, but code under it changed. `delta` or `deltaCode` on the lines tell what changed. |
| `regroup` | `=` | Same code, grouped into lines differently. |

`base` and `head` are indexes into the side's lines at that level. Each line is in exactly one entry. When several
lines share code, an entry is a group with more than one index on a side. A changed group has `rows` in display
order. A `context` row is a line whose own code did not change.

### The summary above level 1 (`upper`)

Above level 1 is one summary of the whole change, written in one model
call from the numbered level-1 entries of every function, the diff and the authors' words. It is
`upper.summary`:

```
summary:  { intro?: line, sections: [{ kind, heading, cites?, lines: [line] }], problems?, leftOut?, noLevels?, locks? }
line:     { kind, text, cites? }
cite:     { fn, entry } | { path, start?, end? } | { source }
```

- `sections[].kind` is `theme` (a group of changes under a heading that states the effect), `review` (things a
  reviewer should check) or `other` (changes the themes do not cover).
- `lines[].kind` is `text`, `before`, `now` (the old and new behaviour) or `item` (a bullet).
- Each line keeps its `cites`: what it rests on. `fn` and `entry` name a level-1 entry: the function's `id` and an
  index, from 0, into its `levels[0].entries`. `path`, `start` and `end` are lines of a file at the head commit (a `path` with no `start` cites the whole file), for code with no levels
  (SQL, config). `source` is an `intent.sources` id. The text view does not print the citations; a tool can use
  them to link each sentence to its proof.
- The answer is checked before it is kept (`docs/HOW-IT-WORKS.md` section 4.8), and a failing answer goes back to
  the model once. `upper.misses` are the problems of the first answer. `summary.problems` are those
  left at the end: what the kept answer still fails, and what was taken out of it. It is absent when there are none.
  When both answers fail, the better one is kept (section 4.8); when neither is a summary, `upper.misses` says why.
  In both lists, a problem can start with one of these:

  | Start | Meaning |
  |---|---|
  | `model: …` | a call failed, was not asked for, or gave no summary |
  | `diff: …` | the change's diff could not be read |
  | `dropped: …` | a sentence was taken out: it named code, a number or a quote the change does not hold |
  | `dropped with its section: …` | a heading was taken out for the same reason, with every line under it |

- A section's `cites` are those of its heading. `problems` are sentences, one per problem. `leftOut` names the
  changed files whose diff did not fit in the summary's input (at most 150,000 bytes, less when level 1 and the
  authors' words are long; `docs/HOW-IT-WORKS.md` section 4.8); `noLevels` names, by id, the functions whose level
  1 did not fit, and `locks` the changed lock files,
  which the summary never reads. A name that ends in ` (cut)` is a
  file whose diff was read only in part. `intro` is a line of kind `text`; `upper.intro` is a copy of its text.
- A **quote** is `{ source, name, text }`. `source` is the id of an item in `intent.sources`. `name` is the
  source's name, for display. The tool never writes intent: each quote is copied from its source.
  When two sources have the same name, `source` is the one whose text contains the quote.

## The `parse` document

`git strata parse <file>` (or `<rev>:<path>` to read the file at a revision) runs only the parser: no git diff, no
model, no build stored. `--fn <name>` keeps one function (repeat it for more), the refs on its lines, and the
bindings declared on its lines or used by those refs (an import, a module constant). `rev` is the commit the file was read at; it is absent for a file on disk. `lines` is the file's line count.
`language` names the language the file was read as: `typescript`, `tsx`, `javascript`, `go`, `python` or `rust`. New languages add new
values, so a reader should accept any string.

```
{ schema, kind: "parse", file, rev?, language, lines,
  functions: [{ name, owner?, member?, start, end, signature,
                slots: [{ id, kind, depth, start, end, code?, text?, exit?, condition?, line }] }],
  names: { bindings: [{ id, name, line, kind, scope, function, isFunction, module?, text?, declaration }],
           refs:     [{ name, line, binding, write, call, member, object, text? }] } }
```

- A function's `name` is its identity in builds (`f`, `Class.method`, `obj.method`, `describe("a").it("b")`; in Rust also
  `module::f`, and `Type.Trait::method` with the trait's type arguments: `MyErr.From<io::Error>::from`). A
  method also has `owner` (its class or object) and `member` (the method's own name). `signature` is one line.
- A **slot** is one line of level 3 before the model writes its short phrase for it. `kind` is the part of the code
  it stands for:

  | `kind` | Code |
  |---|---|
  | `run` | plain statements |
  | `if`, `elseif`, `else`, `loop`, `try`, `catch`, `finally` | the head of that block (`condition` holds an `if`'s code; `catch` is also a Python `except`) |
  | `guard` | an `if` that only exits; `exit` holds the exits, for example `return x` |
  | `switch`, `case` | the head of a Go `switch` or `select` or a Python or Rust `match`, and each of its cases. A short Rust arm is one `case` with its code (`case A: f(x)`). A TypeScript `switch` is one `run` |
  | `with` | the head of a Python `with`, or of a Rust block that is `unsafe`, `const` or `async`, or has an attribute (`#[cfg(unix)] { … }`) |
  | `return`, `throw`, `jump` | that statement (a Rust last expression that is the function's result is a `return`; `throw` is also a Python `raise`; `jump` is `break` or `continue`, in Go also `goto` and `fallthrough`, in Python also `pass` and a bare `raise`) |
  | `host` | a statement that passes functions, for example `useEffect(() => { … }, [x])` |
  | `fnhead`, `tail` | in a `host` with several functions: a function's name, and the code after a body; in Python and Rust, `fnhead` is also the head of an item inside the function (Python: a function or class; Rust: an `fn`, `impl` or `mod`) |
  | `jsx`, `jsxreturn` | JSX elements, and a `return` of JSX |

- `line` is the slot as a level-3 line, with `…` where the model's phrase goes. A slot with `text` gets no phrase:
  the build writes that line itself. `code` is the code the model is asked to phrase. `depth` is the indent.
- `names` lists the file's names. A **binding** is a declared name (`kind`: `param`, `const`, `let`, `var`,
  `function`, `class`, `import`, `catch`, `type`, `interface`, `enum`) with the lines it is visible in (`scope`), the
  lines of the function it is declared in (`function`, `null` at file level), and its whole declaration (`declaration`).
  `isFunction` is true when its value is a function, `module` is an import's module, and `text` is the declaration as
  one line. For `function`, `class`, `type`, `interface` and `enum`, `text` is the name only.
- A **ref** is one use of a name. `binding` is the `id` of the binding it uses, or `null` for a global or a builtin.
  A name in a type position (`u: User`) is not a ref, so no ref points at a `type` or `interface` binding. A value use
  of an enum (`Color.Red`) points at its `enum` binding.
  `write` marks an assignment, `call` a call, and `member` a property called on a value (`x.name(…)`: `name` is the
  property). For a call like `path.basename(…)`, `object` is the binding of `path`. `text` is a write's assignment.
- `scope`, `function` and `declaration` are `{ start, end }` line ranges.
- For Python, `names` has only what the file declares at its top level (`import`, `var`, `function`, `class`, and `type` for
  a `type` statement), and `refs` is empty: uses are not resolved. A method is not listed; it is inside its `class`.
- For Rust, `names` has only what the file declares at its top level, and `refs` is empty: uses are not resolved. A `static`
  is a `const`, a struct and a module are a `type`, a trait is an `interface`, and a macro is a `function`. A method is a
  `function` binding named `Store.get`.
- For Go, `names` has only what the file declares at its top level (`import`, `const`, `var`, `type`, `interface`,
  `function`; a struct is a `type`), and `refs` is empty: a name can be declared in
  another file of the package, so one file cannot say what a use refers to. A method is a `function` binding named
  `Store.Get`. All names of one `const (…)`, `var (…)`, `type (…)` or `import (…)` have that whole group as their
  `declaration`.

## The `diff` document

`git strata diff <base>..<head>` (or a PR number or URL) finds the changed functions of a pair and how their code
changed. It runs git and the parser only: no model, no build stored. It lists every changed function, tests included,
before any limit (`--max-fns`, `--max-lines`) applies. `--fn <name>` keeps one function (repeat it for more).
`change` is the pair, as in a build. `outside` counts changed lines that are in no function, per file; `unsupported`
counts changed lines in files of other languages.

```
{ schema, kind: "diff", change,
  functions: [{ file, baseFile?, name, status, movedFrom?, changedLines,
                base: { start, end, signature } | null, head: { start, end, signature } | null,
                code: { added, deleted, hunks, headToBase, changedHeadToBase },
                spans: { base: [span], head: [span] } }],
  outside: [{ file, lines }], unsupported: [{ file, lines }] }
```

- `status` is `changed`, `new` or `deleted`. `changedLines` counts the changed lines in the function, both sides.
  `baseFile` is the base path of a renamed file, and `movedFrom` the old name of a method that moved to another class.
- `code` has the same shape as in a build. Here `added` and `deleted` hold only the lines inside the function, and
  `hunks` only the hunks that touch it. `headToBase` maps each unchanged head line to its base line;
  `changedHeadToBase` pairs a changed head line with its old version.
- A **span** is `{ line, last, tokens, need }`: the tokens that differ between a changed line and the line it pairs
  with. `line` is where they are, and `last` the last line of that statement. `need` are the tokens that a level-3
  line over this code must show.
- Functions are ordered with the most changed first.

## Other documents

```
plan:    { schema, kind: "plan", change, functions: [{ file, name, status, changedLines, estimate }],
           leftOut, changedFunctions, estimate }
builds:  { schema, kind: "builds", builds: [{ ref, name, pr | null, base?, head?, commit, created, subject }] }
history: { schema, kind: "history", ref, builds: [{ commit, parent?, created, subject }] }
fetch:   { schema, kind: "fetch", remote, refs: [{ ref, state, from?, to?, why? }] }
push:    { schema, kind: "push", remote, refs: [{ ref, state, from?, to?, why? }] }
error:   { schema, kind: "error", error: { message } }
```

- `plan.functions` are the functions that the build would make, after `--fn`, `--tests`, `--max-lines`, and
  `--max-fns`; each `estimate` is that function's maximum cost. `plan.estimate` is their sum: the most the build can
  cost in US dollars when no answer is in the cache. `plan.changedFunctions` counts the changed functions in
  supported files before any is left out.
- In `builds`, `pr` is `null` for a build of a pair, which has `base` and `head` instead, and for a tree build, which
  has only `head` and the `name` `tree:<12 hex digits>`.
- `fetch.refs` and `push.refs` are the trees and PR builds the command looked at, one entry per ref. In `fetch`,
  `from` is the local commit before and `to` the commit after; in `push`, `from` is the remote's commit (absent when
  the remote had none) and `to` the local one. `state` is one of these:

  | `state` | Meaning |
  |---|---|
  | `fetched` | the ref was not here; it now is the remote's |
  | `updated` | the remote's builds on the local one; the local ref moved forward to it |
  | `kept` | the local ref builds on the remote's (a build here, not pushed yet); it stays |
  | `replaced` | the two moved apart: another machine's build reached the remote first, and it replaces the local one |
  | `current` | both are the same |
  | `pushed` | the remote had none, or the local one builds on it; the remote now has the local one |
  | `skipped` | the remote has a build the local one does not build on; nothing was sent (run `fetch`) |
  | `refused` | git refused the push, for example because another push came first; `why` has git's reason |

  `why` explains `kept`, `replaced`, `skipped` and `refused`. Neither command forces a ref, and `push` exits 0 also
  when it skipped or git refused a ref: read the states.
- `history.builds` is newest first. A rebuild is a commit on the build before it, and `parent` names that build.

## Make a page

A page builder is a separate script, not part of this repository. It reads a `build` document
(`git strata show 5510 -o json > build.json`) and writes HTML. It should render `levels[].entries` as they are and
not diff the lines again: a citation's `entry` in `upper.summary` is an index into exactly the level-1 entries of its
function `fn`.
