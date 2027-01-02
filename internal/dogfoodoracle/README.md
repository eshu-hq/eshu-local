# `internal/dogfoodoracle`

Go-native **Ground-Truth Oracle Verification Suite** for `eshu-local`.

Every test builds and executes the real `eshu-local` binary in an isolated temporary `ESHU_HOME`, verifying CLI output, SQLite schema-v2 persistence, and raw stdio JSON-RPC 2.0 MCP responses against independent ground-truth oracles built from `git`, `go/ast`, `go/scanner`, `go/types`, and `golang.org/x/tools/go/packages`.

## Oracle Matrix

| Oracle | Domain | Independent Ground Truth | Files |
|---|---|---|---|
| **1** | File discovery & unsupported-extension accounting | `git ls-files` + `defaultPrunedDirs` (`src/**/build/` preserved) + `>1 MiB` skip + extension classifier (incl. `.mts`/`.cts`) | `oracle_discovery.go`, `oracle_discovery_test.go` |
| **2** | `find_symbol` declaration parity | `go/ast` declaration dumper (multi-module `go.mod`) + CGO JS/TS object-literal methods | `oracle_discovery.go`, `oracle_discovery_test.go` |
| **3** | `get_callers`, `get_callees`, `find_function_call_chain` | `go/packages` + `go/types` (`Uses`/`Selections`), root-module `"."`, `file:*` init, zero closure-collapse, zero `prod -> *_test.go` / cross-pkg `test -> test` fake edges | `oracle_callgraph.go`, `oracle_callgraph_test.go` |
| **4** | `detect_changes` git-diff blast radius | `git diff -U0` hunk spans + `go/ast` enclosing symbols + SQLite reverse caller reachability to `*_test.go` across unstaged, `staged=true`, `base_ref`, `include_untracked=true` | `oracle_changes_deadcode.go`, `oracle_changes_deadcode_test.go` |
| **5** | `find_dead_code` MCP vs CLI `--go-typecheck` | `go/scanner` + `go/ast` blocker scanner (skipping raw-string directives) across clean, blocked, raw-string, whole-worktree, test-only (CLI exact; MCP `derived` carve-out tracked in `eshu-hq/eshu-mcp#193`), and mixed Go+TS/YAML scopes | `oracle_changes_deadcode.go`, `oracle_changes_deadcode_test.go` |
| **6** | Dirty-tree lifecycle, hooks & CGO/NoCGO swap | Freshness transitions, `file_exactness` retraction on edited + untouched re-resolved caller files, fenced `hooks install` + `core.hooksPath` containment, CGO <-> NoCGO re-extraction | `oracle_lifecycle_stdio.go`, `oracle_lifecycle_stdio_test.go` |
| **7** | Stdio framing, surfaces & byte budgets | Pure JSON-RPC stdout under `ESHU_LOG_LEVEL=debug`, `>4 MiB` line `-32700`, `core_router`/`router`/`full`, `structured`/`dual`, `get_repo_map <= 6,000 B`, oversized `find_symbol` (`<= 65,536 B`, `truth.truncated=true`, `truth.level="partial"`) and `find_dead_code` (`<= 65,536 B`, `data.truncated=true`, `exactness_certified=false`; `truth.truncated`/`partial` tracked in `eshu-hq/eshu-mcp#193`) + disjoint `next_offset` pagination | `oracle_lifecycle_stdio.go`, `oracle_lifecycle_stdio_test.go` |
| **8** | SCIP precedence & exactness | `scip > compiler_go > heuristic`, canonical SCIP v0.10 fixture + synthetic wire SCIP, `exact` iff `all_hops_scip`, mixed chain `derived`, definition-only SCIP non-certification | `oracle_callgraph.go`, `oracle_scip_test.go` |

## Running

### Deterministic CI Mode (CGO and NoCGO)

```bash
make oracle
# or directly:
CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go test -count=1 ./internal/dogfoodoracle/...
CGO_ENABLED=0 go test -count=1 ./internal/dogfoodoracle/...
```

### Opt-In Real Multi-Repo Corpus Mode

Runs Oracles 1, 2, 3, 5, and 7 strictly read-only against available sibling repositories (`eshu-local`, `eshu-mcp`, `eshu-sdk`, `eshu-api`, `eshu-console`, `eshu-website`, `eshu-deploy`, `eshu`) using an isolated temporary `ESHU_HOME` (and disposable `git clone --shared` copies where needed):

```bash
make oracle-corpus ESHU_ORACLE_CORPUS_DIR=/path/to/personal-repos
```

When `ESHU_ORACLE_CORPUS_DIR` is unset, `TestCorpusGroundTruthOracles` skips cleanly so CI remains 100% deterministic.
