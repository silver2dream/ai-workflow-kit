package doctor

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/healthcheck"
)

var updateCatalog = flag.Bool("update", false, "rewrite web/src/lib/checks.catalog.json from the kinds of findings declared")

// catalogFile is the catalog the workbench's page reads: it has words for
// every kind of finding in it (web/src/lib/checks.test.ts).
var catalogFile = filepath.Join("..", "..", "web", "src", "lib", "checks.catalog.json")

// The page has words for each kind of finding a check can make, and for no
// other: the catalog it is tested against is the one the checks declare.
// go test ./internal/doctor -run Catalog -update rewrites it.
func TestCatalog_IsThePages(t *testing.T) {
	want, err := json.MarshalIndent(healthcheck.Catalog(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if *updateCatalog {
		if err := os.WriteFile(catalogFile, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(catalogFile)
	if err != nil {
		t.Fatalf("%v: go test ./internal/doctor -run Catalog -update writes it", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Errorf("%s is not the catalog of the checks: go test ./internal/doctor -run Catalog -update rewrites it", catalogFile)
	}
}

// A check's result is made of a declared kind of finding: a CheckResult
// written out in the code of the checks either has its Said, or is empty (a
// check with nothing to say). One that names its check by hand has no code
// the page knows it by.
func TestCatalog_ResultsAreMadeOfFindings(t *testing.T) {
	for _, dir := range []string{".", filepath.Join("..", "kickoff")} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				if isCheckResult(lit.Type) {
					saysItsFinding(t, fset, lit)
				}
				// The elements of a slice of them name no type:
				// []CheckResult{{...}}.
				if slice, ok := lit.Type.(*ast.ArrayType); ok && isCheckResult(slice.Elt) {
					for _, e := range lit.Elts {
						if each, ok := e.(*ast.CompositeLit); ok && each.Type == nil {
							saysItsFinding(t, fset, each)
						}
					}
				}
				return true
			})
		}
	}
}

// saysItsFinding fails a CheckResult written out that has fields but not the
// finding it says.
func saysItsFinding(t *testing.T, fset *token.FileSet, lit *ast.CompositeLit) {
	t.Helper()
	if len(lit.Elts) == 0 {
		return
	}
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Said" {
				return
			}
		}
	}
	t.Errorf("%s: a CheckResult without the finding it says (Said)", fset.Position(lit.Pos()))
}

// isCheckResult says whether a type is CheckResult, of the package or of
// kickoff.
func isCheckResult(t ast.Expr) bool {
	switch t := t.(type) {
	case *ast.Ident:
		return t.Name == "CheckResult"
	case *ast.SelectorExpr:
		return t.Sel.Name == "CheckResult"
	}
	return false
}
