// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypecheck

import (
	"context"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

func hasCandidateUID(candidates []exactdeadcode.Candidate, uid string) bool {
	for _, c := range candidates {
		if c.UID == uid {
			return true
		}
	}
	return false
}

func assertNoProdToTestEdges(t *testing.T, edges []Edge) {
	t.Helper()
	for _, e := range edges {
		if !isGoTestPath(e.SourcePath) && isGoTestPath(e.TargetPath) {
			t.Errorf("unexpected prod -> *_test.go edge: %+v", e)
		}
	}
}

func TestAnalyzeProdToTestBridgePreservesExactDeadCodeSoundness(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod": "module example.com/soundbridge\n\ngo 1.24\n",
		"iface/iface.go": `package iface

type Store interface {
	Save()
}
`,
		"prod/prod.go": `package prod

import "example.com/soundbridge/iface"

type RealStore struct{}

func (*RealStore) Save() {}

func Persist(s iface.Store) {
	s.Save()
}

func PingAnon(v any) int {
	if p, ok := v.(interface{ Ping() int }); ok {
		return p.Ping()
	}
	return 0
}

func prodHelperUsedByTestDouble() {}

func prodHelperUsedByAnonTestDouble() {}
`,
		"prod/prod_test.go": `package prod

import "testing"

type usedFakeStore struct{}

func (*usedFakeStore) Save() {
	prodHelperUsedByTestDouble()
}

type unusedFakeStore struct{}

func (*unusedFakeStore) Save() {}

type usedAnonFake struct{}

func (*usedAnonFake) Ping() int {
	prodHelperUsedByAnonTestDouble()
	return 1
}

type unusedAnonFake struct{}

func (*unusedAnonFake) Ping() int {
	return 2
}

func TestPersistIndirectOnly(t *testing.T) {
	Persist(&usedFakeStore{})
	_ = PingAnon(&usedAnonFake{})
}
`,
	}

	runCheck := func(t *testing.T, files map[string]string) {
		t.Helper()
		dir := t.TempDir()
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

		// (a) Zero prod -> *_test.go edges.
		assertNoProdToTestEdges(t, res.Edges)

		snap := buildExactDeadCodeSnapshotForTest(t, dir, res)

		// (b) Default exactdeadcode (IncludeTests: false): helpers called only
		// via test doubles dispatched through prod interfaces must be
		// TestOnlyConsumers, never Dead.
		prodReport := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
		if prodReport.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("Truth.Level = %q (blockers=%+v), want exact", prodReport.Truth.Level, prodReport.Analysis.ObservedBlockers)
		}
		for _, uid := range []string{
			"prod/prod.go:function:prodHelperUsedByTestDouble",
			"prod/prod.go:function:prodHelperUsedByAnonTestDouble",
		} {
			if hasCandidateUID(prodReport.Dead, uid) {
				t.Errorf("%s was falsely certified dead; dead=%+v", uid, prodReport.Dead)
			}
			if !hasCandidateUID(prodReport.TestOnlyConsumers, uid) {
				t.Errorf("expected %s in TestOnlyConsumers, got %+v", uid, prodReport.TestOnlyConsumers)
			}
		}

		// (c) IncludeTests: true: used test doubles stay live while
		// uninstantiated dead test doubles are still reported dead.
		withTestsReport := exactdeadcode.Evaluate(snap, exactdeadcode.Options{IncludeTests: true})
		if withTestsReport.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("IncludeTests Truth.Level = %q, want exact", withTestsReport.Truth.Level)
		}
		for _, liveUID := range []string{
			"prod/prod_test.go:method:usedFakeStore.Save",
			"prod/prod_test.go:method:usedAnonFake.Ping",
		} {
			if hasCandidateUID(withTestsReport.Dead, liveUID) {
				t.Errorf("used test double %s was falsely certified dead; dead=%+v", liveUID, withTestsReport.Dead)
			}
		}
		for _, deadUID := range []string{
			"prod/prod_test.go:method:unusedFakeStore.Save",
			"prod/prod_test.go:method:unusedAnonFake.Ping",
		} {
			if !hasCandidateUID(withTestsReport.Dead, deadUID) {
				t.Errorf("uninstantiated test double %s should be dead; dead=%+v", deadUID, withTestsReport.Dead)
			}
		}
	}

	t.Run("rta_main_binary", func(t *testing.T) {
		t.Parallel()
		files := make(map[string]string, len(baseFiles)+1)
		for k, v := range baseFiles {
			files[k] = v
		}
		files["main.go"] = `package main

import "example.com/soundbridge/prod"

func main() {
	s := &prod.RealStore{}
	prod.Persist(s)
	_ = prod.PingAnon(s)
}
`
		runCheck(t, files)
	})

	t.Run("library_workspace_dispatch", func(t *testing.T) {
		t.Parallel()
		runCheck(t, baseFiles)
	})
}

func TestAnalyzeSameDirInternalVsExternalTestPackageNoCrossDispatch(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod": "module example.com/pkgtest\n\ngo 1.24\n",
		"iface/iface.go": `package iface

type Store interface {
	Save()
}
`,
		"store/store.go": `package store

import "example.com/pkgtest/iface"

type RealStore struct{}

func (*RealStore) Save() {}

func Persist(s iface.Store) {
	s.Save()
}
`,
		"store/store_test.go": `package store

import (
	"testing"

	"example.com/pkgtest/iface"
)

type internalFake struct{}

func (*internalFake) Save() {}

func TestInternal(t *testing.T) {
	var s iface.Store = &internalFake{}
	s.Save()
	Persist(s)
}
`,
		"store/export_test.go": `package store_test

import (
	"testing"

	"example.com/pkgtest/iface"
	"example.com/pkgtest/store"
)

type externalFake struct{}

func (*externalFake) Save() {}

func TestExternal(t *testing.T) {
	var s iface.Store = &externalFake{}
	s.Save()
	store.Persist(s)
}
`,
	}

	runCheck := func(t *testing.T, files map[string]string) {
		t.Helper()
		dir := t.TempDir()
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

		assertNoProdToTestEdges(t, res.Edges)

		if hasEdge(res.Edges, "store/store_test.go:function:TestInternal", "store/export_test.go:method:externalFake.Save", EdgeKindCalls) {
			t.Errorf("unexpected cross-package same-dir test CALLS edge TestInternal -> externalFake.Save")
		}
		if hasEdge(res.Edges, "store/export_test.go:function:TestExternal", "store/store_test.go:method:internalFake.Save", EdgeKindCalls) {
			t.Errorf("unexpected cross-package same-dir test CALLS edge TestExternal -> internalFake.Save")
		}

		if !hasEdge(res.Edges, "store/store.go:function:Persist", "store/store.go:method:RealStore.Save", EdgeKindCalls) {
			t.Errorf("missing Persist -> RealStore.Save")
		}
		if !hasEdge(res.Edges, "store/store_test.go:function:TestInternal", "store/store_test.go:method:internalFake.Save", EdgeKindCalls) {
			t.Errorf("missing TestInternal -> internalFake.Save")
		}
		if !hasEdge(res.Edges, "store/export_test.go:function:TestExternal", "store/export_test.go:method:externalFake.Save", EdgeKindCalls) {
			t.Errorf("missing TestExternal -> externalFake.Save")
		}
	}

	t.Run("rta_main_binary", func(t *testing.T) {
		t.Parallel()
		files := make(map[string]string, len(baseFiles)+1)
		for k, v := range baseFiles {
			files[k] = v
		}
		files["main.go"] = `package main

import "example.com/pkgtest/store"

func main() {
	store.Persist(&store.RealStore{})
}
`
		runCheck(t, files)
	})

	t.Run("library_workspace_dispatch", func(t *testing.T) {
		t.Parallel()
		runCheck(t, baseFiles)
	})
}

func runBothModes(t *testing.T, baseFiles map[string]string, mainGo string, check func(t *testing.T, files map[string]string)) {
	t.Helper()
	t.Run("rta_main_binary", func(t *testing.T) {
		t.Parallel()
		files := make(map[string]string, len(baseFiles)+1)
		for k, v := range baseFiles {
			files[k] = v
		}
		files["main.go"] = mainGo
		check(t, files)
	})
	t.Run("library_workspace_dispatch", func(t *testing.T) {
		t.Parallel()
		check(t, baseFiles)
	})
}

func TestAnalyzeInternalTestHelperDispatchesAnonInterfaceOnExternalTestDouble(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod":         "module example.com/exthelper\n\ngo 1.24\n",
		"store/store.go": "package store\n\nfunc ExportedEntry() {}\n\nfunc unexportedProdHelper() {}\n",
		"store/helper_test.go": `package store

func RunAnonHelper(v any) int {
	if p, ok := v.(interface{ Ping() int }); ok {
		return p.Ping()
	}
	return 0
}

func CallUnexportedProdHelper() { unexportedProdHelper() }
`,
		"store/external_test.go": `package store_test

import (
	"testing"

	"example.com/exthelper/store"
)

type extAnonFake struct{}

func (*extAnonFake) Ping() int {
	store.CallUnexportedProdHelper()
	return 1
}

func TestViaInternalHelper(t *testing.T) {
	_ = store.RunAnonHelper(&extAnonFake{})
}
`,
	}

	mainGo := "package main\n\nimport \"example.com/exthelper/store\"\n\nfunc main() { store.ExportedEntry() }\n"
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
		if hasEdge(res.Edges, "store/helper_test.go:function:RunAnonHelper", "store/external_test.go:method:extAnonFake.Ping", EdgeKindCalls) {
			t.Errorf("unexpected cross-package test CALLS edge RunAnonHelper -> extAnonFake.Ping")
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
		if hasCandidateUID(withTests.Dead, "store/external_test.go:method:extAnonFake.Ping") {
			t.Errorf("extAnonFake.Ping was falsely certified dead; dead=%+v", withTests.Dead)
		}
	})
}

func TestAnalyzeProdStructWithTestOnlyMethodPreservesSoundness(t *testing.T) {
	t.Parallel()

	baseFiles := map[string]string{
		"go.mod":         "module example.com/prodmethodtest\n\ngo 1.24\n",
		"iface/iface.go": "package iface\n\ntype Store interface { Save() }\n",
		"prod/prod.go": `package prod

import "example.com/prodmethodtest/iface"

type RealStore struct{}

func Persist(s iface.Store) {
	if s != nil {
		s.Save()
	}
}

func PingAnon(v any) int {
	if p, ok := v.(interface{ Ping() int }); ok {
		return p.Ping()
	}
	return 0
}

func prodHelperFromTestMethod() {}

func prodHelperFromAnonTestMethod() {}
`,
		"prod/prod_test.go": `package prod

import "testing"

func (*RealStore) Save() { prodHelperFromTestMethod() }

func (*RealStore) Ping() int {
	prodHelperFromAnonTestMethod()
	return 1
}

func TestProdStructTestMethods(t *testing.T) {
	Persist(&RealStore{})
	_ = PingAnon(&RealStore{})
}
`,
	}

	mainGo := "package main\n\nimport \"example.com/prodmethodtest/prod\"\n\nfunc main() { prod.Persist(nil); _ = prod.PingAnon(&prod.RealStore{}) }\n"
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

		snap := buildExactDeadCodeSnapshotForTest(t, dir, res)
		prodReport := exactdeadcode.Evaluate(snap, exactdeadcode.Options{})
		if prodReport.Truth.Level != exactdeadcode.TruthExact {
			t.Fatalf("Truth.Level = %q, want exact", prodReport.Truth.Level)
		}
		for _, uid := range []string{
			"prod/prod.go:function:prodHelperFromTestMethod",
			"prod/prod.go:function:prodHelperFromAnonTestMethod",
		} {
			if hasCandidateUID(prodReport.Dead, uid) {
				t.Errorf("%s was falsely certified dead; dead=%+v", uid, prodReport.Dead)
			}
			if !hasCandidateUID(prodReport.TestOnlyConsumers, uid) {
				t.Errorf("expected %s in TestOnlyConsumers, got %+v", uid, prodReport.TestOnlyConsumers)
			}
		}
	})
}
