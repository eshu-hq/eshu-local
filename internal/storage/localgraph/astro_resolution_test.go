// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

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
	// Client <script> blocks are isolated from each other and from frontmatter.
	requireNoEdgeTo(t, store, second.UID, "Page.astro:function:first")
}

// TestAstroScopeIsolationFrontmatterTemplateAndScripts proves Astro's server
// scope (frontmatter + template) is isolated from client <script> blocks and
// separate <script> blocks are isolated from each other:
//   - same-named helpers in frontmatter vs <script> blocks bind to their own scope,
//   - template expressions bind to frontmatter helpers (never <script> helpers),
//   - <script> calls never bind to frontmatter declarations (exported or not)
//     or to helpers declared in another <script> block,
//   - frontmatter and <script> imports stay scoped to their own region,
//   - incremental re-resolution preserves exact cold-index equivalence.
func TestAstroScopeIsolationFrontmatterTemplateAndScripts(t *testing.T) {
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"server_util.ts": "export function loadData() { return 'srv'; }\n",
		"client_util.ts": "export function loadData() { return 'cli'; }\n",
		"Scoped.astro": `---
import { loadData } from './server_util';
function format(s: string) { return s.trim(); }
export function serverOnly() { return loadData(); }
function serverCaller() { return format('a'); }
---
<p>{format('tpl')}</p>
<p>{serverOnly()}</p>
<p>{clientOnly()}</p>
<script>
  import { loadData } from './client_util';
  function format(s: string) { return s.toUpperCase(); }
  function clientOnly() { return loadData(); }
  function scriptZeroCaller() {
    format('s0');
    serverOnly();
  }
</script>
<script>
  function format(s: string) { return s.toLowerCase(); }
  function scriptOneCaller() {
    format('s1');
    clientOnly();
    serverOnly();
  }
</script>
`,
	})
	store := openTransparencyStore(t, "astro-scope.sqlite")
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})

	componentUID := "Scoped.astro:component:Scoped"
	fmFormat := "Scoped.astro:function:format"
	s0Format := "Scoped.astro:function:format#2"
	s1Format := "Scoped.astro:function:format#3"
	serverOnly := "Scoped.astro:function:serverOnly"
	serverCaller := "Scoped.astro:function:serverCaller"
	clientOnly := "Scoped.astro:function:clientOnly"
	s0Caller := "Scoped.astro:function:scriptZeroCaller"
	s1Caller := "Scoped.astro:function:scriptOneCaller"

	// Frontmatter + template share server scope and bind to frontmatter format.
	requireEdge(t, store, testEdge{serverCaller, fmFormat, EdgeKindCalls, ResolutionSameFile, 5})
	requireEdge(t, store, testEdge{componentUID, fmFormat, EdgeKindCalls, ResolutionSameFile, 7})
	requireEdge(t, store, testEdge{componentUID, serverOnly, EdgeKindCalls, ResolutionSameFile, 8})
	// Template must NOT bind to client-only <script> declarations.
	requireNoEdgeTo(t, store, componentUID, clientOnly)

	// Each <script> block binds same-named helper to its own block.
	requireEdge(t, store, testEdge{s0Caller, s0Format, EdgeKindCalls, ResolutionSameFile, 15})
	requireNoEdgeTo(t, store, s0Caller, fmFormat)
	requireNoEdgeTo(t, store, s0Caller, s1Format)

	requireEdge(t, store, testEdge{s1Caller, s1Format, EdgeKindCalls, ResolutionSameFile, 22})
	requireNoEdgeTo(t, store, s1Caller, fmFormat)
	requireNoEdgeTo(t, store, s1Caller, s0Format)

	// Client <script> calls must NOT bind to frontmatter declarations (even exported)
	// or to declarations in another <script> block.
	requireNoEdgeTo(t, store, s0Caller, serverOnly)
	requireNoEdgeTo(t, store, s1Caller, serverOnly)
	requireNoEdgeTo(t, store, s1Caller, clientOnly)

	// Region-scoped imports: frontmatter resolves loadData to server_util.ts,
	// while <script> block 0 resolves loadData to client_util.ts.
	requireEdge(t, store, testEdge{serverOnly, "server_util.ts:function:loadData", EdgeKindCalls, ResolutionImportBinding, 4})
	requireEdge(t, store, testEdge{clientOnly, "client_util.ts:function:loadData", EdgeKindCalls, ResolutionImportBinding, 13})

	// Incremental re-index after editing an imported .ts file must preserve
	// exact Astro scope isolation (cold-index equivalence).
	writeTestFile(t, repoDir, "server_util.ts", "// edited\nexport function loadData() { return 'srv2'; }\n")
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireEdge(t, store, testEdge{serverOnly, "server_util.ts:function:loadData", EdgeKindCalls, ResolutionImportBinding, 4})
	requireEdge(t, store, testEdge{s0Caller, s0Format, EdgeKindCalls, ResolutionSameFile, 15})
	requireNoEdgeTo(t, store, s0Caller, serverOnly)
	assertEquivalenceWithColdIndex(t, repoDir, store)
}

// TestAstroScopeIsolationSameLineTemplateAndScript proves that a template
// expression and a <script> block sharing the same source line stay isolated.
func TestAstroScopeIsolationSameLineTemplateAndScript(t *testing.T) {
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"OneLine.astro": "<p>{onlyInScript()}</p><script>function onlyInScript() { return 1; }</script>\n",
	})
	store := openTransparencyStore(t, "astro-oneline.sqlite")
	mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	requireNoEdgeTo(t, store, "OneLine.astro:component:OneLine", "OneLine.astro:function:onlyInScript")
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

// TestAstroIncrementalUpgradesPreFixV2Store simulates an existing SchemaVersion=2
// SQLite store built before Astro region isolation existed (no astro_node_regions
// or astro_ref_regions tables/rows, same files.extractor, same content hash and
// aged mtime, and pre-fix cross-region leak edges). Opening with AutoRebuild=false
// and running an incremental IndexWorktree must automatically re-extract ONLY the
// unchanged .astro file once, populate the region tables, eliminate cross-region
// leaks, preserve standard extractor values, and be a no-op on the next pass.
func TestAstroIncrementalUpgradesPreFixV2Store(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	writeTestFiles(t, repoDir, map[string]string{
		"helper.ts": "export function keepAlive() { return 1; }\n",
		"Scoped.astro": `---
export function serverOnly() { return 1; }
function format(s: string) { return s.trim(); }
function serverCaller() { return format('a'); }
---
<p>{format('tpl')}</p>
<p>{clientOnly()}</p>
<script>
  function clientOnly() { return 2; }
  function scriptZeroCaller() {
    serverOnly();
  }
</script>
`,
	})

	// Age file mtimes past racyGitWindow so incremental re-index hits the fast
	// mtime-skip path unless the store knows Astro regions need upgrading.
	oldTime := time.Now().Add(-10 * time.Second)
	for _, rel := range []string{"helper.ts", "Scoped.astro"} {
		abs := filepath.Join(repoDir, rel)
		if err := os.Chtimes(abs, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes %s: %v", rel, err)
		}
	}

	dbPath := filepath.Join(t.TempDir(), "pre-fix-v2.sqlite")
	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	initStats := mustIndex(t, store, IndexOptions{WorktreeRoot: repoDir})
	wid := initStats.WorktreeID

	// Downgrade the store in place to the exact pre-fix SchemaVersion=2 state:
	// empty region tables -> re-resolve edges (introducing cross-region leaks),
	// drop the region tables entirely, and remove any Astro region version marker.
	if err := store.runWriteTxWithRetry(ctx, "simulate pre-fix v2 store", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM astro_node_regions`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM astro_ref_regions`); err != nil {
			return err
		}
		if err := reResolveEdgesForPaths(ctx, tx, wid, []string{"Scoped.astro"}, nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE astro_node_regions`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE astro_ref_regions`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key LIKE 'astro_region_scope_version:%'`); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("simulate pre-fix v2 state: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close initial store: %v", err)
	}

	// Re-open with AutoRebuild=false (SchemaVersion must remain 2 for eshu-mcp).
	reopened, err := Open(ctx, dbPath, WithAutoRebuild(false))
	if err != nil {
		t.Fatalf("re-open pre-fix v2 store: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	// Sanity check: before incremental index, region tables are empty and
	// cross-region leak edges are present from the pre-fix store.
	const (
		componentUID = "Scoped.astro:component:Scoped"
		serverOnly   = "Scoped.astro:function:serverOnly"
		clientOnly   = "Scoped.astro:function:clientOnly"
		s0Caller     = "Scoped.astro:function:scriptZeroCaller"
	)
	requireEdge(t, reopened, testEdge{s0Caller, serverOnly, EdgeKindCalls, ResolutionSameFile, 11})
	requireEdge(t, reopened, testEdge{componentUID, clientOnly, EdgeKindCalls, ResolutionSameFile, 7})

	// Incremental re-index with unchanged files must automatically re-extract
	// ONLY Scoped.astro, populate region tables, and remove cross-region leaks.
	upgradeStats := mustIndex(t, reopened, IndexOptions{WorktreeRoot: repoDir})
	if upgradeStats.FullRebuild {
		t.Fatalf("expected incremental upgrade (FullRebuild=false), got true")
	}
	if upgradeStats.FilesIndexed != 1 || upgradeStats.FilesUnchanged != 1 {
		t.Fatalf("upgrade stats indexed=%d unchanged=%d, want 1/1", upgradeStats.FilesIndexed, upgradeStats.FilesUnchanged)
	}

	var nodeRegionCount, refRegionCount int
	if err := reopened.reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM astro_node_regions WHERE worktree_id = ?`, wid).Scan(&nodeRegionCount); err != nil {
		t.Fatalf("count astro_node_regions: %v", err)
	}
	if err := reopened.reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM astro_ref_regions WHERE worktree_id = ?`, wid).Scan(&refRegionCount); err != nil {
		t.Fatalf("count astro_ref_regions: %v", err)
	}
	if nodeRegionCount == 0 || refRegionCount == 0 {
		t.Fatalf("expected populated astro region tables after upgrade, got nodes=%d refs=%d", nodeRegionCount, refRegionCount)
	}

	// Cross-region leaks must be eliminated while valid server-scope edges remain.
	requireNoEdgeTo(t, reopened, s0Caller, serverOnly)
	requireNoEdgeTo(t, reopened, componentUID, clientOnly)
	requireEdge(t, reopened, testEdge{componentUID, "Scoped.astro:function:format", EdgeKindCalls, ResolutionSameFile, 6})
	requireEdge(t, reopened, testEdge{"Scoped.astro:function:serverCaller", "Scoped.astro:function:format", EdgeKindCalls, ResolutionSameFile, 4})

	// Standard extractor values must stay unchanged for eshu-mcp compatibility.
	var gotExtractor string
	if err := reopened.reader.QueryRowContext(
		ctx, `SELECT extractor FROM files WHERE worktree_id = ? AND path = 'Scoped.astro'`, wid,
	).Scan(&gotExtractor); err != nil {
		t.Fatalf("query Scoped.astro extractor: %v", err)
	}
	if want := nonGoExtractorForLanguage("astro"); gotExtractor != want {
		t.Fatalf("files.extractor = %q, want %q", gotExtractor, want)
	}

	assertEquivalenceWithColdIndex(t, repoDir, reopened)

	// A second incremental pass with no edits must be a pure 0-change no-op.
	secondStats := mustIndex(t, reopened, IndexOptions{WorktreeRoot: repoDir})
	if secondStats.FilesIndexed != 0 || secondStats.FilesUnchanged != 2 {
		t.Fatalf("second incremental pass indexed=%d unchanged=%d, want 0/2", secondStats.FilesIndexed, secondStats.FilesUnchanged)
	}
}
