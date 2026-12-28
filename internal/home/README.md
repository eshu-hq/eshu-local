# home

Resolves the per-user Eshu home directory (`ResolveHomeDir`, honoring
`ESHU_HOME` then the platform data directory) and the canonical workspace
root (`ResolveWorkspaceRoot`, walking up to `.eshu.yaml` or `.git`).

This package replaces the retired monorepo `eshulocal` layout helpers for
the local SQLite code graph. `ResolveHomeDir` and `ResolveWorkspaceRoot`
delegate to `eshu-mcp/localmcp` so indexer and MCP server paths always
agree; `ExpandHome` stays local.
