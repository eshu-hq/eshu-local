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
	var star, total int
	for _, r := range ef.RawRefs {
		if r.EdgeKind != EdgeKindCalls || r.TargetName != "is_file" {
			continue
		}
		total++
		if r.Qualifier == "*" {
			star++
		}
		if r.Qualifier == "" {
			t.Errorf("chained is_file ref emitted empty qualifier: %+v (all=%+v)", r, ef.RawRefs)
		}
	}
	if total != 4 {
		t.Fatalf("is_file raw refs = %d, want 4 in %+v", total, ef.RawRefs)
	}
	if star == 0 {
		t.Errorf("expected at least one \"*\" unknown-receiver is_file ref in %+v", ef.RawRefs)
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
