// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"strings"
	"testing"
)

// TestOracle8SCIPPrecedenceAndExactness verifies Oracle 8:
//   - Canonical SCIP v0.10 binary fixture ingests cleanly via CLI --scip.
//   - Write precedence scip > compiler_go > heuristic (re-running --go-typecheck
//     never clobbers or downgrades fresh SCIP edges or file_exactness).
//   - get_callers / find_function_call_chain promote to exact iff all_hops_scip == true;
//     mixed SCIP + heuristic/compiler_go chains stay derived.
//   - Definition-only SCIP document does NOT certify file_exactness when heuristic
//     edges survive on that file.
func TestOracle8SCIPPrecedenceAndExactness(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)

	t.Run("canonical_v010_and_precedence", func(t *testing.T) {
		t.Parallel()
		eshuHome := t.TempDir()
		repo := NewGitRepo(t, map[string]string{
			"go.mod": "module example.com/scipcanon\n\ngo 1.24\n",
			"pkg/service.go": strings.Join([]string{
				"package pkg",
				"",
				"type Service struct{}",
				"",
				"func (s *Service) Run(ctx int) int {",
				"\treturn Helper()",
				"}",
				"",
				"",
				"func Helper() int { return 1 }",
			}, "\n") + "\n",
		})

		scipPath := CanonicalSCIPFixturePath(t)
		RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
		RunIndexJSON(t, bin, eshuHome, repo.Root, "--scip", scipPath)
		// Re-run --go-typecheck: scip > compiler_go must preserve SCIP edges and exactness!
		RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")

		db := OpenGraphDB(t, eshuHome, repo.Root)
		exactness := db.QueryFileExactness(t)
		if got := exactness["pkg/service.go"]; got != "scip" {
			t.Errorf("file_exactness[pkg/service.go] = %q after --go-typecheck, want scip", got)
		}

		mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
			Surface:   "full",
			Shape:     "structured",
			AutoIndex: boolPtr(false),
		})
		res := mcp.MustCallTool("get_callers", map[string]any{"symbol": "Helper", "max_depth": 1})
		if level := StrField(res.Truth, "level"); level != "exact" {
			t.Errorf("SCIP-proven get_callers(Helper) truth.level = %q, want exact (truth=%+v)", level, res.Truth)
		}
		items := Items(t, res.Data, "items")
		if len(items) != 1 || StrField(items[0], "resolution_method") != "scip" {
			t.Errorf("get_callers(Helper) items = %+v, want 1 scip caller", items)
		}
	})

	t.Run("mixed_chain_derived_and_def_only_scip_non_certified", func(t *testing.T) {
		t.Parallel()
		eshuHome := t.TempDir()
		repo := NewGitRepo(t, map[string]string{
			"go.mod": "module example.com/scipmix\n\ngo 1.24\n",
			"pkg/a.go": strings.Join([]string{
				"package pkg",
				"",
				"func Entry() {",
				"\tMid()",
				"}",
			}, "\n") + "\n",
			"pkg/b.go": strings.Join([]string{
				"package pkg",
				"",
				"func Mid() {",
				"\tLeaf()",
				"}",
			}, "\n") + "\n",
			"pkg/c.go": strings.Join([]string{
				"package pkg",
				"",
				"func Leaf() {}",
			}, "\n") + "\n",
			"pkg/defonly.go": strings.Join([]string{
				"package pkg",
				"",
				"func DefOnlyCaller() {",
				"\tDefOnlyCallee()",
				"}",
				"",
				"func DefOnlyCallee() {}",
			}, "\n") + "\n",
		})

		const (
			symMid    = "scip-go gomod example.com/scipmix 0.1.0 pkg/Mid()."
			symLeaf   = "scip-go gomod example.com/scipmix 0.1.0 pkg/Leaf()."
			symDefCal = "scip-go gomod example.com/scipmix 0.1.0 pkg/DefOnlyCaller()."
			symDefCee = "scip-go gomod example.com/scipmix 0.1.0 pkg/DefOnlyCallee()."
		)
		scipPath := WriteSCIPFile(t, t.TempDir(), "mixed.scip", SCIPWireIndex{
			ToolName: "scip-go",
			Documents: []SCIPWireDoc{
				{
					// pkg/b.go has SCIP definition + SCIP call edge Mid -> Leaf.
					RelativePath: "pkg/b.go",
					Occurrences: []SCIPWireOcc{
						{Line0: 2, Symbol: symMid, SymbolRoles: SCIPRoleDefinition},
						{Line0: 3, Symbol: symLeaf, SymbolRoles: 0},
					},
				},
				{
					RelativePath: "pkg/c.go",
					Occurrences: []SCIPWireOcc{
						{Line0: 2, Symbol: symLeaf, SymbolRoles: SCIPRoleDefinition},
					},
				},
				{
					// pkg/defonly.go has ONLY definitions (zero SCIP reference/call edges),
					// while heuristic same_file edge DefOnlyCaller -> DefOnlyCallee survives.
					RelativePath: "pkg/defonly.go",
					Occurrences: []SCIPWireOcc{
						{Line0: 2, Symbol: symDefCal, SymbolRoles: SCIPRoleDefinition},
						{Line0: 6, Symbol: symDefCee, SymbolRoles: SCIPRoleDefinition},
					},
				},
			},
		})

		RunIndexJSON(t, bin, eshuHome, repo.Root, "--scip", scipPath)
		db := OpenGraphDB(t, eshuHome, repo.Root)

		// Assert positive SCIP certification on pkg/b.go and non-certification on pkg/defonly.go.
		exactness := db.QueryFileExactness(t)
		if got := exactness["pkg/b.go"]; got != "scip" {
			t.Errorf("file_exactness[pkg/b.go] = %q, want scip", got)
		}
		if cov, hasCov := exactness["pkg/defonly.go"]; hasCov {
			t.Errorf("definition-only SCIP with surviving heuristic edge falsely certified file_exactness[pkg/defonly.go]=%q", cov)
		}

		// Assert heuristic CALLS edge DefOnlyCaller -> DefOnlyCallee survived on pkg/defonly.go.
		sawHeuristicDefOnly := false
		for _, e := range db.QueryEdges(t) {
			if e.SourcePath == "pkg/defonly.go" && e.EdgeKind == "CALLS" &&
				strings.HasSuffix(e.SourceUID, ":DefOnlyCaller") &&
				strings.HasSuffix(e.TargetUID, ":DefOnlyCallee") &&
				e.ResolutionMethod != "scip" && e.ResolutionMethod != "compiler_go" {
				sawHeuristicDefOnly = true
				break
			}
		}
		if !sawHeuristicDefOnly {
			t.Errorf("expected surviving heuristic CALLS edge DefOnlyCaller -> DefOnlyCallee on pkg/defonly.go")
		}

		mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
			Surface:   "full",
			Shape:     "structured",
			AutoIndex: boolPtr(false),
		})
		// Pure SCIP 1-hop chain Mid -> Leaf is exact and non-empty.
		exactChain := mcp.MustCallTool("find_function_call_chain", map[string]any{
			"start": "Mid", "end": "Leaf", "max_depth": 3,
		})
		if level := StrField(exactChain.Truth, "level"); level != "exact" {
			t.Errorf("all-SCIP chain Mid->Leaf truth.level = %q, want exact (truth=%+v)", level, exactChain.Truth)
		}
		exactChains := Items(t, exactChain.Data, "chains")
		if len(exactChains) == 0 {
			t.Fatalf("all-SCIP chain Mid->Leaf returned 0 chains")
		}
		AssertCallChainValid(t, exactChains[0], "Mid", "Leaf", db)

		// Mixed chain Entry -(heuristic)-> Mid -(scip)-> Leaf must stay derived and non-empty.
		mixedChain := mcp.MustCallTool("find_function_call_chain", map[string]any{
			"start": "Entry", "end": "Leaf", "max_depth": 4,
		})
		if level := StrField(mixedChain.Truth, "level"); level != "derived" {
			t.Errorf("mixed heuristic+SCIP chain Entry->Leaf truth.level = %q, want derived (truth=%+v)", level, mixedChain.Truth)
		}
		mixedChains := Items(t, mixedChain.Data, "chains")
		if len(mixedChains) == 0 {
			t.Fatalf("mixed heuristic+SCIP chain Entry->Leaf returned 0 chains")
		}
		AssertCallChainValid(t, mixedChains[0], "Entry", "Leaf", db)
	})
}
