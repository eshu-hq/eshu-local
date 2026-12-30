// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"slices"
	"strings"
)

func resolveFileRawRefs(
	meta fileResolveMeta,
	refs []extractedRawRef,
	rctx resolveContext,
) []resolvedEdge {
	fileImports := make(map[string][]string)
	for _, ref := range refs {
		if ref.EdgeKind == EdgeKindImports && ref.Qualifier != "" && ref.Qualifier != "_" {
			fileImports[ref.Qualifier] = appendUniqueString(fileImports[ref.Qualifier], ref.TargetName)
		}
	}

	type edgeKey struct {
		sourceUID string
		targetUID string
		edgeKind  string
		line      int
	}
	seen := make(map[edgeKey]struct{}, len(refs))
	edges := make([]resolvedEdge, 0, len(refs))

	for _, ref := range refs {
		edge, ok := resolveSingleRef(meta, ref, fileImports, rctx)
		if !ok {
			continue
		}
		k := edgeKey{
			sourceUID: edge.SourceUID,
			targetUID: edge.TargetUID,
			edgeKind:  edge.EdgeKind,
			line:      edge.Line,
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		edges = append(edges, edge)
	}
	return edges
}

func resolveSingleRef(
	meta fileResolveMeta,
	ref extractedRawRef,
	fileImports map[string][]string,
	rctx resolveContext,
) (resolvedEdge, bool) {
	if ref.EdgeKind == EdgeKindImports {
		targetMod, ok := matchImportToModule(meta, ref.TargetName, rctx)
		if !ok {
			return resolvedEdge{}, false
		}
		return resolvedEdge{
			SourceUID:        ref.SourceUID,
			TargetUID:        moduleNodeUID(targetMod),
			EdgeKind:         EdgeKindImports,
			SourcePath:       ref.SourcePath,
			Line:             ref.Line,
			ResolutionMethod: ResolutionImportBinding,
		}, true
	}

	cands := filterCandidatesForEdgeKind(
		filterCandidatesByLanguage(rctx.candidatesByName[ref.TargetName], meta.Language),
		ref.EdgeKind, meta.Language,
	)

	var target candidateNode
	var method string
	var ok bool

	if len(cands) > 0 {
		switch {
		case ref.Qualifier == "*":
			target, method, ok = resolveMethodOnUnknownReceiver(meta, ref.SourceUID, false, cands)
		case meta.Language == "rust" && strings.HasSuffix(ref.Qualifier, "::"):
			if sameFile := filterByPath(filterOutMethods(cands), meta.Path); len(sameFile) == 1 {
				target, method, ok = sameFile[0], ResolutionSameFile, true
			}
		case ref.Qualifier != "":
			if alias, recv, hasDot := splitImportReceiverQualifier(ref); hasDot {
				if impPaths, isImp := fileImports[alias]; isImp {
					target, method, ok = resolveByImportBinding(meta, cands, impPaths, true, rctx, recv)
					break
				}
			}
			if impPaths, isImp := fileImports[ref.Qualifier]; isImp {
				recvFilter := ""
				if ref.TargetName == "constructor" {
					recvFilter = ref.Qualifier
				}
				target, method, ok = resolveByImportBinding(meta, cands, impPaths, true, rctx, recvFilter)
			} else if meta.Language == "rust" && ref.Qualifier == "super" {
				target, method, ok = resolveByImportBinding(meta, filterOutMethods(cands), []string{"super"}, true, rctx, "")
			} else {
				target, method, ok = resolveQualifiedMember(meta, ref.SourceUID, ref.Qualifier, cands, rctx)
			}
		default:
			target, method, ok = resolveUnqualified(meta, ref, cands, fileImports, rctx)
		}
	}
	if !ok && len(rctx.barrelReexports) > 0 && isJSTSLanguage(meta.Language) {
		target, method, ok = resolveBarrelAliasedRef(meta, ref, fileImports, rctx)
	}
	if !ok {
		return resolvedEdge{}, false
	}
	// Astro components are only usable through an import, so a component
	// target bound by name alone is a guess and emits no edge.
	if target.Kind == astroComponentKind && method != ResolutionImportBinding {
		return resolvedEdge{}, false
	}

	return resolvedEdge{
		SourceUID:        ref.SourceUID,
		TargetUID:        target.UID,
		EdgeKind:         ref.EdgeKind,
		SourcePath:       ref.SourcePath,
		Line:             ref.Line,
		ResolutionMethod: method,
	}, true
}

func splitImportReceiverQualifier(ref extractedRawRef) (string, string, bool) {
	if ref.TargetName != "constructor" {
		return "", "", false
	}
	alias, recv, ok := strings.Cut(ref.Qualifier, ".")
	if !ok || alias == "" || recv == "" {
		return "", "", false
	}
	return alias, recv, true
}

func barrelWantName(c candidateNode) string {
	if c.Kind == "method" && c.Name == "constructor" {
		return c.Receiver
	}
	return c.Name
}

func barrelHasLocalExport(rctx resolveContext, bf, name string) bool {
	return slices.ContainsFunc(rctx.candidatesByName[name], func(c candidateNode) bool {
		return c.Path == bf && c.Exported
	})
}

func hopMatchesCandidate(hop barrelHopTarget, c candidateNode, rctx resolveContext) bool {
	if len(rctx.barrelReexports[hop.directPath]) > 0 {
		return barrelLocalExportMatches(c, hop.directPath, rctx)
	}
	return c.Path == hop.directPath
}

func chaseBarrelTargets(meta fileResolveMeta, impPath, want string, rctx resolveContext) []barrelHopTarget {
	if len(rctx.barrelReexports) == 0 || !strings.HasPrefix(impPath, ".") || want == "" {
		return nil
	}
	cacheKey := meta.Path + "\x00" + impPath + "\x00" + want
	if cached, ok := rctx.barrelHopCache[cacheKey]; ok {
		return cached
	}
	out, visited := []barrelHopTarget(nil), make(map[string]int)
	var walk func(curMeta fileResolveMeta, curImp, curWant string, depth int)
	walk = func(curMeta fileResolveMeta, curImp, curWant string, depth int) {
		if depth <= 0 {
			return
		}
		for _, bf := range resolveJSTSImportFiles(curMeta, curImp, rctx) {
			key, rows := bf+"\x00"+curWant, rctx.barrelReexports[bf]
			if visited[key] >= depth || len(rows) == 0 {
				continue
			}
			visited[key] = depth
			var matched, stars []barrelReexport
			for _, re := range rows {
				switch re.exportedName {
				case curWant:
					matched = append(matched, re)
				case "*":
					stars = append(stars, re)
				}
			}
			if len(matched) == 0 && !barrelHasLocalExport(rctx, bf, curWant) {
				matched = stars
			}
			bMeta := fileResolveMeta{Path: bf, Language: curMeta.Language, Extractor: curMeta.Extractor, ModulePath: relativeModulePath(bf)}
			for _, re := range matched {
				if !strings.HasPrefix(re.target, ".") {
					continue
				}
				nextWant := re.origName
				if nextWant == "*" || nextWant == "default" {
					nextWant = curWant
				}
				nextFiles := resolveJSTSImportFiles(bMeta, re.target, rctx)
				hasNextBarrel := false
				for _, nf := range nextFiles {
					if len(rctx.barrelReexports[nf]) > 0 {
						hasNextBarrel = true
					}
					out = append(out, barrelHopTarget{symName: nextWant, directPath: nf})
				}
				if hasNextBarrel {
					walk(bMeta, re.target, nextWant, depth-1)
				}
			}
		}
	}
	walk(meta, impPath, want, maxBarrelHopDepth)
	if rctx.barrelHopCache != nil {
		rctx.barrelHopCache[cacheKey] = out
	}
	return out
}

func resolveBarrelAliasedRef(meta fileResolveMeta, ref extractedRawRef, fileImports map[string][]string, rctx resolveContext) (candidateNode, string, bool) {
	isCtor := ref.TargetName == "constructor"
	impPaths, exportedName := fileImports[ref.TargetName], ref.TargetName
	if isCtor {
		impPaths, exportedName = fileImports[ref.Qualifier], ref.Qualifier
		if alias, recv, hasDot := splitImportReceiverQualifier(ref); hasDot {
			impPaths, exportedName = fileImports[alias], recv
		}
	} else if ref.Qualifier != "" {
		impPaths = fileImports[ref.Qualifier]
	}
	if len(impPaths) == 0 || exportedName == "" {
		return candidateNode{}, "", false
	}
	matched, seen := []candidateNode(nil), make(map[string]bool)
	for _, impPath := range impPaths {
		for _, hop := range chaseBarrelTargets(meta, impPath, exportedName, rctx) {
			if hop.symName == "" || hop.symName == exportedName {
				continue
			}
			lookup := hop.symName
			if isCtor {
				lookup = "constructor"
			}
			for _, c := range filterCandidatesForEdgeKind(filterCandidatesByLanguage(rctx.candidatesByName[lookup], meta.Language), ref.EdgeKind, meta.Language) {
				if (!isCtor || c.Receiver == hop.symName) && !seen[c.UID] && hopMatchesCandidate(hop, c, rctx) {
					seen[c.UID] = true
					matched = append(matched, c)
				}
			}
		}
	}
	if len(matched) == 1 {
		return matched[0], ResolutionImportBinding, true
	}
	return candidateNode{}, "", false
}

func isSelfReceiverQualifier(qualifier string) bool {
	switch qualifier {
	case "this", "self", "Self", "cls":
		return true
	default:
		return false
	}
}

func resolveByImportBinding(
	meta fileResolveMeta,
	cands []candidateNode,
	impPaths []string,
	packageQualified bool,
	rctx resolveContext,
	receiverFilter string,
) (candidateNode, string, bool) {
	var matched []candidateNode
	for _, c := range cands {
		if packageQualified && meta.Extractor == ExtractorGoAST {
			if !c.Exported || c.Kind == "method" {
				continue
			}
		}
		if receiverFilter != "" && c.Receiver != receiverFilter {
			continue
		}
		if candidateMatchesAnyImport(meta, c, impPaths, rctx) {
			matched = append(matched, c)
		}
	}
	if len(matched) == 1 {
		return matched[0], ResolutionImportBinding, true
	}
	if len(matched) > 1 && meta.Language == "rust" {
		if target, ok := rustPreferredModuleRoot(matched); ok {
			return target, ResolutionImportBinding, true
		}
	}
	return candidateNode{}, "", false
}

func resolveQualifiedMember(
	meta fileResolveMeta,
	sourceUID string,
	qualifier string,
	cands []candidateNode,
	rctx resolveContext,
) (candidateNode, string, bool) {
	var recvMatches []candidateNode
	for _, c := range cands {
		if c.Receiver == qualifier {
			recvMatches = append(recvMatches, c)
		}
	}
	if len(recvMatches) > 0 {
		return resolveTiered(meta, recvMatches, false)
	}
	if isStdlibQualifier(meta.Language, qualifier) {
		return candidateNode{}, "", false
	}
	isSelf := isSelfReceiverQualifier(qualifier) ||
		sourceUIDHasReceiver(meta, sourceUID, qualifier, rctx.candidatesByName[qualifier])
	if isSelf {
		return resolveMethodOnUnknownReceiver(meta, "", true, cands)
	}
	return resolveMethodOnUnknownReceiver(meta, sourceUID, false, cands)
}

func resolveMethodOnUnknownReceiver(
	meta fileResolveMeta,
	excludeSourceUID string,
	isSelf bool,
	cands []candidateNode,
) (candidateNode, string, bool) {
	if !isSelf && len(cands) > 0 {
		if (meta.Language == "rust" && isRustStdlibMethodName(cands[0].Name)) ||
			(meta.Language == "python" && isPythonStdlibMethodName(cands[0].Name)) {
			return candidateNode{}, "", false
		}
	}
	var methods []candidateNode
	for _, c := range cands {
		if c.Kind == "method" {
			methods = append(methods, c)
		}
	}
	var target candidateNode
	var method string
	var ok bool
	if len(methods) == 0 {
		// An attribute call on an unknown, non-import receiver in an
		// explicit-receiver language is a method call, so it must never
		// bind to a top-level free function by name alone (#13582).
		// Imported module calls already resolved via import_binding,
		// and Rust inline-module `::` calls resolve via their "::" suffix.
		if meta.Extractor == ExtractorGoAST || isExplicitReceiverLanguage(meta.Language) {
			return candidateNode{}, "", false
		}
		target, method, ok = resolveTiered(meta, cands, false)
	} else {
		target, method, ok = resolveTiered(meta, methods, false)
	}
	if ok && excludeSourceUID != "" && target.UID == excludeSourceUID {
		return candidateNode{}, "", false
	}
	return target, method, ok
}

func resolveUnqualified(
	meta fileResolveMeta,
	ref extractedRawRef,
	cands []candidateNode,
	fileImports map[string][]string,
	rctx resolveContext,
) (candidateNode, string, bool) {
	filtered := cands
	if ref.EdgeKind == EdgeKindCalls && (meta.Extractor == ExtractorGoAST || isExplicitReceiverLanguage(meta.Language)) {
		filtered = filterOutMethods(filtered)
	}
	if len(filtered) == 0 {
		return candidateNode{}, "", false
	}

	// Tier 1: same_file.
	sameFile := filterByPath(filtered, meta.Path)
	if len(sameFile) == 1 {
		return sameFile[0], ResolutionSameFile, true
	}
	if len(sameFile) > 1 {
		return candidateNode{}, "", false
	}

	// Tier 2: explicit named import (JS/TS/Python) or Go dot import.
	if impPaths := fileImports[ref.TargetName]; len(impPaths) > 0 {
		if target, method, ok := resolveByImportBinding(meta, filtered, impPaths, false, rctx, ""); ok {
			return target, method, true
		}
		return candidateNode{}, "", false
	}
	if dotImports := fileImports["."]; len(dotImports) > 0 {
		if target, method, ok := resolveByImportBinding(meta, filtered, dotImports, true, rctx, ""); ok {
			return target, method, true
		}
	}

	// Tier 3 (Go AST only) and Tier 4 (repo_unique_name).
	if ref.EdgeKind == EdgeKindCalls && isImplicitThisLanguage(meta.Language) {
		filtered = filterOutMethods(filtered)
		if len(filtered) == 0 {
			return candidateNode{}, "", false
		}
	}
	return resolveScopeAndRepo(meta, filtered)
}

func resolveTiered(
	meta fileResolveMeta,
	cands []candidateNode,
	_ bool,
) (candidateNode, string, bool) {
	sameFile := filterByPath(cands, meta.Path)
	if len(sameFile) == 1 {
		return sameFile[0], ResolutionSameFile, true
	}
	if len(sameFile) > 1 {
		return candidateNode{}, "", false
	}
	return resolveScopeAndRepo(meta, cands)
}

func resolveScopeAndRepo(
	meta fileResolveMeta,
	cands []candidateNode,
) (candidateNode, string, bool) {
	if meta.Extractor == ExtractorGoAST {
		sameScope := filterByModule(cands, meta.ModulePath)
		if len(sameScope) == 1 {
			return sameScope[0], ResolutionScopeUniqueName, true
		}
		if len(sameScope) > 1 {
			return candidateNode{}, "", false
		}
	}

	var repoCands []candidateNode
	for _, c := range cands {
		if meta.Extractor == ExtractorGoAST {
			if c.ModulePath != meta.ModulePath && !c.Exported {
				continue
			}
		} else if c.Path != meta.Path && !c.Exported {
			continue
		}
		repoCands = append(repoCands, c)
	}
	if len(repoCands) == 1 {
		return repoCands[0], ResolutionRepoUniqueName, true
	}
	return candidateNode{}, "", false
}

func filterByPath(cands []candidateNode, relPath string) []candidateNode {
	var out []candidateNode
	for _, c := range cands {
		if c.Path == relPath {
			out = append(out, c)
		}
	}
	return out
}

func filterByModule(cands []candidateNode, modulePath string) []candidateNode {
	var out []candidateNode
	for _, c := range cands {
		if c.ModulePath == modulePath {
			out = append(out, c)
		}
	}
	return out
}

func appendUniqueString(slice []string, value string) []string {
	for _, existing := range slice {
		if existing == value {
			return slice
		}
	}
	return append(slice, value)
}
