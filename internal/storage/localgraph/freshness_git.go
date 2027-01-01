// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

func worktreeCleanMetaKey(worktreeID string) string {
	return "worktree_clean:" + worktreeID
}

func worktreeInProgressMetaKey(worktreeID string) string {
	return "worktree_in_progress:" + worktreeID
}

const astroRegionScopeVersion = "2"

func astroRegionScopeVersionMetaKey(worktreeID string) string {
	return "astro_region_scope_version:" + worktreeID
}

func (s *Store) needsAstroRegionReextract(ctx context.Context, worktreeID string) (bool, error) {
	var val string
	err := s.reader.QueryRowContext(
		ctx,
		`SELECT value FROM meta WHERE key = ?`,
		astroRegionScopeVersionMetaKey(worktreeID),
	).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, s.wrapDBErr("read astro region scope version", err)
	}
	return val != astroRegionScopeVersion, nil
}

func upsertAstroRegionScopeVersionTx(ctx context.Context, tx *sql.Tx, worktreeID string) error {
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		astroRegionScopeVersionMetaKey(worktreeID), astroRegionScopeVersion,
	); err != nil {
		return fmt.Errorf("upsert astro region scope version: %w", err)
	}
	return nil
}

func upsertWorktreeInProgressTx(ctx context.Context, tx *sql.Tx, worktreeID string, inProgress bool) error {
	val := "0"
	if inProgress {
		val = "1"
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		worktreeInProgressMetaKey(worktreeID), val,
	); err != nil {
		return fmt.Errorf("upsert worktree in-progress flag: %w", err)
	}
	return nil
}

func (s *Store) isWorktreeIndexInProgress(ctx context.Context, worktreeID string) (bool, error) {
	var val string
	err := s.reader.QueryRowContext(
		ctx,
		`SELECT value FROM meta WHERE key = ?`,
		worktreeInProgressMetaKey(worktreeID),
	).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, s.wrapDBErr("read worktree in-progress flag", err)
	}
	return val == "1", nil
}

// isGitWorkingTreeClean reports whether resolvedRoot has zero dirty/untracked
// tracked-or-source files under `git status --porcelain=v1 -z`.
func isGitWorkingTreeClean(ctx context.Context, resolvedRoot string) bool {
	if strings.TrimSpace(resolvedRoot) == "" {
		return false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, gitCommandTimeout)
	defer cancel()

	// #nosec G204 -- invokes fixed git binary with -C resolvedRoot and literal status flags.
	cmd := exec.CommandContext(cmdCtx, "git", "-C", resolvedRoot, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	cmd.Env = cleanGitEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	for _, entry := range parseGitStatusPorcelainZ(out) {
		for _, rel := range entry.paths() {
			if hasPrunedDirSegment(rel) {
				continue
			}
			if _, _, ok := classifySourceFile(rel); ok {
				return false
			}
		}
	}
	return true
}

func upsertWorktreeCleanFlagTx(ctx context.Context, tx *sql.Tx, worktreeID string, clean bool) error {
	val := "0"
	if clean {
		val = "1"
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		worktreeCleanMetaKey(worktreeID), val,
	); err != nil {
		return fmt.Errorf("upsert worktree clean flag: %w", err)
	}
	return nil
}

type gitStatusEntry struct {
	xy      string
	path    string
	oldPath string
}

func (e gitStatusEntry) paths() []string {
	if e.oldPath != "" && e.oldPath != e.path {
		return []string{e.oldPath, e.path}
	}
	if e.path == "" {
		return nil
	}
	return []string{e.path}
}

func parseGitStatusPorcelainZ(raw []byte) []gitStatusEntry {
	if len(raw) == 0 {
		return nil
	}
	tokens := strings.Split(string(raw), "\x00")
	var entries []gitStatusEntry
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 {
			continue
		}
		xy := tok[:2]
		curPath := filepath.ToSlash(tok[3:])
		entry := gitStatusEntry{
			xy:   xy,
			path: curPath,
		}
		if (xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C') && i+1 < len(tokens) {
			i++
			entry.oldPath = filepath.ToSlash(tokens[i])
		}
		entries = append(entries, entry)
	}
	return entries
}

func hasPrunedDirSegment(relPath string) bool {
	cleaned := strings.TrimPrefix(path.Clean(filepath.ToSlash(relPath)), "./")
	parts := strings.Split(cleaned, "/")
	for i := 0; i < len(parts)-1; i++ {
		if isPrunedDirPath(strings.Join(parts[:i+1], "/")) {
			return true
		}
	}
	return false
}

// UnsupportedFilesMetaKey names the SQLite meta row holding the JSON-encoded
// UnsupportedFileSummary for worktreeID.
func UnsupportedFilesMetaKey(worktreeID string) string {
	return "unsupported_files:" + worktreeID
}

// SkippedFileBlockersMetaKey names the SQLite meta row holding the
// JSON-encoded []SkippedFileBlocker slice for worktreeID.
func SkippedFileBlockersMetaKey(worktreeID string) string {
	return "skipped_file_blockers:" + worktreeID
}

func normalizeUnsupportedFileSummary(summary UnsupportedFileSummary) UnsupportedFileSummary {
	byExt := make(map[string]int, len(summary.ByExtension))
	total := 0
	for ext, count := range summary.ByExtension {
		if count > 0 {
			byExt[ext] = count
			total += count
		}
	}
	return UnsupportedFileSummary{
		Total:       total,
		ByExtension: byExt,
	}
}

func upsertUnsupportedFilesTx(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	summary UnsupportedFileSummary,
) error {
	encoded, err := json.Marshal(normalizeUnsupportedFileSummary(summary))
	if err != nil {
		return fmt.Errorf("marshal unsupported files: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		UnsupportedFilesMetaKey(worktreeID), string(encoded),
	); err != nil {
		return fmt.Errorf("upsert unsupported files meta: %w", err)
	}
	return nil
}

// upsertSkippedFileBlockersTx writes the skipped_file_blockers meta row: the
// discovery/hash skips plus one entry per indexed .astro file that still has
// an unanalyzed-region row in exactness_blockers. Folding inside the write
// transaction keeps unchanged partial files disclosed on every pass, and the
// files cascade retracts them on edit or delete.
func upsertSkippedFileBlockersTx(
	ctx context.Context,
	tx *sql.Tx,
	worktreeID string,
	blockers []SkippedFileBlocker,
) error {
	regionBlockers, err := loadAstroRegionBlockersTx(ctx, tx, worktreeID)
	if err != nil {
		return err
	}
	normalized := mergeSkippedFileBlockers(blockers, regionBlockers)
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("marshal skipped file blockers: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		SkippedFileBlockersMetaKey(worktreeID), string(encoded),
	); err != nil {
		return fmt.Errorf("upsert skipped file blockers meta: %w", err)
	}
	return nil
}

// mergeSkippedFileBlockers returns a non-nil, Path-deduplicated, sorted union
// of two blocker slices; the first blocker seen for a path wins. Discovery and
// hash skips stay 1:1 with skipped_files; partially analyzed indexed files
// add entries only here, so len(skipped_files) <= len(skipped_file_blockers).
func mergeSkippedFileBlockers(a, b []SkippedFileBlocker) []SkippedFileBlocker {
	byPath := make(map[string]SkippedFileBlocker, len(a)+len(b))
	for _, blk := range a {
		if _, exists := byPath[blk.Path]; !exists {
			byPath[blk.Path] = blk
		}
	}
	for _, blk := range b {
		if _, exists := byPath[blk.Path]; !exists {
			byPath[blk.Path] = blk
		}
	}
	out := make([]SkippedFileBlocker, 0, len(byPath))
	for _, blk := range byPath {
		out = append(out, blk)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].BlockerKind != out[j].BlockerKind {
			return out[i].BlockerKind < out[j].BlockerKind
		}
		return out[i].Detail < out[j].Detail
	})
	return out
}

func skippedBlockerPaths(blockers []SkippedFileBlocker) []string {
	paths := make([]string, len(blockers))
	for i, blk := range blockers {
		paths[i] = blk.Path
	}
	return paths
}

// skippedFilesMetaKey names the meta row holding the JSON-encoded sorted
// list of source files skipped for size-cap or hash/read failures.
func skippedFilesMetaKey(worktreeID string) string { return "skipped_files:" + worktreeID }

// upsertSkippedFilesTx atomically replaces the skipped-files record for a
// worktree inside an existing write transaction.
func upsertSkippedFilesTx(ctx context.Context, tx *sql.Tx, worktreeID string, paths []string) error {
	sorted := make([]string, len(paths))
	copy(sorted, paths)
	sort.Strings(sorted)
	encoded, err := json.Marshal(sorted)
	if err != nil {
		return fmt.Errorf("marshal skipped files: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		skippedFilesMetaKey(worktreeID), string(encoded),
	); err != nil {
		return fmt.Errorf("upsert skipped files meta: %w", err)
	}
	return nil
}

// insertRegionBlockersTx persists unanalyzed source regions of freshly parsed
// files as skipped_source_file exactness_blockers rows owned by the files row
// (ON DELETE CASCADE), so re-parse and deletion retract them.
func insertRegionBlockersTx(ctx context.Context, tx *sql.Tx, worktreeID string, parsed []extractedFile) error {
	var stmt *sql.Stmt
	defer func() {
		if stmt != nil {
			_ = stmt.Close()
		}
	}()
	for _, f := range parsed {
		for _, b := range f.RegionBlockers {
			if stmt == nil {
				var err error
				stmt, err = tx.PrepareContext(ctx, `
					INSERT OR IGNORE INTO exactness_blockers(worktree_id, path, blocker_kind, line, detail)
					VALUES (?, ?, ?, ?, ?)`)
				if err != nil {
					return fmt.Errorf("prepare insert region blocker: %w", err)
				}
			}
			if _, err := stmt.ExecContext(ctx, worktreeID, f.Path, exactdeadcode.BlockerSkippedSourceFile, b.Line, b.Detail); err != nil {
				return fmt.Errorf("insert region blocker %q: %w", f.Path, err)
			}
		}
	}
	return nil
}

// loadAstroRegionBlockersTx returns the region blockers of indexed .astro
// files ordered by path then line, so the earliest region per file wins the
// path-deduplicated meta entry.
func loadAstroRegionBlockersTx(ctx context.Context, tx *sql.Tx, worktreeID string) ([]SkippedFileBlocker, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT b.path, b.detail
		FROM exactness_blockers b
		JOIN files f ON f.worktree_id = b.worktree_id AND f.path = b.path
		WHERE b.worktree_id = ? AND b.blocker_kind = ? AND f.language = ?
		ORDER BY b.path, b.line, b.detail`,
		worktreeID, exactdeadcode.BlockerSkippedSourceFile, astroLanguage,
	)
	if err != nil {
		return nil, fmt.Errorf("query astro region blockers: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()
	var out []SkippedFileBlocker
	for rows.Next() {
		blk := SkippedFileBlocker{BlockerKind: exactdeadcode.BlockerSkippedSourceFile}
		if err := rows.Scan(&blk.Path, &blk.Detail); err != nil {
			return nil, fmt.Errorf("scan astro region blocker: %w", err)
		}
		out = append(out, blk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate astro region blockers: %w", err)
	}
	return out, nil
}
