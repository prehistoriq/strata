package app

import (
	"bytes"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
)

// Trees and PR builds travel between machines as git refs, the way branches do: fetch takes what a remote has, push
// sends what is new, and neither ever forces. A tree is per commit and a PR build per PR, so two machines clash only
// when both build the same one; then the build that reached the remote first stays, on every machine.

const (
	treeNS  = "refs/strata/tree/"
	prNS    = "refs/strata/pr/"
	stageNS = "refs/strata-fetch/" // where fetch puts a remote's refs while it compares them with the local ones
)

// pushBatch is how many refs one git push sends: their refspecs must fit on a command line (a tree's is 115 bytes).
var pushBatch = 2000

// Moved is what fetch or push did to one ref.
type Moved struct {
	Ref   string
	State string // fetch: fetched, updated, kept, replaced, current; push: pushed, current, skipped, refused
	From  string // the local commit before (fetch), or the remote's (push)
	To    string // the commit after
	Why   string // for kept, replaced, skipped and refused
}

// remoteRefs lists the trees and PR builds a remote has.
func remoteRefs(repo *gitx.Repo, remote string) (map[string]string, error) {
	out, err := repo.Run("ls-remote", remote, treeNS+"*", prNS+"*")
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		// a ref to a tag object also lists its peeled "^{}" line, which is no ref to fetch
		if id, ref, ok := strings.Cut(l, "\t"); ok && !strings.HasSuffix(ref, "^{}") {
			refs[ref] = id
		}
	}
	return refs, nil
}

func isAncestor(repo *gitx.Repo, a, b string) bool {
	_, err := repo.Run("merge-base", "--is-ancestor", a, b)
	return err == nil
}

func hasCommit(repo *gitx.Repo, id string) bool {
	_, err := repo.Run("cat-file", "-e", id+"^{commit}")
	return err == nil
}

// Fetch takes from remote the tree a build of rev needs and every PR build. The tree is the remote's tree of rev or
// of its newest ancestor that has one: what a PR build on rev reads as its base, and what sync starts from. The PR
// builds are what sync takes merged functions from, and what a new push to a PR builds on.
//
// A ref the local repository lacks is created, and one the remote moved ahead is fast-forwarded. A local ref ahead
// of the remote's (built here, not pushed yet) is kept. When both moved apart, the remote's replaces the local one:
// it was pushed first.
func Fetch(repo *gitx.Repo, remote, rev string, logf func(string, ...any)) ([]Moved, error) {
	if rev == "" {
		rev = "HEAD"
	}
	head, err := repo.RevParse(rev)
	if err != nil {
		return nil, err
	}
	refs, err := remoteRefs(repo, remote)
	if err != nil {
		return nil, err
	}
	var want []string
	revs, err := repo.Run("rev-list", head) // rev and its ancestors, newest first
	if err != nil {
		return nil, err
	}
	for _, c := range strings.Fields(revs) {
		if _, ok := refs[TreeRef(c)]; ok {
			want = append(want, TreeRef(c))
			if c != head && repo.Ref(TreeRef(head)) == "" {
				// a build on head reads only head's own tree; sync builds it from this one
				logf("%s has no tree of %s; taking its ancestor %s's (git strata sync %s builds the tree of %s)", remote, head[:12], c[:12], rev, head[:12])
			}
			break
		}
	}
	if len(want) == 0 {
		logf("%s has no tree of %s or of its ancestors", remote, head[:12])
	}
	trees := len(want)
	for ref := range refs {
		if strings.HasPrefix(ref, prNS) {
			want = append(want, ref)
		}
	}
	sort.Strings(want[trees:]) // the tree first, then the PR builds in order
	if len(want) == 0 {
		return []Moved{}, nil
	}
	// the refspecs go on stdin, and the staged refs go in one update-ref: a remote's PR builds only grow in number,
	// and one argument per ref would outgrow the command line
	var specs, drop strings.Builder
	for _, ref := range want {
		stage := stageNS + strings.TrimPrefix(ref, "refs/")
		specs.WriteString("+" + ref + ":" + stage + "\n")
		drop.WriteString("delete " + stage + "\n")
	}
	defer repo.RunIn(drop.String(), "update-ref", "--stdin")
	if _, err := repo.RunIn(specs.String(), "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--refmap=", "--stdin", remote); err != nil {
		return nil, err
	}
	moved := []Moved{}
	for _, ref := range want {
		theirs := refs[ref]
		mine := repo.Ref(ref)
		m := Moved{Ref: ref, From: mine, To: theirs}
		switch {
		case mine == "":
			m.State = "fetched"
		case mine == theirs:
			m.State = "current"
		case isAncestor(repo, mine, theirs):
			m.State = "updated"
		case isAncestor(repo, theirs, mine):
			m.State, m.To, m.Why = "kept", mine, "built here after "+remote+"'s; push it"
		default:
			m.State, m.Why = "replaced", "another build of it reached "+remote+" first; the one built here, "+mine+", is dropped"
		}
		if m.To != mine {
			if err := repo.SetRefFrom(ref, m.To, mine); err != nil {
				return moved, fmt.Errorf("%s: %w", ref, err)
			}
		}
		moved = append(moved, m)
	}
	return moved, nil
}

// Push sends to remote the trees and PR builds that are new there, or ahead of the remote's. It never forces: a ref
// the remote has and the local one does not build on is skipped, and fetch then takes the remote's.
func Push(repo *gitx.Repo, remote string) ([]Moved, error) {
	refs, err := remoteRefs(repo, remote)
	if err != nil {
		return nil, err
	}
	out, err := repo.Run("for-each-ref", "--format=%(refname) %(objectname)", treeNS, prNS)
	if err != nil {
		return nil, err
	}
	moved := []Moved{}
	var send []Moved
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		ref, mine, ok := strings.Cut(l, " ")
		if !ok {
			continue
		}
		theirs := refs[ref]
		m := Moved{Ref: ref, From: theirs, To: mine}
		switch {
		case theirs == mine:
			m.State = "current"
		case theirs == "" || hasCommit(repo, theirs) && isAncestor(repo, theirs, mine):
			send = append(send, m)
			continue
		case !hasCommit(repo, theirs):
			m.State, m.Why = "skipped", remote+" has a build of it that is not here: run git strata fetch"
		default:
			m.State, m.Why = "skipped", "another build of it reached "+remote+" first: run git strata fetch to take it"
		}
		moved = append(moved, m)
	}
	// git push has no --stdin: send the refs in batches that fit on a command line
	for len(send) > 0 {
		batch := send[:min(pushBatch, len(send))]
		send = send[len(batch):]
		args := []string{"push", "--porcelain", "--no-verify", remote}
		for _, m := range batch {
			args = append(args, m.Ref+":"+m.Ref)
		}
		// git push exits 1 when it refused a ref; its porcelain lines on stdout say which
		cmd := exec.Command("git", append([]string{"-C", repo.Dir}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		runErr := cmd.Run()
		flags := map[string]string{}
		for _, l := range strings.Split(stdout.String(), "\n") {
			// "<flag>\t<from>:<to>\t<summary> (<reason>)"
			p := strings.SplitN(l, "\t", 3)
			if len(p) < 3 || len(p[0]) != 1 {
				continue
			}
			_, to, _ := strings.Cut(p[1], ":")
			flags[to] = p[0] + "\t" + p[2]
		}
		if runErr != nil && len(flags) == 0 {
			return moved, fmt.Errorf("git push: %v: %s", runErr, strings.TrimSpace(stderr.String()))
		}
		for _, m := range batch {
			f := flags[m.Ref]
			switch {
			case f == "":
				m.State, m.Why = "refused", "git push did not report it"
			case f[0] == '!':
				m.State, m.Why = "refused", strings.TrimSpace(f[2:])
			case f[0] == '=':
				m.State = "current"
			default:
				m.State = "pushed"
			}
			moved = append(moved, m)
		}
	}
	sort.Slice(moved, func(a, b int) bool { return moved[a].Ref < moved[b].Ref })
	return moved, nil
}
