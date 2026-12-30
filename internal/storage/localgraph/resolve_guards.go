// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"path"
	"slices"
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

func isCIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func collectLexicalCParams(sig string) map[string]bool {
	locals := make(map[string]bool)
	open := strings.IndexByte(sig, '(')
	closeIdx := -1
	if open >= 0 {
		closeIdx = matchBalancedParen(sig, open)
	}
	if closeIdx <= open+1 {
		return locals
	}
	for _, p := range splitTopLevelCommas(sig[open+1 : closeIdx]) {
		p = strings.TrimSpace(p)
		if p == "" || p == "void" || p == "..." {
			continue
		}
		if fp := strings.Index(p, "(*"); fp >= 0 {
			if end := strings.IndexByte(p[fp+2:], ')'); end >= 0 {
				if name := extractCDeclTokenIdent(p[fp+2 : fp+2+end]); name != "" {
					locals[name] = true
				}
			}
			continue
		}
		if br := strings.IndexByte(p, '['); br >= 0 {
			p = p[:br]
		}
		if fields := strings.Fields(strings.ReplaceAll(p, "*", " ")); len(fields) >= 2 {
			if last := fields[len(fields)-1]; isIdentifier(last) && !isCQualifier(last) {
				locals[last] = true
			}
		}
	}
	return locals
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

func lastSingleAssignIndex(s string) int {
	last := -1
	for i := 0; i < len(s); i++ {
		if s[i] != '=' {
			continue
		}
		if i > 0 && strings.ContainsAny(string(s[i-1]), "=!<>+-*/%&|^") {
			continue
		}
		if i+1 < len(s) && s[i+1] == '=' {
			i++
			continue
		}
		last = i
	}
	return last
}

// hasSingleAssign reports whether s contains a single assignment '=' operator
// (excluding comparisons and compound assignments).
func hasSingleAssign(s string) bool { return lastSingleAssignIndex(s) >= 0 }

func hasCControlHeader(s string) bool {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "else"); ok && (rest == "" || !isCIdentByte(rest[0])) {
		s = strings.TrimSpace(rest)
	}
	for _, kw := range []string{"for", "while", "if", "switch"} {
		if rest, ok := strings.CutPrefix(s, kw); ok && (rest == "" || !isCIdentByte(rest[0])) {
			return true
		}
	}
	return false
}

// isCInitializerPrefix reports whether pre (the text preceding '{') begins a
// C initializer list or compound literal rather than a control-flow block.
func isCInitializerPrefix(pre string) bool {
	trimmed := strings.TrimSpace(pre)
	eqIdx := lastSingleAssignIndex(trimmed)
	if eqIdx <= 0 || hasCControlHeader(trimmed) {
		return false
	}
	if lhs := strings.TrimSpace(trimmed[:eqIdx]); lhs == "" || hasCControlHeader(lhs) {
		return false
	}
	after := strings.TrimSpace(trimmed[eqIdx+1:])
	return after == "" || (after[0] == '(' && matchBalancedParen(after, 0) == len(after)-1)
}

// isRustInlineModPrefix reports whether pre (the text immediately before a
// Rust inline-module qualifier) permits a local inline-module call (bare
// `util::f()` or `self::util::f()`), rejecting external scoped paths such as
// `crate::util::f()`, `super::util::f()`, or `crate::sub::util::f()`.
func isRustInlineModPrefix(pre string) bool {
	pre = strings.TrimRight(pre, " \t")
	if !strings.HasSuffix(pre, "::") {
		return true
	}
	seg := strings.TrimRight(pre[:len(pre)-2], " \t")
	if !strings.HasSuffix(seg, "self") {
		return false
	}
	return len(seg) == 4 || (!isCIdentByte(seg[len(seg)-5]) && seg[len(seg)-5] != ':')
}

// sourceUIDHasReceiver reports whether sourceUID identifies a method on
// qualifier (format "<path>:method:<Receiver>.<name>" with optional "#N") or a
// Python method-nested closure ("<path>:function:<Class>.<method>.<inner>").
func sourceUIDHasReceiver(meta fileResolveMeta, sourceUID, qualifier string, qualCands []candidateNode) bool {
	if qualifier == "" {
		return false
	}
	if idx := strings.LastIndex(sourceUID, ":method:"); idx >= 0 {
		rest := sourceUID[idx+len(":method:"):]
		if hash := strings.IndexByte(rest, '#'); hash >= 0 {
			rest = rest[:hash]
		}
		dot := strings.LastIndexByte(rest, '.')
		if dot > 0 && rest[:dot] == qualifier {
			return true
		}
	}
	if meta.Language != "python" {
		return false
	}
	idx := strings.LastIndex(sourceUID, ":function:")
	if idx < 0 {
		return false
	}
	rest := sourceUID[idx+len(":function:"):]
	if hash := strings.IndexByte(rest, '#'); hash >= 0 {
		rest = rest[:hash]
	}
	prefix := qualifier + "."
	if !strings.HasPrefix(rest, prefix) || strings.IndexByte(rest[len(prefix):], '.') < 0 {
		return false
	}
	for _, c := range qualCands {
		if c.Path == meta.Path && c.Kind == "class" {
			return true
		}
	}
	return false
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
	case EdgeKindReferences:
		if srcLang != "c" {
			return cands
		}
		out := make([]candidateNode, 0, len(cands))
		for _, c := range cands {
			// C has no classes or methods, so a C bare-identifier REFERENCES
			// ref never targets a C++ class method.
			if c.Kind == "method" {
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

func isExplicitJSTSDirImport(imp string) bool {
	return imp == "." || imp == ".." || strings.HasSuffix(imp, "/") || strings.HasSuffix(imp, "/.") || strings.HasSuffix(imp, "/..")
}

func rustOwnedModuleDir(c candidateNode) string {
	if isRustDirModuleFile(c.Path) {
		return c.ModulePath
	}
	return strings.TrimSuffix(c.Path, path.Ext(c.Path))
}

func isRustNonRelativeVisible(meta fileResolveMeta, c candidateNode) bool {
	if meta.Language != "rust" || c.Exported || c.Path == meta.Path {
		return true
	}
	dir := rustOwnedModuleDir(c)
	return dir != "" && dir != "." && (strings.HasPrefix(meta.ModulePath, dir+"/") || (meta.ModulePath == dir && !isRustDirModuleFile(meta.Path)))
}

// rustPreferredModuleRoot picks a unique module root (foo.rs or foo/mod.rs)
// whose owned directory contains every other matched candidate.
func rustPreferredModuleRoot(matched []candidateNode) (candidateNode, bool) {
	hasExported := slices.ContainsFunc(matched, func(c candidateNode) bool { return c.Exported })
	var winner candidateNode
	found := false
	for _, p := range matched {
		if hasExported && !p.Exported {
			continue
		}
		ownedDir := rustOwnedModuleDir(p)
		if ownedDir == "" || ownedDir == "." {
			continue
		}
		dominatesAll := true
		for _, other := range matched {
			if other.UID == p.UID {
				continue
			}
			if other.Path == p.Path || (other.ModulePath != ownedDir && !strings.HasPrefix(other.ModulePath, ownedDir+"/")) {
				dominatesAll = false
				break
			}
		}
		if dominatesAll {
			if found {
				return candidateNode{}, false
			}
			winner = p
			found = true
		}
	}
	return winner, found
}
