// Package app runs the commands: build a pair, find builds, read them back.
package app

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/prehistoriq/strata/internal/discover"
	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/langs"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/internal/pr"
	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/upper"
	"github.com/prehistoriq/strata/prompts"
)

// Options of a build.
type Options struct {
	Model     string
	Jobs      int
	MaxFns    int
	MaxLines  int // functions longer than this are left out (three levels do not fold them well yet)
	MaxCost   float64
	MaxCalls  int                     // no function starts once this many prompts were sent (0: no limit)
	Fns       []string                // only these functions (names); empty: all
	Only      map[string]bool         // only these functions, by "head path\x00name"; empty: all
	HeadPrior map[string]*levels.Data // by "head path\x00name": an earlier head to freeze the head side on (a near PR head)
	Scratch   bool                    // store no refs: no pair or PR ref, and no write-back to the base's tree
	Fresh     bool                    // do not build on the earlier build of the pair
	DryRun    bool                    // only list what would be built
	Yes       bool                    // do not ask before spending over the limit
	Prompts   string                  // a folder of prompts that replace the built-in ones
	NoUpper   bool                    // do not build the summary above level 1
	Tests     bool                    // also build test functions (left out by default, and listed)
	Rule3     string
	Log       io.Writer
	Asker     model.Asker // for tests; nil opens Model
	Planned   func(*Plan) // with DryRun: receives what would be built
}

// Plan is what a build would do: the functions it would build and what it leaves out. A dry run returns it.
type Plan struct {
	Base, Head  string
	PR          *store.PRRef
	Targets     []PlanFn
	Skipped     []store.FnEntry
	Outside     []store.FileCount
	Unsupported []store.FileCount
	Changed     int     // functions changed in supported files, before any is left out
	Estimate    float64 // the most the build may cost, with no cached answers
}

// PlanFn is one function a build would build.
type PlanFn struct {
	store.FnEntry
	Estimate float64
}

// logMu serializes log lines: the build's workers log at the same time, and Log may be any writer.
var logMu sync.Mutex

func (o *Options) logf(format string, a ...any) {
	if o.Log != nil {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(o.Log, format+"\n", a...)
	}
}

// PairRef is the ref of a pair's newest build.
func PairRef(base, head string) string { return "refs/strata/pair/" + base + "/" + head }

// PRRef is the ref of a PR's newest build.
func PRRef(p *store.PRRef) string {
	return fmt.Sprintf("refs/strata/pr/%s/%s/%s/%d", strings.TrimSuffix(p.Host, ".com"), p.Owner, p.Repo, p.Number)
}

// CachePath is the model answer cache, shared by all repositories (answers depend on code, not on where it is).
func CachePath() string { return filepath.Join(pr.CacheDir(), "cache.jsonl") }

func binaryID() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// size is a function's length in lines (the longer side).
func size(t *discover.Target) int {
	n := 0
	for _, f := range []lang.File{t.File.Head, t.File.Base} {
		if f == nil {
			continue
		}
		if fn := f.Find(t.Name); fn != nil {
			n = max(n, fn.E-fn.S+1)
		}
	}
	return n
}

// estimate is an upper bound of a function's cost with no cached answers (about $0.10 for a short function, $0.70
// for one of 150 lines).
func estimate(t *discover.Target) float64 {
	sides := 2.0
	if t.Status != "changed" {
		sides = 1
	}
	return sides / 2 * (0.08 + 0.004*float64(size(t)))
}

// openModel is the model --model selects, or a test's.
var openModel = func(spec string, a model.Asker) (model.Model, error) {
	if a != nil {
		return model.FromAsker(a, spec), nil
	}
	return model.Open(spec, filepath.Join(pr.CacheDir(), "model"))
}

// overLimit is the limit the calls have reached, "" when none.
func overLimit(s *model.Session, maxCost float64, maxCalls int) string {
	return limitReached(s.Cost(), s.Calls(), maxCost, maxCalls)
}

// limitReached is the limit that cost and calls have reached, "" when none.
func limitReached(cost float64, calls int, maxCost float64, maxCalls int) string {
	switch {
	case maxCost > 0 && cost >= maxCost:
		return fmt.Sprintf("--max-cost $%.2f", maxCost)
	case maxCalls > 0 && calls >= maxCalls:
		return fmt.Sprintf("--max-calls %d", maxCalls)
	}
	return ""
}

func confirm(q string) bool {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null is a character device too, but no one can answer from it
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", q)
	ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ans)), "y")
}

// Build builds the changed functions of base..head and stores the build. A pair that has a build is rebuilt on it
// (its lines stay where they still pass the rules) unless opt.Fresh.
func Build(repo *gitx.Repo, base, head string, prRef *store.PRRef, opt Options) (*store.Build, error) {
	if opt.Jobs < 1 {
		opt.Jobs = 4
	}
	if opt.Model == "" {
		opt.Model = model.DefaultModel
	}
	if opt.Rule3 == "" {
		opt.Rule3 = "fn"
	}
	var err error
	if base, err = repo.RevParse(base); err != nil {
		return nil, err
	}
	if head, err = repo.RevParse(head); err != nil {
		return nil, err
	}
	P, err := prompts.Load(opt.Prompts)
	if err != nil {
		return nil, err
	}
	plan, err := discover.Find(repo, base, head)
	if err != nil {
		return nil, err
	}
	meta := store.Meta{Engine: engine.Version, Binary: binaryID(), Model: opt.Model, Prompts: P.Hash, Rule3: opt.Rule3, Base: base, Head: head, PR: prRef,
		Outside: plan.Outside, Unsupported: plan.Unsupported, Created: time.Now().UTC().Format(time.RFC3339)}
	targets := plan.Targets
	if len(opt.Only) > 0 {
		var keep []*discover.Target
		for _, t := range targets {
			if opt.Only[t.File.Path+"\x00"+t.Name] {
				keep = append(keep, t)
			}
		}
		targets = keep
	}
	if len(opt.Fns) > 0 {
		var keep []*discover.Target
		for _, t := range targets {
			for _, n := range opt.Fns {
				if t.Name == n {
					keep = append(keep, t)
				}
			}
		}
		targets = keep
	}
	entry := func(t *discover.Target, reason string) store.FnEntry {
		return store.FnEntry{Name: t.Name, File: t.File.Path, Status: t.Status, Changed: t.Changed, Reason: reason}
	}
	if !opt.Tests {
		var keep []*discover.Target
		for _, t := range targets {
			if IsTest(t.File.Path, t.Name) {
				meta.Skipped = append(meta.Skipped, entry(t, "a test (--tests builds tests too)"))
				continue
			}
			keep = append(keep, t)
		}
		targets = keep
	}
	if len(opt.Fns) == 0 { // a function that is asked for by name is built
		var keep []*discover.Target
		for _, t := range targets {
			src := t.File.HeadSrc
			if t.File.Head == nil {
				src = t.File.BaseSrc
			}
			if generated(t.File.Path, src) {
				meta.Skipped = append(meta.Skipped, entry(t, "generated code"))
				continue
			}
			keep = append(keep, t)
		}
		targets = keep
	}
	if opt.MaxLines > 0 {
		var keep []*discover.Target
		for _, t := range targets {
			if n := size(t); n > opt.MaxLines {
				meta.Skipped = append(meta.Skipped, entry(t, fmt.Sprintf("%d lines, over --max-lines %d", n, opt.MaxLines)))
				continue
			}
			keep = append(keep, t)
		}
		targets = keep
	}
	if opt.MaxFns > 0 && len(targets) > opt.MaxFns {
		for _, t := range targets[opt.MaxFns:] {
			meta.Skipped = append(meta.Skipped, entry(t, "over --max-fns"))
		}
		targets = targets[:opt.MaxFns]
	}
	if len(targets) == 0 {
		opt.logf("no changed functions in supported files")
	}
	total := 0.0
	for _, t := range targets {
		total += estimate(t)
	}
	if !opt.NoUpper && (len(targets) > 0 || len(opt.Fns) == 0) {
		total += SummaryEstimate // the summary above level 1: its call and its retry
	}
	opt.logf("%d functions to build (%d changed in all); at most $%.2f with no cached answers", len(targets), len(plan.Targets), total)
	// before the plan and the question, so an unknown provider or a missing key fails at once (opening calls no one)
	m, err := openModel(opt.Model, opt.Asker)
	if err != nil {
		return nil, err
	}
	meta.Model = m.Name()
	if opt.DryRun {
		if opt.Planned != nil {
			p := &Plan{Base: base, Head: head, PR: prRef, Skipped: meta.Skipped, Outside: plan.Outside, Unsupported: plan.Unsupported,
				Changed: len(plan.Targets), Estimate: total}
			for _, t := range targets {
				p.Targets = append(p.Targets, PlanFn{entry(t, ""), estimate(t)})
			}
			opt.Planned(p)
		}
		for _, t := range targets {
			opt.logf("  %-8s %s %s (%d lines changed, up to $%.2f)", t.Status, t.File.Path, t.Name, t.Changed, estimate(t))
		}
		for _, s := range meta.Skipped {
			opt.logf("  left out: %s %s (%s)", s.File, s.Name, s.Reason)
		}
		for _, o := range plan.Outside {
			opt.logf("  not in a function: %s, %d lines", o.File, o.Lines)
		}
		for _, u := range plan.Unsupported {
			opt.logf("  not a supported language: %s, %d lines", u.File, u.Lines)
		}
		return nil, nil
	}
	if opt.MaxCost > 0 && total > opt.MaxCost && !opt.Yes {
		if !confirm(fmt.Sprintf("This may cost up to $%.2f, over --max-cost $%.2f. Build anyway?", total, opt.MaxCost)) {
			return nil, fmt.Errorf("estimated cost $%.2f is over --max-cost $%.2f (pass --yes, or a higher --max-cost)", total, opt.MaxCost)
		}
		opt.MaxCost = 0
	}

	objs, err := repo.OpenObjects()
	if err != nil {
		return nil, err
	}
	defer objs.Close()
	// a rebuild: the earlier build is the parent, and its lines are kept where still valid
	parent := ""
	prior := map[string]*levels.Data{}
	var priorModels []string        // the models whose text the earlier build may hold
	if !opt.Fresh && !opt.Scratch { // a scratch build (init --from) builds on the tree and PR heads, not a pair build
		parent = repo.Ref(PairRef(base, head))
		if parent == "" && prRef != nil {
			// a new push to the PR: build on the PR's last build, so lines over code the push did not touch keep
			// their words, and the PR's builds form one history
			parent = repo.Ref(PRRef(prRef))
		}
		if parent != "" {
			if pb, err := store.Read(objs, parent); err == nil {
				for _, d := range pb.Funcs {
					prior[d.File+"\x00"+d.Fn] = d
				}
				priorModels = pb.Meta.Wrote()
				opt.logf("rebuilding on the earlier build %s", parent[:12])
			} else {
				opt.logf("the earlier build %s can not be read (%v); building fresh", parent[:12], err)
				parent = ""
			}
		}
	}
	// the tree of the base commit (init): its functions are the earlier lines of the base sides, so every PR on this
	// base reads the base in the same words; the build writes the base sides it upgraded back into the tree
	treeAt, treeFn := "", map[string]*levels.Data{}
	var tree *store.Build
	if !opt.Fresh {
		if treeAt = repo.Ref(TreeRef(base)); treeAt != "" {
			tb, err := store.Read(objs, treeAt)
			switch {
			case err != nil:
				opt.logf("the tree %s can not be read (%v); building the base sides fresh", treeAt[:12], err)
				treeAt = ""
			case tb.Meta.Prompts != P.Hash || tb.Meta.Rule3 != opt.Rule3:
				// the tree's lines follow other prompts or another --rule3: neither read nor written
				opt.logf("the tree of the base was not read: its prompts or --rule3 differ from this build's")
				treeAt = ""
			default:
				tree = tb
				for _, d := range tb.Funcs {
					if d.Head != nil && len(d.Head.Levels[3]) > 0 {
						treeFn[d.File+"\x00"+d.Fn] = d
					}
				}
				n := 0
				for _, t := range targets {
					if t.File.Base != nil && treeFn[baseKey(t)] != nil {
						n++
					}
				}
				opt.logf("base from the tree %s: %d of %d functions", treeAt[:12], n, len(targets))
			}
		} else {
			// fetch with no argument takes HEAD's tree, which is not this base when the PR branched earlier
			opt.logf("no tree of the base %s here: git strata fetch %s takes the remote's, and git strata sync %s builds it when the remote has only an older one", base[:12], base, base)
		}
	}
	cache, err := model.OpenCache(CachePath())
	if err != nil {
		return nil, err
	}
	defer cache.Close()
	asker := model.NewSession(m, func(s string) { opt.logf("%s", s) })
	var logMu sync.Mutex
	b := &engine.Builder{Model: asker, Cache: cache, Prompts: P, Rule3: opt.Rule3, Log: func(s string) {
		logMu.Lock()
		defer logMu.Unlock()
		opt.logf("  %s", s)
	}}
	results := make([]result, len(targets))
	var mu sync.Mutex
	next := 0
	var wg sync.WaitGroup
	for w := 0; w < opt.Jobs; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next >= len(targets) {
					mu.Unlock()
					return
				}
				k := next
				next++
				mu.Unlock()
				over := overLimit(asker, opt.MaxCost, opt.MaxCalls)
				t := targets[k]
				if over != "" {
					results[k] = result{t: t, err: fmt.Errorf("over %s", over)}
					continue
				}
				f := t.File
				in := engine.Input{Name: t.Name, File: f.Path, Base: f.Base, Head: f.Head, Map: f.Map, Status: t.Status}
				if f.OldPath != f.Path {
					in.BaseFile = f.OldPath
				}
				if f.Head == nil {
					in.File, in.BaseFile = f.OldPath, ""
				}
				if prRef != nil {
					in.PR = fmt.Sprint(prRef.Number)
				}
				in.Prior = prior[in.File+"\x00"+t.Name]
				if hp := opt.HeadPrior[in.File+"\x00"+t.Name]; hp != nil && hp.Head != nil && (in.Prior == nil || in.Prior.Head == nil) {
					p := &levels.Data{}
					if in.Prior != nil {
						c := *in.Prior
						p = &c
					}
					p.Head = hp.Head
					in.Prior = p
				}
				fromTree := false
				if tn := treeFn[baseKey(t)]; tn != nil && f.Base != nil {
					// the tree's lines are the base side's earlier lines; the head keeps the PR's earlier build
					p := &levels.Data{}
					if in.Prior != nil {
						c := *in.Prior
						p = &c
					}
					p.Base, fromTree = tn.Head, true
					in.Prior = p
				}
				opt.logf("%s %s (%s, %d lines changed)", f.Path, t.Name, t.Status, t.Changed)
				d, err := b.Build(in)
				if err == nil {
					if d.Base != nil && f.Base != nil && d.Base.E > 0 {
						d.Base.Blob = objs.Hash("blob", []byte(f.BaseSrc))
					}
					if d.Head != nil && f.Head != nil && d.Head.E > 0 {
						d.Head.Blob = objs.Hash("blob", []byte(f.HeadSrc))
					}
				}
				results[k] = result{t: t, d: d, err: err, fromTree: fromTree}
			}
		}()
	}
	wg.Wait()
	if err := asker.Fatal(); err != nil {
		return nil, fmt.Errorf("the build stopped: %v; nothing was stored. Answers that came back are cached, so a rerun costs less", err)
	}
	build := &store.Build{Meta: meta, Parent: parent}
	reused := false // a function was built on its earlier build, so text of that build's models may be in it
	failed := 0     // functions without an answer from the model
	why := asker.Outage()
	for _, r := range results {
		if r.err != nil {
			var me *model.Error
			if errors.As(r.err, &me) {
				if failed++; why == nil {
					why = r.err
				}
			}
			opt.logf("%s %s: not built: %v", r.t.File.Path, r.t.Name, r.err)
			build.Meta.Skipped = append(build.Meta.Skipped, entry(r.t, r.err.Error()))
			continue
		}
		build.Funcs = append(build.Funcs, r.d)
		build.Meta.Functions = append(build.Meta.Functions, entry(r.t, ""))
		reused = reused || prior[r.d.File+"\x00"+r.t.Name] != nil
		if r.fromTree {
			priorModels = append(priorModels, tree.Meta.Wrote()...)
			reused = true
		}
		build.Meta.Cached += r.d.Stats.Cached
		build.Meta.Frozen += r.d.Stats.Frozen
	}
	// one prompt the model refuses is left out; when all fail, the model failed, and the earlier build is worth more
	if len(build.Funcs) == 0 && (asker.Outage() != nil || failed > 1) {
		return nil, fmt.Errorf("no function was built (%v); nothing was stored. Answers that came back are cached, so a rerun costs less", why)
	}
	// the summary reads the whole diff, so it also runs for a change with no built function (SQL, config only)
	patch, diffErr := "", ""
	if !opt.NoUpper {
		var perr error
		if patch, perr = Patch(repo, base, head); perr != nil {
			opt.logf("summary: git diff failed (%v)", perr)
			diffErr = "git diff failed: " + perr.Error()
		}
	}
	notAsked := ""
	switch {
	case !opt.NoUpper && overLimit(asker, opt.MaxCost, opt.MaxCalls) != "":
		notAsked = "model: not asked, the build reached " + overLimit(asker, opt.MaxCost, opt.MaxCalls)
	case !opt.NoUpper && diffErr != "" && len(build.Funcs) == 0 && len(opt.Fns) == 0:
		notAsked = "diff: " + diffErr // no level 1 and no diff: nothing to summarize
	}
	title, body := "", ""
	if prRef != nil {
		title, body = prRef.Title, prRef.Body
	}
	var u *upper.Data
	if notAsked != "" {
		// the summary is not asked for, and the build says why
		u = (&upper.Builder{Prompts: P}).NotAsked(build.Funcs, title, upper.Sources(title, body, Commits(repo, base, head), build.Funcs), notAsked)
	} else if !opt.NoUpper && (len(build.Funcs) > 0 || (strings.TrimSpace(patch) != "" && len(opt.Fns) == 0)) {
		// with --fn the levels are limited, so a change with none of those functions gets no summary either
		if len(opt.Fns) > 0 {
			opt.logf("summary: --fn limits the levels; the summary still reads the whole diff")
		}
		ub := &upper.Builder{Model: asker, Cache: cache, Prompts: P, Log: b.Log, File: FileAt(repo, base, head), Locks: LockFiles(repo, base, head), DiffError: diffErr}
		u = ub.BuildSummary(build.Funcs, title, patch, upper.Sources(title, body, Commits(repo, base, head), build.Funcs))
	}
	if u != nil {
		if j, err := json.MarshalIndent(u, "", "  "); err == nil {
			build.Upper = append(j, '\n')
		}
		build.Meta.Cached += u.Stats.Cached
		switch {
		case u.Summary != nil:
			opt.logf("above level 1: a summary in %d sections, %d problems left, %d intent sources; %d model calls, $%.2f", len(u.Summary.Sections), len(u.Summary.Problems), len(u.Sources), u.Stats.Calls, u.Stats.Cost)
		default:
			opt.logf("above level 1: no summary (%s); %d model calls, $%.2f", strings.Join(causes(u.Misses), "; "), u.Stats.Calls, u.Stats.Cost)
		}
	}
	// no levels, and the model failed for the summary: an earlier build is worth more
	if err := asker.Outage(); err != nil && len(build.Funcs) == 0 && (u == nil || u.Summary == nil) {
		return nil, fmt.Errorf("no function and no summary was built (%v); nothing was stored", err)
	}
	build.Meta.Calls, build.Meta.Cost, build.Meta.CostUnknown = asker.Calls(), asker.Cost(), asker.Unpriced()
	if reused {
		build.Meta.AddModels(priorModels)
	}
	commit, err := store.Write(objs, build)
	if err != nil {
		return nil, err
	}
	build.Commit = commit
	if opt.Scratch {
		opt.logf("built %d functions (%d left out): %d model calls, %d cached answers, %s", len(build.Funcs), len(build.Meta.Skipped), build.Meta.Calls, build.Meta.Cached, build.Meta.Spent())
		return build, nil
	}
	if err := repo.SetRef(PairRef(base, head), commit); err != nil {
		return nil, err
	}
	if prRef != nil {
		if err := repo.SetRef(PRRef(prRef), commit); err != nil {
			return nil, err
		}
	}
	opt.logf("built %d functions (%d left out): %d model calls, %d cached answers, %s; build %s", len(build.Funcs), len(build.Meta.Skipped), build.Meta.Calls, build.Meta.Cached, build.Meta.Spent(), commit[:12])
	if tree != nil { // read only with the tree's prompts and --rule3 (above)
		if err := upgradeTree(repo, objs, base, treeAt, tree, results, build.Meta.Wrote(), opt.logf); err != nil {
			opt.logf("the tree was not updated: %v", err)
		}
	}
	return build, nil
}

// result is one function of a build: its levels, or why it was not built.
type result struct {
	t        *discover.Target
	d        *levels.Data
	err      error
	fromTree bool // the base side's earlier lines came from the tree of the base commit
}

// baseKey is the key of a target's base side in a tree: the base path and the name.
func baseKey(t *discover.Target) string {
	path := t.File.OldPath
	if path == "" {
		path = t.File.Path
	}
	return path + "\x00" + t.Name
}

// upgradeTree writes the base sides a build made from the tree back into it, as a new commit on the tree: the next
// PR on this base finds them built by the full algorithm. A tree that moved meanwhile is left alone.
func upgradeTree(repo *gitx.Repo, objs *gitx.Objects, base, treeAt string, tree *store.Build, results []result, models []string, logf func(string, ...any)) error {
	up := map[string]*levels.Data{}
	for _, r := range results {
		if !r.fromTree || r.err != nil || r.d == nil || r.d.Base == nil || len(r.d.Base.Levels[3]) == 0 {
			continue
		}
		file := r.t.File.OldPath
		if file == "" {
			file = r.t.File.Path
		}
		up[baseKey(r.t)] = treeNode(file, r.t.Name, r.d, "base")
	}
	for _, d := range tree.Funcs { // a base side the same as the tree's node changes nothing
		if u := up[d.File+"\x00"+d.Fn]; u != nil && sameLevels(u.Head, d.Head) {
			delete(up, d.File+"\x00"+d.Fn)
		}
	}
	if len(up) == 0 {
		return nil
	}
	if now := repo.Ref(TreeRef(base)); now != treeAt {
		return fmt.Errorf("it moved to %s during the build", now[:min(12, len(now))])
	}
	next := *tree
	next.Parent, next.Commit = treeAt, ""
	next.Funcs = make([]*levels.Data, len(tree.Funcs))
	for i, d := range tree.Funcs {
		if u := up[d.File+"\x00"+d.Fn]; u != nil {
			d = u
		}
		next.Funcs[i] = d
	}
	next.Meta.AddModels(append(tree.Meta.Wrote(), models...))
	commit, err := store.Write(objs, &next)
	if err != nil {
		return err
	}
	// in one step, so a tree that another build moved meanwhile is left alone
	if err := repo.SetRefFrom(TreeRef(base), commit, treeAt); err != nil {
		return fmt.Errorf("it moved during the build, or git refused the update: %w", err)
	}
	logf("the tree of %s now has %d base sides built in full: %s", base[:12], len(up), commit[:12])
	return nil
}

// sameLevels tells whether two sides have the same lines at every level (place, indent and text).
func sameLevels(a, b *levels.Side) bool {
	if a == nil || b == nil || len(a.Levels) != len(b.Levels) {
		return false
	}
	for k, ls := range a.Levels {
		if len(ls) != len(b.Levels[k]) {
			return false
		}
		for i, l := range ls {
			o := b.Levels[k][i]
			if l.S != o.S || l.E != o.E || l.Indent != o.Indent || l.Text != o.Text {
				return false
			}
		}
	}
	return true
}

// treeNode is one side of a build's function as a tree function: new, with that side as its head.
func treeNode(file, name string, d *levels.Data, tag string) *levels.Data {
	s := untagged(d.SideOf(tag))
	var all []int
	for n := s.S; n <= s.E; n++ {
		all = append(all, n)
	}
	return &levels.Data{File: file, Fn: name, Rule3: d.Rule3, Status: "new",
		Fallbacks: sideNotes(d.Fallbacks, tag), RuleMisses: sideNotes(d.RuleMisses, tag), Base: levels.Empty(),
		Head: s, Added: all, Deleted: []int{}, Hunks: []levels.Hunk{}, H2B: levels.IntMap{}, P2B: levels.IntMap{}, Aligned: []string{}}
}

// untagged is a copy of a side without what belongs to one PR's diff: the "  # …" notes and the "•" deltas. The
// tree serves every PR.
func untagged(s *levels.Side) *levels.Side {
	c := *s
	c.Levels = map[int][]*levels.Line{}
	for k, ls := range s.Levels {
		for _, l := range ls {
			x := *l
			x.Text = engine.Untag(l.Text)
			x.Delta, x.DeltaCode = nil, ""
			c.Levels[k] = append(c.Levels[k], &x)
		}
	}
	return &c
}

// sideNotes are a function's notes about one side ("base P3: …").
func sideNotes(notes []string, tag string) []string {
	out := []string{}
	for _, n := range notes {
		if strings.HasPrefix(n, tag+" ") {
			out = append(out, n)
		}
	}
	return out
}

// Patch is the change's unified diff (two lines of context) for the summary, without lock files.
// The prefixes and quotePath are set here, so a user's diff.noprefix or a path with non-ASCII letters does not change
// the "+++ b/<path>" lines the summary's checks read.
func Patch(repo *gitx.Repo, base, head string) (string, error) {
	// --no-textconv: a textconv filter (git-crypt) would turn a file's raw bytes into its plain text, which must not
	// reach the model; the summary reads the same blobs FileAt reads. --submodule=short keeps the "diff --git" form.
	args := []string{"-c", "core.quotePath=false", "diff", "-U2", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short", "-M", "--src-prefix=a/", "--dst-prefix=b/", base, head, "--", "."}
	for _, l := range lockSpecs {
		args = append(args, ":(exclude,"+strings.TrimPrefix(l, ":("))
	}
	return repo.Run(args...)
}

// SummaryEstimate is the most the summary above level 1 costs: two calls over a full prompt (measured $0.11–0.59).
const SummaryEstimate = 1.20

// lockSpecs are the lock files the summary's diff leaves out: generated, long, and seldom worth reading.
var lockSpecs = []string{":(glob)**/*.lock", ":(glob)**/pnpm-lock.yaml", ":(glob)**/package-lock.json", ":(glob)**/go.sum"}

// LockFiles names the lock files the change touches (left out of the summary's diff).
func LockFiles(repo *gitx.Repo, base, head string) []string {
	out, err := repo.Run(append([]string{"-c", "core.quotePath=false", "diff", "--name-only", base, head, "--"}, lockSpecs...)...)
	if err != nil {
		return nil
	}
	var files []string
	for _, l := range strings.Split(out, "\n") {
		if l != "" {
			files = append(files, l) // a path may hold spaces
		}
	}
	return files
}

// FileAt reads whole files at base (head false) or head, for names that resolve past a function's end; cached per
// path, nil when git cannot show the file.
func FileAt(repo *gitx.Repo, base, head string) upper.FileFunc {
	cache := map[string][]string{}
	return func(path string, atHead bool) []string {
		rev := base
		if atHead {
			rev = head
		}
		key := rev + ":" + path
		if l, ok := cache[key]; ok {
			return l
		}
		src, err := repo.Show(rev, path)
		var l []string
		if err == nil {
			l = strings.Split(src, "\n")
		}
		cache[key] = l
		return l
	}
}

// Commits are the commit messages of base..head (merge commits left out): one of the sources of stated intent.
func Commits(repo *gitx.Repo, base, head string) []upper.Commit {
	out, err := repo.Run("log", "--no-merges", "--format=%H%x00%B%x1e", base+".."+head)
	if err != nil {
		return nil
	}
	var cs []upper.Commit
	for _, rec := range strings.Split(out, "\x1e") {
		p := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 2)
		if len(p) == 2 && strings.TrimSpace(p[1]) != "" {
			cs = append(cs, upper.Commit{Sha: p[0], Message: strings.TrimSpace(p[1])})
		}
	}
	return cs
}

// reTestDir is a folder of tests, in any language.
var reTestDir = regexp.MustCompile(`(^|/)(__tests__|__mocks__|tests?|spec|e2e)/`)

// IsTest reports a test function: one in a test folder, or one its language names as a test (by file or by name).
func IsTest(path, name string) bool {
	if reTestDir.MatchString(path) {
		return true
	}
	l := langs.For(path)
	return l != nil && l.IsTest(path, name)
}
