// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package localgraph

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph/astro"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/exactdeadcode"
)

// SchemaVersion is stored in PRAGMA user_version. Any mismatch fails closed
// and triggers a clean rebuild of the rebuildable SQLite cache. Version 2
// adds the normalized file_exactness, exactness_blockers, and symbol_roots
// tables owned by files via ON DELETE CASCADE.
const SchemaVersion = 2

// Extractor constants identify how facts for a file or symbol were produced.
const (
	ExtractorGoAST      = "go_ast"
	ExtractorTreeSitter = "tree_sitter"
	ExtractorLexical    = "lexical"
	ExtractorSCIP       = "scip"
)

// Edge kind constants represent structural relationships stored in localgraph.
// EdgeKindImplements is emitted exclusively by Store.AnalyzeGo
// (resolution_method compiler_go); heuristic and SCIP paths never emit it.
const (
	EdgeKindCalls      = "CALLS"
	EdgeKindImports    = "IMPORTS"
	EdgeKindInherits   = "INHERITS"
	EdgeKindReferences = "REFERENCES"
	EdgeKindImplements = "IMPLEMENTS"
)

// ResolutionMethod values form the closed provenance set permitted
// in localgraph. Heuristic resolution emits only same_file, import_binding,
// scope_unique_name, or repo_unique_name; exact SCIP ingestion emits scip;
// compiler-exact Go analysis (Store.AnalyzeGo) emits compiler_go.
// Write precedence is scip > compiler_go > heuristic.
// Ambiguous calls emit no edge; never emit declared or unspecified.
const (
	ResolutionSameFile        = "same_file"
	ResolutionImportBinding   = "import_binding"
	ResolutionScopeUniqueName = "scope_unique_name"
	ResolutionRepoUniqueName  = "repo_unique_name"
	ResolutionSCIP            = "scip"
	// ResolutionCompilerGo tags edges committed by Store.AnalyzeGo from
	// go/types + combined SSA/RTA + workspace-only interface dispatch. It is a
	// localgraph-only extension of the resolution_method set and is never
	// emitted by hosted reducer, cypher storage, or query paths.
	ResolutionCompilerGo = "compiler_go"
)

// Typed sentinel errors surfaced by localgraph (always wrapped with %w).
var (
	ErrStoreBusy             = errors.New("localgraph store busy")
	ErrUnsupportedFilesystem = errors.New("localgraph WAL unsupported on network filesystem")
	ErrSchemaMismatch        = errors.New("localgraph schema version mismatch")
)

// WorktreeIdentity identifies one git worktree (or standalone directory) and
// its isolated SQLite cache path under ${ESHU_HOME}/local/codegraph/.
type WorktreeIdentity struct {
	CommonDir    string `json:"common_dir"`
	WorktreeRoot string `json:"worktree_root"`
	CommonDirID  string `json:"common_dir_id"`
	WorktreeID   string `json:"worktree_id"`
	DBPath       string `json:"db_path"`
}

// DefaultGoAnalyzeTimeout bounds opt-in AnalyzeGo calls so a large or stalled
// Go module cannot hang local indexing or CLI commands indefinitely.
const DefaultGoAnalyzeTimeout = 2 * time.Minute

// IndexOptions configures one incremental or full indexing pass.
type IndexOptions struct {
	WorktreeRoot string
	Full         bool
	Workers      int
	MaxFileBytes int64
	// GoTypeCheck runs Store.AnalyzeGo (with tests included) after a
	// successful index commit when true. It defaults to false; Go module or
	// type-check failures never fail indexing.
	GoTypeCheck bool
	// GoTypeCheckTimeout overrides DefaultGoAnalyzeTimeout when > 0.
	GoTypeCheckTimeout time.Duration
}

// UnsupportedFileSummary summarizes discovered source/config files whose
// language is not yet indexed by localgraph.
type UnsupportedFileSummary struct {
	Total       int            `json:"total"`
	ByExtension map[string]int `json:"by_extension"`
}

// SkippedFileBlocker describes one supported source file skipped during
// indexing due to size cap or stat/hash error.
type SkippedFileBlocker struct {
	Path        string `json:"path"`
	BlockerKind string `json:"blocker_kind"`
	Detail      string `json:"detail"`
}

// IndexStats summarizes the work performed by one IndexWorktree pass.
type IndexStats struct {
	WorktreeID             string         `json:"worktree_id"`
	HeadSHA                string         `json:"head_sha,omitempty"`
	FilesScanned           int            `json:"files_scanned"`
	FilesIndexed           int            `json:"files_indexed"`
	FilesSkipped           int            `json:"files_skipped"`
	FilesUnchanged         int            `json:"files_unchanged,omitempty"`
	FilesIgnored           int            `json:"files_ignored,omitempty"`
	UnsupportedFiles       int            `json:"unsupported_files,omitempty"`
	UnsupportedByExtension map[string]int `json:"unsupported_by_extension,omitempty"`
	FilesDeleted           int            `json:"files_deleted"`
	NodesTotal             int            `json:"nodes_total"`
	EdgesTotal             int            `json:"edges_total"`
	AffectedFiles          int            `json:"affected_files"`
	Duration               time.Duration  `json:"duration_ns"`
	DurationMS             int64          `json:"duration_ms"`
	FullRebuild            bool           `json:"full_rebuild"`
	// GoTypeCheck holds AnalyzeGo stats when IndexOptions.GoTypeCheck
	// was true and the analysis commit succeeded; otherwise nil.
	GoTypeCheck *GoAnalyzeStats `json:"go_typecheck,omitempty"`
}

// GoAnalyzeOptions configures one Store.AnalyzeGo compiler-exact pass.
type GoAnalyzeOptions struct {
	WorktreeRoot string
	Patterns     []string
	// IncludeTests requests _test.go type-checking. Tests are included
	// by default (dead-code attribution needs test callers), so the
	// zero value still includes tests unless ExcludeTests is true.
	IncludeTests bool
	ExcludeTests bool
	Timeout      time.Duration
}

// GoAnalyzeStats summarizes one Store.AnalyzeGo pass after its commit.
type GoAnalyzeStats struct {
	ModulesFound       int      `json:"modules_found"`
	PackagesLoaded     int      `json:"packages_loaded"`
	PackagesFailed     int      `json:"packages_failed"`
	TimedOutModules    int      `json:"timed_out_modules,omitempty"`
	RTASkippedUnseeded int      `json:"rta_skipped_unseeded,omitempty"`
	CoveredFiles       int      `json:"covered_files"`
	SCIPPreservedFiles int      `json:"scip_preserved_files"`
	EdgesWritten       int      `json:"edges_written"`
	CallsWritten       int      `json:"calls_written"`
	ReferencesWritten  int      `json:"references_written"`
	ImplementsWritten  int      `json:"implements_written"`
	BlockersDetected   int      `json:"blockers_detected"`
	RootsDetected      int      `json:"roots_detected"`
	GeneratedFiles     int      `json:"generated_files"`
	DurationMS         int64    `json:"duration_ms"`
	ModuleErrors       []string `json:"module_errors,omitempty"`
}

// DeadCodeOptions configures one Store.EvaluateDeadCode pass.
type DeadCodeOptions struct {
	WorktreeRoot string
	Options      exactdeadcode.Options
}

type candidateNode struct {
	UID        string
	Path       string
	Name       string
	Kind       string
	Language   string
	Exported   bool
	Signature  string
	Receiver   string
	ModulePath string
	Region     string
}

type fileResolveMeta struct {
	Path       string
	Language   string
	Extractor  string
	ModulePath string
}

type indexedFileEntry struct {
	Path       string
	ModulePath string
	Language   string
}

type lexImportCacheKey struct {
	Language string
	NormImp  string
}

type resolvedEdge struct {
	SourceUID        string
	TargetUID        string
	EdgeKind         string
	SourcePath       string
	Line             int
	ResolutionMethod string
}

type resolveContext struct {
	candidatesByName map[string][]candidateNode
	indexedModules   map[string]map[string]struct{} // modulePath -> language set
	indexedFiles     map[string]indexedFileEntry    // relPath -> {Path, ModulePath, Language}
	filesNoExt       map[string][]indexedFileEntry  // relPath without ext -> file entries
	modBySuffix      map[string][]string            // suffix -> unique matching indexed modules
	fileModBySuffix  map[string][]indexedFileEntry  // file no-ext suffix -> matching file entries
	goImportCache    map[string]string              // impPath -> matched module ("" = miss)
	goModulePaths    map[string]string              // relDir (e.g. "." or "sub") -> declared Go module path
	lexImportCache   map[lexImportCacheKey]string   // (srcLang, normImp) -> matched module ("" = miss)
	barrelReexports  map[string][]barrelReexport    // barrel file -> re-export entries
	barrelHopCache   map[string][]barrelHopTarget   // (meta.Path, impPath, want) -> chased targets
	astroNodeRegions map[string]string              // Astro node UID -> region ID ("frontmatter", "script:0", ...)
}

type barrelReexport struct {
	target       string
	exportedName string
	origName     string
}

type barrelHopTarget struct {
	symName    string
	directPath string
}

type goModuleResolutionState struct {
	paths   map[string]string
	sig     string
	changed bool
}

func remapAstroRegionUIDs(nodes []extractedNode, regionID string, seenUIDs map[string]int) map[string]string {
	var remap map[string]string
	for i := range nodes {
		oldUID := nodes[i].UID
		baseUID := stripNumericUIDSuffix(oldUID)
		seenUIDs[baseUID]++
		newUID := baseUID
		if seenUIDs[baseUID] > 1 {
			newUID = fmt.Sprintf("%s#%d", baseUID, seenUIDs[baseUID])
		}
		if newUID != oldUID {
			if remap == nil {
				remap = make(map[string]string)
			}
			remap[oldUID] = newUID
			nodes[i].UID = newUID
		}
		nodes[i].Language = astroLanguage
		nodes[i].Region = regionID
	}
	return remap
}

func stripNumericUIDSuffix(uid string) string {
	hash := strings.LastIndexByte(uid, '#')
	if hash < 0 || hash == len(uid)-1 {
		return uid
	}
	for i := hash + 1; i < len(uid); i++ {
		if uid[i] < '0' || uid[i] > '9' {
			return uid
		}
	}
	return uid[:hash]
}

// buildFileImportMaps partitions IMPORTS raw_refs into a file-wide map and,
// for Astro files with region-tagged imports, per-scope maps so frontmatter
// imports serve frontmatter+template while <script> imports stay isolated.
func buildFileImportMaps(meta fileResolveMeta, refs []extractedRawRef) (map[string][]string, map[string]map[string][]string) {
	fileImports := make(map[string][]string)
	var scopedImports map[string]map[string][]string
	for _, ref := range refs {
		if ref.EdgeKind != EdgeKindImports || ref.Qualifier == "" || ref.Qualifier == "_" {
			continue
		}
		if meta.Language == astroLanguage && ref.Region != "" {
			scope := astro.Scope(ref.Region)
			if scopedImports == nil {
				scopedImports = make(map[string]map[string][]string)
			}
			if scopedImports[scope] == nil {
				scopedImports[scope] = make(map[string][]string)
			}
			scopedImports[scope][ref.Qualifier] = appendUniqueString(scopedImports[scope][ref.Qualifier], ref.TargetName)
			continue
		}
		fileImports[ref.Qualifier] = appendUniqueString(fileImports[ref.Qualifier], ref.TargetName)
	}
	return fileImports, scopedImports
}

func importsForRef(
	meta fileResolveMeta,
	ref extractedRawRef,
	fileImports map[string][]string,
	scopedImports map[string]map[string][]string,
) map[string][]string {
	if meta.Language == astroLanguage && ref.Region != "" {
		return scopedImports[astro.Scope(ref.Region)]
	}
	return fileImports
}

// filterAstroScopeCandidates excludes same-file Astro declarations that live
// in a different runtime scope from refRegion (frontmatter+template share the
// server scope; each <script> block is isolated from frontmatter and other
// <script> blocks). Cross-file candidates and the file's component node are
// left intact for normal import/repo resolution.
func filterAstroScopeCandidates(
	filePath, refRegion string,
	cands []candidateNode,
	nodeRegions map[string]string,
) []candidateNode {
	if len(cands) == 0 || refRegion == "" {
		return cands
	}
	out := make([]candidateNode, 0, len(cands))
	for _, c := range cands {
		if c.Path == filePath && c.Kind != astroComponentKind {
			nodeRegion := c.Region
			if nodeRegion == "" {
				nodeRegion = nodeRegions[c.UID]
			}
			if nodeRegion != "" && !astro.SameScope(refRegion, nodeRegion) {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
