// Package prompts holds the texts the builder sends to the model. A folder with files of the same names can
// replace them (--prompts), so they can be tuned without a rebuild.
package prompts

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

//go:embed style.txt phrase-kinds.json phrases.txt rewrite.txt summary.txt verify.txt pairs.txt
var files embed.FS

// Set is one set of prompts.
type Set struct {
	Style   string            // the style and rules, first in every prompt
	Kinds   map[string]string // what to write for each kind of slot
	Phrases string            // the phrase prompt's instruction line ({FILE}, {NAME})
	Rewrite string            // the rewrite prompt's instructions ({NAME}, {FILE}, {WANT}, {MAXLEN})
	Summary string            // one cited summary over level 1 ({SOURCES}, {LEVEL1}, {DIFF}, {MAXLINES}, {MAXENTRIES})
	Verify  string            // the check of every line against its code ({NAME}, {FILE})
	Pairs   string            // the check of each changed pair of lines against both versions ({NAME}, {FILE})
	Hash    string            // of the level prompts, for the build record
	Upper   string            // of the summary prompt
}

// Load reads the embedded prompts, each replaced by the file in dir when dir has it.
func Load(dir string) (*Set, error) {
	read := func(name string) (string, error) {
		if dir != "" {
			if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
				return string(b), nil
			}
		}
		b, err := files.ReadFile(name)
		return string(b), err
	}
	s := &Set{}
	var err error
	if s.Style, err = read("style.txt"); err != nil {
		return nil, err
	}
	k, err := read("phrase-kinds.json")
	if err != nil {
		return nil, err
	}
	// a folder written for an older version may lack a kind: the embedded text stays for it
	own, err := files.ReadFile("phrase-kinds.json")
	if err != nil {
		return nil, err
	}
	for _, j := range [][]byte{own, []byte(k)} {
		if err := json.Unmarshal(j, &s.Kinds); err != nil {
			return nil, err
		}
	}
	if s.Phrases, err = read("phrases.txt"); err != nil {
		return nil, err
	}
	if s.Rewrite, err = read("rewrite.txt"); err != nil {
		return nil, err
	}
	if s.Summary, err = read("summary.txt"); err != nil {
		return nil, err
	}
	if s.Verify, err = read("verify.txt"); err != nil {
		return nil, err
	}
	if s.Pairs, err = read("pairs.txt"); err != nil {
		return nil, err
	}
	h := sha256.Sum256([]byte(s.Style + "\x00" + k + "\x00" + s.Phrases + "\x00" + s.Rewrite + "\x00" + s.Verify + "\x00" + s.Pairs))
	s.Hash = hex.EncodeToString(h[:])[:12]
	u := sha256.Sum256([]byte(s.Summary))
	s.Upper = hex.EncodeToString(u[:])[:12]
	return s, nil
}
