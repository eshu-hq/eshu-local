// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build cgo

package localgraph

import "testing"

// TestAstroTreeSitterExtractorAndSyntaxErrors pins that CGO builds parse
// .astro code regions with tree-sitter and disclose regions tree-sitter
// cannot parse. The lexical path cannot detect syntax errors.
func TestAstroTreeSitterExtractorAndSyntaxErrors(t *testing.T) {
	if got := nonGoExtractorForLanguage("astro"); got != ExtractorTreeSitter {
		t.Fatalf("nonGoExtractorForLanguage(astro) = %q, want tree_sitter", got)
	}
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"Fm.astro":     "---\nfunction good() {}\nconst x = ;\n---\n<p/>\n",
		"Script.astro": "<p/>\n<script>\n  function ok() {}\n  if (\n</script>\n",
		"Clean.astro":  "---\nconst y = 1;\n---\n<p>{y}</p>\n",
	})
	store := openTransparencyStore(t, "astro-syntax.sqlite")
	stats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireCoverage(t, store, stats, map[string]string{
		"Fm.astro":     "astro syntax_error at line 3: frontmatter region",
		"Script.astro": "astro syntax_error at line ",
	})
	requireSingleSymbol(t, store, "good", "Fm.astro", "function", 2, 2)
	requireSingleSymbol(t, store, "ok", "Script.astro", "function", 3, 3)
}
