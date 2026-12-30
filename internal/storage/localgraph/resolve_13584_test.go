// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

func index13584Repo(t *testing.T, files map[string]string) (*Store, string) {
	t.Helper()
	ctx := context.Background()
	repoDir := t.TempDir()
	for p, src := range files {
		writeTestFile(t, repoDir, p, src)
	}
	store, err := Open(ctx, filepath.Join(t.TempDir(), "test13584.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir}); err != nil {
		t.Fatalf("IndexWorktree: %v", err)
	}
	return store, repoDir
}

func assert13584Callers(t *testing.T, store *Store, targetUID string, wantNames []string) {
	t.Helper()
	callers, err := testGetCallers(context.Background(), store, targetUID, 1)
	if err != nil {
		t.Fatalf("testGetCallers(%s): %v", targetUID, err)
	}
	got := make(map[string]bool, len(callers))
	for _, c := range callers {
		got[c.Symbol.Name] = true
	}
	for _, want := range wantNames {
		if !got[want] {
			t.Errorf("%s missing expected caller %q; got %+v", targetUID, want, callers)
		}
	}
	if len(wantNames) == 0 && len(callers) != 0 {
		t.Errorf("%s expected 0 callers; got %+v", targetUID, callers)
	}
}

func Test13584JSTSNewConstructorReachability(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS constructor extraction")
	}
	ctx := context.Background()
	store, repoDir := index13584Repo(t, map[string]string{
		"src/telemetry/metrics.ts": `
export class MetricsRegistry {
  constructor() {}
}
export class UnusedRegistry {
  constructor() {}
}
`,
		"src/telemetry/index.ts": `
export { MetricsRegistry } from './metrics.js';
export { MetricsRegistry as RenamedRegistry } from './metrics.js';
`,
		"src/telemetry/star.ts": `
export * from './metrics';
`,
		"src/eshu-client.ts": `
import { MetricsRegistry } from './telemetry/index.js';
export default function makeClient() {
  return new MetricsRegistry();
}
`,
		"src/cli.ts": `
import { RenamedRegistry } from './telemetry/index.js';
import * as star from './telemetry/star';
export function makeFromRenamed() {
  return new RenamedRegistry();
}
export function makeFromStarNs() {
  return new star.MetricsRegistry();
}
export default function runCli() {
  return [makeFromRenamed(), makeFromStarNs()];
}
`,
		"src/ActionProvider.jsx": `
class ActionProvider {
  constructor(createChatBotMessage) {
    this.createChatBotMessage = createChatBotMessage;
  }
}
export default ActionProvider;
`,
		"src/App.jsx": `
import ActionProvider from './ActionProvider';
export default function bootApp(fn) {
  return new ActionProvider(fn);
}
`,
		"src/same.ts": `
class LocalSvc {
  constructor() {}
}
export default function makeLocal() {
  return new LocalSvc();
}
`,
	})

	tsCtors, err := testFindSymbols(ctx, store, "constructor", "typescript")
	if err != nil {
		t.Fatalf("find ts ctors: %v", err)
	}
	ctorUID := make(map[string]string, len(tsCtors))
	for _, c := range tsCtors {
		ctorUID[c.Receiver] = c.UID
	}
	assert13584Callers(t, store, ctorUID["MetricsRegistry"], []string{"makeClient", "makeFromRenamed", "makeFromStarNs"})
	assert13584Callers(t, store, ctorUID["LocalSvc"], []string{"makeLocal"})
	assert13584Callers(t, store, ctorUID["UnusedRegistry"], nil)

	jsCtors, err := testFindSymbols(ctx, store, "constructor", "javascript")
	if err != nil {
		t.Fatalf("find js ctors: %v", err)
	}
	if len(jsCtors) != 1 || jsCtors[0].Receiver != "ActionProvider" {
		t.Fatalf("expected ActionProvider.constructor, got %+v", jsCtors)
	}
	assert13584Callers(t, store, jsCtors[0].UID, []string{"bootApp"})

	report, err := store.EvaluateDeadCode(ctx, DeadCodeOptions{
		WorktreeRoot: repoDir,
		Options:      exactdeadcode.Options{},
	})
	if err != nil {
		t.Fatalf("EvaluateDeadCode: %v", err)
	}
	deadUIDs := make(map[string]bool, len(report.Dead))
	for _, d := range report.Dead {
		deadUIDs[d.UID] = true
	}
	for _, live := range []string{ctorUID["MetricsRegistry"], ctorUID["LocalSvc"], jsCtors[0].UID} {
		if deadUIDs[live] {
			t.Errorf("instantiated constructor %s was falsely flagged dead", live)
		}
	}
	if !deadUIDs[ctorUID["UnusedRegistry"]] {
		t.Errorf("UnusedRegistry.constructor should be flagged dead")
	}
}

func Test13584JSTSObjectPropertyValueRefs(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS object-property extraction")
	}
	ctx := context.Background()
	store, repoDir := index13584Repo(t, map[string]string{
		"src/handlers.ts": `
export function validate() { return true; }
export function shorthandFn() { return 1; }
export function unusedHelper() { return 0; }
`,
		"src/icons/BrandLogoIcon.tsx": `
export function BrandLogoIcon() { return null; }
`,
		"src/routes.ts": `
import { validate, shorthandFn } from './handlers';
export default function routeConfig() {
  return {
    options: {
      validateFunc: validate,
      shorthandFn,
    },
  };
}
`,
		"src/branding.ts": `
import { BrandLogoIcon } from './icons/BrandLogoIcon';
export const PORTAL_BRAND_COMPONENTS = {
  brandA: BrandLogoIcon,
} as const;
`,
	})

	for _, tc := range []struct {
		name     string
		wantSrc  string
		wantKind string
	}{
		{"validate", "src/routes.ts:function:routeConfig", EdgeKindReferences},
		{"shorthandFn", "src/routes.ts:function:routeConfig", EdgeKindReferences},
		{"BrandLogoIcon", "file:src/branding.ts", EdgeKindReferences},
	} {
		syms, err := testFindSymbols(ctx, store, tc.name, "typescript")
		if err != nil || len(syms) != 1 {
			t.Fatalf("find %s: len=%d err=%v", tc.name, len(syms), err)
		}
		var count int
		if err := store.reader.QueryRow(
			`SELECT COUNT(*) FROM edges WHERE source_uid = ? AND target_uid = ? AND edge_kind = ?`,
			tc.wantSrc, syms[0].UID, tc.wantKind,
		).Scan(&count); err != nil {
			t.Fatalf("query edge for %s: %v", tc.name, err)
		}
		if count != 1 {
			t.Errorf("missing %s edge %s -> %s", tc.wantKind, tc.wantSrc, syms[0].UID)
		}
	}

	report, err := store.EvaluateDeadCode(ctx, DeadCodeOptions{
		WorktreeRoot: repoDir,
		Options:      exactdeadcode.Options{},
	})
	if err != nil {
		t.Fatalf("EvaluateDeadCode: %v", err)
	}
	deadNames := make(map[string]bool, len(report.Dead))
	for _, d := range report.Dead {
		deadNames[d.Name] = true
	}
	for _, live := range []string{"validate", "shorthandFn", "BrandLogoIcon"} {
		if deadNames[live] {
			t.Errorf("%s referenced in object literal must NOT be dead", live)
		}
	}
	if !deadNames["unusedHelper"] {
		t.Errorf("unusedHelper should be dead")
	}
}

func Test13584TSXBarrelReexportsAndIncremental(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for TSX barrel re-export extraction")
	}
	ctx := context.Background()
	store, repoDir := index13584Repo(t, map[string]string{
		"assets/icons/ImpressionIcon.tsx": `export function ImpressionIcon() { return null; }`,
		"assets/icons/CheckIcon.tsx":      `export default function CheckIcon() { return null; }`,
		"assets/icons/OrigBadge.tsx":      `export function OrigBadge() { return null; }`,
		"assets/icons/StarIcon.tsx":       `export function StarIcon() { return null; }`,
		"assets/icons/Shadow.tsx":         `function ImpressionIcon() { return null; }`,
		"assets/icons/index.ts": `
export { ImpressionIcon } from './ImpressionIcon.tsx';
export { default as CheckIcon } from './CheckIcon.tsx';
export { OrigBadge as AliasedBadge } from './OrigBadge.tsx';
export * from './StarIcon';
`,
		"assets/rebarrel.ts": `export * from './icons/index.ts';`,
		"assets/cycleA.ts":   `export * from './cycleB.ts';`,
		"assets/cycleB.ts":   `export * from './cycleA.ts';`,
		"src/Tooltip.tsx": `
import { ImpressionIcon, CheckIcon, AliasedBadge, StarIcon } from '../assets/rebarrel.ts';
import { Missing } from '../assets/cycleA.ts';
export function Tooltip() {
  void Missing;
  return (
    <div>
      <ImpressionIcon />
      <CheckIcon />
      <AliasedBadge />
      <StarIcon />
    </div>
  );
}
`,
	})

	for _, name := range []string{"ImpressionIcon", "CheckIcon", "OrigBadge", "StarIcon"} {
		syms, err := testFindSymbols(ctx, store, name, "typescript")
		if err != nil {
			t.Fatalf("find %s: %v", name, err)
		}
		var targetUID string
		for _, s := range syms {
			if s.Path != "assets/icons/Shadow.tsx" {
				targetUID = s.UID
			}
		}
		if targetUID == "" {
			t.Fatalf("missing exported %s", name)
		}
		var got int
		if err := store.reader.QueryRow(
			`SELECT COUNT(*) FROM edges WHERE source_uid = ? AND target_uid = ? AND resolution_method = ?`,
			"src/Tooltip.tsx:function:Tooltip", targetUID, ResolutionImportBinding,
		).Scan(&got); err != nil {
			t.Fatalf("query edge for %s: %v", name, err)
		}
		if got != 1 {
			t.Errorf("Tooltip -> %s via barrel missing import_binding edge (got %d)", targetUID, got)
		}
	}

	// Negative: shadowed unexported ImpressionIcon in assets/icons/Shadow.tsx gets 0 incoming edges.
	var shadowIn int
	if err := store.reader.QueryRow(
		`SELECT COUNT(*) FROM edges WHERE target_uid = ?`,
		"assets/icons/Shadow.tsx:function:ImpressionIcon",
	).Scan(&shadowIn); err != nil {
		t.Fatalf("query shadow edges: %v", err)
	}
	if shadowIn != 0 {
		t.Errorf("Shadow.tsx:ImpressionIcon got %d false incoming edges, want 0", shadowIn)
	}

	// Incremental: remove ImpressionIcon re-export from barrel and re-index.
	writeTestFile(t, repoDir, "assets/icons/index.ts", `
export { default as CheckIcon } from './CheckIcon.tsx';
export { OrigBadge as AliasedBadge } from './OrigBadge.tsx';
export * from './StarIcon';
`)
	if _, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir}); err != nil {
		t.Fatalf("incremental IndexWorktree: %v", err)
	}
	var afterRemove int
	if err := store.reader.QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_uid = ? AND target_uid = ?`,
		"src/Tooltip.tsx:function:Tooltip", "assets/icons/ImpressionIcon.tsx:function:ImpressionIcon",
	).Scan(&afterRemove); err != nil {
		t.Fatalf("query after barrel edit: %v", err)
	}
	if afterRemove != 0 {
		t.Errorf("expected Tooltip -> ImpressionIcon edge removed after barrel edit, got %d", afterRemove)
	}
}

func Test13584RustShadowedModuleQualifiedCalls(t *testing.T) {
	if nonGoExtractorForLanguage("rust") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for Rust module-qualified call extraction")
	}
	ctx := context.Background()
	store, repoDir := index13584Repo(t, map[string]string{
		"crates/example-cli/src/commands/mod.rs": `
pub mod hooks;
pub mod claude_hook;
pub mod setup;
`,
		"crates/example-cli/src/commands/hooks.rs": `
fn install_hook() {}
`,
		"crates/example-cli/src/commands/claude_hook.rs": `
pub fn install_hook() {}
`,
		"crates/example-cli/src/commands/setup.rs": `
pub fn run_setup() {
    super::claude_hook::install_hook();
}
`,
		"crates/example-cli/src/main.rs": `
mod commands;
pub fn main() {
    commands::claude_hook::install_hook();
    crate::commands::claude_hook::install_hook();
}
`,
	})

	syms, err := testFindSymbols(ctx, store, "install_hook", "rust")
	if err != nil || len(syms) != 2 {
		t.Fatalf("find install_hook: len=%d err=%v", len(syms), err)
	}
	byPath := make(map[string]string, len(syms))
	for _, s := range syms {
		byPath[s.Path] = s.UID
	}
	claudeUID := byPath["crates/example-cli/src/commands/claude_hook.rs"]
	hooksUID := byPath["crates/example-cli/src/commands/hooks.rs"]

	assert13584Callers(t, store, claudeUID, []string{"main", "run_setup"})
	assert13584Callers(t, store, hooksUID, nil)

	report, err := store.EvaluateDeadCode(ctx, DeadCodeOptions{
		WorktreeRoot: repoDir,
		Options:      exactdeadcode.Options{ScopePrefix: "crates/example-cli/src/commands/"},
	})
	if err != nil {
		t.Fatalf("EvaluateDeadCode: %v", err)
	}
	deadUIDs := make(map[string]bool, len(report.Dead))
	for _, d := range report.Dead {
		deadUIDs[d.UID] = true
	}
	if deadUIDs[claudeUID] {
		t.Errorf("claude_hook.rs:install_hook must NOT be flagged dead")
	}
	if !deadUIDs[hooksUID] {
		t.Errorf("uncalled sibling hooks.rs:install_hook should be flagged dead")
	}
}

func Test13584PureGoResolverUnit(t *testing.T) {
	// Pure-Go unit tests run under both CGO_ENABLED=1 and CGO_ENABLED=0.
	rctx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"crates/cli/src":          {"rust": {}},
			"crates/cli/src/commands": {"rust": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"crates/cli/src/main.rs":                 {Path: "crates/cli/src/main.rs", ModulePath: "crates/cli/src", Language: "rust"},
			"crates/cli/src/commands/mod.rs":         {Path: "crates/cli/src/commands/mod.rs", ModulePath: "crates/cli/src/commands", Language: "rust"},
			"crates/cli/src/commands/hooks.rs":       {Path: "crates/cli/src/commands/hooks.rs", ModulePath: "crates/cli/src/commands", Language: "rust"},
			"crates/cli/src/commands/claude_hook.rs": {Path: "crates/cli/src/commands/claude_hook.rs", ModulePath: "crates/cli/src/commands", Language: "rust"},
			"crates/cli/src/commands/setup.rs":       {Path: "crates/cli/src/commands/setup.rs", ModulePath: "crates/cli/src/commands", Language: "rust"},
		},
	}
	initResolveIndexes(&rctx)

	claudeCand := candidateNode{UID: "c1", Path: "crates/cli/src/commands/claude_hook.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: true, ModulePath: "crates/cli/src/commands"}
	hooksCand := candidateNode{UID: "c2", Path: "crates/cli/src/commands/hooks.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: false, ModulePath: "crates/cli/src/commands"}

	mainMeta := fileResolveMeta{Path: "crates/cli/src/main.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "crates/cli/src"}
	if !candidateMatchesImport(mainMeta, claudeCand, "commands::claude_hook", rctx) {
		t.Errorf("commands::claude_hook should match claude_hook.rs")
	}
	if candidateMatchesImport(mainMeta, hooksCand, "commands::claude_hook", rctx) {
		t.Errorf("commands::claude_hook must NOT match sibling hooks.rs")
	}

	setupMeta := fileResolveMeta{Path: "crates/cli/src/commands/setup.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "crates/cli/src/commands"}
	if !candidateMatchesImport(setupMeta, claudeCand, "super::claude_hook", rctx) {
		t.Errorf("super::claude_hook from setup.rs should match claude_hook.rs")
	}
	if candidateMatchesImport(setupMeta, hooksCand, "super::claude_hook", rctx) {
		t.Errorf("super::claude_hook from setup.rs must NOT match sibling hooks.rs")
	}

	// Barrel hop resolution also works in pure-Go unit mode (CGO_ENABLED=0 and CGO_ENABLED=1).
	barrelCtx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"src":       {"typescript": {}},
			"src/icons": {"typescript": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"src/app.tsx":            {Path: "src/app.tsx", ModulePath: "src", Language: "typescript"},
			"src/icons/index.ts":     {Path: "src/icons/index.ts", ModulePath: "src/icons", Language: "typescript"},
			"src/icons/InfoIcon.tsx": {Path: "src/icons/InfoIcon.tsx", ModulePath: "src/icons", Language: "typescript"},
			"src/icons/Other.tsx":    {Path: "src/icons/Other.tsx", ModulePath: "src/icons", Language: "typescript"},
		},
		barrelReexports: map[string][]barrelReexport{
			"src/icons/index.ts": {{target: "./InfoIcon.tsx", exportedName: "InfoIcon", origName: "InfoIcon"}},
		},
	}
	initResolveIndexes(&barrelCtx)
	appMeta := fileResolveMeta{Path: "src/app.tsx", Language: "typescript", Extractor: ExtractorLexical, ModulePath: "src"}
	infoCand := candidateNode{UID: "i1", Path: "src/icons/InfoIcon.tsx", Name: "InfoIcon", Kind: "function", Language: "typescript", Exported: true, ModulePath: "src/icons"}
	otherCand := candidateNode{UID: "i2", Path: "src/icons/Other.tsx", Name: "InfoIcon", Kind: "function", Language: "typescript", Exported: false, ModulePath: "src/icons"}
	if !candidateMatchesImport(appMeta, infoCand, "./icons/index.ts", barrelCtx) {
		t.Errorf("barrel ./icons/index.ts should match InfoIcon.tsx")
	}
	if candidateMatchesImport(appMeta, otherCand, "./icons/index.ts", barrelCtx) {
		t.Errorf("barrel ./icons/index.ts must NOT match sibling Other.tsx")
	}
	if candidateMatchesImport(appMeta, otherCand, "./icons", barrelCtx) {
		t.Errorf("barrel ./icons with explicit reexport must NOT match unexported sibling Other.tsx")
	}
}

func Test13584BarrelWildcardShadowedByLocalExport(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for barrel wildcard shadowing")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/a.ts":   `export function f() { return 1; }`,
		"src/bar.ts": "export * from './a';\nexport function f() { return 2; }\n",
		"src/app.ts": "import { f } from './bar';\nexport function run() { return f(); }\n",
	})
	assert13584Callers(t, store, "src/bar.ts:function:f", []string{"run"})
	assert13584Callers(t, store, "src/a.ts:function:f", nil)
}

func Test13584ExpandImportAffectedCallersBarrelOnly(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for barrel re-export propagation")
	}
	ctx := context.Background()
	store, repoDir := index13584Repo(t, map[string]string{
		"src/leaf.ts":     `export function leaf() { return 1; }`,
		"src/mid.ts":      "import './leaf';\nexport function mid() { return 1; }\n",
		"src/top.ts":      "import { mid } from './mid';\nexport function top() { return mid(); }\n",
		"src/barrel.ts":   `export * from './leaf';`,
		"src/consumer.ts": "import { leaf } from './barrel';\nexport function use() { return leaf(); }\n",
	})
	writeTestFile(t, repoDir, "src/leaf.ts", `export function leaf() { return 2; }`)
	stats, err := store.IndexWorktree(ctx, IndexOptions{WorktreeRoot: repoDir})
	if err != nil {
		t.Fatalf("incremental IndexWorktree: %v", err)
	}
	if stats.AffectedFiles != 4 {
		t.Errorf("AffectedFiles = %d, want 4 (leaf, mid, barrel, consumer; excluding non-barrel transitive src/top.ts)", stats.AffectedFiles)
	}
}
