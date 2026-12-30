// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"path"
	"strings"
)

func moduleHasCompatibleLanguage(rctx resolveContext, mod, srcLang string) bool {
	langs, ok := rctx.indexedModules[mod]
	if !ok {
		return false
	}
	for dstLang := range langs {
		if languagesCompatible(srcLang, dstLang) {
			return true
		}
	}
	return false
}

func uniqueCompatibleModuleFromEntries(entries []indexedFileEntry, srcLang string) (string, bool) {
	var matched string
	for _, e := range entries {
		if !languagesCompatible(srcLang, e.Language) {
			continue
		}
		if matched == "" {
			matched = e.ModulePath
		} else if matched != e.ModulePath {
			return "", false
		}
	}
	return matched, matched != ""
}

func uniqueCompatibleModuleFromList(rctx resolveContext, mods []string, srcLang string) (matched string, count int) {
	for _, mod := range mods {
		if !moduleHasCompatibleLanguage(rctx, mod, srcLang) {
			continue
		}
		if matched == "" {
			matched = mod
			count = 1
		} else if matched != mod {
			count++
			return "", count
		}
	}
	return matched, count
}

func uniqueCompatibleFileFromEntries(entries []indexedFileEntry, srcLang string) (indexedFileEntry, bool) {
	var matched indexedFileEntry
	for _, e := range entries {
		if !languagesCompatible(srcLang, e.Language) {
			continue
		}
		if matched.Path == "" {
			matched = e
		} else if matched.Path != e.Path {
			return indexedFileEntry{}, false
		}
	}
	return matched, matched.Path != ""
}

func isRustDirModuleFile(relPath string) bool {
	base := path.Base(relPath)
	return base == "mod.rs" || base == "lib.rs" || base == "main.rs"
}

func isRustRelativeImport(impPath string) bool {
	s := strings.TrimSuffix(strings.TrimSpace(impPath), ";")
	return s == "super" || s == "self" || strings.HasPrefix(s, "super::") || strings.HasPrefix(s, "self::")
}

func resolveRustRelativeImport(meta fileResolveMeta, impPath string, rctx resolveContext) (string, string, bool) {
	s := strings.TrimSuffix(strings.TrimSpace(impPath), ";")
	rawParts := strings.Split(s, "::")
	baseDir := meta.ModulePath
	if baseDir == "" {
		baseDir = "."
	}
	superCount, i := 0, 0
	for ; i < len(rawParts); i++ {
		seg := strings.TrimSpace(rawParts[i])
		if seg == "self" {
			continue
		}
		if seg == "super" {
			superCount++
			continue
		}
		break
	}
	var rem []string
	for ; i < len(rawParts); i++ {
		seg := strings.TrimSpace(rawParts[i])
		if seg == "" || seg == "*" || strings.HasPrefix(seg, "{") {
			break
		}
		rem = append(rem, seg)
	}
	popDirs := func(dir string, n int) (string, bool) {
		for range n {
			if dir == "" || dir == "." {
				return "", false
			}
			dir = path.Dir(dir)
		}
		return dir, true
	}
	_, hasModRS := rctx.indexedFiles[path.Clean(path.Join(baseDir, "mod.rs"))]
	if !hasModRS && baseDir != "." && baseDir != "" {
		_, hasModRS = rctx.indexedFiles[baseDir+".rs"]
	}
	isModRSSubfile := superCount > 0 && !isRustDirModuleFile(meta.Path) && hasModRS
	tryBases := make([]string, 0, 2)
	if len(rem) > 0 && superCount > 0 && !isRustDirModuleFile(meta.Path) {
		if d, ok := popDirs(baseDir, superCount-1); ok {
			tryBases = append(tryBases, d)
		}
	}
	parentBase, parentOK := popDirs(baseDir, superCount)
	if parentOK && !isModRSSubfile {
		tryBases = append(tryBases, parentBase)
	}
	for _, b := range tryBases {
		for k := len(rem); k >= 1; k-- {
			candidate := path.Clean(path.Join(append([]string{b}, rem[:k]...)...))
			if entry, ok := uniqueCompatibleFileFromEntries(rctx.filesNoExt[candidate], meta.Language); ok {
				return entry.ModulePath, entry.Path, true
			}
			if moduleHasCompatibleLanguage(rctx, candidate, meta.Language) {
				return candidate, "", true
			}
		}
	}
	if isModRSSubfile {
		if len(rem) <= 1 {
			if d, ok := popDirs(baseDir, superCount-1); ok {
				if d != "." && d != "" {
					if _, hasMod := rctx.indexedFiles[path.Clean(path.Join(d, "mod.rs"))]; !hasMod {
						if entry, ok := rctx.indexedFiles[d+".rs"]; ok && languagesCompatible(meta.Language, entry.Language) {
							return entry.ModulePath, entry.Path, true
						}
					}
				}
				if moduleHasCompatibleLanguage(rctx, d, meta.Language) {
					return d, "", true
				}
			}
		}
		return "", "", false
	}
	if parentOK && moduleHasCompatibleLanguage(rctx, parentBase, meta.Language) {
		return parentBase, "", true
	}
	return "", "", false
}

func candidateMatchesAnyImport(meta fileResolveMeta, c candidateNode, impPaths []string, rctx resolveContext) bool {
	for _, impPath := range impPaths {
		if candidateMatchesImport(meta, c, impPath, rctx) {
			return true
		}
	}
	return false
}

func isJSTSLanguage(lang string) bool {
	return lang == "javascript" || lang == "typescript" || lang == astroLanguage
}

// isAstroPath reports whether p names an .astro component. Extensionless
// specifiers never resolve to .astro files (bundlers require the extension).
func isAstroPath(p string) bool {
	return strings.EqualFold(path.Ext(p), ".astro")
}

func withoutAstroEntries(entries []indexedFileEntry) []indexedFileEntry {
	out := make([]indexedFileEntry, 0, len(entries))
	for _, e := range entries {
		if !isAstroPath(e.Path) {
			out = append(out, e)
		}
	}
	return out
}

func esmExtensionCompatible(impExt, candExt string) bool {
	impExt, candExt = strings.ToLower(impExt), strings.ToLower(candExt)
	switch impExt {
	case ".js":
		return candExt == ".js" || candExt == ".ts" || candExt == ".tsx" || candExt == ".jsx"
	case ".jsx":
		return candExt == ".jsx" || candExt == ".tsx"
	case ".mjs", ".mts":
		return candExt == impExt || candExt == ".mts" || candExt == ".ts"
	case ".cjs", ".cts":
		return candExt == impExt || candExt == ".cts" || candExt == ".ts"
	case ".ts", ".tsx", ".astro":
		return candExt == impExt
	}
	return false
}

func matchRelativeJSTSModule(meta fileResolveMeta, impPath string, rctx resolveContext) (string, bool) {
	if files := resolveJSTSImportFiles(meta, impPath, rctx); len(files) > 0 {
		entries := make([]indexedFileEntry, 0, len(files))
		for _, p := range files {
			entries = append(entries, rctx.indexedFiles[p])
		}
		return uniqueCompatibleModuleFromEntries(entries, meta.Language)
	}
	resolved := path.Clean(path.Join(meta.ModulePath, impPath))
	if _, _, hasExt := stripJSTSSourceExt(resolved); !hasExt && moduleHasCompatibleLanguage(rctx, resolved, meta.Language) {
		return resolved, true
	}
	return "", false
}

func candidateMatchesRelativeJSTSImport(meta fileResolveMeta, c candidateNode, impPath string, rctx resolveContext) bool {
	resolved := path.Clean(path.Join(meta.ModulePath, impPath))
	if stem, impExt, hasExt := stripJSTSSourceExt(resolved); hasExt {
		if entry, ok := rctx.indexedFiles[resolved]; ok && languagesCompatible(meta.Language, entry.Language) {
			return c.Path == entry.Path
		}
		if c.Path == resolved {
			return true
		}
		candStem, candExt, candHasExt := stripJSTSSourceExt(c.Path)
		return candHasExt && candStem == stem && esmExtensionCompatible(impExt, candExt)
	}
	if isAstroPath(c.Path) {
		return false
	}
	noExt := strings.TrimSuffix(c.Path, path.Ext(c.Path))
	if !isExplicitJSTSDirImport(impPath) {
		if noExt == resolved {
			return true
		}
		for _, e := range withoutAstroEntries(rctx.filesNoExt[resolved]) {
			if languagesCompatible(meta.Language, e.Language) {
				return false
			}
		}
	}
	return noExt == path.Join(resolved, "index") || c.ModulePath == resolved
}

func candidateMatchesImport(meta fileResolveMeta, c candidateNode, impPath string, rctx resolveContext) bool {
	if !languagesCompatible(meta.Language, c.Language) {
		return false
	}
	if meta.Extractor == ExtractorGoAST {
		return goImportMatchesModule(impPath, c.ModulePath)
	}
	if meta.Language == "rust" && isRustRelativeImport(impPath) {
		targetMod, exactFile, ok := resolveRustRelativeImport(meta, impPath, rctx)
		if !ok {
			return false
		}
		if exactFile != "" {
			return (c.Path == exactFile && isRustNonRelativeVisible(meta, c)) || (c.Exported && c.ModulePath == strings.TrimSuffix(exactFile, path.Ext(exactFile)))
		}
		return c.ModulePath == targetMod && isRustNonRelativeVisible(meta, c)
	}
	if isJSTSLanguage(meta.Language) && strings.HasPrefix(impPath, ".") {
		if barrelFiles := resolveJSTSBarrelFiles(meta, impPath, rctx); len(barrelFiles) > 0 {
			if matchViaBarrelHop(meta, c, impPath, rctx) {
				return true
			}
			for _, bf := range barrelFiles {
				if barrelLocalExportMatches(c, bf, rctx) {
					return true
				}
			}
			return false
		}
		return candidateMatchesRelativeJSTSImport(meta, c, impPath, rctx)
	}

	if strings.HasPrefix(impPath, ".") {
		resolved := path.Clean(path.Join(meta.ModulePath, impPath))
		noExt := strings.TrimSuffix(c.Path, path.Ext(c.Path))
		if noExt == resolved || noExt == resolved+"/index" || c.ModulePath == resolved {
			return true
		}
	}

	if !isRustNonRelativeVisible(meta, c) {
		return false
	}
	normImp := normalizeLexicalImportPath(meta.Language, impPath)
	noExt := strings.TrimSuffix(c.Path, path.Ext(c.Path))
	if noExt == normImp || strings.HasSuffix(noExt, "/"+normImp) || c.ModulePath == normImp || strings.HasSuffix(c.ModulePath, "/"+normImp) {
		return true
	}
	if targetMod, ok := matchImportToModule(meta, impPath, rctx); ok && c.ModulePath == targetMod {
		if normImp == targetMod || strings.HasSuffix(targetMod, "/"+normImp) || strings.HasSuffix(normImp, "/"+targetMod) {
			return true
		}
	}
	return false
}

const maxBarrelHopDepth = 4

func resolveJSTSBarrelFiles(meta fileResolveMeta, impPath string, rctx resolveContext) []string {
	if len(rctx.barrelReexports) == 0 {
		return nil
	}
	var out []string
	for _, bf := range resolveJSTSImportFiles(meta, impPath, rctx) {
		if len(rctx.barrelReexports[bf]) > 0 {
			out = append(out, bf)
		}
	}
	return out
}

func barrelHasExplicitReexport(rows []barrelReexport, want string) bool {
	if want == "" {
		return false
	}
	for _, re := range rows {
		if re.exportedName == want {
			return true
		}
	}
	return false
}

func barrelLocalExportMatches(c candidateNode, bf string, rctx resolveContext) bool {
	if c.Path != bf || barrelHasExplicitReexport(rctx.barrelReexports[bf], barrelWantName(c)) {
		return false
	}
	if c.Exported {
		return true
	}
	if c.Kind == "method" && c.Name == "constructor" {
		return len(rctx.candidatesByName) == 0 || barrelHasLocalExport(rctx, bf, c.Receiver)
	}
	return false
}

func matchViaBarrelHop(meta fileResolveMeta, c candidateNode, impPath string, rctx resolveContext) bool {
	want := barrelWantName(c)
	for _, hop := range chaseBarrelTargets(meta, impPath, want, rctx) {
		if hop.symName == want && hopMatchesCandidate(hop, c, rctx) {
			return true
		}
	}
	return false
}

func resolveJSTSImportFiles(meta fileResolveMeta, impPath string, rctx resolveContext) []string {
	resolved := path.Clean(path.Join(meta.ModulePath, impPath))
	var out []string
	add := func(e indexedFileEntry) {
		if languagesCompatible(meta.Language, e.Language) {
			out = appendUniqueString(out, e.Path)
		}
	}
	if stem, impExt, hasExt := stripJSTSSourceExt(resolved); hasExt {
		if e, ok := rctx.indexedFiles[resolved]; ok {
			add(e)
			return out
		}
		for _, e := range rctx.filesNoExt[stem] {
			if esmExtensionCompatible(impExt, path.Ext(e.Path)) {
				add(e)
			}
		}
		return out
	}
	if !isExplicitJSTSDirImport(impPath) {
		for _, e := range withoutAstroEntries(rctx.filesNoExt[resolved]) {
			add(e)
		}
		if len(out) > 0 {
			return out
		}
	}
	for _, e := range withoutAstroEntries(rctx.filesNoExt[path.Join(resolved, "index")]) {
		add(e)
	}
	return out
}

func matchImportToModule(meta fileResolveMeta, impPath string, rctx resolveContext) (string, bool) {
	if meta.Extractor == ExtractorGoAST {
		if cached, ok := rctx.goImportCache[impPath]; ok {
			return cached, cached != ""
		}
		for _, suf := range pathSuffixes(impPath) {
			if suf == "." || suf == "" {
				continue
			}
			if moduleHasCompatibleLanguage(rctx, suf, "go") {
				if rctx.goImportCache != nil {
					rctx.goImportCache[impPath] = suf
				}
				return suf, true
			}
		}
		if rctx.goImportCache != nil {
			rctx.goImportCache[impPath] = ""
		}
		return "", false
	}

	if meta.Language == "rust" && isRustRelativeImport(impPath) {
		mod, _, ok := resolveRustRelativeImport(meta, impPath, rctx)
		return mod, ok
	}
	if isJSTSLanguage(meta.Language) && strings.HasPrefix(impPath, ".") {
		return matchRelativeJSTSModule(meta, impPath, rctx)
	}

	if strings.HasPrefix(impPath, ".") {
		resolved := path.Clean(path.Join(meta.ModulePath, impPath))
		if moduleHasCompatibleLanguage(rctx, resolved, meta.Language) {
			return resolved, true
		}
		if mod, ok := uniqueCompatibleModuleFromEntries(rctx.filesNoExt[resolved], meta.Language); ok {
			return mod, true
		}
		if mod, ok := uniqueCompatibleModuleFromEntries(rctx.filesNoExt[resolved+"/index"], meta.Language); ok {
			return mod, true
		}
		return "", false
	}

	normImp := normalizeLexicalImportPath(meta.Language, impPath)
	if normImp == "" {
		return "", false
	}
	cacheKey := lexImportCacheKey{Language: meta.Language, NormImp: normImp}
	if cached, ok := rctx.lexImportCache[cacheKey]; ok {
		return cached, cached != ""
	}
	if matched, ok := matchLexicalModule(meta.Language, normImp, rctx); ok {
		if rctx.lexImportCache != nil {
			rctx.lexImportCache[cacheKey] = matched
		}
		return matched, true
	}
	if rctx.lexImportCache != nil {
		rctx.lexImportCache[cacheKey] = ""
	}
	return "", false
}

func matchLexicalModule(srcLang, normImp string, rctx resolveContext) (string, bool) {
	if mod, count := uniqueCompatibleModuleFromList(rctx, rctx.modBySuffix[normImp], srcLang); count == 1 {
		return mod, true
	} else if count > 1 {
		return "", false
	}
	for _, suf := range pathSuffixes(normImp) {
		if suf == "." || suf == "" {
			continue
		}
		if moduleHasCompatibleLanguage(rctx, suf, srcLang) {
			return suf, true
		}
	}
	if mod, ok := uniqueCompatibleModuleFromEntries(rctx.fileModBySuffix[normImp], srcLang); ok {
		return mod, true
	}
	return "", false
}

func goImportMatchesModule(impPath, modPath string) bool {
	if modPath == "" || modPath == "." {
		return false
	}
	return impPath == modPath || strings.HasSuffix(impPath, "/"+modPath)
}

func normalizeLexicalImportPath(lang, impPath string) string {
	s := strings.TrimSpace(impPath)
	s = strings.TrimSuffix(s, ";")
	s = strings.TrimPrefix(s, "crate::")
	s = strings.TrimPrefix(s, "self::")
	s = strings.TrimPrefix(s, "super::")
	s = strings.NewReplacer("::", "/", "\\", "/").Replace(s)
	if isJSTSLanguage(lang) && strings.Contains(s, "/") {
		s, _, _ = stripJSTSSourceExt(s)
	}
	if !strings.Contains(s, "/") {
		s = strings.ReplaceAll(s, ".", "/")
	}
	return strings.Trim(s, "/")
}
