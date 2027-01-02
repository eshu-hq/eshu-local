// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestOracle4DetectChangesBlastRadius verifies Oracle 4 across all four git
// diff modes: unstaged, staged=true, base_ref, and include_untracked=true,
// checking changed_files, enclosing changed_symbols, and affected_tests against
// an independent git diff -U0 + go/ast + SQLite reverse-reachability oracle.
func TestOracle4DetectChangesBlastRadius(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	repo := NewGitRepo(t, map[string]string{
		"go.mod": "module example.com/oracle4\n\ngo 1.24\n",
		"pkg/mathx/calc.go": `package mathx

func ComputeTax(amount int) int {
	return amount / 10
}

func FormatLabel(v int) string {
	if v > 0 {
		return "pos"
	}
	return "zero"
}
`,
		"pkg/app/service.go": `package app

import "example.com/oracle4/pkg/mathx"

func Checkout(amount int) int {
	return amount + mathx.ComputeTax(amount)
}
`,
		"pkg/app/service_test.go": `package app

import "testing"

func TestCheckout(t *testing.T) {
	if Checkout(100) != 110 {
		t.Fatal("bad")
	}
}
`,
	})
	baseSHA := strings.TrimSpace(repo.MustGit(t, "rev-parse", "HEAD"))

	RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
	db := OpenGraphDB(t, eshuHome, repo.Root)

	// 1. Unstaged edit inside ComputeTax.
	repo.WriteFile(t, "pkg/mathx/calc.go", `package mathx

func ComputeTax(amount int) int {
	return (amount * 15) / 100
}

func FormatLabel(v int) string {
	if v > 0 {
		return "pos"
	}
	return "zero"
}
`)
	assertDetectChangesParity := func(label string, args map[string]any, baseRef string, staged, untracked bool, expectFiles, expectSyms, expectTests []string) {
		t.Helper()
		RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
		want := ComputeExpectedGitChanges(t, repo, db, baseRef, staged, untracked)
		if !slices.Equal(want.ChangedFiles, expectFiles) {
			t.Fatalf("%s oracle changed_files = %v, want concrete %v", label, want.ChangedFiles, expectFiles)
		}
		if !slices.Equal(want.ChangedSymbolNames, expectSyms) {
			t.Fatalf("%s oracle changed_symbols = %v, want concrete %v", label, want.ChangedSymbolNames, expectSyms)
		}
		if !slices.Equal(want.AffectedTestNames, expectTests) {
			t.Fatalf("%s oracle affected_tests = %v, want concrete %v", label, want.AffectedTestNames, expectTests)
		}
		mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
			Surface:   "full",
			Shape:     "structured",
			AutoIndex: boolPtr(false),
		})
		defer mcp.Close()

		res := mcp.MustCallTool("detect_changes", args)
		var gotFiles []string
		for _, cf := range Items(t, res.Data, "changed_files") {
			gotFiles = append(gotFiles, StrField(cf, "path"))
		}
		slices.Sort(gotFiles)
		if !slices.Equal(gotFiles, expectFiles) {
			t.Errorf("%s changed_files = %v, want %v", label, gotFiles, expectFiles)
		}

		var gotSyms []string
		for _, cs := range Items(t, res.Data, "changed_symbols") {
			sym, _ := cs["symbol"].(map[string]any)
			gotSyms = append(gotSyms, StrField(sym, "name"))
		}
		slices.Sort(gotSyms)
		if !slices.Equal(gotSyms, expectSyms) {
			t.Errorf("%s changed_symbols = %v, want %v", label, gotSyms, expectSyms)
		}

		var gotTests []string
		for _, ts := range Items(t, res.Data, "affected_tests") {
			gotTests = append(gotTests, StrField(ts, "name"))
		}
		slices.Sort(gotTests)
		if !slices.Equal(gotTests, expectTests) {
			t.Errorf("%s affected_tests = %v, want %v", label, gotTests, expectTests)
		}
	}

	assertDetectChangesParity("unstaged", map[string]any{}, "", false, false,
		[]string{"pkg/mathx/calc.go"}, []string{"ComputeTax"}, []string{"TestCheckout"})

	// 2. Staged edit (stage the ComputeTax change).
	repo.MustGit(t, "add", "pkg/mathx/calc.go")
	assertDetectChangesParity("staged", map[string]any{"staged": true}, "", true, false,
		[]string{"pkg/mathx/calc.go"}, []string{"ComputeTax"}, []string{"TestCheckout"})

	// 3. Committed change diffed via base_ref.
	repo.MustGit(t, "commit", "-m", "update tax rate")
	assertDetectChangesParity("base_ref", map[string]any{"base_ref": baseSHA}, baseSHA, false, false,
		[]string{"pkg/mathx/calc.go"}, []string{"ComputeTax"}, []string{"TestCheckout"})

	// 4. Untracked Go file with include_untracked=true.
	repo.WriteFile(t, "pkg/mathx/extra.go", "package mathx\n\nfunc ExtraUntracked() int { return 9 }\n")
	assertDetectChangesParity("include_untracked", map[string]any{"include_untracked": true}, "", false, true,
		[]string{"pkg/mathx/extra.go"}, []string{"ExtraUntracked"}, nil)
}

// TestOracle5DeadCodeTruthAndBlockers verifies Oracle 5 comparing independent
// go/scanner + go/ast blocker scanning against CLI `dead-code --go-typecheck --json`
// and MCP `find_dead_code` across six scopes:
//
//	(a) clean Go package (exact, zero false-positive dead sibling/test-called funcs)
//	(b) real blocker packages (reflect, unsafe, //go:embed, encoding struct tag -> derived)
//	(c) raw-string directive test fixture (MUST stay exact!)
//	(d) whole-worktree (derived due to blockers)
//	(e) test-only Go scope
//	(f) mixed Go + YAML scope (and mixed Go + TS scope -> derived)
func TestOracle5DeadCodeTruthAndBlockers(t *testing.T) {
	t.Parallel()
	bin := OracleBinary(t)
	eshuHome := t.TempDir()

	rawStringTestSrc := "package rawdir\n\nimport \"testing\"\n\nfunc TestDirectiveFixture(t *testing.T) {\n" +
		"\tconst sample = `\n//go:linkname fake runtime.foo\n//go:embed data.txt\n`\n" +
		"\tif sample == \"\" || LiveHelper() != 1 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n"

	repo := NewGitRepo(t, map[string]string{
		"go.mod": "module example.com/oracle5\n\ngo 1.24\n",
		// (a) Clean Go package.
		"pkg/clean/clean.go": `package clean

func ExportedAPI() int {
	return siblingHelper()
}

func testOnlyHelper() int {
	return 7
}

func trulyUnusedHelper() int {
	return 99
}
`,
		"pkg/clean/sibling.go": `package clean

func siblingHelper() int {
	return 42
}
`,
		"pkg/clean/clean_test.go": `package clean

import "testing"

func TestClean(t *testing.T) {
	if ExportedAPI() != 42 || testOnlyHelper() != 7 {
		t.Fatal("bad")
	}
}
`,
		// (b) Real blocker packages.
		"pkg/blocked_reflect/refl.go": `package blocked_reflect

import "reflect"

func Inspect(v any) string {
	return reflect.TypeOf(v).String()
}
`,
		"pkg/blocked_unsafe/uns.go": `package blocked_unsafe

import "unsafe"

func SizeOfInt(v int) uintptr {
	return unsafe.Sizeof(v)
}
`,
		"pkg/blocked_embed/emb.go": `package blocked_embed

import _ "embed"

//go:embed data.txt
var embeddedData string

func Data() string { return embeddedData }
`,
		"pkg/blocked_embed/data.txt": "hello\n",
		"pkg/blocked_enc/enc.go": `package blocked_enc

import "encoding/json"

type Payload struct {
	Name string ` + "`json:\"name\"`" + `
}

func Encode(p Payload) ([]byte, error) {
	return json.Marshal(p)
}
`,
		// (c) Raw-string directive fixture (NO real directive; must stay exact!).
		"pkg/rawdir/raw.go": `package rawdir

func LiveHelper() int { return 1 }

func deadInRawDir() int { return 2 }
`,
		"pkg/rawdir/raw_test.go": rawStringTestSrc,
		// (e) Test-only Go package scope.
		"pkg/testonly/only_test.go": `package testonly

import "testing"

func TestOnlyPkg(t *testing.T) {
	if helperInTestOnly() != 1 {
		t.Fatal("bad")
	}
}

func helperInTestOnly() int { return 1 }
`,
		// (f) Mixed Go + YAML scope and Mixed Go + TS scope.
		"pkg/mixed_yaml/app.go": `package mixed_yaml

func RunYAML() int { return 1 }
`,
		"pkg/mixed_yaml/config.yaml": "mode: strict\n",
		"pkg/mixed_ts/app.go": `package mixed_ts

func RunTS() int { return 1 }
`,
		"pkg/mixed_ts/client.ts": "export function callTS(): number { return 1; }\n",
	})

	// Sanity-check our independent go/scanner oracle on rawdir_test.go vs real blockers.
	rawScan := ScanExpectedGoBlockers("pkg/rawdir/raw_test.go", []byte(rawStringTestSrc))
	if len(rawScan.BlockerKinds) != 0 {
		t.Fatalf("independent go/scanner reported false blockers on raw-string fixture: %v", rawScan.BlockerKinds)
	}
	for _, tc := range []struct {
		rel  string
		want string
	}{
		{"pkg/blocked_reflect/refl.go", "reflect_usage"},
		{"pkg/blocked_unsafe/uns.go", "unsafe_usage"},
		{"pkg/blocked_embed/emb.go", "go_embed"},
		{"pkg/blocked_enc/enc.go", "encoding_reflection"},
	} {
		scan := ScanExpectedGoBlockers(tc.rel, mustReadFile(t, filepath.Join(repo.Root, filepath.FromSlash(tc.rel))))
		if !slices.Contains(scan.BlockerKinds, tc.want) {
			t.Fatalf("independent oracle failed to detect %q in %s (got %v)", tc.want, tc.rel, scan.BlockerKinds)
		}
	}

	// Index with --go-typecheck once, then open MCP for parity assertions.
	RunIndexJSON(t, bin, eshuHome, repo.Root, "--go-typecheck")
	mcp := StartMCP(t, bin, eshuHome, repo.Root, MCPOptions{
		Surface:   "full",
		Shape:     "structured",
		AutoIndex: boolPtr(false),
	})

	scanScopeBlockerKinds := func(relFiles ...string) []string {
		t.Helper()
		set := map[string]bool{}
		for _, rel := range relFiles {
			scan := ScanExpectedGoBlockers(rel, mustReadFile(t, filepath.Join(repo.Root, filepath.FromSlash(rel))))
			for _, k := range scan.BlockerKinds {
				set[k] = true
			}
		}
		return sortedBoolKeys(set)
	}

	checkScope := func(scope string, goOnly, wantExact bool, wantDead, forbidDead, scopeGoFiles []string) {
		t.Helper()
		cliArgs := []string{"--go-typecheck"}
		mcpArgs := map[string]any{"limit": 100}
		if scope != "" {
			cliArgs = append(cliArgs, "--scope", scope)
			mcpArgs["scope_prefix"] = scope
		}
		cliRep := RunDeadCodeJSON(t, bin, eshuHome, repo.Root, cliArgs...)
		mcpRes := mcp.MustCallTool("find_dead_code", mcpArgs)
		AssertDeadCodeCLIMCPParity(t, scope, goOnly, cliRep, mcpRes)

		if cliRep.Analysis.ExactnessCertified != wantExact {
			t.Errorf("scope %q exactness_certified = %t, want %t (truth=%+v blockers=%+v)",
				scope, cliRep.Analysis.ExactnessCertified, wantExact, cliRep.Truth, cliRep.Analysis.ObservedBlockers)
		}
		if len(scopeGoFiles) > 0 {
			wantKinds := scanScopeBlockerKinds(scopeGoFiles...)
			gotSet := map[string]bool{}
			for _, b := range cliRep.Analysis.ObservedBlockers {
				gotSet[b.Kind] = true
			}
			gotKinds := sortedBoolKeys(gotSet)
			if !slices.Equal(gotKinds, wantKinds) {
				t.Errorf("scope %q observed blocker kinds = %v, want go/scanner ground truth %v (raw=%+v)",
					scope, gotKinds, wantKinds, cliRep.Analysis.ObservedBlockers)
			}
		}
		deadNames := map[string]bool{}
		for _, d := range cliRep.Dead {
			deadNames[d.Name] = true
		}
		for _, name := range wantDead {
			if !deadNames[name] {
				t.Errorf("scope %q missing expected dead symbol %q (got dead=%v)", scope, name, deadNames)
			}
		}
		for _, name := range forbidDead {
			if deadNames[name] {
				t.Errorf("scope %q false-positive dead symbol %q (got dead=%v)", scope, name, deadNames)
			}
		}
	}

	// (a) Clean Go package: exact, 0 blockers, trulyUnusedHelper dead, siblingHelper & testOnlyHelper NOT dead.
	checkScope("pkg/clean", true, true,
		[]string{"trulyUnusedHelper"}, []string{"siblingHelper", "testOnlyHelper", "ExportedAPI"},
		[]string{"pkg/clean/clean.go", "pkg/clean/sibling.go", "pkg/clean/clean_test.go"})

	// (b) Real blocker packages: derived, exactness_certified=false, exact blocker-kind parity.
	checkScope("pkg/blocked_reflect", true, false, nil, nil, []string{"pkg/blocked_reflect/refl.go"})
	checkScope("pkg/blocked_unsafe", true, false, nil, nil, []string{"pkg/blocked_unsafe/uns.go"})
	checkScope("pkg/blocked_embed", true, false, nil, nil, []string{"pkg/blocked_embed/emb.go"})
	checkScope("pkg/blocked_enc", true, false, nil, nil, []string{"pkg/blocked_enc/enc.go"})

	// (c) Raw-string directive fixture: MUST stay exact with 0 blockers!
	checkScope("pkg/rawdir", true, true,
		[]string{"deadInRawDir"}, []string{"LiveHelper"},
		[]string{"pkg/rawdir/raw.go", "pkg/rawdir/raw_test.go"})

	// (d) Whole-worktree: derived (blockers + non-Go TS file exist).
	checkScope("", false, false, nil, nil, nil)

	// (e) Test-only Go scope: CLI certifies exact with 0 dead symbols; MCP
	// currently downgrades test-only scopes to derived in eshu-mcp v0.3.2
	// (tracked in eshu-hq/eshu-mcp#193) while agreeing on 0 dead symbols.
	cliTestOnly := RunDeadCodeJSON(t, bin, eshuHome, repo.Root, "--go-typecheck", "--scope", "pkg/testonly")
	if !cliTestOnly.Analysis.ExactnessCertified || cliTestOnly.Truth.Level != "exact" || len(cliTestOnly.Dead) != 0 {
		t.Errorf("pkg/testonly CLI = certified=%t level=%q dead=%d, want exact/0",
			cliTestOnly.Analysis.ExactnessCertified, cliTestOnly.Truth.Level, len(cliTestOnly.Dead))
	}
	mcpTestOnly := mcp.MustCallTool("find_dead_code", map[string]any{"scope_prefix": "pkg/testonly", "limit": 100})
	if items := Items(t, mcpTestOnly.Data, "items"); len(items) != 0 {
		t.Errorf("pkg/testonly MCP dead items = %d, want 0", len(items))
	}
	mcpTestOnlyAnalysis, _ := mcpTestOnly.Data["analysis"].(map[string]any)
	mcpTestOnlyLevel := StrField(mcpTestOnly.Truth, "level")
	mcpTestOnlyCert := BoolField(mcpTestOnlyAnalysis, "exactness_certified")
	if mcpTestOnlyLevel != "derived" || mcpTestOnlyCert {
		t.Errorf("pkg/testonly MCP truth = level:%q certified:%t, want derived/false under eshu-mcp v0.3.2 (update assertion once eshu-hq/eshu-mcp#193 lands)",
			mcpTestOnlyLevel, mcpTestOnlyCert)
	}

	// (f) Mixed Go + TS scope must be derived; Go + YAML scope (where .yaml is
	// unindexed config, so indexed files in scope are Go-only with compiler_go
	// coverage and zero blockers) certifies exact with CLI/MCP parity.
	checkScope("pkg/mixed_ts", false, false, nil, nil, nil)
	checkScope("pkg/mixed_yaml", true, true, nil, []string{"RunYAML"}, []string{"pkg/mixed_yaml/app.go"})
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return b
}
