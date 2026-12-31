# Getting Started with `eshu-local`

`eshu-local` indexes any local git worktree into an embedded SQLite code graph and answers structural queries over the CLI or stdio MCP with no Docker, PostgreSQL, or Neo4j required.

## 1. Install or Build

Build from source (Go 1.26+):

```sh
# Recommended: CGO build enables tree-sitter AST extraction for 12+ languages
CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go build -o eshu-local ./cmd/eshu-local

# Pure-Go alternative (no C compiler required; uses go/ast + lexical fallback)
CGO_ENABLED=0 go build -o eshu-local ./cmd/eshu-local
```

Or download a signed release binary for Linux or macOS from GitHub Releases and verify its checksum (`SHA256SUMS`) and Sigstore bundle (`*.sigstore.json`).

## 2. Index and Query a Worktree

Run from inside any git repository (or pass `--worktree /path/to/repo`):

```sh
eshu-local index                      # Incremental SQLite index (add --full to rebuild)
eshu-local dead-code --json           # Evaluate per-scope dead code over the local graph
eshu-local mcp                        # Serve the graph to coding agents over stdio MCP
```

For compiler-exact Go call edges and dead-code certification, add `--go-typecheck`:

```sh
eshu-local index --go-typecheck
eshu-local dead-code --go-typecheck
```

You can also ingest an existing SCIP index file after structural indexing:

```sh
eshu-local index --scip index.scip
```

## 3. Connect a Coding Agent over Stdio MCP

Generate a ready-to-paste client configuration snippet for Claude, Codex, or Antigravity:

```sh
eshu-local hooks snippet --client claude
eshu-local hooks snippet --client codex
eshu-local hooks snippet --client antigravity
```

By default `eshu-local mcp` exposes the `core_router` tool surface and refreshes the local index automatically before answering tool calls (`--auto-index=true`). Pass `--surface full` to advertise every local domain tool directly.

## 4. Keep the Index Fresh Automatically

Install lightweight `post-commit` and `post-checkout` git hooks so incremental refreshes run automatically as you commit or switch branches:

```sh
eshu-local hooks install              # Pass --dry-run to preview, --uninstall to remove
```

## Storage & Diagnostics

- The embedded SQLite database is stored under `${ESHU_HOME:-~/.eshu}` (scoped per worktree).
- Structured diagnostics are written as canonical JSON to `stderr`, keeping `stdout` clean for CLI output and MCP JSON-RPC frames. Set `ESHU_LOG_LEVEL=info` for verbose indexing logs. See [docs/reference/telemetry.md](reference/telemetry.md).
