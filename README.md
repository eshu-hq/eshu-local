# eshu-local

`eshu-local` is a zero-Docker code-graph engine that runs on your own
machine. Point it at a git worktree to index source code into a local
SQLite database, then query it from the command line or through a stdio
MCP server for coding agents. Everything stays on disk with no
containers or background daemons, and the index refreshes through git
hooks or automatically before MCP tool calls.

Full documentation for the Eshu project lives at
[docs.geteshu.com](https://docs.geteshu.com/).

## Quickstart

From any git worktree (after building or downloading `eshu-local`):

```sh
eshu-local index                      # Index the worktree into local SQLite
eshu-local dead-code                  # Query exact dead code from the CLI
eshu-local mcp                        # Serve the graph to coding agents over stdio MCP
```

See [docs/getting-started.md](docs/getting-started.md) for CGO/non-CGO builds, `--go-typecheck`/`--scip`, git hooks, and MCP client setup snippets.

## How it works

```mermaid
flowchart LR
    subgraph local["Your machine"]
        src["Git worktree"]
        idx["eshu-local index"]
        db[("Local SQLite code graph")]
        mcp["eshu-local mcp over stdio"]
        cli["eshu-local dead-code"]
        hooks["Git hooks keep index fresh"]
        src --> idx --> db
        db --> mcp
        db --> cli
        src --> hooks --> idx
    end
    agent["Coding agent or terminal"]
    agent -->|"MCP tool calls"| mcp
    agent -->|"CLI queries"| cli
```

Indexing uses pure-Go `go/ast` for Go and direct tree-sitter AST
extraction for twelve other languages (TypeScript/TSX, JavaScript/JSX,
Python, Rust, Java, Ruby, PHP, C, C++, C#, Kotlin, and Swift) when built
with CGO. Astro components (`.astro`) are split in pure Go and parsed
through the TypeScript extractor. Without CGO, non-Go languages fall
back to structural lexical extraction so a pure-Go build still works.
Optional SCIP ingestion (`--scip`) and compiler-exact Go type checking
(`--go-typecheck`) add compiler-grade edges on demand.

## Commands

- `eshu-local index` — index a worktree into the local SQLite code
  graph (incremental by default; accepts `--full`, `--scip`,
  `--go-typecheck`, `--json`, and `--quiet`).
- `eshu-local dead-code` — evaluate per-scope exact dead code over
  the local graph (accepts `--scope`, `--go-typecheck`, `--closed-world`,
  `--include-generated`, `--limit`, `--offset`, and `--json`).
- `eshu-local mcp` — serve the local graph to coding agents over
  stdio MCP, refreshing the index automatically before tool calls
  (accepts `--surface`, `--shape`, `--compact`, and `--auto-index`).
- `eshu-local hooks install` — install or remove (`--uninstall`)
  `post-commit` and `post-checkout` git hooks that refresh the index as
  you work (supports `--dry-run`, `--sync`, `--binary`, and
  `--allow-external-hooks-dir`).
- `eshu-local hooks snippet` — print a stdio MCP client configuration
  snippet (`--client claude|codex|antigravity`).
- `eshu-local version` — print the version.

Run any command with `--help` for full flag details. Commands accept
`--worktree` to target a specific directory and default to the current
working directory.

## Environment variables

- `ESHU_HOME` — overrides the per-user data root where local SQLite
  indexes are stored (`${ESHU_HOME}/local/codegraph/`); defaults to the
  platform user data directory.
- `ESHU_LOG_LEVEL` — controls structured JSON log verbosity on `stderr`
  (`debug` [emits `INFO` and above], `info`, `warn`/`warning`, `error`;
  defaults to `warn`).

## eshu-local, eshu-cli, and hosted Eshu

| Option | How you start it | Where the graph lives |
| --- | --- | --- |
| Standalone `eshu-local` | Run `eshu-local mcp` directly | Embedded SQLite on your machine |
| Via `eshu-cli` | Run `eshu local mcp` | Same embedded SQLite on your machine |
| Hosted Eshu | Connect to a deployed Eshu stack | PostgreSQL plus Neo4j on servers |

Use the standalone binary for the smallest footprint: build or install
`eshu-local` and point your MCP client at `eshu-local mcp`. Use
`eshu local mcp` through `eshu-cli` if you already drive the rest of
Eshu from the `eshu` command; both launch the same in-process stdio
server against the same embedded SQLite database. Hosted Eshu is the
shared deployment for teams querying across many repositories and
runtime systems in PostgreSQL and Neo4j.

## Build

```sh
CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go build ./cmd/eshu-local
CGO_ENABLED=0 go build ./cmd/eshu-local
```

The CGO build enables tree-sitter extractors. The `CGO_ENABLED=0` build
is supported and uses the pure-Go extractors instead.

## Verify

```sh
make verify
```

Runs the full local gate: `go vet`, `golangci-lint` (including formatting
checks), `go mod tidy -diff`, unit and package tests with and without
CGO, the race detector, and builds in both modes.

## Documentation

- [Getting started](docs/getting-started.md) — install/build, quickstart,
  MCP client setup snippets, and git auto-refresh hooks.
- [Eshu documentation](https://docs.geteshu.com/) — guides and
  reference for the whole project.
- [Telemetry reference](docs/reference/telemetry.md) — canonical
  `stderr` JSON logging, `stdout` purity, `localgraph` events, and
  local CLI telemetry scope.
- [Contributing](CONTRIBUTING.md) — local gates, CGO and non-CGO
  builds, boundary rules, and CI expectations.
- [Security policy](SECURITY.md) — how to report vulnerabilities
  privately.
