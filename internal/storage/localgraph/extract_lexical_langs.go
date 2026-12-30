// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"regexp"
	"strings"
)

var (
	// Rust patterns.
	reRsUse           = regexp.MustCompile(`^\s*(?:pub\s+)?use\s+([^;]+);`)
	reRsMod           = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z_][A-Za-z0-9_]*)\s*;`)
	reRsInlineMod     = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{`)
	reRsScopedModCall = regexp.MustCompile(`\b((?:crate|super)::(?:[a-z_][A-Za-z0-9_]*::)*([a-z_][A-Za-z0-9_]*))::[a-z_][A-Za-z0-9_]*\s*\(`)
	reRsFn            = regexp.MustCompile(`^\s*(pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?fn\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reRsType          = regexp.MustCompile(`^\s*(pub(?:\([^)]*\))?\s+)?(struct|enum|trait|type)\s+([A-Za-z_][A-Za-z0-9_]*)(?:<[^>]*>)?(?:\s*:\s*([^{;]+))?`)
	reRsImpl          = regexp.MustCompile(`^\s*impl(?:<[^>]*>)?\s+(?:([A-Za-z_][A-Za-z0-9_:]*)(?:<[^>]*>)?\s+for\s+)?([A-Za-z_][A-Za-z0-9_]*)`)

	// Ruby patterns.
	reRbRequire = regexp.MustCompile(`^\s*require(?:_relative)?\s+['"]([^'"]+)['"]`)
	reRbClass   = regexp.MustCompile(`^\s*(class|module)\s+([A-Za-z_][A-Za-z0-9_:]*)(?:\s*<\s*([A-Za-z_][A-Za-z0-9_:]*))?`)
	reRbDef     = regexp.MustCompile(`^\s*def\s+(?:self\.)?([A-Za-z_][A-Za-z0-9_!?=]*)`)

	// General brace-language patterns (Java, C#, Kotlin, Swift, PHP, C/C++).
	reGenImport    = regexp.MustCompile(`^\s*(?:import|using|use)\s+(?:static\s+)?([^;]+);?`)
	reCInclude     = regexp.MustCompile(`^\s*#include\s+[<"]([^>"]+)[>"]`)
	reGenTypeDecl  = regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|open|final|abstract|static|sealed|data|partial|export)\s+)*(class|interface|struct|enum|trait|protocol|object)\s+([A-Za-z_][A-Za-z0-9_]*)(?:<[^>]*>)?(?:\s*(?:extends|:)\s*([^{;]+?))?(?:\s+implements\s+([^{;]+?))?\s*[{;]`)
	reGenKeywordFn = regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|open|final|abstract|static|override|suspend|async|inline|mutating)\s+)*(?:func|fun|function)\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:<[^>]*>)?\s*\(`)
	reGenTypedFn   = regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|static|final|virtual|override|async|inline|extern|const|synchronized)\s+)*[A-Za-z_][A-Za-z0-9_:<>*&\[\]?,\s]*\s+([A-Za-z_][A-Za-z0-9_]*)\s*\([^;]*\)\s*(?:const\s*)?(?:throws\s+[^{]+)?\{`)
)

func extractRust(
	out *extractedFile,
	rawLines, cleanLines []string,
	uids *uidAllocator,
	isTest bool,
) map[string]bool {
	var impls []lexicalContainer
	var inlineMods map[string]bool
	for i, clean := range cleanLines {
		lineNum := i + 1
		impls = popEndedContainers(impls, lineNum)

		if m := reRsUse.FindStringSubmatch(clean); m != nil {
			impPath := strings.TrimSpace(m[1])
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID:  fileModuleUID(out.Path),
				SourcePath: out.Path,
				EdgeKind:   EdgeKindImports,
				TargetName: impPath,
				Qualifier:  defaultLexicalImportAlias(impPath),
				Line:       lineNum,
			})
			continue
		}
		if m := reRsMod.FindStringSubmatch(clean); m != nil {
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID:  fileModuleUID(out.Path),
				SourcePath: out.Path,
				EdgeKind:   EdgeKindImports,
				TargetName: m[1],
				Qualifier:  m[1],
				Line:       lineNum,
			})
			continue
		}
		if m := reRsInlineMod.FindStringSubmatch(clean); m != nil {
			if inlineMods == nil {
				inlineMods = make(map[string]bool)
			}
			inlineMods[m[1]] = true
		}
		for _, m := range reRsScopedModCall.FindAllStringSubmatch(clean, -1) {
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID:  fileModuleUID(out.Path),
				SourcePath: out.Path,
				EdgeKind:   EdgeKindImports,
				TargetName: m[1],
				Qualifier:  m[2],
				Line:       lineNum,
			})
		}
		if m := reRsImpl.FindStringSubmatch(clean); m != nil {
			endLine := findBraceBlockEnd(cleanLines, i)
			targetType := m[2]
			if m[1] != "" {
				traitName := m[1]
				if idx := strings.LastIndex(traitName, "::"); idx >= 0 {
					traitName = traitName[idx+2:]
				}
				out.RawRefs = append(out.RawRefs, extractedRawRef{
					SourceUID:  fileModuleUID(out.Path),
					SourcePath: out.Path,
					EdgeKind:   EdgeKindInherits,
					TargetName: traitName,
					Line:       lineNum,
				})
			}
			impls = append(impls, lexicalContainer{name: targetType, endLine: endLine})
			continue
		}
		if m := reRsType.FindStringSubmatch(clean); m != nil {
			kind := m[2]
			switch kind {
			case "trait":
				kind = "interface"
			case "enum":
				kind = "type"
			}
			name := m[3]
			endLine := findBraceBlockEnd(cleanLines, i)
			uid := uids.next(out.Path, kind, "", name)
			out.Nodes = append(out.Nodes, buildLexicalNode(out, uid, name, kind, "", m[1] != "", isTest, lineNum, endLine, rawLines, i))
			emitInheritsList(out, uid, m[4], lineNum)
			if m[2] == "trait" {
				impls = append(impls, lexicalContainer{name: name, endLine: endLine})
			}
			continue
		}
		if m := reRsFn.FindStringSubmatch(clean); m != nil {
			name := m[2]
			endLine := findBraceBlockEnd(cleanLines, i)
			recv := activeContainer(impls, lineNum)
			kind := "function"
			if recv != "" {
				kind = "method"
			}
			uid := uids.next(out.Path, kind, recv, name)
			node := buildLexicalNode(out, uid, name, kind, recv, m[1] != "", isTest, lineNum, endLine, rawLines, i)
			if strings.Contains(node.Signature, "#[test]") {
				node.IsTest = true
			}
			out.Nodes = append(out.Nodes, node)
		}
	}
	return inlineMods
}

func extractRuby(
	out *extractedFile,
	rawLines, cleanLines []string,
	uids *uidAllocator,
	isTest bool,
) {
	var containers []lexicalContainer
	for i, raw := range rawLines {
		lineNum := i + 1
		containers = popEndedContainers(containers, lineNum)
		clean := cleanLines[i]

		if m := reRbRequire.FindStringSubmatch(raw); m != nil {
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID:  fileModuleUID(out.Path),
				SourcePath: out.Path,
				EdgeKind:   EdgeKindImports,
				TargetName: m[1],
				Qualifier:  defaultLexicalImportAlias(m[1]),
				Line:       lineNum,
			})
			continue
		}
		if m := reRbClass.FindStringSubmatch(clean); m != nil {
			kind := m[1]
			name := m[2]
			endLine := findRubyBlockEnd(cleanLines, i)
			uid := uids.next(out.Path, kind, "", name)
			out.Nodes = append(out.Nodes, buildLexicalNode(out, uid, name, kind, "", true, isTest, lineNum, endLine, rawLines, i))
			emitInheritsList(out, uid, m[3], lineNum)
			containers = append(containers, lexicalContainer{name: name, endLine: endLine})
			continue
		}
		if m := reRbDef.FindStringSubmatch(clean); m != nil {
			name := m[1]
			endLine := findRubyBlockEnd(cleanLines, i)
			recv := activeContainer(containers, lineNum)
			kind := "function"
			if recv != "" {
				kind = "method"
			}
			uid := uids.next(out.Path, kind, recv, name)
			out.Nodes = append(out.Nodes, buildLexicalNode(out, uid, name, kind, recv, !strings.HasPrefix(name, "_"), isTest, lineNum, endLine, rawLines, i))
		}
	}
}

func extractGeneralBraceLang(
	out *extractedFile,
	rawLines, cleanLines []string,
	uids *uidAllocator,
	isTest bool,
) {
	var containers []lexicalContainer
	for i, raw := range rawLines {
		lineNum := i + 1
		containers = popEndedContainers(containers, lineNum)
		clean := cleanLines[i]

		if m := reCInclude.FindStringSubmatch(raw); m != nil {
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID:  fileModuleUID(out.Path),
				SourcePath: out.Path,
				EdgeKind:   EdgeKindImports,
				TargetName: m[1],
				Qualifier:  defaultLexicalImportAlias(m[1]),
				Line:       lineNum,
			})
			continue
		}
		if m := reGenImport.FindStringSubmatch(clean); m != nil {
			impPath := strings.TrimSpace(m[1])
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID:  fileModuleUID(out.Path),
				SourcePath: out.Path,
				EdgeKind:   EdgeKindImports,
				TargetName: impPath,
				Qualifier:  defaultLexicalImportAlias(impPath),
				Line:       lineNum,
			})
			continue
		}

		if m := reGenTypeDecl.FindStringSubmatch(clean); m != nil {
			kind := normalizeLexicalTypeKind(m[1])
			name := m[2]
			endLine := findBraceBlockEnd(cleanLines, i)
			exported := !strings.Contains(clean, "private ") && !strings.Contains(clean, "fileprivate ")
			uid := uids.next(out.Path, kind, "", name)
			out.Nodes = append(out.Nodes, buildLexicalNode(out, uid, name, kind, "", exported, isTest, lineNum, endLine, rawLines, i))
			emitInheritsList(out, uid, m[3], lineNum)
			emitInheritsList(out, uid, m[4], lineNum)
			containers = append(containers, lexicalContainer{name: name, endLine: endLine})
			continue
		}

		var fnName string
		if m := reGenKeywordFn.FindStringSubmatch(clean); m != nil {
			fnName = m[1]
		} else if m := reGenTypedFn.FindStringSubmatch(clean); m != nil {
			fnName = m[1]
		}
		if fnName != "" {
			if _, kw := lexicalKeywords[fnName]; !kw {
				recv := activeContainer(containers, lineNum)
				kind := "function"
				if recv != "" {
					kind = "method"
				}
				endLine := findBraceBlockEnd(cleanLines, i)
				exported := !strings.Contains(clean, "private ") && !strings.HasPrefix(fnName, "_")
				uid := uids.next(out.Path, kind, recv, fnName)
				out.Nodes = append(out.Nodes, buildLexicalNode(out, uid, fnName, kind, recv, exported, isTest, lineNum, endLine, rawLines, i))
			}
		}
	}
}

var (
	reCForOpen   = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])for\s*\($`)
	reCLocalDecl = regexp.MustCompile(
		`^\s*(?:(?:const|static|volatile|unsigned|signed|register|auto|extern|inline|restrict|_Atomic|struct|enum|union|short|long)\s+)*` +
			`([A-Za-z_][A-Za-z0-9_]*)(?:[\s*]+(?:(?:const|volatile|restrict|_Atomic)\b[\s*]*)*)` +
			`((?:[A-Za-z_][A-Za-z0-9_]*\s*(?:=|\[|,|$)|\([^)]*\*[^)]*\)\s*\().*)`,
	)
	cNonTypeKeywords = makeKeywordSet("return goto case else do sizeof typedef break continue default if while switch for")
)

func isCQualifier(tok string) bool {
	return tok == "const" || tok == "volatile" || tok == "restrict" || tok == "_Atomic"
}

func extractCDeclTokenIdent(raw string) string {
	s := strings.TrimSpace(raw)
	if eq := strings.IndexByte(s, '='); eq >= 0 {
		s = strings.TrimSpace(s[:eq])
	}
	if fp := strings.IndexByte(s, '('); fp >= 0 && strings.Contains(s[fp:], "*") {
		if br := strings.IndexByte(s, '['); br < 0 || fp < br {
			if end := strings.IndexByte(s[fp+1:], ')'); end >= 0 {
				s = s[fp+1 : fp+1+end]
			}
		}
	}
	if br := strings.IndexByte(s, '['); br >= 0 {
		s = s[:br]
	}
	ident := ""
	for _, tok := range strings.Fields(strings.ReplaceAll(s, "*", " ")) {
		if isCQualifier(tok) {
			continue
		}
		if ident != "" || !isIdentifier(tok) {
			return ""
		}
		ident = tok
	}
	return ident
}

func extractCLocalDeclNames(stmt string) []string {
	m := reCLocalDecl.FindStringSubmatch(stmt)
	if m == nil {
		return nil
	}
	if _, skip := cNonTypeKeywords[m[1]]; skip {
		return nil
	}
	var names []string
	for _, item := range splitTopLevelCommas(m[2]) {
		if name := extractCDeclTokenIdent(item); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func appendCFnPtrRefs(out *extractedFile, cleanLines []string, node extractedNode) {
	startIdx, endIdx := max(0, node.StartLine-1), min(len(cleanLines), node.EndLine)
	if startIdx >= endIdx {
		return
	}
	scopes := []map[string]bool{collectLexicalCParams(cleanLines[startIdx])}
	addNames := func(dst map[string]bool, names []string) map[string]bool {
		for _, n := range names {
			dst[n] = true
		}
		return dst
	}
	emit := func(raw string, line int, extra map[string]bool) {
		name := cFnPtrValueName(raw)
		if name == "" || extra[name] {
			return
		}
		for k := len(scopes) - 1; k >= 0; k-- {
			if scopes[k][name] {
				return
			}
		}
		out.RawRefs = append(out.RawRefs, extractedRawRef{
			SourceUID: node.UID, SourcePath: out.Path,
			EdgeKind: EdgeKindReferences, TargetName: name, Line: line,
		})
	}
	scanCalls := func(seg string, line int, extra map[string]bool) {
		for _, idx := range reCallSite.FindAllStringSubmatchIndex(seg, -1) {
			if isCallKeyword("c", seg[idx[4]:idx[5]]) {
				continue
			}
			if closeIdx := matchBalancedParen(seg, idx[1]-1); closeIdx > idx[1] {
				for _, arg := range splitTopLevelCommas(seg[idx[1]:closeIdx]) {
					emit(arg, line, extra)
				}
			}
		}
	}
	initDepth, initParen, codeParen := 0, 0, 0
	inForHeader, forSemiSeen := false, false
	var pendingFor map[string]bool
	addPendingFor := func(names []string) {
		if len(names) == 0 {
			return
		}
		if pendingFor == nil {
			pendingFor = make(map[string]bool, len(names))
		}
		addNames(pendingFor, names)
	}
	processStmt := func(seg string, line int, keepFor bool) {
		if !keepFor && pendingFor != nil {
			scanCalls(seg, line, pendingFor)
			pendingFor = nil
			return
		}
		addNames(scopes[len(scopes)-1], extractCLocalDeclNames(seg))
		scanCalls(seg, line, pendingFor)
	}
	for i := startIdx; i < endIdx; i++ {
		line, lineNum := cleanLines[i], i+1
		if i == startIdx {
			open := strings.IndexByte(line, '{')
			if open < 0 {
				continue
			}
			line = line[open+1:]
		}
		stmtStart, tokStart := 0, 0
		for j := 0; j < len(line); j++ {
			ch := line[j]
			if initDepth > 0 {
				switch ch {
				case '(', '[':
					initParen++
				case ')', ']':
					initParen = max(0, initParen-1)
				case ',', '{', '}':
					if ch == ',' && initParen > 0 {
						continue
					}
					emit(line[tokStart:j], lineNum, pendingFor)
					scanCalls(line[tokStart:j], lineNum, pendingFor)
					tokStart = j + 1
					if ch == '{' {
						initDepth++
					} else if ch == '}' && initDepth > 0 {
						if initDepth--; initDepth == 0 {
							stmtStart = j + 1
						}
					}
				}
				continue
			}
			switch ch {
			case '(':
				if codeParen == 0 && reCForOpen.MatchString(line[stmtStart:j+1]) {
					scanCalls(line[stmtStart:j], lineNum, pendingFor)
					inForHeader, forSemiSeen, stmtStart = true, false, j+1
				}
				codeParen++
			case '[':
				codeParen++
			case ')', ']':
				codeParen = max(0, codeParen-1)
				if ch == ')' && inForHeader && codeParen == 0 {
					scanCalls(line[stmtStart:j], lineNum, pendingFor)
					inForHeader, forSemiSeen, stmtStart = false, false, j+1
				}
			case ';':
				if inForHeader && codeParen == 1 {
					seg := line[stmtStart:j]
					if !forSemiSeen {
						addPendingFor(extractCLocalDeclNames(seg))
						forSemiSeen = true
					}
					scanCalls(seg, lineNum, pendingFor)
					stmtStart = j + 1
				} else if codeParen == 0 {
					processStmt(line[stmtStart:j], lineNum, false)
					stmtStart = j + 1
				}
			case '{':
				pre := line[stmtStart:j]
				if isCInitializerPrefix(pre) || inForHeader {
					if inForHeader {
						addPendingFor(extractCLocalDeclNames(pre))
					} else {
						addNames(scopes[len(scopes)-1], extractCLocalDeclNames(pre))
					}
					scanCalls(pre, lineNum, pendingFor)
					initDepth, initParen, tokStart = 1, 0, j+1
				} else {
					next := pendingFor
					if next == nil {
						next = make(map[string]bool)
					}
					pendingFor = nil
					scanCalls(pre, lineNum, next)
					scopes, stmtStart = append(scopes, next), j+1
				}
			case '}':
				if tail := strings.TrimSpace(line[stmtStart:j]); tail != "" {
					scanCalls(tail, lineNum, pendingFor)
				}
				pendingFor, stmtStart = nil, j+1
				if len(scopes) > 1 {
					scopes = scopes[:len(scopes)-1]
				}
			}
		}
		if initDepth > 0 {
			emit(line[tokStart:], lineNum, pendingFor)
			scanCalls(line[tokStart:], lineNum, pendingFor)
		} else if tail := strings.TrimSpace(line[stmtStart:]); tail != "" {
			if codeParen > 0 {
				if inForHeader && codeParen == 1 && !forSemiSeen {
					addPendingFor(extractCLocalDeclNames(tail))
				}
				scanCalls(tail, lineNum, pendingFor)
			} else {
				processStmt(tail, lineNum, true)
			}
		}
	}
}
