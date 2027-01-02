// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

var (
	reDiffHeader  = regexp.MustCompile(`^\+\+\+ b/(.+)$`)
	reDiffHunk    = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)
	reGenHeader   = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)
	oracleEncPkgs = map[string]bool{
		"encoding/json":                true,
		"encoding/xml":                 true,
		"encoding/gob":                 true,
		"github.com/BurntSushi/toml":   true,
		"github.com/pelletier/go-toml": true,
	}
)

// ExpectedLineRange is a 1-based inclusive line span extracted from git diff -U0.
type ExpectedLineRange struct {
	Start int
	End   int
}

// ExpectedGitChanges holds the independent Oracle 4 ground truth for detect_changes.
type ExpectedGitChanges struct {
	ChangedFiles       []string
	ChangedSymbolUIDs  []string
	ChangedSymbolNames []string
	AffectedTestNames  []string
}

// ComputeExpectedGitChanges independently parses `git diff -U0` (unstaged,
// staged, or baseRef) plus optional untracked files, maps changed lines to
// enclosing Go top-level declarations via go/ast, and computes reachable
// *_test.go callers from SQLite edges.
func ComputeExpectedGitChanges(
	t *testing.T,
	repo *GitRepo,
	db *GraphDB,
	baseRef string,
	staged bool,
	includeUntracked bool,
) ExpectedGitChanges {
	t.Helper()
	args := []string{"diff", "-U0", "--no-color"}
	switch {
	case strings.TrimSpace(baseRef) != "":
		args = append(args, baseRef)
	case staged:
		args = append(args, "--cached")
	}
	diffOut := repo.MustGit(t, args...)
	fileRanges := parseUnifiedZeroDiff(diffOut)

	if includeUntracked {
		untrackedOut := repo.MustGit(t, "ls-files", "--others", "--exclude-standard")
		for _, line := range strings.Split(strings.TrimSpace(untrackedOut), "\n") {
			rel := filepath.ToSlash(strings.TrimSpace(line))
			if rel == "" {
				continue
			}
			fileRanges[rel] = append(fileRanges[rel], ExpectedLineRange{Start: 1, End: 1 << 20})
		}
	}

	changedFiles := make([]string, 0, len(fileRanges))
	for p := range fileRanges {
		changedFiles = append(changedFiles, p)
	}
	sort.Strings(changedFiles)

	// Map changed hunks to enclosing Go declarations independently via go/ast.
	nodes := db.QueryNodes(t)
	nodesByPath := map[string][]DBNodeRow{}
	nodeByUID := map[string]DBNodeRow{}
	for _, n := range nodes {
		nodesByPath[n.Path] = append(nodesByPath[n.Path], n)
		nodeByUID[n.UID] = n
	}

	changedUIDSet := map[string]bool{}
	changedNameSet := map[string]bool{}
	for _, rel := range changedFiles {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		spans := parseGoDeclSpans(t, filepath.Join(repo.Root, filepath.FromSlash(rel)))
		for _, sp := range spans {
			if !overlapsAnyRange(sp.Start, sp.End, fileRanges[rel]) {
				continue
			}
			changedNameSet[sp.Name] = true
			for _, n := range nodesByPath[rel] {
				if n.Name == sp.Name && n.StartLine == sp.Start {
					changedUIDSet[n.UID] = true
				}
			}
		}
	}

	// Reverse BFS from changed symbol UIDs over CALLS/REFERENCES edges to *_test.go nodes.
	revAdj := map[string][]string{}
	for _, e := range db.QueryEdges(t) {
		if e.EdgeKind == "CALLS" || e.EdgeKind == "REFERENCES" {
			revAdj[e.TargetUID] = append(revAdj[e.TargetUID], e.SourceUID)
		}
	}
	visited := map[string]bool{}
	queue := make([]string, 0, len(changedUIDSet))
	for uid := range changedUIDSet {
		visited[uid] = true
		queue = append(queue, uid)
	}
	testNames := map[string]bool{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, caller := range revAdj[cur] {
			if visited[caller] {
				continue
			}
			visited[caller] = true
			if n, ok := nodeByUID[caller]; ok && n.IsTest {
				testNames[n.Name] = true
			}
			queue = append(queue, caller)
		}
	}

	return ExpectedGitChanges{
		ChangedFiles:       changedFiles,
		ChangedSymbolUIDs:  sortedBoolKeys(changedUIDSet),
		ChangedSymbolNames: sortedBoolKeys(changedNameSet),
		AffectedTestNames:  sortedBoolKeys(testNames),
	}
}

func parseUnifiedZeroDiff(raw string) map[string][]ExpectedLineRange {
	out := map[string][]ExpectedLineRange{}
	curFile := ""
	for _, line := range strings.Split(raw, "\n") {
		if m := reDiffHeader.FindStringSubmatch(line); m != nil {
			curFile = filepath.ToSlash(strings.TrimSpace(m[1]))
			continue
		}
		if curFile == "" {
			continue
		}
		if m := reDiffHunk.FindStringSubmatch(line); m != nil {
			start, _ := strconv.Atoi(m[1])
			count := 1
			if m[2] != "" {
				count, _ = strconv.Atoi(m[2])
			}
			if start == 0 {
				start = 1
			}
			end := start
			if count > 1 {
				end = start + count - 1
			}
			out[curFile] = append(out[curFile], ExpectedLineRange{Start: start, End: end})
		}
	}
	return out
}

type astDeclSpan struct {
	Name  string
	Start int
	End   int
}

func parseGoDeclSpans(t *testing.T, absPath string) []astDeclSpan {
	t.Helper()
	// #nosec G304 -- reads Go source file inside disposable test repo.
	src, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, absPath, src, 0)
	if err != nil || file == nil {
		return nil
	}
	var out []astDeclSpan
	for _, d := range file.Decls {
		switch node := d.(type) {
		case *ast.FuncDecl:
			if node.Name != nil {
				out = append(out, astDeclSpan{
					Name:  node.Name.Name,
					Start: fset.Position(node.Pos()).Line,
					End:   fset.Position(node.End()).Line,
				})
			}
		case *ast.GenDecl:
			if node.Tok != token.TYPE {
				continue
			}
			for _, spec := range node.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name != nil {
					out = append(out, astDeclSpan{
						Name:  ts.Name.Name,
						Start: fset.Position(ts.Pos()).Line,
						End:   fset.Position(ts.End()).Line,
					})
				}
			}
		}
	}
	return out
}

func overlapsAnyRange(start, end int, ranges []ExpectedLineRange) bool {
	for _, r := range ranges {
		if start <= r.End && end >= r.Start {
			return true
		}
	}
	return false
}

// ExpectedGoFileScan holds independent Oracle 5 blocker/metadata scan results
// for one Go file using go/scanner (which skips string literals!) + go/ast.
type ExpectedGoFileScan struct {
	Path         string
	Generated    bool
	HasBuildTags bool
	BlockerKinds []string
}

// ScanExpectedGoBlockers independently scans a Go source file using go/scanner
// (so directives inside raw or quoted string literals and trailing inline
// comments are NEVER false positives) and go/parser + go/ast for language-level
// import/struct-tag blockers (directives, reflect, unsafe, plugin, C,
// templates, and encoding reflection; framework router-prefix lists are outside
// this minimal oracle scanner).
func ScanExpectedGoBlockers(relPath string, src []byte) ExpectedGoFileScan {
	res := ExpectedGoFileScan{Path: relPath}
	kinds := map[string]bool{}

	fset := token.NewFileSet()
	tokFile := fset.AddFile(relPath, fset.Base(), len(src))
	var sc scanner.Scanner
	sc.Init(tokFile, src, func(token.Position, string) {}, scanner.ScanComments)
	seenPackage := false
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.PACKAGE {
			seenPackage = true
			continue
		}
		if tok != token.COMMENT || !strings.HasPrefix(lit, "//") {
			continue
		}
		standalone, atCol1 := oracleCommentPlacement(src, fset.PositionFor(pos, false).Offset)
		if !standalone {
			continue
		}
		trimmed := strings.TrimSpace(lit)
		if !seenPackage {
			if atCol1 && reGenHeader.MatchString(lit) {
				res.Generated = true
			}
			if constraint.IsGoBuild(trimmed) || constraint.IsPlusBuild(trimmed) {
				res.HasBuildTags = true
			}
		}
		switch {
		case strings.HasPrefix(trimmed, "//go:linkname ") || strings.HasPrefix(trimmed, "//go:linkname\t") || trimmed == "//go:linkname":
			kinds[exactdeadcode.BlockerGoLinkname] = true
		case strings.HasPrefix(trimmed, "//go:embed ") || strings.HasPrefix(trimmed, "//go:embed\t"):
			kinds[exactdeadcode.BlockerGoEmbed] = true
		case strings.HasPrefix(trimmed, "//export ") && strings.TrimSpace(strings.TrimPrefix(trimmed, "//export ")) != "":
			kinds[exactdeadcode.BlockerCgoUsage] = true
		}
	}

	astFset := token.NewFileSet()
	file, err := parser.ParseFile(astFset, relPath, src, parser.ParseComments)
	if err == nil && file != nil {
		if ast.IsGenerated(file) {
			res.Generated = true
		}
		hasTagged := astHasTaggedStruct(file)
		for _, imp := range file.Imports {
			if imp.Path == nil {
				continue
			}
			p := strings.Trim(imp.Path.Value, `"`)
			switch p {
			case "reflect":
				kinds[exactdeadcode.BlockerReflectUsage] = true
			case "unsafe":
				kinds[exactdeadcode.BlockerUnsafeUsage] = true
			case "plugin":
				kinds[exactdeadcode.BlockerPluginUsage] = true
			case "C":
				kinds[exactdeadcode.BlockerCgoUsage] = true
			case "text/template", "html/template":
				kinds[exactdeadcode.BlockerTemplateDispatch] = true
			}
			if hasTagged && (oracleEncPkgs[p] || strings.HasPrefix(p, "gopkg.in/yaml.") || strings.HasPrefix(p, "github.com/pelletier/go-toml/")) {
				kinds[exactdeadcode.BlockerEncodingReflection] = true
			}
		}
	}

	res.BlockerKinds = sortedBoolKeys(kinds)
	return res
}

func oracleCommentPlacement(src []byte, offset int) (standalone, atCol1 bool) {
	if offset < 0 || offset > len(src) {
		return false, false
	}
	lineStart := bytes.LastIndexByte(src[:offset], '\n') + 1
	if lineStart == 0 && len(src) >= 3 && src[0] == 0xEF && src[1] == 0xBB && src[2] == 0xBF {
		if offset < 3 {
			return false, false
		}
		lineStart = 3
	}
	for _, b := range src[lineStart:offset] {
		if b != ' ' && b != '\t' {
			return false, false
		}
	}
	return true, offset == lineStart
}

func astHasTaggedStruct(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if found {
			return false
		}
		st, ok := n.(*ast.StructType)
		if !ok || st.Fields == nil {
			return true
		}
		for _, f := range st.Fields.List {
			if f.Tag != nil && strings.Trim(f.Tag.Value, "`\"") != "" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// AssertDeadCodeCLIMCPParity asserts CLI `dead-code --json` and MCP `find_dead_code`
// agree on exactness certification and truth.level, plus exact dead-UID parity
// on Go-only scopes (mixed-language scopes fall back to heuristic SQL on MCP
// while still preserving CLI dead-UID subset and truth parity).
func AssertDeadCodeCLIMCPParity(
	t *testing.T,
	scope string,
	goOnly bool,
	cliReport exactdeadcode.Report,
	mcpRes MCPCallResult,
) {
	t.Helper()
	cliExact := cliReport.Analysis.ExactnessCertified
	mcpAnalysis, _ := mcpRes.Data["analysis"].(map[string]any)
	mcpExact := BoolField(mcpAnalysis, "exactness_certified")
	if cliExact != mcpExact {
		t.Errorf("scope %q exactness_certified mismatch: CLI=%t MCP=%t (cli.truth=%+v mcp.truth=%+v)",
			scope, cliExact, mcpExact, cliReport.Truth, mcpRes.Truth)
	}
	if cliReport.Truth.Level != StrField(mcpRes.Truth, "level") {
		t.Errorf("scope %q truth.level mismatch: CLI=%q MCP=%q",
			scope, cliReport.Truth.Level, StrField(mcpRes.Truth, "level"))
	}
	cliDead := map[string]bool{}
	for _, d := range cliReport.Dead {
		cliDead[d.UID] = true
	}
	mcpDead := map[string]bool{}
	for _, it := range Items(t, mcpRes.Data, "items") {
		mcpDead[StrField(it, "uid")] = true
	}
	if goOnly && len(cliDead) != len(mcpDead) {
		t.Errorf("scope %q dead UID count mismatch: CLI=%d (%v) MCP=%d (%v)",
			scope, len(cliDead), sortedBoolKeys(cliDead), len(mcpDead), sortedBoolKeys(mcpDead))
		return
	}
	for uid := range cliDead {
		if !mcpDead[uid] {
			t.Errorf("scope %q CLI reported dead UID %q missing from MCP", scope, uid)
		}
	}
}

func sortedBoolKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RunGitCmd runs a read-only git command against any directory.
func RunGitCmd(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// #nosec G204 -- invokes fixed git binary against target repo directory.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = stripGitEnv(os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %v: %w (%s)", args, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
