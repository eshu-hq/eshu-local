// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package home

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/eshu-hq/eshu-mcp/localmcp"
)

// ResolveHomeDir resolves the per-user Eshu home root. It delegates to
// localmcp.ResolveHomeDir so eshu-local and eshu-mcp/localmcp always agree
// on home and worktree paths.
func ResolveHomeDir(getenv func(string) string, userHomeDir func() (string, error), goos string) (string, error) {
	return localmcp.ResolveHomeDir(getenv, userHomeDir, goos)
}

// ExpandHome expands a leading ~ against the user home directory.
func ExpandHome(path string, userHomeDir func() (string, error)) (string, error) {
	if !strings.HasPrefix(path, "~") {
		return path, nil
	}
	homeDir, err := userHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home: %w", err)
	}
	return filepath.Join(homeDir, strings.TrimPrefix(path, "~")), nil
}

// ResolveWorkspaceRoot resolves the canonical workspace root for a local
// host. It delegates to localmcp.ResolveWorkspaceRoot for consistency with
// the stdio MCP server.
func ResolveWorkspaceRoot(startPath, explicitRoot string) (string, error) {
	return localmcp.ResolveWorkspaceRoot(startPath, explicitRoot)
}
