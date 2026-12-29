# eshu-local

Zero-Docker local SQLite code-graph engine for single-machine and
coding-agent workflows.

`eshu-local` indexes a git worktree into an embedded SQLite graph
(pure-Go `go/ast` for Go, tree-sitter AST extraction for 12 languages
under CGO, structural lexical extraction without CGO), evaluates
per-scope exact dead code, and keeps the index fresh with git hooks.

## Commands

- `eshu-local index` — index a worktree (incremental by default).
- `eshu-local dead-code` — evaluate exact dead code over the local graph.
- `eshu-local hooks install|snippet` — git auto-refresh hooks and MCP client snippets.
- `eshu-local mcp` — stdio MCP serving (Phase 2, via `eshu-mcp/localmcp`).
- `eshu-local version` — print the version.

## Build

```sh
CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go build ./cmd/eshu-local
CGO_ENABLED=0 go build ./cmd/eshu-local
```

## Verify

```sh
make ci
```

## Documentation

- [Telemetry reference](docs/reference/telemetry.md) — canonical `stderr` JSON logging, `stdout` purity, `localgraph` events, and local CLI telemetry scope.
- [Contributing](CONTRIBUTING.md) — local gates, CGO vs non-CGO builds, boundary rules, and CI expectations.
- [Agent rules](AGENTS.md) — module boundaries, file caps, and verification requirements.
