// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
)

type incrementalTxResult struct {
	affectedCount int
	nodesTotal    int
	edgesTotal    int
	counts        extractorCounts
}

func upsertWorktreeRowTx(
	ctx context.Context,
	tx *sql.Tx,
	id WorktreeIdentity,
	headSHA, indexedAt string,
) error {
	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO worktrees(worktree_id, common_dir, worktree_root, head_sha, indexed_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(worktree_id) DO UPDATE SET
		   common_dir = excluded.common_dir,
		   worktree_root = excluded.worktree_root,
		   head_sha = excluded.head_sha,
		   indexed_at = excluded.indexed_at`,
		id.WorktreeID, id.CommonDir, id.WorktreeRoot, headSHA, indexedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert worktree row: %w", err)
	}
	return nil
}

func (s *Store) applyParsedSingleTx(
	ctx context.Context,
	tx *sql.Tx,
	id WorktreeIdentity,
	headSHA, indexedAt string,
	cleanTree bool,
	deletedPaths []string,
	changed []discoveredFile,
	parsed []extractedFile,
	changedModules []string,
	counts extractorCounts,
	isColdOrFull bool,
	skippedPaths []string,
	goMods goModuleResolutionState,
) (incrementalTxResult, error) {
	if err := upsertWorktreeRowTx(ctx, tx, id, headSHA, indexedAt); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("upsert worktree row", err)
	}

	changedPaths := make([]string, len(changed))
	for i, f := range changed {
		changedPaths[i] = f.RelPath
	}
	removedOrChanged := make([]string, 0, len(deletedPaths)+len(changedPaths))
	removedOrChanged = append(removedOrChanged, deletedPaths...)
	removedOrChanged = append(removedOrChanged, changedPaths...)

	var affectedNamesSet map[string]struct{}
	var priorEdgeCallers map[string]struct{}
	if !isColdOrFull {
		var qErr error
		affectedNamesSet, qErr = queryNodeNamesForPaths(ctx, tx, id.WorktreeID, removedOrChanged)
		if qErr != nil {
			return incrementalTxResult{}, s.wrapDBErr("query prior node names", qErr)
		}
		priorEdgeCallers, qErr = queryEdgeCallerPathsTargetingPaths(ctx, tx, id.WorktreeID, removedOrChanged)
		if qErr != nil {
			return incrementalTxResult{}, s.wrapDBErr("query prior edge callers", qErr)
		}
		if err := deleteFilesByPaths(ctx, tx, id.WorktreeID, removedOrChanged); err != nil {
			return incrementalTxResult{}, s.wrapDBErr("delete stale files", err)
		}
		for _, f := range parsed {
			for _, n := range f.Nodes {
				affectedNamesSet[n.Name] = struct{}{}
			}
		}
	} else {
		affectedNamesSet = make(map[string]struct{})
		if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE worktree_id = ?`, id.WorktreeID); err != nil {
			return incrementalTxResult{}, s.wrapDBErr("clear worktree files for full rebuild", err)
		}
	}

	if err := insertParsedFilesTx(ctx, tx, id.WorktreeID, indexedAt, parsed); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("insert parsed files", err)
	}

	var affectedCallers []string
	var err error
	if isColdOrFull {
		affectedCallers = changedPaths
	} else {
		affectedCallers, err = findAffectedCallerPaths(
			ctx, tx, id.WorktreeID, changedPaths, deletedPaths, affectedNamesSet, changedModules,
		)
		if err != nil {
			return incrementalTxResult{}, s.wrapDBErr("find affected caller paths", err)
		}
		affectedCallers = mergeCallerPaths(affectedCallers, priorEdgeCallers, deletedPaths)
		if affectedCallers, err = mergeGoModuleAffectedCallersTx(ctx, tx, id.WorktreeID, affectedCallers, goMods.changed); err != nil {
			return incrementalTxResult{}, s.wrapDBErr("merge go module callers", err)
		}
	}

	if err := reResolveEdgesForPaths(ctx, tx, id.WorktreeID, affectedCallers, goMods.paths); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("re-resolve edges", err)
	}

	invalidatedSCIP := make([]string, 0, len(removedOrChanged)+len(affectedCallers))
	invalidatedSCIP = append(invalidatedSCIP, removedOrChanged...)
	invalidatedSCIP = append(invalidatedSCIP, affectedCallers...)
	if err := pruneSCIPCoveredFilesTx(ctx, tx, id.WorktreeID, invalidatedSCIP, isColdOrFull); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("prune scip covered files", err)
	}

	var res incrementalTxResult
	res.affectedCount = len(affectedCallers)
	res.counts = counts

	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM nodes WHERE worktree_id = ?`, id.WorktreeID).Scan(&res.nodesTotal); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("count nodes in tx", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges WHERE worktree_id = ?`, id.WorktreeID).Scan(&res.edgesTotal); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("count edges in tx", err)
	}

	if err := upsertWorktreeCleanFlagTx(ctx, tx, id.WorktreeID, cleanTree); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("upsert worktree clean flag", err)
	}
	if err := upsertWorktreeInProgressTx(ctx, tx, id.WorktreeID, false); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("clear worktree in-progress flag", err)
	}
	if err := upsertSkippedFilesTx(ctx, tx, id.WorktreeID, skippedPaths); err != nil {
		return incrementalTxResult{}, s.wrapDBErr("upsert skipped files", err)
	}
	return res, nil
}

func insertParsedFilesTx(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID, indexedAt string,
	parsed []extractedFile,
) error {
	if len(parsed) == 0 {
		return nil
	}

	fileStmt, nodeStmt, refStmt, rootStmt, err := prepareInsertStmts(ctx, tx)
	if err != nil {
		return err
	}
	defer func() {
		_ = rootStmt.Close()
		_ = refStmt.Close()
		_ = nodeStmt.Close()
		_ = fileStmt.Close()
	}()

	var worktreeRoot string
	err = tx.QueryRowContext(ctx, `SELECT worktree_root FROM worktrees WHERE worktree_id = ?`, worktreeID).Scan(&worktreeRoot)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("load worktree root: %w", err)
	}

	for _, f := range parsed {
		if insErr := insertOneParsedFile(ctx, fileStmt, nodeStmt, refStmt, rootStmt, worktreeID, worktreeRoot, indexedAt, f); insErr != nil {
			return insErr
		}
	}
	if err := insertAstroRegionsTx(ctx, tx, worktreeID, parsed); err != nil {
		return err
	}
	return insertRegionBlockersTx(ctx, tx, worktreeID, parsed)
}

func prepareInsertStmts(ctx context.Context, tx *sql.Tx) (fileStmt, nodeStmt, refStmt, rootStmt *sql.Stmt, err error) {
	fileStmt, err = tx.PrepareContext(ctx, `
		INSERT INTO files(worktree_id, path, content_hash, language, extractor, line_count, size_bytes, mtime_ns, indexed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("prepare insert file: %w", err)
	}
	nodeStmt, err = tx.PrepareContext(ctx, `
		INSERT INTO nodes(
			worktree_id, uid, path, name, qualified, kind, language, extractor,
			exported, is_test, start_line, end_line, signature, receiver, module_path, content_hash
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = fileStmt.Close()
		return nil, nil, nil, nil, fmt.Errorf("prepare insert node: %w", err)
	}
	refStmt, err = tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO raw_refs(
			worktree_id, source_uid, source_path, edge_kind, target_name, qualifier, line
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = nodeStmt.Close()
		_ = fileStmt.Close()
		return nil, nil, nil, nil, fmt.Errorf("prepare insert raw_ref: %w", err)
	}
	rootStmt, err = tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO symbol_roots(
			worktree_id, uid, path, root_category, root_kind, framework, detail
		) VALUES (?, ?, ?, 'language_entrypoints', 'go.main_function', '', 'func main()')
	`)
	if err != nil {
		_ = refStmt.Close()
		_ = nodeStmt.Close()
		_ = fileStmt.Close()
		return nil, nil, nil, nil, fmt.Errorf("prepare insert go main root: %w", err)
	}
	return fileStmt, nodeStmt, refStmt, rootStmt, nil
}

func isZeroArgMainSignature(sig string) bool {
	norm := strings.Join(strings.Fields(sig), " ")
	norm = strings.ReplaceAll(norm, "( )", "()")
	return norm == "func main()" || strings.HasSuffix(norm, " func main()")
}

func isGoPackageMainFile(worktreeRoot, relPath string) bool {
	if worktreeRoot == "" || relPath == "" {
		return false
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(worktreeRoot, filepath.FromSlash(relPath)), nil, parser.PackageClauseOnly)
	return err == nil && parsed != nil && parsed.Name != nil && parsed.Name.Name == "main"
}

func insertOneParsedFile(
	ctx context.Context,
	fileStmt, nodeStmt, refStmt, rootStmt *sql.Stmt,
	worktreeID, worktreeRoot, indexedAt string,
	f extractedFile,
) error {
	if _, err := fileStmt.ExecContext(
		ctx,
		worktreeID, f.Path, f.ContentHash, f.Language, f.Extractor,
		f.LineCount, f.SizeBytes, f.MtimeNS, indexedAt,
	); err != nil {
		return fmt.Errorf("insert file %q: %w", f.Path, err)
	}
	isNonTestGoFile := f.Language == "go" && !strings.HasSuffix(f.Path, "_test.go")
	for _, n := range f.Nodes {
		if _, err := nodeStmt.ExecContext(
			ctx,
			worktreeID, n.UID, n.Path, n.Name, n.Qualified, n.Kind, n.Language, n.Extractor,
			boolToInt(n.Exported), boolToInt(n.IsTest), n.StartLine, n.EndLine,
			n.Signature, n.Receiver, n.ModulePath, f.ContentHash,
		); err != nil {
			return fmt.Errorf("insert node %q: %w", n.UID, err)
		}
		if isNonTestGoFile && !n.IsTest && n.Kind == "function" && n.Name == "main" && n.Receiver == "" && isZeroArgMainSignature(n.Signature) && isGoPackageMainFile(worktreeRoot, f.Path) {
			if _, err := rootStmt.ExecContext(ctx, worktreeID, n.UID, n.Path); err != nil {
				return fmt.Errorf("insert go main root %q: %w", n.UID, err)
			}
		}
	}
	for _, r := range f.RawRefs {
		if _, err := refStmt.ExecContext(
			ctx,
			worktreeID, r.SourceUID, r.SourcePath, r.EdgeKind,
			r.TargetName, r.Qualifier, r.Line,
		); err != nil {
			return fmt.Errorf("insert raw_ref %q -> %q: %w", r.SourceUID, r.TargetName, err)
		}
	}
	return nil
}

func queryNodeNamesForPaths(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	paths []string,
) (map[string]struct{}, error) {
	names := make(map[string]struct{})
	for _, chunk := range chunkStrings(paths, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT DISTINCT name FROM nodes WHERE worktree_id = ? AND path IN (%s)`,
			worktreeID, chunk,
		)
		if err := scanStringsIntoSet(ctx, tx, query, args, names); err != nil {
			return nil, err
		}
	}
	return names, nil
}

func deleteFilesByPaths(ctx context.Context, tx *sql.Tx, worktreeID string, paths []string) error {
	for _, chunk := range chunkStrings(paths, sqlInChunkSize) {
		query, args := buildInQuery(
			`DELETE FROM files WHERE worktree_id = ? AND path IN (%s)`,
			worktreeID, chunk,
		)
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("delete files chunk: %w", err)
		}
	}
	return nil
}

func reResolveEdgesForPaths(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	callerPaths []string,
	goModulePaths map[string]string,
) error {
	if len(callerPaths) == 0 {
		return nil
	}

	baseRctx, err := loadBaseResolveContext(ctx, tx, worktreeID, goModulePaths)
	if err != nil {
		return err
	}

	edgeStmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO edges(
			worktree_id, source_uid, target_uid, edge_kind, source_path, line, resolution_method
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare insert edge: %w", err)
	}
	defer func() {
		_ = edgeStmt.Close()
	}()

	for _, batch := range chunkStrings(callerPaths, resolveBatchSize) {
		if err := reResolveBatch(ctx, tx, edgeStmt, worktreeID, batch, &baseRctx); err != nil {
			return err
		}
	}
	return nil
}

func reResolveBatch(
	ctx context.Context,
	tx *sql.Tx,
	edgeStmt *sql.Stmt,
	worktreeID string,
	batch []string,
	baseRctx *resolveContext,
) error {
	for _, chunk := range chunkStrings(batch, sqlInChunkSize) {
		for _, stmt := range []struct{ sql, op string }{
			{`DELETE FROM edges WHERE worktree_id = ? AND source_path IN (%s)`, "delete old edges chunk"},
			{`DELETE FROM file_exactness WHERE worktree_id = ? AND path IN (%s)`, "retract file_exactness chunk"},
		} {
			query, args := buildInQuery(stmt.sql, worktreeID, chunk)
			if _, err := tx.ExecContext(ctx, query, args...); err != nil {
				return fmt.Errorf("%s: %w", stmt.op, err)
			}
		}
	}

	fileMeta, err := loadFileResolveMeta(ctx, tx, worktreeID, batch)
	if err != nil {
		return err
	}
	refsByPath, targetNamesSet, err := loadRawRefsForPaths(ctx, tx, worktreeID, batch)
	if err != nil {
		return err
	}
	astroNodeRegions, err := attachAstroRegionsForBatch(ctx, tx, worktreeID, batch, fileMeta, refsByPath)
	if err != nil {
		return err
	}
	baseRctx.astroNodeRegions = astroNodeRegions
	reachableBarrels := collectReachableBarrelFiles(batch, fileMeta, refsByPath, *baseRctx)
	expandBarrelTargetNames(targetNamesSet, baseRctx.barrelReexports, reachableBarrels)
	candsByName, err := loadCandidatesForNames(ctx, tx, worktreeID, sortedMapKeys(targetNamesSet))
	if err != nil {
		return err
	}
	baseRctx.candidatesByName = candsByName

	for _, relPath := range batch {
		meta, ok := fileMeta[relPath]
		if !ok {
			continue
		}
		refs := refsByPath[relPath]
		if len(refs) == 0 {
			continue
		}
		for _, e := range resolveFileRawRefs(meta, refs, *baseRctx) {
			if _, err := edgeStmt.ExecContext(
				ctx,
				worktreeID, e.SourceUID, e.TargetUID, e.EdgeKind,
				e.SourcePath, e.Line, e.ResolutionMethod,
			); err != nil {
				return fmt.Errorf("insert edge %q -> %q: %w", e.SourceUID, e.TargetUID, err)
			}
		}
	}
	baseRctx.candidatesByName = nil
	baseRctx.astroNodeRegions = nil
	clear(baseRctx.barrelHopCache)
	return nil
}

func collectReachableBarrelFiles(
	batch []string,
	fileMeta map[string]fileResolveMeta,
	refsByPath map[string][]extractedRawRef,
	rctx resolveContext,
) map[string]struct{} {
	if len(rctx.barrelReexports) == 0 {
		return nil
	}
	reachable := make(map[string]struct{})
	var frontier []string
	enqueue := func(meta fileResolveMeta, impPath string) {
		if !strings.HasPrefix(impPath, ".") {
			return
		}
		for _, bf := range resolveJSTSImportFiles(meta, impPath, rctx) {
			if len(rctx.barrelReexports[bf]) == 0 {
				continue
			}
			if _, seen := reachable[bf]; !seen {
				reachable[bf] = struct{}{}
				frontier = append(frontier, bf)
			}
		}
	}
	for _, relPath := range batch {
		meta, ok := fileMeta[relPath]
		if !ok || !isJSTSLanguage(meta.Language) {
			continue
		}
		for _, ref := range refsByPath[relPath] {
			if ref.EdgeKind == EdgeKindImports {
				enqueue(meta, ref.TargetName)
			}
		}
	}
	for depth := 1; depth < maxBarrelHopDepth && len(frontier) > 0; depth++ {
		cur := frontier
		frontier = nil
		for _, bf := range cur {
			entry := rctx.indexedFiles[bf]
			bMeta := fileResolveMeta{Path: bf, Language: entry.Language, ModulePath: entry.ModulePath}
			for _, re := range rctx.barrelReexports[bf] {
				enqueue(bMeta, re.target)
			}
		}
	}
	return reachable
}

func expandBarrelTargetNames(names map[string]struct{}, reexports map[string][]barrelReexport, reachable map[string]struct{}) {
	if len(names) == 0 || len(reachable) == 0 {
		return
	}
	for range maxBarrelHopDepth {
		added := false
		for bf := range reachable {
			for _, re := range reexports[bf] {
				if re.exportedName == "*" || re.origName == "*" || re.origName == "default" || re.origName == re.exportedName {
					continue
				}
				if _, ok := names[re.exportedName]; ok {
					if _, exists := names[re.origName]; !exists {
						names[re.origName] = struct{}{}
						added = true
					}
				}
			}
		}
		if !added {
			break
		}
	}
}
