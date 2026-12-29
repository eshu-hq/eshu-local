// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package astro

import (
	"bytes"
	"sort"
)

// lineIndex maps byte offsets to 1-based line numbers.
type lineIndex struct {
	starts []int
}

func newLineIndex(src []byte) lineIndex {
	starts := []int{0}
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return lineIndex{starts: starts}
}

// lineAt returns the 1-based line containing byte offset off.
func (l lineIndex) lineAt(off int) int {
	return sort.Search(len(l.starts), func(i int) bool { return l.starts[i] > off })
}

func hasPrefixAt(src []byte, i int, prefix string) bool {
	return i >= 0 && i+len(prefix) <= len(src) && string(src[i:i+len(prefix)]) == prefix
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// skipNonCode skips a comment, string, or template literal starting at i.
// It returns (i, true) when src[i] starts none of them, and ok=false when the
// construct is unterminated before end. Quoted strings stop at a newline
// because JavaScript forbids raw newlines in them; this bounds the damage of
// an unrecognized regular expression literal to a single line.
func skipNonCode(src []byte, i, end int) (int, bool) {
	c := src[i]
	switch {
	case c == '/' && i+1 < end && src[i+1] == '/':
		j := i + 2
		for j < end && src[j] != '\n' {
			j++
		}
		return j, true
	case c == '/' && i+1 < end && src[i+1] == '*':
		idx := bytes.Index(src[i+2:end], []byte("*/"))
		if idx < 0 {
			return end, false
		}
		return i + 2 + idx + 2, true
	case c == '\'' || c == '"':
		return skipQuoted(src, i, end), true
	case c == '`':
		return skipTemplateLiteral(src, i, end)
	}
	return i, true
}

func skipQuoted(src []byte, i, end int) int {
	q := src[i]
	j := i + 1
	for j < end {
		switch src[j] {
		case '\\':
			j += 2
			continue
		case q:
			return j + 1
		case '\n':
			return j
		}
		j++
	}
	return end
}

func skipTemplateLiteral(src []byte, i, end int) (int, bool) {
	j := i + 1
	for j < end {
		switch src[j] {
		case '\\':
			j += 2
			continue
		case '`':
			return j + 1, true
		case '$':
			if j+1 < end && src[j+1] == '{' {
				next, ok := skipBraced(src, j+2, end)
				if !ok {
					return end, false
				}
				j = next
				continue
			}
		}
		j++
	}
	return end, false
}

// skipBraced skips JavaScript code until the '}' that closes an already
// opened brace and returns the offset just past it.
func skipBraced(src []byte, i, end int) (int, bool) {
	depth := 1
	j := i
	for j < end {
		if next, ok := skipNonCode(src, j, end); next != j {
			if !ok {
				return end, false
			}
			j = next
			continue
		}
		switch src[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j + 1, true
			}
		}
		j++
	}
	return end, false
}

// skipRegexLiteral skips a regular expression literal starting at '/'.
func skipRegexLiteral(src []byte, i, end int) int {
	j := i + 1
	inClass := false
	for j < end && src[j] != '\n' {
		switch src[j] {
		case '\\':
			j += 2
			continue
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				j++
				for j < end && isIdentChar(src[j]) {
					j++
				}
				return j
			}
		}
		j++
	}
	return j
}

// indexFoldASCII returns the first offset in [from, end) where needle (lower
// case ASCII) occurs case-insensitively, or -1.
func indexFoldASCII(src []byte, from, end int, needle string) int {
	for i := from; i+len(needle) <= end; i++ {
		match := true
		for k := 0; k < len(needle); k++ {
			c := src[i+k]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needle[k] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
