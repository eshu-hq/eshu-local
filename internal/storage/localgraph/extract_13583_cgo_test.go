// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build cgo

package localgraph

import (
	"strings"
	"testing"
)

func TestExtract13583PythonNestedDefScoping(t *testing.T) {
	src := `import functools

class BaseModule:
    def build_parameters(self, items):
        def parse(item):
            return item.strip()
        return [parse(x) for x in items]

    def build_tags(self, tags):
        @functools.lru_cache(maxsize=None)
        def parse(key, value):
            return f"{key}={value}"
        return [parse(k, v) for k, v in tags]

def compute_score(values):
    def inner_clamp(val):
        return max(0, val)
    def _private_inner(val):
        return val
    return inner_clamp(_private_inner(sum(values)))

def a():
    def b():
        def c():
            return 1
        return c()
    class Nested:
        def run(self):
            def inner():
                return 2
            return inner()
    def after_nested():
        return Nested().run()
    return b() + after_nested()
`

	ef := extractFileContent("mod/base.py", "hash", "python", ExtractorTreeSitter, []byte(src))
	byUID := make(map[string]extractedNode, len(ef.Nodes))
	for _, n := range ef.Nodes {
		if strings.Contains(n.UID, "#") {
			t.Errorf("unexpected collision suffix in UID %q", n.UID)
		}
		byUID[n.UID] = n
	}

	modPrefix := ef.ModulePath
	wantQual := func(sym string) string {
		if modPrefix != "" && modPrefix != "." {
			return modPrefix + "." + sym
		}
		return sym
	}

	cases := []struct {
		uid      string
		name     string
		kind     string
		receiver string
		exported bool
		qual     string
		sigSub   string
	}{
		{
			uid:      "mod/base.py:class:BaseModule",
			name:     "BaseModule",
			kind:     "class",
			receiver: "",
			exported: true,
			qual:     wantQual("BaseModule"),
		},
		{
			uid:      "mod/base.py:method:BaseModule.build_parameters",
			name:     "build_parameters",
			kind:     "method",
			receiver: "BaseModule",
			exported: true,
			qual:     wantQual("BaseModule.build_parameters"),
		},
		{
			uid:      "mod/base.py:function:BaseModule.build_parameters.parse",
			name:     "parse",
			kind:     "function",
			receiver: "",
			exported: false,
			qual:     wantQual("BaseModule.build_parameters.parse"),
		},
		{
			uid:      "mod/base.py:method:BaseModule.build_tags",
			name:     "build_tags",
			kind:     "method",
			receiver: "BaseModule",
			exported: true,
			qual:     wantQual("BaseModule.build_tags"),
		},
		{
			uid:      "mod/base.py:function:BaseModule.build_tags.parse",
			name:     "parse",
			kind:     "function",
			receiver: "",
			exported: false,
			qual:     wantQual("BaseModule.build_tags.parse"),
			sigSub:   "@functools.lru_cache",
		},
		{
			uid:      "mod/base.py:function:compute_score",
			name:     "compute_score",
			kind:     "function",
			receiver: "",
			exported: true,
			qual:     wantQual("compute_score"),
		},
		{
			uid:      "mod/base.py:function:compute_score.inner_clamp",
			name:     "inner_clamp",
			kind:     "function",
			receiver: "",
			exported: true,
			qual:     wantQual("compute_score.inner_clamp"),
		},
		{
			uid:      "mod/base.py:function:compute_score._private_inner",
			name:     "_private_inner",
			kind:     "function",
			receiver: "",
			exported: false,
			qual:     wantQual("compute_score._private_inner"),
		},
		{
			uid:      "mod/base.py:function:a",
			name:     "a",
			kind:     "function",
			receiver: "",
			exported: true,
			qual:     wantQual("a"),
		},
		{
			uid:      "mod/base.py:function:a.b",
			name:     "b",
			kind:     "function",
			receiver: "",
			exported: true,
			qual:     wantQual("a.b"),
		},
		{
			uid:      "mod/base.py:function:a.b.c",
			name:     "c",
			kind:     "function",
			receiver: "",
			exported: true,
			qual:     wantQual("a.b.c"),
		},
		{
			uid:      "mod/base.py:class:Nested",
			name:     "Nested",
			kind:     "class",
			receiver: "",
			exported: true,
			qual:     wantQual("Nested"),
		},
		{
			uid:      "mod/base.py:method:Nested.run",
			name:     "run",
			kind:     "method",
			receiver: "Nested",
			exported: true,
			qual:     wantQual("Nested.run"),
		},
		{
			uid:      "mod/base.py:function:Nested.run.inner",
			name:     "inner",
			kind:     "function",
			receiver: "",
			exported: false,
			qual:     wantQual("Nested.run.inner"),
		},
		{
			uid:      "mod/base.py:function:a.after_nested",
			name:     "after_nested",
			kind:     "function",
			receiver: "",
			exported: true,
			qual:     wantQual("a.after_nested"),
		},
	}

	for _, tc := range cases {
		node, ok := byUID[tc.uid]
		if !ok {
			t.Errorf("missing expected UID %q (have %d nodes)", tc.uid, len(ef.Nodes))
			continue
		}
		if node.Name != tc.name || node.Kind != tc.kind || node.Receiver != tc.receiver || node.Exported != tc.exported || node.Qualified != tc.qual {
			t.Errorf("node %s = {name:%q kind:%q recv:%q exported:%t qual:%q}, want {%q %q %q %t %q}",
				tc.uid, node.Name, node.Kind, node.Receiver, node.Exported, node.Qualified,
				tc.name, tc.kind, tc.receiver, tc.exported, tc.qual)
		}
		if tc.sigSub != "" && !strings.Contains(node.Signature, tc.sigSub) {
			t.Errorf("node %s signature %q missing %q", tc.uid, node.Signature, tc.sigSub)
		}
	}
}

func TestExtract13583JavaReceiverQualifiedSelfCalls(t *testing.T) {
	javaSrc := `package domain;

public class App {
    private Object sender;
    private Object field;
    private Object self;
    private Object[] arr;

    public Object getSender() {
        return this.sender;
    }

    private void helper() {}

    @Override
    public boolean equals(Object o) {
        if (o == null) {
            return false;
        }
        App other = (App) o;
        boolean a = getSender().equals(other.getSender());
        boolean b = this.sender.equals(other.sender);
        boolean c = ((App) o).field.equals(this.field);
        boolean d = ((App) o).equals(this.sender);
        boolean e = arr[0].equals(other.sender);
        boolean f = other.self.equals(this.field);
        this.helper();
        helper();
        return a && b && c && d && e && f;
    }

    @Override
    public int hashCode() {
        App other = this;
        return other.field.hashCode() + this.sender.hashCode() + getSender().hashCode();
    }
}
`

	ef := extractFileContent("domain/App.java", "hash", "java", ExtractorTreeSitter, []byte(javaSrc))
	equalsUID := "domain/App.java:method:App.equals"
	hashUID := "domain/App.java:method:App.hashCode"

	seenQuals := make(map[string]map[string]bool)
	for _, r := range ef.RawRefs {
		if r.EdgeKind != EdgeKindCalls {
			continue
		}
		key := r.SourceUID + "->" + r.TargetName
		if seenQuals[key] == nil {
			seenQuals[key] = make(map[string]bool)
		}
		seenQuals[key][r.Qualifier] = true
	}

	if seenQuals[equalsUID+"->equals"][""] || seenQuals[equalsUID+"->equals"]["App"] {
		t.Errorf("App.equals emitted unqualified/self-receiver qualifier for receiver-qualified equals(): %v", seenQuals[equalsUID+"->equals"])
	}
	for _, wantQual := range []string{"*", "sender", "field"} {
		if !seenQuals[equalsUID+"->equals"][wantQual] {
			t.Errorf("App.equals missing expected qualifier %q on equals() calls; got %v", wantQual, seenQuals[equalsUID+"->equals"])
		}
	}
	if seenQuals[hashUID+"->hashCode"][""] || seenQuals[hashUID+"->hashCode"]["App"] {
		t.Errorf("App.hashCode emitted unqualified/self-receiver qualifier for receiver-qualified hashCode(): %v", seenQuals[hashUID+"->hashCode"])
	}
	for _, wantQual := range []string{"*", "sender", "field"} {
		if !seenQuals[hashUID+"->hashCode"][wantQual] {
			t.Errorf("App.hashCode missing expected qualifier %q on hashCode() calls; got %v", wantQual, seenQuals[hashUID+"->hashCode"])
		}
	}

	store, _ := indexTempWorktree(t, map[string]string{
		"domain/App.java": javaSrc,
	})
	calls := dogfoodQueryEdgesByKind(t, store, EdgeKindCalls)

	dogfoodAssertNoEdge(t, calls, equalsUID, equalsUID)
	dogfoodAssertNoEdge(t, calls, hashUID, hashUID)
	dogfoodAssertEdge(t, calls, equalsUID, "domain/App.java:method:App.helper", ResolutionSameFile)
	dogfoodAssertEdge(t, calls, equalsUID, "domain/App.java:method:App.getSender", ResolutionSameFile)
	dogfoodAssertEdge(t, calls, hashUID, "domain/App.java:method:App.getSender", ResolutionSameFile)
}

func TestExtract13583SwiftChainedBinaryCalls(t *testing.T) {
	mainSrc := `struct Outer {
    let svc: Service
}

struct Service {
    func method() -> Int { return 1 }
    func optMethod() -> Int { return 2 }
    func forceMethod() -> Int { return 3 }
    func create() -> Int {
        return Other.self.create() + Other. self.create() + Other.
            self.create()
    }
}

func create() -> Int { return 60 }
func swiftTarget() -> Int { return 10 }
func fn() -> Int { return 20 }
func negCall() -> Int { return 30 }
func swiftParen() -> Int { return 40 }
func swiftCb(_ v: Int) -> Int { return v }
func implicitCase() -> Int { return 50 }
func acceptMode(_ m: Int) -> Int { return m }
func bitwiseRhs() -> Int { return 1 }
func bitwiseClosure(_ f: () -> Int) -> Int { return f() }
func infixRhs() -> Int { return 2 }
func infixClosure(_ f: () -> Int) -> Int { return f() }
func eqRhs() -> Int { return 3 }
func eqClosure(_ f: () -> Int) -> Int { return f() }
func andRhs() -> Bool { return true }
func andClosure(_ f: () -> Bool) -> Bool { return f() }
func rangeRhs() -> Int { return 4 }
func rangeClosure(_ f: () -> Int) -> Int { return f() }
func fallbackCall() -> Int { return 5 }
func fallbackClosure(_ f: () -> Int) -> Int { return f() }

func runChain(s: Service, outer: Outer, opt: Service?, forced: Service?, a: Int, ok: Bool) -> Int {
    let part = swiftCb(swiftTarget() * fn() - s.method() + (swiftParen()))
    let optVal = -negCall() + (opt?.optMethod() ?? fallbackCall()) + (opt?.optMethod() ?? fallbackClosure { 1 }) + forced!.forceMethod()
    let bitVal = (a | bitwiseRhs()) + (a | bitwiseClosure { 1 })
    let infVal = (a +++ infixRhs()) + (a +++ infixClosure { 1 })
    _ = (a == eqRhs()) && (a == eqClosure { 1 }) && (ok && andRhs()) && (ok && andClosure { true })
    _ = 0..<rangeRhs()
    _ = 0..<rangeClosure { 1 }
    _ = acceptMode(.implicitCase())
    _ = Other.self.create()
    _ = Other. self.create()
    _ = outer.svc.method()
    return part + optVal + bitVal + infVal + swiftTarget() + fn() + s.method() + swiftCross()
}
`
	crossSrc := `func swiftCross() -> Int {
    return 42
}
`

	ef := extractFileContent("Sources/Main.swift", "hash", "swift", ExtractorTreeSitter, []byte(mainSrc))
	runUID := "Sources/Main.swift:function:runChain"
	svcCreateUID := "Sources/Main.swift:method:Service.create"

	type callSig struct {
		qual   string
		target string
	}
	gotCalls := make(map[callSig]bool)
	svcCreateCalls := make(map[callSig]bool)
	for _, r := range ef.RawRefs {
		if r.EdgeKind != EdgeKindCalls {
			continue
		}
		if r.SourceUID == svcCreateUID {
			svcCreateCalls[callSig{qual: r.Qualifier, target: r.TargetName}] = true
			continue
		}
		if r.SourceUID != runUID {
			continue
		}
		gotCalls[callSig{qual: r.Qualifier, target: r.TargetName}] = true
		if r.TargetName == "method" && r.Qualifier != "s" && r.Qualifier != "svc" {
			t.Errorf("method() extracted dirty qualifier %q, want %q or %q", r.Qualifier, "s", "svc")
		}
	}

	wantRaw := []callSig{
		{qual: "", target: "swiftTarget"},
		{qual: "", target: "fn"},
		{qual: "s", target: "method"},
		{qual: "svc", target: "method"},
		{qual: "", target: "swiftCross"},
		{qual: "", target: "swiftParen"},
		{qual: "", target: "swiftCb"},
		{qual: "", target: "negCall"},
		{qual: "opt", target: "optMethod"},
		{qual: "forced", target: "forceMethod"},
		{qual: "", target: "bitwiseRhs"},
		{qual: "", target: "bitwiseClosure"},
		{qual: "", target: "infixRhs"},
		{qual: "", target: "infixClosure"},
		{qual: "", target: "eqRhs"},
		{qual: "", target: "eqClosure"},
		{qual: "", target: "andRhs"},
		{qual: "", target: "andClosure"},
		{qual: "", target: "rangeRhs"},
		{qual: "", target: "rangeClosure"},
		{qual: "", target: "fallbackCall"},
		{qual: "", target: "fallbackClosure"},
		{qual: "*", target: "create"},
	}
	for _, w := range wantRaw {
		if !gotCalls[w] {
			t.Errorf("missing expected Swift raw call %+v; got %+v", w, gotCalls)
		}
	}
	if gotCalls[callSig{qual: "", target: "implicitCase"}] {
		t.Errorf("Swift implicit member .implicitCase() must not unwrap to unqualified call")
	}
	if gotCalls[callSig{qual: "", target: "create"}] {
		t.Errorf("Other.self.create() in runChain must stay wildcard-qualified, got %+v", gotCalls)
	}
	if !svcCreateCalls[callSig{qual: "*", target: "create"}] || svcCreateCalls[callSig{qual: "Service", target: "create"}] || svcCreateCalls[callSig{qual: "", target: "create"}] {
		t.Errorf("Other.self.create() in Service.create must emit qualifier \"*\", got %+v", svcCreateCalls)
	}

	store, _ := indexTempWorktree(t, map[string]string{
		"Sources/Main.swift":  mainSrc,
		"Sources/Cross.swift": crossSrc,
	})
	calls := dogfoodQueryEdgesByKind(t, store, EdgeKindCalls)

	dogfoodAssertEdge(t, calls, runUID, "Sources/Cross.swift:function:swiftCross", "")
	for _, fnName := range []string{
		"swiftTarget", "fn", "swiftParen", "swiftCb", "negCall",
		"bitwiseRhs", "bitwiseClosure", "infixRhs", "infixClosure",
		"eqRhs", "eqClosure", "andRhs", "andClosure",
		"rangeRhs", "rangeClosure", "fallbackCall", "fallbackClosure",
	} {
		dogfoodAssertEdge(t, calls, runUID, "Sources/Main.swift:function:"+fnName, ResolutionSameFile)
	}
	dogfoodAssertEdge(t, calls, runUID, "Sources/Main.swift:method:Service.method", ResolutionSameFile)
	dogfoodAssertEdge(t, calls, runUID, "Sources/Main.swift:method:Service.optMethod", ResolutionSameFile)
	dogfoodAssertEdge(t, calls, runUID, "Sources/Main.swift:method:Service.forceMethod", ResolutionSameFile)
	dogfoodAssertNoEdge(t, calls, runUID, "Sources/Main.swift:function:implicitCase")
	dogfoodAssertNoEdge(t, calls, runUID, "Sources/Main.swift:function:create")
	dogfoodAssertNoEdge(t, calls, svcCreateUID, svcCreateUID)
	dogfoodAssertNoEdge(t, calls, svcCreateUID, "Sources/Main.swift:function:create")
}
