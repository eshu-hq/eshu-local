// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"bytes"
	"go/ast"
	"go/printer"
	"go/token"
	"path"
	"strings"
)

func unwrapGoIndexExpr(expr ast.Expr) ast.Expr {
	switch e := expr.(type) {
	case *ast.IndexExpr:
		return e.X
	case *ast.IndexListExpr:
		return e.X
	default:
		return expr
	}
}

func goTypeBaseName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		if _, builtin := goBuiltins[t.Name]; builtin {
			return ""
		}
		return t.Name
	case *ast.StarExpr:
		return goTypeBaseName(t.X)
	case *ast.SelectorExpr:
		if t.Sel != nil {
			return t.Sel.Name
		}
		return ""
	case *ast.IndexExpr:
		return goTypeBaseName(t.X)
	case *ast.IndexListExpr:
		return goTypeBaseName(t.X)
	default:
		return ""
	}
}

func defaultGoImportAlias(importPath string) string {
	base := path.Base(importPath)
	if len(base) >= 2 && base[0] == 'v' && isAllDigits(base[1:]) {
		parent := path.Base(path.Dir(importPath))
		if parent != "." && parent != "/" && parent != "" {
			base = parent
		}
	}
	if idx := strings.LastIndexAny(base, "-."); idx >= 0 && idx+1 < len(base) {
		return base[idx+1:]
	}
	return base
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func formatGoFuncSignature(fset *token.FileSet, d *ast.FuncDecl) string {
	stub := &ast.FuncDecl{
		Recv: d.Recv,
		Name: d.Name,
		Type: d.Type,
	}
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, stub); err != nil {
		return "func " + d.Name.Name
	}
	sig := strings.Join(strings.Fields(buf.String()), " ")
	if dec := extractGoCommentDecorators(d.Doc); dec != "" {
		return dec + " " + sig
	}
	return sig
}

func formatGoTypeSignature(d *ast.GenDecl, ts *ast.TypeSpec) string {
	kind := "type"
	switch ts.Type.(type) {
	case *ast.StructType:
		kind = "struct"
	case *ast.InterfaceType:
		kind = "interface"
	}
	sig := "type " + ts.Name.Name + " " + kind
	doc := ts.Doc
	if doc == nil {
		doc = d.Doc
	}
	if dec := extractGoCommentDecorators(doc); dec != "" {
		return dec + " " + sig
	}
	return sig
}

func extractGoCommentDecorators(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	var parts []string
	for _, c := range doc.List {
		text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		if strings.HasPrefix(text, "@") || strings.HasPrefix(text, "go:") {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " ")
}

func resolveGoModuleImport(impPath string, rctx resolveContext) (string, bool) {
	if len(rctx.goModulePaths) == 0 || impPath == "" {
		return "", false
	}
	bestDir := ""
	bestLen := -1
	ambiguous := false
	for relDir, modPath := range rctx.goModulePaths {
		if modPath == "" {
			continue
		}
		var targetDir string
		switch {
		case impPath == modPath:
			targetDir = relDir
		case strings.HasPrefix(impPath, modPath+"/"):
			sub := strings.TrimPrefix(impPath, modPath+"/")
			if relDir == "." || relDir == "" {
				targetDir = path.Clean(sub)
			} else {
				targetDir = path.Clean(path.Join(relDir, sub))
			}
		default:
			continue
		}
		if len(modPath) > bestLen {
			bestLen = len(modPath)
			bestDir = targetDir
			ambiguous = false
		} else if len(modPath) == bestLen && targetDir != bestDir {
			ambiguous = true
		}
	}
	if bestLen < 0 || ambiguous {
		return "", false
	}
	return bestDir, true
}

func goImportMatchesModuleWithContext(impPath, modPath string, rctx resolveContext) bool {
	if targetDir, ok := resolveGoModuleImport(impPath, rctx); ok {
		return modPath == targetDir
	}
	return goImportMatchesModule(impPath, modPath)
}

func matchGoImportToModule(impPath string, rctx resolveContext) (string, bool) {
	if cached, ok := rctx.goImportCache[impPath]; ok {
		return cached, cached != ""
	}
	if modDir, ok := resolveGoModuleImport(impPath, rctx); ok && moduleHasCompatibleLanguage(rctx, modDir, "go") {
		if rctx.goImportCache != nil {
			rctx.goImportCache[impPath] = modDir
		}
		return modDir, true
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
