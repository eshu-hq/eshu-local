# eshu-local

`eshu-local` is a zero-Docker code-graph engine that runs on your own
machine. Point it at a git worktree and it indexes your code into a
local SQLite database, then answers questions about that code from the
command line or through a stdio MCP server that coding agents can
call directly. Nothing leaves your machine, no containers or servers
need to be running, and the index stays fresh through git hooks or
automatic refresh before each tool call.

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

Indexing uses pure-Go `go/ast` for Go and tree-sitter AST extraction
for twelve other languages when built with CGO. Without CGO it falls
back to structural lexical extraction, so a pure-Go build still works.
Optional SCIP ingestion and compiler-exact Go type checking can add
more precise edges when you ask for them.

## Commands

- `eshu-local index` — index a worktree into the local SQLite code
  graph (incremental by default, `--full` forces a rebuild).
- `eshu-local dead-code` — evaluate per-scope exact dead code over
  the local graph.
- `eshu-local mcp` — serve the local graph to coding agents over
  stdio MCP, refreshing the index automatically before tool calls.
- `eshu-local hooks install` — install post-commit and
  post-checkout git hooks that refresh the index as you work.
- `eshu-local hooks snippet` — print an MCP client configuration
  snippet for connecting an agent to the stdio server.
- `eshu-local version` — print the version.

Run any command with `--help` for its flags. Most commands accept
`--worktree` to choose the directory and default to the current
working directory.

## eshu-local, eshu-cli, and hosted Eshu

These are three ways to reach related code-graph tooling, and they
differ mainly in where the graph lives and how you start it.

| Option | How you start it | Where the graph lives |
| --- | --- | --- |
| Standalone `eshu-local` | Run `eshu-local mcp` directly | Embedded SQLite on your machine |
| Via `eshu-cli` | Run `eshu local mcp` | Same embedded SQLite on your machine |
| Hosted Eshu | Connect to a deployed Eshu stack | PostgreSQL plus Neo4j on servers |

Use the standalone binary when you want the smallest setup: build or
install `eshu-local`, point your MCP client at `eshu-local mcp`, and
you are done. Use `eshu local mcp` through `eshu-cli` when you
already drive the rest of Eshu from the `eshu` command and want one
entry point; it launches the same local stdio serving path over the
same local SQLite graph rather than a different engine.

What does not change between those two local paths is the storage
model. Both stay zero-Docker and purely local: the graph is an
embedded SQLite database on your machine, indexing happens
in-process, and no network service is involved. Hosted Eshu is the
multi-user deployment model, where collectors feed a shared graph
stored in PostgreSQL and Neo4j so teams can query across many
repositories and systems at once.

## Build

```sh
CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go build ./cmd/eshu-local
CGO_ENABLED=0 go build ./cmd/eshu-local
```

The CGO build enables the tree-sitter extractors. The
`CGO_ENABLED=0` build is fully supported and uses the pure-Go
extractors instead.

## Verify

```sh
make verify
```

That runs the full local gate: vet, lint, module tidy checks, tests
with and without CGO, the race detector, and builds in both modes.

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
