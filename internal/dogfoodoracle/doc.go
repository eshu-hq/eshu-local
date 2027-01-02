// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package dogfoodoracle implements the Go-native Ground-Truth Oracle
// Verification Suite for eshu-local.
//
// Each oracle constructs an independent ground-truth reference from standard
// Go tooling (git, go/ast, go/scanner, go/types, golang.org/x/tools/go/packages,
// and raw protobuf/JSON-RPC wire assertions) and compares it end-to-end against
// the compiled eshu-local binary (CLI commands, SQLite schema-v2 tables, and
// stdio MCP JSON-RPC responses).
//
// The suite covers eight oracles:
//   - Oracle 1: File discovery, pruning, >1 MiB skipping, and unsupported-extension accounting.
//   - Oracle 2: Declaration parity (go/ast and CGO JS/TS object-literal methods).
//   - Oracle 3: Call graph, traversal, call chains, closure-collapse, and test-fake isolation.
//   - Oracle 4: Git-diff blast radius (detect_changes) across unstaged, staged, base_ref, untracked.
//   - Oracle 5: Dead-code truth certification and blocker scanning (CLI vs MCP).
//   - Oracle 6: Dirty-tree freshness, auto-index exactness retraction, git hooks, and CGO/NoCGO swap.
//   - Oracle 7: Stdio JSON-RPC framing, surfaces, shapes, 6,000-byte repo-map and 64 KiB budgets.
//   - Oracle 8: SCIP precedence (scip > compiler_go > heuristic) and exactness promotion rules.
//
// Deterministic fixture tests run under both CGO_ENABLED=1 and CGO_ENABLED=0
// via `make oracle` (and automatically under `go test ./...`). Real multi-repo
// corpus verification is opt-in via ESHU_ORACLE_CORPUS_DIR and `make oracle-corpus`.
package dogfoodoracle
