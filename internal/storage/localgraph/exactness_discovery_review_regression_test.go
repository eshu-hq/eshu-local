// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"
)

// TestIngestSCIPDefOnlyRetractsStaleSCIPExactnessAndPreservesCompilerGo proves
// Review #1: when definition-only SCIP covers a file whose non-SCIP edges
// survive, any pre-existing stale file_exactness='scip' row is retracted so
// AnalyzeGo can upgrade it, while pre-existing file_exactness='compiler_go'
// rows remain intact.
func TestIngestSCIPDefOnlyRetractsStaleSCIPExactnessAndPreservesCompilerGo(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGoFiles(t, root, map[string]string{
		"go.mod": "module example.com/scipretract\n\ngo 1.24\n",
		"pkg/stale_scip.go": strings.Join([]string{
			"package pkg",
			"",
			"func Gamma() {",
			"\tDelta()",
			"}",
			"",
			"func Delta() {}",
		}, "\n") + "\n",
		"pkg/compiler_kept.go": strings.Join([]string{
			"package pkg",
			"",
			"func Alpha() {",
			"\tBeta()",
			"}",
			"",
			"func Beta() {}",
		}, "\n") + "\n",
	})

	store := newGoFixtureStore(t)
	indexOnly(t, store, root, IndexOptions{})
	analyzeOnly(t, store, root)

	// Re-resolve pkg/stale_scip.go back to heuristic edges and seed a stale
	// file_exactness(coverage_method='scip') row with its current content hash.
	wid := testWorktreeID(store)
	if err := store.runWriteTxWithRetry(ctx, "seed stale scip exactness", func(tx *sql.Tx) error {
		if err := reResolveEdgesForPaths(ctx, tx, wid, []string{"pkg/stale_scip.go"}, nil); err != nil {
			return err
		}
		var hash string
		if err := tx.QueryRowContext(
			ctx, `SELECT content_hash FROM files WHERE worktree_id = ? AND path = 'pkg/stale_scip.go'`, wid,
		).Scan(&hash); err != nil {
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO file_exactness(worktree_id, path, coverage_method, content_hash, analyzed_at)
			 VALUES (?, 'pkg/stale_scip.go', 'scip', ?, '2026-01-01T00:00:00Z')
			 ON CONFLICT(worktree_id, path) DO UPDATE SET
			   coverage_method = excluded.coverage_method,
			   content_hash = excluded.content_hash`,
			wid, hash,
		)
		return err
	}); err != nil {
		t.Fatalf("seed stale scip exactness: %v", err)
	}

	if method, ok := fileExactnessMethod(t, store, "pkg/stale_scip.go"); !ok || method != ResolutionSCIP {
		t.Fatalf("pre-SCIP file_exactness[pkg/stale_scip.go] = (%q, %t), want scip", method, ok)
	}
	if method, ok := fileExactnessMethod(t, store, "pkg/compiler_kept.go"); !ok || method != ResolutionCompilerGo {
		t.Fatalf("pre-SCIP file_exactness[pkg/compiler_kept.go] = (%q, %t), want compiler_go", method, ok)
	}

	// Re-ingest definition-only SCIP covering both files (0 SCIP edges emitted).
	scipIdx := scipWireIndex{
		ToolName: "scip-go",
		Documents: []scipWireDocument{
			{
				RelativePath: "pkg/stale_scip.go",
				Occurrences: []scipWireOccurrence{
					scipOcc("scip-go gomod example.com/scipretract 0.1.0 pkg/Gamma().", 2, scipRoleDefinition),
				},
			},
			{
				RelativePath: "pkg/compiler_kept.go",
				Occurrences: []scipWireOccurrence{
					scipOcc("scip-go gomod example.com/scipretract 0.1.0 pkg/Alpha().", 2, scipRoleDefinition),
				},
			},
		},
	}
	if _, err := store.IngestSCIP(ctx, SCIPImportOptions{
		WorktreeRoot: root,
		Reader:       bytes.NewReader(marshalSCIPIndex(t, scipIdx)),
	}); err != nil {
		t.Fatalf("IngestSCIP: %v", err)
	}

	// Pre-existing stale file_exactness='scip' on pkg/stale_scip.go must be retracted.
	if method, ok := fileExactnessMethod(t, store, "pkg/stale_scip.go"); ok {
		t.Errorf("pkg/stale_scip.go retained stale file_exactness=%q after definition-only SCIP, want retracted", method)
	}
	if n := countEdgesByMethodKind(t, store, "pkg/stale_scip.go", ResolutionSameFile, EdgeKindCalls); n != 1 {
		t.Errorf("heuristic same_file CALLS on pkg/stale_scip.go = %d, want 1 preserved", n)
	}

	// Pre-existing file_exactness='compiler_go' on pkg/compiler_kept.go must be preserved.
	if method, ok := fileExactnessMethod(t, store, "pkg/compiler_kept.go"); !ok || method != ResolutionCompilerGo {
		t.Errorf("pkg/compiler_kept.go file_exactness = (%q, %t), want compiler_go preserved", method, ok)
	}
	if n := countEdgesByMethodKind(t, store, "pkg/compiler_kept.go", ResolutionCompilerGo, EdgeKindCalls); n != 1 {
		t.Errorf("compiler_go CALLS on pkg/compiler_kept.go = %d, want 1 preserved", n)
	}

	// AnalyzeGo must now upgrade pkg/stale_scip.go to compiler_go.
	stats := analyzeOnly(t, store, root)
	if stats.SCIPPreservedFiles != 0 {
		t.Errorf("AnalyzeGo SCIPPreservedFiles = %d, want 0", stats.SCIPPreservedFiles)
	}
	if method, ok := fileExactnessMethod(t, store, "pkg/stale_scip.go"); !ok || method != ResolutionCompilerGo {
		t.Errorf("post-AnalyzeGo file_exactness[pkg/stale_scip.go] = (%q, %t), want compiler_go", method, ok)
	}
	if n := countEdgesByMethodKind(t, store, "pkg/stale_scip.go", ResolutionCompilerGo, EdgeKindCalls); n != 1 {
		t.Errorf("post-AnalyzeGo compiler_go CALLS on pkg/stale_scip.go = %d, want 1", n)
	}
}

// TestGoModDiscoverySkipsTestdataFixtures proves Review #2:
// testdata/**/go.mod fixtures declaring the same module path as the repo root
// must not poison root-module Go import resolution.
func TestGoModDiscoverySkipsTestdataFixtures(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGoFiles(t, root, map[string]string{
		"go.mod":                    "module github.com/acme/app\n\ngo 1.24\n",
		"server.go":                 "package app\n\nfunc NewServer() {}\n",
		"testdata/fixture/go.mod":   "module github.com/acme/app\n\ngo 1.24\n",
		"testdata/fixture/dummy.go": "package app\n\nfunc NewServer() {}\n",
		"cmd/cli/main.go": strings.Join([]string{
			"package main",
			"",
			"import \"github.com/acme/app\"",
			"",
			"func main() {",
			"\tapp.NewServer()",
			"}",
		}, "\n") + "\n",
	})

	store := newGoFixtureStore(t)
	indexOnly(t, store, root, IndexOptions{})
	wid := testWorktreeID(store)

	for _, want := range []struct {
		srcUID, dstUID, kind string
	}{
		{"file:cmd/cli/main.go", "module:.", EdgeKindImports},
		{"cmd/cli/main.go:function:main", "server.go:function:NewServer", EdgeKindCalls},
	} {
		var method string
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT resolution_method FROM edges
			 WHERE worktree_id = ? AND source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			wid, want.srcUID, want.dstUID, want.kind,
		).Scan(&method)
		if err != nil || method != ResolutionImportBinding {
			t.Errorf("edge %s -[%s]-> %s: method=%q err=%v, want %q", want.srcUID, want.kind, want.dstUID, method, err, ResolutionImportBinding)
		}
	}
}

// TestGoModOnlyIncrementalIndexReResolvesGoImports proves Review #3:
// adding or editing go.mod without touching any .go file must re-resolve
// indexed Go imports on the next incremental IndexWorktree, while subsequent
// unchanged runs remain no-ops.
func TestGoModOnlyIncrementalIndexReResolvesGoImports(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGoFiles(t, root, map[string]string{
		"server.go": "package mcp\n\nfunc NewServer() {}\n",
		"cmd/cli/main.go": strings.Join([]string{
			"package main",
			"",
			"import \"github.com/acme/mcp\"",
			"",
			"func main() {",
			"\tmcp.NewServer()",
			"}",
		}, "\n") + "\n",
	})

	store := newGoFixtureStore(t)
	indexOnly(t, store, root, IndexOptions{})
	wid := testWorktreeID(store)

	// Without go.mod, root package import does not yet resolve.
	var beforeCount int
	if err := store.reader.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM edges
		 WHERE worktree_id = ? AND source_uid = 'cmd/cli/main.go:function:main' AND target_uid = 'server.go:function:NewServer'`,
		wid,
	).Scan(&beforeCount); err != nil {
		t.Fatalf("count before go.mod: %v", err)
	}
	if beforeCount != 0 {
		t.Fatalf("expected 0 root CALLS edges before go.mod, got %d", beforeCount)
	}

	// Write go.mod ONLY without touching any .go file, then run incremental IndexWorktree.
	writeTestFile(t, root, "go.mod", "module github.com/acme/mcp\n\ngo 1.24\n")
	incStats := indexOnly(t, store, root, IndexOptions{})
	if incStats.AffectedFiles == 0 {
		t.Errorf("go.mod-only incremental index AffectedFiles = 0, want > 0")
	}

	for _, want := range []struct {
		srcUID, dstUID, kind string
	}{
		{"file:cmd/cli/main.go", "module:.", EdgeKindImports},
		{"cmd/cli/main.go:function:main", "server.go:function:NewServer", EdgeKindCalls},
	} {
		var method string
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT resolution_method FROM edges
			 WHERE worktree_id = ? AND source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			wid, want.srcUID, want.dstUID, want.kind,
		).Scan(&method)
		if err != nil || method != ResolutionImportBinding {
			t.Errorf("after go.mod add, edge %s -[%s]-> %s: method=%q err=%v, want %q",
				want.srcUID, want.kind, want.dstUID, method, err, ResolutionImportBinding)
		}
	}

	// Subsequent unchanged incremental run must stay a fast no-op.
	noopStats := indexOnly(t, store, root, IndexOptions{})
	if noopStats.AffectedFiles != 0 || noopStats.FilesIndexed != 0 {
		t.Errorf("unchanged incremental run stats = (AffectedFiles=%d, FilesIndexed=%d), want (0, 0)",
			noopStats.AffectedFiles, noopStats.FilesIndexed)
	}
}

// TestGoModuleAuthoritativeHitDoesNotFallThroughToPathSuffixes proves Review #4:
// when resolveGoModuleImport authoritatively maps an import to a missing
// subpackage inside a declared module, matchGoImportToModule must NOT fall
// through to pathSuffixes and falsely bind an unrelated module's package.
func TestGoModuleAuthoritativeHitDoesNotFallThroughToPathSuffixes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGoFiles(t, root, map[string]string{
		"go.mod":                "module example.com/root\n\ngo 1.24\n",
		"internal/util/util.go": "package util\n\nfunc Helper() {}\n",
		"sub/go.mod":            "module example.com/sub\n\ngo 1.24\n",
		"sub/sub.go": strings.Join([]string{
			"package sub",
			"",
			"import \"example.com/sub/internal/util\"",
			"",
			"func Use() {",
			"\tutil.Helper()",
			"}",
		}, "\n") + "\n",
	})

	store := newGoFixtureStore(t)
	indexOnly(t, store, root, IndexOptions{})
	wid := testWorktreeID(store)

	var falseImports int
	if err := store.reader.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM edges
		 WHERE worktree_id = ? AND source_uid = 'file:sub/sub.go' AND target_uid = 'module:internal/util' AND edge_kind = ?`,
		wid, EdgeKindImports,
	).Scan(&falseImports); err != nil {
		t.Fatalf("count false IMPORTS edges: %v", err)
	}
	if falseImports != 0 {
		t.Errorf("import example.com/sub/internal/util falsely emitted %d IMPORTS edges to module:internal/util, want 0", falseImports)
	}

	var falseCalls int
	if err := store.reader.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM edges
		 WHERE worktree_id = ? AND source_uid = 'sub/sub.go:function:Use' AND target_uid = 'internal/util/util.go:function:Helper' AND edge_kind = ?`,
		wid, EdgeKindCalls,
	).Scan(&falseCalls); err != nil {
		t.Fatalf("count false CALLS edges: %v", err)
	}
	if falseCalls != 0 {
		t.Errorf("sub.Use falsely emitted %d CALLS edges to root internal/util.Helper, want 0", falseCalls)
	}
}

// TestGoModDiscoverySkipsIgnoredDirsAndPrefersShallowestModule proves the
// follow-up P1 fix: go.mod files under underscore/dot directories (_fixtures,
// .hidden) are skipped during discovery, and duplicate module declarations in
// deeper directories (examples/demo) yield to the shallower root module while
// same-depth duplicates still fail closed.
func TestGoModDiscoverySkipsIgnoredDirsAndPrefersShallowestModule(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGoFiles(t, root, map[string]string{
		"go.mod":                  "module github.com/acme/app\n\ngo 1.24\n",
		"server.go":               "package app\n\nfunc NewServer() {}\n",
		"_fixtures/go.mod":        "module github.com/acme/app\n\ngo 1.24\n",
		"_fixtures/server.go":     "package app\n\nfunc NewServer() {}\n",
		".hidden/go.mod":          "module github.com/acme/app\n\ngo 1.24\n",
		".hidden/server.go":       "package app\n\nfunc NewServer() {}\n",
		"examples/demo/go.mod":    "module github.com/acme/app\n\ngo 1.24\n",
		"examples/demo/server.go": "package app\n\nfunc NewServer() {}\n",
		"cmd/cli/main.go": strings.Join([]string{
			"package main",
			"",
			"import \"github.com/acme/app\"",
			"",
			"func main() {",
			"\tapp.NewServer()",
			"}",
		}, "\n") + "\n",
	})

	disc, err := discoverWorkspaceFiles(ctx, root, defaultMaxFileBytes)
	if err != nil {
		t.Fatalf("discoverWorkspaceFiles: %v", err)
	}
	if _, leaked := disc.goModulePaths["_fixtures"]; leaked {
		t.Errorf("goModulePaths leaked _fixtures/go.mod: %v", disc.goModulePaths)
	}
	if _, leaked := disc.goModulePaths[".hidden"]; leaked {
		t.Errorf("goModulePaths leaked .hidden/go.mod: %v", disc.goModulePaths)
	}
	if disc.goModulePaths["."] != "github.com/acme/app" {
		t.Errorf("goModulePaths[\".\"] = %q, want github.com/acme/app", disc.goModulePaths["."])
	}

	store := newGoFixtureStore(t)
	indexOnly(t, store, root, IndexOptions{})
	wid := testWorktreeID(store)

	for _, want := range []struct {
		srcUID, dstUID, kind string
	}{
		{"file:cmd/cli/main.go", "module:.", EdgeKindImports},
		{"cmd/cli/main.go:function:main", "server.go:function:NewServer", EdgeKindCalls},
	} {
		var method string
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT resolution_method FROM edges
			 WHERE worktree_id = ? AND source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			wid, want.srcUID, want.dstUID, want.kind,
		).Scan(&method)
		if err != nil || method != ResolutionImportBinding {
			t.Errorf("edge %s -[%s]-> %s: method=%q err=%v, want %q",
				want.srcUID, want.kind, want.dstUID, method, err, ResolutionImportBinding)
		}
	}

	// Same-depth duplicate module declarations (with no shallower module) must still fail closed.
	rctx := resolveContext{
		goModulePaths: map[string]string{
			"modA": "example.com/dup",
			"modB": "example.com/dup",
		},
	}
	if dir, ok := resolveGoModuleImport("example.com/dup", rctx); ok {
		t.Errorf("same-depth duplicate resolveGoModuleImport = (%q, true), want (\"\", false)", dir)
	}
}
