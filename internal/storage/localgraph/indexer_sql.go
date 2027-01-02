// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"sort"
	"strings"
)

func loadFileResolveMeta(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	paths []string,
) (map[string]fileResolveMeta, error) {
	out := make(map[string]fileResolveMeta, len(paths))
	for _, chunk := range chunkStrings(paths, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT path, language, extractor FROM files WHERE worktree_id = ? AND path IN (%s)`,
			worktreeID, chunk,
		)
		if err := queryFileMetaChunk(ctx, tx, query, args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func queryFileMetaChunk(
	ctx context.Context,
	tx *sql.Tx,
	query string,
	args []any,
	out map[string]fileResolveMeta,
) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query file meta: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var relPath, language, extractor string
		if scanErr := rows.Scan(&relPath, &language, &extractor); scanErr != nil {
			return fmt.Errorf("scan file meta: %w", scanErr)
		}
		out[relPath] = fileResolveMeta{
			Path:       relPath,
			Language:   language,
			Extractor:  extractor,
			ModulePath: relativeModulePath(relPath),
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate file meta: %w", err)
	}
	return nil
}

func loadRawRefsForPaths(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	paths []string,
) (map[string][]extractedRawRef, map[string]struct{}, error) {
	byPath := make(map[string][]extractedRawRef, len(paths))
	targetNames := make(map[string]struct{})
	for _, chunk := range chunkStrings(paths, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT source_uid, source_path, edge_kind, target_name, qualifier, line
			 FROM raw_refs
			 WHERE worktree_id = ? AND source_path IN (%s)
			 ORDER BY source_path ASC, source_uid ASC, edge_kind ASC, target_name ASC, qualifier ASC, line ASC`,
			worktreeID, chunk,
		)
		if err := queryRawRefsChunk(ctx, tx, query, args, byPath, targetNames); err != nil {
			return nil, nil, err
		}
	}
	return byPath, targetNames, nil
}

func queryRawRefsChunk(
	ctx context.Context,
	tx *sql.Tx,
	query string,
	args []any,
	byPath map[string][]extractedRawRef,
	targetNames map[string]struct{},
) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query raw_refs: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var r extractedRawRef
		if scanErr := rows.Scan(
			&r.SourceUID, &r.SourcePath, &r.EdgeKind,
			&r.TargetName, &r.Qualifier, &r.Line,
		); scanErr != nil {
			return fmt.Errorf("scan raw_ref: %w", scanErr)
		}
		byPath[r.SourcePath] = append(byPath[r.SourcePath], r)
		if r.EdgeKind != EdgeKindImports {
			targetNames[r.TargetName] = struct{}{}
			if r.Qualifier != "" && strings.Contains(r.SourceUID, ":function:"+r.Qualifier+".") {
				targetNames[r.Qualifier] = struct{}{}
			}
			if _, recv, hasDot := splitImportReceiverQualifier(r); hasDot {
				targetNames[recv] = struct{}{}
			} else if r.TargetName == "constructor" && r.Qualifier != "" && r.Qualifier != "*" {
				targetNames[r.Qualifier] = struct{}{}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate raw_refs: %w", err)
	}
	return nil
}

func hasAnyJSTSLanguage(indexedModules map[string]map[string]struct{}) bool {
	for _, langs := range indexedModules {
		for lang := range langs {
			if isJSTSLanguage(lang) {
				return true
			}
		}
	}
	return false
}

func loadBaseResolveContext(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	goModulePaths map[string]string,
) (resolveContext, error) {
	rctx := resolveContext{
		indexedModules: make(map[string]map[string]struct{}),
		indexedFiles:   make(map[string]indexedFileEntry),
		goModulePaths:  goModulePaths,
	}
	if err := loadIndexedFilesAndModules(ctx, tx, worktreeID, rctx.indexedFiles, rctx.indexedModules); err != nil {
		return resolveContext{}, err
	}
	if hasAnyJSTSLanguage(rctx.indexedModules) {
		barrelReexports, err := loadBarrelReexports(ctx, tx, worktreeID)
		if err != nil {
			return resolveContext{}, err
		}
		rctx.barrelReexports = barrelReexports
	}
	initResolveIndexes(&rctx)
	return rctx, nil
}

func initResolveIndexes(rctx *resolveContext) {
	rctx.filesNoExt = make(map[string][]indexedFileEntry, len(rctx.indexedFiles))
	rctx.modBySuffix = make(map[string][]string, len(rctx.indexedModules)*2)
	rctx.fileModBySuffix = make(map[string][]indexedFileEntry, len(rctx.indexedFiles)*2)
	rctx.goImportCache = make(map[string]string, 256)
	rctx.lexImportCache = make(map[lexImportCacheKey]string, 256)
	rctx.barrelHopCache = make(map[string][]barrelHopTarget, 256)

	for mod := range rctx.indexedModules {
		if mod == "." || mod == "" {
			continue
		}
		for _, suf := range pathSuffixes(mod) {
			rctx.modBySuffix[suf] = appendUniqueString(rctx.modBySuffix[suf], mod)
		}
	}
	for relPath, entry := range rctx.indexedFiles {
		noExt := strings.TrimSuffix(relPath, path.Ext(relPath))
		rctx.filesNoExt[noExt] = append(rctx.filesNoExt[noExt], entry)
		for _, suf := range pathSuffixes(noExt) {
			rctx.fileModBySuffix[suf] = append(rctx.fileModBySuffix[suf], entry)
		}
	}
}

func pathSuffixes(p string) []string {
	if p == "" {
		return nil
	}
	out := []string{p}
	for i := 0; i < len(p); i++ {
		if p[i] == '/' && i+1 < len(p) {
			out = append(out, p[i+1:])
		}
	}
	return out
}

func loadBarrelReexports(ctx context.Context, tx *sql.Tx, worktreeID string) (map[string][]barrelReexport, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT source_path, target_name, qualifier FROM raw_refs
		 WHERE worktree_id = ? AND edge_kind = ? AND qualifier >= 'reexport:' AND qualifier < 'reexport;'
		 ORDER BY source_path ASC, line ASC`,
		worktreeID, EdgeKindImports,
	)
	if err != nil {
		return nil, fmt.Errorf("query barrel reexports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string][]barrelReexport)
	for rows.Next() {
		var srcPath, targetName, qualifier string
		if scanErr := rows.Scan(&srcPath, &targetName, &qualifier); scanErr != nil {
			return nil, fmt.Errorf("scan barrel reexport: %w", scanErr)
		}
		if re, ok := parseBarrelReexport(targetName, qualifier); ok {
			out[srcPath] = append(out[srcPath], re)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate barrel reexports: %w", err)
	}
	return out, nil
}

func parseBarrelReexport(target, qualifier string) (barrelReexport, bool) {
	spec, ok := strings.CutPrefix(qualifier, "reexport:")
	if !ok || target == "" || spec == "" {
		return barrelReexport{}, false
	}
	if spec == "*" {
		return barrelReexport{target: target, exportedName: "*", origName: "*"}, true
	}
	exp, orig, hasEq := strings.Cut(spec, "=")
	if !hasEq || exp == "" || orig == "" {
		return barrelReexport{}, false
	}
	return barrelReexport{target: target, exportedName: exp, origName: orig}, true
}

func loadCandidatesForNames(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	targetNames []string,
) (map[string][]candidateNode, error) {
	byName := make(map[string][]candidateNode, len(targetNames))
	for _, chunk := range chunkStrings(targetNames, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT uid, path, name, kind, language, exported, signature, receiver, module_path
			 FROM nodes
			 WHERE worktree_id = ? AND name IN (%s)
			 ORDER BY uid ASC`,
			worktreeID, chunk,
		)
		if err := queryCandidateNodesChunk(ctx, tx, query, args, byName); err != nil {
			return nil, err
		}
	}
	return byName, nil
}

func loadIndexedFilesAndModules(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	indexedFiles map[string]indexedFileEntry,
	indexedModules map[string]map[string]struct{},
) error {
	rows, err := tx.QueryContext(ctx, `SELECT path, language FROM files WHERE worktree_id = ?`, worktreeID)
	if err != nil {
		return fmt.Errorf("query indexed files: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var relPath, language string
		if scanErr := rows.Scan(&relPath, &language); scanErr != nil {
			return fmt.Errorf("scan indexed file: %w", scanErr)
		}
		mod := relativeModulePath(relPath)
		indexedFiles[relPath] = indexedFileEntry{
			Path:       relPath,
			ModulePath: mod,
			Language:   language,
		}
		langs := indexedModules[mod]
		if langs == nil {
			langs = make(map[string]struct{})
			indexedModules[mod] = langs
		}
		langs[language] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate indexed files: %w", err)
	}
	return nil
}

func queryCandidateNodesChunk(
	ctx context.Context,
	tx *sql.Tx,
	query string,
	args []any,
	byName map[string][]candidateNode,
) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query candidate nodes: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var c candidateNode
		var exp int
		if scanErr := rows.Scan(
			&c.UID, &c.Path, &c.Name, &c.Kind, &c.Language, &exp, &c.Signature, &c.Receiver, &c.ModulePath,
		); scanErr != nil {
			return fmt.Errorf("scan candidate node: %w", scanErr)
		}
		c.Exported = exp != 0
		byName[c.Name] = append(byName[c.Name], c)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate candidate nodes: %w", err)
	}
	return nil
}

func scanStringsIntoSet(
	ctx context.Context,
	tx *sql.Tx,
	query string,
	args []any,
	out map[string]struct{},
) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query string set: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var val string
		if scanErr := rows.Scan(&val); scanErr != nil {
			return fmt.Errorf("scan string set value: %w", scanErr)
		}
		out[val] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate string set: %w", err)
	}
	return nil
}

func chunkStrings(items []string, size int) [][]string {
	if len(items) == 0 {
		return nil
	}
	if size <= 0 {
		size = sqlInChunkSize
	}
	chunks := make([][]string, 0, (len(items)+size-1)/size)
	for start := 0; start < len(items); start += size {
		end := min(len(items), start+size)
		chunks = append(chunks, items[start:end])
	}
	return chunks
}

func buildInQuery(format, firstArg string, items []string) (string, []any) {
	placeholders := strings.Repeat("?,", len(items))
	placeholders = strings.TrimSuffix(placeholders, ",")
	args := make([]any, 0, 1+len(items))
	args = append(args, firstArg)
	for _, item := range items {
		args = append(args, item)
	}
	return fmt.Sprintf(format, placeholders), args
}

func buildTwoArgInQuery(format, firstArg, secondArg string, items []string) (string, []any) {
	placeholders := strings.Repeat("?,", len(items))
	placeholders = strings.TrimSuffix(placeholders, ",")
	args := make([]any, 0, 2+len(items))
	args = append(args, firstArg, secondArg)
	for _, item := range items {
		args = append(args, item)
	}
	return fmt.Sprintf(format, placeholders), args
}

func queryEdgeCallerPathsTargetingPaths(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	targetPaths []string,
) (map[string]struct{}, error) {
	callers := make(map[string]struct{})
	for _, chunk := range chunkStrings(targetPaths, sqlInChunkSize) {
		query, args := buildTwoArgInQuery(
			`SELECT DISTINCT source_path
			 FROM edges
			 WHERE worktree_id = ?
			   AND target_uid IN (
			     SELECT uid FROM nodes WHERE worktree_id = ? AND path IN (%s)
			   )`,
			worktreeID, worktreeID, chunk,
		)
		if err := scanStringsIntoSet(ctx, tx, query, args, callers); err != nil {
			return nil, fmt.Errorf("query edge callers targeting paths: %w", err)
		}
	}
	return callers, nil
}

func mergeCallerPaths(base []string, extra map[string]struct{}, excluded []string) []string {
	if len(extra) == 0 {
		return base
	}
	drop := make(map[string]struct{}, len(excluded))
	for _, p := range excluded {
		drop[p] = struct{}{}
	}
	merged := make(map[string]struct{}, len(base)+len(extra))
	for _, p := range base {
		merged[p] = struct{}{}
	}
	for p := range extra {
		if _, skip := drop[p]; skip {
			continue
		}
		merged[p] = struct{}{}
	}
	return sortedMapKeys(merged)
}

func sortedMapKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func findAffectedCallerPaths(ctx context.Context, tx *sql.Tx, worktreeID string, changedPaths, deletedPaths []string, affectedNamesSet map[string]struct{}, changedModules []string) ([]string, error) {
	callerSet := make(map[string]struct{}, len(changedPaths))
	hasJSTS := false
	for _, p := range changedPaths {
		callerSet[p] = struct{}{}
		if _, _, ok := stripJSTSSourceExt(p); ok {
			hasJSTS = true
		}
	}
	for _, p := range deletedPaths {
		if _, _, ok := stripJSTSSourceExt(p); ok {
			hasJSTS = true
		}
	}
	for _, chunk := range chunkStrings(sortedMapKeys(affectedNamesSet), sqlInChunkSize) {
		query, args := buildInQuery(`SELECT DISTINCT source_path FROM raw_refs WHERE worktree_id = ? AND target_name IN (%s)`, worktreeID, chunk)
		if err := scanStringsIntoSet(ctx, tx, query, args, callerSet); err != nil {
			return nil, err
		}
	}
	if len(changedModules) > 0 || hasJSTS {
		if err := expandImportAffectedCallers(ctx, tx, worktreeID, changedPaths, deletedPaths, changedModules, callerSet); err != nil {
			return nil, err
		}
	}
	return sortedMapKeys(callerSet), nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
