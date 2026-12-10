# How it works

This document is written in ASD-STE100 Simplified Technical English. It tells how the system works. For the
reasons behind the design, read `DESIGN.md`.

The system is the command `strata`. Git runs it as `git strata` when it is on the `PATH`. The code is in Go.

## 1. Purpose

The system helps a reviewer understand a pull request (PR) before the reviewer judges it.

For each changed function, the system makes pseudocode at three levels. Level 3 is near the code. Level 1 is the
shortest. Each level is a short program that uses the names of the real code.

The system reads TypeScript, TSX, JavaScript, Go, Python, and Rust.

The system shows the old version and the new version of each level as a diff. The reviewer opens a line to see the
level below it. The lowest level is the real code.

The system does not explain the code. It does not tell if the code is correct.

## 2. Terms

| Term | Definition |
|---|---|
| base | The version of the code before the PR. |
| head | The version of the code after the PR. |
| level | One pseudocode version of a function. Level 3 has the most detail. Level 1 has the least. |
| line | One line of pseudocode. Each line covers a range of code lines (`s` to `e`). |
| slot | One part of a function at level 3: a run of statements, a condition, a loop head, a return, or a throw. |
| hunk | One block of changed code lines, as git shows it. |
| changed line | A code line that the PR added (in head) or removed (in base). |
| span | A run of tokens that differ between an old statement and its new version, for example `DEFAULT_TIMEOUT` → `timeoutMs`. |
| model | The language model that writes the pseudocode text. Section 3.1 tells how the system calls it. |
| rule | A check that the builder applies to each line that the model writes. |
| repair | A fixed change that the builder makes when a line still breaks a rule after all retries. |
| mark | The sign in front of a line in the diff: `~−`, `~+`, `+`, `−`, `•`, `≡`. |
| group | Old lines and new lines that share code. The diff shows them together. |
| cache | A file that keeps each model answer. The same question gets the same answer again. |
| freeze | A build mode that keeps the lines of an earlier build where they are still correct. |
| build | The levels of all changed functions of one pair (base, head). One build is one git commit. |
| rebuild | A build of a pair that has a build, or of a PR that has a build. The earlier build is its parent commit, and its lines are frozen. |
| entry | One row of a function's level-1 diff: a level-1 line of base and of head, paired, with its mark. |
| summary | The text above level 1 (section 4.8): a short account of the whole change for a reviewer, written in one model call from the level-1 entries, the diff and the authors' words. In the JSON it is `upper.summary`. |
| citation | A reference at the end of a summary sentence to what it rests on: a level-1 entry (`[F3#2]`: the second entry of function F3), lines of a file (`[path:12-30]`), a whole file (`[path]`) or an author source (`[S2]`). The builder checks citations and keeps them in the JSON; the text does not show them. |
| source | Text the authors wrote: the PR title and body, commit messages, changed doc comments (`intent.sources`, `S1`, `S2`, …). |

## 3. Inputs and outputs

The command needs these inputs:

1. A git repository. The command uses the repository of the current folder. For a PR of a different repository,
   the command makes a copy of that repository in `~/.cache/strata/repos/`.
2. A pair of commits: `<base>..<head>`, or a PR. For a merged PR, the base is the first parent of the merge commit.
   For an open PR, the base is the merge base of the PR and its target branch.

The command finds the changed functions itself (section 4.1). For each function, it makes the three levels of base
and of head. It keeps the result in the repository as git objects (section 7).

The command shows a build as text (`git strata show`). For tools, every command can write JSON. This option
controls the output of every command:

| Option | Use |
|---|---|
| `--output text` | Text for people. This is the default. |
| `--output json` (or `-o json`) | One JSON document on stdout, with the schema `strata/v1`. `docs/OUTPUT.md` describes the documents, and `docs/schema/` has the JSON Schema. |

These rules apply to the output:

1. Progress messages go to stderr. The output on stdout is only the result.
2. When a command fails, it writes the error to stderr and exits with status 1. With `--output json`, the error is
   a JSON document of kind `error`.
3. A flag that does not exist is a failure (status 1).
4. When `--output` occurs more than once, the last value applies.

To make an HTML page, give the JSON document to a page builder (section 8.7).

These options control a build:

| Option | Use |
|---|---|
| `--model` | The model, for example `opus`, `claude:opus` (the same model) or `openrouter:qwen/qwen3-coder`. The default is `sonnet`. Section 3.1 gives the details. |
| `--jobs` | The number of functions that the command builds at the same time. The default is 4. |
| `--max-fns` | The maximum number of functions. The command builds the functions with the most changed lines first. The default is 15. |
| `--max-lines` | The maximum length of a function. The command does not build a longer function. The default is 300. |
| `--max-cost` | The cost limit in US dollars. The command asks before a build that can cost more. When the cost of the levels reaches the limit during the build, the command starts no more functions and does not ask the model for the summary. The default is 5. |
| `--max-calls` | When the build has sent this number of prompts, the command starts no more functions and does not ask the model for the summary. The command completes the functions that have started, so the total can be higher. The default is no limit. Use it for a model that does not report its cost (section 3.1). |
| `--fn` | Build only the function with this name. |
| `--fresh` | Do not use the earlier build of the pair or the PR. |
| `--dry-run` | Show the functions and the maximum cost, and stop. With `--output json`, the result is a document of kind `plan`. |
| `--prompts` | A folder of prompt files that replace the built-in prompts. |
| `--rule3` | The scope of the rule "Changed names": `fn` (default), `hunk`, or `moved`. |
| `--yes` | Do not ask before a build over `--max-cost`. Without a terminal to ask on (a pipe, a script), a build over the limit fails unless `--yes` is given. |
| `--no-upper` | Do not build the summary above level 1 ("upper" in the JSON). In the JSON output, `upper` is then `null`. |
| `--tests` | Also build test functions. By default, the command leaves them out and lists them. |
| `-q` | Do not write progress to stderr. |

### 3.1 The model

`--model` has the form `<provider>:<model>`. Without a provider, it names a Claude model.

| Provider | How the system calls the model | What you need |
|---|---|---|
| `claude` | It runs `claude -p`, with a one-line system prompt and without Claude Code's settings, MCP servers and slash commands. It always passes `--effort low` and sets `DISABLE_PROMPT_CACHING=1`, which turns off the Anthropic API's prompt caching. Neither setting can be changed. | The Claude Code CLI, with a login. The CLI must have the `--effort` option, or the build stops at the first call. |
| `openrouter` | It calls the OpenRouter API. Only OpenRouter hosts that do not collect prompts can answer. | An API key in `OPENROUTER_API_KEY` |

The system never puts a failed call in the cache. The type of error controls what comes next:

| Error | Result |
|---|---|
| A temporary error, for example an overloaded API or a rate limit | The system sends the prompt again, up to 3 times in all. If the last try fails, the prompt has failed. |
| An error of one prompt, for example a prompt that is too large, or a call of more than 10 minutes | The system does not send the prompt again. The prompt has failed. |
| An error that each call will get: no login, no key, no credit, a spent limit, no such model, or a provider that asks for a wait of more than one minute | The build stops. It stores no build, and the earlier build stays. The cache keeps the answers that came before the error. If the error is in the summary call, the command stores the levels without a summary. If no function was built, it stores no build. |

A prompt that has failed has these results:

- At level 3, the function is left out. At level 2, the level is a copy of level 3. At level 1, it is a copy of level 2.
- If no function was built, the command stores no build in these cases: the error was temporary, a call took too long,
  or two or more functions failed. The earlier build stays. If one function failed for a different cause, the command
  stores a build without it.
- In `init`, the command stores no build.

The estimate before a build uses the prices of Sonnet, for all models. It is too low for a model that costs more. During the build, `--max-cost` uses the cost that
the provider reports. If an answer (or a call that was stopped) has no cost, the command writes a warning: the cost it shows is
then too low, and `--max-cost` counts only the calls that have a cost, so it stops the build late, or never when no call has one.
`--max-calls` counts all calls.

## 4. How the builder makes the levels

### 4.1 Find the functions

1. The command gets the list of changed files from `git diff`. It finds renamed files.
2. It parses each TypeScript, TSX, JavaScript, Go, Python, or Rust file at the base commit and at the head commit. It uses tree-sitter.
3. It finds the named functions of each file. A function in a function is part of the outer function.
4. It gives each function a name, for example `handleRequest`, `Router.add`, `routes.get`, or
   `describe("a").it("b")`. A Go or Rust method is its type and its name, for example `Store.Get`; the method `fmt` of
   a Rust `impl Display for Store` is `Store.Display::fmt` (with
   the type arguments of a trait that has them: `MyErr.From<io::Error>::from`), and a function in a Rust module `m` is `m::load`.
5. For each changed line, it finds the function that holds the line.
6. A function with changed lines that is in base and in head is "changed". A function only in head is "new". A function only
   in base is "deleted". A method that moved to a different class is "changed".
7. The command leaves out the functions of generated files (`*.pb.go`, `*_pb2.py`, or a first comment that says
   `Code generated … DO NOT EDIT`), unless `--fn` names them.
8. The command lists changed lines that are not in a function. It also lists files in other languages. It does not
   build them. The JSON output has the full lists; the text view sums them up in at most three lines.

### 4.2 Make the line map

1. The builder runs `git diff` between the two versions. The diff ignores changes in white space. A
   Python line whose block differs between the versions (it was inside an `if`, and is after it) also counts as changed.
2. It records the added lines, the removed lines, and the hunks.
3. It records which head line is the same as which base line (the map `h2b`).
4. In each hunk, it pairs each new line with its old version (the map `p2b`). It pairs lines by their tokens.
5. It compares each pair token by token. Each run of different tokens is a span.

### 4.3 Make level 3

1. The builder walks the syntax tree of the function. It cuts the function into slots. A labeled statement
   (`OUTER: for (…)`) is cut as its statement.
2. The builder keeps the structure itself: `if`, `else`, loops, `try`, `catch`, `switch`, `case`, `with`, `return`,
   `throw`, and JSX elements. Each language uses the ones it has: a Rust or
   Python `match` is a `switch`; a TypeScript `switch` is a plain statement.
3. For JSX, the builder writes the line itself. The model does not write JSX lines.
4. For a short plain statement or `return` on one line, the builder writes the line itself, without the model. It
   removes the declaration word (`const`, `let`, `var`), `await` and the `;`, as the model also does: the line tells
   what the code computes. For example, `const x = await f(a);` becomes `x = f(a)`. A statement with a template
   string, a conditional expression or a function goes to the model, and so does one that is longer than 45
   characters after these words are removed. In Go, the builder also writes short conditions, `defer` and `go` calls, and
   writes `:=` as `=`; in Rust, `.await` stays.
5. For each other slot, the builder asks the model for one short phrase.
6. The builder checks each phrase with the rules (section 5). It asks again for each phrase that breaks a rule.
7. The builder puts the phrase into the structure, for example `if <phrase>:` or `return <phrase>`.

The builder makes base first. For each head slot with the same code as a base slot, the builder copies the base
phrase. Thus unchanged code reads the same in both versions. For a run of statements, a `return` or a `throw`, a
difference in comments, in layout or in the comma after the last argument is not a difference in code.
A condition or a loop head is compared as text; only the amount of white space does not count.

For a head slot whose code changed, the builder shows the model the phrase of the base slot over the same code. The
model keeps its words and changes only what the code change needs (rule "Base words", section 5). A reader then sees
one line edited, not a new line.

The builder also cuts the two versions alike (`internal/engine/align.go`). A line that only one version has reads as a
change, so a difference in the cut must come from a difference in the code:

1. **Runs.** A run is one slot of up to four plain statements in a row (a fifth, or a blank line, starts the next run). A plain statement
   is one that holds no structure, such as a call or an assignment. A run ends where a change starts or ends, in both
   versions. For example, base has `b(); d()` and head has `b(); c(); d()`. Then base has two runs, `b()` and `d()`, and
   head has three. A change of comments only does not end a run.
2. **Function bodies.** A callback inside a statement is part of the statement's slot when its body is short. A body
   that ends 4 or more lines below its start is opened: its statements get slots of their own, below the statement.
   When one version opens a body, the other version opens the body of the function that starts on the same or the paired line (the maps
   of section 4.2), unless the whole body is on one line.
3. **Returned values.** A guard is an `if` that does nothing but leave (`return`, `throw`, `break` and so on). It is one
   line of level 3:
   `if weight == 0: return x`. A long value is often left out: `if weight == 0: return`. A change of one character must
   not add or remove the value, so a changed guard shows it in both versions or in neither. A changed `return`
   shows it in both versions when the longer value has at most 48 characters.

### 4.4 Make levels 2 and 1

1. The builder gives the model the lower level as numbered lines.
2. The builder marks each lower line that holds changed code. It lists the changed names and spans of that line.
3. The model groups the lower lines into fewer lines. Each new line tells which lower lines it covers.
4. The builder checks the answer (section 4.5). It asks again, with the list of problems, up to five times.
5. The builder takes the indentation of each new line from the lower lines. It does not use the model's indentation.

For head, the builder first copies each base line that covers unchanged lower lines. The model writes only the
other lines. For each group of lower lines it writes, the builder shows the base lines over the same code, or says
that the code is new. The model keeps the words of the base lines and changes only what the code change needs (rule
"Base words", section 5).

If the lower level has three lines or fewer, the builder does not ask the model. Each lower line becomes one line of
the level.

A new function has only head, and a deleted function has only base. The builder makes the levels of that side with
no change rules, because all of its code is new or removed. The diff marks each line `+` or `−`.

### 4.5 Check each answer

The builder checks the structure first:

1. Each lower line is covered once, in order.
2. A line that covers a block header covers the whole block, or only the header.
3. Each `return` and each throw (`throw`, `raise`, `panic`) of the lower level stays visible.
4. A line is not too long, and it has only one step.

Then the builder checks the text of each line with the rules (section 5).

If an answer breaks a rule, the builder sends the problems back to the model. If the last answer still breaks a
rule, the builder keeps the best answer and repairs it (section 4.6).

### 4.6 Check the meaning, then repair the problems that stay

The rules check names, calls and keys, but not meaning. A line can name only real code and still say something
false: `<time> with text, tip` where `tip` comes after `</time>`, or `else false` over `: ""`. So when every level
is written, the builder sends the model one more request for each side of the function. The request has the code
and every line the model wrote for that side, at all three levels, with the code lines under each line. The model
answers with the lines that are false and a corrected text for each, changed in as few words as make it true. A line
that only leaves something out is not false. The builder takes each correction, logs it, and caches the answer. A
line copied from the other side is not checked. A line kept from an earlier build is checked only when that build
did not check it.

Then the builder applies these repairs in this order, to the corrected lines as to all others:

1. A code-like name that is not in the code becomes plain words. For example, `parseHeaders(a, b)` becomes
   `parse headers of a, b`.
2. An invented call, `f(args)` where the code under the line never calls `f`, becomes `f of args`. An object key
   that the code under the line does not write as a key leaves its `{…}`. A `key: value` whose value the code
   never gives that key becomes the bare key. A call whose arguments are not a call of `f` in the code keeps the
   leading ones that are and shows `…` for the rest: `fail(400)` over `fail(400, message)` reads `fail(400, …)`, and
   `setGo(sha)` over `setGo({ sha })` reads `setGo(…)`. An argument matches when it is written as the code writes
   it (a string may drop its quotes, a template its `${}`), or in words whose names are all in that argument.
3. A dropped operator is added as a comment, for example `# !opts.dryRun`.
4. A changed value or name that the line does not show is added as a comment, for example `# DEFAULT_TIMEOUT`.
5. In a changed group, one side can show a name that the other side hides. If the unchanged code of both sides
   has this name, the builder adds the name to the other side.

A repair always makes the line honest. A repair does not always make the line easy to read.

### 4.7 Record the result

1. For each line, the builder records what changed under it (`delta`). The views use this for lines marked `•`.
2. The command keeps the build as git objects (section 7).
3. The builder adds the model answers to the cache.

### 4.8 Write the summary above level 1

The summary is a short text for a reviewer, read before the diff: what the change does, why, and what to check.
Every sentence in it rests on level-1 entries, diff lines or the authors' words, which the builder checks.

1. The builder numbers the functions and their level-1 entries from 1. An entry is one row of the level-1 diff:
   a level-1 line of base and of head, paired. `F3#2` is entry 2 of the third function (in the order of
   `functions` in the JSON, whose `id` is `F3`). Each entry is marked changed, new, removed, below (the line reads
   the same, but the code under it changed), regrouped (the same code, split into lines differently) or
   unchanged. In the JSON, a citation of `F3#2` is `{ fn: "F3", entry: 1 }`: entry indexes count from 0.
2. One model call gets these entries, the diff of the change and the authors' words (PR title and body, commit
   messages, changed doc comments, comments added inside a function). The diff holds the files' raw bytes: a `textconv` filter (git-crypt, say) does
   not run, so its plain text never reaches the model. Lock files are left out of the diff. A change with no built function (only SQL
   or config, say) gets a summary from its diff alone. The model writes an "In short" sentence, 2 to 6 themes with
   Before/Now lines, review points, other changes and a Functions section: one line per function with a changed,
   new, removed or below entry, saying what changed in it, and why only when the authors' words say so
   (`summary.fns`, each line with its function's id in `fn`). Each sentence ends with its citations: `[F3#2]`,
   `[path:12-30]` (lines 12 to 30 of the file at the head commit), `[path]` (the whole file) or `[S2]` (the
   source with id `S2` in `intent.sources`).
3. The whole prompt has a budget of 400,000 bytes. When level 1 and the authors' words alone are too long,
   each function lists only its changed entries, then the authors' words are cut, then the last functions are left
   out (their entries need no citation; `summary.noLevels` names them). The diff gets what is left,
   at most 150,000 bytes and at least 20,000. When the change is larger, the builder keeps each whole file
   that fits in the room left: first the source files in diff order, then generated output (`dist/`, `build/`,
   `vendor/`, snapshots, minified files). So a large file is left out and the smaller files after it are kept. The room that remains goes to the first file left out, up to a hunk boundary; its
   name gets `(cut)`. The names of the files left out are `summary.leftOut` in the JSON; the text view only
   counts them (step 5).
4. The builder checks the answer:
   - each citation parses and points at something that exists: `[F3#2,4]`, `[F1#1, F2#3]` and
     `[path:12-30,40-44]` parse; a range that runs backwards, or covers more than 5,000 lines or 50 entries,
     does not; a path may hold any character but a comma or a semicolon;
   - each name in backticks is in the code, each number is in the code or the authors' words, and each quote is
     word for word;
   - each sentence of six or more words has a citation, or a later sentence in its paragraph has one (a
     paragraph may end with the sources of all its sentences);
   - no sentence reads broken once its citations are removed: a citation is not used as a word ("as the authors
     warn in [S2].", "as [S2] says");
   - each changed, new, removed and below entry is cited;
   - each function with such an entry, or with an added comment or changed doc comment among the sources, has
     a line under Functions; no line names a function that does not exist,
     and a line that gives a reason ("because", "so that", "to avoid", …) cites the source that states it;
   - no Functions line says "only", "directly", "just", "simply" or a word like them, which claims that nothing
     else is there ("only if" and "only when" state a condition and pass). A sentence that still says one after
     the retry is dropped;
   - the answer has its shape: an "In short:" sentence, at least one theme section under a heading, and no fenced
     code block (these three are its shape problems).

   When an answer has problems, the builder sends the prompt again once, with the answer and its problems. It
   chooses in this order:
   1. an answer with a theme section over one without;
   2. then the answer with fewer of the other shape problems (no "In short:" sentence, a fenced code block);
   3. then the second answer, unless it has more problems than the first (each uncited entry counts as one).

   When the second call fails, it keeps the first answer and adds the failure to its problems. In the kept answer, a
   sentence that still names code, a number or a quote the change does not hold, or cites something that does not
   exist, is dropped; a heading that fails takes its whole section with it. The problems of the first answer are `upper.misses` in the JSON, and those of the kept answer
   are `summary.problems`: those of the text that is kept, then each dropped sentence. A theme left without lines
   is not shown. The text view only counts them, in its last line (step 5).
5. The text view shows "In short", then the themes with their Before/Now lines, the review points and the other
   changes, then each function's line under its name and file, without the citations. When the summary left something out, one last line says what, in counts
   (`(not shown: 1 file over the size limit, 1 lock file, 2 unchecked claims removed; see -o json)`); the names
   and the problems are in the JSON (`upper.summary`).
6. The build is kept without a summary when:
   - the first model call fails (if no function was built, the command can store no build at all: section 3.1);
   - neither answer is a summary at all (a refusal, an empty answer), or the checks drop every theme of the kept
     answer; the cache then forgets both answers;
   - the summary is not asked for, because the levels reached `--max-cost` or `--max-calls` (`model: not asked, …`), or because
     the diff could not be read and no function was built.

   Then `upper.kind` is `summary`, `upper.summary` is absent, `upper.misses` says why (`model: …`, and `diff: …`
   when the diff could not be read), and `show --level summary` prints that reason. Run the same `git strata pr`
   or `build` command again: the levels come from the model-answer cache (section 7.2), so only the summary is
   asked again.

## 5. The rules

Each rule checks one line against the code under it.

| Rule | The line must | Example of a problem |
|---|---|---|
| Real names | use only names that exist in the code | `loadByCursor` when no such function exists |
| Changed names | name a name that the change added or removed | a line over new code that does not say `retryEnabled` |
| Changed spans | show a changed value in place, with its key tokens | `withTimeout(...)` where the argument changed to `timeoutMs` |
| Own side | describe only its own version of the code | "without div", "no longer", "now" |
| Assignments | show `x = f()` only if the code assigns `x` and calls `f` | `config = readConfig()` when the code assigns `config, err` |
| Return | say "return" only over a return at the top level | "return stream" over a return inside a callback |
| Operators | keep the operator of a name from changed code | `cursor undefined` for `cursor !== undefined`; `dryRun is false` for `!dryRun` |
| Written operators | write `??` only if the code has `??` | `cursor ?? start` when the code uses `!== undefined` |
| Other version | not show a value that only the other version has | `cursor undefined` on the new side |
| Earlier words | keep the words of the earlier line, when it rewrites a frozen line | a store step that disappears |
| Base words | in a changed group, keep the base line's words in their order, except words the change took out of the code; one word may go. Nor name code that did not change and the base line leaves out (it would read as new). Soft: asked in the first two answers only, after every other rule passes | `message mentioning discordId` becomes `mention of discordId` |

The rules check text with patterns and token lists. They do not check meaning.

## 6. How the diff is shown

### 6.1 Pair the lines

For one level, the command pairs base lines with head lines by their code. The text view and the JSON output
(`levels[].entries`) have the same pairs and marks, because one part of the command (`internal/diff`) makes them:

1. Two lines pair when a code line under one line maps to a code line under the other line.
2. Lines that share code make a group. A group can have one old line and three new lines.
3. Groups that cross each other join into one group.
4. A line that does not share code with the other side is new or removed.

The command does not pair lines because their text is similar.

### 6.2 Marks

| Mark | What it tells |
|---|---|
| `~−` then `~+` | Changed: the old version, then the new version. |
| `+` | New: no code under this line existed before. |
| `−` | Removed: no code under this line exists now. |
| `•` | The line reads the same, but code under it changed. A note tells what changed, for example `[+options.retries]`. |
| `≡` | The same code, grouped differently at this level. |
| (none) | The same line, and no code under it changed. |

In a group, a line whose own code did not change gets `≡`. An old line and a new line with the same words show once,
with `•`.

### 6.3 Zoom

This is the zoom we recommend for a page built from the JSON output (`docs/OUTPUT.md`):

1. Select a level: 1, 2, 3, or code.
2. Select a view: before, diff, or after.
3. Select a layout: inline or side by side.
4. Click a line to open the lines of the level below it.

When the level below has only one line, with the same text, a page should skip it and open the level under it.

## 7. Storage, cache, and freeze

### 7.1 Storage

The command keeps each build as a git commit:

1. The tree of the commit has the file `build.json` and the folder `fn/`.
2. `fn/` has one tree for each function, at `fn/<file path>/<function name>`.
3. The tree of a function has `pair.json`, `base/`, and `head/`. A new function has no `base/`. A deleted function has
   no `head/`.
4. The tree of a side has one tree for each line of level 1. The tree of a level 1 line has the trees of the level 2
   lines that it covers. The tree of a level 2 line has the trees of its level 3 lines.
5. The tree of a line has its text and its indent. The tree of a level 3 line also has the code under it.
6. `side.json` keeps the code range and the flags of each line.

Thus a line that has the same text over the same code is one object, in base and in head.

The command puts the commit at the ref `refs/strata/pair/<base>/<head>`. For a PR, it also puts the commit at
`refs/strata/pr/github/<owner>/<repo>/<number>`. A tree build (`init`, section 8.5) is at `refs/strata/tree/<commit>`.

### 7.2 Cache

The command keeps each model answer in `~/.cache/strata/cache.jsonl`. All repositories use the same cache. When
the input is the same, the command uses the answer from the cache. It checks the answer with the rules again.

The cache key includes the model when it is not `sonnet`, the default. So a build with `--model opus` does not reuse
the answers of Sonnet. For `openrouter`, the key includes the provider and the model.

### 7.3 Freeze

A rebuild keeps the lines of the earlier build, also when `--model` names a different model. Then the new model writes
only the other lines, and the build lists all the models (`models` in the JSON). With `--fresh`, the command keeps no line of the
earlier build, but it uses the cache.

1. The command reads the earlier build of the pair. If the pair has no build, and the build is for a PR, the command
   reads the last build of the PR. This occurs after a new push to the PR. This build becomes the parent of the new
   commit.
2. The command takes each earlier line that covers the same code.
3. The command keeps the line if it passes the current rules, or if the earlier build repaired it in the same way.
4. The model writes only the other lines. The command gives the model the earlier line, and asks it to keep its
   words.

Freeze makes it possible to test one change at a time. `git diff <build 1> <build 2>` shows which lines changed.

## 8. Procedures

### 8.1 Install the command

1. Install Go and a C compiler.
2. Run `make install` in the repository of `strata`.
3. Make sure that `~/.local/bin` is in the `PATH`.

### 8.2 Build a PR

1. Go to the folder of the repository.
2. Run `git strata pr <number> --dry-run`. Read the list of functions and the maximum cost.
3. Run `git strata pr <number>`.
4. Read the last line of the output. It gives the number of functions, the model calls, and the cost.

For a PR of a different repository, use the URL of the PR, for example
`git strata pr https://github.com/honojs/hono/pull/5510`.

### 8.3 Show a build

1. Run `git strata show <number>`. This shows level 2 as text.
2. To see a different level, add `--level 1`, `--level 3`, or `--level code`. `--level summary` shows the summary
   above level 1 (section 4.8).
3. To get the build as JSON, add `--output json`. A page or a different tool can read this document.

### 8.4 Run the first steps without the model

1. To see how the parser cuts a file, run `git strata parse <file>`. Use `<rev>:<path>` for a file at a revision.
   The output lists each function and its slots: the lines of level 3, before the model writes a phrase into each.
2. To see what a pair changed, run `git strata diff <base>..<head>`, or give a PR number or URL. The output lists
   each changed function, its changed lines, which head line pairs with which base line, and the changed spans
   (section 2).
3. Add `--fn <name>` to keep one function. Add `--output json` for a tool (`docs/OUTPUT.md`).

These commands do not call the model and do not store a build.

### 8.5 Build a tree of the whole code

`git strata init` builds levels 3, 2 and 1 of every function at one revision, as if each function were new. Use it
for a first picture of a whole codebase; use `pr` or `build` for a change.

1. Run `git strata init`, or `git strata init <rev>`. Add `--path <folder>` to build only part of the code.
2. The command parses every supported file. It leaves out tests, generated or vendored code (`dist/`, `build/`,
   `vendor/`, `*.min.js`, `*.pb.go`, `*_pb2.py`, files that say `Code generated … DO NOT EDIT`, files marked
   `linguist-generated` or `linguist-vendored`) and functions over `--max-lines`.
   It groups the functions into chunks of about 400 code lines (`--chunk-lines`).
3. For each chunk, one model call writes the text of every level-3 slot (section 4). The texts that are missing or
   break the rules for level-3 text (section 5) go back once, in one call. Then one call writes level 2 and one writes level 1, for all
   functions of the chunk.
4. Levels 2 and 1 are checked against the structure and line rules of section 5. The functions that fail go back to
   the model once, in one call that shows the rejected answers. If a function's answer still breaks the structure,
   its level 2 repeats level 3 line by line (or its level 1 repeats level 2), with a note in the text view.
5. If any model call fails, the command stops and stores nothing. Answers that came back stay in the cache.
6. The build is stored at `refs/strata/tree/<commit>`, with git's empty tree as its base, so every function is new.
   Read it with `git strata show tree:<rev>`: `<rev>` is resolved to a commit when you read, so after a branch
   moves, name the commit that was built. The tree has levels 1 to 3 only. A second `init` of the same commit with
   other `--path` folders adds to the tree: the earlier build is its parent, and its functions in other files stay.
   On a commit that has a tree, `--fn <name>` rebuilds only the functions of that name; the other functions stay.

The build stops starting new chunks when the cost reaches `--max-cost`, or when it has sent
`--max-calls` prompts to the model. `--max-cost` does not stop it if you answered yes to the question about the cost.
The command stores the tree without the functions that it did not build, and lists them.

A tree costs less than building the same functions one by one. A build of a change retries a line up to
five times and then repairs it (section 4.6); a tree retries once and does not repair. Thus a tree leaves out a
few more steps, and a few of its levels repeat the level below. Its lines are accurate enough to be the base of a
change: a PR build that reads its base from a tree keeps each line that passes the rules and writes the others
with the full method (below). In a blind check of changed functions in TypeScript, Go and Python, such builds had
no more misleading lines than builds that did not use a tree.

`init` has no `--dry-run`. When the estimate is over `--max-cost`, it asks; with no terminal to ask in, it stops,
unless `--yes` is given.

#### Keep a tree current, and use it as the base of PRs

Run `git strata sync` after each merge to the main branch, by hand or in CI. It finds the newest ancestor of
`HEAD` (or of `sync <rev>`) that has a tree, and runs `init --from` that commit (step 1). When the commit has a
tree, it does nothing, unless `--max-cost` or `--max-calls` stopped that tree's build: then it builds the rest, in that
tree's folders and with its `--tests` and `--max-lines`. When no ancestor has a tree, it builds a full tree, as `init` does. It takes the options of
`init`, except `--from` and `--fn`; `--path` applies only to a first tree, and later trees keep its folders. In CI,
fetch enough history to reach a commit with a tree, and run `git strata fetch` first: in a shallow clone with no
tree among its ancestors, `sync` stops instead of building the whole tree.

1. Run `git strata init <commit> --from <earlier commit>` to make the tree of a new commit from the tree of an
   earlier commit. A function whose code did not change keeps its lines, moved to its new line numbers. A function
   whose code is the head of a `pr` or `build` in this repository takes that head side, without the notes of its
   diff. This is what happens after a merge: the merged code is the PR's head, also after a squash or a rebase.
   A function whose code changed in another way (a push to the branch with no PR build, a conflict fix, a formatter)
   is built as a change from its node in the earlier tree, with the full method: the lines over code that did not
   change stay, and only the lines above the changed code are written again. When a PR build has a head that is
   close to the code, the build also keeps that head's lines where they still cover the same code. Only a function
   with no node and no build (a new function that no PR build made) is built by the tree method. The earlier tree
   becomes the parent of the new tree, and the new tree covers the same folders, with the same `--tests` and `--max-lines` (`--path` and `--fn`
   are refused). The earlier tree must have been built with the same `--prompts`; a PR build reads and writes the
   tree only when its prompts and `--rule3` are the tree's.
2. When the base commit of a `pr` or `build` has a tree, the build reads the base side of each function from the
   tree. The tree's lines are the earlier lines of the base side (section 7.3): the build keeps each line that passes
   the rules, and writes the other lines with the full method of section 4.
3. After the build, the command writes these base sides back into the tree, as a new commit on the tree. It removes
   the notes (`# …`) that belong to the PR's diff. The next PR on the same base reads the base in the same words,
   also on a computer with an empty cache.
4. If the tree moved during the build, the command does not write back. `--fresh` does not read the tree.
5. Share the trees and PR builds with `git strata fetch` and `git strata push`, as branches are shared. Fetch takes the
   remote's tree of `HEAD` or of the commit you name (or of its newest ancestor that has one), and every PR build. A
   PR build reads the tree of its base, the commit the PR branched from: when that tree is not here, the build names
   the base. `git strata fetch <base>` takes the remote's tree of it, and when the remote has only an ancestor's,
   `git strata sync <base>` builds it from that one. Push sends the refs that are new on the remote or ahead of the
   remote's, and never forces. Two computers that build a tree of the same commit, or
   write back to the same tree, make two different commits: the one that reaches the remote first stays. The other
   push is skipped (or refused by git, when the two pushes race), and the next fetch replaces the local commit with
   the remote's. Then the next PR build on that base reads the remote's tree and writes back on top of it.

### 8.6 Use the JSON output in a tool

1. Add `--output json` to the command, for example `git strata show <number> --output json > build.json`.
2. Check the exit status. If it is not 0, read the error document from stderr.
3. Read `schema` in the document. Make sure that it is `strata/v1`.
4. Read `kind`. It tells which document it is (`build`, `plan`, `builds`, `history`, `parse`, `diff`, or
   `error`).

For a build, `levels[].entries` is the diff of each level, as the text view shows it. You do not need to diff the
lines yourself. Each line of the summary (`upper.summary`) has its citations in `cites`. A citation with
`fn` and `entry` names a level-1 entry: the `id` of the function, and the index in that function's level-1 `entries`.

### 8.7 Make a page

1. Run `git strata show <number> --output json > build.json`.
2. Give `build.json` to a page builder. The page builder is not part of this repository. It reads the document
   as `docs/OUTPUT.md` describes it.
3. Open the page in a browser.

### 8.8 Run the tests

1. Run `make test`.
2. Make sure that all tests pass.

## 9. Limits

1. The command reads only TypeScript, TSX, JavaScript, Go, Python, and Rust files.
2. The command does not build code outside functions, for example types and constants. It lists the lines.
3. The command does not build a function that is longer than `--max-lines`. It lists the function.
4. Each function has exactly three levels, and no level spans several functions (the summary above level 1 is
   text, not a level). A big function can need more levels.
5. The rules and the prompts were tuned on Claude Sonnet only. They can fail on other code and with other models.
6. The model writes the text of the levels. The text can have mistakes. The rules check the text with patterns, not
   meaning. Read the code before you judge it.
7. The estimate before a build counts $1.20 for the summary. When the levels reach
   `--max-cost` or `--max-calls`, the summary is not asked for, and the build says why. A build with the cache or with freeze costs almost
   nothing.
