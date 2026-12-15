// Package healthcheck names what a check of `awkit doctor` found, so that
// what is said of it can be said by whoever reads it: the terminal prints the
// check's English message, the workbench says the same thing in its own words
// from the finding's code and facts (docs/developer/specs/setup-checks).
//
// Every kind of finding is declared once, with the facts it is said with, and
// a result is only made of a declared kind: the catalog of kinds is the whole
// of what a page has to have words for.
package healthcheck

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
)

// Check is a check: its ID, which does not change and is what a page knows it
// by, and the name the terminal prints.
type Check struct {
	ID   string
	Name string
}

// Kind is a kind of finding of a check, said with the facts F: a struct whose
// fields' JSON names are the facts' names.
type Kind[F any] struct {
	check Check
	found string
}

// None is the facts of a finding that is said with none.
type None struct{}

// Said is what a check found this time: which check, which kind of finding,
// and its facts.
type Said struct {
	// ID names the check.
	ID string
	// Name is the check's name in the terminal.
	Name string
	// Found names the kind of finding, among those of its check.
	Found string
	// Facts are the facts the finding is said with: a value of its Kind's F.
	Facts any
}

// Entry is a kind of finding in the catalog: its check, its code, and the
// names of its facts.
type Entry struct {
	Check string   `json:"check"`
	Found string   `json:"found"`
	Facts []string `json:"facts"`
}

var (
	mu      sync.Mutex
	entries = map[string]Entry{}
	// checks are the terminal names of the checks declared, by ID.
	checks = map[string]string{}
)

// Find declares a kind of finding of a check. A check's ID is lowercase words
// joined by hyphens, as is the kind's code; declaring a kind twice, or a check
// under two names, is a mistake of the program and panics when the package
// that declares it is loaded.
func Find[F any](c Check, found string) Kind[F] {
	if !code(c.ID) || !code(found) || c.Name == "" {
		panic(fmt.Sprintf("healthcheck: %q/%q (%q) is not a check and finding", c.ID, found, c.Name))
	}
	facts := factNames(reflect.TypeFor[F]())
	mu.Lock()
	defer mu.Unlock()
	key := c.ID + "/" + found
	if _, ok := entries[key]; ok {
		panic("healthcheck: " + key + " is declared twice")
	}
	if name, ok := checks[c.ID]; ok && name != c.Name {
		panic(fmt.Sprintf("healthcheck: check %s is named %q and %q", c.ID, name, c.Name))
	}
	checks[c.ID] = c.Name
	entries[key] = Entry{Check: c.ID, Found: found, Facts: facts}
	return Kind[F]{check: c, found: found}
}

// With is the finding of this kind made this time, with its facts.
func (k Kind[F]) With(facts F) Said {
	if k.check.ID == "" {
		panic("healthcheck: a finding of no declared kind")
	}
	return Said{ID: k.check.ID, Name: k.check.Name, Found: k.found, Facts: facts}
}

// Is says whether what was said is of this kind.
func (k Kind[F]) Is(s Said) bool { return s.ID == k.check.ID && s.Found == k.found }

// Catalog is every kind of finding declared, by check and code.
func Catalog() []Entry {
	mu.Lock()
	defer mu.Unlock()
	all := make([]Entry, 0, len(entries))
	for _, e := range entries {
		all = append(all, e)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Check != all[j].Check {
			return all[i].Check < all[j].Check
		}
		return all[i].Found < all[j].Found
	})
	return all
}

// factNames are the JSON names of a struct's fields: the facts a finding
// gives. Facts are a struct of named fields, each with its JSON name, and
// each is given every time: a page that says a finding reads all of them.
func factNames(t reflect.Type) []string {
	if t.Kind() != reflect.Struct {
		panic("healthcheck: the facts of a finding are a struct, not " + t.String())
	}
	facts := []string{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "" || name == "-" || options != "" {
			panic(fmt.Sprintf("healthcheck: fact %s.%s is not given by a JSON name of its own", t, f.Name))
		}
		facts = append(facts, name)
	}
	return facts
}

// code says whether s is lowercase words joined by hyphens.
func code(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") || strings.Contains(s, "--") {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}
