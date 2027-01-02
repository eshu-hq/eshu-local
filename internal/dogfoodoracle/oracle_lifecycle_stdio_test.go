// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestOracle6DirtyTreeAndExactnessRetraction verifies Oracle 6 dirty-tree
// lifecycle invariants:
//   - Mutating a file after `index --go-typecheck` transitions `--auto-index=false`
//     freshness from "fresh" to "stale".
//   - `--auto-index=true` incremental refresh retracts `file_exactness` on BOTH
//     edited files AND untouched re-resolved caller files, preventing stale
//     `exact` dead-code claims on the untouched caller package.
//   - Renaming and deleting files cleans up SQLite rows without stale ghosts.
func TestOracle6DirtyTreeAndExactnessRetraction(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	repo := NewGitRepo(t, map[string]string{
		"go.mod": "module example.com/oracle6\n\ngo 1.24\n",
		"pkg/lib/lib.go": `package lib

func SharedHelper() int {
	return 1
}
`,
		"pkg/caller/caller.go": `package caller

import "example.com/oracle6/pkg/lib"

func Entry() int {
	return lib.SharedHelper()
}

func deadInCaller() int {
	return 9
}
`,
		"pkg/ephemeral/temp.go": `package ephemeral

func TempFunc() int { return 3 }
`,
	})

	RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
	db := OpenGraphDB(t, eshuHome, repo.Root)

	// Baseline: both files have compiler_go exactness, freshness is fresh, dead-code is exact.
	baseExact := db.QueryFileExactness(t)
	if baseExact["pkg/lib/lib.go"] != "compiler_go" || baseExact["pkg/caller/caller.go"] != "compiler_go" {
		t.Fatalf("baseline file_exactness = %v, want compiler_go for both lib and caller", baseExact)
	}
	mcpNoAuto := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})
	st0 := mcpNoAuto.MustCallTool("get_index_status", map[string]any{})
	fresh0, _ := st0.Data["freshness"].(map[string]any)
	if got := StrField(fresh0, "state"); got != "fresh" {
		t.Fatalf("baseline freshness.state = %q, want fresh", got)
	}
	dc0 := mcpNoAuto.MustCallTool("find_dead_code", map[string]any{"scope_prefix": "pkg/caller"})
	if got := StrField(dc0.Truth, "level"); got != "exact" {
		t.Fatalf("baseline find_dead_code(pkg/caller) truth.level = %q, want exact", got)
	}

	// Mutate ONLY pkg/lib/lib.go (leaving pkg/caller/caller.go untouched).
	repo.WriteFile(t, "pkg/lib/lib.go", `package lib

func SharedHelper() int {
	return 2
}

func AddedHelper() int {
	return 3
}
`)

	// With --auto-index=false, status must report stale.
	st1 := mcpNoAuto.MustCallTool("get_index_status", map[string]any{})
	fresh1, _ := st1.Data["freshness"].(map[string]any)
	if got := StrField(fresh1, "state"); got != "stale" {
		t.Errorf("after mutation with --auto-index=false, freshness.state = %q, want stale", got)
	}
	mcpNoAuto.Close()

	// With --auto-index=true, calling find_dead_code triggers incremental refresh.
	// Refresh re-resolves pkg/caller/caller.go heuristically, so BOTH pkg/lib/lib.go
	// AND untouched pkg/caller/caller.go MUST have file_exactness retracted!
	mcpAuto := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(true),
	})
	dc1 := mcpAuto.MustCallTool("find_dead_code", map[string]any{"scope_prefix": "pkg/caller"})
	analysis1, _ := dc1.Data["analysis"].(map[string]any)
	if StrField(dc1.Truth, "level") == "exact" || BoolField(analysis1, "exactness_certified") {
		t.Errorf("stale exactness bug: untouched re-resolved pkg/caller claimed exact after heuristic auto-index (truth=%+v analysis=%+v)",
			dc1.Truth, analysis1)
	}

	afterExact := db.QueryFileExactness(t)
	if _, stillLib := afterExact["pkg/lib/lib.go"]; stillLib {
		t.Errorf("edited pkg/lib/lib.go still present in file_exactness: %v", afterExact)
	}
	if _, stillCaller := afterExact["pkg/caller/caller.go"]; stillCaller {
		t.Errorf("untouched re-resolved pkg/caller/caller.go retained stale file_exactness: %v", afterExact)
	}

	// Rename + delete pkg/ephemeral/temp.go and verify incremental auto-index cleans up ghosts.
	repo.WriteFile(t, "pkg/ephemeral/renamed.go", "package ephemeral\n\nfunc RenamedFunc() int { return 4 }\n")
	repo.RemoveFile(t, "pkg/ephemeral/temp.go")
	findRenamed := mcpAuto.MustCallTool("find_symbol", map[string]any{"symbol": "RenamedFunc"})
	if len(Items(t, findRenamed.Data, "items")) != 1 {
		t.Errorf("expected RenamedFunc after rename + auto-index, got %+v", findRenamed.Data["items"])
	}
	findDeleted := mcpAuto.MustCallTool("find_symbol", map[string]any{"symbol": "TempFunc"})
	if len(Items(t, findDeleted.Data, "items")) != 0 {
		t.Errorf("deleted TempFunc still returned after auto-index: %+v", findDeleted.Data["items"])
	}
}

// TestOracle6HooksInstallAndContainment verifies Oracle 6 git hooks lifecycle:
//   - Fenced post-commit and post-checkout installation preserving user lines.
//   - Idempotent repeat install ("unchanged", single fence).
//   - Clean uninstall preserving user lines.
//   - Refusal when core.hooksPath points outside repository git common dir.
func TestOracle6HooksInstallAndContainment(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	repo := NewGitRepo(t, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	hooksDir := filepath.Join(repo.Root, ".git", "hooks")
	if err := os.MkdirAll(hooksDir, 0o750); err != nil {
		t.Fatalf("mkdir hooks: %v", err)
	}
	const userLine = "echo 'preserve-user-hook-line'"
	postCommit := filepath.Join(hooksDir, "post-commit")
	postCheckout := filepath.Join(hooksDir, "post-checkout")
	if err := os.WriteFile(postCommit, []byte("#!/usr/bin/env sh\n"+userLine+"\n"), 0o755); err != nil {
		t.Fatalf("write pre-existing post-commit: %v", err)
	}

	// First install.
	res1, cli1 := RunHooksInstallJSON(bin, eshuHome, repo.Root, "--binary", bin, "--sync")
	if cli1.Err != nil {
		t.Fatalf("hooks install failed: %v\nstderr: %s", cli1.Err, cli1.Stderr)
	}
	if len(res1.Hooks) != 2 {
		t.Fatalf("hooks install returned %d hooks, want 2: %+v", len(res1.Hooks), res1.Hooks)
	}
	AssertFencedHookFile(t, postCommit, userLine, true)
	AssertFencedHookFile(t, postCheckout, "", true)

	// Idempotent second install.
	res2, cli2 := RunHooksInstallJSON(bin, eshuHome, repo.Root, "--binary", bin, "--sync")
	if cli2.Err != nil {
		t.Fatalf("second hooks install failed: %v", cli2.Err)
	}
	for _, h := range res2.Hooks {
		if h.Action != "unchanged" {
			t.Errorf("second install hook %s action = %q, want unchanged", h.Hook, h.Action)
		}
	}
	AssertFencedHookFile(t, postCommit, userLine, true)

	// Uninstall preserves user line in post-commit and removes empty post-checkout.
	_, cliUn := RunHooksInstallJSON(bin, eshuHome, repo.Root, "--uninstall")
	if cliUn.Err != nil {
		t.Fatalf("hooks uninstall failed: %v", cliUn.Err)
	}
	AssertFencedHookFile(t, postCommit, userLine, false)
	if _, err := os.Stat(postCheckout); !os.IsNotExist(err) {
		t.Errorf("expected empty post-checkout hook to be removed on uninstall, stat err=%v", err)
	}

	// External core.hooksPath must be refused by default.
	extDir := t.TempDir()
	repo.MustGit(t, "config", "core.hooksPath", extDir)
	_, cliExt := RunHooksInstallJSON(bin, eshuHome, repo.Root)
	if cliExt.Err == nil {
		t.Fatalf("expected hooks install to refuse external core.hooksPath %q, but it succeeded", extDir)
	}
	if !strings.Contains(string(cliExt.Stderr), "outside") && !strings.Contains(string(cliExt.Stderr), "escapes") {
		t.Errorf("expected external hooks dir refusal message in stderr, got: %s", cliExt.Stderr)
	}
}

// TestOracle6CGONoCGOBinarySwap verifies that switching between CGO (tree_sitter)
// and NoCGO (lexical) eshu-local binaries on the same ESHU_HOME automatically
// triggers re-extraction of non-Go files without requiring --full.
func TestOracle6CGONoCGOBinarySwap(t *testing.T) {
	t.Parallel()
	if !CGOEnabled() && strings.TrimSpace(os.Getenv("ESHU_ORACLE_CROSS_MODE")) == "" {
		t.Skip("CGO<->NoCGO binary swap runs in CGO_ENABLED=1 lane; set ESHU_ORACLE_CROSS_MODE=1 to force in NoCGO lane")
	}
	curBin := OracleBinary(t)
	altBin := strings.TrimSpace(os.Getenv("ESHU_ORACLE_ALT_BIN"))
	altCGO := !CGOEnabled()
	if altBin == "" {
		built, err := BuildBinary(altCGO)
		if err != nil {
			if altCGO {
				t.Skipf("skipping CGO swap in NoCGO environment without working C toolchain: %v", err)
			}
			t.Fatalf("build alternate NoCGO binary: %v", err)
		}
		altBin = built
	}

	eshuHome := t.TempDir()
	repo := NewGitRepo(t, map[string]string{
		"src/app.ts": "export function greetTS(name: string): string { return name; }\n",
		"src/app.py": "def greet_py(name):\n    return name\n",
	})

	wantCurExt := "lexical"
	wantAltExt := "tree_sitter"
	if CGOEnabled() {
		wantCurExt = "tree_sitter"
		wantAltExt = "lexical"
	}

	RunIndexJSON(t, curBin, eshuHome, repo.Root)
	db := OpenGraphDB(t, eshuHome, repo.Root)
	ext1 := db.QueryFileExtractors(t)
	if ext1["src/app.ts"] != wantCurExt || ext1["src/app.py"] != wantCurExt {
		t.Fatalf("initial extractors = %v, want %q for both ts/py", ext1, wantCurExt)
	}

	// Swap to alternate binary WITHOUT --full; extractor mismatch must re-extract!
	idx2 := RunIndexJSON(t, altBin, eshuHome, repo.Root)
	if idx2.FilesIndexed < 2 {
		t.Errorf("CGO->NoCGO swap files_indexed = %d, want >= 2 re-extracted files", idx2.FilesIndexed)
	}
	ext2 := db.QueryFileExtractors(t)
	if ext2["src/app.ts"] != wantAltExt || ext2["src/app.py"] != wantAltExt {
		t.Errorf("post-swap extractors = %v, want %q for both ts/py", ext2, wantAltExt)
	}

	// Swap back to original binary WITHOUT --full to prove full bidirectional swap.
	idx3 := RunIndexJSON(t, curBin, eshuHome, repo.Root)
	if idx3.FilesIndexed < 2 {
		t.Errorf("NoCGO->CGO return swap files_indexed = %d, want >= 2 re-extracted files", idx3.FilesIndexed)
	}
	ext3 := db.QueryFileExtractors(t)
	if ext3["src/app.ts"] != wantCurExt || ext3["src/app.py"] != wantCurExt {
		t.Errorf("return-swap extractors = %v, want %q for both ts/py", ext3, wantCurExt)
	}
}

// TestOracle7StdioFramingSurfacesAndBudgets verifies Oracle 7:
//   - 100% pure JSON-RPC on stdout under ESHU_LOG_LEVEL=debug (logs only on stderr).
//   - >4 MiB line returns JSON-RPC -32700 parse error without crashing the server.
//   - Surfaces: core_router (get_index_status hidden from tools/list, discoverable
//     via find_tool and callable via call_tool), router, and full.
//   - Shapes: structured vs dual (embedded application/eshu.envelope+json resource).
//   - get_repo_map <= 6,000 bytes.
//   - Oversized find_symbol <= 65,536 bytes with truth.truncated=true,
//     truth.level="partial", and lossless disjoint next_offset pagination.
//   - Oversized find_dead_code <= 65,536 bytes with exactness_certified=false.
func TestOracle7StdioFramingSurfacesAndBudgets(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	// Build a clean Go repo with 260 unexported dead functions sharing a common prefix
	// so both find_symbol(fuzzy) and find_dead_code trigger 64 KiB byte-budget cuts.
	var bigGo strings.Builder
	bigGo.WriteString("package bulk\n\n")
	for i := range 260 {
		fmt.Fprintf(&bigGo, "func bulk_oracle_candidate_symbol_with_long_signature_%03d(firstArgumentPayload string, secondArgumentRetryLimit int) int { return %d }\n", i, i)
	}
	repo := NewGitRepo(t, map[string]string{
		"go.mod":           "module example.com/oracle7\n\ngo 1.24\n",
		"pkg/bulk/bulk.go": bigGo.String(),
	})
	RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")

	// 1. Framing purity under ESHU_LOG_LEVEL=debug + >4 MiB line -> -32700 + core_router surface.
	coreClient := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "core_router",
		Shape:     "structured",
		Compact:   boolPtr(true),
		AutoIndex: boolPtr(false),
		LogLevel:  "debug",
	})
	coreTools := coreClient.ToolsList()
	if slices.Contains(coreTools, "get_index_status") {
		t.Errorf("core_router tools/list must not advertise get_index_status directly: %v", coreTools)
	}
	for _, want := range []string{"find_tool", "call_tool", "find_symbol", "get_repo_map"} {
		if !slices.Contains(coreTools, want) {
			t.Errorf("core_router tools/list missing %q: %v", want, coreTools)
		}
	}
	// Discover get_index_status via find_tool and invoke via call_tool.
	foundTools := coreClient.MustCallTool("find_tool", map[string]any{"query": "index_status"})
	sawStatusTool := false
	for _, tl := range Items(t, foundTools.Data, "tools") {
		if StrField(tl, "name") == "get_index_status" {
			sawStatusTool = true
		}
	}
	if !sawStatusTool {
		t.Errorf("core_router find_tool(index_status) did not discover get_index_status: %+v", foundTools.Data)
	}
	routedStatus := coreClient.MustCallTool("call_tool", map[string]any{"name": "get_index_status", "arguments": map[string]any{}})
	if StrField(routedStatus.Data, "store") != "sqlite" {
		t.Errorf("call_tool(get_index_status) unexpected store: %+v", routedStatus.Data)
	}

	// Oversized >4 MiB JSON-RPC frame must return -32700 and keep the server alive.
	hugeLine := `{"jsonrpc":"2.0","id":999,"method":"ping","params":{"pad":"` + strings.Repeat("a", (4<<20)+1024) + `"}}`
	hugeResp := coreClient.SendRawLine(hugeLine)
	if hugeResp.Error == nil || hugeResp.Error.Code != JSONRPCParseErrorCode {
		t.Errorf(">4 MiB frame response error = %+v, want code %d", hugeResp.Error, JSONRPCParseErrorCode)
	}
	// Confirm server still responds cleanly after oversized frame.
	pingResp := coreClient.SendRawLine(`{"jsonrpc":"2.0","id":1000,"method":"ping"}`)
	if pingResp.Error != nil {
		t.Errorf("ping after >4 MiB line failed: %+v", pingResp.Error)
	}

	// Repo map <= 6,000 bytes.
	repoMap := coreClient.MustCallTool("get_repo_map", map[string]any{})
	if repoMap.ResultBytes > RepoMapMaxBytes {
		t.Errorf("get_repo_map size = %d bytes, want <= %d", repoMap.ResultBytes, RepoMapMaxBytes)
	}

	// Oversized find_symbol <= 65,536 bytes + disjoint next_offset pagination.
	AssertPaginatedDisjointUnion(
		t, coreClient, "find_symbol",
		map[string]any{"symbol": "bulk_oracle_candidate_symbol", "match_mode": "fuzzy", "limit": 200},
		"items", "uid", MCPMaxResponseBytes, true,
	)

	// Oversized find_dead_code on exact Go scope must truncate within budget,
	// return disjoint advancing next_offset pages, and clear exactness_certified
	// (truth.truncated / truth.level="partial" on find_dead_code is tracked in
	// eshu-hq/eshu-mcp#193).
	dcOversize := coreClient.MustCallTool("find_dead_code", map[string]any{"scope_prefix": "pkg/bulk", "limit": 500})
	if dcOversize.ResultBytes > MCPMaxResponseBytes {
		t.Errorf("find_dead_code page 0 size = %d bytes, want <= %d", dcOversize.ResultBytes, MCPMaxResponseBytes)
	}
	if !BoolField(dcOversize.Data, "truncated") {
		t.Errorf("expected oversized find_dead_code data.truncated=true: data=%+v", dcOversize.Data)
	}
	dcAnalysis, _ := dcOversize.Data["analysis"].(map[string]any)
	if BoolField(dcAnalysis, "exactness_certified") || StrField(dcOversize.Truth, "level") == "exact" {
		t.Errorf("truncated find_dead_code must clear exactness_certified and not claim exact: truth=%+v analysis=%+v",
			dcOversize.Truth, dcAnalysis)
	}
	rawNext, hasNext := dcOversize.Data["next_offset"]
	if !hasNext || rawNext == nil {
		t.Fatalf("expected oversized find_dead_code to return non-nil next_offset: data=%+v", dcOversize.Data)
	}
	dcNextOffset := IntField(t, dcOversize.Data, "next_offset")
	if dcNextOffset <= 0 {
		t.Fatalf("expected oversized find_dead_code next_offset > 0, got %d", dcNextOffset)
	}
	page0UIDs := make(map[string]bool)
	for _, it := range Items(t, dcOversize.Data, "items") {
		page0UIDs[StrField(it, "uid")] = true
	}
	if len(page0UIDs) == 0 {
		t.Fatalf("expected non-empty find_dead_code page 0 items")
	}
	dcPage1 := coreClient.MustCallTool("find_dead_code", map[string]any{
		"scope_prefix": "pkg/bulk",
		"limit":        500,
		"offset":       dcNextOffset,
	})
	if dcPage1.ResultBytes > MCPMaxResponseBytes {
		t.Errorf("find_dead_code page 1 size = %d bytes, want <= %d", dcPage1.ResultBytes, MCPMaxResponseBytes)
	}
	page1Items := Items(t, dcPage1.Data, "items")
	if len(page1Items) == 0 {
		t.Errorf("expected non-empty find_dead_code page 1 items at offset=%d", dcNextOffset)
	}
	for _, it := range page1Items {
		if uid := StrField(it, "uid"); page0UIDs[uid] {
			t.Errorf("find_dead_code page 1 duplicated uid %q from page 0", uid)
		}
	}
	AssertStdioFramingPure(t, coreClient, true)
	coreClient.Close()

	// 2. Router surface advertises strictly find_tool and call_tool.
	routerClient := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "router",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})
	routerTools := routerClient.ToolsList()
	slices.Sort(routerTools)
	if !slices.Equal(routerTools, []string{"call_tool", "find_tool"}) {
		t.Errorf("router tools/list = %v, want [call_tool find_tool]", routerTools)
	}
	routerClient.Close()

	// 3. Full surface + dual shape embeds application/eshu.envelope+json resource alongside structuredContent.
	fullDual := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "dual",
		AutoIndex: boolPtr(false),
	})
	fullTools := fullDual.ToolsList()
	if !slices.Contains(fullTools, "get_index_status") || len(fullTools) < 10 {
		t.Errorf("full tools/list missing get_index_status or incomplete: %v", fullTools)
	}
	dualRes := fullDual.MustCallTool("get_index_status", map[string]any{})
	sawEmbedded := false
	for _, blk := range dualRes.ContentBlocks {
		if blk.Type == "resource" && blk.Resource != nil && blk.Resource.MIMEType == "application/eshu.envelope+json" {
			sawEmbedded = true
		}
	}
	if !sawEmbedded {
		t.Errorf("dual shape response missing embedded application/eshu.envelope+json resource: %+v", dualRes.ContentBlocks)
	}
	fullDual.Close()
}
