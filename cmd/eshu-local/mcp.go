// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph"
	"github.com/eshu-hq/eshu-mcp/localmcp"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/buildinfo"
)

// buildVersion is the server version advertised in the MCP initialize
// handshake; it tracks the same build info as the root version command.
var buildVersion = buildinfo.AppVersion()

// serveStdioFn is the pluggable stdio MCP serving seam. Tests replace it or
// drive it over io.Pipe; the default serves localmcp in-process so
// `eshu-local mcp` never spawns an eshu-mcp subprocess.
//
//nolint:gochecknoglobals // CLI seam, mirrors the monorepo runner vars.
var serveStdioFn = func(ctx context.Context, opts localMCPOptions, in io.Reader, out io.Writer) error {
	return serveStdioWithStderr(ctx, opts, in, out, os.Stderr)
}

func serveStdioWithStderr(ctx context.Context, opts localMCPOptions, in io.Reader, out, errOut io.Writer) error {
	root := strings.TrimSpace(opts.Worktree)
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("eshu-local mcp: resolve working directory: %w", err)
		}
		resolved, err := localmcp.ResolveWorkspaceRoot(cwd, "")
		if err != nil {
			return fmt.Errorf("eshu-local mcp: resolve worktree root: %w", err)
		}
		root = resolved
	}

	logger := newLocalLogger("mcp", "stdio", errOut)
	cfg := localmcp.Config{
		WorktreeRoot:    opts.Worktree,
		Surface:         localmcp.Surface(opts.Surface),
		Shape:           opts.Shape,
		Compact:         opts.Compact,
		AutoIndex:       opts.AutoIndex,
		ServerName:      "eshu-local",
		ServerVersion:   buildVersion,
		Logger:          logger,
		RemediationHint: fmt.Sprintf("run `eshu-local index --worktree %s`", root),
		RefreshIndex: func(refreshCtx context.Context, worktreeRoot string) error {
			return refreshLocalIndex(refreshCtx, worktreeRoot, logger)
		},
	}
	return localmcp.ServeStdio(ctx, cfg, in, out)
}

// refreshLocalIndex indexes worktreeRoot in-process with the same options
// as `eshu-local index --quiet` (incremental, no SCIP, no Go type-check).
// localmcp closes its read-only SQLite handle before invoking this callback
// and reopens it afterwards, so opening the writer store here is safe.
func refreshLocalIndex(ctx context.Context, worktreeRoot string, logger *slog.Logger) error {
	identity, err := localgraph.ResolveWorktreeIdentity(worktreeRoot)
	if err != nil {
		return fmt.Errorf("resolve worktree identity: %w", err)
	}
	store, err := localgraph.Open(
		ctx,
		identity.DBPath,
		localgraph.WithWorktreeIdentity(identity),
		localgraph.WithAutoRebuild(true),
		localgraph.WithLogger(logger),
	)
	if err != nil {
		return fmt.Errorf("open local SQLite code graph: %w", err)
	}
	defer func() {
		_ = store.Close()
	}()
	if _, err := store.IndexWorktree(ctx, localgraph.IndexOptions{
		WorktreeRoot: identity.WorktreeRoot,
	}); err != nil {
		return fmt.Errorf("index local code graph: %w", err)
	}
	return nil
}
