package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/pr"
	"github.com/prehistoriq/strata/internal/store"
)

var rePRURL = regexp.MustCompile(`^https?://([^/]+)/([^/]+)/([^/]+)/pull/(\d+)`)

// Locate finds the newest build named by arg: "base..head", a PR number of this repository, or a PR URL. It
// returns the repository that holds the build (a clone, for a PR of another repository) and the build's ref.
func Locate(dir *gitx.Repo, arg string) (*gitx.Repo, string, error) {
	if rev, ok := strings.CutPrefix(arg, "tree:"); ok {
		if dir == nil {
			return nil, "", fmt.Errorf("not in a git repository")
		}
		if rev == "" {
			rev = "HEAD"
		}
		h, err := dir.RevParse(rev)
		if err != nil {
			return nil, "", err
		}
		return dir, TreeRef(h), nil
	}
	if strings.Contains(arg, "..") && !strings.Contains(arg, "://") {
		p := strings.SplitN(arg, "..", 2)
		if dir == nil {
			return nil, "", fmt.Errorf("not in a git repository")
		}
		b, err := dir.RevParse(p[0])
		if err != nil {
			return nil, "", err
		}
		h, err := dir.RevParse(p[1])
		if err != nil {
			return nil, "", err
		}
		return dir, PairRef(b, h), nil
	}
	ref := &store.PRRef{Host: "github.com"}
	repo := dir
	if m := rePRURL.FindStringSubmatch(arg); m != nil {
		ref.Host, ref.Owner, ref.Repo = m[1], m[2], m[3]
		ref.Number, _ = strconv.Atoi(m[4])
		if dir != nil {
			if _, o, n := pr.Slug(dir); strings.EqualFold(o, ref.Owner) && strings.EqualFold(n, ref.Repo) {
				return dir, PRRef(ref), nil
			}
		}
		repo = pr.CloneRepo(ref.Host, ref.Owner, ref.Repo)
		if repo == nil {
			return nil, "", fmt.Errorf("no build of %s: the repository was never cloned", arg)
		}
		return repo, PRRef(ref), nil
	}
	n, err := strconv.Atoi(strings.TrimPrefix(arg, "#"))
	if err != nil {
		return nil, "", fmt.Errorf("give base..head, a PR number, a PR URL or tree:<rev>, not %q", arg)
	}
	if dir == nil {
		return nil, "", fmt.Errorf("not in a git repository")
	}
	_, ref.Owner, ref.Repo = pr.Slug(dir)
	if ref.Owner == "" {
		return nil, "", fmt.Errorf("no GitHub remote in this repository; give the PR as a URL")
	}
	ref.Number = n
	return repo, PRRef(ref), nil
}

// Load reads the newest build named by arg, or the build at commit rev when rev is given.
func Load(dir *gitx.Repo, arg string) (*gitx.Repo, *store.Build, error) {
	repo, ref, err := Locate(dir, arg)
	if err != nil {
		return nil, nil, err
	}
	id := repo.Ref(ref)
	if id == "" {
		if rev, ok := strings.CutPrefix(arg, "tree:"); ok {
			return nil, nil, fmt.Errorf("no tree of %s yet (run: git strata init %s)", rev, rev)
		}
		return nil, nil, fmt.Errorf("no build of %s yet (run: git strata build %s)", arg, arg)
	}
	objs, err := repo.OpenObjects()
	if err != nil {
		return nil, nil, err
	}
	defer objs.Close()
	b, err := store.Read(objs, id)
	return repo, b, err
}
