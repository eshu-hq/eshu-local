# Getting Started with `eshu-local`

`eshu-local` indexes any local git worktree into an embedded SQLite code graph and answers structural queries over the CLI or stdio MCP with no Docker, PostgreSQL, or Neo4j required.

## 1. Install or Build

Install the SHA256-verified release binary (Linux and macOS, `x86_64` and `arm64`). No Docker, repository clone, or Go toolchain is required:

```sh
curl -fsSL https://raw.githubusercontent.com/eshu-hq/eshu-local/main/scripts/install.sh \
  | ESHU_LOCAL_VERSION=v0.1.0 sh
export PATH="$HOME/.local/bin:$PATH"
eshu-local version
```

The installer downloads `eshu-local-<os>-<arch>` from GitHub Releases and refuses to install if `SHA256SUMS` does not match. Pin a different tag with `ESHU_LOCAL_VERSION`, or set `ESHU_LOCAL_INSTALL_DIR` to choose another destination.

Build from source (Go 1.26+). Use the CGO build for tree-sitter AST extraction across 12+ languages, or the `CGO_ENABLED=0` pure-Go build (`go/ast` plus lexical fallback, no C compiler required):

```sh
CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go build -o eshu-local ./cmd/eshu-local
```

```sh
CGO_ENABLED=0 go build -o eshu-local ./cmd/eshu-local
```

Release binaries are also published with a Sigstore bundle (`*.sigstore.json`) if you want to verify the signature yourself after download.

## 2. Index and Query a Worktree

Run from inside any git repository (or pass `--worktree /path/to/repo`):

```sh
eshu-local index
eshu-local dead-code --json
eshu-local mcp
```

`eshu-local index` runs an incremental SQLite index (add `--full` to rebuild), `eshu-local dead-code --json` lists dead-code candidates with a truth label (`derived` by default), and `eshu-local mcp` serves the graph to coding agents over stdio MCP.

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

Install lightweight `post-commit` and `post-checkout` git hooks so incremental refreshes run automatically as you commit or switch branches (pass `--dry-run` to preview, `--uninstall` to remove):

```sh
eshu-local hooks install
```

## 5. Scale up to the org-scale Eshu stack

`eshu-local` is the laptop path: one worktree, embedded SQLite, no servers. When a team needs shared search across many repositories, collectors, or a hosted API, deploy the org-scale stack from [eshu-deploy](https://github.com/eshu-hq/eshu-deploy). That stack stores the graph in PostgreSQL and Neo4j.

## Storage & Diagnostics

- The embedded SQLite database is stored under `${ESHU_HOME:-~/.eshu}` (scoped per worktree).
- Structured diagnostics are written as canonical JSON to `stderr`, keeping `stdout` clean for CLI output and MCP JSON-RPC frames. Set `ESHU_LOG_LEVEL=info` for verbose indexing logs. See [docs/reference/telemetry.md](reference/telemetry.md).
