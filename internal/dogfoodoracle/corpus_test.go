// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	code := m.Run()
	CleanupBuiltBinaries()
	os.Exit(code)
}

var corpusRepoNames = []string{
	"eshu-local",
	"eshu-mcp",
	"eshu-sdk",
	"eshu-api",
	"eshu-console",
	"eshu-website",
	"eshu-deploy",
	"eshu",
}

// TestCorpusGroundTruthOracles is an opt-in multi-repo verification suite
// gated on ESHU_ORACLE_CORPUS_DIR (for example ESHU_ORACLE_CORPUS_DIR=..).
// When unset it skips cleanly so CI stays 100% deterministic. When set, it
// exercises Oracles 1, 2, 3, 5, and 7 strictly read-only against available
// sibling repositories using an isolated temporary ESHU_HOME.
func TestCorpusGroundTruthOracles(t *testing.T) {
	corpusDir := strings.TrimSpace(os.Getenv("ESHU_ORACLE_CORPUS_DIR"))
	if corpusDir == "" {
		t.Skip("set ESHU_ORACLE_CORPUS_DIR to run opt-in real multi-repo corpus oracles")
	}
	absCorpus, err := filepath.Abs(corpusDir)
	if err != nil {
		t.Fatalf("abs ESHU_ORACLE_CORPUS_DIR %q: %v", corpusDir, err)
	}
	bin := OracleBinary(t)

	tested := 0
	for _, repoName := range corpusRepoNames {
		repoPath := filepath.Join(absCorpus, repoName)
		if _, statErr := os.Stat(filepath.Join(repoPath, ".git")); statErr != nil {
			continue
		}
		tested++
		t.Run(repoName, func(t *testing.T) {
			runCorpusRepoOracles(t, bin, repoName, repoPath)
		})
	}
	if tested == 0 {
		t.Fatalf("ESHU_ORACLE_CORPUS_DIR=%q contained none of %v", absCorpus, corpusRepoNames)
	}
}

func runCorpusRepoOracles(t *testing.T, bin, repoName, srcRepoPath string) {
	t.Helper()
	// Clone read-only via disposable `git clone --shared` + isolated temp ESHU_HOME
	// so the live sibling repository is never mutated or locked.
	clone := CloneShared(t, srcRepoPath)
	eshuHome := t.TempDir()

	// Oracle 1: File discovery & unsupported-extension accounting.
	wantDisc, err := ComputeExpectedDiscovery(clone.Root)
	if err != nil {
		t.Fatalf("[%s] ComputeExpectedDiscovery: %v", repoName, err)
	}
	var goFiles []string
	for _, p := range wantDisc.SupportedFiles {
		if strings.HasSuffix(p, ".go") {
			goFiles = append(goFiles, p)
		}
	}

	indexFlags := []string{}
	if len(goFiles) > 0 {
		indexFlags = append(indexFlags, "--go-typecheck")
	}
	idx := RunIndexJSON(t, bin, eshuHome, clone.Root, indexFlags...)
	db := OpenGraphDB(t, eshuHome, clone.Root)

	mcp := StartMCP(t, bin, eshuHome, clone.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		Compact:   boolPtr(true),
		AutoIndex: boolPtr(false),
		LogLevel:  "debug",
	})
	defer mcp.Close()

	AssertDiscoveryParity(t, wantDisc, idx, db, mcp)

	// Oracle 2: 100% go/ast declaration parity in SQLite + sampled MCP find_symbol.
	if len(goFiles) > 0 {
		AssertGoDeclarationParity(t, clone.Root, goFiles, db, mcp, 15)
	}

	// Oracle 3: Zero prod->*_test.go and cross-package test->test fake edges.
	if len(goFiles) > 0 {
		AssertNoProdToTestOrCrossPkgTestEdges(t, db)
	}

	// Oracle 5: CLI vs MCP dead-code exactness consistency on whole worktree.
	cliDC := RunDeadCodeJSON(t, bin, eshuHome, clone.Root)
	mcpDC := mcp.MustCallTool("find_dead_code", map[string]any{"limit": 100})
	cliExact := cliDC.Analysis.ExactnessCertified
	mcpAnalysis, _ := mcpDC.Data["analysis"].(map[string]any)
	mcpExact := BoolField(mcpAnalysis, "exactness_certified")
	if cliExact && !mcpExact && !BoolField(mcpDC.Data, "truncated") {
		t.Errorf("[%s] CLI certified exact but untruncated MCP did not", repoName)
	}
	if !cliExact && mcpExact {
		t.Errorf("[%s] MCP falsely claimed exactness_certified=true while CLI reported false", repoName)
	}

	// Oracle 7: get_repo_map <= 6,000 bytes and 100% pure JSON-RPC stdio framing.
	repoMap := mcp.MustCallTool("get_repo_map", map[string]any{})
	if repoMap.ResultBytes > RepoMapMaxBytes {
		t.Errorf("[%s] get_repo_map size = %d bytes, want <= %d", repoName, repoMap.ResultBytes, RepoMapMaxBytes)
	}
	AssertStdioFramingPure(t, mcp, true)
}
