// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

func testRegionBlockerRows(t *testing.T, s *Store, relPath string) []string {
	t.Helper()
	rows, err := s.reader.QueryContext(context.Background(), `
		SELECT blocker_kind || '|' || line || '|' || detail FROM exactness_blockers
		WHERE worktree_id = ? AND path = ? ORDER BY line, detail`, testWorktreeID(s), relPath)
	if err != nil {
		t.Fatalf("query exactness_blockers: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan exactness_blockers: %v", err)
		}
		out = append(out, v)
	}
	return out
}

// requireCoverage asserts the skipped_file_blockers meta row discloses
// exactly wantPaths (detail prefixes in wantDetail) while skipped_files and
// FilesSkipped stay zero, because partially analyzed files are indexed.
func requireCoverage(t *testing.T, s *Store, stats IndexStats, wantDetail map[string]string) {
	t.Helper()
	ctx := context.Background()
	if stats.FilesSkipped != 0 {
		t.Fatalf("FilesSkipped = %d, want 0 (partial files stay indexed)", stats.FilesSkipped)
	}
	if got := requireMetaRaw(t, ctx, s, skippedFilesMetaKey(stats.WorktreeID)); got != "[]" {
		t.Fatalf("skipped_files = %s, want []", got)
	}
	blockers, err := testLoadSkippedFileBlockers(ctx, s, stats.WorktreeID)
	if err != nil {
		t.Fatalf("load skipped_file_blockers: %v", err)
	}
	if len(blockers) != len(wantDetail) {
		t.Fatalf("skipped_file_blockers = %+v, want paths %v", blockers, wantDetail)
	}
	for _, b := range blockers {
		prefix, ok := wantDetail[b.Path]
		if !ok || b.BlockerKind != exactdeadcode.BlockerSkippedSourceFile || !strings.HasPrefix(b.Detail, prefix) {
			t.Fatalf("blocker %+v, want kind %s detail prefix %q", b, exactdeadcode.BlockerSkippedSourceFile, prefix)
		}
	}
}

// TestAstroPartialCoverageLifecycle proves unanalyzable regions are
// disclosed on the creating pass, survive a 0-change pass, and are retracted
// when the file is fixed or deleted.
func TestAstroPartialCoverageLifecycle(t *testing.T) {
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"ok.ts":        "export function ok() { return 1; }\n",
		"Broken.astro": "---\nimport x from './x';\nfunction lost() {}\n<div/>\n",
	})
	store := openTransparencyStore(t, "astro-cov.sqlite")

	stats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	if stats.FilesIndexed != 2 {
		t.Fatalf("FilesIndexed = %d, want 2", stats.FilesIndexed)
	}
	want := map[string]string{"Broken.astro": "astro unclosed_frontmatter at line 1: "}
	requireCoverage(t, store, stats, want)
	rows := testRegionBlockerRows(t, store, "Broken.astro")
	if len(rows) != 1 || !strings.HasPrefix(rows[0], exactdeadcode.BlockerSkippedSourceFile+"|1|astro unclosed_frontmatter") {
		t.Fatalf("exactness_blockers rows = %q", rows)
	}
	// The component itself is still discoverable; the unparsed frontmatter
	// declaration is not.
	requireSingleSymbol(t, store, "Broken", "Broken.astro", "component", 1, 4)
	if syms, _ := testFindSymbols(context.Background(), store, "lost", ""); len(syms) != 0 {
		t.Fatalf("symbol in unclosed frontmatter must not be indexed: %+v", syms)
	}

	// 0-change pass: the unchanged file is not re-parsed, the disclosure stays.
	stats = mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	if stats.FilesUnchanged != 2 || stats.FilesIndexed != 0 {
		t.Fatalf("0-change pass unchanged=%d indexed=%d, want 2/0", stats.FilesUnchanged, stats.FilesIndexed)
	}
	requireCoverage(t, store, stats, want)

	// Fix it: the disclosure is retracted in the same pass.
	writeTestFile(t, repoDir, "Broken.astro", "---\nfunction lost() {}\n---\n<div/>\n")
	stats = mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireCoverage(t, store, stats, map[string]string{})
	requireSingleSymbol(t, store, "lost", "Broken.astro", "function", 2, 2)

	// Break it with an unsupported script language, then delete it.
	writeTestFile(t, repoDir, "Broken.astro", "<p/>\n<script lang=\"coffee\">square = (x) -> x * x</script>\n")
	stats = mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireCoverage(t, store, stats, map[string]string{"Broken.astro": "astro unsupported_script_language at line 2: "})
	if err := os.Remove(filepath.Join(repoDir, "Broken.astro")); err != nil {
		t.Fatalf("remove Broken.astro: %v", err)
	}
	stats = mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireCoverage(t, store, stats, map[string]string{})
	if rows := testRegionBlockerRows(t, store, "Broken.astro"); len(rows) != 0 {
		t.Fatalf("exactness_blockers must cascade on delete: %q", rows)
	}
}

// TestAstroPartialCoverageDiagnosticsAndCapSkips keeps one meta entry per
// partial file (earliest region wins) next to an ordinary size-cap skip.
func TestAstroPartialCoverageDiagnosticsAndCapSkips(t *testing.T) {
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"Multi.astro":   "<script type=\"text/x-template\">{{a}}</script>\n<script>\nfunction open() {}\n",
		"Malform.astro": "<div/>\n<script type=\"module\"\nfunction f() {}\n",
		"Data.astro":    "<script type=\"application/ld+json\">{\"a\":1}</script>\n<script src=\"/v.js\"></script>\n",
		"big.ts":        "// " + strings.Repeat("x", 600) + "\n",
	})
	store := openTransparencyStore(t, "astro-cov-multi.sqlite")
	stats, err := store.IndexWorktree(context.Background(), IndexOptions{WorktreeRoot: repoDir, MaxFileBytes: 512})
	if err != nil {
		t.Fatalf("IndexWorktree: %v", err)
	}
	if stats.FilesSkipped != 1 || stats.FilesIndexed != 3 {
		t.Fatalf("skipped=%d indexed=%d, want 1/3", stats.FilesSkipped, stats.FilesIndexed)
	}
	blockers, err := testLoadSkippedFileBlockers(context.Background(), store, stats.WorktreeID)
	if err != nil || len(blockers) != 3 {
		t.Fatalf("skipped_file_blockers = %+v err=%v, want big.ts + 2 astro files", blockers, err)
	}
	wantPrefix := map[string]string{
		"Malform.astro": "astro malformed_tag at line 2: ",
		"Multi.astro":   "astro unsupported_script_language at line 1: ",
		"big.ts":        "exceeds max_file_bytes",
	}
	for _, b := range blockers {
		if !strings.HasPrefix(b.Detail, wantPrefix[b.Path]) {
			t.Fatalf("blocker %+v, want detail prefix %q", b, wantPrefix[b.Path])
		}
	}
	if rows := testRegionBlockerRows(t, store, "Multi.astro"); len(rows) != 2 {
		t.Fatalf("Multi.astro exactness_blockers = %q, want 2 regions", rows)
	}
}

// TestAstroPartialCoverageMultiBatch proves the multi-batch finalize folds
// region blockers written by every batch.
func TestAstroPartialCoverageMultiBatch(t *testing.T) {
	prev := parseBatchSize
	parseBatchSize = 2
	t.Cleanup(func() { parseBatchSize = prev })

	repoDir := t.TempDir()
	for i := 1; i <= 4; i++ {
		writeTestFile(t, repoDir, fmt.Sprintf("f%d.ts", i), fmt.Sprintf("export function f%d() {}\n", i))
	}
	writeTestFile(t, repoDir, "a/Bad.astro", "---\nconst a = 1;\n")
	writeTestFile(t, repoDir, "z/Bad.astro", "<script>\nlet b = 2;\n")
	store := openTransparencyStore(t, "astro-cov-batch.sqlite")
	stats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	if stats.FilesIndexed != 6 {
		t.Fatalf("FilesIndexed = %d, want 6", stats.FilesIndexed)
	}
	requireCoverage(t, store, stats, map[string]string{
		"a/Bad.astro": "astro unclosed_frontmatter at line 1: ",
		"z/Bad.astro": "astro unclosed_script at line 1: ",
	})
}
