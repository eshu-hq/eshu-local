# eshu-local

Zero-Docker embedded SQLite code-graph CLI.

Commands:

- `eshu-local index` — index a worktree into the local SQLite code graph.
- `eshu-local dead-code` — evaluate per-scope exact dead code.
- `eshu-local hooks install|snippet` — git auto-refresh hooks and MCP client snippets.
- `eshu-local mcp` — in-process stdio MCP server via `eshu-mcp/localmcp` (auto-index refresh calls `localgraph.Store.IndexWorktree` in-process).
- `eshu-local version` — print the version.
