// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package home resolves the per-user Eshu home directory and the canonical
// workspace root for eshu-local. ResolveHomeDir and ResolveWorkspaceRoot
// delegate to eshu-mcp/localmcp so path resolution stays identical between
// the indexer and the stdio MCP server: ESHU_HOME wins, then the platform
// data directory (XDG_DATA_HOME on Linux, Library/Application Support on
// darwin, LOCALAPPDATA on Windows), and workspace roots walk up to a
// .eshu.yaml or .git marker. ExpandHome expands a leading ~ locally.
package home
