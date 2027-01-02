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

// TestJSTSMethodNestedObjectLiteralAndQuoteEdgeCases proves Review #5:
// object-literal methods nested inside a class method emit kind="function" with
// receiver="", quoted and computed-string class/object method names strip only
// a single matching outer quote pair, dynamic computed names stay intact, and
// empty-quoted method bodies still emit their nested call edges.
func TestJSTSMethodNestedObjectLiteralAndQuoteEdgeCases(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()

	src := strings.Join([]string{
		"function helper(x) { return x; }",
		"function emptyQuotedCallee() { return 1; }",
		"function topEmptyCallee() { return 2; }",
		"",
		"class PluginHost {",
		`  "class:quoted"() { return helper(10); }`,
		`  ["class:computed"]() { return helper(11); }`,
		"  buildRule() {",
		"    return {",
		`      "Program:exit"(node) { return helper(node); },`,
		"      onDone() { return helper(null); },",
		`      ["Computed:exit"](node) { return helper(node); },`,
		`      "'inner'"() { return helper(1); },`,
		`      "don't'"() { return helper(2); },`,
		"      [Symbol.iterator]() { return helper(3); },",
		`      ""() { return emptyQuotedCallee(); },`,
		"    };",
		"  }",
		"}",
		"",
		"const topObj = {",
		`  ""() { return topEmptyCallee(); },`,
		"};",
	}, "\n") + "\n"

	writeTestFile(t, repoDir, "src/nested.js", src)

	store, err := Open(ctx, filepath.Join(t.TempDir(), "jsts-nested-obj.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	if _, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir}); err != nil {
		t.Fatalf("IndexWorktree: %v", err)
	}

	wid := testWorktreeID(store)
	loadNode := func(name string) (uid, kind, receiver string, ok bool) {
		err := store.reader.QueryRowContext(
			ctx,
			`SELECT uid, kind, receiver FROM nodes WHERE worktree_id = ? AND path = 'src/nested.js' AND name = ?`,
			wid, name,
		).Scan(&uid, &kind, &receiver)
		return uid, kind, receiver, err == nil
	}

	// Object-literal methods nested inside PluginHost.buildRule must be functions with receiver="".
	for _, wantName := range []string{
		"Program:exit",
		"onDone",
		"Computed:exit",
		"'inner'",
		"don't'",
		"[Symbol.iterator]",
	} {
		_, kind, recv, ok := loadNode(wantName)
		if !ok {
			t.Errorf("missing nested object-literal function node %q", wantName)
			continue
		}
		if kind != "function" || recv != "" {
			t.Errorf("nested object-literal node %q = (kind=%q, receiver=%q), want (function, \"\")", wantName, kind, recv)
		}
	}

	// Quoted & computed-string class methods must remain kind="method", receiver="PluginHost".
	for _, wantName := range []string{"class:quoted", "class:computed", "buildRule"} {
		_, kind, recv, ok := loadNode(wantName)
		if !ok {
			t.Errorf("missing class method node %q", wantName)
			continue
		}
		if kind != "method" || recv != "PluginHost" {
			t.Errorf("class method %q = (kind=%q, receiver=%q), want (method, PluginHost)", wantName, kind, recv)
		}
	}

	// Empty-quoted methods must NOT create empty-named nodes, yet their nested calls must be preserved.
	var emptyNodes int
	if err := store.reader.QueryRowContext(
		ctx, `SELECT COUNT(*) FROM nodes WHERE worktree_id = ? AND name = ''`, wid,
	).Scan(&emptyNodes); err != nil {
		t.Fatalf("count empty-named nodes: %v", err)
	}
	if emptyNodes != 0 {
		t.Errorf("found %d empty-named nodes, want 0", emptyNodes)
	}

	for _, want := range []struct{ srcUID, dstUID string }{
		{"src/nested.js:method:PluginHost.buildRule", "src/nested.js:function:emptyQuotedCallee"},
		{"file:src/nested.js", "src/nested.js:function:topEmptyCallee"},
	} {
		var calls int
		if err := store.reader.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM edges
			 WHERE worktree_id = ? AND source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			wid, want.srcUID, want.dstUID, EdgeKindCalls,
		).Scan(&calls); err != nil {
			t.Fatalf("count call edge %s -> %s: %v", want.srcUID, want.dstUID, err)
		}
		if calls != 1 {
			t.Errorf("CALLS edge %s -> %s = %d, want 1", want.srcUID, want.dstUID, calls)
		}
	}
}
