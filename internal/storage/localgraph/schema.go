// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultBusyTimeoutMS = 5000

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS worktrees (
		worktree_id   TEXT PRIMARY KEY,
		common_dir    TEXT NOT NULL,
		worktree_root TEXT NOT NULL,
		head_sha      TEXT NOT NULL DEFAULT '',
		indexed_at    TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS files (
		worktree_id  TEXT NOT NULL,
		path         TEXT NOT NULL,
		content_hash TEXT NOT NULL,
		language     TEXT NOT NULL,
		extractor    TEXT NOT NULL,
		line_count   INTEGER NOT NULL DEFAULT 0,
		size_bytes   INTEGER NOT NULL DEFAULT 0,
		mtime_ns     INTEGER NOT NULL DEFAULT 0,
		indexed_at   TEXT NOT NULL,
		PRIMARY KEY (worktree_id, path),
		FOREIGN KEY (worktree_id) REFERENCES worktrees(worktree_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS nodes (
		worktree_id   TEXT NOT NULL,
		uid           TEXT NOT NULL,
		path          TEXT NOT NULL,
		name          TEXT NOT NULL,
		qualified     TEXT NOT NULL,
		kind          TEXT NOT NULL,
		language      TEXT NOT NULL,
		extractor     TEXT NOT NULL,
		exported      INTEGER NOT NULL DEFAULT 0,
		is_test       INTEGER NOT NULL DEFAULT 0,
		start_line    INTEGER NOT NULL,
		end_line      INTEGER NOT NULL,
		signature     TEXT NOT NULL DEFAULT '',
		receiver      TEXT NOT NULL DEFAULT '',
		module_path   TEXT NOT NULL DEFAULT '',
		content_hash  TEXT NOT NULL,
		PRIMARY KEY (worktree_id, uid),
		FOREIGN KEY (worktree_id, path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS edges (
		worktree_id       TEXT NOT NULL,
		source_uid        TEXT NOT NULL,
		target_uid        TEXT NOT NULL,
		edge_kind         TEXT NOT NULL,
		source_path       TEXT NOT NULL,
		line              INTEGER NOT NULL DEFAULT 0,
		resolution_method TEXT NOT NULL,
		PRIMARY KEY (worktree_id, source_uid, target_uid, edge_kind, line),
		FOREIGN KEY (worktree_id, source_path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS raw_refs (
		worktree_id  TEXT NOT NULL,
		source_uid   TEXT NOT NULL,
		source_path  TEXT NOT NULL,
		edge_kind    TEXT NOT NULL,
		target_name  TEXT NOT NULL,
		qualifier    TEXT NOT NULL DEFAULT '',
		line         INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (worktree_id, source_uid, edge_kind, target_name, qualifier, line),
		FOREIGN KEY (worktree_id, source_path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_files_hash ON files(worktree_id, content_hash)`,
	`CREATE INDEX IF NOT EXISTS idx_nodes_path_lines ON nodes(worktree_id, path, start_line, end_line)`,
	`CREATE INDEX IF NOT EXISTS idx_nodes_name ON nodes(worktree_id, name)`,
	`CREATE INDEX IF NOT EXISTS idx_nodes_kind_exported ON nodes(worktree_id, kind, exported, is_test)`,
	`CREATE INDEX IF NOT EXISTS idx_nodes_module ON nodes(worktree_id, module_path)`,
	`CREATE INDEX IF NOT EXISTS idx_edges_target ON edges(worktree_id, edge_kind, target_uid, source_uid)`,
	`CREATE INDEX IF NOT EXISTS idx_edges_source ON edges(worktree_id, edge_kind, source_uid, target_uid)`,
	`CREATE INDEX IF NOT EXISTS idx_edges_source_path ON edges(worktree_id, source_path)`,
	`CREATE INDEX IF NOT EXISTS idx_raw_refs_target ON raw_refs(worktree_id, target_name)`,
	`CREATE INDEX IF NOT EXISTS idx_raw_refs_source_path ON raw_refs(worktree_id, source_path)`,
	`CREATE TABLE IF NOT EXISTS file_exactness (
		worktree_id     TEXT NOT NULL,
		path            TEXT NOT NULL,
		coverage_method TEXT NOT NULL,
		content_hash    TEXT NOT NULL,
		analyzed_at     TEXT NOT NULL,
		PRIMARY KEY (worktree_id, path),
		FOREIGN KEY (worktree_id, path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS exactness_blockers (
		worktree_id  TEXT NOT NULL,
		path         TEXT NOT NULL,
		blocker_kind TEXT NOT NULL,
		line         INTEGER NOT NULL DEFAULT 0,
		detail       TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (worktree_id, path, blocker_kind, line, detail),
		FOREIGN KEY (worktree_id, path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS symbol_roots (
		worktree_id   TEXT NOT NULL,
		uid           TEXT NOT NULL,
		path          TEXT NOT NULL,
		root_category TEXT NOT NULL,
		root_kind     TEXT NOT NULL,
		framework     TEXT NOT NULL DEFAULT '',
		detail        TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (worktree_id, uid, root_category, root_kind),
		FOREIGN KEY (worktree_id, path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_raw_refs_kind ON raw_refs(worktree_id, edge_kind)`,
	`CREATE INDEX IF NOT EXISTS idx_file_exactness_method ON file_exactness(worktree_id, coverage_method, path)`,
	`CREATE INDEX IF NOT EXISTS idx_exactness_blockers_path ON exactness_blockers(worktree_id, path, blocker_kind)`,
	`CREATE INDEX IF NOT EXISTS idx_symbol_roots_uid ON symbol_roots(worktree_id, uid)`,
	`CREATE INDEX IF NOT EXISTS idx_symbol_roots_path ON symbol_roots(worktree_id, path)`,
	`CREATE TABLE IF NOT EXISTS astro_node_regions (
		worktree_id TEXT NOT NULL,
		path        TEXT NOT NULL,
		uid         TEXT NOT NULL,
		region      TEXT NOT NULL,
		PRIMARY KEY (worktree_id, uid),
		FOREIGN KEY (worktree_id, path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS astro_ref_regions (
		worktree_id TEXT NOT NULL,
		source_path TEXT NOT NULL,
		source_uid  TEXT NOT NULL,
		edge_kind   TEXT NOT NULL,
		target_name TEXT NOT NULL,
		qualifier   TEXT NOT NULL DEFAULT '',
		line        INTEGER NOT NULL DEFAULT 0,
		region      TEXT NOT NULL,
		PRIMARY KEY (worktree_id, source_uid, edge_kind, target_name, qualifier, line, region),
		FOREIGN KEY (worktree_id, source_path) REFERENCES files(worktree_id, path) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_astro_node_regions_path ON astro_node_regions(worktree_id, path)`,
	`CREATE INDEX IF NOT EXISTS idx_astro_ref_regions_path ON astro_ref_regions(worktree_id, source_path)`,
}

func buildSQLiteDSN(dbPath string, busyTimeoutMS int, readOnly bool) string {
	if busyTimeoutMS <= 0 {
		busyTimeoutMS = defaultBusyTimeoutMS
	}

	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		absPath = filepath.Clean(dbPath)
	}
	slashed := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}

	uri := url.URL{
		Scheme: "file",
		Path:   slashed,
	}

	var params []string
	if readOnly {
		params = append(params, "mode=ro")
	}
	params = append(params,
		fmt.Sprintf("_pragma=busy_timeout(%d)", busyTimeoutMS),
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=foreign_keys(ON)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=cache_size(-32768)",
	)
	if !readOnly {
		params = append(params, "_txlock=immediate")
	}
	uri.RawQuery = strings.Join(params, "&")
	return uri.String()
}

func inspectSchemaState(ctx context.Context, db *sql.DB) (userVersion int, tableCount int, err error) {
	if err = db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVersion); err != nil {
		return 0, 0, fmt.Errorf("read user_version: %w", err)
	}
	if err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`,
	).Scan(&tableCount); err != nil {
		return 0, 0, fmt.Errorf("count tables: %w", err)
	}
	return userVersion, tableCount, nil
}

func initializeSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema init tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	for _, stmt := range schemaStatements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("exec schema statement: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return fmt.Errorf("set user_version: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES ('schema_version', ?), ('initialized_at', ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		strconv.Itoa(SchemaVersion),
		now,
	); err != nil {
		return fmt.Errorf("upsert schema meta: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema init tx: %w", err)
	}
	return nil
}

type astroRefKey struct {
	sourcePath string
	sourceUID  string
	edgeKind   string
	targetName string
	qualifier  string
	line       int
}

func insertAstroRegionsTx(ctx context.Context, tx *sql.Tx, worktreeID string, parsed []extractedFile) error {
	hasAstro := false
	for _, f := range parsed {
		if f.Language == astroLanguage {
			hasAstro = true
			break
		}
	}
	if !hasAstro {
		return nil
	}
	nodeStmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO astro_node_regions(worktree_id, path, uid, region)
		VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare insert astro_node_regions: %w", err)
	}
	defer func() { _ = nodeStmt.Close() }()

	refStmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO astro_ref_regions(
			worktree_id, source_path, source_uid, edge_kind, target_name, qualifier, line, region
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare insert astro_ref_regions: %w", err)
	}
	defer func() { _ = refStmt.Close() }()

	for _, f := range parsed {
		if f.Language != astroLanguage {
			continue
		}
		for _, n := range f.Nodes {
			if n.Region == "" {
				continue
			}
			if _, err := nodeStmt.ExecContext(ctx, worktreeID, f.Path, n.UID, n.Region); err != nil {
				return fmt.Errorf("insert astro_node_regions %q: %w", n.UID, err)
			}
		}
		for _, r := range f.RawRefs {
			if r.Region == "" {
				continue
			}
			if _, err := refStmt.ExecContext(ctx, worktreeID, r.SourcePath, r.SourceUID, r.EdgeKind, r.TargetName, r.Qualifier, r.Line, r.Region); err != nil {
				return fmt.Errorf("insert astro_ref_regions %q -> %q: %w", r.SourceUID, r.TargetName, err)
			}
		}
	}
	return nil
}

func attachAstroRegionsForBatch(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	batch []string,
	fileMeta map[string]fileResolveMeta,
	refsByPath map[string][]extractedRawRef,
) (map[string]string, error) {
	var astroPaths []string
	for _, p := range batch {
		if fileMeta[p].Language == astroLanguage {
			astroPaths = append(astroPaths, p)
		}
	}
	if len(astroPaths) == 0 {
		return nil, nil
	}

	nodeRegions := make(map[string]string)
	for _, chunk := range chunkStrings(astroPaths, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT uid, region FROM astro_node_regions WHERE worktree_id = ? AND path IN (%s)`,
			worktreeID, chunk,
		)
		if err := queryAstroNodeRegionsChunk(ctx, tx, query, args, nodeRegions); err != nil {
			return nil, err
		}
	}

	refRegions := make(map[astroRefKey][]string)
	for _, chunk := range chunkStrings(astroPaths, sqlInChunkSize) {
		query, args := buildInQuery(
			`SELECT source_path, source_uid, edge_kind, target_name, qualifier, line, region
			 FROM astro_ref_regions
			 WHERE worktree_id = ? AND source_path IN (%s)
			 ORDER BY source_path ASC, source_uid ASC, edge_kind ASC, target_name ASC, qualifier ASC, line ASC, region ASC`,
			worktreeID, chunk,
		)
		if err := queryAstroRefRegionsChunk(ctx, tx, query, args, refRegions); err != nil {
			return nil, err
		}
	}

	for _, p := range astroPaths {
		refs := refsByPath[p]
		if len(refs) == 0 {
			continue
		}
		expanded := make([]extractedRawRef, 0, len(refs))
		for _, r := range refs {
			key := astroRefKey{
				sourcePath: r.SourcePath,
				sourceUID:  r.SourceUID,
				edgeKind:   r.EdgeKind,
				targetName: r.TargetName,
				qualifier:  r.Qualifier,
				line:       r.Line,
			}
			regions := refRegions[key]
			if len(regions) == 0 {
				expanded = append(expanded, r)
				continue
			}
			for _, reg := range regions {
				cp := r
				cp.Region = reg
				expanded = append(expanded, cp)
			}
		}
		refsByPath[p] = expanded
	}
	return nodeRegions, nil
}

func queryAstroNodeRegionsChunk(ctx context.Context, tx *sql.Tx, query string, args []any, out map[string]string) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query astro_node_regions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var uid, region string
		if scanErr := rows.Scan(&uid, &region); scanErr != nil {
			return fmt.Errorf("scan astro_node_regions: %w", scanErr)
		}
		out[uid] = region
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate astro_node_regions: %w", err)
	}
	return nil
}

func queryAstroRefRegionsChunk(ctx context.Context, tx *sql.Tx, query string, args []any, out map[astroRefKey][]string) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query astro_ref_regions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k astroRefKey
		var region string
		if scanErr := rows.Scan(&k.sourcePath, &k.sourceUID, &k.edgeKind, &k.targetName, &k.qualifier, &k.line, &region); scanErr != nil {
			return fmt.Errorf("scan astro_ref_regions: %w", scanErr)
		}
		out[k] = append(out[k], region)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate astro_ref_regions: %w", err)
	}
	return nil
}
