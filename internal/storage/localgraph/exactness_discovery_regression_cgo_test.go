// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build cgo

package localgraph

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestJSTSObjectLiteralMethodDefinitionExtraction proves BUG-6:
// object-literal shorthand methods (receiver == "") strip surrounding string
// quotes from string-literal property keys and emit kind="function", while
// class methods (receiver != "") retain kind="method".
func TestJSTSObjectLiteralMethodDefinitionExtraction(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()

	jsSrc := strings.Join([]string{
		"function helper(x) { return x; }",
		"",
		"const eslintRule = {",
		"  create(context) {",
		"    return {",
		`      "Program:exit"(node) { return helper(node); },`,
		`      'Identifier:enter'(node) { return helper(node); },`,
		"      onDone() { return helper(null); },",
		"    };",
		"  },",
		"};",
		"",
		"class Widget {",
		"  render() { return helper(1); }",
		"  _hidden() { return 0; }",
		"}",
	}, "\n") + "\n"

	tsSrc := strings.Join([]string{
		"function tsHelper(x: unknown): unknown { return x; }",
		"",
		"export const tsPlugin = {",
		`  "CallExpression:exit"(node: unknown) { return tsHelper(node); },`,
		"  setup() { return tsHelper(null); },",
		"};",
		"",
		"export class TsService {",
		"  execute(): void { tsHelper(1); }",
		"  private secret(): void {}",
		"}",
	}, "\n") + "\n"

	writeTestFile(t, repoDir, "src/plugin.js", jsSrc)
	writeTestFile(t, repoDir, "src/plugin.ts", tsSrc)

	store, err := Open(ctx, filepath.Join(t.TempDir(), "jsts-objmethod.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	if _, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir}); err != nil {
		t.Fatalf("IndexWorktree: %v", err)
	}

	wid := testWorktreeID(store)
	type nodeRow struct {
		uid, name, kind, receiver string
		exported                  int
	}
	loadNode := func(path, name string) (nodeRow, bool) {
		var r nodeRow
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT uid, name, kind, receiver, exported FROM nodes WHERE worktree_id = ? AND path = ? AND name = ?`,
			wid, path, name,
		).Scan(&r.uid, &r.name, &r.kind, &r.receiver, &r.exported)
		if err != nil {
			return nodeRow{}, false
		}
		return r, true
	}

	// Object-literal methods must be kind="function", receiver="", with quotes stripped.
	for _, tc := range []struct {
		path, name string
	}{
		{"src/plugin.js", "create"},
		{"src/plugin.js", "Program:exit"},
		{"src/plugin.js", "Identifier:enter"},
		{"src/plugin.js", "onDone"},
		{"src/plugin.ts", "CallExpression:exit"},
		{"src/plugin.ts", "setup"},
	} {
		n, ok := loadNode(tc.path, tc.name)
		if !ok {
			t.Errorf("missing node %s in %s", tc.name, tc.path)
			continue
		}
		if n.kind != "function" || n.receiver != "" {
			t.Errorf("node %s in %s = (kind=%q, receiver=%q), want (kind=\"function\", receiver=\"\")", tc.name, tc.path, n.kind, n.receiver)
		}
	}

	// Quoted names must NOT remain in nodes.
	for _, quoted := range []string{`"Program:exit"`, `'Identifier:enter'`, `"CallExpression:exit"`} {
		var count int
		if err := store.reader.QueryRowContext(
			ctx, `SELECT COUNT(*) FROM nodes WHERE worktree_id = ? AND name = ?`, wid, quoted,
		).Scan(&count); err != nil {
			t.Fatalf("count quoted node %s: %v", quoted, err)
		}
		if count != 0 {
			t.Errorf("found %d nodes with unstripped quotes %s, want 0", count, quoted)
		}
	}

	// Class methods must retain kind="method" and their class receiver.
	for _, tc := range []struct {
		path, name, receiver string
		wantExported         int
	}{
		{"src/plugin.js", "render", "Widget", 1},
		{"src/plugin.js", "_hidden", "Widget", 0},
		{"src/plugin.ts", "execute", "TsService", 1},
		{"src/plugin.ts", "secret", "TsService", 0},
	} {
		n, ok := loadNode(tc.path, tc.name)
		if !ok {
			t.Errorf("missing class method %s in %s", tc.name, tc.path)
			continue
		}
		if n.kind != "method" || n.receiver != tc.receiver || n.exported != tc.wantExported {
			t.Errorf("class method %s in %s = (kind=%q, receiver=%q, exported=%d), want (method, %q, %d)",
				tc.name, tc.path, n.kind, n.receiver, n.exported, tc.receiver, tc.wantExported)
		}
	}

	// Calls from quoted object-literal method body must resolve cleanly to helper.
	var callCount int
	if err := store.reader.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM edges
		 WHERE worktree_id = ? AND source_uid = 'src/plugin.js:function:Program:exit'
		   AND target_uid = 'src/plugin.js:function:helper' AND edge_kind = ?`,
		wid, EdgeKindCalls,
	).Scan(&callCount); err != nil {
		t.Fatalf("query Program:exit -> helper edge: %v", err)
	}
	if callCount != 1 {
		t.Errorf("CALLS edge Program:exit -> helper = %d, want 1", callCount)
	}
}

// TestMTSCTSUsesTreeSitterUnderCGO verifies .mts/.cts/.d.mts/.d.cts files use
// the tree-sitter extractor when CGO is enabled.
func TestMTSCTSUsesTreeSitterUnderCGO(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()

	writeTestFile(t, repoDir, "src/mod.mts", "export function mtsFn(): number { return 1; }\n")
	writeTestFile(t, repoDir, "src/mod.cts", "export function ctsFn(): number { return 2; }\n")
	writeTestFile(t, repoDir, "src/types.d.mts", "export interface DeclMts { ok: boolean; }\n")
	writeTestFile(t, repoDir, "src/types.d.cts", "export interface DeclCts { ok: boolean; }\n")

	store, err := Open(ctx, filepath.Join(t.TempDir(), "mtscts-cgo.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	if _, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir}); err != nil {
		t.Fatalf("IndexWorktree: %v", err)
	}

	wid := testWorktreeID(store)
	for _, relPath := range []string{"src/mod.mts", "src/mod.cts", "src/types.d.mts", "src/types.d.cts"} {
		var lang, extractor string
		if err := store.reader.QueryRowContext(
			ctx, `SELECT language, extractor FROM files WHERE worktree_id = ? AND path = ?`, wid, relPath,
		).Scan(&lang, &extractor); err != nil {
			t.Fatalf("missing indexed file %q: %v", relPath, err)
		}
		if lang != "typescript" || extractor != ExtractorTreeSitter {
			t.Errorf("files[%s] = (%q, %q), want (typescript, %q)", relPath, lang, extractor, ExtractorTreeSitter)
		}
	}
}
