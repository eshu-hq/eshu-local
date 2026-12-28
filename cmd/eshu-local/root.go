// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/buildinfo"
)

var rootCmd = &cobra.Command{
	Use:     "eshu-local",
	Short:   "Zero-Docker embedded SQLite code-graph engine",
	Long:    "eshu-local indexes a git worktree into an embedded SQLite code graph, evaluates exact dead code, manages git auto-refresh hooks, and serves the graph to coding agents over stdio MCP.",
	Version: buildinfo.AppVersion(),
}

func init() {
	rootCmd.SetVersionTemplate("eshu-local {{.Version}}\n")
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the eshu-local version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "eshu-local %s\n", buildinfo.AppVersion())
			return err
		},
	})
}
