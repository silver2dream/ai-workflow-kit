package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// store keeps, in one file, what a model said of the texts it was asked
// about, by a key: the newest max of them. What a classifier said and what
// a reader found are kept the same way (Classified, Examined), each in a
// file of its own.
type store[E any] struct {
	path string
	max  int
	// at is when an entry was kept: the oldest go first.
	at func(E) time.Time

	mu      sync.Mutex
	entries map[string]E
	dirty   bool
}

// open reads what the file at path keeps. A file that is not there, or
// cannot be read, is nothing kept: what it held is asked again.
func (s *store[E]) open(path string, max int, at func(E) time.Time) {
	s.path, s.max, s.at = path, max, at
	s.entries = map[string]E{}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &s.entries) != nil || s.entries == nil {
			s.entries = map[string]E{}
		}
	}
}

func (s *store[E]) entry(key string) (E, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	return e, ok
}

func (s *store[E]) keep(key string, e E) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[key] = e
	s.dirty = true
}

func (s *store[E]) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// save writes what is kept, the newest max of it, when anything changed
// since it was last written.
func (s *store[E]) save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	if len(s.entries) > s.max {
		keys := make([]string, 0, len(s.entries))
		for k := range s.entries {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := s.at(s.entries[keys[i]]), s.at(s.entries[keys[j]])
			if !a.Equal(b) {
				return a.After(b)
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys[s.max:] {
			delete(s.entries, k)
		}
	}
	data, err := json.Marshal(s.entries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.dirty = false
	return nil
}
