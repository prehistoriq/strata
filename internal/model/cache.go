package model

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Cache keeps model answers by key, in an append-only JSON-lines file. One writer appends; a later line for a key
// wins over an earlier one.
type Cache struct {
	path string
	mu   sync.Mutex
	m    map[string]json.RawMessage
	f    *os.File
}

// OpenCache loads the cache at path (creating it).
func OpenCache(path string) (*Cache, error) {
	c := &Cache{path: path, m: map[string]json.RawMessage{}}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<28)
		for sc.Scan() {
			var e struct {
				K string          `json:"k"`
				V json.RawMessage `json:"v"`
			}
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.K != "" {
				c.m[e.K] = e.V
			}
		}
		f.Close()
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	c.f = f
	return c, nil
}

// Get returns the answer for a key.
func (c *Cache) Get(key string) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	return v, ok
}

// Put stores an answer (any JSON value) and appends it to the file.
func (c *Cache) Put(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.m[key]; ok && bytes.Equal(old, b) {
		return nil
	}
	c.m[key] = b
	line, _ := json.Marshal(struct {
		K string          `json:"k"`
		V json.RawMessage `json:"v"`
	}{key, b})
	_, err = c.f.Write(append(line, '\n'))
	return err
}

// Len is the number of answers.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

// Close closes the file.
func (c *Cache) Close() error { return c.f.Close() }

// Key is a cache key: sha-256 of the engine version and the parts, joined by NUL, cut to 24.
func Key(version string, parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(append([]string{version}, parts...), "\x00")))
	return hex.EncodeToString(h[:])[:24]
}

// KeyFor is Key for answers from a: the model's own key joins it, so `--model opus` does not reuse Sonnet's answers.
// The default model's key is empty, so its answers are keyed by the parts alone.
func KeyFor(a Asker, version string, parts ...string) string {
	if k, ok := a.(interface{ Key() string }); ok && k.Key() != "" {
		parts = append([]string{"model=" + k.Key()}, parts...)
	}
	return Key(version, parts...)
}
