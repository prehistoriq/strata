# strata

Code review starts with understanding. `strata` compresses each changed function of a pull request into levels of
pseudocode, from very short (level 1) to close to the code (level 3), and shows them as a diff you can zoom in and
out of. It does not explain or judge the code: it shrinks it, so the reviewer keeps their own lens.

```
level 1   res = fetch url, timeout = options.timeout or DEFAULT_TIMEOUT
level 2   timeout = options.timeout ?? DEFAULT_TIMEOUT
          if timeout <= 0: throw RangeError
          res = fetch(url) with abort after timeout
level 3   … every statement, as pseudocode
code      the real lines
```

It is a git extension. Builds are git objects: a commit per build under `refs/strata/`, a tree per function, a
tree per line. A rebuild is a new commit on top of the old one, so `git log` is the history of a PR's levels.

## Why

A reviewer of a big pull request has two jobs: understand what changed, then judge it. Most tools help with the
second job, and they do it by explaining: a summary, a walkthrough, a list of risks. An explanation hands the
reviewer someone else's reading of the code. The reviewer then checks that reading instead of forming their own, and
the bugs that hide in the details are the ones an explanation smooths over.

`strata` compresses instead. Remove the boilerplate of a function (logging, error formatting, types, plumbing), and
what is left reads like a short program that calls well-named helpers. Compress again, and you get a shorter
program. Each level stays code-like: the code's own names, its order and its nesting.

```
def get_user():
  fetch user for `user_id`
  try:
    get user metadata by `user_id`
  catch DatabaseException e:
    database error handling
  return processUser(user_id, metadata)
```

The levels are shown as a diff, old against new. Start at the shortest level to see what the change is about, open
a line to see the level below it, and go down to the real code.

Rules check every line the model writes, so the levels stay honest:

- Every changed line of code sits under a marked line at every level. Nothing changed is hidden.
- Names, calls and assignments shown exist in the code under the line.
- Marks tell the truth: "new" only for new code, "removed" only for removed code, "changed" only where code changed.
- Each side describes only its own version: no "without", "no longer", "now".

What it is not:

- Not a bug finder. Bugs live in details; the levels are a map for getting to the details.
- Not a summary or an explanation. If a line reads like an opinion, it is wrong.
- Not a replacement for reading the code. The code is always one zoom away.

## Status

`strata` is an early tool. It builds three levels per function, for TypeScript, TSX, JavaScript, Go, Python and
Rust. The rules and the prompts are tuned on Claude Sonnet only. A model writes the level text, and it can contain
mistakes, so the code stays one zoom away.

## Install

`strata` is one binary. Put it in a directory on your `PATH` (for example `~/.local/bin`), and git runs it as
`git strata`. To run, it needs the `claude` CLI, logged in with your own account, for the model calls (or an
OpenRouter key, see [Models](#models)). It also needs `gh`, logged in, for the `pr` command.

From a release (Linux amd64 or arm64 with glibc 2.35 or newer; macOS on Apple silicon or Intel): download the
archive for your system and `checksums.txt` from the
[releases page](https://github.com/prehistoriq/strata/releases), or with `gh`:

```sh
target=linux_amd64    # or linux_arm64, darwin_arm64 (Apple silicon), darwin_amd64 (Intel Mac)
cd "$(mktemp -d)"     # an empty directory, so an earlier download is not in the way
gh release download --repo prehistoriq/strata --pattern "*_$target.tar.gz" --pattern checksums.txt
sha256sum --check --ignore-missing checksums.txt      # on macOS: shasum -a 256 --check --ignore-missing
tar -xzf strata_*_$target.tar.gz strata
mkdir -p ~/.local/bin && mv strata ~/.local/bin/      # and add ~/.local/bin to PATH if it is not there
git strata version                                    # prints the version of the release you took
```

The macOS binaries are not signed. A file that a browser downloaded is blocked until you run
`xattr -d com.apple.quarantine ~/.local/bin/strata`; a download with `gh` is not blocked. To upgrade, download the
new release the same way; to uninstall, delete the binary.

From source, with Go 1.27 or newer and a C compiler (tree-sitter is C code, built with cgo):

```sh
git clone https://github.com/prehistoriq/strata.git && cd strata
make install          # builds ~/.local/bin/strata
```

## Use

```sh
git strata pr 5510                                       # a PR of the repository you are in
git strata pr https://github.com/honojs/hono/pull/5510   # any GitHub PR (cloned into the cache)
git strata pr 5510 --dry-run                             # what would be built, and the most it can cost
git strata build main~3..main                            # any pair of revisions

git strata show 5510                                     # level 2 as text (--level 1|2|3|code, --fn name)
git strata show 5510 --level summary                     # a short text above level 1 for a reviewer
git strata show 5510 -o json                             # the whole build as JSON, for tools and pages
git strata pr 5510 --dry-run -o json                     # the plan as JSON: functions, what is left out, the estimate
git strata ls                                            # builds in this repository
git strata log 5510                                      # the builds of one PR

git strata parse src/app.ts                              # functions, level-3 slots and names; no model
git strata diff 5510 --fn handleRequest                  # changed functions with line maps and spans; no model

git strata init --path src                               # a rough tree of every function at HEAD, in batched calls
git strata show tree:HEAD --fn handleRequest             # read it like any build (--level 1|2|3)
```

Every command takes `--output json` (`-o json`): one document on stdout, schema `strata/v1`, described in
`docs/OUTPUT.md` (JSON Schema in `docs/schema/`). Progress goes to stderr; a failure exits 1 with an `error`
document on stderr. HTML pages and other tools are built from this JSON, outside this repository.

Above level 1, a build writes one summary of the whole change (`--level summary`): a one-sentence "In short",
2 to 6 themes with the old and new behaviour, points for a reviewer to check, and a list of other changes. One
model call writes it from the numbered level-1 entries, the diff and the authors' words (PR title and body, commit
messages, changed doc comments). `--no-upper` skips it. Every sentence is checked against the code it cites
(`docs/HOW-IT-WORKS.md` section 4.8); the citations are in the JSON (`upper.summary`), not in the text.

Building a pair that already has a build rebuilds on it: earlier lines stay where they still pass the rules, and
only what a change touched goes to the model. A PR that gets a new push rebuilds on the PR's last build the same
way, so lines over code the push did not touch keep their words. `--fresh` starts over.

`init` builds levels 3, 2 and 1 of every function at one revision, as if each were new: a rough picture of the
whole code, in batched calls, for less than building the functions one by one. `--path` limits it to some
folders. `show tree:<rev>` resolves `<rev>` to a commit and shows that commit's tree, so after `HEAD` moves, name
the commit you built. `init <rev> --from <earlier rev>` carries an earlier tree forward: unchanged functions keep their
lines, a function merged from a PR takes the PR build's head, a function changed in another way is built as a change
from its earlier node (only the lines above the changed code are written again), and only new functions are built
whole. `sync` does this for you: run it after each merge, and it starts from the newest ancestor that has a tree
(nothing to do when the commit has one; a full `init` when no ancestor has one). A PR whose base commit has a tree reads its base from the tree and writes the base back,
upgraded to the full method, so every PR on that base reads the base in the same words. Details:
`docs/HOW-IT-WORKS.md` section 8.5.

Share trees and PR builds the way you share branches. `git strata fetch` takes from `origin` the tree a build of
`HEAD` needs (`HEAD`'s, or its newest ancestor's) and every PR build; `git strata push` sends the trees and PR builds
that are new there or ahead of its own (`--remote <name>` for another remote). Push never forces: when another machine
pushed a build of the same commit or PR first, that one stays, and the next fetch takes it here too. So a team needs
no machine that owns the trees: everyone fetches before a build and pushes after it. A PR build reads the tree of the
commit the PR branched from, which need not be `HEAD`: when that tree is not here, `git strata pr` names the commit.
`git strata fetch <commit>` takes the remote's tree of it, and when the remote has only an ancestor's, `git strata sync
<commit>` builds it from that one.

```sh
git strata fetch            # before a build: HEAD's tree (or its newest ancestor's) and the PR builds
git strata sync             # after a merge, when nobody has pushed its tree yet (pays only for unbuilt code)
git strata pr 5510          # reads its base from the tree, rebuilds only what changed
git strata push             # shares the tree, its write-back and the PR build
```

## Cost

Each function and the summary are model calls; answers in the cache cost nothing.

Before it starts, a build estimates its most: each function's maximum, plus $1.20 for the summary (the call and one
retry). A build asks before it may cost more than `--max-cost` (default $5), builds at most `--max-fns` functions
(15, the most changed first), and leaves out functions longer than `--max-lines` (300). Everything left out is
listed, with the reason, in `-o json`; the text view sums it up in at most three lines.

## Models

By default the model is Claude Sonnet, through the Claude Code CLI (`claude -p`), which must be installed and logged
in. `pr`, `build` and `init` take another one with `--model`: `--model opus` is another Claude model, and
`--model openrouter:qwen/qwen3-coder` is a model on OpenRouter (set `OPENROUTER_API_KEY` first). OpenRouter passes a
prompt on to a company that runs the model; only companies that do not collect prompts may answer, and when none of
them runs the model, the build fails.

The rules and the prompts are tuned on Sonnet only. The cost estimate uses Sonnet's prices, so it is too low for a
model that costs more. While a build runs, it starts no more functions once the cost the provider reports reaches
`--max-cost`. For a model that reports no cost (the build prints a warning), limit the prompts with `--max-calls n`.

## Where things are

| What | Where |
|---|---|
| builds | `refs/strata/pair/<base>/<head>`, `refs/strata/pr/github/<owner>/<repo>/<n>` and `refs/strata/tree/<commit>` in the repository |
| model answers | `~/.cache/strata/cache.jsonl`, shared by all repositories (`STRATA_CACHE` moves the folder) |
| clones of other repositories | `~/.cache/strata/repos/` |

## Documents

| File | What it is for |
|---|---|
| `docs/DESIGN.md` | How the parts fit, and why they are built this way |
| `docs/HOW-IT-WORKS.md` | How it works, step by step (ASD-STE100 Simplified Technical English) |
| `docs/OUTPUT.md` | The JSON documents of `--output json`; the JSON Schema is in `docs/schema/` |

## Layout

```
cmd/strata/          the CLI
internal/
  lang/              what a language provides (docs/DESIGN.md, section 1)
  lang/langs/        the list of languages
  lang/tree/         the tree-sitter syntax tree, in plain Go
  lang/skeleton/     cuts statements into level-3 lines, for every language
  lang/ts/           TypeScript, TSX and JavaScript on tree-sitter
  lang/golang/       Go on tree-sitter
  lang/python/       Python on tree-sitter
  lang/rust/         Rust on tree-sitter
  engine/            the rules, the skeleton phrases, the rewrites, freeze, repairs: one function's levels
  upper/             the summary above level 1
  baseline/          the batched builds of init
  inspect/           parse and diff, without the model
  diff/              pairing and marks (shared by the text view, the JSON output and the tests)
  discover/          the changed functions of a pair
  levels/            one function's levels in memory
  store/             builds as git objects
  gitx/ model/ pr/   git, the model and its cache, GitHub PRs
  view/              the text view
  output/            the JSON documents (--output json, schema strata/v1)
  app/               the commands
prompts/             the texts sent to the model (--prompts replaces them)
```

## Releases and CI

Pushing a tag `v*` to GitHub runs the tests, builds the four binaries (the targets above; each reports the tag as
its version) and publishes a release with them and `checksums.txt` (`.github/workflows/release.yml`):
`git tag v0.2.0 && git push origin v0.2.0`. Every push to `main` and every pull request runs the tests on Linux and
macOS (`.github/workflows/ci.yml`).

## License

MIT, see `LICENSE`.
