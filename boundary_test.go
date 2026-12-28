// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package eshulocal_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoCoreModuleImports asserts ZERO imports of the retired monorepo
// module github.com/eshu-hq/eshu/go anywhere in this module, parsing import
// declarations directly so boundary tests themselves are scanned too.
func TestNoCoreModuleImports(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	const banned = "github.com/eshu-hq/eshu/go"
	fset := token.NewFileSet()
	var violations []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		parsed, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			return parseErr
		}
		for _, imp := range parsed.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			if impPath == banned || strings.HasPrefix(impPath, banned+"/") {
				rel, _ := filepath.Rel(root, path)
				violations = append(violations, rel+": "+impPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}
	if len(violations) > 0 {
		t.Fatalf("files importing %s:\n%s", banned, strings.Join(violations, "\n"))
	}
}

// grandfatheredOversizeTests lists the seven *_test.go files ported verbatim
// from eshu origin/main under the owner-approved exception recorded in
// AGENTS.md. Every other .go file (test and non-test) must stay <= 500 lines.
var grandfatheredOversizeTests = map[string]bool{
	"internal/storage/localgraph/dogfood_14lang_cgo_test.go":                    true,
	"internal/storage/localgraph/extract_treesitter_helpers_cgo_test.go":        true,
	"internal/storage/localgraph/extract_treesitter_jsts_dogfood_test.go":       true,
	"internal/storage/localgraph/extract_treesitter_jvm_native_dogfood_test.go": true,
	"internal/storage/localgraph/extract_treesitter_pyrs_rb_dogfood_test.go":    true,
	"internal/storage/localgraph/indexer_transparency_test.go":                  true,
	"internal/storage/localgraph/resolve_cross_lang_test.go":                    true,
}

func countLines(raw []byte) int {
	if len(raw) == 0 {
		return 0
	}
	n := bytes.Count(raw, []byte("\n"))
	if raw[len(raw)-1] != '\n' {
		n++
	}
	return n
}

// TestFileCap500Lines asserts every .go file (except the seven grandfathered
// upstream parity test files in AGENTS.md) stays at or under 500 lines.
func TestFileCap500Lines(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	var violations []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.Contains(path, "testdata") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if grandfatheredOversizeTests[filepath.ToSlash(rel)] {
			return nil
		}
		raw, readErr := os.ReadFile(path) //nolint:gosec // test walks its own module tree.
		if readErr != nil {
			return readErr
		}
		if lines := countLines(raw); lines > 500 {
			violations = append(violations, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}
	if len(violations) > 0 {
		t.Fatalf(".go files over 500 lines:\n%s", strings.Join(violations, "\n"))
	}
}

// TestDirectoryCap40NonTestGoFiles asserts no directory holds more than 40
// non-test .go files.
func TestDirectoryCap40NonTestGoFiles(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	counts := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") && !strings.Contains(path, "testdata") {
			counts[filepath.Dir(path)]++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}
	for dir, n := range counts {
		if n > 40 {
			rel, _ := filepath.Rel(root, dir)
			t.Errorf("directory %s has %d non-test .go files, want <= 40", rel, n)
		}
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	return wd
}
