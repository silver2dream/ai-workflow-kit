package yamldoc

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// A file changed by its nodes is written back as it was written: two spaces
// to a level, its comments, its blank lines where they were, and a blank
// line before a top-level key it gained when the file sets its keys apart.
func TestEncode(t *testing.T) {
	const original = `# The project.
version: "1.2"

project:
  name: demo # its name

review:
  # How it is merged.
  merge_strategy: squash
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(original), &doc); err != nil {
		t.Fatal(err)
	}
	if out, err := Encode(&doc, []byte(original), TopLevelKey); err != nil || string(out) != original {
		t.Fatalf("a file nothing changed:\n%s\nerr %v", out, err)
	}

	root := doc.Content[0]
	root.Content[1].Value = "1.3"
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "isolation"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "host"})
	const want = `# The project.
version: "1.3"

project:
  name: demo # its name

review:
  # How it is merged.
  merge_strategy: squash

isolation: host
`
	out, err := Encode(&doc, []byte(original), TopLevelKey)
	if err != nil || string(out) != want {
		t.Fatalf("a value changed and a key gained:\n%s\nerr %v", out, err)
	}

	// A file whose keys follow one another gains no blank line.
	const tight = "version: \"1.2\"\nproject:\n  name: demo\n"
	var close yaml.Node
	if err := yaml.Unmarshal([]byte(tight), &close); err != nil {
		t.Fatal(err)
	}
	close.Content[0].Content = append(close.Content[0].Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "isolation"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "host"})
	if out, err := Encode(&close, []byte(tight), TopLevelKey); err != nil || string(out) != tight+"isolation: host\n" {
		t.Errorf("a file without blank lines:\n%q\nerr %v", out, err)
	}

	// The line ends of the file stay.
	crlf := "version: \"1.2\"\r\n\r\nproject:\r\n  name: demo\r\n"
	var windows yaml.Node
	if err := yaml.Unmarshal([]byte(crlf), &windows); err != nil {
		t.Fatal(err)
	}
	if out, err := Encode(&windows, []byte(crlf), TopLevelKey); err != nil || string(out) != crlf {
		t.Errorf("a file with CRLF line ends:\n%q\nerr %v", out, err)
	}
}

func TestTopLevelKey(t *testing.T) {
	for line, want := range map[string]bool{
		"project:":         true,
		"version: \"1.2\"": true,
		"  name: demo":     false,
		"# a comment:":     false,
		"- item: 1":        false,
		"":                 false,
		"plain":            false,
	} {
		if got := TopLevelKey(line); got != want {
			t.Errorf("TopLevelKey(%q) = %v, want %v", line, got, want)
		}
	}
}
