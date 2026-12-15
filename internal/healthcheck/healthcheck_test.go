package healthcheck

import (
	"reflect"
	"strings"
	"testing"
)

type imageFacts struct {
	Image string   `json:"image"`
	Tools []string `json:"tools"`
}

// A kind of finding is declared once, with its facts by their JSON names; a
// finding of it names its check, its kind and its facts.
func TestFind(t *testing.T) {
	check := Check{ID: "test-image", Name: "Test image"}
	built := Find[imageFacts](check, "built")
	missing := Find[None](check, "missing")

	said := built.With(imageFacts{Image: "awkit-agent:1", Tools: []string{"go 1.27"}})
	if said.ID != "test-image" || said.Name != "Test image" || said.Found != "built" || !reflect.DeepEqual(said.Facts, imageFacts{Image: "awkit-agent:1", Tools: []string{"go 1.27"}}) {
		t.Errorf("what was found: %+v", said)
	}
	if !built.Is(said) || missing.Is(said) {
		t.Error("a finding is of its own kind only")
	}

	var entries []Entry
	for _, e := range Catalog() {
		if e.Check == "test-image" {
			entries = append(entries, e)
		}
	}
	want := []Entry{{Check: "test-image", Found: "built", Facts: []string{"image", "tools"}}, {Check: "test-image", Found: "missing", Facts: []string{}}}
	if !reflect.DeepEqual(entries, want) {
		t.Errorf("the catalog has %+v, want %+v", entries, want)
	}
}

// A declaration that the page could not say is a mistake of the program: it
// panics as the package that makes it is loaded.
func TestFind_Mistakes(t *testing.T) {
	type unnamed struct {
		Image string
	}
	type omitted struct {
		Image string `json:"image,omitempty"`
	}
	check := Check{ID: "test-mistakes", Name: "Test mistakes"}
	Find[None](check, "once")
	for name, declare := range map[string]func(){
		"twice":              func() { Find[None](check, "once") },
		"a check renamed":    func() { Find[None](Check{ID: "test-mistakes", Name: "Other"}, "other") },
		"a code in capitals": func() { Find[None](check, "Not-Built") },
		"a code with spaces": func() { Find[None](check, "not built") },
		"no code":            func() { Find[None](Check{Name: "x"}, "x") },
		"no name":            func() { Find[None](Check{ID: "test-noname"}, "x") },
		"a fact unnamed":     func() { Find[unnamed](check, "unnamed") },
		"a fact left out":    func() { Find[omitted](check, "omitted") },
		"facts not a struct": func() { Find[string](check, "string") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: declared", name)
				}
			}()
			declare()
		}()
	}
	for _, e := range Catalog() {
		if e.Check == "test-mistakes" && e.Found != "once" || strings.HasPrefix(e.Check, "test-noname") {
			t.Errorf("a mistaken declaration is in the catalog: %+v", e)
		}
	}
}

// A finding of no declared kind is a mistake too.
func TestWith_OfNoKind(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a finding of no declared kind was made")
		}
	}()
	var k Kind[None]
	k.With(None{})
}
