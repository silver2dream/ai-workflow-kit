package council

import (
	"fmt"
	"strings"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// A question shows a document in one way, wherever it shows one: a line that
// names it (with what is said of it), its text, a line that says it was cut
// short when it was, and a line that ends it. The record of model calls reads
// back from a question which documents it carried and how much of each
// (documentsIn), so that a person sees what a call was given to read.
const (
	documentHead = "===== "
	documentFoot = "===== end of "
	documentCut  = "(cut here; the file has the rest)"
)

// showDocument writes a document into a question: its path, what is said of
// it (note, "" for nothing), its text, whether that is cut short.
func showDocument(b *strings.Builder, path, note, text string, cut bool) {
	if note != "" {
		fmt.Fprintf(b, "%s%s (%s)\n", documentHead, path, note)
	} else {
		fmt.Fprintf(b, "%s%s\n", documentHead, path)
	}
	b.WriteString(strings.TrimRight(text, "\n") + "\n")
	if cut {
		b.WriteString(documentCut + "\n")
	}
	fmt.Fprintf(b, "%s%s\n", documentFoot, path)
}

// documentsIn reads which documents a question carries, as showDocument wrote
// them: each document once, in the order it first comes, with the bytes of it
// that were shown.
func documentsIn(question string) []modelcalls.File {
	lines := strings.Split(question, "\n")
	var files []modelcalls.File
	at := map[string]int{}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(line, documentHead) || strings.HasPrefix(line, documentFoot) {
			continue
		}
		path := strings.TrimPrefix(line, documentHead)
		if open := strings.Index(path, " ("); open >= 0 && strings.HasSuffix(path, ")") {
			path = path[:open]
		}
		end := -1
		for j := i + 1; j < len(lines); j++ {
			if lines[j] == documentFoot+path {
				end = j
				break
			}
		}
		if end < 0 {
			continue // a line that only looks like one
		}
		text := lines[i+1 : end]
		cut := len(text) > 0 && text[len(text)-1] == documentCut
		if cut {
			text = text[:len(text)-1]
		}
		bytes := len(strings.Join(text, "\n")) + 1
		if k, ok := at[path]; ok {
			files[k].Bytes += bytes
			files[k].Cut = files[k].Cut || cut
		} else {
			at[path] = len(files)
			files = append(files, modelcalls.File{Path: path, Bytes: bytes, Cut: cut})
		}
		i = end
	}
	return files
}
