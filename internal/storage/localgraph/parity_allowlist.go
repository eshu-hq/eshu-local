// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"slices"
	"strings"
)

// parityProvenTreeSitterLanguages is the sorted allowlist of non-Go languages
// whose direct go-tree-sitter declaration extraction in localgraph has achieved
// 100% exact kind-for-kind differential parity against Eshu's canonical
// eshu-parser oracle (recorded in testdata/parity/*.golden.json).
var parityProvenTreeSitterLanguages = []string{
	"c",
	"cpp",
	"csharp",
	"java",
	"javascript",
	"kotlin",
	"php",
	"python",
	"ruby",
	"rust",
	"swift",
	"typescript",
}

// ParityProvenTreeSitterLanguages returns a defensive sorted copy of the
// tree-sitter languages proven by the differential parity suite.
func ParityProvenTreeSitterLanguages() []string {
	out := make([]string, len(parityProvenTreeSitterLanguages))
	copy(out, parityProvenTreeSitterLanguages)
	return out
}

// IsTreeSitterParityProven reports whether language is in the
// differential-parity-proven tree-sitter allowlist.
func IsTreeSitterParityProven(language string) bool {
	norm := strings.ToLower(strings.TrimSpace(language))
	if norm == "" {
		return false
	}
	_, ok := slices.BinarySearch(parityProvenTreeSitterLanguages, norm)
	return ok
}
