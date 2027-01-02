// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypecheck

import (
	"context"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

func TestAnalyzeProdStructTestOnlyStdlibAndTestIfaceDoNotLeakIntoProd(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod": "module example.com/prodleak\n\ngo 1.24\n",
		"prod/prod.go": `package prod

type ProdStruct struct{}

func (*ProdStruct) DeadExportedMethod() {}

func (*ProdStruct) LiveProdMethod() {}

func testOnlyHelperFromError() {}

func testOnlyHelperFromString() {}
`,
		"prod/prod_test.go": `package prod

import "testing"

type testOnlyIface interface {
	LiveProdMethod()
	Error() string
}

func (*ProdStruct) Error() string {
	testOnlyHelperFromError()
	return "err"
}

func (*ProdStruct) String() string {
	testOnlyHelperFromString()
	return "str"
}

func TestSmoke(t *testing.T) {
	var _ testOnlyIface = (*ProdStruct)(nil)
	s := &ProdStruct{}
	s.LiveProdMethod()
	_ = s.Error()
	_ = s.String()
}
`,
	}

	mainGo := "package main\n\nimport \"example.com/prodleak/prod\"\n\nfunc main() { (&prod.ProdStruct{}).LiveProdMethod() }\n"
	runBothModes(t, baseFiles, mainGo, func(t *testing.T, files map[string]string) {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, files)

		res, err := Analyze(context.Background(), Options{WorktreeRoot: dir, IncludeTests: true})
		if err != nil {
			t.Fatalf("Analyze returned error: %v", err)
		}
		if len(res.Blockers) != 0 {
			t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
		}

		// Zero prod -> *_test.go edges of ANY kind (including IMPLEMENTS).
		assertNoProdToTestEdges(t, res.Edges)

		// Test-only Error()/String() on ProdStruct must NOT promote
		// DeadExportedMethod or test-only methods into framework_callback_roots.
		for _, r := range res.Roots {
			if r.Category == "framework_callback_roots" &&
				(r.UID == "prod/prod.go:method:ProdStruct.DeadExportedMethod" ||
					r.UID == "prod/prod_test.go:method:ProdStruct.Error" ||
					r.UID == "prod/prod_test.go:method:ProdStruct.String") {
				t.Errorf("unexpected framework_callback_roots from test-only stdlib method: %+v", r)
			}
		}

		// Helpers called only from test-only Error()/String() must remain
		// TestOnlyConsumers (never promoted to prodReachable).
		snap := buildExactDeadCodeSnapshotForTest(t, dir, res)
		report := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
		if report.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("Truth.Level = %q, want exact", report.Truth.Level)
		}
		for _, uid := range []string{
			"prod/prod.go:function:testOnlyHelperFromError",
			"prod/prod.go:function:testOnlyHelperFromString",
		} {
			if !hasCandidateUID(report.TestOnlyConsumers, uid) {
				t.Errorf("expected %s in TestOnlyConsumers (not prodReachable), got %+v", uid, report.TestOnlyConsumers)
			}
		}
	})
}

func TestAnalyzeExternalTestDispatchesAnonInterfaceOnInternalTestDouble(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod":         "module example.com/symbridge\n\ngo 1.24\n",
		"store/store.go": "package store\n\nfunc ExportedEntry() {}\n\nfunc unexportedProdHelper() {}\n",
		"store/export_test.go": `package store

type ExportedTestFake struct{}

func NewExportedTestFake() any { return &ExportedTestFake{} }

func (*ExportedTestFake) Ping() int {
	unexportedProdHelper()
	return 1
}
`,
		"store/external_test.go": `package store_test

import (
	"testing"

	"example.com/symbridge/store"
)

func runExternalAnon(v any) int {
	if p, ok := v.(interface{ Ping() int }); ok {
		return p.Ping()
	}
	return 0
}

func TestExternalDispatchesInternalFake(t *testing.T) {
	_ = runExternalAnon(store.NewExportedTestFake())
}
`,
	}

	mainGo := "package main\n\nimport \"example.com/symbridge/store\"\n\nfunc main() { store.ExportedEntry() }\n"
	runBothModes(t, baseFiles, mainGo, func(t *testing.T, files map[string]string) {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, files)

		res, err := Analyze(context.Background(), Options{WorktreeRoot: dir, IncludeTests: true})
		if err != nil {
			t.Fatalf("Analyze returned error: %v", err)
		}
		if len(res.Blockers) != 0 {
			t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
		}
		assertNoProdToTestEdges(t, res.Edges)
		if hasEdge(res.Edges, "store/external_test.go:function:runExternalAnon", "store/export_test.go:method:ExportedTestFake.Ping", EdgeKindCalls) {
			t.Errorf("unexpected cross-package test CALLS edge runExternalAnon -> ExportedTestFake.Ping")
		}

		snap := buildExactDeadCodeSnapshotForTest(t, dir, res)
		prodReport := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
		if prodReport.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("Truth.Level = %q, want exact", prodReport.Truth.Level)
		}
		uid := "store/store.go:function:unexportedProdHelper"
		if hasCandidateUID(prodReport.Dead, uid) {
			t.Errorf("%s was falsely certified dead; dead=%+v", uid, prodReport.Dead)
		}
		if !hasCandidateUID(prodReport.TestOnlyConsumers, uid) {
			t.Errorf("expected %s in TestOnlyConsumers, got %+v", uid, prodReport.TestOnlyConsumers)
		}

		withTests := exactdeadcode.Evaluate(snap, exactdeadcode.Options{IncludeTests: true})
		if hasCandidateUID(withTests.Dead, "store/export_test.go:method:ExportedTestFake.Ping") {
			t.Errorf("ExportedTestFake.Ping was falsely certified dead; dead=%+v", withTests.Dead)
		}
	})
}

func TestAnalyzeProdStructTestMethodBridgeUsesTargetDeclLine(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod":         "module example.com/bridgeline\n\ngo 1.24\n",
		"iface/iface.go": "package iface\n\ntype Store interface { Save() }\n",
		"prod/prod.go": `package prod

import "example.com/bridgeline/iface"

type RealStore struct{}

func Persist(s iface.Store) {
	if s != nil {
		s.Save() // line 9 (caller line, must NOT be used on file:prod/prod_test.go edge)
	}
}
`,
		"prod/prod_test.go": `package prod

import "testing"

// padding line 5
// padding line 6
// padding line 7
// padding line 8
// padding line 9
// padding line 10
// padding line 11
// padding line 12
// padding line 13
// padding line 14
func (*RealStore) Save() {} // line 15

func TestPersist(t *testing.T) {
	Persist(&RealStore{})
}
`,
	}

	mainGo := "package main\n\nimport \"example.com/bridgeline/prod\"\n\nfunc main() { prod.Persist(nil) }\n"
	runBothModes(t, baseFiles, mainGo, func(t *testing.T, files map[string]string) {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, files)

		res, err := Analyze(context.Background(), Options{WorktreeRoot: dir, IncludeTests: true})
		if err != nil {
			t.Fatalf("Analyze returned error: %v", err)
		}
		if len(res.Blockers) != 0 {
			t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
		}

		found := false
		for _, e := range res.Edges {
			if e.SourceUID == "file:prod/prod_test.go" &&
				e.TargetUID == "prod/prod_test.go:method:RealStore.Save" &&
				e.EdgeKind == EdgeKindReferences {
				found = true
				if e.Line != 15 {
					t.Errorf("file bridge edge Line = %d, want target declaration line 15; edge=%+v", e.Line, e)
				}
			}
		}
		if !found {
			t.Fatalf("missing file:prod/prod_test.go -> RealStore.Save bridge edge; edges=%+v", res.Edges)
		}
	})
}

func TestAnalyzeGenericAndEmbeddedTestDoubleBridgeSoundness(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod":         "module example.com/genembed\n\ngo 1.24\n",
		"iface/iface.go": "package iface\n\ntype Store interface { Save() }\n",
		"prod/prod.go": `package prod

import "example.com/genembed/iface"

func Persist(s iface.Store) {
	if s != nil {
		s.Save()
	}
}

func prodHelperUsedByGenericFake() int  { return 11 }
func prodHelperUsedByEmbeddedFake() int { return 22 }
`,
		"prod/prod_test.go": `package prod

import "testing"

type genFake[T any] struct{ v T }

func (*genFake[T]) Save() { _ = prodHelperUsedByGenericFake() }

type baseFake struct{}

func (baseFake) Save() { _ = prodHelperUsedByEmbeddedFake() }

type wrapFake struct{ baseFake }

func TestGenericAndEmbeddedDoubles(t *testing.T) {
	Persist(&genFake[int]{v: 1})
	Persist(wrapFake{})
}
`,
	}

	mainGo := "package main\n\nimport \"example.com/genembed/prod\"\n\nfunc main() { prod.Persist(nil) }\n"
	runBothModes(t, baseFiles, mainGo, func(t *testing.T, files map[string]string) {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, files)

		res, err := Analyze(context.Background(), Options{WorktreeRoot: dir, IncludeTests: true})
		if err != nil {
			t.Fatalf("Analyze returned error: %v", err)
		}
		if len(res.Blockers) != 0 {
			t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
		}
		for _, e := range res.Edges {
			if !isGoTestPath(e.SourcePath) && isGoTestPath(e.TargetPath) {
				t.Errorf("unexpected prod -> *_test.go edge: %+v", e)
			}
		}

		snap := buildExactDeadCodeSnapshotForTest(t, dir, res)
		report := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
		if report.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("Truth.Level = %q (blockers=%+v), want exact", report.Truth.Level, report.Analysis.ObservedBlockers)
		}
		for _, uid := range []string{
			"prod/prod.go:function:prodHelperUsedByGenericFake",
			"prod/prod.go:function:prodHelperUsedByEmbeddedFake",
		} {
			if hasCandidateUID(report.Dead, uid) {
				t.Errorf("%s was falsely certified dead; dead=%+v", uid, report.Dead)
			}
			if !hasCandidateUID(report.TestOnlyConsumers, uid) {
				t.Errorf("expected %s in TestOnlyConsumers, got %+v", uid, report.TestOnlyConsumers)
			}
		}

		withTests := exactdeadcode.Evaluate(snap, exactdeadcode.Options{IncludeTests: true})
		for _, uid := range []string{
			"prod/prod_test.go:method:genFake.Save",
			"prod/prod_test.go:method:baseFake.Save",
		} {
			if hasCandidateUID(withTests.Dead, uid) {
				t.Errorf("%s was falsely certified dead under IncludeTests; dead=%+v", uid, withTests.Dead)
			}
		}
	})
}
