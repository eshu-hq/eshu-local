// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"reflect"
	"testing"
)

// astroReproducerFiles is the exact three-file reproducer from
// eshu-hq/eshu#13440.
var astroReproducerFiles = map[string]string{
	"text.ts": "export function normalize(s: string) { return s.trim(); }\n",
	"Badge.astro": `---
import { normalize } from './text';
function caption(s: string) { return normalize(s); }
---
<button id="badge">{caption("New")}</button>
<script>
  function hideBadge() { document.querySelector('#badge')?.setAttribute('hidden', ''); }
  document.querySelector('#badge')?.addEventListener('click', hideBadge);
</script>
`,
	"index.astro": `---
import Badge from './Badge.astro';
---
<Badge />
`,
}

type testEdge struct {
	SourceUID string
	TargetUID string
	EdgeKind  string
	Method    string
	Line      int
}

func testEdgesFrom(t *testing.T, s *Store, sourceUID string) []testEdge {
	t.Helper()
	rows, err := s.reader.QueryContext(context.Background(), `
		SELECT source_uid, target_uid, edge_kind, resolution_method, line
		FROM edges WHERE worktree_id = ? AND source_uid = ?
		ORDER BY edge_kind, target_uid, line`, testWorktreeID(s), sourceUID)
	if err != nil {
		t.Fatalf("query edges from %q: %v", sourceUID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []testEdge
	for rows.Next() {
		var e testEdge
		if err := rows.Scan(&e.SourceUID, &e.TargetUID, &e.EdgeKind, &e.Method, &e.Line); err != nil {
			t.Fatalf("scan edge: %v", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate edges: %v", err)
	}
	return out
}

func requireEdge(t *testing.T, s *Store, want testEdge) {
	t.Helper()
	for _, e := range testEdgesFrom(t, s, want.SourceUID) {
		if e == want {
			return
		}
	}
	t.Fatalf("missing edge %+v; edges from source: %+v", want, testEdgesFrom(t, s, want.SourceUID))
}

func requireNoEdgeTo(t *testing.T, s *Store, sourceUID, targetUID string) {
	t.Helper()
	for _, e := range testEdgesFrom(t, s, sourceUID) {
		if e.TargetUID == targetUID {
			t.Fatalf("unexpected edge %+v", e)
		}
	}
}

func requireSingleSymbol(t *testing.T, s *Store, name, wantPath, wantKind string, wantStart, wantEnd int) testSymbol {
	t.Helper()
	syms, err := testFindSymbols(context.Background(), s, name, "")
	if err != nil {
		t.Fatalf("testFindSymbols(%q): %v", name, err)
	}
	if len(syms) != 1 {
		t.Fatalf("find %q = %+v, want exactly one symbol", name, syms)
	}
	got := syms[0]
	if got.Path != wantPath || got.Kind != wantKind || got.StartLine != wantStart || got.EndLine != wantEnd {
		t.Fatalf("find %q = path %q kind %q lines %d-%d, want %q %q %d-%d",
			name, got.Path, got.Kind, got.StartLine, got.EndLine, wantPath, wantKind, wantStart, wantEnd)
	}
	return got
}

// TestAstroReproducerIndexesComponentsScriptsAndCalls pins acceptance
// criteria 1-3 of #13440 under the active build mode (tree_sitter under CGO,
// lexical under CGO_ENABLED=0).
func TestAstroReproducerIndexesComponentsScriptsAndCalls(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, astroReproducerFiles)

	store := openTransparencyStore(t, "astro-repro.sqlite")
	stats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	if stats.FilesScanned != 3 || stats.FilesIndexed != 3 || stats.FilesSkipped != 0 || stats.UnsupportedFiles != 0 {
		t.Fatalf("stats scanned=%d indexed=%d skipped=%d unsupported=%d, want 3/3/0/0",
			stats.FilesScanned, stats.FilesIndexed, stats.FilesSkipped, stats.UnsupportedFiles)
	}
	blockers, err := testLoadSkippedFileBlockers(ctx, store, stats.WorktreeID)
	if err != nil || !reflect.DeepEqual(blockers, []SkippedFileBlocker{}) {
		t.Fatalf("skipped_file_blockers = %+v err=%v, want []", blockers, err)
	}

	wantExtractor := nonGoExtractorForLanguage("astro")
	requireSingleSymbol(t, store, "normalize", "text.ts", "function", 1, 1)
	badge := requireSingleSymbol(t, store, "Badge", "Badge.astro", "component", 1, 9)
	index := requireSingleSymbol(t, store, "index", "index.astro", "component", 1, 4)
	caption := requireSingleSymbol(t, store, "caption", "Badge.astro", "function", 3, 3)
	hide := requireSingleSymbol(t, store, "hideBadge", "Badge.astro", "function", 7, 7)
	for _, sym := range []testSymbol{badge, index, caption, hide} {
		if sym.Language != "astro" || sym.Extractor != wantExtractor {
			t.Fatalf("%s language=%q extractor=%q, want astro/%s", sym.Name, sym.Language, sym.Extractor, wantExtractor)
		}
	}
	if !badge.Exported {
		t.Fatalf("component Badge must be exported (importable): %+v", badge)
	}

	requireEdge(t, store, testEdge{index.UID, badge.UID, EdgeKindCalls, ResolutionImportBinding, 4})
	requireEdge(t, store, testEdge{badge.UID, caption.UID, EdgeKindCalls, ResolutionSameFile, 5})
	requireEdge(t, store, testEdge{caption.UID, "text.ts:function:normalize", EdgeKindCalls, ResolutionImportBinding, 3})
	requireEdge(t, store, testEdge{badge.UID, hide.UID, EdgeKindReferences, ResolutionSameFile, 8})

	callers, err := testGetCallers(ctx, store, "text.ts:function:normalize", 3)
	if err != nil {
		t.Fatalf("testGetCallers(normalize): %v", err)
	}
	gotCallers := map[string]int{}
	for _, h := range callers {
		gotCallers[h.Symbol.Name] = h.Depth
	}
	if gotCallers["caption"] != 1 || gotCallers["Badge"] != 2 || gotCallers["index"] != 3 {
		t.Fatalf("callers of normalize = %+v, want caption@1 Badge@2 index@3", gotCallers)
	}
}
