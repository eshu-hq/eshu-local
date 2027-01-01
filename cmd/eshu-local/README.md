# eshu-local

Zero-Docker embedded SQLite code-graph CLI.

Install a release binary with `scripts/install.sh` (see the repository
[README](../../README.md) Quickstart). Then run the commands below from a
git worktree.

Commands:

- `eshu-local index` — index a worktree into the local SQLite code graph.
- `eshu-local dead-code` — list per-scope dead-code candidates with a truth label (`derived` by default; `--go-typecheck` can certify Go code `exact`).
- `eshu-local hooks install|snippet` — git auto-refresh hooks and MCP client snippets.
- `eshu-local mcp` — in-process stdio MCP server via `eshu-mcp/localmcp` (auto-index refresh calls `localgraph.Store.IndexWorktree` in-process).
- `eshu-local version` — print the version.

## Logging

Diagnostics are written as canonical `eshu-sdk` structured JSON records to
`stderr` (`service_name="eshu-local"`, `service_namespace="eshu"`), keeping
`stdout` clean for CLI output and stdio MCP JSON-RPC frames. The default level
is `WARN` and can be adjusted with `ESHU_LOG_LEVEL` (`info`, `warn`, `error`).
See [docs/reference/telemetry.md](../../docs/reference/telemetry.md).
