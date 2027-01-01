package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestPerformanceSpecPairsRulesAndTests(t *testing.T) {
	root := os.DirFS("../..")
	spec, err := fs.ReadFile(root, "docs/spec/performance.md")
	if err != nil {
		t.Fatal(err)
	}
	rules := make(map[string]bool)
	inSection := false
	for _, line := range strings.Split(string(spec), "\n") {
		if strings.HasPrefix(line, "## ") {
			inSection = true
		}
		if rule, ok := strings.CutPrefix(line, "- "); inSection && ok {
			if _, duplicate := rules[rule]; duplicate {
				t.Errorf("duplicate performance rule: %q", rule)
			}
			rules[rule] = false
		}
	}
	if len(rules) == 0 {
		t.Fatal("performance spec contains no rules")
	}
	for _, directory := range []string{"cmd", "pkg", "test"} {
		err := fs.WalkDir(root, directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			return pairPerformanceTests(t, root, path, rules)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for rule, paired := range rules {
		if !paired {
			t.Errorf("missing performance test: %q", rule)
		}
	}
}

func pairPerformanceTests(t *testing.T, root fs.FS, path string, rules map[string]bool) error {
	t.Helper()
	source, err := fs.ReadFile(root, path)
	if err != nil {
		return err
	}
	const marker = "//perf:" + "rule"
	count := bytes.Count(source, []byte(marker))
	if count == 0 {
		return nil
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), path, source, parser.ParseComments)
	if err != nil {
		return err
	}
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Doc == nil || function.Recv != nil || !strings.HasPrefix(function.Name.Name, "Test") {
			continue
		}
		for _, comment := range function.Doc.List {
			if comment.Text != marker {
				continue
			}
			count--
			title, _, _ := strings.Cut(function.Doc.Text(), "\n")
			if paired, exists := rules[title]; !exists || paired {
				t.Errorf("%s:%s: missing or already paired performance rule %q", path, function.Name, title)
			} else {
				rules[title] = true
			}
		}
	}
	if count != 0 {
		t.Errorf("%s: %d performance markers not attached to tests", path, count)
	}
	return nil
}
