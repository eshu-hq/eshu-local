// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type scipParsedSymbol struct {
	descName       string
	parentTypeName string
	suffix         scipDescriptorSuffix
	bindable       bool
	valid          bool
}

func scipOccurrenceLine(occ scipWireOccurrence) (int, bool) {
	line0, ok := occ.startLine0()
	if !ok {
		return 0, false
	}
	return int(line0) + 1, true
}

func parseSCIPSymbol(sym string) scipParsedSymbol {
	descs, err := parseSCIPSymbolDescriptors(sym)
	if err != nil || len(descs) == 0 {
		return scipParsedSymbol{}
	}
	term := descs[len(descs)-1]
	suffix := term.suffix
	switch suffix {
	case scipSuffixTerm, scipSuffixType, scipSuffixMethod, scipSuffixMacro:
		name := strings.TrimSpace(term.name)
		if name == "" {
			return scipParsedSymbol{}
		}
		parentType := ""
		if len(descs) >= 2 && descs[len(descs)-2].suffix == scipSuffixType {
			parentType = strings.TrimSpace(descs[len(descs)-2].name)
		}
		return scipParsedSymbol{
			descName:       name,
			parentTypeName: parentType,
			suffix:         suffix,
			bindable:       true,
			valid:          true,
		}
	default:
		// Non-bindable suffixes: Parameter, TypeParameter, Namespace/Package,
		// Meta, Local, UnspecifiedSuffix.
		return scipParsedSymbol{suffix: suffix, bindable: false, valid: true}
	}
}

func matchSCIPDefinitionNode(nodes []scipNodeSpan, line int, ps scipParsedSymbol) (scipNodeSpan, bool) {
	var best scipNodeSpan
	found := false
	for _, n := range nodes {
		if line < n.StartLine || line > n.EndLine {
			continue
		}
		if !scipDefinitionNameMatches(n, ps) {
			continue
		}
		if !found || betterSCIPDefNode(n, best, line, ps.suffix) {
			best = n
			found = true
		}
	}
	return best, found
}

func scipDefinitionNameMatches(n scipNodeSpan, ps scipParsedSymbol) bool {
	if n.Name == ps.descName {
		return true
	}
	switch ps.descName {
	case "<init>", "constructor", "init":
		if n.Kind != "method" && n.Kind != "function" {
			return false
		}
		if n.Name == "<init>" || n.Name == "constructor" || n.Name == "init" || n.Name == "__init__" {
			return true
		}
		return ps.parentTypeName != "" && n.Name == ps.parentTypeName
	default:
		return false
	}
}

func scipSuffixMatchesNodeKind(suffix scipDescriptorSuffix, kind string) bool {
	switch suffix {
	case scipSuffixMethod:
		return kind == "method" || kind == "function"
	case scipSuffixType:
		return kind == "type" || kind == "class" || kind == "struct" || kind == "interface"
	default:
		return false
	}
}

func betterSCIPDefNode(a, b scipNodeSpan, line int, suffix scipDescriptorSuffix) bool {
	if aExact, bExact := a.StartLine == line, b.StartLine == line; aExact != bExact {
		return aExact
	}
	if aKind, bKind := scipSuffixMatchesNodeKind(suffix, a.Kind), scipSuffixMatchesNodeKind(suffix, b.Kind); aKind != bKind {
		return aKind
	}
	if aSpan, bSpan := a.EndLine-a.StartLine, b.EndLine-b.StartLine; aSpan != bSpan {
		return aSpan < bSpan
	}
	if a.StartLine != b.StartLine {
		return a.StartLine > b.StartLine
	}
	return a.UID < b.UID
}

func matchSCIPEnclosingSourceNode(nodes []scipNodeSpan, line int) (scipNodeSpan, bool) {
	var best scipNodeSpan
	found := false
	for _, n := range nodes {
		if line < n.StartLine || line > n.EndLine {
			continue
		}
		if !found || betterSCIPSourceNode(n, best) {
			best = n
			found = true
		}
	}
	return best, found
}

func betterSCIPSourceNode(a, b scipNodeSpan) bool {
	aCallable := a.Kind == "function" || a.Kind == "method"
	bCallable := b.Kind == "function" || b.Kind == "method"
	if aCallable != bCallable {
		return aCallable
	}
	aSpan := a.EndLine - a.StartLine
	bSpan := b.EndLine - b.StartLine
	if aSpan != bSpan {
		return aSpan < bSpan
	}
	if a.StartLine != b.StartLine {
		return a.StartLine > b.StartLine
	}
	return a.UID < b.UID
}

func filterSCIPExactnessPathsTx(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	activeCovered []string,
	edgesBySource map[string]int,
) (exact []string, retractSCIP []string, err error) {
	if len(activeCovered) == 0 {
		return nil, nil, nil
	}
	var zeroEdgePaths []string
	for _, p := range activeCovered {
		if edgesBySource[p] == 0 {
			zeroEdgePaths = append(zeroEdgePaths, p)
		}
	}
	if len(zeroEdgePaths) == 0 {
		return activeCovered, nil, nil
	}
	hasNonSCIP := make(map[string]struct{}, len(zeroEdgePaths))
	for _, chunk := range chunkStrings(zeroEdgePaths, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT DISTINCT source_path FROM edges
			 WHERE worktree_id = ?
			   AND source_path IN (%s)
			   AND edge_kind IN ('CALLS', 'REFERENCES', 'IMPLEMENTS')
			   AND resolution_method != 'scip'`,
			worktreeID, chunk,
		)
		if err := scanStringsIntoSet(ctx, tx, query, args, hasNonSCIP); err != nil {
			return nil, nil, fmt.Errorf("query surviving non-scip edges: %w", err)
		}
	}
	exact = make([]string, 0, len(activeCovered))
	for _, p := range activeCovered {
		if edgesBySource[p] > 0 {
			exact = append(exact, p)
			continue
		}
		if _, surviving := hasNonSCIP[p]; !surviving {
			exact = append(exact, p)
		} else {
			retractSCIP = append(retractSCIP, p)
		}
	}
	return exact, retractSCIP, nil
}

func retractStaleSCIPExactnessTx(ctx context.Context, tx *sql.Tx, worktreeID string, paths []string) error {
	for _, chunk := range chunkStrings(paths, sqlInChunkSize) {
		query, args := buildInQuery(
			`DELETE FROM file_exactness
			 WHERE worktree_id = ?
			   AND path IN (%s)
			   AND coverage_method = 'scip'`,
			worktreeID, chunk,
		)
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("retract stale scip file_exactness: %w", err)
		}
	}
	return nil
}
