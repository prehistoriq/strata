package app

import (
	"fmt"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/store"
)

// Sync brings the tree up to rev: init --from, with the earlier tree found for you as the newest ancestor of rev
// that has one. A revision that already has a tree is left alone (a nil build, no model calls). With no tree among
// the ancestors, it builds one in full, as init does.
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
	if repo.Ref(TreeRef(head)) != "" {
		logf("%s already has a tree; nothing to do", head[:12])
		return nil, nil
	}
	from, err := nearestTree(repo, head)
	if err != nil {
		return nil, err
	}
	if from == "" {
		if sh, _ := repo.Run("rev-parse", "--is-shallow-repository"); strings.TrimSpace(sh) == "true" {
			return nil, fmt.Errorf("no ancestor of %s has a tree, and this is a shallow clone: its trees may be in the history it cut off (fetch more history, or run init --from <commit with a tree>)", head[:12])
		}
		logf("no earlier tree among the ancestors of %s; building one in full", head[:12])
	} else {
		logf("the newest earlier tree is at %s", from[:12])
	}
	if from != "" && len(opt.Paths) > 0 {
		logf("--path is for a first tree; the tree keeps the folders of the earlier one")
		opt.Paths = nil
	}
	opt.From = from
	return Init(repo, head, opt)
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
