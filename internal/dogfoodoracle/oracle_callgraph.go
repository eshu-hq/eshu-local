// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
	"google.golang.org/protobuf/encoding/protowire"
)

// GoTypesCallEdge is a direct Go call edge resolved independently via
// golang.org/x/tools/go/packages + go/types (Uses and Selections).
type GoTypesCallEdge struct {
	CallerPath string
	CallerName string
	CalleePath string
	CalleeName string
	Line       int
}

// BuildGoTypesCallGraph loads the Go module at moduleDir with go/packages
// (including tests) and extracts direct call edges from go/types Uses and
// Selections without sharing any code with localgraph/gotypecheck.
func BuildGoTypesCallGraph(moduleDir string) ([]GoTypesCallEdge, error) {
	cfg := &packages.Config{
		Mode:  packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:   moduleDir,
		Tests: true,
		Env:   stripGitEnv(os.Environ()),
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, fmt.Errorf("packages.Load(%s): %w", moduleDir, err)
	}
	cleanRoot, err := filepath.Abs(moduleDir)
	if err != nil {
		return nil, fmt.Errorf("abs(%s): %w", moduleDir, err)
	}
	if eval, evalErr := filepath.EvalSymlinks(cleanRoot); evalErr == nil {
		cleanRoot = eval
	}

	seen := map[GoTypesCallEdge]struct{}{}
	var out []GoTypesCallEdge

	for _, pkg := range pkgs {
		if pkg == nil {
			continue
		}
		if len(pkg.Errors) > 0 {
			msgs := make([]string, 0, len(pkg.Errors))
			for _, pe := range pkg.Errors {
				msgs = append(msgs, pe.Error())
			}
			return nil, fmt.Errorf("packages.Load(%s) package %s errors: %s", moduleDir, pkg.PkgPath, strings.Join(msgs, "; "))
		}
		if pkg.TypesInfo == nil || pkg.Fset == nil {
			continue
		}
		for _, file := range pkg.Syntax {
			if file == nil {
				continue
			}
			callerRel, ok := toRelInRoot(cleanRoot, pkg.Fset.Position(file.Pos()).Filename)
			if !ok {
				continue
			}
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Name == nil || d.Body == nil {
						continue
					}
					collectASTCalls(cleanRoot, pkg, callerRel, d.Name.Name, d.Body, seen, &out)
				case *ast.GenDecl:
					if d.Tok != token.VAR {
						continue
					}
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for _, val := range vs.Values {
							collectASTCalls(cleanRoot, pkg, callerRel, "file:"+callerRel, val, seen, &out)
						}
					}
				}
			}
		}
	}
	return out, nil
}

func collectASTCalls(
	cleanRoot string,
	pkg *packages.Package,
	callerRel, callerName string,
	node ast.Node,
	seen map[GoTypesCallEdge]struct{},
	out *[]GoTypesCallEdge,
) {
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		calleeObj := resolveCallExprFunc(pkg.TypesInfo, call.Fun)
		if calleeObj == nil || !calleeObj.Pos().IsValid() {
			return true
		}
		pos := pkg.Fset.Position(calleeObj.Pos())
		calleeRel, inRoot := toRelInRoot(cleanRoot, pos.Filename)
		if !inRoot {
			return true
		}
		edge := GoTypesCallEdge{
			CallerPath: callerRel,
			CallerName: callerName,
			CalleePath: calleeRel,
			CalleeName: calleeObj.Name(),
			Line:       pkg.Fset.Position(call.Pos()).Line,
		}
		if _, dup := seen[edge]; !dup {
			seen[edge] = struct{}{}
			*out = append(*out, edge)
		}
		return true
	})
}

func resolveCallExprFunc(info *types.Info, fun ast.Expr) *types.Func {
	for {
		switch e := fun.(type) {
		case *ast.ParenExpr:
			fun = e.X
		case *ast.IndexExpr:
			fun = e.X
		case *ast.IndexListExpr:
			fun = e.X
		case *ast.Ident:
			fn, _ := info.Uses[e].(*types.Func)
			return fn
		case *ast.SelectorExpr:
			if sel := info.Selections[e]; sel != nil {
				fn, _ := sel.Obj().(*types.Func)
				return fn
			}
			fn, _ := info.Uses[e.Sel].(*types.Func)
			return fn
		default:
			return nil
		}
	}
}

func toRelInRoot(cleanRoot, filename string) (string, bool) {
	if filename == "" {
		return "", false
	}
	abs, err := filepath.Abs(filename)
	if err != nil {
		return "", false
	}
	if eval, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		abs = eval
	}
	rel, err := filepath.Rel(cleanRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// AssertNoProdToTestOrCrossPkgTestEdges verifies that no compiler_go CALLS edge
// from a production Go file targets a *_test.go symbol, and no compiler_go CALLS
// edge from a *_test.go file targets another package's *_test.go fake symbol.
func AssertNoProdToTestOrCrossPkgTestEdges(t *testing.T, db *GraphDB) {
	t.Helper()
	nodesByUID := map[string]DBNodeRow{}
	for _, n := range db.QueryNodes(t) {
		nodesByUID[n.UID] = n
	}
	for _, e := range db.QueryEdges(t) {
		if e.EdgeKind != "CALLS" || e.ResolutionMethod != "compiler_go" {
			continue
		}
		dst, ok := nodesByUID[e.TargetUID]
		if !ok || dst.Language != "go" {
			continue
		}
		srcIsTest := strings.HasSuffix(e.SourcePath, "_test.go")
		dstIsTest := strings.HasSuffix(dst.Path, "_test.go")
		if !srcIsTest && dstIsTest {
			t.Errorf("forbidden prod->test CALLS edge: %s (%s:%d) -[%s]-> %s (%s)",
				e.SourceUID, e.SourcePath, e.Line, e.ResolutionMethod, e.TargetUID, dst.Path)
		}
		if srcIsTest && dstIsTest && path.Dir(e.SourcePath) != path.Dir(dst.Path) {
			t.Errorf("forbidden cross-package test->test CALLS edge: %s (%s:%d) -[%s]-> %s (%s)",
				e.SourceUID, e.SourcePath, e.Line, e.ResolutionMethod, e.TargetUID, dst.Path)
		}
	}
}

// AssertCallChainValid verifies a returned find_function_call_chain entry forms
// a valid contiguous path from startName to endName backed by SQLite edges.
func AssertCallChainValid(t *testing.T, chain map[string]any, startName, endName string, db *GraphDB) {
	t.Helper()
	nodes := Items(t, chain, "nodes")
	if len(nodes) < 2 {
		t.Fatalf("call chain has <2 nodes: %+v", chain)
	}
	if got := StrField(nodes[0], "name"); got != startName {
		t.Errorf("chain start = %q, want %q", got, startName)
	}
	if got := StrField(nodes[len(nodes)-1], "name"); got != endName {
		t.Errorf("chain end = %q, want %q", got, endName)
	}
	edgeExists := map[[2]string]bool{}
	for _, e := range db.QueryEdges(t) {
		if e.EdgeKind == "CALLS" || e.EdgeKind == "REFERENCES" {
			edgeExists[[2]string{e.SourceUID, e.TargetUID}] = true
		}
	}
	for i := 0; i < len(nodes)-1; i++ {
		srcUID := StrField(nodes[i], "uid")
		dstUID := StrField(nodes[i+1], "uid")
		if !edgeExists[[2]string{srcUID, dstUID}] {
			t.Errorf("call chain hop %d (%s -> %s) not backed by SQLite edge", i, srcUID, dstUID)
		}
	}
}

// SCIPRoleDefinition is the SCIP SymbolRole bit for symbol definitions.
const SCIPRoleDefinition int32 = 1

// SCIPWireOcc is one SCIP occurrence encoded into synthetic Oracle 8 fixtures.
type SCIPWireOcc struct {
	Line0       int32
	Symbol      string
	SymbolRoles int32
}

// SCIPWireDoc is one SCIP document encoded into synthetic Oracle 8 fixtures.
type SCIPWireDoc struct {
	RelativePath string
	Occurrences  []SCIPWireOcc
}

// SCIPWireIndex is a minimal SCIP protobuf index for Oracle 8 testing.
type SCIPWireIndex struct {
	ToolName  string
	Documents []SCIPWireDoc
}

// EncodeSCIP marshals idx into canonical SCIP protobuf wire bytes using protowire.
func EncodeSCIP(idx SCIPWireIndex) []byte {
	var out []byte
	if idx.ToolName != "" {
		var toolInfo []byte
		toolInfo = protowire.AppendTag(toolInfo, 1, protowire.BytesType)
		toolInfo = protowire.AppendString(toolInfo, idx.ToolName)
		var meta []byte
		meta = protowire.AppendTag(meta, 2, protowire.BytesType)
		meta = protowire.AppendBytes(meta, toolInfo)
		out = protowire.AppendTag(out, 1, protowire.BytesType)
		out = protowire.AppendBytes(out, meta)
	}
	for _, d := range idx.Documents {
		var docBytes []byte
		docBytes = protowire.AppendTag(docBytes, 1, protowire.BytesType)
		docBytes = protowire.AppendString(docBytes, d.RelativePath)
		for _, o := range d.Occurrences {
			var slr []byte
			slr = protowire.AppendTag(slr, 1, protowire.VarintType)
			slr = protowire.AppendVarint(slr, uint64(max(0, o.Line0)))
			slr = protowire.AppendTag(slr, 2, protowire.VarintType)
			slr = protowire.AppendVarint(slr, 0)
			slr = protowire.AppendTag(slr, 3, protowire.VarintType)
			slr = protowire.AppendVarint(slr, 10)
			var occBytes []byte
			occBytes = protowire.AppendTag(occBytes, 8, protowire.BytesType)
			occBytes = protowire.AppendBytes(occBytes, slr)
			occBytes = protowire.AppendTag(occBytes, 2, protowire.BytesType)
			occBytes = protowire.AppendString(occBytes, o.Symbol)
			if o.SymbolRoles != 0 {
				occBytes = protowire.AppendTag(occBytes, 3, protowire.VarintType)
				occBytes = protowire.AppendVarint(occBytes, uint64(max(0, o.SymbolRoles)))
			}
			docBytes = protowire.AppendTag(docBytes, 2, protowire.BytesType)
			docBytes = protowire.AppendBytes(docBytes, occBytes)
		}
		out = protowire.AppendTag(out, 2, protowire.BytesType)
		out = protowire.AppendBytes(out, docBytes)
	}
	return out
}

// WriteSCIPFile writes an encoded synthetic SCIP index to dir/name.
func WriteSCIPFile(t *testing.T, dir, name string, idx SCIPWireIndex) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, EncodeSCIP(idx), 0o600); err != nil {
		t.Fatalf("write SCIP fixture %s: %v", p, err)
	}
	return p
}

// CanonicalSCIPFixturePath locates the checked-in canonical SCIP v0.10 binary fixture.
func CanonicalSCIPFixturePath(t *testing.T) string {
	t.Helper()
	root, err := ModuleRoot()
	if err != nil {
		t.Fatalf("ModuleRoot: %v", err)
	}
	p := filepath.Join(root, "internal", "storage", "localgraph", "testdata", "scip", "canonical_scip_v010.bin")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("canonical SCIP fixture missing at %s: %v", p, err)
	}
	return p
}
