// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph/astro"
)

const astroLineFixture = `---
// a comment holding --- must not close the fence
const sep = "---";
const md = ` + "`" + `
---
` + "`" + `;
import Card from './Card.astro';
export interface Props { title: string }
const { title } = Astro.props;
---
<style>
  .x { color: red; } function notJS() {}
</style>
<button class="b">{shout(title)}</button>
<Card />
<script>
  function first() { return 1; }
</script>
<script is:inline>
  function second() { first(); }
</script>
`

// TestAstroLineAccuracyAndRegionRules pins 1-based lines for frontmatter,
// template expressions, and multiple <script> blocks, and that <style> and
// lowercase HTML elements are never treated as code or components.
func TestAstroLineAccuracyAndRegionRules(t *testing.T) {
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"Page.astro": astroLineFixture,
		"Card.astro": "<div class=\"card\"><slot /></div>\n",
		"shout.ts":   "export function shout(s: string) { return s.toUpperCase(); }\n",
	})
	store := openTransparencyStore(t, "astro-lines.sqlite")
	stats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	if stats.FilesIndexed != 3 || stats.FilesSkipped != 0 {
		t.Fatalf("stats indexed=%d skipped=%d, want 3/0", stats.FilesIndexed, stats.FilesSkipped)
	}
	blockers, err := testLoadSkippedFileBlockers(context.Background(), store, stats.WorktreeID)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("skipped_file_blockers = %+v err=%v, want none for a valid component", blockers, err)
	}
	requireSingleSymbol(t, store, "Props", "Page.astro", "interface", 8, 8)
	requireSingleSymbol(t, store, "first", "Page.astro", "function", 17, 17)
	second := requireSingleSymbol(t, store, "second", "Page.astro", "function", 20, 20)
	page := requireSingleSymbol(t, store, "Page", "Page.astro", "component", 1, 21)
	card := requireSingleSymbol(t, store, "Card", "Card.astro", "component", 1, 1)
	for _, absent := range []string{"notJS", "button", "sep---"} {
		if syms, _ := testFindSymbols(context.Background(), store, absent, ""); len(syms) != 0 {
			t.Fatalf("symbol %q must not be indexed: %+v", absent, syms)
		}
	}
	requireEdge(t, store, testEdge{page.UID, "shout.ts:function:shout", EdgeKindCalls, ResolutionRepoUniqueName, 14})
	requireEdge(t, store, testEdge{page.UID, card.UID, EdgeKindCalls, ResolutionImportBinding, 15})
	// Frontmatter and client scripts share one file scope for heuristic
	// resolution (documented in the astro package README).
	requireEdge(t, store, testEdge{second.UID, "Page.astro:function:first", EdgeKindCalls, ResolutionSameFile, 20})
}

// TestAstroExtractionMatchesMaskedTypeScript proves line mapping by
// construction: declarations extracted from an .astro file equal those of
// its masked code buffer extracted as a plain .ts file.
func TestAstroExtractionMatchesMaskedTypeScript(t *testing.T) {
	src := []byte(astroLineFixture)
	extractor := nonGoExtractorForLanguage("astro")
	got := extractFileContent("Page.astro", "h", "astro", extractor, src)
	masked := astro.Parse(src).CodeSource(src)
	want := extractFileContent("Page.ts", "h", "typescript", nonGoExtractorForLanguage("typescript"), masked)
	type decl struct {
		Name, Kind  string
		Start, Stop int
	}
	collect := func(nodes []extractedNode) []decl {
		var out []decl
		for _, n := range nodes {
			if n.Kind != astroComponentKind {
				out = append(out, decl{n.Name, n.Kind, n.StartLine, n.EndLine})
			}
		}
		return out
	}
	if g, w := collect(got.Nodes), collect(want.Nodes); !reflect.DeepEqual(g, w) || len(g) == 0 {
		t.Fatalf("astro decls = %+v, masked .ts decls = %+v", g, w)
	}
}

// TestAstroIncrementalAliasEditAndDelete covers aliased component imports
// across edits of only the callee, edits of an imported .ts helper, deletion
// cleanup, and re-adding, with cold-index equivalence at every step.
func TestAstroIncrementalAliasEditAndDelete(t *testing.T) {
	repoDir := t.TempDir()
	files := map[string]string{}
	for k, v := range astroReproducerFiles {
		files[k] = v
	}
	files["index.astro"] = "---\nimport Foo from './Badge.astro';\n---\n<Foo />\n<Foo>child</Foo>\n"
	writeTestFiles(t, repoDir, files)
	store := openTransparencyStore(t, "astro-incr.sqlite")
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})

	const indexUID, badgeUID = "index.astro:component:index", "Badge.astro:component:Badge"
	requireEdge(t, store, testEdge{indexUID, badgeUID, EdgeKindCalls, ResolutionImportBinding, 4})
	requireEdge(t, store, testEdge{indexUID, badgeUID, EdgeKindCalls, ResolutionImportBinding, 5})

	// Edit only Badge.astro: caption moves down two lines and gains a sibling.
	edited := "---\nimport { normalize } from './text';\n\n\nfunction caption(s: string) { return normalize(s); }\nfunction extra() {}\n---\n<p>{caption(\"x\")}</p>\n"
	writeTestFile(t, repoDir, "Badge.astro", edited)
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireSingleSymbol(t, store, "caption", "Badge.astro", "function", 5, 5)
	if syms, _ := testFindSymbols(context.Background(), store, "hideBadge", ""); len(syms) != 0 {
		t.Fatalf("hideBadge must be retracted after edit: %+v", syms)
	}
	requireEdge(t, store, testEdge{indexUID, badgeUID, EdgeKindCalls, ResolutionImportBinding, 4})
	assertEquivalenceWithColdIndex(t, repoDir, store)

	// Edit only text.ts: the caption -> normalize edge must survive.
	writeTestFile(t, repoDir, "text.ts", "// moved\nexport function normalize(s: string) { return s.trim(); }\n")
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireEdge(t, store, testEdge{"Badge.astro:function:caption", "text.ts:function:normalize", EdgeKindCalls, ResolutionImportBinding, 5})
	assertEquivalenceWithColdIndex(t, repoDir, store)

	// Delete Badge.astro: its nodes and the index -> Badge edges go away.
	if err := os.Remove(filepath.Join(repoDir, "Badge.astro")); err != nil {
		t.Fatalf("remove Badge.astro: %v", err)
	}
	stats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	if stats.FilesDeleted != 1 {
		t.Fatalf("FilesDeleted = %d, want 1", stats.FilesDeleted)
	}
	if syms, _ := testFindSymbols(context.Background(), store, "Badge", ""); len(syms) != 0 {
		t.Fatalf("Badge must be gone after delete: %+v", syms)
	}
	requireNoEdgeTo(t, store, indexUID, badgeUID)
	assertEquivalenceWithColdIndex(t, repoDir, store)

	// Re-add it: the unchanged importer re-links through its raw refs.
	writeTestFile(t, repoDir, "Badge.astro", edited)
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireEdge(t, store, testEdge{indexUID, badgeUID, EdgeKindCalls, ResolutionImportBinding, 4})
	assertEquivalenceWithColdIndex(t, repoDir, store)
}

// TestAstroResolutionNegatives pins the edges that must NOT exist.
func TestAstroResolutionNegatives(t *testing.T) {
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"a/Badge.astro": "<span>a</span>\n",
		"b/Badge.astro": "<span>b</span>\n",
		"page.astro":    "---\nimport { normalize } from './text';\nconst v = normalize(' x ');\n---\n<Badge />\n",
		"caller.ts":     "export function run() { return Badge(); }\n",
		"text.ts":       "export function normalize(s: string) { return s.trim(); }\n",
		"text.astro":    "---\nexport function normalize(s: string) { return s; }\n---\n",
		"Widget.astro":  "---\nfunction Widget() { return 1; }\n---\n<p>{Widget()}</p>\n",
	})
	store := openTransparencyStore(t, "astro-neg.sqlite")
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})

	// A TS call never binds to an astro component node.
	requireNoEdgeTo(t, store, "caller.ts:function:run", "a/Badge.astro:component:Badge")
	requireNoEdgeTo(t, store, "caller.ts:function:run", "b/Badge.astro:component:Badge")
	// Same-stem components with no import binding produce no edge.
	for _, e := range testEdgesFrom(t, store, "page.astro:component:page") {
		if e.TargetUID == "a/Badge.astro:component:Badge" || e.TargetUID == "b/Badge.astro:component:Badge" {
			t.Fatalf("unimported <Badge /> must not resolve: %+v", e)
		}
	}
	// An extensionless specifier binds text.ts, never text.astro.
	requireEdge(t, store, testEdge{"page.astro:component:page", "text.ts:function:normalize", EdgeKindCalls, ResolutionImportBinding, 3})
	requireNoEdgeTo(t, store, "page.astro:component:page", "text.astro:function:normalize")
	// An explicit declaration owns the component name: no duplicate node.
	widget := requireSingleSymbol(t, store, "Widget", "Widget.astro", "function", 2, 2)
	requireEdge(t, store, testEdge{"file:Widget.astro", widget.UID, EdgeKindCalls, ResolutionSameFile, 4})
}
