// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"testing"
)

// TestResolve13582LexicalCControlFlowAndCompoundAssign locks P1 #1: lexical C
// initializer scanning rejects control-flow headers and compound assignments.
func TestResolve13582LexicalCControlFlowAndCompoundAssign(t *testing.T) {
	cSrc := `int cb(int x) { return x; }
int calc(int x) { return x + 1; }
int f(void) { return 1; }

int control_headers(int n, int flags) {
    int i, c, *p;
    for (i = 0; i < n; i++) {
        cb, calc;
    }
    while ((c = f()) != EOF) {
        cb, calc;
    }
    if ((p = f()) != NULL) {
        cb, calc;
    }
    if (flags |= BIT) {
        cb, calc;
    }
    if (flags += 1) {
        cb, calc;
    }
    switch (i = f()) {
    case 1:
        cb, calc;
        break;
    }
    return 0;
}
`
	for _, op := range []string{"==", "!=", "<=", ">=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^="} {
		if hasSingleAssign("a " + op + " b") {
			t.Errorf("hasSingleAssign(%q) = true, want false", "a "+op+" b")
		}
	}
	if !hasSingleAssign("struct S s = ") {
		t.Errorf("hasSingleAssign(%q) = false, want true", "struct S s = ")
	}
	efLex := extractLexicalFile(extractedFile{
		Path: "c_pkg/ctrl.c", Language: "c", Extractor: ExtractorLexical, ModulePath: "c_pkg",
	}, []byte(cSrc))
	for _, r := range efLex.RawRefs {
		if r.EdgeKind == EdgeKindReferences && r.SourceUID == "c_pkg/ctrl.c:function:control_headers" {
			t.Errorf("control-flow header or compound op triggered bogus C REFERENCES: %+v", r)
		}
	}
}

// TestResolve13582CBareIdentNoCppMethodRef locks P1 #2: C bare-identifier
// REFERENCES never resolve to C++ class methods while still resolving C++ free
// functions.
func TestResolve13582CBareIdentNoCppMethodRef(t *testing.T) {
	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"cpp_pkg/buf.cpp": `class Buffer {
public:
    void reset() {}
};

int cpp_free_cb(int x) { return x; }
`,
		"c_pkg/use.c": `void log_val(int x) {}
int run_cb(int (*fn)(int)) { return fn(1); }

int use_non_local(void) {
    log_val(reset);
    return run_cb(cpp_free_cb);
}
`,
	})
	refs := testQueryEdgesFromPath(t, ctx, store, "c_pkg/use.c", EdgeKindReferences)
	for _, e := range refs {
		if e.TargetUID == "cpp_pkg/buf.cpp:method:Buffer.reset" {
			t.Errorf("C REFERENCES leaked to C++ class method: %+v", e)
		}
	}
	if !testHasEdgeTarget(refs, "cpp_pkg/buf.cpp:function:cpp_free_cb") {
		t.Errorf("missing positive-control REFERENCES edge to cpp_free_cb; got %+v", refs)
	}
}

// TestResolve13582NonStdlibUnknownReceiverNoFreeFunction locks P1 #3:
// non-stdlib method names on unknown receivers in explicit-receiver languages
// (Python, Rust) never bind to top-level free functions, while Rust same-file
// inline_mod::helper() still resolves.
func TestResolve13582NonStdlibUnknownReceiverNoFreeFunction(t *testing.T) {
	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"ui/probes.py": "def custom_probe():\n    return 1\n",
		"app/main.py": `def probe_attr(obj, a, b):
    obj.custom_probe()
    (a / b).custom_probe()

def probe_free():
    return custom_probe()
`,
		"src/free.rs": "pub fn custom_free() -> i32 { 1 }\n",
		"src/caller.rs": `mod inline_mod {
    pub fn helper() -> i32 { 42 }
}

pub fn call_on_unknown(obj: UnknownType) -> i32 {
    obj.custom_free()
}

pub fn call_inline() -> i32 {
    inline_mod::helper()
}
`,
		"src/same_file.rs": `mod inline_mod {
    pub fn local_mod_helper() -> i32 { 7 }
}

pub fn same_free() -> i32 { 1 }

pub fn same_obj_call(obj: UnknownType) -> i32 {
    obj.same_free()
}

pub fn same_chained_call() -> i32 {
    get_obj().same_free()
}

pub fn same_inline_call() -> i32 {
    inline_mod::local_mod_helper()
}
`,
	})
	testAssertNoCallEdge(t, ctx, store, "probe_attr", "python", "custom_probe", "python")
	testAssertHasCallEdge(t, ctx, store, "probe_free", "python", "custom_probe", "python")
	testAssertNoCallEdge(t, ctx, store, "call_on_unknown", "rust", "custom_free", "rust")
	testAssertHasCallEdge(t, ctx, store, "call_inline", "rust", "helper", "rust")
	testAssertNoCallEdge(t, ctx, store, "same_obj_call", "rust", "same_free", "rust")
	testAssertNoCallEdge(t, ctx, store, "same_chained_call", "rust", "same_free", "rust")
	testAssertHasCallEdge(t, ctx, store, "same_inline_call", "rust", "local_mod_helper", "rust")
}

// TestResolve13582InheritedSelfStdlibMethod locks P2 #1: self/Self calls
// rewritten to the enclosing class/struct receiver still resolve inherited
// stdlib-named methods (Python subclass self.get and Rust trait default
// self.is_empty).
func TestResolve13582InheritedSelfStdlibMethod(t *testing.T) {
	pyMeta := fileResolveMeta{Path: "app/sub.py", Language: "python"}
	if !sourceUIDHasReceiver(pyMeta, "app/sub.py:method:Sub.f", "Sub", nil) {
		t.Errorf("sourceUIDHasReceiver failed on normal method UID")
	}
	if !sourceUIDHasReceiver(pyMeta, "app/sub.py:method:Sub.f#2", "Sub", nil) {
		t.Errorf("sourceUIDHasReceiver failed on #N-suffixed method UID")
	}
	if sourceUIDHasReceiver(pyMeta, "app/sub.py:method:Sub.f", "Base", nil) {
		t.Errorf("sourceUIDHasReceiver matched wrong receiver")
	}
	if sourceUIDHasReceiver(pyMeta, "app/sub.py:function:Sub", "Sub", nil) {
		t.Errorf("sourceUIDHasReceiver matched non-method UID")
	}

	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"app/base.py": `class Base:
    def get(self, k):
        return k
`,
		"app/sub.py": `from app.base import Base

class Sub(Base):
    def f(self, k):
        return self.get(k)
`,
		"src/trait_default.rs": `pub trait MyTrait {
    fn is_empty(&self) -> bool {
        true
    }
}

pub struct Foo;

impl MyTrait for Foo {
    fn check(&self) -> bool {
        self.is_empty()
    }
}
`,
	})
	testAssertHasCallEdge(t, ctx, store, "f", "python", "get", "python")
	testAssertHasCallEdge(t, ctx, store, "check", "rust", "is_empty", "rust")
}

// TestResolve13582CLocalShadowingAndScope locks P2 #2: local fn-ptr
// declarations, post-pointer const/volatile/restrict qualifiers, single-line
// function locals, brace-scoped for-loop locals, and tree-sitter
// __attribute__((unused)) locals.
func TestResolve13582CLocalShadowingAndScope(t *testing.T) {
	cSrc := `int len(int x) { return x; }
int calc(int x) { return x + 2; }
int cb(int x) { return x + 1; }
int other(int x) { return x; }
int run_cb(int (*fn)(int)) { return fn(1); }

int local_fnptr(void) {
    int (*cb)(int) = NULL;
    return run_cb(cb);
}

int post_ptr_const(void) {
    int * const calc = NULL;
    const char * volatile restrict len = NULL;
    return other(calc) + other(len);
}

int single_line_local(void) { int len = 7; return other(len); }

int post_loop_real(void) {
    for (int calc = 0; calc < 1; calc++) {
        other(calc);
    }
    return run_cb(calc);
}
`
	efLex := extractLexicalFile(extractedFile{
		Path: "c_pkg/scope.c", Language: "c", Extractor: ExtractorLexical, ModulePath: "c_pkg",
	}, []byte(cSrc))
	var sawPostLoopCalc bool
	for _, r := range efLex.RawRefs {
		if r.EdgeKind != EdgeKindReferences {
			continue
		}
		switch r.SourceUID {
		case "c_pkg/scope.c:function:local_fnptr",
			"c_pkg/scope.c:function:post_ptr_const",
			"c_pkg/scope.c:function:single_line_local":
			if r.TargetName == "len" || r.TargetName == "calc" || r.TargetName == "cb" {
				t.Errorf("lexical shadowed local emitted bogus REFERENCES: %+v", r)
			}
		case "c_pkg/scope.c:function:post_loop_real":
			if r.TargetName == "calc" {
				if r.Line < 24 {
					t.Errorf("for-loop local emitted bogus REFERENCES inside loop: %+v", r)
				} else {
					sawPostLoopCalc = true
				}
			}
		}
	}
	if !sawPostLoopCalc {
		t.Errorf("missing post-loop REFERENCES to real function calc in %+v", efLex.RawRefs)
	}

	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"c_pkg/scope.c": cSrc,
		"c_pkg/attr.c": `int len(int x) { return x; }
int cb(int x) { return x + 1; }
int other(int x) { return x; }
int run_cb(int (*fn)(int)) { return fn(1); }

int attr_locals(void) {
    int len __attribute__((unused)) = 7;
    int (*cb)(int) __attribute__((unused)) = NULL;
    return other(len) + run_cb(cb);
}
`,
	})
	refs := testQueryEdgesFromPath(t, ctx, store, "c_pkg/scope.c", EdgeKindReferences)
	if !testHasEdgeTarget(refs, "c_pkg/scope.c:function:calc") {
		t.Errorf("missing resolved post-loop REFERENCES to calc; got %+v", refs)
	}
	for _, e := range refs {
		if e.SourceUID == "c_pkg/scope.c:function:local_fnptr" ||
			e.SourceUID == "c_pkg/scope.c:function:post_ptr_const" ||
			e.SourceUID == "c_pkg/scope.c:function:single_line_local" {
			t.Errorf("shadowed C local resolved bogus REFERENCES: %+v", e)
		}
	}
	if nonGoExtractorForLanguage("c") == ExtractorTreeSitter {
		attrRefs := testQueryEdgesFromPath(t, ctx, store, "c_pkg/attr.c", EdgeKindReferences)
		for _, e := range attrRefs {
			if e.SourceUID == "c_pkg/attr.c:function:attr_locals" {
				t.Errorf("__attribute__((unused)) local emitted bogus REFERENCES: %+v", e)
			}
		}
	}
}

// TestResolve13582CSignatureLineAndNestedInit locks P2 #3 and Advisory P3:
// signature-line types never emit REFERENCES, nested initializers extract all
// callback items, and call_expression inside nested initializers is preserved.
func TestResolve13582CSignatureLineAndNestedInit(t *testing.T) {
	cSrc := `typedef int MyTypedef;
struct Inner { int (*fn)(int); };
struct Outer { struct Inner a; int (*b)(int); int c; };

int c_first(int x) { return x + 1; }
int c_second(int x) { return x + 2; }
int c_arg(int x) { return x + 3; }
int make_val(int (*fn)(int)) { return fn(1); }

int sig_only(MyTypedef) { return 0; }

int nested_init(void) {
    struct Outer s = { .a = { c_first }, .b = c_second, .c = make_val(c_arg) };
    return s.c;
}
`
	efLex := extractLexicalFile(extractedFile{
		Path: "c_pkg/nested.c", Language: "c", Extractor: ExtractorLexical, ModulePath: "c_pkg",
	}, []byte(cSrc))
	var lexFirst, lexSecond, lexArg bool
	for _, r := range efLex.RawRefs {
		if r.EdgeKind != EdgeKindReferences {
			continue
		}
		if r.SourceUID == "c_pkg/nested.c:function:sig_only" && r.TargetName == "MyTypedef" {
			t.Errorf("signature line emitted bogus REFERENCES to MyTypedef: %+v", r)
		}
		if r.SourceUID == "c_pkg/nested.c:function:nested_init" {
			switch r.TargetName {
			case "c_first":
				lexFirst = true
			case "c_second":
				lexSecond = true
			case "c_arg":
				lexArg = true
			}
		}
	}
	if !lexFirst || !lexSecond || !lexArg {
		t.Errorf("lexical nested initializer missed refs (first=%v second=%v arg=%v) in %+v",
			lexFirst, lexSecond, lexArg, efLex.RawRefs)
	}

	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{"c_pkg/nested.c": cSrc})
	refs := testQueryEdgesFromPath(t, ctx, store, "c_pkg/nested.c", EdgeKindReferences)
	for _, e := range refs {
		if e.SourceUID == "c_pkg/nested.c:function:sig_only" {
			t.Errorf("sig_only emitted bogus REFERENCES: %+v", e)
		}
	}
	for _, want := range []string{
		"c_pkg/nested.c:function:c_first",
		"c_pkg/nested.c:function:c_second",
		"c_pkg/nested.c:function:c_arg",
	} {
		if !testHasEdgeTarget(refs, want) {
			t.Errorf("nested_init missing REFERENCES edge to %s; got %+v", want, refs)
		}
	}
	testAssertHasCallEdge(t, ctx, store, "nested_init", "c", "make_val", "c")
}

// TestExtract13582RustChainedFieldQualifier locks Advisory P2: chained Rust
// field_expression calls (self.items.is_empty(), get_vec().is_empty()) emit
// Qualifier == "*" and never hijack free functions or unrelated methods.
func TestExtract13582RustChainedFieldQualifier(t *testing.T) {
	rustSrc := `pub struct Holder { items: Vec<i32> }

impl Holder {
    pub fn check(&self, v: Vec<i32>) -> bool {
        let a = self.items.is_empty();
        let b = get_vec().is_empty();
        let c = v.is_empty();
        a && b && c
    }
}
`
	ef := extractFileContent("src/holder.rs", "h-13582-rs", "rust",
		nonGoExtractorForLanguage("rust"), []byte(rustSrc))
	var star, vQual, total int
	for _, r := range ef.RawRefs {
		if r.EdgeKind != EdgeKindCalls || r.TargetName != "is_empty" {
			continue
		}
		total++
		switch r.Qualifier {
		case "*":
			star++
		case "v":
			vQual++
		case "":
			t.Errorf("chained Rust is_empty ref emitted empty qualifier: %+v", r)
		default:
			// Lexical mode sees "items" for self.items.is_empty(), which is still
			// a non-empty unknown receiver qualifier.
			if nonGoExtractorForLanguage("rust") == ExtractorTreeSitter {
				t.Errorf("unexpected tree-sitter Rust is_empty qualifier %q: %+v", r.Qualifier, r)
			}
		}
	}
	if total != 3 {
		t.Fatalf("Rust is_empty raw refs = %d, want 3 in %+v", total, ef.RawRefs)
	}
	if nonGoExtractorForLanguage("rust") == ExtractorTreeSitter && (star != 2 || vQual != 1) {
		t.Errorf("tree-sitter Rust is_empty qualifiers: star=%d v=%d, want star=2 v=1 in %+v", star, vQual, ef.RawRefs)
	}

	ctx := context.Background()
	store := testOpenAndIndex(t, map[string]string{
		"src/other.rs":  "pub fn is_empty() -> bool { false }\n",
		"src/holder.rs": rustSrc,
	})
	testAssertNoCallEdge(t, ctx, store, "check", "rust", "is_empty", "rust")
}

// TestResolve13582LexicalCMultiLineForAndSingleStmtInit locks Advisory P2 #1,
// Advisory P2 #2, and P3: multi-line for headers keep codeParen across lines,
// single-statement for bodies propagate pendingFor into compound-literal
// initializers, and extractCDeclTokenIdent ignores sizeof(*p) array bounds.
func TestResolve13582LexicalCMultiLineForAndSingleStmtInit(t *testing.T) {
	if got := extractCDeclTokenIdent("arr[sizeof(*p)]"); got != "arr" {
		t.Errorf("extractCDeclTokenIdent(arr[sizeof(*p)]) = %q, want %q", got, "arr")
	}
	if got := extractCDeclTokenIdent("(*fns[4])(int)"); got != "fns" {
		t.Errorf("extractCDeclTokenIdent((*fns[4])(int)) = %q, want %q", got, "fns")
	}

	cSrc := `struct S { int fn; };
int a(int x) { return x; }
int b(int x) { return x; }
int calc(int x) { return x + 1; }
int other(int x, ...) { return x; }
int run_cb(int (*fn)(int)) { return fn(1); }
int multiline_for(void) {
    for (int calc = 0;
         calc < 1;
         calc++) { other(calc); }
    return 0;
}
int single_stmt_for_init(void) {
    struct S s;
    for (int calc = 0; calc < 1; calc++)
        s = (struct S){ .fn = calc };
    return s.fn;
}
int multiline_open_for(void) {
    for (
        int calc = 0;
        calc < 1;
        calc++) {
        other(calc);
    }
    return run_cb(calc);
}
int nested_unbraced_for(void) {
    for (int a = 0; a < 1; a++)
        for (int b = 0; b < 1; b++)
            other(a, b);
    return 0;
}
int for_header_compound_lit(void) {
    for (int calc = 0; calc < (struct S){ .fn = calc }.fn; calc++) { other(calc); }
    return 0;
}
`
	efLex := extractLexicalFile(extractedFile{
		Path: "c_pkg/for_edge.c", Language: "c", Extractor: ExtractorLexical, ModulePath: "c_pkg",
	}, []byte(cSrc))
	var sawPostCalc, resolvedPostCalc bool
	for _, r := range efLex.RawRefs {
		if r.EdgeKind != EdgeKindReferences {
			continue
		}
		if r.SourceUID == "c_pkg/for_edge.c:function:multiline_open_for" && r.TargetName == "calc" && r.Line >= 25 {
			sawPostCalc = true
		} else if r.TargetName == "calc" || r.TargetName == "a" || r.TargetName == "b" {
			t.Errorf("lexical for-loop local leaked REFERENCES: %+v", r)
		}
	}
	if !sawPostCalc {
		t.Errorf("multiline_open_for suppressed post-loop REFERENCES to calc in %+v", efLex.RawRefs)
	}
	store := testOpenAndIndex(t, map[string]string{"c_pkg/for_edge.c": cSrc})
	refs := testQueryEdgesFromPath(t, context.Background(), store, "c_pkg/for_edge.c", EdgeKindReferences)
	for _, e := range refs {
		if e.SourceUID == "c_pkg/for_edge.c:function:multiline_open_for" && e.TargetUID == "c_pkg/for_edge.c:function:calc" && e.Line >= 25 {
			resolvedPostCalc = true
		} else if e.TargetUID == "c_pkg/for_edge.c:function:calc" || e.TargetUID == "c_pkg/for_edge.c:function:a" || e.TargetUID == "c_pkg/for_edge.c:function:b" {
			t.Errorf("resolved for-loop local leaked REFERENCES: %+v", e)
		}
	}
	if !resolvedPostCalc {
		t.Errorf("missing resolved post-loop REFERENCES to calc; got %+v", refs)
	}
}
