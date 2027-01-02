// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-local/internal/localhooks"
	"github.com/eshu-hq/eshu-local/internal/storage/localgraph"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

const (
	defaultCLITimeout   = 2 * time.Minute
	defaultBuildTimeout = 3 * time.Minute
)

var (
	binMu      sync.Mutex
	binTempDir string
	builtBins  = map[bool]string{}
)

// CGOEnabled reports whether the current test binary was built with CGO enabled.
func CGOEnabled() bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range info.Settings {
		if s.Key == "CGO_ENABLED" {
			return s.Value == "1"
		}
	}
	return false
}

// ModuleRoot locates the repository root containing go.mod.
func ModuleRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	dir := wd
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found above %s", wd)
		}
		dir = parent
	}
}

// CleanupBuiltBinaries removes the temporary build cache directory created by
// BuildBinary. Call from TestMain after m.Run().
func CleanupBuiltBinaries() {
	binMu.Lock()
	defer binMu.Unlock()
	if binTempDir != "" {
		_ = os.RemoveAll(binTempDir)
		binTempDir = ""
		builtBins = map[bool]string{}
	}
}

// OracleBinary returns a cached path to a compiled eshu-local binary matching
// the current process's CGO_ENABLED mode.
func OracleBinary(t *testing.T) string {
	t.Helper()
	bin, err := BuildBinary(CGOEnabled())
	if err != nil {
		t.Fatalf("build eshu-local binary (cgo=%t): %v", CGOEnabled(), err)
	}
	return bin
}

// BuildBinary compiles ./cmd/eshu-local once per CGO mode into a shared temp
// directory cleaned up by CleanupBuiltBinaries.
func BuildBinary(cgo bool) (string, error) {
	binMu.Lock()
	defer binMu.Unlock()
	if p, ok := builtBins[cgo]; ok {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if binTempDir == "" {
		dir, err := os.MkdirTemp("", "eshu-local-oracle-bin-*")
		if err != nil {
			return "", fmt.Errorf("mkdirtemp for oracle binary: %w", err)
		}
		binTempDir = dir
	}
	modRoot, err := ModuleRoot()
	if err != nil {
		return "", err
	}
	suffix := "nocgo"
	cgoVal := "0"
	if cgo {
		suffix = "cgo"
		cgoVal = "1"
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	outPath := filepath.Join(binTempDir, "eshu-local-"+suffix+ext)

	ctx, cancel := context.WithTimeout(context.Background(), defaultBuildTimeout)
	defer cancel()
	// #nosec G204,G702 -- invokes fixed `go build` on repository ./cmd/eshu-local into an internal temp dir.
	cmd := exec.CommandContext(ctx, "go", "build", "-o", outPath, "./cmd/eshu-local")
	cmd.Dir = modRoot
	env := setEnvVar(os.Environ(), "CGO_ENABLED", cgoVal)
	if cgo && strings.TrimSpace(os.Getenv("CGO_CFLAGS")) == "" {
		env = setEnvVar(env, "CGO_CFLAGS", "-O2 -g -std=gnu17")
	}
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("go build ./cmd/eshu-local (CGO_ENABLED=%s): %w: %s", cgoVal, err, strings.TrimSpace(stderr.String()))
	}
	builtBins[cgo] = outPath
	return outPath, nil
}

// CLIResult captures stdout, stderr, and exit error from an eshu-local invocation.
type CLIResult struct {
	Stdout []byte
	Stderr []byte
	Err    error
}

// RunCLI executes the compiled eshu-local binary with an isolated ESHU_HOME.
func RunCLI(bin, eshuHome, workDir string, extraEnv []string, args ...string) CLIResult {
	ctx, cancel := context.WithTimeout(context.Background(), defaultCLITimeout)
	defer cancel()
	// #nosec G204,G702 -- executes compiled eshu-local binary under test in isolated ESHU_HOME.
	cmd := exec.CommandContext(ctx, bin, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	env := stripGitEnv(os.Environ())
	env = setEnvVar(env, "ESHU_HOME", eshuHome)
	for _, kv := range extraEnv {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env = setEnvVar(env, k, v)
		}
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return CLIResult{
		Stdout: stdout.Bytes(),
		Stderr: stderr.Bytes(),
		Err:    err,
	}
}

// IndexJSONOutput mirrors the JSON payload printed by `eshu-local index --json`.
type IndexJSONOutput struct {
	localgraph.IndexStats
	SCIP                  *localgraph.SCIPImportStats `json:"scip,omitempty"`
	ParityProvenLanguages []string                    `json:"parity_proven_languages,omitempty"`
}

// RunIndexJSON runs `eshu-local index --json --worktree <wt>` plus extra flags.
func RunIndexJSON(t *testing.T, bin, eshuHome, worktree string, extraFlags ...string) IndexJSONOutput {
	t.Helper()
	args := append([]string{"index", "--json", "--worktree", worktree}, extraFlags...)
	res := RunCLI(bin, eshuHome, worktree, nil, args...)
	if res.Err != nil {
		t.Fatalf("eshu-local %v failed: %v\nstdout: %s\nstderr: %s", args, res.Err, res.Stdout, res.Stderr)
	}
	var out IndexJSONOutput
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		t.Fatalf("unmarshal index --json: %v\nraw: %s", err, res.Stdout)
	}
	return out
}

// RunDeadCodeJSON runs `eshu-local dead-code --json --worktree <wt>` plus extra flags.
func RunDeadCodeJSON(t *testing.T, bin, eshuHome, worktree string, extraFlags ...string) exactdeadcode.Report {
	t.Helper()
	args := append([]string{"dead-code", "--json", "--worktree", worktree}, extraFlags...)
	res := RunCLI(bin, eshuHome, worktree, nil, args...)
	if res.Err != nil {
		t.Fatalf("eshu-local %v failed: %v\nstdout: %s\nstderr: %s", args, res.Err, res.Stdout, res.Stderr)
	}
	var report exactdeadcode.Report
	if err := json.Unmarshal(res.Stdout, &report); err != nil {
		t.Fatalf("unmarshal dead-code --json: %v\nraw: %s", err, res.Stdout)
	}
	return report
}

// RunHooksInstallJSON runs `eshu-local hooks install --worktree <wt>` plus extra flags.
func RunHooksInstallJSON(bin, eshuHome, worktree string, extraFlags ...string) (localhooks.HookInstallResult, CLIResult) {
	args := append([]string{"hooks", "install", "--worktree", worktree}, extraFlags...)
	res := RunCLI(bin, eshuHome, worktree, nil, args...)
	if res.Err != nil {
		return localhooks.HookInstallResult{}, res
	}
	var out localhooks.HookInstallResult
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		res.Err = fmt.Errorf("unmarshal hooks install json: %w (raw=%s)", err, string(res.Stdout))
		return localhooks.HookInstallResult{}, res
	}
	return out, res
}

// GitRepo manages a disposable git repository for deterministic oracle tests.
type GitRepo struct {
	Root string
}

// NewGitRepo initializes a fresh git repository in a temp directory.
func NewGitRepo(t *testing.T, files map[string]string) *GitRepo {
	t.Helper()
	root := t.TempDir()
	r := &GitRepo{Root: root}
	r.MustGit(t, "init", "-b", "main")
	r.MustGit(t, "config", "user.name", "Oracle Tester")
	r.MustGit(t, "config", "user.email", "oracle@eshu.local")
	r.MustGit(t, "config", "commit.gpgsign", "false")
	for rel, body := range files {
		r.WriteFile(t, rel, body)
	}
	if len(files) > 0 {
		r.MustGit(t, "add", "-A")
		r.MustGit(t, "commit", "-m", "initial fixture")
	}
	return r
}

// CloneShared creates a disposable local `git clone --shared` of srcRepo into a
// temp directory without modifying srcRepo.
func CloneShared(t *testing.T, srcRepo string) *GitRepo {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "clone")
	ctx, cancel := context.WithTimeout(context.Background(), defaultCLITimeout)
	defer cancel()
	// #nosec G204,G702 -- invokes fixed git clone --shared on a local directory into a temp dir.
	cmd := exec.CommandContext(ctx, "git", "clone", "--shared", "--quiet", srcRepo, dst)
	cmd.Env = stripGitEnv(os.Environ())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("git clone --shared %s: %v (%s)", srcRepo, err, strings.TrimSpace(stderr.String()))
	}
	r := &GitRepo{Root: dst}
	r.MustGit(t, "config", "user.name", "Oracle Tester")
	r.MustGit(t, "config", "user.email", "oracle@eshu.local")
	r.MustGit(t, "config", "commit.gpgsign", "false")
	return r
}

// WriteFile writes a relative file inside the repository, creating parent directories.
func (r *GitRepo) WriteFile(t *testing.T, relPath, content string) {
	t.Helper()
	full := filepath.Join(r.Root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", relPath, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", relPath, err)
	}
}

// RemoveFile deletes a relative file inside the repository.
func (r *GitRepo) RemoveFile(t *testing.T, relPath string) {
	t.Helper()
	full := filepath.Join(r.Root, filepath.FromSlash(relPath))
	if err := os.Remove(full); err != nil {
		t.Fatalf("remove %s: %v", relPath, err)
	}
}

// Git executes a git subcommand inside r.Root and returns stdout.
func (r *GitRepo) Git(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// #nosec G204,G702 -- executes fixed git binary against disposable test repository.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.Root}, args...)...)
	cmd.Env = stripGitEnv(os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %v: %w (%s)", args, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// MustGit runs Git and fails the test on error.
func (r *GitRepo) MustGit(t *testing.T, args ...string) string {
	t.Helper()
	out, err := r.Git(args...)
	if err != nil {
		t.Fatalf("%v", err)
	}
	return out
}

// CommitAll stages all changes and commits them.
func (r *GitRepo) CommitAll(t *testing.T, msg string) {
	t.Helper()
	r.MustGit(t, "add", "-A")
	r.MustGit(t, "commit", "-m", msg)
}

func setEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			if !replaced {
				out = append(out, prefix+val)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}

func stripGitEnv(env []string) []string {
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch {
		case key == "GIT_DIR",
			key == "GIT_WORK_TREE",
			key == "GIT_INDEX_FILE",
			key == "GIT_COMMON_DIR",
			key == "GIT_OBJECT_DIRECTORY",
			key == "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			key == "GIT_NAMESPACE",
			key == "GIT_CONFIG_GLOBAL",
			key == "GIT_CONFIG_SYSTEM",
			key == "GIT_CONFIG_NOSYSTEM",
			key == "GIT_CONFIG_COUNT",
			strings.HasPrefix(key, "GIT_CONFIG_KEY_"),
			strings.HasPrefix(key, "GIT_CONFIG_VALUE_"):
			continue
		default:
			out = append(out, kv)
		}
	}
	out = append(out, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	return out
}
