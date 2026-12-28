// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package home

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const eshuHomeEnvVar = "ESHU_HOME"

// ResolveHomeDir resolves the per-user Eshu home root.
func ResolveHomeDir(getenv func(string) string, userHomeDir func() (string, error), goos string) (string, error) {
	if value := strings.TrimSpace(getenv(eshuHomeEnvVar)); value != "" {
		return ExpandHome(value, userHomeDir)
	}

	switch goos {
	case "darwin":
		homeDir, err := userHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
		return filepath.Join(homeDir, "Library", "Application Support", "eshu"), nil
	case "windows":
		if value := strings.TrimSpace(getenv("LOCALAPPDATA")); value != "" {
			return filepath.Join(value, "eshu"), nil
		}
		homeDir, err := userHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
		return filepath.Join(homeDir, "AppData", "Local", "eshu"), nil
	default:
		if value := strings.TrimSpace(getenv("XDG_DATA_HOME")); value != "" {
			expanded, err := ExpandHome(value, userHomeDir)
			if err != nil {
				return "", err
			}
			return filepath.Join(expanded, "eshu"), nil
		}
		homeDir, err := userHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home: %w", err)
		}
		return filepath.Join(homeDir, ".local", "share", "eshu"), nil
	}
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

// ResolveWorkspaceRoot resolves the canonical workspace root for a local host.
func ResolveWorkspaceRoot(startPath, explicitRoot string) (string, error) {
	if explicitRoot != "" {
		return resolveExistingDir(explicitRoot)
	}

	startDir, err := resolveExistingDir(startPath)
	if err != nil {
		return "", err
	}

	if root, ok, err := findAncestorWithMarker(startDir, ".eshu.yaml"); err != nil {
		return "", err
	} else if ok {
		return root, nil
	}

	if root, ok, err := findAncestorWithMarker(startDir, ".git"); err != nil {
		return "", err
	} else if ok {
		return root, nil
	}

	return startDir, nil
}

func resolveExistingDir(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		path = "."
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path for %q: %w", path, err)
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", absPath, err)
	}
	if !info.IsDir() {
		absPath = filepath.Dir(absPath)
	}

	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("resolve symlinks for %q: %w", absPath, err)
	}
	return resolved, nil
}

func findAncestorWithMarker(startDir, marker string) (string, bool, error) {
	current := startDir
	for {
		markerPath := filepath.Join(current, marker)
		if _, err := os.Stat(markerPath); err == nil {
			return current, true, nil
		} else if !os.IsNotExist(err) {
			return "", false, fmt.Errorf("stat marker %q: %w", markerPath, err)
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", false, nil
		}
		current = parent
	}
}
