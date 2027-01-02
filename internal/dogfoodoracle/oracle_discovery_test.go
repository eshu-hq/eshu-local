// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"fmt"
	"strings"
	"testing"
)

// TestOracle1DiscoveryAndUnsupportedAccounting verifies Oracle 1:
//   - .mts and .cts TypeScript modules are discovered and indexed.
//   - src/build/keep.go is preserved while top-level build/drop.go is pruned.
//   - Files > 1 MiB are skipped and recorded in files_skipped.
//   - Unsupported files (.yaml, .sh, .tf, .sql, .proto) are counted accurately
//     and force find_symbol truth.level="derived" with truth.omissions disclosure.
func TestOracle1DiscoveryAndUnsupportedAccounting(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	oversizeGo := "package big\n\n// " + strings.Repeat("x", (1<<20)+128) + "\nfunc TooBig() {}\n"
	repo := NewGitRepo(t, map[string]string{
		".gitignore":         "ignored/\n",
		"go.mod":             "module example.com/oracle1\n\ngo 1.24\n",
		"main.go":            "package main\n\nfunc MainEntry() {}\n",
		"src/build/keep.go":  "package build\n\nfunc KeepBuildHelper() {}\n",
		"build/drop.go":      "package drop\n\nfunc DroppedArtifact() {}\n",
		"pkg/oversize.go":    oversizeGo,
		"web/esm.mts":        "export function esmHelper(x: number): number { return x + 1; }\n",
		"web/cjs.cts":        "export function cjsHelper(x: number): number { return x + 2; }\n",
		"deploy/config.yaml": "service: oracle\n",
		"scripts/run.sh":     "#!/usr/bin/env sh\necho ok\n",
		"infra/main.tf":      "terraform {}\n",
		"db/schema.sql":      "CREATE TABLE t(id INT);\n",
		"api/v1.proto":       "syntax = \"proto3\";\n",
	})
	repo.WriteFile(t, "ignored/tracked_ignored.go", "package ignored\n\nfunc TrackedButIgnored() {}\n")
	if _, gitErr := RunGitCmd(repo.Root, "add", "-f", "ignored/tracked_ignored.go"); gitErr != nil {
		t.Fatalf("git add -f ignored/tracked_ignored.go: %v", gitErr)
	}
	if _, gitErr := RunGitCmd(repo.Root, "commit", "-m", "track gitignored fixture"); gitErr != nil {
		t.Fatalf("git commit tracked ignored fixture: %v", gitErr)
	}

	want, err := ComputeExpectedDiscovery(repo.Root)
	if err != nil {
		t.Fatalf("ComputeExpectedDiscovery: %v", err)
	}
	idx := RunIndexJSON(t, bin, eshuHome, repo.Root)
	db := OpenGraphDB(t, eshuHome, repo.Root)

	mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})
	AssertDiscoveryParity(t, want, idx, db, mcp)

	// Explicitly verify key Oracle 1 invariants.
	extractors := db.QueryFileExtractors(t)
	for _, mustKeep := range []string{"src/build/keep.go", "web/esm.mts", "web/cjs.cts"} {
		if _, ok := extractors[mustKeep]; !ok {
			t.Errorf("expected %q to be indexed, indexed files=%v", mustKeep, extractors)
		}
	}
	for _, mustDrop := range []string{"build/drop.go", "pkg/oversize.go", "ignored/tracked_ignored.go"} {
		if _, ok := extractors[mustDrop]; ok {
			t.Errorf("expected %q to be excluded from indexed files", mustDrop)
		}
	}

	// Unsupported extensions + skipped >1 MiB file must fail-close find_symbol truth.
	findRes := mcp.MustCallTool("find_symbol", map[string]any{"symbol": "MainEntry"})
	if level := StrField(findRes.Truth, "level"); level != "derived" {
		t.Errorf("find_symbol(MainEntry) with unsupported/skipped files truth.level = %q, want derived (truth=%+v)", level, findRes.Truth)
	}
	omissions, _ := findRes.Truth["omissions"].([]any)
	if len(omissions) == 0 {
		t.Errorf("find_symbol(MainEntry) missing truth.omissions for unsupported/skipped files: %+v", findRes.Truth)
	}
	omissionStr := fmt.Sprint(omissions)
	if !strings.Contains(omissionStr, "unsupported_files") {
		t.Errorf("truth.omissions = %s, want unsupported_files disclosure", omissionStr)
	}
}

// TestOracle2GoDeclarationParityAndMultiModule verifies Oracle 2 on a nested
// multi-module Go repository: 100% of go/ast functions, methods (value and
// pointer receivers, generic receivers), structs, interfaces, and named types
// match SQLite nodes and MCP find_symbol.
func TestOracle2GoDeclarationParityAndMultiModule(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	repo := NewGitRepo(t, map[string]string{
		"go.mod": "module example.com/rootmod\n\ngo 1.24\n",
		"root.go": `package rootmod

type Runner interface {
	Run() error
}

type Counter struct {
	n int
}

type AliasID string

func NewCounter() *Counter { return &Counter{} }

func (c *Counter) Inc() int {
	c.n++
	return c.n
}

func (c Counter) Value() int { return c.n }
`,
		"submod/go.mod": "module example.com/rootmod/submod\n\ngo 1.24\n",
		"submod/box.go": `package submod

type Box[T any] struct {
	Item T
}

func (b *Box[T]) Get() T { return b.Item }

func HelperSubmod() string { return "sub" }
`,
	})

	RunIndexJSON(t, bin, eshuHome, repo.Root)
	db := OpenGraphDB(t, eshuHome, repo.Root)
	mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})
	AssertGoDeclarationParity(t, repo.Root, []string{"root.go", "submod/box.go"}, db, mcp, 0)
}

// TestOracle2JSTSObjectLiteralMethodsCGO verifies Oracle 2 JS/TS object-literal
// method extraction under CGO tree-sitter mode (skips cleanly under CGO_ENABLED=0
// where the lexical fallback is used).
func TestOracle2JSTSObjectLiteralMethodsCGO(t *testing.T) {
	t.Parallel()
	if !CGOEnabled() {
		t.Skip("CGO tree-sitter extractor required for JS/TS object-literal method parity")
	}
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	repo := NewGitRepo(t, map[string]string{
		"src/handlers.ts": `export const apiHandlers = {
  fetchUser(id: string) {
    return formatUser(id);
  },
  async saveUser(id: string) {
    return this.fetchUser(id);
  },
  "Program:exit"(id: string) {
    return formatUser(id);
  },
  ["on:save"](id: string) {
    return formatUser(id);
  },
};

export class RuleFactory {
  create() {
    return {
      onDone(id: string) {
        return formatUser(id);
      },
    };
  }
}

export function formatUser(id: string): string {
  return "user:" + id;
}
`,
		"src/legacy.js": `export const legacyService = {
  computeTotal(items) {
    return items.length;
  },
  "reset:total"(items) {
    return items.length;
  },
};
`,
	})

	RunIndexJSON(t, bin, eshuHome, repo.Root)
	db := OpenGraphDB(t, eshuHome, repo.Root)
	extractors := db.QueryFileExtractors(t)
	if extractors["src/handlers.ts"] != "tree_sitter" || extractors["src/legacy.js"] != "tree_sitter" {
		t.Fatalf("expected tree_sitter extractor under CGO, got %v", extractors)
	}

	mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})
	for _, want := range []struct {
		name string
		path string
		line int
		kind string
	}{
		{name: "fetchUser", path: "src/handlers.ts", line: 2, kind: "function"},
		{name: "saveUser", path: "src/handlers.ts", line: 5, kind: "function"},
		{name: "Program:exit", path: "src/handlers.ts", line: 8, kind: "function"},
		{name: "on:save", path: "src/handlers.ts", line: 11, kind: "function"},
		{name: "create", path: "src/handlers.ts", line: 17, kind: "method"},
		{name: "onDone", path: "src/handlers.ts", line: 19, kind: "function"},
		{name: "computeTotal", path: "src/legacy.js", line: 2, kind: "function"},
		{name: "reset:total", path: "src/legacy.js", line: 5, kind: "function"},
	} {
		res := mcp.MustCallTool("find_symbol", map[string]any{"symbol": want.name})
		found := false
		for _, it := range Items(t, res.Data, "items") {
			if StrField(it, "path") == want.path && IntField(t, it, "start_line") == want.line && StrField(it, "kind") == want.kind {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("find_symbol(%q) missing %s at %s:%d; got items=%+v", want.name, want.kind, want.path, want.line, res.Data["items"])
		}
	}
}
