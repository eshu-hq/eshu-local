// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package astro

import "fmt"

// Region kinds name the analyzable code regions of an Astro component.
const (
	// RegionFrontmatter is the TypeScript between the opening and closing
	// "---" fences at the top of the file.
	RegionFrontmatter = "frontmatter"
	// RegionScript is the body of a client-side <script> element whose
	// language is JavaScript or TypeScript.
	RegionScript = "script"
	// RegionTemplate names references extracted from HTML template markup and
	// template expressions outside frontmatter and <script> blocks.
	RegionTemplate = "template"
)

// Ref kinds classify template references found outside code regions.
const (
	// RefCall is a call such as caption("New") in a template expression.
	RefCall = "call"
	// RefReference is a bare identifier such as {title} or a call argument.
	RefReference = "reference"
	// RefComponent is a PascalCase or dotted element such as <Badge />.
	RefComponent = "component"
)

// Diagnostic reasons name source regions that could not be analyzed.
const (
	ReasonUnclosedFrontmatter       = "unclosed_frontmatter"
	ReasonUnclosedScript            = "unclosed_script"
	ReasonMalformedTag              = "malformed_tag"
	ReasonUnsupportedScriptLanguage = "unsupported_script_language"
	ReasonUnclosedElement           = "unclosed_element"
	ReasonUnclosedComment           = "unclosed_comment"
	ReasonUnclosedExpression        = "unclosed_expression"
	ReasonScriptInExpression        = "script_in_expression"
	ReasonExcessiveNesting          = "excessive_nesting"
)

// Region is one analyzable JavaScript/TypeScript region. Start and End are
// byte offsets of the code content, End exclusive. ID uniquely identifies the
// region within its file ("frontmatter", "script:0", "script:1", ...).
type Region struct {
	Kind      string
	ID        string
	Start     int
	End       int
	StartLine int
	EndLine   int
}

// Scope maps a region identifier ("frontmatter", "template", "script:0", ...)
// to its Astro runtime scope. Frontmatter and template expressions share the
// server scope; each <script> block has its own isolated scope.
func Scope(region string) string {
	switch region {
	case "":
		return ""
	case RegionFrontmatter, RegionTemplate:
		return RegionFrontmatter
	default:
		return region
	}
}

// SameScope reports whether two Astro region identifiers share the same
// runtime scope.
func SameScope(a, b string) bool {
	sa, sb := Scope(a), Scope(b)
	return sa != "" && sa == sb
}

// Ref is one template reference. Line is the 1-based source line.
type Ref struct {
	Kind      string
	Name      string
	Qualifier string
	Line      int
}

// Diagnostic records one region that could not be analyzed, so callers can
// report partial coverage instead of claiming an exhaustive result.
type Diagnostic struct {
	Reason string
	Line   int
	Detail string
}

// Document is the region split of one .astro file.
type Document struct {
	Regions      []Region
	TemplateRefs []Ref
	Diagnostics  []Diagnostic
}

// RegionKindAtLine returns the kind of the code region containing line, or
// "" when no region contains it.
func (d Document) RegionKindAtLine(line int) string {
	for _, r := range d.Regions {
		if line >= r.StartLine && line <= r.EndLine {
			return r.Kind
		}
	}
	return ""
}

// CodeSource returns a copy of src with the same length and line structure in
// which every byte outside the code regions is a space (newlines are kept)
// and a ';' is written just after each region, so the regions parse as one
// JavaScript/TypeScript program whose line numbers equal the .astro lines.
func (d Document) CodeSource(src []byte) []byte {
	out := make([]byte, len(src))
	for i, c := range src {
		if c == '\n' {
			out[i] = '\n'
		} else {
			out[i] = ' '
		}
	}
	for _, r := range d.Regions {
		copy(out[r.Start:r.End], src[r.Start:r.End])
		if r.End < len(out) && out[r.End] != '\n' {
			out[r.End] = ';'
		}
	}
	return out
}

// CodeSource returns a copy of src with the same length and line structure in
// which every byte outside r is a space (newlines are kept) and a ';' is
// written just after r.End so r parses as a standalone JavaScript/TypeScript
// program whose line numbers equal the .astro lines.
func (r Region) CodeSource(src []byte) []byte {
	out := make([]byte, len(src))
	for i, c := range src {
		if c == '\n' {
			out[i] = '\n'
		} else {
			out[i] = ' '
		}
	}
	if r.Start >= 0 && r.End <= len(src) && r.Start <= r.End {
		copy(out[r.Start:r.End], src[r.Start:r.End])
		if r.End < len(out) && out[r.End] != '\n' {
			out[r.End] = ';'
		}
	}
	return out
}

type parser struct {
	src           []byte
	lines         lineIndex
	doc           Document
	refs          *[]Ref
	scriptCount   int
	depthExceeded bool
}

// Parse splits an .astro source file into frontmatter and script code
// regions, template references, and diagnostics for regions it could not
// analyze. It never fails: malformed input yields diagnostics.
func Parse(src []byte) Document {
	p := &parser{src: src, lines: newLineIndex(src)}
	p.refs = &p.doc.TemplateRefs
	pos, ok := p.parseFrontmatter()
	if !ok {
		return p.doc
	}
	p.scanTemplate(pos, len(src))
	return p.doc
}

// ScanCode returns call and reference refs for JavaScript code in
// src[start:end], using the same rules as template expressions. Callers use
// it for top-level statements that an extractor does not attribute.
func ScanCode(src []byte, start, end int) []Ref {
	p := &parser{src: src, lines: newLineIndex(src)}
	var refs []Ref
	p.refs = &refs
	p.scanJS(start, end, false)
	return refs
}

func (p *parser) diag(reason string, off int, format string, args ...any) {
	p.doc.Diagnostics = append(p.doc.Diagnostics, Diagnostic{
		Reason: reason,
		Line:   p.lines.lineAt(off),
		Detail: fmt.Sprintf(format, args...),
	})
}

func (p *parser) emit(kind, name, qualifier string, off int) {
	if name == "" {
		return
	}
	*p.refs = append(*p.refs, Ref{Kind: kind, Name: name, Qualifier: qualifier, Line: p.lines.lineAt(off)})
}

// parseFrontmatter records the frontmatter region and returns the offset
// where the template starts. ok is false when the frontmatter never closes,
// in which case the rest of the file cannot be split reliably.
func (p *parser) parseFrontmatter() (int, bool) {
	src, n := p.src, len(p.src)
	i := 0
	if hasPrefixAt(src, 0, "\xef\xbb\xbf") {
		i = 3
	}
	for i < n && isSpace(src[i]) {
		i++
	}
	if !hasPrefixAt(src, i, "---") {
		return 0, true
	}
	open := i
	start := i + 3
	j := start
	atLineStart := false
	for j < n {
		c := src[j]
		if c == '\n' {
			atLineStart = true
			j++
			continue
		}
		if atLineStart {
			atLineStart = false
			k := j
			for k < n && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
			if hasPrefixAt(src, k, "---") {
				p.doc.Regions = append(p.doc.Regions, Region{
					Kind: RegionFrontmatter, ID: RegionFrontmatter, Start: start, End: k,
					StartLine: p.lines.lineAt(start), EndLine: p.lines.lineAt(k),
				})
				return k + 3, true
			}
			j = k
			continue
		}
		if next, st := skipNonCode(src, j, n); next != j || st != skipOK {
			if st == skipTooDeep {
				p.depthExceeded = true
				p.diag(ReasonExcessiveNesting, j, "template literal nesting exceeds maximum depth of %d", maxTemplateLiteralDepth)
				return n, false
			}
			if st != skipOK {
				break
			}
			j = next
			continue
		}
		j++
	}
	p.diag(ReasonUnclosedFrontmatter, open, "frontmatter opened with --- is never closed; file not analyzed past the fence")
	return n, false
}
