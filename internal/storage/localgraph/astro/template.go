// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package astro

import (
	"bytes"
	"strconv"
	"strings"
)

type openTag struct {
	name        string
	start       int
	end         int
	selfClosing bool
	attrs       map[string]string
}

var voidElements = map[string]struct{}{
	"area": {}, "base": {}, "br": {}, "col": {}, "embed": {}, "hr": {}, "img": {},
	"input": {}, "link": {}, "meta": {}, "source": {}, "track": {}, "wbr": {},
}

// scanTemplate walks HTML template text in [i, end), recording component
// tags, template expressions, and script regions.
func (p *parser) scanTemplate(i, end int) {
	for i < end {
		switch p.src[i] {
		case '<':
			next, ok := p.scanAngle(i, end)
			if !ok {
				return
			}
			i = next
		case '{':
			next, ok := p.scanJS(i+1, end, true)
			if !ok {
				if !p.depthExceeded {
					p.diag(ReasonUnclosedExpression, i, "template expression opened with { is never closed")
				}
				return
			}
			i = next
		default:
			i++
		}
	}
}

// scanAngle handles one '<' in template text and returns the offset to
// resume at. ok is false when scanning cannot continue reliably.
func (p *parser) scanAngle(i, end int) (int, bool) {
	src := p.src
	if hasPrefixAt(src, i, "<!--") {
		return p.skipHTMLComment(i, end)
	}
	if i+1 < end && (src[i+1] == '!' || src[i+1] == '?' || src[i+1] == '/') {
		idx := bytes.IndexByte(src[i:end], '>')
		if idx < 0 {
			p.diag(ReasonMalformedTag, i, "markup starting with < is never closed with >")
			return end, false
		}
		return i + idx + 1, true
	}
	if i+1 >= end || !isASCIILetter(src[i+1]) {
		return i + 1, true
	}
	tag, ok := p.parseOpenTag(i, end)
	if !ok {
		if !p.depthExceeded {
			p.diag(ReasonMalformedTag, i, "<%s> start tag is never closed with >", tag.name)
		}
		return end, false
	}
	p.recordComponent(tag)
	lower := strings.ToLower(tag.name)
	if tag.selfClosing {
		return tag.end, true
	}
	switch lower {
	case "script":
		return p.scanScript(tag, end)
	case "style":
		return p.skipRawElement(tag, lower, end)
	}
	if _, raw := tag.attrs["is:raw"]; raw {
		return p.skipRawElement(tag, lower, end)
	}
	return tag.end, true
}

func (p *parser) skipHTMLComment(i, end int) (int, bool) {
	idx := bytes.Index(p.src[i+4:end], []byte("-->"))
	if idx < 0 {
		p.diag(ReasonUnclosedComment, i, "HTML comment opened with <!-- is never closed")
		return end, false
	}
	return i + 4 + idx + 3, true
}

// parseOpenTag parses a start tag at src[i] == '<'. Attribute expressions
// are scanned for template references.
func (p *parser) parseOpenTag(i, end int) (openTag, bool) {
	src := p.src
	tag := openTag{start: i, attrs: map[string]string{}}
	j := i + 1
	for j < end && !isSpace(src[j]) && src[j] != '>' && src[j] != '/' && src[j] != '{' {
		j++
	}
	tag.name = string(src[i+1 : j])
	for j < end {
		c := src[j]
		switch {
		case c == '>':
			tag.end = j + 1
			return tag, true
		case c == '/' && j+1 < end && src[j+1] == '>':
			tag.selfClosing = true
			tag.end = j + 2
			return tag, true
		case c == '{':
			next, ok := p.scanJS(j+1, end, true)
			if !ok {
				return tag, false
			}
			j = next
		case isSpace(c) || c == '/':
			j++
		default:
			next, ok := p.parseAttribute(&tag, j, end)
			if !ok {
				return tag, false
			}
			j = next
		}
	}
	return tag, false
}

func (p *parser) parseAttribute(tag *openTag, j, end int) (int, bool) {
	src := p.src
	start := j
	for j < end && !isSpace(src[j]) && src[j] != '=' && src[j] != '>' && src[j] != '{' &&
		!isSelfCloseAt(src, j, end) {
		j++
	}
	if j == start {
		return j + 1, true
	}
	name := strings.ToLower(string(src[start:j]))
	k := j
	for k < end && isSpace(src[k]) {
		k++
	}
	if k >= end || src[k] != '=' {
		tag.attrs[name] = ""
		return j, true
	}
	k++
	for k < end && isSpace(src[k]) {
		k++
	}
	if k >= end {
		return end, false
	}
	switch src[k] {
	case '"', '\'':
		idx := bytes.IndexByte(src[k+1:end], src[k])
		if idx < 0 {
			return end, false
		}
		tag.attrs[name] = string(src[k+1 : k+1+idx])
		return k + 1 + idx + 1, true
	case '{':
		tag.attrs[name] = "{}"
		return p.scanJS(k+1, end, true)
	case '`':
		next, st := skipTemplateLiteral(src, k, end)
		if st == skipTooDeep {
			p.depthExceeded = true
			p.diag(ReasonExcessiveNesting, k, "template literal nesting exceeds maximum depth of %d", maxTemplateLiteralDepth)
			return end, false
		}
		return next, st == skipOK
	default:
		vs := k
		for k < end && !isSpace(src[k]) && src[k] != '>' {
			k++
		}
		tag.attrs[name] = string(src[vs:k])
		return k, true
	}
}

// recordComponent emits a component ref for PascalCase or dotted tags, the
// same rule the JSX extractor uses. Lowercase HTML and custom elements are
// not components.
func (p *parser) recordComponent(tag openTag) {
	name := tag.name
	if name == "" || strings.ContainsAny(name, ":-") {
		return
	}
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		root, _, _ := strings.Cut(name, ".")
		qual := name[:dot]
		if inner := strings.LastIndexByte(qual, '.'); inner >= 0 {
			qual = qual[inner+1:]
		}
		p.emit(RefComponent, name[dot+1:], qual, tag.start)
		if root != "" && root[0] >= 'A' && root[0] <= 'Z' {
			p.emit(RefComponent, root, "", tag.start)
		}
		return
	}
	if name[0] >= 'A' && name[0] <= 'Z' {
		p.emit(RefComponent, name, "", tag.start)
	}
}

// skipRawElement skips the text content of an element whose body is not
// template markup (<style> CSS, or any element marked is:raw).
func (p *parser) skipRawElement(tag openTag, lower string, end int) (int, bool) {
	closeIdx := indexFoldASCII(p.src, tag.end, end, "</"+lower)
	if closeIdx < 0 {
		p.diag(ReasonUnclosedElement, tag.start, "<%s> element is never closed", tag.name)
		return end, false
	}
	idx := bytes.IndexByte(p.src[closeIdx:end], '>')
	if idx < 0 {
		p.diag(ReasonMalformedTag, closeIdx, "</%s> end tag is never closed with >", tag.name)
		return end, false
	}
	return closeIdx + idx + 1, true
}

// scanScript records the body of a <script> element as a code region when
// its language is JavaScript or TypeScript, skips data blocks such as
// JSON-LD, and reports every other script language as unanalyzed.
func (p *parser) scanScript(tag openTag, end int) (int, bool) {
	closeIdx := indexFoldASCII(p.src, tag.end, end, "</script")
	if closeIdx < 0 {
		p.diag(ReasonUnclosedScript, tag.start, "<script> element is never closed with </script>")
		return end, false
	}
	idx := bytes.IndexByte(p.src[closeIdx:end], '>')
	if idx < 0 {
		p.diag(ReasonMalformedTag, closeIdx, "</script> end tag is never closed with >")
		return end, false
	}
	next := closeIdx + idx + 1
	switch classifyScript(tag.attrs) {
	case scriptData:
		return next, true
	case scriptUnsupported:
		p.diag(ReasonUnsupportedScriptLanguage, tag.start, "<script %s> body is not JavaScript or TypeScript", describeScriptAttrs(tag.attrs))
		return next, true
	}
	if len(bytes.TrimSpace(p.src[tag.end:closeIdx])) == 0 {
		return next, true
	}
	id := RegionScript + ":" + strconv.Itoa(p.scriptCount)
	p.scriptCount++
	p.doc.Regions = append(p.doc.Regions, Region{
		Kind: RegionScript, ID: id, Start: tag.end, End: closeIdx,
		StartLine: p.lines.lineAt(tag.end), EndLine: p.lines.lineAt(closeIdx),
	})
	return next, true
}

const (
	scriptCode = iota
	scriptData
	scriptUnsupported
)

func classifyScript(attrs map[string]string) int {
	switch strings.ToLower(strings.TrimSpace(attrs["lang"])) {
	case "", "ts", "typescript", "js", "javascript":
	default:
		return scriptUnsupported
	}
	typ := strings.ToLower(strings.TrimSpace(attrs["type"]))
	switch typ {
	case "", "module", "text/javascript", "application/javascript", "text/ecmascript",
		"application/ecmascript", "text/typescript", "application/typescript", "text/partytown":
		return scriptCode
	case "importmap", "speculationrules":
		return scriptData
	}
	if strings.HasSuffix(typ, "/json") || strings.HasSuffix(typ, "+json") {
		return scriptData
	}
	return scriptUnsupported
}

func describeScriptAttrs(attrs map[string]string) string {
	var parts []string
	for _, key := range []string{"lang", "type"} {
		if v, ok := attrs[key]; ok {
			parts = append(parts, key+"=\""+v+"\"")
		}
	}
	return strings.Join(parts, " ")
}

// isSelfCloseAt reports whether src[j:] starts the "/>" that closes a
// self-closing tag.
func isSelfCloseAt(src []byte, j, end int) bool {
	return j+1 < end && src[j] == '/' && src[j+1] == '>'
}
