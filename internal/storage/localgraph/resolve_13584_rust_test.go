// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import "testing"

func Test13584RustMultiCrateAndFileModReexport(t *testing.T) {
	if nonGoExtractorForLanguage("rust") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for Rust module-qualified call extraction")
	}

	t.Run("multi_crate_mod_rs_reexport_not_pinned_to_other_crate", func(t *testing.T) {
		store, _ := index13584Repo(t, map[string]string{
			"crates/a/src/config.rs": `pub fn other() {}`,
			"crates/b/src/config/mod.rs": `
pub mod loader;
pub use loader::load;
`,
			"crates/b/src/config/loader.rs": `pub fn load() {}`,
			"crates/b/src/main.rs": `
mod config;
pub fn call_rel() {
    config::load();
}
pub fn call_crate() {
    crate::config::load();
}
`,
		})

		assert13584Callers(t, store, "crates/b/src/config/loader.rs:function:load", []string{"call_rel", "call_crate"})
	})

	t.Run("multi_crate_collision_drops_as_ambiguous", func(t *testing.T) {
		store, _ := index13584Repo(t, map[string]string{
			"crates/a/src/config.rs": `pub fn load() {}`,
			"crates/b/src/config/mod.rs": `
pub mod loader;
pub use loader::load;
`,
			"crates/b/src/config/loader.rs": `pub fn load() {}`,
			"crates/b/src/main.rs": `
mod config;
pub fn call_rel() {
    config::load();
}
pub fn call_crate() {
    crate::config::load();
}
`,
		})

		assert13584Callers(t, store, "crates/a/src/config.rs:function:load", nil)
		assert13584Callers(t, store, "crates/b/src/config/loader.rs:function:load", nil)
	})

	t.Run("file_module_pub_use_reexport_and_exported_collision", func(t *testing.T) {
		store, _ := index13584Repo(t, map[string]string{
			"src/main.rs": `
mod commands;
pub fn call_rel() {
    commands::claude_hook::reexported_fn();
    commands::claude_hook::install_hook();
    commands::claude_hook::private_only();
}
pub fn call_crate() {
    crate::commands::claude_hook::reexported_fn();
    crate::commands::claude_hook::install_hook();
}
`,
			"src/commands/mod.rs": `
pub mod claude_hook;
pub mod setup;
pub fn from_mod() {
    self::claude_hook::reexported_fn();
    self::claude_hook::install_hook();
}
`,
			"src/commands/claude_hook.rs": `
pub mod helpers;
pub use self::helpers::reexported_fn;
pub fn install_hook() {}
`,
			"src/commands/claude_hook/helpers.rs": `
pub fn reexported_fn() {}
pub fn install_hook() {}
fn private_only() {}
`,
			"src/commands/setup.rs": `
pub fn run_setup() {
    super::claude_hook::reexported_fn();
    super::claude_hook::install_hook();
    super::claude_hook::private_only();
}
`,
		})

		assert13584Callers(t, store, "src/commands/claude_hook/helpers.rs:function:reexported_fn", []string{"from_mod", "run_setup", "call_rel", "call_crate"})
		assert13584Callers(t, store, "src/commands/claude_hook.rs:function:install_hook", []string{"from_mod", "run_setup", "call_rel", "call_crate"})
		assert13584Callers(t, store, "src/commands/claude_hook/helpers.rs:function:install_hook", nil)
		assert13584Callers(t, store, "src/commands/claude_hook/helpers.rs:function:private_only", nil)
	})

	t.Run("private_mod_rs_does_not_shadow_pub_use_reexport", func(t *testing.T) {
		store, _ := index13584Repo(t, map[string]string{
			"src/commands/mod.rs": `
fn run_cmd() {}
pub mod sub;
pub use sub::run_cmd;
`,
			"src/commands/sub.rs": `pub fn run_cmd() {}`,
			"src/main.rs": `
mod commands;
pub fn call_rel() {
    commands::run_cmd();
}
pub fn call_crate() {
    crate::commands::run_cmd();
}
`,
		})

		assert13584Callers(t, store, "src/commands/sub.rs:function:run_cmd", []string{"call_rel", "call_crate"})
		assert13584Callers(t, store, "src/commands/mod.rs:function:run_cmd", nil)
	})

	t.Run("descendant_crate_path_sees_ancestor_private_item_mod_rs_and_file_mod", func(t *testing.T) {
		storeMod, _ := index13584Repo(t, map[string]string{
			"src/commands/mod.rs": `
pub mod setup;
pub mod sub;
fn priv_helper() {}
`,
			"src/commands/setup.rs": `
pub fn from_child() {
    crate::commands::priv_helper();
}
`,
			"src/commands/sub/deep.rs": `
pub fn from_grandchild() {
    crate::commands::priv_helper();
}
`,
			"src/main.rs": `
mod commands;
pub fn from_main() {
    commands::priv_helper();
    crate::commands::priv_helper();
}
`,
		})
		assert13584Callers(t, storeMod, "src/commands/mod.rs:function:priv_helper", []string{"from_child", "from_grandchild"})

		storeFile, _ := index13584Repo(t, map[string]string{
			"src/commands.rs": `
pub mod setup;
pub mod sub;
fn priv_helper() {}
`,
			"src/commands/setup.rs": `
pub fn from_child() {
    crate::commands::priv_helper();
}
`,
			"src/commands/sub/deep.rs": `
pub fn from_grandchild() {
    crate::commands::priv_helper();
}
`,
			"src/main.rs": `
mod commands;
pub fn from_main() {
    commands::priv_helper();
    crate::commands::priv_helper();
}
`,
		})
		assert13584Callers(t, storeFile, "src/commands.rs:function:priv_helper", []string{"from_child", "from_grandchild"})
	})

	t.Run("use_super_parent_and_relative_visibility", func(t *testing.T) {
		storeFile, _ := index13584Repo(t, map[string]string{
			"crates/cli/src/lib.rs":                  `pub fn helper() {}`,
			"crates/cli/src/missing.rs":              `pub fn escaped_fn() {}`,
			"crates/cli/src/commands.rs":             "pub mod claude_hook;\npub mod setup;\npub fn parent_fn() {}\nfn priv_helper() {}\n",
			"crates/cli/src/commands/claude_hook.rs": `fn private_in_file() {}`,
			"crates/cli/src/commands/setup.rs": `
use super::parent_fn;
use super::super::helper;
pub fn run_setup() {
    parent_fn();
    helper();
    super::priv_helper();
    super::claude_hook::private_in_file();
    super::missing::escaped_fn();
}
`,
		})
		const setupFileFn = "crates/cli/src/commands/setup.rs:function:run_setup"
		assert13584EdgeCount(t, storeFile, setupFileFn, "crates/cli/src/commands.rs:function:parent_fn", EdgeKindCalls, ResolutionImportBinding, 1)
		assert13584EdgeCount(t, storeFile, setupFileFn, "crates/cli/src/lib.rs:function:helper", EdgeKindCalls, ResolutionImportBinding, 1)
		assert13584EdgeCount(t, storeFile, setupFileFn, "crates/cli/src/commands.rs:function:priv_helper", EdgeKindCalls, ResolutionImportBinding, 1)
		assert13584EdgeCount(t, storeFile, setupFileFn, "crates/cli/src/commands/claude_hook.rs:function:private_in_file", EdgeKindCalls, "", 0)
		assert13584EdgeCount(t, storeFile, setupFileFn, "crates/cli/src/missing.rs:function:escaped_fn", EdgeKindCalls, "", 0)

		storeMod, _ := index13584Repo(t, map[string]string{
			"src/lib.rs":                  `pub fn helper() {}`,
			"src/missing.rs":              `pub fn escaped_fn() {}`,
			"src/commands/mod.rs":         "pub mod claude_hook;\npub mod setup;\npub fn parent_fn() {}\nfn priv_helper() {}\n",
			"src/commands/claude_hook.rs": `fn private_in_file() {}`,
			"src/other/mod.rs":            "pub fn from_other() {\n    super::commands::priv_helper();\n}\n",
			"src/commands/setup.rs": `
use super::parent_fn;
use super::super::helper;
pub fn run_setup() {
    parent_fn();
    helper();
    super::priv_helper();
    super::claude_hook::private_in_file();
    super::missing::escaped_fn();
}
`,
		})
		const setupModFn = "src/commands/setup.rs:function:run_setup"
		assert13584EdgeCount(t, storeMod, setupModFn, "src/commands/mod.rs:function:parent_fn", EdgeKindCalls, ResolutionImportBinding, 1)
		assert13584EdgeCount(t, storeMod, setupModFn, "src/lib.rs:function:helper", EdgeKindCalls, ResolutionImportBinding, 1)
		assert13584EdgeCount(t, storeMod, setupModFn, "src/commands/mod.rs:function:priv_helper", EdgeKindCalls, ResolutionImportBinding, 1)
		assert13584EdgeCount(t, storeMod, setupModFn, "src/commands/claude_hook.rs:function:private_in_file", EdgeKindCalls, "", 0)
		assert13584EdgeCount(t, storeMod, "src/other/mod.rs:function:from_other", "src/commands/mod.rs:function:priv_helper", EdgeKindCalls, "", 0)
		assert13584EdgeCount(t, storeMod, setupModFn, "src/missing.rs:function:escaped_fn", EdgeKindCalls, "", 0)
	})
}

func Test13584RustMultiCrateAndFileModReexportUnit(t *testing.T) {
	// Pure-Go coverage under both CGO_ENABLED=1 and CGO_ENABLED=0.
	wsCtx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"crates/a/src":        {"rust": {}},
			"crates/b/src":        {"rust": {}},
			"crates/b/src/config": {"rust": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"crates/a/src/config.rs":        {Path: "crates/a/src/config.rs", ModulePath: "crates/a/src", Language: "rust"},
			"crates/b/src/main.rs":          {Path: "crates/b/src/main.rs", ModulePath: "crates/b/src", Language: "rust"},
			"crates/b/src/config/mod.rs":    {Path: "crates/b/src/config/mod.rs", ModulePath: "crates/b/src/config", Language: "rust"},
			"crates/b/src/config/loader.rs": {Path: "crates/b/src/config/loader.rs", ModulePath: "crates/b/src/config", Language: "rust"},
		},
	}
	initResolveIndexes(&wsCtx)

	bMain := fileResolveMeta{Path: "crates/b/src/main.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "crates/b/src"}
	bLoad := candidateNode{UID: "b_load", Path: "crates/b/src/config/loader.rs", Name: "load", Kind: "function", Language: "rust", Exported: true, ModulePath: "crates/b/src/config"}
	aLoad := candidateNode{UID: "a_load", Path: "crates/a/src/config.rs", Name: "load", Kind: "function", Language: "rust", Exported: true, ModulePath: "crates/a/src"}

	for _, imp := range []string{"config", "crate::config"} {
		got, _, ok := resolveByImportBinding(bMain, []candidateNode{bLoad}, []string{imp}, true, wsCtx, "")
		if !ok || got.UID != bLoad.UID {
			t.Errorf("%s with only crate B load: got (%q, %v), want (%q, true)", imp, got.UID, ok, bLoad.UID)
		}
		if got, _, ok := resolveByImportBinding(bMain, []candidateNode{aLoad, bLoad}, []string{imp}, true, wsCtx, ""); ok {
			t.Errorf("%s with both crates defining load: expected ambiguous drop, got %q", imp, got.UID)
		}
	}

	reexpCtx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"src":                      {"rust": {}},
			"src/commands":             {"rust": {}},
			"src/commands/claude_hook": {"rust": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"src/main.rs":                         {Path: "src/main.rs", ModulePath: "src", Language: "rust"},
			"src/commands/mod.rs":                 {Path: "src/commands/mod.rs", ModulePath: "src/commands", Language: "rust"},
			"src/commands/claude_hook.rs":         {Path: "src/commands/claude_hook.rs", ModulePath: "src/commands", Language: "rust"},
			"src/commands/claude_hook/helpers.rs": {Path: "src/commands/claude_hook/helpers.rs", ModulePath: "src/commands/claude_hook", Language: "rust"},
			"src/commands/setup.rs":               {Path: "src/commands/setup.rs", ModulePath: "src/commands", Language: "rust"},
		},
	}
	initResolveIndexes(&reexpCtx)

	mainMeta := fileResolveMeta{Path: "src/main.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src"}
	setupMeta := fileResolveMeta{Path: "src/commands/setup.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/commands"}
	modMeta := fileResolveMeta{Path: "src/commands/mod.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/commands"}

	fileInstall := candidateNode{UID: "file_install", Path: "src/commands/claude_hook.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands"}
	subInstall := candidateNode{UID: "sub_install", Path: "src/commands/claude_hook/helpers.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands/claude_hook"}
	subReexp := candidateNode{UID: "sub_reexp", Path: "src/commands/claude_hook/helpers.rs", Name: "reexported_fn", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands/claude_hook"}
	subPriv := candidateNode{UID: "sub_priv", Path: "src/commands/claude_hook/helpers.rs", Name: "private_only", Kind: "function", Language: "rust", Exported: false, ModulePath: "src/commands/claude_hook"}

	cases := []struct {
		meta fileResolveMeta
		imp  string
	}{
		{mainMeta, "commands::claude_hook"},
		{mainMeta, "crate::commands::claude_hook"},
		{setupMeta, "super::claude_hook"},
		{modMeta, "self::claude_hook"},
	}
	for _, tc := range cases {
		if got, _, ok := resolveByImportBinding(tc.meta, []candidateNode{subReexp}, []string{tc.imp}, true, reexpCtx, ""); !ok || got.UID != subReexp.UID {
			t.Errorf("%s (%s) pub use re-export: got (%q, %v), want (%q, true)", tc.imp, tc.meta.Path, got.UID, ok, subReexp.UID)
		}
		if got, _, ok := resolveByImportBinding(tc.meta, []candidateNode{fileInstall, subInstall}, []string{tc.imp}, true, reexpCtx, ""); !ok || got.UID != fileInstall.UID {
			t.Errorf("%s (%s) file-over-submodule tie-break: got (%q, %v), want (%q, true)", tc.imp, tc.meta.Path, got.UID, ok, fileInstall.UID)
		}
		if got, _, ok := resolveByImportBinding(tc.meta, []candidateNode{subPriv}, []string{tc.imp}, true, reexpCtx, ""); ok {
			t.Errorf("%s (%s) private submodule fn must not resolve, got %q", tc.imp, tc.meta.Path, got.UID)
		}
	}

	// mod.rs dominates sibling subfile; lib.rs + main.rs in the same directory stay ambiguous.
	modRoot := candidateNode{UID: "mod_root", Path: "src/commands/mod.rs", Name: "run_cmd", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands"}
	subFile := candidateNode{UID: "sub_file", Path: "src/commands/setup.rs", Name: "run_cmd", Kind: "function", Language: "rust", Exported: true, ModulePath: "src/commands"}
	if got, ok := rustPreferredModuleRoot([]candidateNode{modRoot, subFile}); !ok || got.UID != modRoot.UID {
		t.Errorf("rustPreferredModuleRoot(mod.rs, setup.rs) = (%q, %v), want (%q, true)", got.UID, ok, modRoot.UID)
	}
	libRoot := candidateNode{UID: "lib_root", Path: "src/lib.rs", Name: "boot", Kind: "function", Language: "rust", Exported: true, ModulePath: "src"}
	mainRoot := candidateNode{UID: "main_root", Path: "src/main.rs", Name: "boot", Kind: "function", Language: "rust", Exported: true, ModulePath: "src"}
	if got, ok := rustPreferredModuleRoot([]candidateNode{libRoot, mainRoot}); ok {
		t.Errorf("rustPreferredModuleRoot(lib.rs, main.rs) should stay ambiguous, got %q", got.UID)
	}

	// Non-relative Rust lookups require Exported across files, and a private mod.rs root must not beat an exported submodule item.
	privModRoot := candidateNode{UID: "priv_mod_root", Path: "src/commands/mod.rs", Name: "run_cmd", Kind: "function", Language: "rust", Exported: false, ModulePath: "src/commands"}
	privFileMod := candidateNode{UID: "priv_file_mod", Path: "src/commands/claude_hook.rs", Name: "install_hook", Kind: "function", Language: "rust", Exported: false, ModulePath: "src/commands"}
	for _, imp := range []string{"commands", "crate::commands"} {
		if got, _, ok := resolveByImportBinding(mainMeta, []candidateNode{privModRoot, subFile}, []string{imp}, true, reexpCtx, ""); !ok || got.UID != subFile.UID {
			t.Errorf("%s private mod.rs vs exported subfile: got (%q, %v), want (%q, true)", imp, got.UID, ok, subFile.UID)
		}
	}
	if candidateMatchesImport(mainMeta, privFileMod, "commands::claude_hook", reexpCtx) {
		t.Errorf("non-relative commands::claude_hook must not match private claude_hook.rs item")
	}
	if got, ok := rustPreferredModuleRoot([]candidateNode{privModRoot, subFile}); ok {
		t.Errorf("rustPreferredModuleRoot(private mod.rs, exported subfile) must not let private root win, got %q", got.UID)
	}

	// Descendants may call private items in ancestor mod.rs or file-module via crate::,
	// while non-descendants (main.rs) and sibling private items remain invisible.
	privFileAncestor := candidateNode{UID: "priv_file_anc", Path: "src/commands.rs", Name: "priv_helper", Kind: "function", Language: "rust", Exported: false, ModulePath: "src"}
	privModAncestor := candidateNode{UID: "priv_mod_anc", Path: "src/commands/mod.rs", Name: "priv_helper", Kind: "function", Language: "rust", Exported: false, ModulePath: "src/commands"}
	privSibling := candidateNode{UID: "priv_sib", Path: "src/commands/other.rs", Name: "priv_helper", Kind: "function", Language: "rust", Exported: false, ModulePath: "src/commands"}
	deepMeta := fileResolveMeta{Path: "src/commands/sub/deep.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/commands/sub"}
	for _, anc := range []candidateNode{privModAncestor, privFileAncestor} {
		for _, desc := range []fileResolveMeta{setupMeta, deepMeta} {
			if !candidateMatchesImport(desc, anc, "crate::commands", reexpCtx) {
				t.Errorf("%s calling crate::commands should see private ancestor %s", desc.Path, anc.Path)
			}
		}
		for _, imp := range []string{"commands", "crate::commands"} {
			if candidateMatchesImport(mainMeta, anc, imp, reexpCtx) {
				t.Errorf("src/main.rs calling %s must not see private ancestor %s", imp, anc.Path)
			}
		}
	}
	if candidateMatchesImport(setupMeta, privSibling, "crate::commands", reexpCtx) {
		t.Errorf("src/commands/setup.rs calling crate::commands must not see private sibling %s", privSibling.Path)
	}

	// Relative super:: / super::super:: imports and visibility boundaries.
	otherModMeta := fileResolveMeta{Path: "src/other/mod.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/other"}
	libHelper := candidateNode{UID: "lib_helper", Path: "src/lib.rs", Name: "helper", Kind: "function", Language: "rust", Exported: true, ModulePath: "src"}
	missingCand := candidateNode{UID: "missing_fn", Path: "src/missing.rs", Name: "escaped_fn", Kind: "function", Language: "rust", Exported: true, ModulePath: "src"}
	if !candidateMatchesImport(setupMeta, modRoot, "super::run_cmd", reexpCtx) {
		t.Errorf("setup.rs use super::run_cmd should match commands/mod.rs")
	}
	if !candidateMatchesImport(setupMeta, libHelper, "super::super::helper", reexpCtx) {
		t.Errorf("setup.rs use super::super::helper should match src/lib.rs")
	}
	if candidateMatchesImport(setupMeta, missingCand, "super::missing::escaped_fn", reexpCtx) {
		t.Errorf("setup.rs super::missing::escaped_fn must not match src/missing.rs")
	}
	if candidateMatchesImport(setupMeta, privFileMod, "super::claude_hook", reexpCtx) {
		t.Errorf("setup.rs super::claude_hook must not match private claude_hook.rs item")
	}
	if candidateMatchesImport(otherModMeta, privModAncestor, "super::commands", reexpCtx) {
		t.Errorf("other/mod.rs super::commands must not match private commands/mod.rs item")
	}
	if !candidateMatchesImport(setupMeta, privModAncestor, "super", reexpCtx) {
		t.Errorf("setup.rs super should still see private commands/mod.rs ancestor")
	}
	fileModCtx := resolveContext{
		indexedModules: map[string]map[string]struct{}{"src": {"rust": {}}, "src/commands": {"rust": {}}},
		indexedFiles: map[string]indexedFileEntry{
			"src/commands.rs":       {Path: "src/commands.rs", ModulePath: "src", Language: "rust"},
			"src/commands/setup.rs": {Path: "src/commands/setup.rs", ModulePath: "src/commands", Language: "rust"},
		},
	}
	initResolveIndexes(&fileModCtx)
	if !candidateMatchesImport(setupMeta, privFileAncestor, "super::priv_helper", fileModCtx) {
		t.Errorf("setup.rs use super::priv_helper should see private commands.rs ancestor")
	}
}

func Test13584ExplicitJSTSDirImportResolvesIndex(t *testing.T) {
	if nonGoExtractorForLanguage("typescript") != ExtractorTreeSitter {
		t.Skip("CGO tree-sitter extractor required for JS/TS AST extraction")
	}
	store, _ := index13584Repo(t, map[string]string{
		"src/icons.ts":       `export function indexOnly() { return 1; }`,
		"src/icons/index.ts": `export function indexOnly() { return 2; }`,
		"src/icons/consumer.ts": `
import { indexOnly } from '.';
export function fromDot() { return indexOnly(); }
`,
		"src/icons/sub/deep.ts": `
import { indexOnly } from '..';
export function fromDotDot() { return indexOnly(); }
`,
	})

	assert13584EdgeCount(t, store, "src/icons/consumer.ts:function:fromDot", "src/icons/index.ts:function:indexOnly", EdgeKindCalls, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "src/icons/sub/deep.ts:function:fromDotDot", "src/icons/index.ts:function:indexOnly", EdgeKindCalls, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "src/icons/consumer.ts:function:fromDot", "src/icons.ts:function:indexOnly", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "src/icons/sub/deep.ts:function:fromDotDot", "src/icons.ts:function:indexOnly", EdgeKindCalls, "", 0)
	assert13584EdgeCount(t, store, "file:src/icons/consumer.ts", "module:src/icons", EdgeKindImports, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "file:src/icons/sub/deep.ts", "module:src/icons", EdgeKindImports, ResolutionImportBinding, 1)
	assert13584EdgeCount(t, store, "file:src/icons/consumer.ts", "module:src", EdgeKindImports, "", 0)
	assert13584EdgeCount(t, store, "file:src/icons/sub/deep.ts", "module:src", EdgeKindImports, "", 0)
}

func Test13584ExplicitJSTSDirImportUnit(t *testing.T) {
	ctx := resolveContext{
		indexedModules: map[string]map[string]struct{}{
			"src":           {"typescript": {}},
			"src/icons":     {"typescript": {}},
			"src/icons/sub": {"typescript": {}},
		},
		indexedFiles: map[string]indexedFileEntry{
			"src/icons.ts":          {Path: "src/icons.ts", ModulePath: "src", Language: "typescript"},
			"src/icons/index.ts":    {Path: "src/icons/index.ts", ModulePath: "src/icons", Language: "typescript"},
			"src/icons/consumer.ts": {Path: "src/icons/consumer.ts", ModulePath: "src/icons", Language: "typescript"},
			"src/icons/sub/deep.ts": {Path: "src/icons/sub/deep.ts", ModulePath: "src/icons/sub", Language: "typescript"},
		},
	}
	initResolveIndexes(&ctx)

	siblingCand := candidateNode{UID: "sib", Path: "src/icons.ts", Name: "indexOnly", Kind: "function", Language: "typescript", Exported: true, ModulePath: "src"}
	indexCand := candidateNode{UID: "idx", Path: "src/icons/index.ts", Name: "indexOnly", Kind: "function", Language: "typescript", Exported: true, ModulePath: "src/icons"}
	cases := []struct {
		meta fileResolveMeta
		imp  string
	}{
		{fileResolveMeta{Path: "src/icons/consumer.ts", Language: "typescript", Extractor: ExtractorLexical, ModulePath: "src/icons"}, "."},
		{fileResolveMeta{Path: "src/icons/sub/deep.ts", Language: "typescript", Extractor: ExtractorLexical, ModulePath: "src/icons/sub"}, ".."},
		{fileResolveMeta{Path: "src/app.ts", Language: "typescript", Extractor: ExtractorLexical, ModulePath: "src"}, "./icons/"},
	}
	for _, tc := range cases {
		if !candidateMatchesImport(tc.meta, indexCand, tc.imp, ctx) {
			t.Errorf("%s (%s) should match src/icons/index.ts", tc.imp, tc.meta.Path)
		}
		if candidateMatchesImport(tc.meta, siblingCand, tc.imp, ctx) {
			t.Errorf("%s (%s) must not match sibling file src/icons.ts", tc.imp, tc.meta.Path)
		}
		if mod, ok := matchImportToModule(tc.meta, tc.imp, ctx); !ok || mod != "src/icons" {
			t.Errorf("matchImportToModule(%s, %s) = (%q, %v), want (%q, true)", tc.meta.Path, tc.imp, mod, ok, "src/icons")
		}
	}
}
