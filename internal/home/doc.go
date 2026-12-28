// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package home resolves the per-user Eshu home directory and the canonical
// workspace root for eshu-local. It is the local replacement for the retired
// monorepo eshulocal layout helpers: ResolveHomeDir honors ESHU_HOME, then
// the platform data directory (XDG_DATA_HOME on Linux, Library/Application
// Support on darwin, LOCALAPPDATA on Windows), and ResolveWorkspaceRoot
// walks up to a .eshu.yaml or .git marker.
package home
