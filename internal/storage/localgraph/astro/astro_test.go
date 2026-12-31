// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package astro

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func regionText(src []byte, r Region) string { return string(src[r.Start:r.End]) }

func TestParseFrontmatterFenceIgnoresStringsCommentsAndTemplates(t *testing.T) {
	src := []byte("---\n" +
		"const a = \"---\";\n" +
		"// ---\n" +
		"/*\n---\n*/\n" +
		"const md = `\n---\n`;\n" +
		"export interface Props { title: string }\n" +
		"---\n" +
		"<p>---</p>\n")
	doc := Parse(src)
	if len(doc.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none", doc.Diagnostics)
	}
	if len(doc.Regions) != 1 || doc.Regions[0].Kind != RegionFrontmatter {
		t.Fatalf("regions = %+v, want one frontmatter region", doc.Regions)
	}
	fm := doc.Regions[0]
	if fm.StartLine != 1 || fm.EndLine != 11 || !strings.Contains(regionText(src, fm), "export interface Props") {
		t.Fatalf("frontmatter = lines %d-%d %q", fm.StartLine, fm.EndLine, regionText(src, fm))
	}
}

func TestParseScriptsStylesAndComments(t *testing.T) {
	src := []byte(`<style>
  .a { color: red; } function notJS() {}
</style>
<!-- <script>function commented() {}</script> -->
<script>
  function first() {}
</script>
<script is:inline>
  function inline() {}
</script>
<script type="module">function mod() {}</script>
<script type="application/ld+json">{"@type": "Thing"}</script>
<script src="/vendor.js"></script>
<SCRIPT lang="ts">const x: number = 1;</SCRIPT>
`)
	doc := Parse(src)
	if len(doc.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none", doc.Diagnostics)
	}
	var bodies []string
	var lines []int
	for _, r := range doc.Regions {
		if r.Kind != RegionScript {
			t.Fatalf("unexpected region %+v", r)
		}
		bodies = append(bodies, strings.TrimSpace(regionText(src, r)))
		lines = append(lines, r.StartLine)
	}
	wantBodies := []string{"function first() {}", "function inline() {}", "function mod() {}", "const x: number = 1;"}
	if !reflect.DeepEqual(bodies, wantBodies) || !reflect.DeepEqual(lines, []int{5, 8, 11, 14}) {
		t.Fatalf("script bodies = %q lines %v, want %q lines [5 8 11 14]", bodies, lines, wantBodies)
	}
}

func TestParseTemplateRefsComponentsAndExpressions(t *testing.T) {
	src := []byte(`---
import Badge from './Badge.astro';
---
<button onclick={handler}>{caption("New")}</button>
<Badge label={fmt(title)} />
<UI.Card>{title}</UI.Card>
<my-element></my-element><div class="x">a < b</div>
{items.map((item) => <Row item={item}>{render(item)}</Row>)}
<Fragment>{a ? <Yes /> : null}</Fragment>
`)
	doc := Parse(src)
	if len(doc.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none", doc.Diagnostics)
	}
	want := []Ref{
		{RefReference, "handler", "", 4},
		{RefCall, "caption", "", 4},
		{RefCall, "fmt", "", 5},
		{RefReference, "title", "", 5},
		{RefComponent, "Badge", "", 5},
		{RefComponent, "Card", "UI", 6},
		{RefComponent, "UI", "", 6},
		{RefReference, "title", "", 6},
		{RefCall, "map", "items", 8},
		{RefReference, "item", "", 8},
		{RefComponent, "Row", "", 8},
		{RefCall, "render", "", 8},
		{RefReference, "item", "", 8},
		{RefComponent, "Fragment", "", 9},
		{RefComponent, "Yes", "", 9},
	}
	if !reflect.DeepEqual(doc.TemplateRefs, want) {
		t.Fatalf("template refs =\n%+v\nwant\n%+v", doc.TemplateRefs, want)
	}
}

func TestParseDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, reason string
		line              int
	}{
		{"unclosed frontmatter", "---\nconst a = 1;\n<div/>\n", ReasonUnclosedFrontmatter, 1},
		{"coffee script", "<p/>\n<script lang=\"coffee\">square = (x) -> x * x</script>\n", ReasonUnsupportedScriptLanguage, 2},
		{"template script type", "<script type=\"text/x-handlebars\">{{x}}</script>\n", ReasonUnsupportedScriptLanguage, 1},
		{"malformed script tag", "<div/>\n<script type=\"module\"\nfunction f() {}\n", ReasonMalformedTag, 2},
		{"unclosed script", "<script>\nfunction f() {}\n", ReasonUnclosedScript, 1},
		{"unclosed expression", "<p>{caption(</p>\n", ReasonUnclosedExpression, 1},
		{"unclosed style", "<style>\n.a{}\n", ReasonUnclosedElement, 1},
		{"unclosed comment", "<p/>\n<!-- x\n", ReasonUnclosedComment, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := Parse([]byte(tc.src))
			if len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Reason != tc.reason || doc.Diagnostics[0].Line != tc.line {
				t.Fatalf("diagnostics = %+v, want one %s at line %d", doc.Diagnostics, tc.reason, tc.line)
			}
			if doc.Diagnostics[0].Detail == "" {
				t.Fatal("diagnostic detail must not be empty")
			}
		})
	}
}

func TestCodeSourcePreservesLinesAndSeparatesRegions(t *testing.T) {
	src := []byte("---\nconst a = 1\n---\n<p>{a}</p>\n<script>\nlet b = 2\n</script>\n<style>p{}</style>\n")
	doc := Parse(src)
	code := doc.CodeSource(src)
	if len(code) != len(src) || bytes.Count(code, []byte("\n")) != bytes.Count(src, []byte("\n")) {
		t.Fatalf("CodeSource changed length or line structure: %q", code)
	}
	lines := strings.Split(string(code), "\n")
	want := []string{"   ", "const a = 1", ";  ", "          ", "        ", "let b = 2", ";        ", "                  ", ""}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("CodeSource lines = %q, want %q", lines, want)
	}
	if got := doc.RegionKindAtLine(6); got != RegionScript {
		t.Fatalf("RegionKindAtLine(6) = %q, want script", got)
	}
	if got := doc.RegionKindAtLine(4); got != "" {
		t.Fatalf("RegionKindAtLine(4) = %q, want empty", got)
	}
}

func TestScanCodeTopLevelCallsAndArgumentReferences(t *testing.T) {
	src := []byte("document.querySelector('#badge')?.addEventListener('click', hideBadge);\n" +
		"if (ready) { boot(config, () => run()) }\nconst re = /'(/g; later();\nfunction declared() {}\nnew Widget(opts);\n")
	got := ScanCode(src, 0, len(src))
	want := []Ref{
		{RefCall, "querySelector", "document", 1},
		{RefCall, "addEventListener", "*", 1},
		{RefReference, "hideBadge", "", 1},
		{RefCall, "boot", "", 2},
		{RefReference, "config", "", 2},
		{RefCall, "run", "", 2},
		{RefCall, "later", "", 3},
		{RefCall, "Widget", "", 5},
		{RefReference, "opts", "", 5},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ScanCode =\n%+v\nwant\n%+v", got, want)
	}
}

func TestRegionIDsScopeAndPerRegionCodeSource(t *testing.T) {
	src := []byte("---\nconst a = 1\n---\n<p>{a}</p>\n<script>\nlet b = 2\n</script>\n<script>\nlet c = 3\n</script>\n")
	doc := Parse(src)
	if len(doc.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none", doc.Diagnostics)
	}
	wantIDs := []string{RegionFrontmatter, "script:0", "script:1"}
	if len(doc.Regions) != len(wantIDs) {
		t.Fatalf("regions = %+v, want %d", doc.Regions, len(wantIDs))
	}
	for i, wantID := range wantIDs {
		if doc.Regions[i].ID != wantID {
			t.Fatalf("region[%d].ID = %q, want %q", i, doc.Regions[i].ID, wantID)
		}
		part := doc.Regions[i].CodeSource(src)
		if len(part) != len(src) || bytes.Count(part, []byte("\n")) != bytes.Count(src, []byte("\n")) {
			t.Fatalf("region[%d].CodeSource changed length or lines", i)
		}
	}
	if !strings.Contains(string(doc.Regions[0].CodeSource(src)), "const a = 1") ||
		strings.Contains(string(doc.Regions[0].CodeSource(src)), "let b = 2") {
		t.Fatalf("frontmatter CodeSource leaked script content: %q", doc.Regions[0].CodeSource(src))
	}
	if !strings.Contains(string(doc.Regions[2].CodeSource(src)), "let c = 3") ||
		strings.Contains(string(doc.Regions[2].CodeSource(src)), "let b = 2") {
		t.Fatalf("script:1 CodeSource leaked other region: %q", doc.Regions[2].CodeSource(src))
	}

	if !SameScope(RegionFrontmatter, RegionTemplate) || !SameScope(RegionTemplate, RegionFrontmatter) {
		t.Fatal("frontmatter and template must share server scope")
	}
	if !SameScope("script:0", "script:0") {
		t.Fatal("script:0 must match itself")
	}
	for _, pair := range [][2]string{
		{RegionFrontmatter, "script:0"},
		{RegionTemplate, "script:0"},
		{"script:0", "script:1"},
		{"", RegionFrontmatter},
		{"", ""},
	} {
		if SameScope(pair[0], pair[1]) {
			t.Fatalf("SameScope(%q, %q) = true, want false", pair[0], pair[1])
		}
	}
}

func TestTemplateLiteralNestingDepthCapEmitsDiagnostic(t *testing.T) {
	nested := func(depth int) string {
		return strings.Repeat("`${", depth) + "x" + strings.Repeat("}`", depth)
	}
	// Legitimate shallow nesting parses cleanly with zero diagnostics.
	shallow := []byte("---\nconst ok = " + nested(4) + ";\n---\n<p>{" + nested(4) + "}</p>\n")
	if doc := Parse(shallow); len(doc.Diagnostics) != 0 {
		t.Fatalf("shallow nested template literals produced diagnostics: %+v", doc.Diagnostics)
	}

	deep := nested(maxTemplateLiteralDepth + 5)
	cases := []struct {
		name string
		src  string
		line int
	}{
		{"frontmatter", "---\nconst bad = " + deep + ";\n---\n<p/>\n", 2},
		{"template expression", "<p>\n{" + deep + "}\n</p>\n", 2},
		{"template attribute", "<div\n  data-x=" + deep + "\n/>\n", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := Parse([]byte(tc.src))
			if len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Reason != ReasonExcessiveNesting || doc.Diagnostics[0].Line != tc.line {
				t.Fatalf("diagnostics = %+v, want single %s at line %d", doc.Diagnostics, ReasonExcessiveNesting, tc.line)
			}
			if doc.Diagnostics[0].Detail == "" {
				t.Fatal("diagnostic detail must not be empty")
			}
		})
	}
}
