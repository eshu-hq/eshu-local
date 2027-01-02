// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

// TestReResolveBatchRetractsFileExactnessOnUntouchedCallers proves BUG-1a:
// when an incremental index (both single-tx and multi-batch) re-resolves an
// untouched caller file with heuristic edges, its file_exactness row must be
// retracted so EvaluateDeadCode cannot falsely certify exactness and AnalyzeGo
// does not skip it as freshSCIP.
func TestReResolveBatchRetractsFileExactnessOnUntouchedCallers(t *testing.T) {
	for _, tc := range []struct {
		name      string
		batchSize int
	}{
		{name: "single_tx", batchSize: 500},
		{name: "multi_batch", batchSize: 1},
	} {
		t.Run(tc.name+"_compiler_go", func(t *testing.T) {
			origBatch := parseBatchSize
			t.Cleanup(func() { parseBatchSize = origBatch })
			parseBatchSize = tc.batchSize

			root := t.TempDir()
			writeGoFiles(t, root, map[string]string{
				"go.mod": "module example.com/retractapp\n\ngo 1.24\n",
				"main.go": strings.Join([]string{
					"package main",
					"",
					"func main() {",
					"\tRun()",
					"}",
					"",
					"func Run() {",
					"\tTarget()",
					"}",
				}, "\n") + "\n",
				"target.go": "package main\n\nfunc Target() {}\n",
				"extra1.go": "package main\n\nfunc ExtraOne() {}\n",
				"extra2.go": "package main\n\nfunc ExtraTwo() {}\n",
			})

			store := newGoFixtureStore(t)
			indexOnly(t, store, root, IndexOptions{GoTypeCheck: true})

			before := evaluateOnly(t, store, root, exactdeadcode.Options{})
			if before.Truth.Level != exactdeadcode.TruthExact || !before.Analysis.ExactnessCertified {
				t.Fatalf("pre-edit truth = %+v certified=%t, want exact", before.Truth, before.Analysis.ExactnessCertified)
			}
			if method, ok := fileExactnessMethod(t, store, "main.go"); !ok || method != ResolutionCompilerGo {
				t.Fatalf("pre-edit file_exactness[main.go] = (%q, %t), want compiler_go", method, ok)
			}

			// Edit ONLY target.go (and extra1/extra2 in multi_batch); leave main.go untouched.
			writeTestFile(t, root, "target.go", "package main\n\nfunc Target() { _ = 1 }\n")
			if tc.batchSize == 1 {
				writeTestFile(t, root, "extra1.go", "package main\n\nfunc ExtraOne() { _ = 1 }\n")
				writeTestFile(t, root, "extra2.go", "package main\n\nfunc ExtraTwo() { _ = 2 }\n")
			}

			indexOnly(t, store, root, IndexOptions{})

			// main.go was untouched, yet reResolveBatch replaced its compiler_go edges with heuristic edges.
			if n := countEdgesByMethodKind(t, store, "main.go", ResolutionCompilerGo, EdgeKindCalls); n != 0 {
				t.Fatalf("main.go still has %d compiler_go CALLS after incremental re-resolve, want 0", n)
			}
			if method, ok := fileExactnessMethod(t, store, "main.go"); ok {
				t.Errorf("untouched affectedCaller main.go retained stale file_exactness %q after reResolveBatch, want retracted", method)
			}
			after := evaluateOnly(t, store, root, exactdeadcode.Options{})
			if after.Truth.Level != exactdeadcode.TruthDerived || after.Analysis.ExactnessCertified {
				t.Errorf("post-edit truth = %+v certified=%t, want derived / exactness_certified=false",
					after.Truth, after.Analysis.ExactnessCertified)
			}
		})

		t.Run(tc.name+"_scip_then_analyze_go", func(t *testing.T) {
			origBatch := parseBatchSize
			t.Cleanup(func() { parseBatchSize = origBatch })
			parseBatchSize = tc.batchSize

			ctx := context.Background()
			root := t.TempDir()
			writeGoFiles(t, root, map[string]string{
				"go.mod": "module example.com/retractscip\n\ngo 1.24\n",
				"caller.go": strings.Join([]string{
					"package main",
					"",
					"func main() {",
					"\tTarget()",
					"}",
				}, "\n") + "\n",
				"target.go": "package main\n\nfunc Target() {}\n",
				"extra1.go": "package main\n\nfunc ExtraOne() {}\n",
				"extra2.go": "package main\n\nfunc ExtraTwo() {}\n",
			})

			const (
				symMain   = "scip-go gomod example.com/retractscip 0.1.0 main/main()."
				symTarget = "scip-go gomod example.com/retractscip 0.1.0 main/Target()."
			)
			scipIdx := scipWireIndex{
				ToolName: "scip-go",
				Documents: []scipWireDocument{
					{
						RelativePath: "caller.go",
						Occurrences: []scipWireOccurrence{
							scipOcc(symMain, 2, scipRoleDefinition),
							scipOcc(symTarget, 3, 0),
						},
					},
					{
						RelativePath: "target.go",
						Occurrences: []scipWireOccurrence{
							scipOcc(symTarget, 2, scipRoleDefinition),
						},
					},
				},
			}

			store := newGoFixtureStore(t)
			indexOnly(t, store, root, IndexOptions{})
			if _, err := store.IngestSCIP(ctx, SCIPImportOptions{
				WorktreeRoot: root,
				Reader:       bytes.NewReader(marshalSCIPIndex(t, scipIdx)),
			}); err != nil {
				t.Fatalf("IngestSCIP: %v", err)
			}
			if method, ok := fileExactnessMethod(t, store, "caller.go"); !ok || method != ResolutionSCIP {
				t.Fatalf("pre-edit file_exactness[caller.go] = (%q, %t), want scip", method, ok)
			}

			// Edit target.go only; caller.go is untouched but re-resolved by reResolveBatch.
			writeTestFile(t, root, "target.go", "package main\n\nfunc Target() { _ = 1 }\n")
			if tc.batchSize == 1 {
				writeTestFile(t, root, "extra1.go", "package main\n\nfunc ExtraOne() { _ = 1 }\n")
				writeTestFile(t, root, "extra2.go", "package main\n\nfunc ExtraTwo() { _ = 2 }\n")
			}
			indexOnly(t, store, root, IndexOptions{})

			if method, ok := fileExactnessMethod(t, store, "caller.go"); ok {
				t.Errorf("untouched SCIP caller.go retained stale file_exactness %q after reResolveBatch, want retracted", method)
			}

			// Subsequent AnalyzeGo must NOT skip caller.go as freshSCIP; it must upgrade it to compiler_go.
			stats := analyzeOnly(t, store, root)
			if stats.SCIPPreservedFiles != 0 {
				t.Errorf("AnalyzeGo SCIPPreservedFiles = %d, want 0 after retraction", stats.SCIPPreservedFiles)
			}
			if method, ok := fileExactnessMethod(t, store, "caller.go"); !ok || method != ResolutionCompilerGo {
				t.Errorf("post-AnalyzeGo file_exactness[caller.go] = (%q, %t), want compiler_go", method, ok)
			}
			if n := countEdgesByMethodKind(t, store, "caller.go", ResolutionCompilerGo, EdgeKindCalls); n != 1 {
				t.Errorf("post-AnalyzeGo compiler_go CALLS on caller.go = %d, want 1", n)
			}
		})
	}
}

// TestIngestSCIPDefOnlyDocWithSurvivingHeuristicEdgesDoesNotClaimExactness
// proves BUG-1b: a definition-only SCIP document whose heuristic edges are
// preserved must NOT receive file_exactness='scip' (allowing AnalyzeGo to
// upgrade it), whereas genuinely edge-free SCIP files still receive
// file_exactness='scip'.
func TestIngestSCIPDefOnlyDocWithSurvivingHeuristicEdgesDoesNotClaimExactness(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGoFiles(t, root, map[string]string{
		"go.mod": "module example.com/defonlyscip\n\ngo 1.24\n",
		"pkg/def_only_with_calls.go": strings.Join([]string{
			"package pkg",
			"",
			"func Gamma() {",
			"\tDelta()",
			"}",
			"",
			"func Delta() {}",
		}, "\n") + "\n",
		"pkg/edge_free.go": strings.Join([]string{
			"package pkg",
			"",
			"type OnlyType struct {",
			"\tValue int",
			"}",
			"",
			"func Leaf() {}",
		}, "\n") + "\n",
		"pkg/with_scip_edges.go": strings.Join([]string{
			"package pkg",
			"",
			"func Entry() {",
			"\tLeaf()",
			"}",
		}, "\n") + "\n",
	})

	const (
		symGamma = "scip-go gomod example.com/defonlyscip 0.1.0 pkg/Gamma()."
		symLeaf  = "scip-go gomod example.com/defonlyscip 0.1.0 pkg/Leaf()."
		symEntry = "scip-go gomod example.com/defonlyscip 0.1.0 pkg/Entry()."
	)
	scipIdx := scipWireIndex{
		ToolName: "scip-go",
		Documents: []scipWireDocument{
			{
				// Definition-only doc for a file that has a heuristic CALLS edge (Gamma -> Delta).
				RelativePath: "pkg/def_only_with_calls.go",
				Occurrences: []scipWireOccurrence{
					scipOcc(symGamma, 2, scipRoleDefinition),
				},
			},
			{
				// Definition-only doc for a genuinely edge-free file (Leaf has no outgoing edges).
				RelativePath: "pkg/edge_free.go",
				Occurrences: []scipWireOccurrence{
					scipOcc(symLeaf, 6, scipRoleDefinition),
				},
			},
			{
				// Normal SCIP doc with a real SCIP CALLS edge (Entry -> Leaf).
				RelativePath: "pkg/with_scip_edges.go",
				Occurrences: []scipWireOccurrence{
					scipOcc(symEntry, 2, scipRoleDefinition),
					scipOcc(symLeaf, 3, 0),
				},
			},
		},
	}

	store := newGoFixtureStore(t)
	indexOnly(t, store, root, IndexOptions{})
	if _, err := store.IngestSCIP(ctx, SCIPImportOptions{
		WorktreeRoot: root,
		Reader:       bytes.NewReader(marshalSCIPIndex(t, scipIdx)),
	}); err != nil {
		t.Fatalf("IngestSCIP: %v", err)
	}

	// Pre-existing heuristic Gamma -> Delta must survive on pkg/def_only_with_calls.go.
	if n := countEdgesByMethodKind(t, store, "pkg/def_only_with_calls.go", ResolutionSameFile, EdgeKindCalls); n != 1 {
		t.Fatalf("heuristic same_file CALLS on def_only_with_calls.go = %d, want 1", n)
	}
	// Definition-only doc with surviving heuristic edge must NOT claim file_exactness='scip'.
	if method, ok := fileExactnessMethod(t, store, "pkg/def_only_with_calls.go"); ok {
		t.Errorf("def_only_with_calls.go falsely received file_exactness=%q despite surviving heuristic edges, want none", method)
	}
	// Genuinely edge-free file and SCIP-edge file MUST still receive file_exactness='scip'.
	for _, p := range []string{"pkg/edge_free.go", "pkg/with_scip_edges.go"} {
		if method, ok := fileExactnessMethod(t, store, p); !ok || method != ResolutionSCIP {
			t.Errorf("file_exactness[%s] = (%q, %t), want scip", p, method, ok)
		}
	}

	// AnalyzeGo must upgrade pkg/def_only_with_calls.go to compiler_go while preserving scip on the other two.
	stats := analyzeOnly(t, store, root)
	if stats.SCIPPreservedFiles != 2 {
		t.Errorf("AnalyzeGo SCIPPreservedFiles = %d, want 2 (edge_free.go, with_scip_edges.go)", stats.SCIPPreservedFiles)
	}
	if method, ok := fileExactnessMethod(t, store, "pkg/def_only_with_calls.go"); !ok || method != ResolutionCompilerGo {
		t.Errorf("post-AnalyzeGo file_exactness[pkg/def_only_with_calls.go] = (%q, %t), want compiler_go", method, ok)
	}
	if n := countEdgesByMethodKind(t, store, "pkg/def_only_with_calls.go", ResolutionCompilerGo, EdgeKindCalls); n != 1 {
		t.Errorf("post-AnalyzeGo compiler_go CALLS on def_only_with_calls.go = %d, want 1", n)
	}
}

// TestDiscoverAndResolveMTSCTSFiles proves BUG-3 under both CGO and NoCGO:
// .mts, .cts, .d.mts, and .d.cts files are discovered as TypeScript, have their
// symbols extracted, and resolve cross-file ESM/CJS imports and calls.
func TestDiscoverAndResolveMTSCTSFiles(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()

	writeTestFile(t, repoDir, "src/types.d.mts", "export interface MtsWidget {\n  id: string;\n}\nexport type MtsWidgetID = string;\n")
	writeTestFile(t, repoDir, "src/types.d.cts", "export interface CtsGadget {\n  code: number;\n}\n")
	writeTestFile(t, repoDir, "src/helper.mts", "export function computeMts(x: number): number {\n  return x + 1;\n}\n")
	writeTestFile(t, repoDir, "src/util.cts", "export function computeCts(x: number): number {\n  return x * 2;\n}\n")
	writeTestFile(t, repoDir, "src/app.mts", strings.Join([]string{
		"import { computeMts } from './helper.mjs';",
		"import { computeCts } from './util.cjs';",
		"import type { MtsWidget } from './types.d.mts';",
		"",
		"export function runMts(w: MtsWidget): number {",
		"  return computeMts(1) + computeCts(2);",
		"}",
	}, "\n")+"\n")
	writeTestFile(t, repoDir, "src/runner.cts", strings.Join([]string{
		"import { computeCts } from './util.cts';",
		"import { computeMts } from './helper.mts';",
		"",
		"export function runCts(): number {",
		"  return computeCts(3) + computeMts(4);",
		"}",
	}, "\n")+"\n")

	store, err := Open(ctx, filepath.Join(t.TempDir(), "mtscts.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	stats, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir})
	if err != nil {
		t.Fatalf("IndexWorktree: %v", err)
	}
	if stats.FilesIndexed != 6 || stats.FilesSkipped != 0 || stats.UnsupportedFiles != 0 {
		t.Fatalf("IndexWorktree stats = %+v, want FilesIndexed=6 FilesSkipped=0 UnsupportedFiles=0", stats)
	}

	wid := testWorktreeID(store)
	for _, relPath := range []string{
		"src/types.d.mts", "src/types.d.cts",
		"src/helper.mts", "src/util.cts",
		"src/app.mts", "src/runner.cts",
	} {
		var lang string
		if err := store.reader.QueryRowContext(
			ctx, `SELECT language FROM files WHERE worktree_id = ? AND path = ?`, wid, relPath,
		).Scan(&lang); err != nil {
			t.Fatalf("missing indexed file %q: %v", relPath, err)
		}
		if lang != "typescript" {
			t.Errorf("files[%s].language = %q, want typescript", relPath, lang)
		}
	}

	for _, symName := range []string{"MtsWidget", "MtsWidgetID", "CtsGadget", "computeMts", "computeCts", "runMts", "runCts"} {
		syms, err := testFindSymbols(ctx, store, symName, "")
		if err != nil || len(syms) != 1 {
			t.Errorf("findSymbol(%s) = %+v, err=%v; want 1 symbol", symName, syms, err)
		}
	}

	// Verify cross-file ESM/CJS import-binding CALLS edges across .mts and .cts.
	for _, want := range []struct {
		srcPath, srcUID, dstUID string
	}{
		{"src/app.mts", "src/app.mts:function:runMts", "src/helper.mts:function:computeMts"},
		{"src/app.mts", "src/app.mts:function:runMts", "src/util.cts:function:computeCts"},
		{"src/runner.cts", "src/runner.cts:function:runCts", "src/util.cts:function:computeCts"},
		{"src/runner.cts", "src/runner.cts:function:runCts", "src/helper.mts:function:computeMts"},
	} {
		var method string
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT resolution_method FROM edges
			 WHERE worktree_id = ? AND source_path = ? AND source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			wid, want.srcPath, want.srcUID, want.dstUID, EdgeKindCalls,
		).Scan(&method)
		if err != nil || method != ResolutionImportBinding {
			t.Errorf("CALLS edge %s -> %s: method=%q err=%v, want %q", want.srcUID, want.dstUID, method, err, ResolutionImportBinding)
		}
	}
}

// TestHeuristicGoRootModuleImportResolution proves BUG-5:
// heuristic Go resolution resolves IMPORTS, CALLS, and REFERENCES targeting a
// module's root package (module_path == ".") and nested go.mod modules, while
// rejecting unrelated prefixes and preserving suffix fallback when no go.mod exists.
func TestHeuristicGoRootModuleImportResolution(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()

	writeGoFiles(t, repoDir, map[string]string{
		"go.mod": "module github.com/eshu-hq/eshu-mcp // inline comment\n\ngo 1.24\n",
		"server.go": strings.Join([]string{
			"package mcp",
			"",
			"type Server struct{}",
			"",
			"func NewServer() *Server {",
			"\treturn &Server{}",
			"}",
		}, "\n") + "\n",
		"internal/core/core.go": "package core\n\nfunc Boot() {}\n",
		"cmd/cli/main.go": strings.Join([]string{
			"package main",
			"",
			"import (",
			"\t\"github.com/eshu-hq/eshu-mcp\"",
			"\t\"github.com/eshu-hq/eshu-mcp/internal/core\"",
			"\tother \"github.com/eshu-hq/eshu-mcp-other\"",
			")",
			"",
			"func main() {",
			"\tvar _ *mcp.Server = mcp.NewServer()",
			"\tcore.Boot()",
			"\t_ = other.NewServer()",
			"}",
		}, "\n") + "\n",
		// Nested go.mod whose declared module name differs from its directory name.
		"nested/go.mod":     "module example.com/custom-sdk\n\ngo 1.24\n",
		"nested/sdk.go":     "package sdk\n\nfunc Ping() {}\n",
		"nested/sub/sub.go": "package sub\n\nfunc Pong() {}\n",
		"cmd/cli/nested.go": strings.Join([]string{
			"package main",
			"",
			"import (",
			"\tsdk \"example.com/custom-sdk\"",
			"\t\"example.com/custom-sdk/sub\"",
			")",
			"",
			"func UseNested() {",
			"\tsdk.Ping()",
			"\tsub.Pong()",
			"}",
		}, "\n") + "\n",
	})

	store := newGoFixtureStore(t)
	indexOnly(t, store, repoDir, IndexOptions{})
	wid := testWorktreeID(store)

	assertEdge := func(srcUID, dstUID, kind string) {
		t.Helper()
		var method string
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT resolution_method FROM edges
			 WHERE worktree_id = ? AND source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			wid, srcUID, dstUID, kind,
		).Scan(&method)
		if err != nil || method != ResolutionImportBinding {
			t.Errorf("edge %s -[%s]-> %s: method=%q err=%v, want %q", srcUID, kind, dstUID, method, err, ResolutionImportBinding)
		}
	}

	assertEdge("file:cmd/cli/main.go", "module:.", EdgeKindImports)
	assertEdge("cmd/cli/main.go:function:main", "server.go:function:NewServer", EdgeKindCalls)
	assertEdge("cmd/cli/main.go:function:main", "server.go:struct:Server", EdgeKindReferences)
	assertEdge("cmd/cli/main.go:function:main", "internal/core/core.go:function:Boot", EdgeKindCalls)
	assertEdge("file:cmd/cli/nested.go", "module:nested", EdgeKindImports)
	assertEdge("cmd/cli/nested.go:function:UseNested", "nested/sdk.go:function:Ping", EdgeKindCalls)
	assertEdge("cmd/cli/nested.go:function:UseNested", "nested/sub/sub.go:function:Pong", EdgeKindCalls)

	// Negative: unrelated prefix github.com/eshu-hq/eshu-mcp-other must NOT create a CALLS edge on line 12.
	var badLineEdges int
	if err := store.reader.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM edges
		 WHERE worktree_id = ? AND source_uid = 'cmd/cli/main.go:function:main' AND target_uid = 'server.go:function:NewServer' AND line = 12`,
		wid,
	).Scan(&badLineEdges); err != nil {
		t.Fatalf("query negative edge: %v", err)
	}
	if badLineEdges != 0 {
		t.Errorf("unrelated prefix eshu-mcp-other falsely resolved to root NewServer (%d edges)", badLineEdges)
	}

	// Preserve existing suffix-matching fallback when no go.mod is present.
	noModDir := t.TempDir()
	writeGoFiles(t, noModDir, map[string]string{
		"pkg/util/util.go": "package util\n\nfunc DoWork() {}\n",
		"cmd/app/main.go":  "package main\n\nimport \"example.com/nomod/pkg/util\"\n\nfunc main() {\n\tutil.DoWork()\n}\n",
	})
	noModStore := newGoFixtureStore(t)
	indexOnly(t, noModStore, noModDir, IndexOptions{})
	var noModMethod string
	if err := noModStore.reader.QueryRowContext(
		ctx,
		`SELECT resolution_method FROM edges
		 WHERE worktree_id = ? AND source_uid = 'cmd/app/main.go:function:main' AND target_uid = 'pkg/util/util.go:function:DoWork' AND edge_kind = ?`,
		testWorktreeID(noModStore), EdgeKindCalls,
	).Scan(&noModMethod); err != nil || noModMethod != ResolutionImportBinding {
		t.Errorf("no-go.mod suffix fallback CALLS edge: method=%q err=%v, want %q", noModMethod, err, ResolutionImportBinding)
	}
}
