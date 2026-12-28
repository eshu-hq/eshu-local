// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
)

// ErrMCPNotWired reports that stdio MCP serving is not wired in this build.
// Phase 1 ships the CLI seam only; Phase 2 wires serveStdioFn directly to
// eshu-mcp/localmcp.ServeStdio once eshu-mcp tags v0.4.0.
var ErrMCPNotWired = errors.New("eshu-local mcp: stdio serving is provided by eshu-mcp localmcp (Phase 2, pending eshu-mcp v0.4.0)")

// serveStdioFn is the pluggable stdio MCP serving seam. Tests replace it;
// Phase 2 replaces the default with eshu-mcp/localmcp.ServeStdio.
//
//nolint:gochecknoglobals // CLI seam, mirrors the monorepo runner vars.
var serveStdioFn = func(ctx context.Context, opts localMCPOptions) error {
	return ErrMCPNotWired
}
