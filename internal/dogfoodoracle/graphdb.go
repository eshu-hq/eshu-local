// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver" // Register pure-Go SQLite driver for read-only verification queries.

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph"
)

// GraphDB wraps a read-only SQLite connection to a worktree's localgraph DB.
type GraphDB struct {
	DB         *sql.DB
	WorktreeID string
	DBPath     string
}

// OpenGraphDB resolves the worktree's SQLite DB path under eshuHome and opens it read-only.
func OpenGraphDB(t *testing.T, eshuHome, worktreeRoot string) *GraphDB {
	t.Helper()
	id, err := localgraph.ResolveWorktreeIdentity(worktreeRoot)
	if err != nil {
		t.Fatalf("ResolveWorktreeIdentity(%s): %v", worktreeRoot, err)
	}
	dbPath := filepath.Join(eshuHome, "local", "codegraph", id.CommonDirID, id.WorktreeID, "graph.sqlite")
	dsn := "file:" + filepath.ToSlash(dbPath) + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("sql.Open(%s): %v", dbPath, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &GraphDB{DB: db, WorktreeID: id.WorktreeID, DBPath: dbPath}
}

// DBNodeRow holds a row from the localgraph nodes table.
type DBNodeRow struct {
	UID       string
	Path      string
	Name      string
	Qualified string
	Kind      string
	Language  string
	Extractor string
	Receiver  string
	StartLine int
	EndLine   int
	Exported  bool
	IsTest    bool
}

// QueryNodes returns all indexed symbol nodes for the worktree.
func (g *GraphDB) QueryNodes(t *testing.T) []DBNodeRow {
	t.Helper()
	rows, err := g.DB.QueryContext(context.Background(), `
		SELECT uid, path, name, qualified, kind, language, extractor, receiver, start_line, end_line, exported, is_test
		FROM nodes WHERE worktree_id = ? ORDER BY path ASC, start_line ASC, uid ASC
	`, g.WorktreeID)
	if err != nil {
		t.Fatalf("query nodes: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DBNodeRow
	for rows.Next() {
		var r DBNodeRow
		var exp, tst int
		if err := rows.Scan(&r.UID, &r.Path, &r.Name, &r.Qualified, &r.Kind, &r.Language, &r.Extractor, &r.Receiver, &r.StartLine, &r.EndLine, &exp, &tst); err != nil {
			t.Fatalf("scan node: %v", err)
		}
		r.Exported, r.IsTest = exp != 0, tst != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate nodes: %v", err)
	}
	return out
}

// DBEdgeRow holds a row from the localgraph edges table.
type DBEdgeRow struct {
	SourceUID        string
	TargetUID        string
	EdgeKind         string
	SourcePath       string
	Line             int
	ResolutionMethod string
}

// QueryEdges returns all edges for the worktree.
func (g *GraphDB) QueryEdges(t *testing.T) []DBEdgeRow {
	t.Helper()
	rows, err := g.DB.QueryContext(context.Background(), `
		SELECT source_uid, target_uid, edge_kind, source_path, line, resolution_method
		FROM edges WHERE worktree_id = ? ORDER BY source_path ASC, line ASC, source_uid ASC, target_uid ASC
	`, g.WorktreeID)
	if err != nil {
		t.Fatalf("query edges: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DBEdgeRow
	for rows.Next() {
		var r DBEdgeRow
		if err := rows.Scan(&r.SourceUID, &r.TargetUID, &r.EdgeKind, &r.SourcePath, &r.Line, &r.ResolutionMethod); err != nil {
			t.Fatalf("scan edge: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate edges: %v", err)
	}
	return out
}

// QueryFileExtractors returns a map of relPath -> extractor from the files table.
func (g *GraphDB) QueryFileExtractors(t *testing.T) map[string]string {
	t.Helper()
	rows, err := g.DB.QueryContext(context.Background(), `
		SELECT path, extractor FROM files WHERE worktree_id = ?
	`, g.WorktreeID)
	if err != nil {
		t.Fatalf("query files: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var p, ext string
		if err := rows.Scan(&p, &ext); err != nil {
			t.Fatalf("scan file: %v", err)
		}
		out[p] = ext
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate files: %v", err)
	}
	return out
}

// QueryFileExactness returns a map of relPath -> coverage_method from file_exactness.
func (g *GraphDB) QueryFileExactness(t *testing.T) map[string]string {
	t.Helper()
	rows, err := g.DB.QueryContext(context.Background(), `
		SELECT path, coverage_method FROM file_exactness WHERE worktree_id = ?
	`, g.WorktreeID)
	if err != nil {
		t.Fatalf("query file_exactness: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var p, method string
		if err := rows.Scan(&p, &method); err != nil {
			t.Fatalf("scan file_exactness: %v", err)
		}
		out[p] = method
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate file_exactness: %v", err)
	}
	return out
}
