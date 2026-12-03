// strata: pseudocode levels of a pull request, stored as git objects. On PATH, git runs it as "git strata".
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/prehistoriq/strata/internal/app"
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/inspect"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/internal/output"
	"github.com/prehistoriq/strata/internal/pr"
	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/view"
)

// version is set at release build time: go build -ldflags "-X main.version=v1.2.3".
var version = "dev"

const usage = `usage: git strata <command> [options]

Pseudocode levels of a change: each changed function as short programs at three levels, base against head.
Builds are git objects under refs/strata/; fetch and push share the trees and PR builds with a remote.

commands:
  build <base>..<head>    build the changed functions of a pair of revisions
  pr <number|url>         build a pull request (GitHub, through gh)
  init [rev]              a rough tree of every function at a revision (default HEAD), in a few batched calls;
                          read it with: show tree:<rev>
  sync [rev]              bring the tree up to a revision (default HEAD): init --from the newest ancestor with
                          a tree; nothing when rev has a finished one; a full init when no ancestor has one
  fetch [rev]             take from a remote the tree a build of rev needs (rev's, or its newest ancestor's) and
                          every PR build; a local build that is ahead is kept (--remote r, default origin)
  push                    send to a remote the trees and PR builds that are new there or ahead of its own; never
                          forces: one another machine pushed first is left, and fetch takes it (--remote r)
  show <range|pr>         show a build: --level summary|1|2|3|code, --fn name; tree:<rev> for init's
  ls                      list the builds in this repository
  log <range|pr>          list the builds of one pair (a rebuild is a new commit on the old one); also tree:<rev>
  parse <file|rev:path>   a file's functions, their slots (the lines of level 3) and its names; no model (--fn name)
  diff <range|pr>         the changed functions of a pair, with line maps and changed spans; no model (--fn name)
  version                 print the version of this binary

options of every command:
  --output text|json  text for people (default); json writes one document to stdout for tools, with the
                      schema strata/v1 (docs/OUTPUT.md). Progress goes to stderr, and so does a failure:
                      in json, as a document of kind "error", and the exit status is 1.

build and pr options:
  --model m        the model: one of claude -p's (default sonnet), or <provider>:<model>, such as
                   openrouter:qwen/qwen3-coder (the API key is in OPENROUTER_API_KEY)
  --jobs n         functions built at once (default 4)
  --max-fns n      build at most n functions, the most changed first (default 15)
  --max-cost usd   ask before a build that may cost more (default 5)
  --max-calls n    start no more functions once n prompts were sent (default no limit)
  --max-lines n    leave out functions longer than n lines (default 300)
  --fn name        build only this function (repeat for more)
  --fresh          do not build on the pair's earlier build
  --yes            do not ask
  --dry-run        list what would be built, and stop
  --prompts dir    prompt files that replace the built-in ones
  --rule3 scope    fn (default), hunk or moved
  --no-upper       do not build the summary above level 1
  --tests          also build test functions (left out by default, and listed)
  -q               quiet

init and sync options: --model, --jobs (chunks at once, default 4), --max-lines, --max-cost (default 5), --max-calls, --yes, --tests,
  --prompts and -q as above; --chunk-lines n (code lines per batched call, default 400); --path p (only files
  under p; repeat for more); --fn name (init only: rebuild only functions of that name and keep the rest of the tree; repeat for more; not with --from); --from rev (init only, not with --path or --fn; start from rev's tree, and its folders: functions whose code is unchanged are kept, not
  built, a function whose code is the head of a PR build takes that head, and other changed functions are built as changes from their earlier node). A PR build whose base commit has a tree reads its base sides from it, and writes them back upgraded
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// parse parses flags that may come before or after the positional arguments. A bad flag is a failure (die), so
// with --output json it is an error document too.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err == flag.ErrHelp {
			fmt.Print(usage)
			os.Exit(0)
		} else if err != nil {
			die("%v (see git strata help)", err)
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	return pos
}

// asJSON is set by --output json.
var asJSON bool

func die(format string, a ...any) {
	if asJSON {
		output.Write(os.Stderr, output.ErrorOf(fmt.Sprintf(format, a...)), false)
	} else {
		fmt.Fprintf(os.Stderr, "git strata: "+format+"\n", a...)
	}
	os.Exit(1)
}

// emit writes a document to stdout, indented for a terminal.
func emit(doc any) {
	if err := output.Write(os.Stdout, doc, isTerminal(os.Stdout)); err != nil {
		die("%v", err)
	}
}

// outputFlag adds --output (and -o) to a command.
func outputFlag(fs *flag.FlagSet) *string {
	o := fs.String("output", "text", "")
	fs.StringVar(o, "o", "text", "")
	return o
}

// setOutput checks --output after parsing.
func setOutput(o string) {
	switch o {
	case "text", "json":
		asJSON = o == "json"
	default:
		die("--output is text or json, not %q", o)
	}
}

func repoHere() *gitx.Repo {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		// a bare repository has no top level; it is still a repository
		if out, err := exec.Command("git", "rev-parse", "--git-dir").Output(); err == nil {
			return &gitx.Repo{Dir: strings.TrimSpace(string(out))}
		}
		return nil
	}
	return &gitx.Repo{Dir: strings.TrimSpace(string(out))}
}

func buildFlags(fs *flag.FlagSet) (*app.Options, *multi, *bool) {
	o := &app.Options{}
	fns := &multi{}
	fs.StringVar(&o.Model, "model", model.DefaultModel, "")
	fs.IntVar(&o.Jobs, "jobs", 4, "")
	fs.IntVar(&o.MaxFns, "max-fns", 15, "")
	fs.IntVar(&o.MaxLines, "max-lines", 300, "")
	fs.Float64Var(&o.MaxCost, "max-cost", 5, "")
	fs.IntVar(&o.MaxCalls, "max-calls", 0, "")
	fs.Var(fns, "fn", "")
	fs.BoolVar(&o.Fresh, "fresh", false, "")
	fs.BoolVar(&o.Yes, "yes", false, "")
	fs.BoolVar(&o.DryRun, "dry-run", false, "")
	fs.StringVar(&o.Prompts, "prompts", "", "")
	fs.StringVar(&o.Rule3, "rule3", "fn", "")
	fs.BoolVar(&o.NoUpper, "no-upper", false, "")
	fs.BoolVar(&o.Tests, "tests", false, "")
	quiet := fs.Bool("q", false, "")
	return o, fns, quiet
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // parse reports errors itself
	fs.Usage = func() {}
	// --output may come anywhere; read it first, so even a usage error is a JSON document
	for i, a := range args {
		if v, ok := strings.CutPrefix(strings.TrimLeft(a, "-"), "output="); ok && strings.HasPrefix(a, "-") {
			asJSON = v == "json"
		} else if v, ok := strings.CutPrefix(strings.TrimLeft(a, "-"), "o="); ok && strings.HasPrefix(a, "-") {
			asJSON = v == "json"
		} else if (a == "--output" || a == "-output" || a == "-o" || a == "--o") && i+1 < len(args) {
			asJSON = args[i+1] == "json"
		}
	}
	switch cmd {
	case "build", "pr":
		o, fns, quiet := buildFlags(fs)
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		if len(pos) != 1 {
			die("%s needs one argument (see git strata help)", cmd)
		}
		o.Fns = *fns
		o.Log = os.Stderr
		if *quiet {
			o.Log = io.Discard
		}
		var plan *app.Plan
		o.Planned = func(p *app.Plan) { plan = p }
		dir := repoHere()
		var b *store.Build
		var err error
		if cmd == "pr" {
			r, err := pr.Resolve(dir, pos[0], func(f string, a ...any) { fmt.Fprintf(o.Log, f+"\n", a...) })
			if err != nil {
				die("%v", err)
			}
			fmt.Fprintf(o.Log, "%s/%s#%d %q (%s): %s..%s\n", r.Ref.Owner, r.Ref.Repo, r.Ref.Number, r.Ref.Title, r.Ref.State, r.Base[:12], r.Head[:12])
			b, err = app.Build(r.Repo, r.Base, r.Head, &r.Ref, *o)
			if err != nil {
				die("%v", err)
			}
			if r.Repo != dir {
				fmt.Fprintf(o.Log, "stored in %s\n", r.Repo.Dir)
			}
		} else {
			if dir == nil {
				die("not in a git repository")
			}
			p := strings.SplitN(pos[0], "..", 2)
			if len(p) != 2 {
				die("give a range: <base>..<head>")
			}
			if b, err = app.Build(dir, p[0], p[1], nil, *o); err != nil {
				die("%v", err)
			}
		}
		switch {
		case asJSON && plan != nil:
			emit(output.PlanOf(plan))
		case asJSON && b != nil:
			d, err := output.BuildOf(b, "")
			if err != nil {
				die("%v", err)
			}
			emit(d)
		case b != nil:
			fmt.Println(b.Commit)
		}
	case "init", "sync":
		o := app.InitOptions{}
		fs.StringVar(&o.Model, "model", model.DefaultModel, "")
		fs.IntVar(&o.Jobs, "jobs", 4, "")
		fs.IntVar(&o.ChunkLines, "chunk-lines", 400, "")
		fs.IntVar(&o.MaxLines, "max-lines", 300, "")
		fs.Float64Var(&o.MaxCost, "max-cost", 5, "")
		fs.IntVar(&o.MaxCalls, "max-calls", 0, "")
		fs.BoolVar(&o.Yes, "yes", false, "")
		fs.BoolVar(&o.Tests, "tests", false, "")
		fs.StringVar(&o.Prompts, "prompts", "", "")
		if cmd == "init" {
			fs.StringVar(&o.From, "from", "", "")
		}
		fns := &multi{}
		if cmd == "init" {
			fs.Var(fns, "fn", "")
		}
		paths := &multi{}
		fs.Var(paths, "path", "")
		quiet := fs.Bool("q", false, "")
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		o.Paths, o.Fns = *paths, *fns
		if len(pos) > 1 {
			die("%s takes at most one revision (see git strata help)", cmd)
		}
		rev := "HEAD"
		if len(pos) == 1 {
			rev = pos[0]
		}
		dir := repoHere()
		if dir == nil {
			die("not in a git repository")
		}
		if !*quiet {
			o.Log = func(s string) { fmt.Fprintln(os.Stderr, s) }
		}
		var b *store.Build
		var err error
		if cmd == "sync" {
			b, err = app.Sync(dir, rev, o)
			if err == nil && b == nil { // already up to date: the tree that is there
				_, b, err = app.Load(dir, "tree:"+rev)
			}
		} else {
			b, err = app.Init(dir, rev, o)
		}
		if err != nil {
			die("%v", err)
		}
		if asJSON {
			d, err := output.BuildOf(b, "")
			if err != nil {
				die("%v", err)
			}
			emit(d)
			return
		}
		fmt.Println(b.Commit)
	case "show":
		level := fs.String("level", "2", "")
		fn := fs.String("fn", "", "")
		color := fs.String("color", "auto", "")
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		if len(pos) != 1 {
			die("show needs one argument: a range, a PR number, a PR URL or tree:<rev>")
		}
		_, b, err := app.Load(repoHere(), pos[0])
		if err != nil {
			die("%v", err)
		}
		if asJSON {
			d, err := output.BuildOf(b, *fn)
			if err != nil {
				die("%v", err)
			}
			emit(d)
			return
		}
		c := view.Colors{}
		if *color == "always" || (*color == "auto" && isTerminal(os.Stdout)) {
			c = view.ANSI
		}
		app.Show(os.Stdout, b, *level, *fn, c)
	case "ls":
		out := outputFlag(fs)
		parse(fs, args)
		setOutput(*out)
		dir := repoHere()
		if dir == nil {
			die("not in a git repository")
		}
		if asJSON {
			refs, err := app.Refs(dir, true)
			if err != nil {
				die("%v", err)
			}
			emit(output.BuildsOf(refs))
			return
		}
		if err := app.List(os.Stdout, dir); err != nil {
			die("%v", err)
		}
	case "log":
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		if len(pos) != 1 {
			die("log needs one argument: a range, a PR number, a PR URL or tree:<rev>")
		}
		repo, ref, err := app.Locate(repoHere(), pos[0])
		if err != nil {
			die("%v", err)
		}
		es, err := app.Log(repo, ref)
		if err != nil || len(es) == 0 {
			if rev, ok := strings.CutPrefix(pos[0], "tree:"); ok {
				die("no tree of %s yet (run: git strata init %s)", rev, rev)
			}
			die("no build of %s yet", pos[0])
		}
		if asJSON {
			emit(output.HistoryOf(ref, es))
			return
		}
		for _, e := range es {
			fmt.Printf("%s %s %s\n", e.Short, e.Created[:10], e.Subject)
		}
	case "fetch", "push":
		remote := fs.String("remote", "origin", "")
		quiet := fs.Bool("q", false, "")
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		if cmd == "push" && len(pos) > 0 || len(pos) > 1 {
			die("%s takes %s (see git strata help)", cmd, map[string]string{"fetch": "at most one revision", "push": "no argument"}[cmd])
		}
		dir := repoHere()
		if dir == nil {
			die("not in a git repository")
		}
		logf := func(f string, a ...any) {
			if !*quiet {
				fmt.Fprintf(os.Stderr, f+"\n", a...)
			}
		}
		var ms []app.Moved
		var err error
		if cmd == "fetch" {
			rev := "HEAD"
			if len(pos) == 1 {
				rev = pos[0]
			}
			ms, err = app.Fetch(dir, *remote, rev, logf)
		} else {
			ms, err = app.Push(dir, *remote)
		}
		if err != nil {
			die("%v", err)
		}
		if asJSON {
			emit(output.SharedOf(cmd, *remote, ms))
			return
		}
		for _, m := range ms {
			if m.State != "current" {
				why := ""
				if m.Why != "" {
					why = " (" + m.Why + ")"
				}
				fmt.Printf("%s %s%s\n", m.State, m.Ref, why)
			}
		}
	case "parse":
		fns := &multi{}
		fs.Var(fns, "fn", "")
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		if len(pos) != 1 {
			die("parse needs one argument: a file, or <rev>:<path>")
		}
		path, rev, src := pos[0], "", ""
		if b, err := os.ReadFile(path); err == nil {
			src = string(b)
		} else if r, p, ok := strings.Cut(pos[0], ":"); ok && r != "" && p != "" {
			dir := repoHere()
			if dir == nil {
				die("not in a git repository (needed for %s)", pos[0])
			}
			if rev, err = dir.RevParse(r); err != nil {
				die("%v", err)
			}
			if src, err = dir.Show(rev, p); err != nil {
				die("no %s at %s", p, r)
			}
			path = p
		} else {
			die("%v", err)
		}
		p, err := inspect.Parse(path, src, *fns)
		if err != nil {
			die("%v", err)
		}
		if asJSON {
			emit(output.ParseOf(p, rev))
			return
		}
		app.WriteParse(os.Stdout, p)
	case "diff":
		fns := &multi{}
		fs.Var(fns, "fn", "")
		out := outputFlag(fs)
		pos := parse(fs, args)
		setOutput(*out)
		if len(pos) != 1 {
			die("diff needs one argument: <base>..<head>, a PR number or a PR URL")
		}
		dir := repoHere()
		repo, base, head := dir, "", ""
		var ref *store.PRRef
		if b, h, ok := strings.Cut(pos[0], ".."); ok && !strings.Contains(pos[0], "://") {
			if dir == nil {
				die("not in a git repository")
			}
			base, head = b, h
		} else {
			r, err := pr.Resolve(dir, pos[0], func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) })
			if err != nil {
				die("%v", err)
			}
			repo, base, head, ref = r.Repo, r.Base, r.Head, &r.Ref
		}
		d, err := inspect.DiffOf(repo, base, head, *fns)
		if err != nil {
			die("%v", err)
		}
		if asJSON {
			emit(output.DiffOf(d, ref))
			return
		}
		app.WriteDiff(os.Stdout, d)
	case "version", "--version":
		fmt.Println("strata", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		die("unknown command %q (see git strata help)", cmd)
	}
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
