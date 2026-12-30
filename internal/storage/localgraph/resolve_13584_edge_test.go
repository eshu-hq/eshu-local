// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func assert13584EdgeCount(t *testing.T, store *Store, srcUID, dstUID, edgeKind, method string, want int) {
	t.Helper()
	var got int
	var err error
	if method != "" {
		err = store.reader.QueryRow(
			`SELECT COUNT(*) FROM edges WHERE source_uid = ? AND target_uid = ? AND edge_kind = ? AND resolution_method = ?`,
			srcUID, dstUID, edgeKind, method,
		).Scan(&got)
	} else {
		err = store.reader.QueryRow(
			`SELECT COUNT(*) FROM edges WHERE source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			srcUID, dstUID, edgeKind,
		).Scan(&got)
	}
	if err != nil {
		t.Fatalf("query edge count %s -> %s (%s): %v", srcUID, dstUID, edgeKind, err)
	}
	if got != want {
		t.Errorf("edge %s -> %s (%s, method=%q) count = %d, want %d", srcUID, dstUID, edgeKind, method, got, want)
	}
}

func Test13584ObjectAndCommonJSDedupAndNegativeContexts(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS AST extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/fns.ts": `
export function onStyle() { return 1; }
export function validate() { return true; }
`,
		"src/View.tsx": `
import { onStyle } from './fns';
export function View() {
  return <div style={{ handler: onStyle }} />;
}
`,
		"src/cjs.js": `
function alpha() { return 1; }
function beta() { return 2; }
module.exports = { alpha, beta: beta };
`,
		"src/neg.ts": `
export type ValidatorConfig = { validate: () => boolean };
export function inspect(obj: ValidatorConfig) {
  const { validate } = obj;
  return obj;
}
`,
	})

	assert13584EdgeCount(t, store, "src/View.tsx:function:View", "src/fns.ts:function:onStyle", EdgeKindReferences, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "file:src/cjs.js", "src/cjs.js:function:alpha", EdgeKindReferences, ResolutionSameFile, 1)
	assert13584EdgeCount(t, store, "file:src/cjs.js", "src/cjs.js:function:beta", EdgeKindReferences, ResolutionSameFile, 1)

	var negRefs int
	if err := store.reader.QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_path = 'src/neg.ts' AND target_uid = 'src/fns.ts:function:validate' AND edge_kind = ?`,
		EdgeKindReferences,
	).Scan(&negRefs); err != nil {
		t.Fatalf("query negative refs: %v", err)
	}
	if negRefs != 0 {
		t.Errorf("destructuring / TS type literal emitted %d REFERENCES edges to validate, want 0", negRefs)
	}
}

func Test13584AliasedCtorMultiHopAndWildcardShadowing(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS constructor extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/metrics.ts": `
export class MetricsRegistry {
  constructor() {}
}
`,
		"src/level2.ts": `export { MetricsRegistry } from './metrics';`,
		"src/level1.ts": `export * from './level2';`,
		"src/client.ts": `
import { MetricsRegistry as Alias } from './level1';
export function makeAliased() {
  return new Alias();
}
`,
		"src/a.ts": `
export class Widget {
  constructor() {}
}
`,
		"src/bar.ts": `
export * from './a';
export class Widget {
  constructor() {}
}
`,
		"src/shadowConsumer.ts": `
import { Widget as Alias } from './bar';
export function makeWidget() {
  return new Alias();
}
`,
	})

	assert13584Callers(t, store, "src/metrics.ts:method:MetricsRegistry.constructor", []string{"makeAliased"})
	assert13584Callers(t, store, "src/bar.ts:method:Widget.constructor", []string{"makeWidget"})
	assert13584Callers(t, store, "src/a.ts:method:Widget.constructor", nil)
}

func Test13584BarrelDirectoryHopAndWildcardNoSiblingLeak(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS barrel extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"assets/icons/ImpressionIcon.tsx": `export function ImpressionIcon() { return null; }`,
		"assets/icons/Shadow.tsx":         `function ImpressionIcon() { return null; }`,
		"assets/icons/index.ts":           `export * from './ImpressionIcon.tsx';`,
		"assets/rebarrel.ts":              `export * from './icons';`,
		"src/Direct.tsx": `
import { ImpressionIcon } from '../assets/icons';
export function Direct() { return <ImpressionIcon />; }
`,
		"src/Chained.tsx": `
import { ImpressionIcon } from '../assets/rebarrel';
export function Chained() { return <ImpressionIcon />; }
`,
	})

	const targetUID = "assets/icons/ImpressionIcon.tsx:function:ImpressionIcon"
	assert13584EdgeCount(t, store, "src/Direct.tsx:function:Direct", targetUID, EdgeKindReferences, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "src/Chained.tsx:function:Chained", targetUID, EdgeKindReferences, ResolutionImportBinding, 1)

	var shadowIn int
	if err := store.reader.QueryRow(
		`SELECT COUNT(*) FROM edges WHERE target_uid = 'assets/icons/Shadow.tsx:function:ImpressionIcon'`,
	).Scan(&shadowIn); err != nil {
		t.Fatalf("query shadow edges: %v", err)
	}
	if shadowIn != 0 {
		t.Errorf("unexported sibling Shadow.tsx got %d incoming edges, want 0", shadowIn)
	}
}

func Test13584BarrelHopDepth4Pass5CutoffAndDiamond(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS barrel extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/chain/leaf.ts": `export function hopTarget() { return 4; }`,
		"src/chain/b4.ts":   `export * from './leaf';`,
		"src/chain/b3.ts":   `export * from './b4';`,
		"src/chain/b2.ts":   `export * from './b3';`,
		"src/chain/b1.ts":   `export * from './b2';`,
		"src/chain/b0.ts":   `export * from './b1';`,
		"src/chain/app4.ts": `
import { hopTarget } from './b1';
export function run4() { return hopTarget(); }
`,
		"src/chain/app5.ts": `
import { hopTarget } from './b0';
export function run5() { return hopTarget(); }
`,
		// Diamond: line 1 hits mid at remaining depth 1 (cutoff at tail); line 2 hits mid at depth 3 (reaches leaf).
		"src/diamond/leaf.ts":  `export function diamondFn() { return 1; }`,
		"src/diamond/tail.ts":  `export * from './leaf';`,
		"src/diamond/mid.ts":   `export * from './tail';`,
		"src/diamond/long2.ts": `export * from './mid';`,
		"src/diamond/long1.ts": `export * from './long2';`,
		"src/diamond/entry.ts": "export * from './long1';\nexport * from './mid';\n",
		"src/diamond/app.ts": `
import { diamondFn } from './entry';
export function useDiamond() { return diamondFn(); }
`,
	})

	assert13584EdgeCount(t, store, "src/chain/app4.ts:function:run4", "src/chain/leaf.ts:function:hopTarget", EdgeKindCalls, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "src/chain/app5.ts:function:run5", "src/chain/leaf.ts:function:hopTarget", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "src/diamond/app.ts:function:useDiamond", "src/diamond/leaf.ts:function:diamondFn", EdgeKindCalls, ResolutionImportBinding, 1)
}

func Test13584PureBarrelDeletionMatchesColdIndex(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS barrel extraction")
	}
	ctx := context.Background()
	store, repoDir := index13584Repo(t, map[string]string{
		"src/leaf.ts":        `export function leaf() { return 1; }`,
		"src/inner/index.ts": `export * from '../leaf';`,
		"src/outer.ts":       `export * from './inner';`,
		"src/direct.ts": `
import { leaf } from './inner';
export function useDirect() { return leaf(); }
`,
		"src/chained.ts": `
import { leaf } from './outer';
export function useChained() { return leaf(); }
`,
	})

	assert13584EdgeCount(t, store, "src/direct.ts:function:useDirect", "src/leaf.ts:function:leaf", EdgeKindCalls, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "src/chained.ts:function:useChained", "src/leaf.ts:function:leaf", EdgeKindCalls, ResolutionImportBinding, 1)

	if err := os.Remove(filepath.Join(repoDir, "src", "inner", "index.ts")); err != nil {
		t.Fatalf("remove barrel: %v", err)
	}
	if _, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir}); err != nil {
		t.Fatalf("incremental IndexWorktree after barrel delete: %v", err)
	}

	assert13584EdgeCount(t, store, "src/direct.ts:function:useDirect", "src/leaf.ts:function:leaf", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "src/chained.ts:function:useChained", "src/leaf.ts:function:leaf", EdgeKindCalls, "", 0)
	assertEquivalenceWithColdIndex(t, repoDir, store)
}

func Test13584NamespaceReexportNotBarrelFollowed(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS namespace export extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/inner/index.ts": `export function ns() { return 1; }`,
		"src/internal.ts":    `export function secret() { return 2; }`,
		"src/barrel.ts":      `export * as ns from './inner';`,
		"src/empty.ts":       "export {} from './internal';\nexport type {} from './internal';\n",
		"src/app.ts": `
import { ns } from './barrel';
import { secret } from './empty';
export function useNs() { return ns() + secret(); }
`,
	})

	assert13584EdgeCount(t, store, "file:src/barrel.ts", "module:src/inner", EdgeKindImports, ResolutionImportBinding, 1)
	var bogusEdges int
	if err := store.reader.QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_path = 'src/app.ts' AND target_uid IN ('src/inner/index.ts:function:ns', 'src/internal.ts:function:secret')`,
	).Scan(&bogusEdges); err != nil {
		t.Fatalf("query namespace/empty reexport edges: %v", err)
	}
	if bogusEdges != 0 {
		t.Errorf("namespace/empty re-export falsely emitted %d resolved edges from src/app.ts", bogusEdges)
	}

	var badReexport int
	if err := store.reader.QueryRow(
		`SELECT COUNT(*) FROM raw_refs WHERE (source_path = 'src/barrel.ts' AND qualifier = 'reexport:ns=*') OR (source_path = 'src/empty.ts' AND qualifier = 'reexport:*')`,
	).Scan(&badReexport); err != nil {
		t.Fatalf("query raw_refs: %v", err)
	}
	if badReexport != 0 {
		t.Errorf("namespace/empty re-exports must not emit wildcard raw_refs (got %d)", badReexport)
	}
}

func Test13584ExtensionlessPrefersFileOverDirBarrelAndSkipsExternalReexport(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS barrel extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/icons.ts":         `export function directIcon() { return 1; }`,
		"src/icons/other.ts":   `export function directIcon() { return 2; }`,
		"src/icons/index.ts":   `export * from './other';`,
		"src/external-pkg.ts":  `export function extFn() { return 3; }`,
		"src/empty_dir/sub.ts": `export function orphanFn() { return 4; }`,
		"src/ext_barrel.ts":    "export { extFn } from 'external-pkg';\nexport * from './empty_dir';\n",
		"src/app.ts": `
import { directIcon } from './icons';
import { extFn, orphanFn } from './ext_barrel';
export function runApp() {
  return directIcon() + extFn() + orphanFn();
}
`,
	})

	assert13584EdgeCount(t, store, "src/app.ts:function:runApp", "src/icons.ts:function:directIcon", EdgeKindCalls, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "src/app.ts:function:runApp", "src/icons/other.ts:function:directIcon", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "src/app.ts:function:runApp", "src/external-pkg.ts:function:extFn", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "src/app.ts:function:runApp", "src/empty_dir/sub.ts:function:orphanFn", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "file:src/app.ts", "module:src", EdgeKindImports, ResolutionImportBinding, 2)
	assert13584EdgeCount(t, store, "file:src/app.ts", "module:src/icons", EdgeKindImports, "", 0)
}

func Test13584Rust2018SubmoduleAndModRSBoundary(t *testing.T) {
	if nonGoExtractorForLanguage("rust") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for Rust module-qualified call extraction")
	}
	t.Run("mod_rs_and_non_relative_paths", func(t *testing.T) {
		store, _ := index13584Repo(t, map[string]string{
			"crates/cli/src/lib.rs":     `pub fn escaped_fn() {}`,
			"crates/cli/src/missing.rs": `pub fn escaped_fn() {}`,
			"crates/cli/src/main.rs": `
mod commands;
pub fn call_rel() {
    commands::claude_hook::install_hook();
    commands::run_cmd();
}
pub fn call_crate() {
    crate::commands::claude_hook::install_hook();
}
`,
			"crates/cli/src/other/mod.rs": `
pub fn from_other() {
    super::commands::run_cmd();
}
`,
			"crates/cli/src/commands/mod.rs": `
pub mod claude_hook;
pub mod setup;
pub mod sub;
pub use sub::run_cmd;
pub fn from_mod() {
    self::claude_hook::install_hook();
}
`,
			"crates/cli/src/commands/sub.rs": `pub fn run_cmd() {}`,
			"crates/cli/src/commands/claude_hook.rs": `
pub mod helpers;
pub fn install_hook() {}
`,
			"crates/cli/src/commands/claude_hook/helpers.rs": `
fn install_hook() {}
pub fn sub_helper() {}
`,
			"crates/cli/src/commands/setup.rs": `
pub fn run_setup() {
    super::claude_hook::install_hook();
    super::claude_hook::helpers::sub_helper();
    super::missing::escaped_fn();
}
`,
		})

		assert13584Callers(t, store, "crates/cli/src/commands/claude_hook.rs:function:install_hook", []string{"from_mod", "run_setup", "call_rel", "call_crate"})
		assert13584Callers(t, store, "crates/cli/src/commands/sub.rs:function:run_cmd", []string{"call_rel", "from_other"})
		assert13584Callers(t, store, "crates/cli/src/commands/claude_hook/helpers.rs:function:install_hook", nil)
		assert13584Callers(t, store, "crates/cli/src/commands/claude_hook/helpers.rs:function:sub_helper", []string{"run_setup"})
		assert13584Callers(t, store, "crates/cli/src/missing.rs:function:escaped_fn", nil)
		assert13584Callers(t, store, "crates/cli/src/lib.rs:function:escaped_fn", nil)
	})

	t.Run("rust2018_parent_file_module_boundary", func(t *testing.T) {
		store, _ := index13584Repo(t, map[string]string{
			"crates/cli/src/missing.rs":              `pub fn escaped_fn() {}`,
			"crates/cli/src/commands.rs":             "pub mod claude_hook;\npub mod setup;\npub fn parent_fn() {}\n",
			"crates/cli/src/commands/claude_hook.rs": `pub fn install_hook() {}`,
			"crates/cli/src/commands/setup.rs": `
pub fn run_setup() {
    super::parent_fn();
    super::claude_hook::install_hook();
    super::missing::escaped_fn();
}
`,
		})

		assert13584Callers(t, store, "crates/cli/src/commands.rs:function:parent_fn", []string{"run_setup"})
		assert13584Callers(t, store, "crates/cli/src/commands/claude_hook.rs:function:install_hook", []string{"run_setup"})
		assert13584Callers(t, store, "crates/cli/src/missing.rs:function:escaped_fn", nil)
	})
}

func Test13584PureGoEdgeUnit(t *testing.T) {
	// Pure-Go coverage under both CGO_ENABLED=1 and CGO_ENABLED=0.
	barrelCtx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"src":       {"typescript": {}},
			"src/icons": {"typescript": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"src/app.tsx":            {Path: "src/app.tsx", ModulePath: "src", Language: "typescript"},
			"src/rebarrel.ts":        {Path: "src/rebarrel.ts", ModulePath: "src", Language: "typescript"},
			"src/icons/index.ts":     {Path: "src/icons/index.ts", ModulePath: "src/icons", Language: "typescript"},
			"src/icons/InfoIcon.tsx": {Path: "src/icons/InfoIcon.tsx", ModulePath: "src/icons", Language: "typescript"},
			"src/icons/Shadow.tsx":   {Path: "src/icons/Shadow.tsx", ModulePath: "src/icons", Language: "typescript"},
		},
		barrelReexports: map[string][]barrelReexport{
			"src/rebarrel.ts":    {{target: "./icons", exportedName: "*", origName: "*"}},
			"src/icons/index.ts": {{target: "./InfoIcon.tsx", exportedName: "*", origName: "*"}},
		},
	}
	initResolveIndexes(&barrelCtx)
	appMeta := fileResolveMeta{Path: "src/app.tsx", Language: "typescript", Extractor: ExtractorLexical, ModulePath: "src"}
	infoCand := candidateNode{UID: "i1", Path: "src/icons/InfoIcon.tsx", Name: "InfoIcon", Kind: "function", Language: "typescript", Exported: true, ModulePath: "src/icons"}
	shadowCand := candidateNode{UID: "i2", Path: "src/icons/Shadow.tsx", Name: "InfoIcon", Kind: "function", Language: "typescript", Exported: false, ModulePath: "src/icons"}

	if !candidateMatchesImport(appMeta, infoCand, "./rebarrel", barrelCtx) {
		t.Errorf("extensionless directory rebarrel should match InfoIcon.tsx")
	}
	if candidateMatchesImport(appMeta, shadowCand, "./rebarrel", barrelCtx) {
		t.Errorf("extensionless directory rebarrel must NOT match unexported sibling Shadow.tsx")
	}
	if !candidateMatchesImport(appMeta, infoCand, "./icons", barrelCtx) {
		t.Errorf("wildcard barrel ./icons should match InfoIcon.tsx")
	}
	if candidateMatchesImport(appMeta, shadowCand, "./icons", barrelCtx) {
		t.Errorf("wildcard barrel ./icons must NOT match unexported sibling Shadow.tsx")
	}

	rustCtx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"src":                      {"rust": {}},
			"src/commands":             {"rust": {}},
			"src/commands/claude_hook": {"rust": {}},
			"src/other":                {"rust": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"src/lib.rs":                          {Path: "src/lib.rs", ModulePath: "src", Language: "rust"},
			"src/missing.rs":                      {Path: "src/missing.rs", ModulePath: "src", Language: "rust"},
			"src/other/mod.rs":                    {Path: "src/other/mod.rs", ModulePath: "src/other", Language: "rust"},
			"src/commands/mod.rs":                 {Path: "src/commands/mod.rs", ModulePath: "src/commands", Language: "rust"},
			"src/commands/sub.rs":                 {Path: "src/commands/sub.rs", ModulePath: "src/commands", Language: "rust"},
			"src/commands/claude_hook.rs":         {Path: "src/commands/claude_hook.rs", ModulePath: "src/commands", Language: "rust"},
			"src/commands/claude_hook/helpers.rs": {Path: "src/commands/claude_hook/helpers.rs", ModulePath: "src/commands/claude_hook", Language: "rust"},
			"src/commands/setup.rs":               {Path: "src/commands/setup.rs", ModulePath: "src/commands", Language: "rust"},
		},
	}
	initResolveIndexes(&rustCtx)
	setupMeta := fileResolveMeta{Path: "src/commands/setup.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/commands"}
	fileCand := candidateNode{UID: "r1", Path: "src/commands/claude_hook.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands"}
	subCand := candidateNode{UID: "r2", Path: "src/commands/claude_hook/helpers.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: false, ModulePath: "src/commands/claude_hook"}
	escapedCand := candidateNode{UID: "r3", Path: "src/missing.rs", Name: "escaped_fn", Kind: "function", Language: "rust", Exported: true, ModulePath: "src"}

	if !candidateMatchesImport(setupMeta, fileCand, "super::claude_hook", rustCtx) {
		t.Errorf("Rust 2018 super::claude_hook should prefer claude_hook.rs over claude_hook/ dir")
	}
	if candidateMatchesImport(setupMeta, subCand, "super::claude_hook", rustCtx) {
		t.Errorf("Rust 2018 super::claude_hook must NOT match claude_hook/helpers.rs")
	}
	if candidateMatchesImport(setupMeta, escapedCand, "super::missing", rustCtx) {
		t.Errorf("super::missing from commands/setup.rs must NOT escape commands/mod.rs to src/missing.rs")
	}
	mainMeta := fileResolveMeta{Path: "src/lib.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src"}
	otherMeta := fileResolveMeta{Path: "src/other/mod.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/other"}
	reexportCand := candidateNode{UID: "r5", Path: "src/commands/sub.rs", Name: "run_cmd", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands"}
	if !candidateMatchesImport(mainMeta, reexportCand, "commands", rustCtx) || !candidateMatchesImport(otherMeta, reexportCand, "super::commands", rustCtx) {
		t.Errorf("mod.rs pub use re-export should match src/commands/sub.rs for commands:: and super::commands::")
	}
	for _, imp := range []string{"commands::claude_hook", "crate::commands::claude_hook"} {
		if !candidateMatchesImport(mainMeta, fileCand, imp, rustCtx) {
			t.Errorf("%s should match claude_hook.rs", imp)
		}
		if candidateMatchesImport(mainMeta, subCand, imp, rustCtx) {
			t.Errorf("%s must NOT match claude_hook/helpers.rs", imp)
		}
	}
	// Rust 2018 parent file module (src/commands.rs) bounds super:: and resolves super::parent_fn().
	delete(rustCtx.indexedFiles, "src/commands/mod.rs")
	rustCtx.indexedFiles["src/commands.rs"] = indexedFileEntry{Path: "src/commands.rs", ModulePath: "src", Language: "rust"}
	initResolveIndexes(&rustCtx)
	parentCand := candidateNode{UID: "r4", Path: "src/commands.rs", Name: "parent_fn", Kind: "function", Language: "rust", Exported: true, ModulePath: "src"}
	if !candidateMatchesImport(setupMeta, parentCand, "super", rustCtx) {
		t.Errorf("super::parent_fn from commands/setup.rs should match src/commands.rs")
	}
	if candidateMatchesImport(setupMeta, escapedCand, "super::missing", rustCtx) {
		t.Errorf("super::missing from commands/setup.rs must NOT escape commands.rs to src/missing.rs")
	}

	// Memoized chaseBarrelTargets hits barrelHopCache and stays safe with nil cache.
	if got := chaseBarrelTargets(appMeta, "./rebarrel", "InfoIcon", barrelCtx); len(got) == 0 || len(barrelCtx.barrelHopCache) == 0 {
		t.Errorf("chaseBarrelTargets should populate barrelHopCache (got %d hops, cache len %d)", len(got), len(barrelCtx.barrelHopCache))
	}
	nilCacheCtx := barrelCtx
	nilCacheCtx.barrelHopCache = nil
	if got := chaseBarrelTargets(appMeta, "./rebarrel", "InfoIcon", nilCacheCtx); len(got) == 0 {
		t.Errorf("chaseBarrelTargets with nil barrelHopCache should still resolve")
	}

	// Extensionless JS/TS import prefers file module (src/icons.ts) over directory barrel (src/icons/index.ts).
	barrelCtx.indexedFiles["src/icons.ts"] = indexedFileEntry{Path: "src/icons.ts", ModulePath: "src", Language: "typescript"}
	initResolveIndexes(&barrelCtx)
	directCand := candidateNode{UID: "i3", Path: "src/icons.ts", Name: "InfoIcon", Kind: "function", Language: "typescript", Exported: true, ModulePath: "src"}
	if !candidateMatchesImport(appMeta, directCand, "./icons", barrelCtx) {
		t.Errorf("extensionless ./icons should prefer src/icons.ts over src/icons/index.ts")
	}
	if candidateMatchesImport(appMeta, infoCand, "./icons", barrelCtx) {
		t.Errorf("extensionless ./icons must NOT divert into src/icons/index.ts when src/icons.ts exists")
	}
	if mod, ok := matchImportToModule(appMeta, "./icons", barrelCtx); !ok || mod != "src" {
		t.Errorf("matchImportToModule(./icons) = (%q, %v), want (%q, true)", mod, ok, "src")
	}
}
