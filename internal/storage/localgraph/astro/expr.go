// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package astro

import (
	"bytes"
	"strings"
)

type tokKind int

const (
	tokNone tokKind = iota
	tokIdent
	tokValue
	tokOp
	tokKeywordOp
	tokOpenParen
	tokComma
	tokDot
)

// valueKeywords are reserved words that behave as values.
var valueKeywords = map[string]struct{}{
	"this": {}, "super": {}, "true": {}, "false": {}, "null": {}, "undefined": {},
	"NaN": {}, "Infinity": {},
}

// reservedWords never produce call or reference refs.
var reservedWords = map[string]struct{}{
	"if": {}, "else": {}, "for": {}, "while": {}, "do": {}, "switch": {}, "case": {},
	"default": {}, "break": {}, "continue": {}, "return": {}, "throw": {}, "try": {},
	"catch": {}, "finally": {}, "function": {}, "class": {}, "const": {}, "let": {},
	"var": {}, "new": {}, "delete": {}, "typeof": {}, "instanceof": {}, "in": {},
	"of": {}, "void": {}, "await": {}, "yield": {}, "async": {}, "import": {},
	"export": {}, "from": {}, "as": {}, "with": {}, "enum": {}, "interface": {},
	"extends": {}, "implements": {}, "static": {}, "get": {}, "set": {},
}

// declarationKeywords make the following identifier a declared name.
var declarationKeywords = map[string]struct{}{
	"function": {}, "class": {}, "const": {}, "let": {}, "var": {}, "enum": {}, "interface": {},
}

type jsState struct {
	prev      tokKind
	prevIdent string
	dotQual   string
	afterNew  bool
	declNext  bool
	callParen bool
	depth     int
	stack     []byte // 'c' call paren, 'g' group paren, '{', '['
}

func (s *jsState) push(b byte) { s.stack = append(s.stack, b) }

func (s *jsState) popIf(b ...byte) {
	if n := len(s.stack); n > 0 && bytes.IndexByte(b, s.stack[n-1]) >= 0 {
		s.stack = s.stack[:n-1]
	}
}

func (s *jsState) inCallArgs() bool {
	n := len(s.stack)
	return n > 0 && s.stack[n-1] == 'c' && (s.prev == tokOpenParen || s.prev == tokComma)
}

func (s *jsState) expressionStart() bool {
	switch s.prev {
	case tokNone, tokOp, tokKeywordOp, tokOpenParen, tokComma:
		return true
	default:
		return false
	}
}

func (s *jsState) qualifier() string {
	switch s.prev {
	case tokIdent:
		if s.prevIdent == "this" {
			return ""
		}
		return s.prevIdent
	case tokValue:
		return "*"
	default:
		return ""
	}
}

// scanJS scans JavaScript in [i, end) and emits call and reference refs.
// With stopAtBrace it stops after the '}' that closes an already opened
// template expression; ok is false when that brace never appears.
func (p *parser) scanJS(i, end int, stopAtBrace bool) (int, bool) {
	src := p.src
	st := &jsState{}
	for i < end {
		c := src[i]
		if isSpace(c) {
			i++
			continue
		}
		if c == '/' && i+1 < end && (src[i+1] == '/' || src[i+1] == '*') {
			next, status := skipNonCode(src, i, end)
			if status != skipOK {
				return end, false
			}
			i = next
			continue
		}
		switch {
		case c == '\'' || c == '"' || c == '`':
			next, status := skipNonCode(src, i, end)
			if status == skipTooDeep {
				p.depthExceeded = true
				p.diag(ReasonExcessiveNesting, i, "template literal nesting exceeds maximum depth of %d", maxTemplateLiteralDepth)
				return end, false
			}
			if status != skipOK {
				return end, false
			}
			i, st.prev = next, tokValue
		case c == '/' && st.expressionStart():
			i, st.prev = skipRegexLiteral(src, i, end), tokValue
		case c == '<' && st.expressionStart() && i+1 < end && (isASCIILetter(src[i+1]) || src[i+1] == '>'):
			next, ok := p.scanJSXElement(i, end)
			if !ok {
				return end, false
			}
			i, st.prev = next, tokValue
		case isIdentStart(c):
			j := i
			for j < end && isIdentChar(src[j]) {
				j++
			}
			p.classifyIdent(st, string(src[i:j]), i, p.peek(j, end), stopAtBrace)
			i = j
		case c >= '0' && c <= '9':
			for i < end && (isIdentChar(src[i]) || src[i] == '.') {
				i++
			}
			st.prev = tokValue
		case c == '.' && hasPrefixAt(src, i, "..."):
			i, st.prev = i+3, tokOp
		case c == '.' || isOptionalChainAt(src, i, end):
			st.dotQual, st.prev = st.qualifier(), tokDot
			if c == '?' {
				i++
			}
			i++
		default:
			if done := p.scanPunct(st, c, stopAtBrace); done {
				return i + 1, true
			}
			i++
		}
	}
	if stopAtBrace {
		return end, false
	}
	return end, true
}

// scanPunct updates nesting state for one punctuation byte. It reports true
// when c is the '}' that ends the current template expression.
func (p *parser) scanPunct(st *jsState, c byte, stopAtBrace bool) bool {
	switch c {
	case '(':
		if st.callParen {
			st.push('c')
		} else {
			st.push('g')
		}
		st.callParen, st.prev = false, tokOpenParen
	case ')':
		st.popIf('c', 'g')
		st.prev = tokValue
	case '[':
		st.push('[')
		st.prev = tokOp
	case ']':
		st.popIf('[')
		st.prev = tokValue
	case '{':
		st.push('{')
		st.depth++
		st.prev = tokOp
	case '}':
		if st.depth == 0 {
			if stopAtBrace {
				return true
			}
		} else {
			st.depth--
			st.popIf('{')
		}
		st.prev = tokValue
	case ',':
		st.prev = tokComma
	default:
		st.prev = tokOp
	}
	st.callParen = false
	return false
}

func (p *parser) classifyIdent(st *jsState, word string, off int, next byte, stopAtBrace bool) {
	isCall := next == '('
	if st.prev == tokDot {
		if isCall {
			p.emit(RefCall, word, st.dotQual, off)
			st.callParen = true
		}
		st.prev, st.prevIdent = tokIdent, word
		return
	}
	if _, ok := valueKeywords[word]; ok {
		st.prev, st.prevIdent = tokIdent, word
		return
	}
	if _, ok := reservedWords[word]; ok {
		if _, decl := declarationKeywords[word]; decl {
			st.declNext = true
		}
		st.afterNew = word == "new"
		st.prev = tokKeywordOp
		return
	}
	switch {
	case st.declNext:
		st.declNext = false
	case isCall || st.afterNew:
		p.emit(RefCall, word, "", off)
		st.callParen = isCall
	case st.inCallArgs() && (next == ',' || next == ')'):
		p.emit(RefReference, word, "", off)
	case stopAtBrace && st.prev == tokNone && len(st.stack) == 0 && next == '}':
		p.emit(RefReference, word, "", off)
	}
	st.afterNew = false
	st.prev, st.prevIdent = tokIdent, word
}

// peek returns the next significant byte at or after j, skipping
// whitespace and comments, or 0 at end.
func (p *parser) peek(j, end int) byte {
	for j < end {
		c := p.src[j]
		if isSpace(c) {
			j++
			continue
		}
		if c == '/' && j+1 < end && (p.src[j+1] == '/' || p.src[j+1] == '*') {
			next, st := skipNonCode(p.src, j, end)
			if st != skipOK {
				return 0
			}
			j = next
			continue
		}
		return c
	}
	return 0
}

// scanJSXElement scans a JSX element nested in a template expression, such
// as <li>{item}</li> inside {items.map(...)}, and returns the offset after
// it. Mismatched end tags are assumed to close the innermost element.
func (p *parser) scanJSXElement(i, end int) (int, bool) {
	if hasPrefixAt(p.src, i, "<>") {
		return p.scanJSXChildren(i+2, end)
	}
	tag, ok := p.parseOpenTag(i, end)
	if !ok {
		if !p.depthExceeded {
			p.diag(ReasonMalformedTag, i, "<%s> start tag in a template expression is never closed with >", tag.name)
		}
		return end, false
	}
	p.recordComponent(tag)
	lower := strings.ToLower(tag.name)
	if tag.selfClosing {
		return tag.end, true
	}
	if _, void := voidElements[lower]; void {
		return tag.end, true
	}
	if lower == "script" || lower == "style" {
		if lower == "script" {
			p.diag(ReasonScriptInExpression, i, "<script> inside a template expression is not analyzed")
		}
		return p.skipRawElement(tag, lower, end)
	}
	return p.scanJSXChildren(tag.end, end)
}

func (p *parser) scanJSXChildren(i, end int) (int, bool) {
	src := p.src
	for i < end {
		switch {
		case src[i] == '{':
			next, ok := p.scanJS(i+1, end, true)
			if !ok {
				return end, false
			}
			i = next
		case hasPrefixAt(src, i, "<!--"):
			next, ok := p.skipHTMLComment(i, end)
			if !ok {
				return end, false
			}
			i = next
		case src[i] == '<' && i+1 < end && src[i+1] == '/':
			idx := bytes.IndexByte(src[i:end], '>')
			if idx < 0 {
				p.diag(ReasonMalformedTag, i, "end tag in a template expression is never closed with >")
				return end, false
			}
			return i + idx + 1, true
		case src[i] == '<' && i+1 < end && (isASCIILetter(src[i+1]) || src[i+1] == '>'):
			next, ok := p.scanJSXElement(i, end)
			if !ok {
				return end, false
			}
			i = next
		default:
			i++
		}
	}
	return end, false
}

// isOptionalChainAt reports whether src[i:] starts an optional-chaining "?."
// token. A "?." followed by a digit is a ternary with a decimal literal
// (a?.5:1), not optional chaining.
func isOptionalChainAt(src []byte, i, end int) bool {
	if i+1 >= end || src[i] != '?' || src[i+1] != '.' {
		return false
	}
	return i+2 >= end || src[i+2] < '0' || src[i+2] > '9'
}
