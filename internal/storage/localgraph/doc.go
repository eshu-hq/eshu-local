// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package localgraph provides an embedded SQLite local code-graph store and
// O(changed files) incremental indexer keyed by git common-dir and worktree
// root under the eshu home data root. Go files always use pure-Go go/ast;
// non-Go languages use direct go-tree-sitter AST extraction under CGO_ENABLED=1
// (with per-language differential parity tracking via
// ParityProvenTreeSitterLanguages) and fall back to the pure-Go lexical
// extractor under CGO_ENABLED=0. Astro components (.astro, language "astro")
// are split by the pure-Go astro subpackage into identified frontmatter and
// <script> regions extracted individually on line-preserving masked TypeScript
// buffers so declarations and references carry their originating region
// (isolating each <script> block from frontmatter/template and other <script>
// blocks during resolution), get one "component" node per file, and persist
// unanalyzable regions as skipped_source_file exactness_blockers rows folded
// into the skipped_file_blockers meta row.
// JS/TS barrel re-exports are encoded without schema changes as IMPORTS
// raw_refs with reexport: qualifiers and resolved with cycle detection up to
// 4 hops (export { default as Alias } matches same-named default declarations;
// export * as ns namespace re-exports are not barrel-followed).
//
// Core owns the write/index/SCIP/compiler-exact surface
// (ResolveWorktreeIdentity, Open, IndexWorktree, IngestSCIP, AnalyzeGo,
// EvaluateDeadCode, WorktreeRoot, Close) and the rebuildable SQLite schema
// (SchemaVersion 2, including the cascade-owned file_exactness,
// exactness_blockers, and symbol_roots tables); read-only coding-agent query
// handlers live in eshu-mcp.
//
// Store.AnalyzeGo commits go/types + combined SSA/RTA + workspace-only
// go/types interface-dispatch edges with resolution_method compiler_go
// (ResolutionCompilerGo) and concrete-to-interface EdgeKindImplements edges
// under strict scip > compiler_go > heuristic write precedence.
// Store.EvaluateDeadCode projects the normalized tables inside a single
// read-only SQLite WAL transaction into the shared
// github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode certifier, which
// promotes a scope to exact truth only when every in-scope file carries fresh
// compiler_go/scip coverage with zero blockers. The pure Go type-checking
// engine lives in the gotypecheck subpackage.
// External eshu-mcp readers must tolerate schema version 2.
package localgraph
