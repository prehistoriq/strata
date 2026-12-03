package gitx

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Objects writes and reads git objects. Blobs and trees are written as loose objects directly (many small objects:
// one git process each would be slow); commits and refs go through git.
type Objects struct {
	repo   *Repo
	dir    string // the objects folder
	newH   func() hash.Hash
	mu     sync.Mutex
	cat    *exec.Cmd
	catIn  io.WriteCloser
	catOut *bufio.Reader
}

// OpenObjects opens the object store of a repository.
func (r *Repo) OpenObjects() (*Objects, error) {
	dir, err := r.Run("rev-parse", "--git-path", "objects")
	if err != nil {
		return nil, err
	}
	// relative to the folder git ran in
	dir = strings.TrimSpace(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(r.Dir, dir)
	}
	o := &Objects{repo: r, dir: dir, newH: sha1.New}
	if f, err := r.Run("rev-parse", "--show-object-format"); err == nil && strings.TrimSpace(f) == "sha256" {
		o.newH = sha256.New
	}
	return o, nil
}

// Hash is the id of an object of a type with the given content.
func (o *Objects) Hash(typ string, data []byte) string {
	h := o.newH()
	fmt.Fprintf(h, "%s %d\x00", typ, len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// Write stores an object and returns its id.
func (o *Objects) Write(typ string, data []byte) (string, error) {
	id := o.Hash(typ, data)
	path := filepath.Join(o.dir, id[:2], id[2:])
	if _, err := os.Stat(path); err == nil {
		return id, nil
	}
	var buf bytes.Buffer
	z := zlib.NewWriter(&buf)
	fmt.Fprintf(z, "%s %d\x00", typ, len(data))
	z.Write(data)
	z.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp_obj_")
	if err != nil {
		return "", err
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	tmp.Close()
	os.Chmod(tmp.Name(), 0o444)
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		if _, e := os.Stat(path); e == nil {
			return id, nil
		}
		return "", err
	}
	return id, nil
}

// Blob stores a blob.
func (o *Objects) Blob(data []byte) (string, error) { return o.Write("blob", data) }

// Entry is one entry of a tree.
type Entry struct {
	Name string
	Tree bool
	ID   string
}

// Tree stores a tree of entries (sorted as git sorts them: a folder as if its name ended with "/").
func (o *Objects) Tree(entries []Entry) (string, error) {
	es := append([]Entry{}, entries...)
	key := func(e Entry) string {
		if e.Tree {
			return e.Name + "/"
		}
		return e.Name
	}
	sort.Slice(es, func(a, b int) bool { return key(es[a]) < key(es[b]) })
	var buf bytes.Buffer
	for _, e := range es {
		if e.Name == "" || strings.ContainsAny(e.Name, "/\x00") {
			return "", fmt.Errorf("bad tree entry name %q", e.Name)
		}
		mode := "100644"
		if e.Tree {
			mode = "40000"
		}
		raw, err := hex.DecodeString(e.ID)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&buf, "%s %s\x00", mode, e.Name)
		buf.Write(raw)
	}
	return o.Write("tree", buf.Bytes())
}

// Commit makes a commit of a tree, with an optional parent, and returns its id.
func (o *Objects) Commit(tree, parent, message string) (string, error) {
	args := []string{"commit-tree", tree}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	args = append(args, "-F", "-")
	cmd := exec.Command("git", append([]string{"-C", o.repo.Dir}, args...)...)
	cmd.Stdin = strings.NewReader(message)
	// a build is made by the tool; the user's identity is used when set, else a fixed one
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME="+envOr("GIT_AUTHOR_NAME", o.repo.config("user.name", "strata")),
		"GIT_AUTHOR_EMAIL="+envOr("GIT_AUTHOR_EMAIL", o.repo.config("user.email", "strata@localhost")),
		"GIT_COMMITTER_NAME="+envOr("GIT_COMMITTER_NAME", o.repo.config("user.name", "strata")),
		"GIT_COMMITTER_EMAIL="+envOr("GIT_COMMITTER_EMAIL", o.repo.config("user.email", "strata@localhost")))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git commit-tree: %v: %s", err, errb.String())
	}
	return strings.TrimSpace(out.String()), nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (r *Repo) config(key, def string) string {
	if v, err := r.Run("config", "--get", key); err == nil && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

// SetRef points a ref at a commit.
func (r *Repo) SetRef(ref, id string) error {
	_, err := r.Run("update-ref", ref, id)
	return err
}

// SetRefFrom points ref at id only if it still points at old ("": only if it does not exist), in one step.
func (r *Repo) SetRefFrom(ref, id, old string) error {
	if old == "" {
		old = strings.Repeat("0", len(id))
	}
	_, err := r.Run("update-ref", ref, id, old)
	return err
}

// Ref resolves a ref, or "" when it does not exist.
func (r *Repo) Ref(ref string) string {
	s, err := r.Run("rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// Read reads an object: its type and content.
func (o *Objects) Read(id string) (string, []byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cat == nil {
		o.cat = exec.Command("git", "-C", o.repo.Dir, "cat-file", "--batch")
		in, err := o.cat.StdinPipe()
		if err != nil {
			return "", nil, err
		}
		out, err := o.cat.StdoutPipe()
		if err != nil {
			return "", nil, err
		}
		if err := o.cat.Start(); err != nil {
			return "", nil, err
		}
		o.catIn, o.catOut = in, bufio.NewReaderSize(out, 1<<16)
	}
	if _, err := fmt.Fprintln(o.catIn, id); err != nil {
		return "", nil, err
	}
	head, err := o.catOut.ReadString('\n')
	if err != nil {
		return "", nil, err
	}
	f := strings.Fields(head)
	if len(f) == 2 && f[1] == "missing" {
		return "", nil, fmt.Errorf("object %s missing", id)
	}
	if len(f) != 3 {
		return "", nil, fmt.Errorf("cat-file: %q", head)
	}
	n, _ := strconv.Atoi(f[2])
	data := make([]byte, n+1)
	if _, err := io.ReadFull(o.catOut, data); err != nil {
		return "", nil, err
	}
	return f[1], data[:n], nil
}

// ReadTree reads a tree's entries.
func (o *Objects) ReadTree(id string) ([]Entry, error) {
	typ, data, err := o.Read(id)
	if err != nil {
		return nil, err
	}
	if typ == "commit" {
		line := strings.SplitN(string(data), "\n", 2)[0]
		return o.ReadTree(strings.TrimPrefix(line, "tree "))
	}
	if typ != "tree" {
		return nil, fmt.Errorf("%s is a %s, not a tree", id, typ)
	}
	size := o.newH().Size()
	var out []Entry
	for len(data) > 0 {
		sp := bytes.IndexByte(data, ' ')
		nul := bytes.IndexByte(data, 0)
		if sp < 0 || nul < 0 || nul+1+size > len(data) {
			return nil, fmt.Errorf("bad tree %s", id)
		}
		mode := string(data[:sp])
		out = append(out, Entry{Name: string(data[sp+1 : nul]), Tree: mode == "40000", ID: hex.EncodeToString(data[nul+1 : nul+1+size])})
		data = data[nul+1+size:]
	}
	return out, nil
}

// Close stops the reader.
func (o *Objects) Close() {
	if o.cat != nil {
		o.catIn.Close()
		o.cat.Wait()
		o.cat = nil
	}
}
