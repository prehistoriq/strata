// Package pr turns a pull request into a pair of revisions. Only GitHub, through the gh CLI, for now.
package pr

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/store"
)

// Resolved is a pull request and the pair of revisions that is its change.
type Resolved struct {
	Ref  store.PRRef
	Base string // the commit the change starts from
	Head string // the commit the change ends at
	Repo *gitx.Repo
}

var reURL = regexp.MustCompile(`^https?://([^/]+)/([^/]+)/([^/]+)/pull/(\d+)`)
var reRemote = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(\.git)?/?$`)

// Slug is the GitHub remote, owner and name of a repository, from its remotes ("origin" first).
func Slug(repo *gitx.Repo) (remote, owner, name string) {
	out, err := repo.Run("remote", "-v")
	if err != nil {
		return "", "", ""
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		if m := reRemote.FindStringSubmatch(f[1]); m != nil {
			if remote == "" || f[0] == "origin" {
				remote, owner, name = f[0], m[1], m[2]
			}
		}
	}
	return remote, owner, name
}

// CacheDir is where clones of other repositories go.
func CacheDir() string {
	if d := os.Getenv("STRATA_CACHE"); d != "" {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "strata")
	}
	return filepath.Join(os.TempDir(), "strata")
}

type ghPR struct {
	Number   int    `json:"number"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	State    string `json:"state"`
	URL      string `json:"html_url"`
	MergedAt string `json:"merged_at"`
	Merge    string `json:"merge_commit_sha"`
	Head     struct {
		Sha string `json:"sha"`
	} `json:"head"`
	Base struct {
		Sha string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"base"`
}

// Resolve resolves a PR given as a number (of the repository at dir) or a URL. A PR of another repository is
// worked on in a clone under CacheDir.
func Resolve(dir *gitx.Repo, arg string, logf func(string, ...any)) (*Resolved, error) {
	host, owner, name, num := "github.com", "", "", 0
	if m := reURL.FindStringSubmatch(arg); m != nil {
		host, owner, name = m[1], m[2], m[3]
		num, _ = strconv.Atoi(m[4])
	} else {
		n, err := strconv.Atoi(strings.TrimPrefix(arg, "#"))
		if err != nil {
			return nil, fmt.Errorf("not a PR number or URL: %s", arg)
		}
		num = n
	}
	repo := dir
	remote, ro, rn := "", "", ""
	if dir != nil {
		remote, ro, rn = Slug(dir)
	}
	if owner == "" {
		if ro == "" {
			return nil, fmt.Errorf("no GitHub remote in this repository; give the PR as a URL")
		}
		owner, name = ro, rn
	}
	if dir == nil || !strings.EqualFold(owner, ro) || !strings.EqualFold(name, rn) {
		var err error
		if repo, err = clone(host, owner, name, logf); err != nil {
			return nil, err
		}
		remote = "origin"
	}
	api := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, name, num)
	if host != "github.com" {
		api = "--hostname=" + host + " " + api
	}
	out, err := exec.Command("gh", append([]string{"api"}, strings.Fields(api)...)...).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("gh api %s: %s", api, strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("gh api: %v", err)
	}
	var p ghPR
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, err
	}
	state := strings.ToLower(p.State)
	if p.MergedAt != "" {
		state = "merged"
	}
	r := &Resolved{Ref: store.PRRef{Host: host, Owner: owner, Repo: name, Number: p.Number, Title: p.Title, Body: p.Body, URL: p.URL, State: state}, Repo: repo}
	has := func(id string) bool { _, err := repo.Run("cat-file", "-e", id+"^{commit}"); return err == nil }
	fetch := func(refs ...string) {
		logf("fetching %s", strings.Join(refs, " "))
		repo.Run(append([]string{"fetch", "--quiet", remote}, refs...)...)
	}
	if p.MergedAt != "" && p.Merge != "" {
		// merged: the change is what the merge brought in (for squash and rebase merges, the last commit)
		m := p.Merge
		if !has(m) {
			fetch(p.Base.Ref)
		}
		if !has(m) {
			fetch(m)
		}
		if !has(m) {
			return nil, fmt.Errorf("merge commit %s is not in the repository", m)
		}
		base, err := repo.RevParse(m + "^1")
		if err != nil {
			return nil, err
		}
		r.Base, r.Head = base, m
		return r, nil
	}
	// open (or closed without merging): from where it left the base branch to its head
	if !has(p.Head.Sha) {
		fetch(fmt.Sprintf("refs/pull/%d/head", num))
	}
	if !has(p.Base.Sha) {
		fetch(p.Base.Ref)
	}
	if !has(p.Head.Sha) || !has(p.Base.Sha) {
		return nil, fmt.Errorf("the PR's commits are not in the repository (head %s, base %s)", p.Head.Sha, p.Base.Sha)
	}
	mb, err := repo.Run("merge-base", p.Base.Sha, p.Head.Sha)
	if err != nil {
		return nil, err
	}
	r.Base, r.Head = strings.TrimSpace(mb), p.Head.Sha
	return r, nil
}

// CloneRepo is the clone of a repository under CacheDir, or nil when there is none.
func CloneRepo(host, owner, name string) *gitx.Repo {
	dir := filepath.Join(CacheDir(), "repos", host, owner, name+".git")
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return nil
	}
	return &gitx.Repo{Dir: dir}
}

// clone makes (or reuses) a bare clone of a repository.
func clone(host, owner, name string, logf func(string, ...any)) (*gitx.Repo, error) {
	dir := filepath.Join(CacheDir(), "repos", host, owner, name+".git")
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		return &gitx.Repo{Dir: dir}, nil
	}
	logf("cloning %s/%s into %s", owner, name, dir)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	cmd := exec.Command("git", "clone", "--bare", "--quiet", fmt.Sprintf("https://%s/%s/%s.git", host, owner, name), dir)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git clone: %v", err)
	}
	return &gitx.Repo{Dir: dir}, nil
}
