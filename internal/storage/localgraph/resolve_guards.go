// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"regexp"
	"strings"
)

func languagesCompatible(srcLang, dstLang string) bool {
	if srcLang == "" || dstLang == "" {
		return false
	}
	if srcLang == dstLang {
		return true
	}
	switch srcLang {
	case "javascript":
		return dstLang == "typescript"
	case "typescript":
		return dstLang == "javascript"
	case "java":
		return dstLang == "kotlin"
	case "kotlin":
		return dstLang == "java"
	case "c":
		return dstLang == "cpp"
	case "cpp":
		return dstLang == "c"
	case astroLanguage:
		// One-way: astro code imports TS/JS, but TS/JS never binds to astro
		// component nodes.
		return dstLang == "typescript" || dstLang == "javascript"
	default:
		return false
	}
}

func filterCandidatesByLanguage(cands []candidateNode, srcLang string) []candidateNode {
	if len(cands) == 0 {
		return nil
	}
	out := make([]candidateNode, 0, len(cands))
	for _, c := range cands {
		if languagesCompatible(srcLang, c.Language) {
			out = append(out, c)
		}
	}
	return out
}

func filterOutMethods(cands []candidateNode) []candidateNode {
	out := make([]candidateNode, 0, len(cands))
	for _, c := range cands {
		if c.Kind != "method" {
			out = append(out, c)
		}
	}
	return out
}

func isExplicitReceiverLanguage(lang string) bool {
	switch lang {
	case "go", "php", "python", "javascript", "typescript", "rust", astroLanguage:
		return true
	default:
		return false
	}
}

func isImplicitThisLanguage(lang string) bool {
	switch lang {
	case "java", "kotlin", "csharp", "cpp", "c", "swift", "ruby":
		return true
	default:
		return false
	}
}

func isStdlibQualifier(lang, qualifier string) bool {
	switch lang {
	case "cpp", "c":
		return qualifier == "std"
	case "java", "kotlin":
		switch qualifier {
		case "Assert", "Map", "List", "Set", "Math", "System",
			"Collections", "Arrays", "Objects", "Optional", "Stream",
			"String", "Integer", "Long", "Double", "Boolean",
			"Files", "Paths", "Collectors":
			return true
		}
	case "python":
		switch qualifier {
		case "dict", "list", "set", "str", "tuple",
			"int", "float", "bool", "bytes", "object", "builtins",
			"os", "sys", "re", "json", "math", "time", "logging",
			"typing", "functools", "itertools", "collections",
			"datetime", "pathlib", "subprocess", "urllib", "http",
			"asyncio", "unittest", "pytest", "io", "shutil",
			"tempfile", "hashlib", "uuid", "dataclasses", "enum":
			return true
		}
	case "javascript", "typescript", astroLanguage:
		switch qualifier {
		case "Object", "Array", "Math", "JSON", "Promise",
			"Number", "String", "Date", "Reflect", "console",
			"Map", "Set", "Symbol", "Error", "RegExp":
			return true
		}
	case "csharp":
		switch qualifier {
		case "Console", "Math", "Enumerable", "String", "Task",
			"File", "Path", "Directory", "Convert", "Guid", "DateTime", "Assert":
			return true
		}
	case "php":
		switch qualifier {
		case "PDO", "DateTime", "DateTimeImmutable", "Closure",
			"Exception", "RuntimeException", "InvalidArgumentException":
			return true
		}
	case "rust":
		switch qualifier {
		case "std", "core", "alloc", "Vec", "Option", "Result",
			"String", "HashMap", "HashSet", "BTreeMap", "BTreeSet",
			"Box", "Arc", "Rc":
			return true
		}
	}
	return false
}

func isPythonPropertyGetter(c candidateNode) bool {
	if c.Language != "python" || c.Signature == "" {
		return false
	}
	idx := strings.Index(c.Signature, "def ")
	if idx <= 0 {
		return false
	}
	for _, tok := range strings.Fields(c.Signature[:idx]) {
		if !strings.HasPrefix(tok, "@") {
			continue
		}
		dec := strings.TrimPrefix(tok, "@")
		if paren := strings.IndexByte(dec, '('); paren >= 0 {
			dec = dec[:paren]
		}
		switch dec {
		case "property", "builtins.property", "cached_property", "functools.cached_property":
			return true
		}
	}
	return false
}

// isRustStdlibMethodName reports whether name is a common Rust stdlib
// collection/option/result/string/iterator method. Such names on an
// unknown receiver carry no evidence about a user-defined struct method.
func isRustStdlibMethodName(name string) bool {
	switch name {
	case "is_empty", "len", "insert", "remove", "push", "pop", "get", "get_mut",
		"contains", "contains_key", "iter", "iter_mut", "into_iter", "collect",
		"clone", "clone_from", "unwrap", "unwrap_or", "unwrap_or_default",
		"unwrap_or_else", "expect", "map", "map_or", "map_err", "filter", "ok",
		"err", "as_str", "as_bytes", "as_ref", "as_mut", "as_slice", "to_string",
		"to_owned", "to_vec", "into", "clear", "extend", "append", "drain",
		"retain", "keys", "values", "into_keys", "into_values", "entry", "first",
		"last", "is_some", "is_none", "is_ok", "is_err", "and_then", "chars",
		"bytes", "lines", "trim", "trim_start", "trim_end", "split", "join",
		"replace", "starts_with", "ends_with", "sort", "sort_by", "reverse",
		"enumerate", "zip", "fold", "for_each", "find", "any", "all", "count",
		"sum", "min", "max", "next", "take", "capacity", "reserve", "push_str",
		"copied", "cloned", "flat_map", "filter_map", "flatten", "as_deref":
		return true
	}
	return false
}

// isPythonStdlibMethodName reports whether name is a common Python builtin,
// stdlib, or pathlib method. Such names on an unknown receiver carry no
// evidence about an unrelated user-defined class method.
func isPythonStdlibMethodName(name string) bool {
	switch name {
	case "join", "strip", "lstrip", "rstrip", "split", "rsplit", "splitlines",
		"format", "replace", "lower", "upper", "title", "capitalize",
		"startswith", "endswith", "find", "rfind", "index", "count",
		"encode", "decode", "get", "items", "keys", "values", "update",
		"pop", "setdefault", "clear", "copy", "append", "extend", "insert",
		"remove", "sort", "reverse", "add", "discard", "union", "intersection",
		"difference", "read", "readline", "readlines", "write", "writelines",
		"close", "flush", "seek", "tell", "exists", "is_file", "is_dir",
		"is_symlink", "mkdir", "rmdir", "unlink", "rename", "resolve",
		"relative_to", "read_text", "write_text", "read_bytes", "write_bytes",
		"iterdir", "glob", "rglob", "stat", "open", "with_suffix", "with_name",
		"match", "search", "sub", "findall", "group", "groups", "hexdigest",
		"digest", "isoformat", "strftime", "now", "total_seconds":
		return true
	}
	return false
}

// cFnPtrExcludedNames are C words that can never name a callback function.
var cFnPtrExcludedNames = makeKeywordSet(
	"NULL true false sizeof alignof typeof if else for while do switch case " +
		"return goto struct enum union typedef void char short int long float " +
		"double signed unsigned const volatile static extern register auto " +
		"inline restrict break continue default _Bool _Complex",
)

// isCFnPtrRefName reports whether name may name a C function used as a value.
func isCFnPtrRefName(name string) bool {
	if !isIdentifier(name) {
		return false
	}
	_, excluded := cFnPtrExcludedNames[name]
	return !excluded
}

// cFnPtrValueName extracts a bare callback name from a lexical value token
// such as `c_cb`, `&c_cb`, `(c_cb)`, or `.fn = c_cb`.
func cFnPtrValueName(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, "="); idx >= 0 {
		if idx > 0 && strings.ContainsAny(string(s[idx-1]), "=!<>&|^+-*/%") {
			return ""
		}
		s = strings.TrimSpace(s[idx+1:])
	}
	for {
		s = strings.TrimSpace(strings.TrimPrefix(s, "&"))
		if len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' {
			s = s[1 : len(s)-1]
			continue
		}
		break
	}
	if isCFnPtrRefName(s) {
		return s
	}
	return ""
}

// hasSingleAssign reports whether s contains a single assignment '=' operator
// (excluding '==', '!=', '<=', and '>=').
func hasSingleAssign(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '=' {
			continue
		}
		if i > 0 {
			switch s[i-1] {
			case '=', '!', '<', '>':
				continue
			}
		}
		if i+1 < len(s) && s[i+1] == '=' {
			i++
			continue
		}
		return true
	}
	return false
}

var (
	reCLocalDeclPrefix = regexp.MustCompile(`^\s*(?:for\s*\(\s*)?(?:(?:const|static|volatile|unsigned|signed|register|auto|struct|enum|union|short|long)\s+)*([A-Za-z_][A-Za-z0-9_]*)[\s*]+([A-Za-z_][A-Za-z0-9_]*\s*(?:=|;|\[|,).*)`)
	cNonTypeKeywords   = makeKeywordSet("return goto case else do sizeof typedef")
)

func extractCDeclTokenIdent(raw string) string {
	s := raw
	if eq := strings.IndexByte(s, '='); eq >= 0 {
		s = s[:eq]
	}
	if br := strings.IndexByte(s, '['); br >= 0 {
		s = s[:br]
	}
	s = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), "*"))
	if isIdentifier(s) {
		return s
	}
	return ""
}

func collectLexicalCLocals(cleanLines []string, startIdx, endIdx int) map[string]bool {
	locals := make(map[string]bool)
	sig := cleanLines[startIdx]
	if open := strings.IndexByte(sig, '('); open >= 0 {
		depth, closeIdx := 0, -1
		for j := open; j < len(sig); j++ {
			switch sig[j] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					closeIdx = j
				}
			}
			if closeIdx >= 0 {
				break
			}
		}
		if closeIdx > open+1 {
			for _, p := range splitTopLevelCommas(sig[open+1 : closeIdx]) {
				p = strings.TrimSpace(p)
				if p == "" || p == "void" || p == "..." {
					continue
				}
				if fp := strings.Index(p, "(*"); fp >= 0 {
					if end := strings.IndexByte(p[fp+2:], ')'); end >= 0 {
						name := strings.TrimSpace(strings.TrimLeft(p[fp+2:fp+2+end], "* "))
						if isIdentifier(name) {
							locals[name] = true
						}
					}
					continue
				}
				if br := strings.IndexByte(p, '['); br >= 0 {
					p = p[:br]
				}
				fields := strings.Fields(strings.ReplaceAll(p, "*", " "))
				if len(fields) >= 2 && isIdentifier(fields[len(fields)-1]) {
					locals[fields[len(fields)-1]] = true
				}
			}
		}
	}
	for i := startIdx + 1; i < endIdx; i++ {
		m := reCLocalDeclPrefix.FindStringSubmatch(cleanLines[i])
		if m == nil {
			continue
		}
		if _, skip := cNonTypeKeywords[m[1]]; skip {
			continue
		}
		tail := m[2]
		if semi := strings.IndexByte(tail, ';'); semi >= 0 {
			tail = tail[:semi]
		}
		for _, item := range splitTopLevelCommas(tail) {
			if name := extractCDeclTokenIdent(item); name != "" {
				locals[name] = true
			}
		}
	}
	return locals
}

// splitTopLevelCommas splits s on commas outside (), [], and {} groups.
func splitTopLevelCommas(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// appendCFnPtrRefs emits lexical REFERENCES for bare C function names used
// as call arguments or struct-initializer values inside one function body.
func appendCFnPtrRefs(out *extractedFile, cleanLines []string, node extractedNode) {
	startIdx, endIdx := max(0, node.StartLine-1), min(len(cleanLines), node.EndLine)
	if startIdx >= endIdx {
		return
	}
	locals := collectLexicalCLocals(cleanLines, startIdx, endIdx)
	emit := func(raw string, line int) {
		if name := cFnPtrValueName(raw); name != "" && !locals[name] {
			out.RawRefs = append(out.RawRefs, extractedRawRef{
				SourceUID: node.UID, SourcePath: out.Path,
				EdgeKind: EdgeKindReferences, TargetName: name, Line: line,
			})
		}
	}
	inInit := false
	for i := startIdx; i < endIdx; i++ {
		line := cleanLines[i]
		for _, idx := range reCallSite.FindAllStringSubmatchIndex(line, -1) {
			if isCallKeyword("c", line[idx[4]:idx[5]]) {
				continue
			}
			args, depth, found := "", 0, false
			for j := idx[1] - 1; j < len(line) && !found; j++ {
				switch line[j] {
				case '(':
					depth++
				case ')':
					depth--
					if depth == 0 {
						args, found = line[idx[1]:j], true
					}
				}
			}
			for _, arg := range splitTopLevelCommas(args) {
				emit(arg, i+1)
			}
		}
		initText := ""
		if inInit {
			initText = line
		} else if brace := strings.Index(line, "{"); brace >= 0 && hasSingleAssign(line[:brace]) {
			inInit, initText = true, line[brace+1:]
		}
		if inInit {
			if end := strings.Index(initText, "}"); end >= 0 {
				initText, inInit = initText[:end], false
			}
			for _, item := range splitTopLevelCommas(initText) {
				emit(item, i+1)
			}
		}
	}
}

// filterCandidatesForEdgeKind keeps candidates that can be the target of
// edgeKind. Astro component nodes are CALLS targets only for refs from astro
// files (rendering <Badge /> invokes the component).
func filterCandidatesForEdgeKind(cands []candidateNode, edgeKind, srcLang string) []candidateNode {
	if len(cands) == 0 {
		return nil
	}
	switch edgeKind {
	case EdgeKindCalls:
		out := make([]candidateNode, 0, len(cands))
		for _, c := range cands {
			isAstroComponent := c.Kind == astroComponentKind && srcLang == astroLanguage
			if c.Kind != "function" && c.Kind != "method" && c.Kind != "class" && !isAstroComponent {
				continue
			}
			// C has no classes or methods, so a C CALLS ref (including a
			// struct function-pointer field call) never targets a method.
			if srcLang == "c" && c.Kind == "method" {
				continue
			}
			if isPythonPropertyGetter(c) {
				continue
			}
			out = append(out, c)
		}
		return out
	case EdgeKindInherits:
		out := make([]candidateNode, 0, len(cands))
		for _, c := range cands {
			if c.Kind == "struct" || c.Kind == "interface" || c.Kind == "class" || c.Kind == "type" {
				out = append(out, c)
			}
		}
		return out
	default:
		return cands
	}
}
