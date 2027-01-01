// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph/astro"
)

type extractedNode struct {
	UID        string
	Path       string
	Name       string
	Qualified  string
	Kind       string
	Language   string
	Extractor  string
	Exported   bool
	IsTest     bool
	StartLine  int
	EndLine    int
	Signature  string
	Receiver   string
	ModulePath string
	Region     string
}

type extractedRawRef struct {
	SourceUID  string
	SourcePath string
	EdgeKind   string
	TargetName string
	Qualifier  string
	Line       int
	Region     string
}

type extractedFile struct {
	Path        string
	ContentHash string
	Language    string
	Extractor   string
	LineCount   int
	SizeBytes   int64
	MtimeNS     int64
	ModulePath  string
	Nodes       []extractedNode
	RawRefs     []extractedRawRef
	// SyntaxErrorLine is the first line tree-sitter could not parse (0 when
	// the parse was clean or the extractor cannot tell).
	SyntaxErrorLine int
	// RegionBlockers lists source regions that could not be analyzed; they
	// persist as exactness_blockers rows and surface as partial coverage.
	RegionBlockers []regionBlocker
}

// regionBlocker is one unanalyzed source region of an indexed file.
type regionBlocker struct {
	Line   int
	Detail string
}

func fileModuleUID(relPath string) string {
	return "file:" + relPath
}

func moduleNodeUID(modulePath string) string {
	return "module:" + modulePath
}

func relativeModulePath(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "" {
		return "."
	}
	return dir
}

func countLines(src []byte) int {
	if len(src) == 0 {
		return 0
	}
	n := bytes.Count(src, []byte{'\n'})
	if src[len(src)-1] != '\n' {
		n++
	}
	return n
}

type uidAllocator struct {
	seen map[string]int
}

func newUIDAllocator() *uidAllocator {
	return &uidAllocator{seen: make(map[string]int)}
}

func (a *uidAllocator) next(relPath, kind, receiver, name string) string {
	var base string
	if receiver != "" {
		base = fmt.Sprintf("%s:%s:%s.%s", relPath, kind, receiver, name)
	} else {
		base = fmt.Sprintf("%s:%s:%s", relPath, kind, name)
	}
	a.seen[base]++
	if a.seen[base] == 1 {
		return base
	}
	return fmt.Sprintf("%s#%d", base, a.seen[base])
}

func qualifiedSymbolName(modulePath, receiver, name string) string {
	var parts []string
	if modulePath != "" && modulePath != "." {
		parts = append(parts, modulePath)
	}
	if receiver != "" {
		parts = append(parts, receiver)
	}
	parts = append(parts, name)
	return strings.Join(parts, ".")
}

func extractFileContent(relPath, contentHash, language, extractor string, src []byte) extractedFile {
	language = detectHeaderLanguage(relPath, language, src)
	modulePath := relativeModulePath(relPath)
	base := extractedFile{
		Path:        relPath,
		ContentHash: contentHash,
		Language:    language,
		Extractor:   extractor,
		LineCount:   countLines(src),
		SizeBytes:   int64(len(src)),
		ModulePath:  modulePath,
	}

	if language == astroLanguage {
		return extractAstroFile(base, src)
	}
	switch extractor {
	case ExtractorGoAST:
		return extractGoFile(base, src)
	case ExtractorTreeSitter:
		return extractTreeSitterFile(base, src)
	default:
		return extractLexicalFile(base, src)
	}
}

func dedupRawRefs(refs []extractedRawRef) []extractedRawRef {
	if len(refs) <= 1 {
		return refs
	}
	type key struct {
		sourceUID  string
		edgeKind   string
		targetName string
		qualifier  string
		line       int
		region     string
	}
	seen := make(map[key]struct{}, len(refs))
	out := make([]extractedRawRef, 0, len(refs))
	for _, r := range refs {
		if r.TargetName == "" || r.SourceUID == "" {
			continue
		}
		k := key{
			sourceUID:  r.SourceUID,
			edgeKind:   r.EdgeKind,
			targetName: r.TargetName,
			qualifier:  r.Qualifier,
			line:       r.Line,
			region:     r.Region,
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, r)
	}
	return out
}

var (
	reCppStdInclude = regexp.MustCompile(`^\s*#\s*include\s*<([a-z_]+)>`)
	reCppNamespace  = regexp.MustCompile(`\b(?:using\s+namespace\b|namespace\s+(?:[A-Za-z_][A-Za-z0-9_]*|\{|::))`)
	reCppTemplate   = regexp.MustCompile(`\btemplate\s*<`)
	reCppClassDecl  = regexp.MustCompile(`(?:^|[;{}:])\s*(?:friend\s+)?class\s+(?:[A-Za-z_][A-Za-z0-9_]*|\[\[)|\benum\s+(?:class|struct)\b`)
	reCppScopeRes   = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\s*::\s*~?[A-Za-z_][A-Za-z0-9_]*`)
	reCppAccessSpec = regexp.MustCompile(`(?:^|[;{}])\s*(?:public|private|protected)\s*:`)
	reCppKeyword    = regexp.MustCompile(`\b(?:constexpr|nullptr|noexcept|typename|virtual|explicit|mutable|decltype|static_cast|dynamic_cast|reinterpret_cast|const_cast)\b`)
	// Only match C++ operator overload syntax that is grammatically impossible
	// in C so pure-C headers using `operator` as an identifier never false-positive.
	reCppOperator = regexp.MustCompile(`\boperator\s*(?:\[\s*\]\s*\(|<=>|->\*|(?:new|delete)\s*\[\s*\]\s*\()`)
)

var cppStdHeaders = map[string]struct{}{
	"algorithm":     {},
	"array":         {},
	"atomic":        {},
	"chrono":        {},
	"cstdint":       {},
	"cstdio":        {},
	"cstdlib":       {},
	"cstring":       {},
	"deque":         {},
	"filesystem":    {},
	"fstream":       {},
	"functional":    {},
	"iostream":      {},
	"list":          {},
	"map":           {},
	"memory":        {},
	"mutex":         {},
	"optional":      {},
	"queue":         {},
	"set":           {},
	"span":          {},
	"sstream":       {},
	"stack":         {},
	"stdexcept":     {},
	"string":        {},
	"string_view":   {},
	"thread":        {},
	"tuple":         {},
	"type_traits":   {},
	"unordered_map": {},
	"unordered_set": {},
	"utility":       {},
	"variant":       {},
	"vector":        {},
}

// detectHeaderLanguage upgrades C-classified `.h` headers to `"cpp"` when their
// non-comment, non-string contents contain genuine C++ syntax or standard C++
// library includes. Pure C headers with `#ifdef __cplusplus` / `extern "C"`
// compatibility guards remain `"c"`.
func detectHeaderLanguage(relPath, language string, src []byte) string {
	if language != "c" || !strings.EqualFold(path.Ext(relPath), ".h") {
		return language
	}
	cleanLines := stripCommentsAndStrings(src, "cpp")
	for _, line := range cleanLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if m := reCppStdInclude.FindStringSubmatch(trimmed); len(m) == 2 {
				if _, ok := cppStdHeaders[m[1]]; ok {
					return "cpp"
				}
			}
			continue
		}
		if reCppNamespace.MatchString(line) ||
			reCppTemplate.MatchString(line) ||
			reCppClassDecl.MatchString(line) ||
			reCppScopeRes.MatchString(line) ||
			reCppAccessSpec.MatchString(line) ||
			reCppKeyword.MatchString(line) ||
			reCppOperator.MatchString(line) {
			return "cpp"
		}
	}
	return "c"
}

const (
	// astroLanguage labels .astro files and their nodes. It is deliberately
	// not a parity-proven language, so readers never claim exact truth for it.
	astroLanguage = "astro"
	// astroHostLanguage is the extractor language for astro code regions.
	astroHostLanguage = "typescript"
	// astroComponentKind is the node kind of the per-file component symbol.
	astroComponentKind = "component"
)

// extractionLanguage maps a file language to the language whose extractor
// parses it.
func extractionLanguage(lang string) string {
	if lang == astroLanguage {
		return astroHostLanguage
	}
	return lang
}

// extractAstroFile indexes an Astro component: each frontmatter and client
// <script> region runs individually through the TypeScript extractor on a
// line-preserving masked buffer (so lines are original .astro lines and every
// declaration/ref carries its originating region ID), the file gets one
// component node named after its stem, template refs are attributed to that
// node in RegionTemplate, and unanalyzable regions become region blockers.
func extractAstroFile(base extractedFile, src []byte) extractedFile {
	doc := astro.Parse(src)
	out := base
	out.Language = astroLanguage
	if base.Extractor != ExtractorTreeSitter {
		out.Extractor = ExtractorLexical
	}
	seenUIDs := make(map[string]int)
	for _, r := range doc.Regions {
		regionCode := r.CodeSource(src)
		host := base
		host.Language = astroHostLanguage
		var part extractedFile
		if base.Extractor == ExtractorTreeSitter {
			part = extractTreeSitterFile(host, regionCode)
		} else {
			part = extractLexicalFile(host, regionCode)
		}
		if part.SyntaxErrorLine > 0 && (out.SyntaxErrorLine == 0 || part.SyntaxErrorLine < out.SyntaxErrorLine) {
			out.SyntaxErrorLine = part.SyntaxErrorLine
		}
		remap := remapAstroRegionUIDs(part.Nodes, r.ID, seenUIDs)
		out.Nodes = append(out.Nodes, part.Nodes...)
		for i := range part.RawRefs {
			if mapped, ok := remap[part.RawRefs[i].SourceUID]; ok {
				part.RawRefs[i].SourceUID = mapped
			}
			part.RawRefs[i].Region = r.ID
		}
		out.RawRefs = append(out.RawRefs, part.RawRefs...)
		if out.Extractor == ExtractorLexical {
			for _, ref := range astroRegionTopLevelRefs(r, regionCode, part.Nodes) {
				if raw, ok := astroRawRef(ref, fileModuleUID(base.Path), base.Path, nil, r.ID); ok {
					out.RawRefs = append(out.RawRefs, raw)
				}
			}
		}
	}

	callerUID := fileModuleUID(base.Path)
	if node, ok := astroComponentNode(out); ok {
		for i := range out.RawRefs {
			if out.RawRefs[i].SourceUID == callerUID && out.RawRefs[i].EdgeKind != EdgeKindImports {
				out.RawRefs[i].SourceUID = node.UID
			}
		}
		out.Nodes = append(out.Nodes, node)
		callerUID = node.UID
	}

	imports := make(map[string]string)
	for _, r := range out.RawRefs {
		if r.EdgeKind == EdgeKindImports && r.Qualifier != "" && r.Region == astro.RegionFrontmatter {
			imports[r.Qualifier] = r.TargetName
		}
	}
	for _, r := range doc.TemplateRefs {
		if raw, ok := astroRawRef(r, callerUID, base.Path, imports, astro.RegionTemplate); ok {
			out.RawRefs = append(out.RawRefs, raw)
		}
	}
	out.RawRefs = dedupRawRefs(out.RawRefs)
	out.RegionBlockers = astroRegionBlockers(doc, out.SyntaxErrorLine)
	return out
}

// astroComponentNode builds the component node for an .astro file unless an
// explicit top-level declaration already owns the component name.
func astroComponentNode(f extractedFile) (extractedNode, bool) {
	name := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
	if name == "" {
		return extractedNode{}, false
	}
	for _, n := range f.Nodes {
		if n.Name == name && n.Receiver == "" {
			return extractedNode{}, false
		}
	}
	return extractedNode{
		UID:        f.Path + ":" + astroComponentKind + ":" + name,
		Path:       f.Path,
		Name:       name,
		Qualified:  qualifiedSymbolName(f.ModulePath, "", name),
		Kind:       astroComponentKind,
		Language:   astroLanguage,
		Extractor:  f.Extractor,
		Exported:   true,
		IsTest:     isLexicalTestFile(f.Path, astroHostLanguage),
		StartLine:  1,
		EndLine:    max(1, f.LineCount),
		Signature:  "astro component " + name,
		ModulePath: f.ModulePath,
	}, true
}

// astroRegionTopLevelRefs scans one region's lines outside every extracted
// declaration. The lexical extractor only scans declaration bodies, so this
// keeps top-level calls such as addEventListener('click', hideBadge) in
// parity with the tree-sitter path while preserving the originating region.
func astroRegionTopLevelRefs(r astro.Region, code []byte, nodes []extractedNode) []astro.Ref {
	lineCount := countLines(code)
	covered := make([]bool, lineCount+2)
	for _, n := range nodes {
		if n.Kind == astroComponentKind {
			continue
		}
		for l := max(1, n.StartLine); l <= min(n.EndLine, lineCount); l++ {
			covered[l] = true
		}
	}
	starts := []int{0}
	for i, c := range code {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	var refs []astro.Ref
	runStart := -1
	for line := r.StartLine; line <= r.EndLine && line <= len(starts); line++ {
		lineOff := max(r.Start, starts[line-1])
		if covered[line] {
			if runStart >= 0 {
				refs = append(refs, astro.ScanCode(code, runStart, lineOff)...)
				runStart = -1
			}
			continue
		}
		if runStart < 0 {
			runStart = lineOff
		}
	}
	if runStart >= 0 && runStart < r.End {
		refs = append(refs, astro.ScanCode(code, runStart, r.End)...)
	}
	return refs
}

// astroRawRef converts one template or top-level ref into a raw ref tagged
// with its originating region. Component tags are CALLS (rendering invokes
// the component); a tag whose default import comes from another .astro file
// targets that file's component name and keeps the local alias as qualifier.
func astroRawRef(r astro.Ref, sourceUID, relPath string, imports map[string]string, region string) (extractedRawRef, bool) {
	raw := extractedRawRef{
		SourceUID: sourceUID, SourcePath: relPath, EdgeKind: EdgeKindCalls,
		TargetName: r.Name, Qualifier: r.Qualifier, Line: r.Line, Region: region,
	}
	switch r.Kind {
	case astro.RefComponent:
		if spec, ok := imports[r.Name]; ok && r.Qualifier == "" && strings.EqualFold(path.Ext(spec), ".astro") {
			if stem := strings.TrimSuffix(path.Base(spec), path.Ext(spec)); stem != "" && stem != r.Name {
				raw.TargetName, raw.Qualifier = stem, r.Name
			}
		}
	case astro.RefCall:
		if r.Qualifier == "" && isCallKeyword(astroHostLanguage, r.Name) {
			return extractedRawRef{}, false
		}
	case astro.RefReference:
		raw.EdgeKind = EdgeKindReferences
	default:
		return extractedRawRef{}, false
	}
	return raw, true
}

// astroRegionBlockers renders parser diagnostics and a tree-sitter syntax
// error as region blockers whose detail starts with "astro <reason>".
func astroRegionBlockers(doc astro.Document, syntaxErrorLine int) []regionBlocker {
	var out []regionBlocker
	for _, d := range doc.Diagnostics {
		out = append(out, regionBlocker{
			Line:   d.Line,
			Detail: fmt.Sprintf("astro %s at line %d: %s", d.Reason, d.Line, d.Detail),
		})
	}
	if syntaxErrorLine > 0 {
		kind := doc.RegionKindAtLine(syntaxErrorLine)
		if kind == "" {
			kind = "code"
		}
		out = append(out, regionBlocker{
			Line:   syntaxErrorLine,
			Detail: fmt.Sprintf("astro syntax_error at line %d: %s region does not parse as TypeScript", syntaxErrorLine, kind),
		})
	}
	return out
}
