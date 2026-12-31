// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/wirecontract/resultshape"
)

func cgoBuildEnabled(t *testing.T) bool {
	t.Helper()
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range info.Settings {
		if s.Key == "CGO_ENABLED" {
			return s.Value == "1"
		}
	}
	return false
}

func startCompactMCPSession(t *testing.T, wtRoot string) *astroMCPSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &astroMCPSession{
		t:      t,
		in:     inW,
		reader: bufio.NewReader(outR),
		done:   make(chan error, 1),
		nextID: 1,
	}
	go func() {
		err := serveStdioFn(context.Background(), localMCPOptions{
			Worktree:  wtRoot,
			Surface:   SurfaceFull,
			Shape:     resultshape.Structured,
			Compact:   true,
			AutoIndex: true,
		}, inR, outW)
		_ = outW.Close()
		s.done <- err
	}()
	s.send(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if _, err := io.WriteString(inW, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"); err != nil {
		t.Fatalf("write initialized: %v", err)
	}
	return s
}

func writeFixtureRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("MkdirAll %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("WriteFile %s: %v", rel, err)
		}
	}
	return root
}

func envIntField(t *testing.T, m map[string]any, key string) int {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing integer field %q in %+v", key, m)
	}
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("field %q = %T (%v), want JSON number", key, v, v)
	}
	return int(f)
}

// TestServeStdio13439FourCallerReproAndAstro verifies four-caller resolution
// and Astro script callbacks end-to-end through in-process `eshu-local mcp`
// stdio JSON-RPC:
// JS/TS/TSX top-level direct calls, arrow callback calls, function-reference
// arguments, and enclosing function calls all appear with distinct call_line
// values, plus Astro script event-listener callback references resolve to
// the Astro component caller (Badge.astro:component:Badge).
func TestServeStdio13439FourCallerReproAndAstro(t *testing.T) {
	const fourCallerSrc = "" +
		"function target() { return 1; }\n" +
		"[1].map(() => target());\n" +
		"[1].map(target);\n" +
		"target();\n" +
		"function run() { return target(); }\n"

	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run("four_callers_"+ext, func(t *testing.T) {
			if !cgoBuildEnabled(t) {
				t.Skip("CGO tree-sitter extractor required for JS/TS/TSX 4-caller extraction")
			}
			t.Setenv("ESHU_HOME", t.TempDir())
			fileName := "demo." + ext
			repo := writeFixtureRepo(t, map[string]string{fileName: fourCallerSrc})

			s := startCompactMCPSession(t, repo)
			defer s.close()

			env := s.call("get_callers", map[string]any{"symbol": "target"})
			data, _ := env["data"].(map[string]any)
			items := envItems(t, env)

			if got := envIntField(t, data, "count"); got != 4 || len(items) != 4 {
				t.Fatalf("get_callers(target) %s count=%d len(items)=%d, want 4; env=%+v", fileName, got, len(items), env)
			}
			if got := envIntField(t, data, "total"); got != 4 {
				t.Fatalf("get_callers(target) %s total=%d, want 4", fileName, got)
			}

			lines := make([]int, 0, len(items))
			fileCallerCount := 0
			sawRunCaller := false
			for _, it := range items {
				callLine := envIntField(t, it, "call_line")
				lines = append(lines, callLine)
				sym, _ := it["symbol"].(map[string]any)
				if callLine == 5 {
					if sym["name"] != "run" || sym["path"] != fileName {
						t.Fatalf("line 5 caller = %+v, want run in %s", sym, fileName)
					}
					sawRunCaller = true
					continue
				}
				if sym["kind"] != "file" || sym["path"] != fileName {
					t.Fatalf("synthetic file caller at line %d = %+v, want kind=file path=%s", callLine, sym, fileName)
				}
				fileCallerCount++
			}
			slices.Sort(lines)
			wantLines := []int{2, 3, 4, 5}
			if !slices.Equal(lines, wantLines) {
				t.Fatalf("call_line values = %v, want %v", lines, wantLines)
			}
			if fileCallerCount != 3 || !sawRunCaller {
				t.Fatalf("fileCallerCount=%d sawRunCaller=%v, want 3 and true", fileCallerCount, sawRunCaller)
			}
			truth := envTruth(env)
			if level, _ := truth["level"].(string); level == "" || level == "exact" {
				t.Fatalf("get_callers(target) with heuristic/REFERENCES edges must report a non-exact truth.level, got %q: %+v", level, truth)
			}
		})
	}

	// extractAstroFile (extract_types.go) attributes non-import script references
	// to the component node named after the file stem (Badge.astro:component:Badge).
	t.Run("astro_script_reference", func(t *testing.T) {
		t.Setenv("ESHU_HOME", t.TempDir())
		repo := writeFixtureRepo(t, map[string]string{
			"Badge.astro": "<script>\nbtn.addEventListener('click', hideBadge);\nfunction hideBadge() {}\n</script>\n",
		})

		s := startCompactMCPSession(t, repo)
		defer s.close()

		env := s.call("get_callers", map[string]any{"symbol": "hideBadge"})
		data, _ := env["data"].(map[string]any)
		items := envItems(t, env)
		if got := envIntField(t, data, "count"); got != 1 || len(items) != 1 {
			t.Fatalf("get_callers(hideBadge) count=%d len(items)=%d, want 1; env=%+v", got, len(items), env)
		}
		if got := envIntField(t, data, "total"); got != 1 {
			t.Fatalf("get_callers(hideBadge) total=%d, want 1; env=%+v", got, env)
		}
		if got := envIntField(t, items[0], "call_line"); got != 2 {
			t.Fatalf("get_callers(hideBadge) call_line=%d, want 2; item=%+v", got, items[0])
		}
		sym, _ := items[0]["symbol"].(map[string]any)
		if sym["path"] != "Badge.astro" || sym["uid"] != "Badge.astro:component:Badge" {
			t.Fatalf("get_callers(hideBadge) caller = %+v, want path=Badge.astro uid=Badge.astro:component:Badge", sym)
		}
		truth := envTruth(env)
		if level, _ := truth["level"].(string); level == "" || level == "exact" {
			t.Fatalf("get_callers(hideBadge) in astro repo must report a non-exact truth.level, got %q: %+v", level, truth)
		}
	})
}

// TestServeStdio13584DeadCodeExtractorsAndPagination verifies dead-code
// extractors and pagination end-to-end through in-process `eshu-local mcp`:
//   - Part A (CGO tree-sitter): constructor instantiation, object-property value
//     references, and TSX barrel re-exports are reachable and not reported dead.
//   - Part B (CGO and !CGO): byte-budget trimmed find_dead_code responses report
//     full result-set omission totals, explicit budget/next_offset disclosure,
//     and lossless pagination over next_offset.
func TestServeStdio13584DeadCodeExtractorsAndPagination(t *testing.T) {
	t.Run("extractors_js_ts_tsx", func(t *testing.T) {
		if !cgoBuildEnabled(t) {
			t.Skip("CGO tree-sitter extractor required for JS/TS/TSX constructor, object-ref, and TSX barrel extraction")
		}
		t.Setenv("ESHU_HOME", t.TempDir())
		repo := writeFixtureRepo(t, map[string]string{
			"src/metrics.ts": "export class MetricsRegistry {\n  constructor() {}\n}\n",
			"src/client.ts": "import { MetricsRegistry } from './metrics';\n" +
				"export default function makeClient() {\n  return new MetricsRegistry();\n}\n",
			"src/validators.ts": "export function validate() { return true; }\n" +
				"export function unusedDeadHelper() { return false; }\n",
			"src/routes.ts": "import { validate } from './validators';\n" +
				"export default function routeConfig() {\n  return { validateFunc: validate };\n}\n",
			"src/BrandIcon.tsx": "export function BrandIcon() { return null; }\n",
			"src/index.ts":      "export { BrandIcon } from './BrandIcon.tsx';\n",
			"src/App.tsx": "import { BrandIcon } from './index';\n" +
				"export default function App() {\n  return <BrandIcon />;\n}\n",
		})

		s := startCompactMCPSession(t, repo)
		defer s.close()

		deadEnv := s.call("find_dead_code", map[string]any{"limit": 200})
		deadUIDs := map[string]bool{}
		deadNames := map[string]bool{}
		for _, it := range envItems(t, deadEnv) {
			deadUIDs[fmt.Sprint(it["uid"])] = true
			deadNames[fmt.Sprint(it["name"])] = true
		}
		if !deadNames["unusedDeadHelper"] {
			t.Fatalf("expected unusedDeadHelper to be reported dead; deadNames=%+v", deadNames)
		}
		for _, liveUID := range []string{
			"src/metrics.ts:method:MetricsRegistry.constructor",
			"src/validators.ts:function:validate",
			"src/BrandIcon.tsx:function:BrandIcon",
		} {
			if deadUIDs[liveUID] {
				t.Errorf("live symbol %s was falsely reported dead", liveUID)
			}
		}

		assertCaller := func(args map[string]any, wantCaller string) {
			t.Helper()
			env := s.call("get_callers", args)
			for _, it := range envItems(t, env) {
				sym, _ := it["symbol"].(map[string]any)
				if sym["name"] == wantCaller {
					return
				}
			}
			t.Errorf("get_callers(%v) missing caller %q; items=%+v", args, wantCaller, envItems(t, env))
		}
		assertCaller(map[string]any{"entity_id": "src/metrics.ts:method:MetricsRegistry.constructor"}, "makeClient")
		assertCaller(map[string]any{"symbol": "validate"}, "routeConfig")
		assertCaller(map[string]any{"symbol": "BrandIcon"}, "App")
	})

	t.Run("pagination_rust_byte_budget", func(t *testing.T) {
		t.Setenv("ESHU_HOME", t.TempDir())
		const fnCount = 260
		var rustSrc strings.Builder
		for i := range fnCount {
			fmt.Fprintf(&rustSrc, "pub fn dead_fn_%03d(input_payload: &str, retry_count: usize) -> i32 { %d }\n", i, i)
		}
		repo := writeFixtureRepo(t, map[string]string{
			"crates/worker_service/src/unused_handlers.rs": rustSrc.String(),
		})

		s := startCompactMCPSession(t, repo)
		defer s.close()

		first := s.call("find_dead_code", map[string]any{"limit": 200})
		firstData, _ := first["data"].(map[string]any)
		firstItems := envItems(t, first)
		firstCount := envIntField(t, firstData, "count")
		total := envIntField(t, firstData, "total")

		if total != fnCount {
			t.Fatalf("first page total = %d, want %d", total, fnCount)
		}
		if firstCount <= 0 || firstCount >= 200 || firstCount != len(firstItems) {
			t.Fatalf("expected byte-budget trimmed first page: count=%d len(items)=%d total=%d", firstCount, len(firstItems), total)
		}
		if firstData["truncated"] != true {
			t.Fatalf("first page truncated = %v, want true", firstData["truncated"])
		}
		nextOff := envIntField(t, firstData, "next_offset")
		if nextOff != firstCount {
			t.Fatalf("first page next_offset = %d, want %d", nextOff, firstCount)
		}

		truth := envTruth(first)
		if truth["truncated"] != true {
			t.Fatalf("first page truth.truncated = %v, want true; truth=%+v", truth["truncated"], truth)
		}
		if level, _ := truth["level"].(string); level != "partial" {
			t.Fatalf("first page truth.level = %q, want partial; truth=%+v", level, truth)
		}
		rawOmissions, _ := truth["omissions"].([]any)
		if len(rawOmissions) == 0 {
			t.Fatalf("expected truth.omissions on byte-budget trimmed response, got %+v", truth)
		}
		omission0, _ := rawOmissions[0].(map[string]any)
		if section, _ := omission0["section"].(string); section != "items" {
			t.Fatalf("truth.omissions[0].section = %q, want items; omission=%+v", section, omission0)
		}
		if got := envIntField(t, omission0, "total"); got != total {
			t.Fatalf("truth.omissions[0].total = %d, want full result-set total %d", got, total)
		}
		if detail := fmt.Sprint(omission0["detail"]); detail != "response_byte_budget" {
			t.Fatalf("truth.omissions[0].detail = %q, want response_byte_budget", detail)
		}
		reason := fmt.Sprint(truth["reason"])
		wantNextToken := fmt.Sprintf("next_offset=%d", nextOff)
		if !strings.Contains(strings.ToLower(reason), "byte budget") || !strings.Contains(reason, wantNextToken) {
			t.Fatalf("truth.reason = %q, want explicit byte budget and %s disclosure", reason, wantNextToken)
		}

		seen := make(map[string]bool, total)
		recordPage := func(pageNum int, items []map[string]any) {
			t.Helper()
			for _, it := range items {
				uid := fmt.Sprint(it["uid"])
				if seen[uid] {
					t.Fatalf("page %d returned duplicate uid %q", pageNum, uid)
				}
				seen[uid] = true
			}
		}
		recordPage(0, firstItems)

		offset := nextOff
		for page := 1; page <= 20; page++ {
			env := s.call("find_dead_code", map[string]any{"limit": 200, "offset": offset})
			data, _ := env["data"].(map[string]any)
			items := envItems(t, env)
			count := envIntField(t, data, "count")
			if count != len(items) {
				t.Fatalf("page %d count=%d != len(items)=%d", page, count, len(items))
			}
			if gotTotal := envIntField(t, data, "total"); gotTotal != total {
				t.Fatalf("page %d total=%d, want %d", page, gotTotal, total)
			}
			recordPage(page, items)
			rawNext, hasNext := data["next_offset"]
			if !hasNext || rawNext == nil {
				if data["truncated"] != false {
					t.Fatalf("final page %d truncated = %v, want false; data=%+v", page, data["truncated"], data)
				}
				break
			}
			nextVal := envIntField(t, data, "next_offset")
			if nextVal <= offset {
				t.Fatalf("page %d next_offset=%d did not advance past offset=%d", page, nextVal, offset)
			}
			offset = nextVal
			if page == 20 {
				t.Fatalf("pagination did not terminate within 20 pages (seen=%d total=%d)", len(seen), total)
			}
		}

		if len(seen) != total {
			t.Fatalf("paginated union has %d unique uids, want exact total %d", len(seen), total)
		}
	})
}
