// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"strings"
	"testing"
)

// TestOracle3GoCallGraphAndTypecheck verifies Oracle 3 against an independent
// go/packages + go/types call-graph oracle:
//   - Cross-package hub including Go root-module package "." imported by subpkg
//     (both heuristic and --go-typecheck).
//   - Interface method dispatch, embedded struct method promotion, package-level
//     var initializers (file:* depth-1 containment), and _test.go callers.
//   - Shortest-path find_function_call_chain validity.
//   - truth.level <= "derived" without SCIP.
func TestOracle3GoCallGraphAndTypecheck(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)

	files := map[string]string{
		"go.mod": "module example.com/oracle3\n\ngo 1.24\n",
		"root.go": `package oracle3

func RootHub(v int) int {
	return v * 2
}
`,
		"pkg/core/core.go": `package core

import "example.com/oracle3"

type Worker interface {
	Work(n int) int
}

type Base struct{}

func (Base) Compute(n int) int {
	return oracle3.RootHub(n)
}

type Engine struct {
	Base
}

func (e *Engine) Work(n int) int {
	return e.Compute(n)
}

var defaultVal = BootValue()

func BootValue() int {
	return oracle3.RootHub(7)
}

func Dispatch(w Worker, n int) int {
	_ = defaultVal
	return w.Work(n)
}
`,
		"pkg/core/core_test.go": `package core

import "testing"

func TestDispatch(t *testing.T) {
	e := &Engine{}
	if Dispatch(e, 3) != 6 {
		t.Fatal("bad")
	}
}
`,
		"cmd/app/main.go": `package main

import "example.com/oracle3/pkg/core"

func main() {
	e := &core.Engine{}
	_ = core.Dispatch(e, 5)
}
`,
	}

	// Subtest A: Heuristic mode must resolve Go root-module "." import (Compute -> RootHub).
	t.Run("heuristic_root_module_import", func(t *testing.T) {
		t.Parallel()
		eshuHome := t.TempDir()
		repo := NewGitRepo(t, files)
		RunIndexJSON(t, bin, eshuHome, repo.Root)
		mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
			Surface:   "full",
			Shape:     "structured",
			AutoIndex: boolPtr(false),
		})
		res := mcp.MustCallTool("get_callers", map[string]any{"symbol": "RootHub", "max_depth": 1})
		if level := StrField(res.Truth, "level"); level == "exact" {
			t.Errorf("heuristic get_callers claimed exact without SCIP: %+v", res.Truth)
		}
		foundCompute := false
		for _, it := range Items(t, res.Data, "items") {
			sym, _ := it["symbol"].(map[string]any)
			if StrField(sym, "name") == "Compute" && StrField(sym, "path") == "pkg/core/core.go" {
				foundCompute = true
			}
		}
		if !foundCompute {
			t.Errorf("heuristic get_callers(RootHub) missing cross-package caller Compute importing root module '.'; items=%+v", res.Data["items"])
		}
	})

	// Subtest B: --go-typecheck parity against independent go/packages + go/types oracle.
	t.Run("go_typecheck_callgraph_and_chains", func(t *testing.T) {
		t.Parallel()
		eshuHome := t.TempDir()
		repo := NewGitRepo(t, files)

		expectedEdges, err := BuildGoTypesCallGraph(repo.Root)
		if err != nil {
			t.Fatalf("BuildGoTypesCallGraph: %v", err)
		}
		if len(expectedEdges) == 0 {
			t.Fatal("BuildGoTypesCallGraph returned 0 expected edges")
		}
		RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
		db := OpenGraphDB(t, eshuHome, repo.Root)
		mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
			Surface:   "full",
			Shape:     "structured",
			AutoIndex: boolPtr(false),
		})

		// Verify every direct go/types edge is present in SQLite edges by 4-tuple.
		nodesByUID := map[string]DBNodeRow{}
		for _, n := range db.QueryNodes(t) {
			nodesByUID[n.UID] = n
		}
		type edgeTuple struct {
			callerPath, callerName, calleePath, calleeName string
		}
		gotTuples := map[edgeTuple]bool{}
		for _, e := range db.QueryEdges(t) {
			if e.EdgeKind != "CALLS" {
				continue
			}
			srcPath := e.SourcePath
			srcName := e.SourceUID
			if n, ok := nodesByUID[e.SourceUID]; ok {
				srcPath = n.Path
				srcName = n.Name
			}
			if dst, ok := nodesByUID[e.TargetUID]; ok {
				gotTuples[edgeTuple{srcPath, srcName, dst.Path, dst.Name}] = true
			}
		}
		for _, want := range expectedEdges {
			key := edgeTuple{want.CallerPath, want.CallerName, want.CalleePath, want.CalleeName}
			if !gotTuples[key] {
				t.Errorf("SQLite missing go/types CALLS edge %s (%s:%d) -> %s (%s)",
					want.CallerName, want.CallerPath, want.Line, want.CalleeName, want.CalleePath)
			}
		}

		// Verify package-level var initializer file:* depth-1 containment on BootValue.
		bootCallers := mcp.MustCallTool("get_callers", map[string]any{"symbol": "BootValue", "max_depth": 1})
		if level := StrField(bootCallers.Truth, "level"); level == "exact" {
			t.Errorf("compiler_go get_callers claimed exact without SCIP: %+v", bootCallers.Truth)
		}
		sawFileInit := false
		for _, it := range Items(t, bootCallers.Data, "items") {
			sym, _ := it["symbol"].(map[string]any)
			if StrField(sym, "uid") == "file:pkg/core/core.go" && IntField(t, it, "depth") == 1 {
				sawFileInit = true
			}
		}
		if !sawFileInit {
			t.Errorf("get_callers(BootValue) missing file:pkg/core/core.go depth-1 var-init caller; items=%+v", bootCallers.Data["items"])
		}

		// Verify _test.go caller appears in get_callers(Dispatch).
		dispCallers := mcp.MustCallTool("get_callers", map[string]any{"symbol": "Dispatch", "max_depth": 1})
		sawTestCaller := false
		for _, it := range Items(t, dispCallers.Data, "items") {
			sym, _ := it["symbol"].(map[string]any)
			if StrField(sym, "name") == "TestDispatch" && BoolField(sym, "is_test") {
				sawTestCaller = true
			}
		}
		if !sawTestCaller {
			t.Errorf("get_callers(Dispatch) missing TestDispatch caller; items=%+v", dispCallers.Data["items"])
		}

		// Verify get_callees(Dispatch) reaches interface impl Engine.Work.
		dispCallees := mcp.MustCallTool("get_callees", map[string]any{"symbol": "Dispatch", "max_depth": 2})
		sawWork := false
		for _, it := range Items(t, dispCallees.Data, "items") {
			sym, _ := it["symbol"].(map[string]any)
			if StrField(sym, "name") == "Work" && StrField(sym, "receiver") == "Engine" {
				sawWork = true
			}
		}
		if !sawWork {
			t.Errorf("get_callees(Dispatch) missing interface dispatch target Engine.Work; items=%+v", dispCallees.Data["items"])
		}

		// Verify shortest-path find_function_call_chain main -> RootHub.
		chainRes := mcp.MustCallTool("find_function_call_chain", map[string]any{
			"start":     "main",
			"end":       "RootHub",
			"max_depth": 6,
		})
		if level := StrField(chainRes.Truth, "level"); level == "exact" {
			t.Errorf("compiler_go call chain claimed exact without SCIP: %+v", chainRes.Truth)
		}
		chains := Items(t, chainRes.Data, "chains")
		if len(chains) == 0 {
			t.Fatalf("find_function_call_chain(main -> RootHub) returned 0 chains")
		}
		AssertCallChainValid(t, chains[0], "main", "RootHub", db)
	})
}

// TestOracle3ClosureCollapseAndTestFakes verifies Oracle 3 soundness fixes:
//   - defer cancel() / function-value closure calls produce ZERO closure-collapse
//     edges to unrelated enclosing functions.
//   - Production interface callers produce ZERO prod -> *_test.go edges, and
//     tests produce ZERO cross-package test -> test fake edges.
func TestOracle3ClosureCollapseAndTestFakes(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	repo := NewGitRepo(t, map[string]string{
		"go.mod": "module example.com/oracle3sound\n\ngo 1.24\n",
		"pkg/store/store.go": `package store

import "context"

type Store interface {
	Save(key string) error
}

type RealStore struct{}

func (r *RealStore) Save(key string) error {
	return nil
}

func Persist(ctx context.Context, s Store, key string) error {
	_, cancel := context.WithCancel(ctx)
	defer cancel()
	return s.Save(key)
}

func UnrelatedClosureOwner() func() {
	return func() {
		_ = 42
	}
}
`,
		"pkg/store/store_test.go": `package store

import (
	"context"
	"testing"
)

type fakeStore struct{}

func (f *fakeStore) Save(key string) error { return nil }

func TestPersistLocalFake(t *testing.T) {
	_ = Persist(context.Background(), &fakeStore{}, "k1")
}
`,
		"pkg/svc/svc.go": `package svc

import (
	"context"
	"example.com/oracle3sound/pkg/store"
)

func Run(ctx context.Context, s store.Store) error {
	return store.Persist(ctx, s, "svc")
}
`,
		"pkg/svc/svc_test.go": `package svc

import (
	"context"
	"testing"
)

type svcFakeStore struct{}

func (f *svcFakeStore) Save(key string) error { return nil }

func TestRunWithSvcFake(t *testing.T) {
	_ = Run(context.Background(), &svcFakeStore{})
}
`,
		"cmd/app/main.go": `package main

import (
	"context"
	"example.com/oracle3sound/pkg/store"
	"example.com/oracle3sound/pkg/svc"
)

func main() {
	cb := store.UnrelatedClosureOwner()
	cb()
	_ = svc.Run(context.Background(), &store.RealStore{})
}
`,
	})

	RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
	db := OpenGraphDB(t, eshuHome, repo.Root)

	// 1. ZERO prod -> *_test.go edges and ZERO cross-package test -> test fake edges.
	AssertNoProdToTestOrCrossPkgTestEdges(t, db)

	// 2. Positive production edges MUST exist (non-vacuous check) while ZERO
	// closure-collapse or prod->test edges exist.
	mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})
	callees := mcp.MustCallTool("get_callees", map[string]any{"symbol": "Persist", "max_depth": 1})
	sawRealSave := false
	for _, it := range Items(t, callees.Data, "items") {
		sym, _ := it["symbol"].(map[string]any)
		if StrField(sym, "name") == "Save" && StrField(sym, "receiver") == "RealStore" && StrField(sym, "path") == "pkg/store/store.go" {
			sawRealSave = true
		}
		if StrField(sym, "name") == "UnrelatedClosureOwner" {
			t.Errorf("closure-collapse regression: Persist has bogus CALLS edge to UnrelatedClosureOwner: %+v", it)
		}
		if strings.HasSuffix(StrField(sym, "path"), "_test.go") {
			t.Errorf("prod->test fake blowup: Persist calls test symbol %+v", sym)
		}
	}
	if !sawRealSave {
		t.Errorf("expected positive compiler_go CALLS edge Persist -> RealStore.Save; callees=%+v", callees.Data["items"])
	}

	runCallees := mcp.MustCallTool("get_callees", map[string]any{"symbol": "Run", "max_depth": 1})
	sawPersist := false
	for _, it := range Items(t, runCallees.Data, "items") {
		sym, _ := it["symbol"].(map[string]any)
		if StrField(sym, "name") == "Persist" && StrField(sym, "path") == "pkg/store/store.go" {
			sawPersist = true
		}
	}
	if !sawPersist {
		t.Errorf("expected positive compiler_go CALLS edge Run -> Persist; callees=%+v", runCallees.Data["items"])
	}
}
