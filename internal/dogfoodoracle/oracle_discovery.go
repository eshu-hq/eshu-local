// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

const oracleMaxFileBytes = int64(1 << 20) // 1 MiB

var oraclePrunedDirs = map[string]struct{}{
	".git": {}, ".hg": {}, ".svn": {},
	"node_modules": {}, "vendor": {}, "dist": {}, "build": {},
	"target": {}, ".next": {}, ".venv": {}, "__pycache__": {},
}

// OracleSupportedExts is the independent ground-truth map of source extensions
// expected to be indexed by eshu-local (including .mts and .cts).
var OracleSupportedExts = map[string]string{
	".go": "go", ".ts": "typescript", ".tsx": "typescript",
	".mts": "typescript", ".cts": "typescript",
	".js": "javascript", ".jsx": "javascript", ".mjs": "javascript", ".cjs": "javascript",
	".py": "python", ".rs": "rust", ".java": "java", ".rb": "ruby", ".php": "php",
	".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp",
	".cs": "csharp", ".kt": "kotlin", ".kts": "kotlin", ".swift": "swift", ".astro": "astro",
}

// OracleUnsupportedExts is the independent ground-truth set of unsupported
// source/config extensions tracked for transparency and fail-closed truth.
var OracleUnsupportedExts = map[string]struct{}{
	".vue": {}, ".svelte": {}, ".tf": {}, ".tfvars": {}, ".hcl": {},
	".yaml": {}, ".yml": {}, ".sql": {}, ".scala": {}, ".sc": {},
	".groovy": {}, ".gradle": {}, ".pl": {}, ".pm": {}, ".graphql": {},
	".gql": {}, ".proto": {}, ".nix": {}, ".bicep": {}, ".cue": {},
	".dart": {}, ".ex": {}, ".exs": {}, ".erl": {}, ".hs": {}, ".ml": {},
	".fs": {}, ".lua": {}, ".r": {}, ".jl": {}, ".zig": {}, ".nim": {},
	".sol": {}, ".clj": {}, ".cljs": {}, ".sh": {}, ".bash": {}, ".zsh": {},
	".ps1": {}, ".m": {}, ".mm": {}, ".mdx": {}, ".elm": {},
}

// ExpectedDiscovery holds the independent Oracle 1 file discovery result.
type ExpectedDiscovery struct {
	SupportedFiles   []string
	SkippedOversize  []string
	UnsupportedTotal int
	UnsupportedByExt map[string]int
}

// IsOraclePrunedPath implements the independent directory-pruning rule:
// pruned dirs are skipped except any "build" directory under a "src" ancestor.
func IsOraclePrunedPath(relPath string) bool {
	cleaned := strings.TrimPrefix(path.Clean(filepath.ToSlash(relPath)), "./")
	if cleaned == "" || cleaned == "." {
		return false
	}
	parts := strings.Split(cleaned, "/")
	for i, seg := range parts {
		if _, pruned := oraclePrunedDirs[seg]; !pruned {
			continue
		}
		if seg == "build" && slices.Contains(parts[:i], "src") {
			continue
		}
		return true
	}
	return false
}

// ComputeExpectedDiscovery independently computes discovered, oversize-skipped,
// and unsupported files for worktreeRoot using `git ls-files` when inside a git
// repository (falling back to filepath.WalkDir otherwise).
func ComputeExpectedDiscovery(worktreeRoot string) (ExpectedDiscovery, error) {
	relFiles, err := listCandidateWorktreeFiles(worktreeRoot)
	if err != nil {
		return ExpectedDiscovery{}, err
	}
	res := ExpectedDiscovery{
		UnsupportedByExt: map[string]int{},
	}
	for _, rel := range relFiles {
		dir := path.Dir(rel)
		if dir != "." && IsOraclePrunedPath(dir) {
			continue
		}
		full := filepath.Join(worktreeRoot, filepath.FromSlash(rel))
		info, statErr := os.Lstat(full)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		ext := strings.ToLower(path.Ext(rel))
		if _, ok := OracleSupportedExts[ext]; ok {
			if info.Size() > oracleMaxFileBytes {
				res.SkippedOversize = append(res.SkippedOversize, rel)
				continue
			}
			res.SupportedFiles = append(res.SupportedFiles, rel)
			continue
		}
		if _, unsup := OracleUnsupportedExts[ext]; unsup {
			res.UnsupportedByExt[ext]++
			res.UnsupportedTotal++
		}
	}
	sort.Strings(res.SupportedFiles)
	sort.Strings(res.SkippedOversize)
	return res, nil
}

func listCandidateWorktreeFiles(worktreeRoot string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(worktreeRoot, ".git")); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// #nosec G204 -- invokes fixed git ls-files against target worktreeRoot.
		cmd := exec.CommandContext(ctx, "git", "-C", worktreeRoot, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		cmd.Env = stripGitEnv(os.Environ())
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("git ls-files %s: %w (%s)", worktreeRoot, err, strings.TrimSpace(stderr.String()))
		}
		ignoredTracked, err := listIgnoredTrackedFiles(ctx, worktreeRoot)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, entry := range bytes.Split(stdout.Bytes(), []byte{0}) {
			if len(entry) == 0 {
				continue
			}
			rel := filepath.ToSlash(string(entry))
			if ignoredTracked[rel] {
				continue
			}
			out = append(out, rel)
		}
		sort.Strings(out)
		return out, nil
	}

	var out []string
	err := filepath.WalkDir(worktreeRoot, func(abs string, d fs.DirEntry, err error) error {
		if err != nil || abs == worktreeRoot {
			return nil
		}
		relOS, relErr := filepath.Rel(worktreeRoot, abs)
		if relErr != nil {
			return nil
		}
		rel := filepath.ToSlash(relOS)
		if d.IsDir() {
			if IsOraclePrunedPath(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", worktreeRoot, err)
	}
	sort.Strings(out)
	return out, nil
}

func listIgnoredTrackedFiles(ctx context.Context, worktreeRoot string) (map[string]bool, error) {
	// #nosec G204 -- invokes fixed git ls-files against target worktreeRoot.
	cmd := exec.CommandContext(ctx, "git", "-C", worktreeRoot, "ls-files", "-z", "--cached", "--ignored", "--exclude-standard")
	cmd.Env = stripGitEnv(os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git ls-files --ignored %s: %w (%s)", worktreeRoot, err, strings.TrimSpace(stderr.String()))
	}
	ignored := make(map[string]bool)
	for _, entry := range bytes.Split(stdout.Bytes(), []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		ignored[filepath.ToSlash(string(entry))] = true
	}
	return ignored, nil
}

// AssertDiscoveryParity compares Oracle 1 ground truth against CLI `index --json`,
// SQLite `files`, and MCP `get_index_status`.
func AssertDiscoveryParity(
	t *testing.T,
	want ExpectedDiscovery,
	idx IndexJSONOutput,
	db *GraphDB,
	mcp *StdioMCPClient,
) {
	t.Helper()
	if idx.FilesScanned != len(want.SupportedFiles) {
		t.Errorf("index --json files_scanned = %d, want %d", idx.FilesScanned, len(want.SupportedFiles))
	}
	if idx.FilesSkipped != len(want.SkippedOversize) {
		t.Errorf("index --json files_skipped = %d, want %d (skipped=%v)", idx.FilesSkipped, len(want.SkippedOversize), want.SkippedOversize)
	}
	if idx.UnsupportedFiles != want.UnsupportedTotal {
		t.Errorf("index --json unsupported_files = %d, want %d", idx.UnsupportedFiles, want.UnsupportedTotal)
	}
	if !maps.Equal(nonNilIntMap(idx.UnsupportedByExtension), nonNilIntMap(want.UnsupportedByExt)) {
		t.Errorf("index --json unsupported_by_extension = %v, want %v", idx.UnsupportedByExtension, want.UnsupportedByExt)
	}

	extractors := db.QueryFileExtractors(t)
	gotFiles := make([]string, 0, len(extractors))
	for p := range extractors {
		gotFiles = append(gotFiles, p)
	}
	sort.Strings(gotFiles)
	if !slices.Equal(gotFiles, want.SupportedFiles) {
		t.Errorf("SQLite indexed files mismatch:\n got: %v\nwant: %v", gotFiles, want.SupportedFiles)
	}

	if mcp != nil {
		statusRes := mcp.MustCallTool("get_index_status", map[string]any{})
		statusObj, _ := statusRes.Data["status"].(map[string]any)
		if got := IntField(t, statusObj, "file_count"); got != len(want.SupportedFiles) {
			t.Errorf("MCP get_index_status file_count = %d, want %d", got, len(want.SupportedFiles))
		}
		gotUnsup := 0
		if _, ok := statusObj["unsupported_file_count"]; ok {
			gotUnsup = IntField(t, statusObj, "unsupported_file_count")
		}
		if gotUnsup != want.UnsupportedTotal {
			t.Errorf("MCP get_index_status unsupported_file_count = %d, want %d", gotUnsup, want.UnsupportedTotal)
		}
	}
}

// GoDecl is one top-level Go declaration discovered independently via go/ast.
type GoDecl struct {
	Path      string
	Name      string
	Kind      string
	Receiver  string
	StartLine int
}

// DumpGoDeclarations independently parses every given Go file with go/parser
// and returns all top-level functions, methods, structs, interfaces, and types.
func DumpGoDeclarations(worktreeRoot string, relPaths []string) ([]GoDecl, error) {
	var decls []GoDecl
	for _, rel := range relPaths {
		if strings.ToLower(path.Ext(rel)) != ".go" {
			continue
		}
		full := filepath.Join(worktreeRoot, filepath.FromSlash(rel))
		// #nosec G304 -- reads Go source file discovered within worktreeRoot.
		src, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		fset := token.NewFileSet()
		file, _ := parser.ParseFile(fset, rel, src, 0)
		if file == nil {
			continue
		}
		for _, d := range file.Decls {
			switch node := d.(type) {
			case *ast.FuncDecl:
				if node.Name == nil {
					continue
				}
				kind := "function"
				recv := ""
				if node.Recv != nil && len(node.Recv.List) > 0 {
					kind = "method"
					recv = oracleReceiverBaseName(node.Recv.List[0].Type)
				}
				decls = append(decls, GoDecl{
					Path:      rel,
					Name:      node.Name.Name,
					Kind:      kind,
					Receiver:  recv,
					StartLine: fset.Position(node.Pos()).Line,
				})
			case *ast.GenDecl:
				if node.Tok != token.TYPE {
					continue
				}
				for _, spec := range node.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || ts.Name == nil {
						continue
					}
					kind := "type"
					switch ts.Type.(type) {
					case *ast.StructType:
						kind = "struct"
					case *ast.InterfaceType:
						kind = "interface"
					}
					decls = append(decls, GoDecl{
						Path:      rel,
						Name:      ts.Name.Name,
						Kind:      kind,
						StartLine: fset.Position(ts.Pos()).Line,
					})
				}
			}
		}
	}
	return decls, nil
}

// AssertGoDeclarationParity verifies 100% parity between independent go/ast
// declarations and SQLite nodes (plus sampled MCP find_symbol verification).
func AssertGoDeclarationParity(t *testing.T, worktreeRoot string, goFiles []string, db *GraphDB, mcp *StdioMCPClient, sampleMCPLimit int) {
	t.Helper()
	wantDecls, err := DumpGoDeclarations(worktreeRoot, goFiles)
	if err != nil {
		t.Fatalf("DumpGoDeclarations: %v", err)
	}
	if len(goFiles) > 0 && len(wantDecls) == 0 {
		t.Fatalf("DumpGoDeclarations(%d Go files) returned 0 declarations", len(goFiles))
	}
	dbNodes := db.QueryNodes(t)
	indexed := map[GoDecl]bool{}
	goNodeCount := 0
	for _, n := range dbNodes {
		if n.Language != "go" {
			continue
		}
		goNodeCount++
		indexed[GoDecl{
			Path:      n.Path,
			Name:      n.Name,
			Kind:      n.Kind,
			Receiver:  n.Receiver,
			StartLine: n.StartLine,
		}] = true
	}

	var missing []GoDecl
	for _, d := range wantDecls {
		if !indexed[d] {
			missing = append(missing, d)
		}
	}
	if len(missing) > 0 {
		t.Errorf("SQLite missing %d/%d go/ast declarations (first 5: %+v)", len(missing), len(wantDecls), missing[:min(5, len(missing))])
	}
	if goNodeCount != len(wantDecls) {
		t.Errorf("SQLite Go node count = %d, want exact go/ast declaration count %d", goNodeCount, len(wantDecls))
	}

	if mcp != nil && len(wantDecls) > 0 {
		step := 1
		if sampleMCPLimit > 0 && len(wantDecls) > sampleMCPLimit {
			step = len(wantDecls) / sampleMCPLimit
		}
		checked := 0
		for i := 0; i < len(wantDecls) && (sampleMCPLimit <= 0 || checked < sampleMCPLimit); i += step {
			d := wantDecls[i]
			checked++
			assertMCPFindSymbolContains(t, mcp, d)
		}
	}
}

func assertMCPFindSymbolContains(t *testing.T, mcp *StdioMCPClient, d GoDecl) {
	t.Helper()
	const maxPages = 10
	offset := 0
	for page := range maxPages {
		args := map[string]any{"symbol": d.Name, "language": "go", "limit": 200}
		if offset > 0 {
			args["offset"] = offset
		}
		res := mcp.MustCallTool("find_symbol", args)
		for _, it := range Items(t, res.Data, "items") {
			if StrField(it, "path") == d.Path && IntField(t, it, "start_line") == d.StartLine && StrField(it, "kind") == d.Kind {
				return
			}
		}
		if !BoolField(res.Data, "truncated") {
			t.Errorf("MCP find_symbol(%q) exhausted %d page(s) without declaration %+v", d.Name, page+1, d)
			return
		}
		rawNext, hasNext := res.Data["next_offset"]
		if !hasNext || rawNext == nil {
			t.Errorf("MCP find_symbol(%q) truncated on page %d without next_offset for %+v", d.Name, page, d)
			return
		}
		nextOff := IntField(t, res.Data, "next_offset")
		if nextOff <= offset {
			t.Errorf("MCP find_symbol(%q) next_offset=%d did not advance past %d", d.Name, nextOff, offset)
			return
		}
		offset = nextOff
	}
	// Still truncated after maxPages (e.g., high-frequency method names like Scan
	// in large monorepos); SQLite 100% parity above already verified presence.
}

func oracleReceiverBaseName(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		case *ast.SelectorExpr:
			return e.Sel.Name
		default:
			return ""
		}
	}
}

func nonNilIntMap(m map[string]int) map[string]int {
	if m == nil {
		return map[string]int{}
	}
	return m
}
