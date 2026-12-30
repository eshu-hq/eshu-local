// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"testing"
)

// TestExtract13582PythonChainedReceiverQualifier locks #13582 bug 1 at the
// extractor layer: chained Python attribute calls must never look like
// unqualified free-function calls, in both tree-sitter and lexical modes.
func TestExtract13582PythonChainedReceiverQualifier(t *testing.T) {
	ef := extractFileContent("app/main.py", "h-13582-py", "python",
		nonGoExtractorForLanguage("python"), []byte(`class Repo:
    def check(self, path, paths):
        a = (self.git_dir / "HEAD").is_file()
        b = make_path().is_file()
        c = paths[0].is_file()
        d = path.is_file()
        return a
`))
	var star, pathQual, total int
	for _, r := range ef.RawRefs {
		if r.EdgeKind != EdgeKindCalls || r.TargetName != "is_file" {
			continue
		}
		total++
		switch r.Qualifier {
		case "*":
			star++
		case "path":
			pathQual++
		case "":
			t.Errorf("chained is_file ref emitted empty qualifier: %+v (all=%+v)", r, ef.RawRefs)
		default:
			t.Errorf("unexpected is_file qualifier %q: %+v", r.Qualifier, r)
		}
	}
	if total != 4 {
		t.Fatalf("is_file raw refs = %d, want 4 in %+v", total, ef.RawRefs)
	}
	if star != 3 || pathQual != 1 {
		t.Errorf("is_file qualifiers: star=%d path=%d, want star=3 path=1 in %+v", star, pathQual, ef.RawRefs)
	}
}

// TestResolve13582PythonUnknownReceiverNoFreeFunction locks #13582 bug 1 at
// the resolver layer, including plain path.is_file() with a named qualifier.
func TestResolve13582PythonUnknownReceiverNoFreeFunction(t *testing.T) {
	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"ui/screen.py":            "def is_file():\n    return True\n",
		"py_lib/utils/helpers.py": "def py_util():\n    return 1\n",
		"app/main.py": `import utils

class Repo:
    def check(self, path, paths):
        a = (self.git_dir / "HEAD").is_file()
        b = path.is_file()
        c = paths[0].is_file()
        d = make_path().is_file()
        return a

def bare_call():
    return is_file()

def run_py():
    return utils.py_util()
`,
	})
	testAssertNoCallEdge(t, ctx, store, "check", "python", "is_file", "python")
	// Positive controls: bare free call and imported-module call still work.
	testAssertHasCallEdge(t, ctx, store, "bare_call", "python", "is_file", "python")
	testAssertHasCallEdge(t, ctx, store, "run_py", "python", "py_util", "python")
}

// TestResolve13582RustStdlibUnknownReceiver locks #13582 bug 2: Rust stdlib
// method names on unknown receivers must not hijack unrelated struct methods.
func TestResolve13582RustStdlibUnknownReceiver(t *testing.T) {
	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"src/memory.rs": `pub struct MemoryUpdate;

impl MemoryUpdate {
    pub fn is_empty(&self) -> bool { true }
    pub fn check_empty(&self) -> bool { self.is_empty() }
}

pub struct EmbeddingStore;

impl EmbeddingStore {
    pub fn insert(&mut self, v: i32) {}
}

pub struct FileHashCache;

impl FileHashCache {
    pub fn remove(&mut self, v: i32) {}
    pub fn custom_lookup(&self) -> i32 { 1 }
}
`,
		"src/impact.rs": `pub fn analyze() {
    let changed_files: Vec<i32> = Vec::new();
    let _ = changed_files.is_empty();
    let mut all_impacted: Vec<i32> = Vec::new();
    all_impacted.insert(0, 1);
    let _ = all_impacted.remove(0);
    let _ = changed_files.len();
}

pub fn use_cache(cache: FileHashCache) -> i32 {
    cache.custom_lookup()
}
`,
	})
	testAssertNoCallEdge(t, ctx, store, "analyze", "rust", "is_empty", "rust")
	testAssertNoCallEdge(t, ctx, store, "analyze", "rust", "insert", "rust")
	testAssertNoCallEdge(t, ctx, store, "analyze", "rust", "remove", "rust")
	// Positive controls: self receiver and non-stdlib cross-file method.
	testAssertHasCallEdge(t, ctx, store, "check_empty", "rust", "is_empty", "rust")
	testAssertHasCallEdge(t, ctx, store, "use_cache", "rust", "custom_lookup", "rust")
}

// TestResolve13582CNoCppMethodAndFnPtrRefs locks #13582 bug 3: C CALLS never
// match C++ methods, C free-function interop stays, and C function-pointer
// values emit REFERENCES.
func TestResolve13582CNoCppMethodAndFnPtrRefs(t *testing.T) {
	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"cpp_pkg/main.cpp": `class CppSvc {
public:
    int method(int x) { return x + 1; }
};

int cpp_free_helper(int x) { return x * 2; }
`,
		"c_pkg/main.c": `struct CSvc { int (*method)(int); int (*fn)(int); };

int c_target(int x) { return x + 1; }
int c_designated(int x) { return x + 2; }
int c_cb(int x) { return x + 3; }
int c_global(int x) { return x + 4; }
struct CSvc global_svc = { .fn = c_global };
int run_with_cb(int (*cb)(int)) { return cb(1); }

int use_svc(struct CSvc s, int x) {
    return s.method(x);
}

int c_main_entry(int x) {
    struct CSvc s = { c_target };
    struct CSvc t = { .fn = c_designated };
    int y = run_with_cb(c_cb);
    return cpp_free_helper(x) + y + s.method(x) + t.fn(x);
}
`,
	})
	// C field call s.method() must not leak to CppSvc.method (cpp method).
	cCalls := testQueryEdgesFromPath(t, ctx, store, "c_pkg/main.c", EdgeKindCalls)
	for _, e := range cCalls {
		if e.TargetUID == "cpp_pkg/main.cpp:method:CppSvc.method" {
			t.Errorf("C CALLS leaked to C++ method: %+v", e)
		}
	}
	// Positive control: C -> C++ free function still resolves.
	testAssertHasCallEdge(t, ctx, store, "c_main_entry", "c", "cpp_free_helper", "cpp")
	// Function-pointer values become REFERENCES to the C functions.
	refs := testQueryEdgesFromPath(t, ctx, store, "c_pkg/main.c", EdgeKindReferences)
	wants := []string{
		"c_pkg/main.c:function:c_target",
		"c_pkg/main.c:function:c_designated",
		"c_pkg/main.c:function:c_cb",
	}
	// File-scope initializers are attributed to the file module in the
	// tree-sitter path; the lexical scanner only scans function bodies.
	if nonGoExtractorForLanguage("c") == ExtractorTreeSitter {
		wants = append(wants, "c_pkg/main.c:function:c_global")
	}
	for _, want := range wants {
		if !testHasEdgeTarget(refs, want) {
			t.Errorf("missing REFERENCES edge to %s; got %+v", want, refs)
		}
	}
}

// TestResolve13582PythonStdlibUnknownReceiverNoMethodHijack locks F1:
// literal, call, and unknown-receiver Python stdlib/pathlib methods never
// hijack unrelated repo methods via repo_unique_name, while known/self
// receivers and non-stdlib methods still resolve.
func TestResolve13582PythonStdlibUnknownReceiverNoMethodHijack(t *testing.T) {
	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"ui/screen.py": "def is_file():\n    return True\n",
		"lib/joiner.py": `class Joiner:
    def join(self, items):
        return "".join(items)

    def strip(self, text):
        return text

    def use_self(self, items):
        return self.join(items)

    @classmethod
    def use_cls(cls, items):
        return cls.join(cls, items)

class PathChecker:
    def is_file(self):
        return False

class Cache:
    def set(self, k, v):
        return v
`,
		"app/caller.py": `from lib.joiner import Joiner

class Worker:
    def __init__(self, git_dir, cache):
        self.git_dir = git_dir
        self.cache = cache

    def format_values(self, parts, s, path):
        a = ",".join(parts)
        b = str(s).strip()
        c = (self.git_dir / "HEAD").is_file()
        d = path.is_file()
        return a, b, c, d

    def call_known(self, items):
        self.cache.set("k", items)
        return Joiner.join(items)
`,
	})
	testAssertNoCallEdge(t, ctx, store, "format_values", "python", "join", "python")
	testAssertNoCallEdge(t, ctx, store, "format_values", "python", "strip", "python")
	testAssertNoCallEdge(t, ctx, store, "format_values", "python", "is_file", "python")
	// Positive controls: self/cls/class receivers and non-stdlib methods.
	testAssertHasCallEdge(t, ctx, store, "use_self", "python", "join", "python")
	testAssertHasCallEdge(t, ctx, store, "use_cls", "python", "join", "python")
	testAssertHasCallEdge(t, ctx, store, "call_known", "python", "join", "python")
	testAssertHasCallEdge(t, ctx, store, "call_known", "python", "set", "python")
}

// TestResolve13582RustModAndCratePathLexicalAndCGO locks F2: Rust `mod util;`
// and `crate::util::helper()` resolve via import_binding in both CGO and
// CGO_ENABLED=0 lexical modes.
func TestResolve13582RustModAndCratePathLexicalAndCGO(t *testing.T) {
	mainSrc := `mod util;

pub fn via_mod() -> i32 {
    util::helper()
}

pub fn via_crate() -> i32 {
    crate::util::helper()
}
`
	otherSrc := `pub fn other_crate() -> i32 {
    crate::util::helper()
}
`
	// Directly verify lexical extractor emits IMPORTS for mod and crate:: paths
	// even when running under CGO=1.
	efLex := extractLexicalFile(extractedFile{
		Path: "src/main.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src",
	}, []byte(mainSrc))
	var sawModImport, sawCrateImport bool
	for _, r := range efLex.RawRefs {
		if r.EdgeKind != EdgeKindImports {
			continue
		}
		if r.TargetName == "util" && r.Qualifier == "util" {
			sawModImport = true
		}
		if r.TargetName == "crate::util" && r.Qualifier == "util" {
			sawCrateImport = true
		}
	}
	if !sawModImport || !sawCrateImport {
		t.Fatalf("lexical Rust imports missing (mod=%v, crate=%v) in %+v", sawModImport, sawCrateImport, efLex.RawRefs)
	}

	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"src/util.rs":  "pub fn helper() -> i32 { 1 }\n",
		"src/main.rs":  mainSrc,
		"src/other.rs": otherSrc,
	})
	testAssertHasCallEdge(t, ctx, store, "via_mod", "rust", "helper", "rust")
	testAssertHasCallEdge(t, ctx, store, "via_crate", "rust", "helper", "rust")
	testAssertHasCallEdge(t, ctx, store, "other_crate", "rust", "helper", "rust")
}

// TestResolve13582CFnPtrShadowingAndLexicalComparison locks F3 and F4:
// C parameters/locals must not emit bogus REFERENCES to same-named functions,
// and lexical C initializer scanning must ignore ==, !=, <=, >= comparisons.
func TestResolve13582CFnPtrShadowingAndLexicalComparison(t *testing.T) {
	cSrc := `int len(int x) { return x; }
int calc(int x) { return x + 2; }
int cb(int x) { return x + 1; }
int other(int x) { return x; }
int run_cb(int (*fn)(int)) { return fn(1); }

int takes_param(int len, int calc) {
    return other(len) + other(calc);
}

int takes_local(void) {
    int len = 7, calc = 9;
    return other(len) + other(calc);
}

int takes_ptr_param(int *calc) {
    return other(*calc);
}

int takes_fnptr_param(int (*cb)(int)) {
    return run_cb(cb);
}

int takes_for_local(void) {
    for (int calc = 0; calc < 1; calc++) {
        other(calc);
    }
    return 0;
}

int guard_comparisons(int a, int b) {
    if (a == b) {
        calc, cb;
    }
    if (a != b) {
        cb, calc;
    }
    if (a <= b) {
        calc, a;
    }
    if (a >= b) {
        cb, b;
    }
    return 0;
}

int passes_real_fn(void) {
    return other(len) + other(calc) + run_cb(cb);
}
`
	// Verify lexical path directly (covers CGO=0 behavior even under CGO=1).
	efLex := extractLexicalFile(extractedFile{
		Path: "c_pkg/shadow.c", Language: "c", Extractor: ExtractorLexical, ModulePath: "c_pkg",
	}, []byte(cSrc))
	for _, r := range efLex.RawRefs {
		if r.EdgeKind != EdgeKindReferences {
			continue
		}
		if r.SourceUID == "c_pkg/shadow.c:function:guard_comparisons" {
			t.Errorf("lexical comparison triggered bogus C REFERENCES: %+v", r)
		}
		if r.SourceUID != "c_pkg/shadow.c:function:passes_real_fn" &&
			(r.TargetName == "len" || r.TargetName == "calc" || r.TargetName == "cb") {
			t.Errorf("lexical shadowed C param/local emitted bogus REFERENCES: %+v", r)
		}
	}

	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{"c_pkg/shadow.c": cSrc})
	refs := testQueryEdgesFromPath(t, ctx, store, "c_pkg/shadow.c", EdgeKindReferences)
	shadowedCallers := map[string]bool{
		"c_pkg/shadow.c:function:takes_param":       true,
		"c_pkg/shadow.c:function:takes_local":       true,
		"c_pkg/shadow.c:function:takes_ptr_param":   true,
		"c_pkg/shadow.c:function:takes_fnptr_param": true,
		"c_pkg/shadow.c:function:takes_for_local":   true,
		"c_pkg/shadow.c:function:guard_comparisons": true,
	}
	for _, e := range refs {
		if shadowedCallers[e.SourceUID] &&
			(e.TargetUID == "c_pkg/shadow.c:function:len" ||
				e.TargetUID == "c_pkg/shadow.c:function:calc" ||
				e.TargetUID == "c_pkg/shadow.c:function:cb") {
			t.Errorf("shadowed/comparison C code emitted bogus REFERENCES: %+v", e)
		}
	}
	wants := []string{
		"c_pkg/shadow.c:function:calc",
		"c_pkg/shadow.c:function:cb",
	}
	if nonGoExtractorForLanguage("c") == ExtractorTreeSitter {
		wants = append(wants, "c_pkg/shadow.c:function:len")
	}
	for _, want := range wants {
		if !testHasEdgeTarget(refs, want) {
			t.Errorf("positive control missing REFERENCES to %s; got %+v", want, refs)
		}
	}
}

// TestResolve13582PythonClosureAndRustInlineModCollision locks advisory P2
// fixes 1 and 2: Python method-nested closure self calls (positive + top-level
// def negative) and lexical Rust inline-mod vs crate::/super:: collision.
func TestResolve13582PythonClosureAndRustInlineModCollision(t *testing.T) {
	ctx := context.Background()
	pyStore := testOpenAndIndex(t, map[string]string{
		"app/base.py": "class Base:\n    def get(self, k):\n        return k\n",
		"app/sub.py": `from app.base import Base

class Sub(Base):
    def f(self):
        def inner():
            return self.get("k")
        return inner()
`,
		"app/fn_sub.py": `def Sub():
    def inner():
        return Sub.get("k")
    return inner()
`,
	})
	if !testHasEdgeTarget(testQueryEdgesFromPath(t, ctx, pyStore, "app/sub.py", EdgeKindCalls), "app/base.py:method:Base.get") {
		t.Errorf("Python method-nested closure self.get failed to resolve to Base.get")
	}
	if edges := testQueryEdgesFromPath(t, ctx, pyStore, "app/fn_sub.py", EdgeKindCalls); testHasEdgeTarget(edges, "app/base.py:method:Base.get") {
		t.Errorf("module-level def Sub nested call falsely resolved to Base.get: %+v", edges)
	}

	rsSub := `mod util {
    pub fn helper() -> i32 { 1 }
}

pub fn call_local() -> i32 { util::helper() }
pub fn call_self() -> i32 { self::util::helper() }
pub fn call_crate() -> i32 { crate::util::helper() }
pub fn call_super() -> i32 { super::util::helper() }
`
	efRs := extractLexicalFile(extractedFile{
		Path: "src/feature/sub.rs", Language: "rust", Extractor: ExtractorLexical, ModulePath: "src/feature",
	}, []byte(rsSub))
	wantQual := map[string]string{
		"src/feature/sub.rs:function:call_local": "util::",
		"src/feature/sub.rs:function:call_self":  "util::",
		"src/feature/sub.rs:function:call_crate": "util",
		"src/feature/sub.rs:function:call_super": "util",
	}
	for _, r := range efRs.RawRefs {
		if want, ok := wantQual[r.SourceUID]; ok && r.TargetName == "helper" && r.Qualifier != want {
			t.Errorf("lexical Rust %s qualifier = %q, want %q", r.SourceUID, r.Qualifier, want)
		}
	}
	rsStore := testOpenAndIndex(t, map[string]string{
		"src/util.rs":        "pub fn helper() -> i32 { 10 }\n",
		"src/feature/sub.rs": rsSub,
	})
	rsEdges := testQueryEdgesFromPath(t, ctx, rsStore, "src/feature/sub.rs", EdgeKindCalls)
	checkEdge := func(src, dst, method string) {
		for _, e := range rsEdges {
			if e.SourceUID == src && e.TargetUID == dst && e.ResolutionMethod == method {
				return
			}
		}
		t.Errorf("missing edge %s -> %s (%s) in %+v", src, dst, method, rsEdges)
	}
	checkEdge("src/feature/sub.rs:function:call_local", "src/feature/sub.rs:function:helper", ResolutionSameFile)
	checkEdge("src/feature/sub.rs:function:call_self", "src/feature/sub.rs:function:helper", ResolutionSameFile)
	checkEdge("src/feature/sub.rs:function:call_crate", "src/util.rs:function:helper", ResolutionImportBinding)
	checkEdge("src/feature/sub.rs:function:call_super", "src/util.rs:function:helper", ResolutionImportBinding)
}
