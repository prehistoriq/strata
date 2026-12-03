package app

import (
	"fmt"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/store"
)

// Sync brings the tree up to rev: init --from, with the earlier tree found for you as the newest ancestor of rev
// that has one. A revision with a finished tree is left alone (a nil build, no model calls); a tree that --max-cost
// or --max-calls stopped is built again, the rest of it only. With no tree among the ancestors, it builds one in
// full, as init does.
func Sync(repo *gitx.Repo, rev string, opt InitOptions) (*store.Build, error) {
	logf := func(f string, a ...any) {
		if opt.Log != nil {
			opt.Log(fmt.Sprintf(f, a...))
		}
	}
	if rev == "" {
		rev = "HEAD"
	}
	if len(opt.Fns) > 0 {
		return nil, fmt.Errorf("sync builds the whole tree; --fn is for init")
	}
	head, err := repo.RevParse(rev)
	if err != nil {
		return nil, err
	}
	own := repo.Ref(TreeRef(head)) != ""
	if own {
		t, err := readTree(repo, head)
		if err != nil {
			return nil, err
		}
		if !unfinished(t) {
			logf("%s already has a tree; nothing to do", head[:12])
			return nil, nil
		}
		// a sync stopped by --max-cost or --max-calls: build again from the earlier tree; answers are cached
		logf("the tree of %s is unfinished (a limit stopped it); building the rest", head[:12])
	}
	from, err := nearestTree(repo, head)
	if err != nil {
		return nil, err
	}
	switch {
	case from == "" && own:
		// a first tree that a limit stopped: finish it in its own folders, with its --tests and --max-lines
		if len(opt.Paths) > 0 {
			logf("--path is for a first tree; the unfinished tree keeps its folders")
		}
		opt.resume = true
		return Init(repo, head, opt)
	case from == "":
		if sh, _ := repo.Run("rev-parse", "--is-shallow-repository"); strings.TrimSpace(sh) == "true" {
			return nil, fmt.Errorf("no ancestor of %s has a tree, and this is a shallow clone: its trees may be in the history it cut off (fetch more history, or run init --from <commit with a tree>)", head[:12])
		}
		logf("no earlier tree among the ancestors of %s; building one in full", head[:12])
	default:
		logf("the newest earlier tree is at %s", from[:12])
	}
	if from != "" && len(opt.Paths) > 0 {
		logf("--path is for a first tree; the tree keeps the folders of the earlier one")
		opt.Paths = nil
	}
	opt.From = from
	return Init(repo, head, opt)
}

// reasonOverLimit starts the reason of a function a tree left out because a limit stopped its build; sync finds
// unfinished trees by it, so trees already stored must keep matching
const reasonOverLimit = "not built: the build reached "

// unfinished tells whether a tree left out functions because a limit stopped its build.
func unfinished(t *store.Build) bool {
	for _, e := range t.Meta.Skipped {
		if strings.HasPrefix(e.Reason, reasonOverLimit) {
			return true
		}
	}
	return false
}

// nearestTree is the newest ancestor of head (head left out) that has a tree; "" when none has one.
func nearestTree(repo *gitx.Repo, head string) (string, error) {
	refs, err := repo.Run("for-each-ref", "--format=%(refname)", "refs/strata/tree/")
	if err != nil {
		return "", err
	}
	has := map[string]bool{}
	for _, r := range strings.Fields(refs) {
		has[strings.TrimPrefix(r, "refs/strata/tree/")] = true
	}
	if len(has) == 0 {
		return "", nil
	}
	revs, err := repo.Run("rev-list", head+"^@") // all ancestors, newest first (none for a root commit)
	if err != nil {
		return "", err
	}
	for _, c := range strings.Fields(revs) {
		if has[c] {
			return c, nil
		}
	}
	return "", nil
}
