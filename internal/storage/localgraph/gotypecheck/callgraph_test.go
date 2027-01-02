// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypecheck

import (
	"context"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

func TestAnalyzeClosureCallDoesNotCollapseToEnclosingFunction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	writeFiles(t, dir, map[string]string{
		"go.mod": "module example.com/closure\n\ngo 1.24\n",
		"main.go": `package main

func closureHelper() {}

func nestedClosureHelper() {}

func anotherHelper() {}

func namedTarget() {}

func ownerOfClosure() func() {
	nested := func() {
		func() {
			nestedClosureHelper()
		}()
	}
	nested()
	return func() {
		closureHelper()
	}
}

func runFn(fn func()) {
	fn()
}

func anotherUnrelatedClosureOwner() {
	cb := func() {
		anotherHelper()
	}
	runFn(cb)
}

func newCancel() func() {
	return func() {}
}

func unrelatedDeferredCaller() {
	cancel := newCancel()
	defer cancel()
}

func callNamedValue() {
	fn := namedTarget
	fn()
}

func main() {
	fn := ownerOfClosure()
	fn()
	unrelatedDeferredCaller()
	anotherUnrelatedClosureOwner()
	callNamedValue()
}
`,
	})

	res, err := Analyze(context.Background(), Options{
		WorktreeRoot: dir,
		IncludeTests: true,
	})
	if err != nil {
		t.Fatalf("Analyze returned error: %v", err)
	}
	if len(res.Blockers) != 0 {
		t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
	}

	// Negative: invoking a func() value must NEVER collapse anonymous closure
	// targets into bogus CALLS edges pointing at unrelated enclosing functions.
	forbidden := []struct{ src, dst string }{
		{"main.go:function:unrelatedDeferredCaller", "main.go:function:ownerOfClosure"},
		{"main.go:function:unrelatedDeferredCaller", "main.go:function:anotherUnrelatedClosureOwner"},
		{"main.go:function:runFn", "main.go:function:ownerOfClosure"},
		{"main.go:function:runFn", "main.go:function:anotherUnrelatedClosureOwner"},
		{"main.go:function:runFn", "main.go:function:unrelatedDeferredCaller"},
	}
	for _, f := range forbidden {
		if hasEdge(res.Edges, f.src, f.dst, EdgeKindCalls) {
			t.Errorf("unexpected bogus closure-collapse CALLS edge %s -> %s", f.src, f.dst)
		}
	}

	// Positive: calls made FROM inside closures must still attribute to the
	// enclosing function, and indirect calls to named functions must remain.
	required := []struct{ src, dst string }{
		{"main.go:function:ownerOfClosure", "main.go:function:closureHelper"},
		{"main.go:function:ownerOfClosure", "main.go:function:nestedClosureHelper"},
		{"main.go:function:anotherUnrelatedClosureOwner", "main.go:function:anotherHelper"},
		{"main.go:function:main", "main.go:function:ownerOfClosure"},
		{"main.go:function:callNamedValue", "main.go:function:namedTarget"},
	}
	for _, r := range required {
		if !hasEdge(res.Edges, r.src, r.dst, EdgeKindCalls) {
			t.Errorf("missing required CALLS edge %s -> %s\nall edges: %+v", r.src, r.dst, res.Edges)
		}
	}

	// Soundness: exactdeadcode must still see every helper called inside
	// closures or via named function values as live.
	snap := buildExactDeadCodeSnapshotForTest(t, dir, res)
	report := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
	if report.Truth.Level != exactdeadcode.TruthExact {
		t.Fatalf("Truth.Level = %q (blockers=%+v), want exact", report.Truth.Level, report.Analysis.ObservedBlockers)
	}
	if len(report.Dead) != 0 {
		t.Fatalf("expected 0 dead symbols, got %+v", report.Dead)
	}
}

func TestAnalyzeDisallowsProdToTestAndCrossPackageTestDispatch(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod": "module example.com/testdispatch\n\ngo 1.24\n",
		"iface/iface.go": `package iface

type Store interface {
	Save()
}
`,
		"prod/prod.go": `package prod

import "example.com/testdispatch/iface"

type RealStore struct{}

func (*RealStore) Save() {}

func Persist(s iface.Store) {
	s.Save()
}

func SaveMethodValue(s iface.Store) func() {
	return s.Save
}

func testOnlyProdHelper() {}
`,
		"prod/prod_test.go": `package prod

import (
	"testing"

	"example.com/testdispatch/iface"
)

type prodFakeStore struct{}

func (*prodFakeStore) Save() {}

func helperInProdTest() {}

func TestPersist(t *testing.T) {
	var s iface.Store = &prodFakeStore{}
	s.Save()
	Persist(s)
	_ = SaveMethodValue(s)
	helperInProdTest()
	testOnlyProdHelper()
}
`,
		"other/other.go": `package other

import "example.com/testdispatch/iface"

func Touch(s iface.Store) {
	s.Save()
}
`,
		"other/other_test.go": `package other

import (
	"testing"

	"example.com/testdispatch/iface"
)

type otherFakeStore struct{}

func (*otherFakeStore) Save() {}

func TestOther(t *testing.T) {
	var s iface.Store = &otherFakeStore{}
	s.Save()
	Touch(s)
}
`,
	}

	t.Run("rta_main_binary", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		files := make(map[string]string, len(baseFiles)+1)
		for k, v := range baseFiles {
			files[k] = v
		}
		files["main.go"] = `package main

import (
	"example.com/testdispatch/other"
	"example.com/testdispatch/prod"
)

func main() {
	s := &prod.RealStore{}
	prod.Persist(s)
	_ = prod.SaveMethodValue(s)
	other.Touch(s)
}
`
		writeFiles(t, dir, files)

		res, err := Analyze(context.Background(), Options{
			WorktreeRoot: dir,
			IncludeTests: true,
		})
		if err != nil {
			t.Fatalf("Analyze returned error: %v", err)
		}
		if len(res.Blockers) != 0 {
			t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
		}

		assertDisallowedAndPreservedDispatchEdges(t, res.Edges)

		// Verify exactdeadcode soundness: RealStore.Save is live, and
		// TestOnlyProdHelper stays classified as test_only (not dead).
		snap := buildExactDeadCodeSnapshotForTest(t, dir, res)
		report := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
		if report.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("Truth.Level = %q (blockers=%+v), want exact", report.Truth.Level, report.Analysis.ObservedBlockers)
		}
		if len(report.Dead) != 0 {
			t.Fatalf("expected 0 dead symbols, got %+v", report.Dead)
		}
		foundTestOnly := false
		for _, sym := range report.TestOnlyConsumers {
			if sym.UID == "prod/prod.go:function:testOnlyProdHelper" {
				foundTestOnly = true
				break
			}
		}
		if !foundTestOnly {
			t.Fatalf("expected testOnlyProdHelper in report.TestOnlyConsumers, got %+v", report.TestOnlyConsumers)
		}
	})

	t.Run("library_workspace_dispatch", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFiles(t, dir, baseFiles)

		res, err := Analyze(context.Background(), Options{
			WorktreeRoot: dir,
			IncludeTests: true,
		})
		if err != nil {
			t.Fatalf("Analyze returned error: %v", err)
		}
		if len(res.Blockers) != 0 {
			t.Fatalf("expected 0 blockers, got %+v", res.Blockers)
		}

		assertDisallowedAndPreservedDispatchEdges(t, res.Edges)

		// Library interface dispatch also emits REFERENCES for method values:
		// prod -> prod must be kept, prod -> test must be dropped.
		if !hasEdge(res.Edges, "prod/prod.go:function:SaveMethodValue", "prod/prod.go:method:RealStore.Save", EdgeKindReferences) {
			t.Errorf("missing prod -> prod REFERENCES SaveMethodValue -> RealStore.Save")
		}
		if hasEdge(res.Edges, "prod/prod.go:function:SaveMethodValue", "prod/prod_test.go:method:prodFakeStore.Save", EdgeKindReferences) {
			t.Errorf("unexpected prod -> test REFERENCES SaveMethodValue -> prodFakeStore.Save")
		}
		if hasEdge(res.Edges, "prod/prod.go:function:SaveMethodValue", "other/other_test.go:method:otherFakeStore.Save", EdgeKindReferences) {
			t.Errorf("unexpected prod -> test REFERENCES SaveMethodValue -> otherFakeStore.Save")
		}
		// Test -> prod interface dispatch must remain intact.
		if !hasEdge(res.Edges, "prod/prod_test.go:function:TestPersist", "prod/prod.go:method:RealStore.Save", EdgeKindCalls) {
			t.Errorf("missing test -> prod interface dispatch TestPersist -> RealStore.Save")
		}
	})
}

func assertDisallowedAndPreservedDispatchEdges(t *testing.T, edges []Edge) {
	t.Helper()

	forbidden := []struct{ src, dst, reason string }{
		{"prod/prod.go:function:Persist", "prod/prod_test.go:method:prodFakeStore.Save", "prod -> same-pkg test"},
		{"prod/prod.go:function:Persist", "other/other_test.go:method:otherFakeStore.Save", "prod -> cross-pkg test"},
		{"other/other.go:function:Touch", "prod/prod_test.go:method:prodFakeStore.Save", "prod -> cross-pkg test"},
		{"other/other.go:function:Touch", "other/other_test.go:method:otherFakeStore.Save", "prod -> same-pkg test"},
		{"prod/prod_test.go:function:TestPersist", "other/other_test.go:method:otherFakeStore.Save", "cross-pkg test -> test"},
		{"other/other_test.go:function:TestOther", "prod/prod_test.go:method:prodFakeStore.Save", "cross-pkg test -> test"},
	}
	for _, f := range forbidden {
		if hasEdge(edges, f.src, f.dst, EdgeKindCalls) {
			t.Errorf("unexpected disallowed %s CALLS edge %s -> %s", f.reason, f.src, f.dst)
		}
	}

	required := []struct{ src, dst, reason string }{
		{"prod/prod.go:function:Persist", "prod/prod.go:method:RealStore.Save", "prod -> prod"},
		{"other/other.go:function:Touch", "prod/prod.go:method:RealStore.Save", "prod -> prod"},
		{"prod/prod_test.go:function:TestPersist", "prod/prod.go:function:Persist", "test -> prod"},
		{"prod/prod_test.go:function:TestPersist", "prod/prod.go:function:testOnlyProdHelper", "test -> prod"},
		{"prod/prod_test.go:function:TestPersist", "prod/prod_test.go:method:prodFakeStore.Save", "same-pkg test -> test"},
		{"prod/prod_test.go:function:TestPersist", "prod/prod_test.go:function:helperInProdTest", "same-pkg test -> test"},
		{"other/other_test.go:function:TestOther", "other/other_test.go:method:otherFakeStore.Save", "same-pkg test -> test"},
	}
	for _, r := range required {
		if !hasEdge(edges, r.src, r.dst, EdgeKindCalls) {
			t.Errorf("missing required %s CALLS edge %s -> %s\nall edges: %+v", r.reason, r.src, r.dst, edges)
		}
	}
}

func TestIsDisallowedTestDispatchEdge(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		src    string
		srcPkg string
		dst    string
		dstPkg string
		expect bool
	}{
		{name: "prod_to_prod", src: "a/a.go", srcPkg: "ex/a", dst: "b/b.go", dstPkg: "ex/b", expect: false},
		{name: "test_to_prod", src: "a/a_test.go", srcPkg: "ex/a", dst: "b/b.go", dstPkg: "ex/b", expect: false},
		{name: "same_pkg_test_to_test", src: "a/a_test.go", srcPkg: "ex/a", dst: "a/b_test.go", dstPkg: "ex/a", expect: false},
		{name: "same_dir_internal_vs_external_test_pkg", src: "a/a_test.go", srcPkg: "ex/a", dst: "a/ext_test.go", dstPkg: "ex/a_test", expect: true},
		{name: "same_dir_external_to_external_test_pkg", src: "a/ext1_test.go", srcPkg: "ex/a_test", dst: "a/ext2_test.go", dstPkg: "ex/a_test", expect: false},
		{name: "root_same_pkg_test_to_test_dir_fallback", src: "a_test.go", dst: "b_test.go", expect: false},
		{name: "prod_to_same_pkg_test", src: "a/a.go", srcPkg: "ex/a", dst: "a/a_test.go", dstPkg: "ex/a", expect: true},
		{name: "prod_to_other_pkg_test", src: "a/a.go", srcPkg: "ex/a", dst: "b/b_test.go", dstPkg: "ex/b", expect: true},
		{name: "cross_pkg_test_to_test", src: "a/a_test.go", srcPkg: "ex/a", dst: "b/b_test.go", dstPkg: "ex/b", expect: true},
		{name: "root_to_subdir_test_dir_fallback", src: "a_test.go", dst: "a/a_test.go", expect: true},
		{name: "parent_to_child_pkg_test", src: "a/a_test.go", srcPkg: "ex/a", dst: "a/sub/b_test.go", dstPkg: "ex/a/sub", expect: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isDisallowedTestDispatchEdge(tc.src, tc.srcPkg, tc.dst, tc.dstPkg); got != tc.expect {
				t.Fatalf("isDisallowedTestDispatchEdge(%q, %q, %q, %q) = %v, want %v", tc.src, tc.srcPkg, tc.dst, tc.dstPkg, got, tc.expect)
			}
		})
	}
}
