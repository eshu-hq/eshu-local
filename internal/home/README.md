# home

Resolves the per-user Eshu home directory (`ResolveHomeDir`, honoring
`ESHU_HOME` then the platform data directory) and the canonical workspace
root (`ResolveWorkspaceRoot`, walking up to `.eshu.yaml` or `.git`).

`ResolveHomeDir` and `ResolveWorkspaceRoot` delegate to `eshu-mcp/localmcp`
so the indexer and stdio MCP server always agree on home and worktree paths;
`ExpandHome` stays local.
