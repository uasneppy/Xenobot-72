package migrations

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// postgresIntegrityListed returns the test names in the -run list of the Makefile target
// test-postgres-integrity, the only place CI runs tests with XENOBOT_TEST_DATABASE=true.
func postgresIntegrityListed(t *testing.T) map[string]bool {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "Makefile")) // #nosec G304 - fixed repository path
	if err != nil {
		t.Fatalf("read the Makefile: %v", err)
	}
	_, recipe, found := strings.Cut(string(content), "\ntest-postgres-integrity:\n")
	if !found {
		t.Fatal("the Makefile has no test-postgres-integrity target")
	}
	recipe, _, _ = strings.Cut(recipe, "\n\n")
	_, list, found := strings.Cut(recipe, "-run '^(")
	if !found {
		t.Fatal("test-postgres-integrity has no -run '^(...)$$' list")
	}
	list, _, found = strings.Cut(list, ")$$'")
	if !found {
		t.Fatal("the -run list of test-postgres-integrity does not end in )$$'")
	}
	listed := map[string]bool{}
	for _, name := range strings.Split(list, "|") {
		listed[name] = true
	}
	return listed
}

// TestPostgresIntegrityListNamesEveryPostgresOnlyMigrationTest proves that every test of this
// package that skips itself without XENOBOT_TEST_DATABASE is named in the -run list of
// make test-postgres-integrity. A test left out of that list compiles, skips in the ordinary run
// and never runs on PostgreSQL, so CI stays green without it. A test counts as PostgreSQL-only when
// its body, or a function of this package it calls, names the variable.
func TestPostgresIntegrityListNamesEveryPostgresOnlyMigrationTest(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("list the test files: %v", err)
	}
	fset := token.NewFileSet()
	gated := map[string]bool{}
	calls := map[string][]string{}
	var tests []string
	for _, file := range files {
		parsed, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			if strings.HasPrefix(name, "Test") && name != "TestMain" {
				tests = append(tests, name)
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.BasicLit:
					if n.Kind == token.STRING && n.Value == `"XENOBOT_TEST_DATABASE"` {
						gated[name] = true
					}
				case *ast.CallExpr:
					if callee, ok := n.Fun.(*ast.Ident); ok {
						calls[name] = append(calls[name], callee.Name)
					}
				}
				return true
			})
		}
	}
	for changed := true; changed; {
		changed = false
		for name, callees := range calls {
			if gated[name] {
				continue
			}
			for _, callee := range callees {
				if gated[callee] {
					gated[name] = true
					changed = true
					break
				}
			}
		}
	}

	listed := postgresIntegrityListed(t)
	var missing []string
	postgresOnly := 0
	for _, name := range tests {
		if !gated[name] {
			continue
		}
		postgresOnly++
		if !listed[name] {
			missing = append(missing, name)
		}
	}
	if postgresOnly == 0 {
		t.Fatal("found no test that names XENOBOT_TEST_DATABASE: this guard no longer sees the PostgreSQL-only tests")
	}
	sort.Strings(missing)
	if len(missing) != 0 {
		t.Errorf("PostgreSQL-only tests missing from the -run list of test-postgres-integrity in the Makefile: %s",
			strings.Join(missing, ", "))
	}
}
