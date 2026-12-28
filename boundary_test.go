// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package eshulocal_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoCoreModuleImports asserts ZERO imports of the retired monorepo
// module github.com/eshu-hq/eshu/go anywhere in this module.
func TestNoCoreModuleImports(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	const banned = "github.com/eshu-hq/eshu/go"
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
		raw, readErr := os.ReadFile(path) //nolint:gosec // test walks its own module tree.
		if readErr != nil {
			return readErr
		}
		// The boundary test files themselves name the banned prefix as data.
		if base := filepath.Base(path); base == "boundary_test.go" || base == "pure_go_boundary_test.go" {
			return nil
		}
		if strings.Contains(string(raw), banned) {
			rel, _ := filepath.Rel(root, path)
			violations = append(violations, rel)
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

// TestFileCap500Lines asserts every non-test .go file stays at or under
// 500 lines. Seven *_test.go files ported verbatim from eshu origin/main
// exceed the cap under an owner-approved exception (see AGENTS.md); test
// files are exempt here so upstream parity fixtures stay byte-faithful.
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
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "testdata") {
			return nil
		}
		raw, readErr := os.ReadFile(path) //nolint:gosec // test walks its own module tree.
		if readErr != nil {
			return readErr
		}
		if lines := strings.Count(string(raw), "\n") + 1; lines > 500 {
			rel, _ := filepath.Rel(root, path)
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
