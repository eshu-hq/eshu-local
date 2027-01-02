// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-local/internal/localhooks"
)

const (
	// MCPMaxResponseBytes is the hard 64 KiB cap on MCP tool results.
	MCPMaxResponseBytes = 65536
	// RepoMapMaxBytes is the hard 6,000-byte cap on structured get_repo_map results.
	RepoMapMaxBytes = 6000
	// JSONRPCParseErrorCode is the standard JSON-RPC 2.0 parse error code (-32700).
	JSONRPCParseErrorCode = -32700
)

// AssertStdioFramingPure verifies every line written to stdout by the MCP
// subprocess is valid JSON-RPC 2.0 with zero log bleed.
func AssertStdioFramingPure(t *testing.T, client *StdioMCPClient, expectStderrLogs bool) {
	t.Helper()
	lines := client.RawStdoutLines()
	if len(lines) == 0 {
		t.Fatal("expected at least one JSON-RPC stdout line")
	}
	for i, line := range lines {
		var frame JSONRPCFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Errorf("stdout line %d is not valid JSON: %v (line=%q)", i, err, line)
			continue
		}
		if frame.JSONRPC != "2.0" {
			t.Errorf("stdout line %d jsonrpc=%q, want 2.0", i, frame.JSONRPC)
		}
	}
	if expectStderrLogs && strings.TrimSpace(client.StderrString()) == "" {
		t.Errorf("expected structured debug logs on stderr when ESHU_LOG_LEVEL=debug, got empty stderr")
	}
}

// AssertPaginatedDisjointUnion paginates a list-returning MCP tool over
// next_offset, asserting every page fits <= maxBytes, trimmed pages disclose
// truth.truncated=true and truth.level="partial", zero duplicate IDs occur,
// and the union covers the exact total reported on page 0.
func AssertPaginatedDisjointUnion(
	t *testing.T,
	mcp *StdioMCPClient,
	tool string,
	baseArgs map[string]any,
	listKey string,
	idField string,
	maxBytes int,
	expectBudgetTrim bool,
) int {
	t.Helper()
	seen := map[string]bool{}
	offset := 0
	total := -1
	sawTrim := false

	for page := range 40 {
		args := map[string]any{}
		for k, v := range baseArgs {
			args[k] = v
		}
		if offset > 0 {
			args["offset"] = offset
		}
		res := mcp.MustCallTool(tool, args)
		if res.ResultBytes > maxBytes {
			t.Errorf("%s page %d result size = %d bytes, want <= %d", tool, page, res.ResultBytes, maxBytes)
		}
		items := Items(t, res.Data, listKey)
		count := IntField(t, res.Data, "count")
		pageTotal := IntField(t, res.Data, "total")
		if count != len(items) {
			t.Errorf("%s page %d count=%d != len(%s)=%d", tool, page, count, listKey, len(items))
		}
		if total < 0 {
			total = pageTotal
		} else if pageTotal != total {
			t.Errorf("%s page %d total=%d changed from page 0 total=%d", tool, page, pageTotal, total)
		}
		for _, it := range items {
			id := StrField(it, idField)
			if id == "" {
				t.Errorf("%s page %d item missing %q: %+v", tool, page, idField, it)
				continue
			}
			if seen[id] {
				t.Errorf("%s page %d duplicate %s %q across pages", tool, page, idField, id)
			}
			seen[id] = true
		}

		truncated := BoolField(res.Data, "truncated")
		if truncated {
			sawTrim = true
			if !BoolField(res.Truth, "truncated") {
				t.Errorf("%s page %d data.truncated=true but truth.truncated=false: %+v", tool, page, res.Truth)
			}
			if level := StrField(res.Truth, "level"); level != "partial" {
				t.Errorf("%s page %d trimmed truth.level=%q, want partial", tool, page, level)
			}
		}

		rawNext, hasNext := res.Data["next_offset"]
		if !hasNext || rawNext == nil {
			if truncated {
				t.Errorf("%s page %d truncated=true but missing next_offset", tool, page)
			}
			break
		}
		nextOff := IntField(t, res.Data, "next_offset")
		if nextOff <= offset {
			t.Fatalf("%s page %d next_offset=%d did not advance past offset=%d", tool, page, nextOff, offset)
		}
		offset = nextOff
		if page == 39 {
			t.Fatalf("%s pagination did not terminate in 40 pages (seen=%d total=%d)", tool, len(seen), total)
		}
	}

	if expectBudgetTrim && !sawTrim {
		t.Errorf("%s expected byte-budget truncation across pages, but never observed truncated=true", tool)
	}
	if len(seen) != total {
		t.Errorf("%s paginated union has %d unique %s values, want exact total %d", tool, len(seen), idField, total)
	}
	return total
}

// AssertFencedHookFile verifies hookPath's fence block presence, single-fence
// idempotency, user-line preservation, and executable permission bit.
func AssertFencedHookFile(t *testing.T, hookPath, userLine string, expectFence bool) {
	t.Helper()
	// #nosec G304 -- inspects hook script in disposable test repository.
	raw, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatalf("read hook %s: %v", hookPath, err)
	}
	text := string(raw)
	beginCount := strings.Count(text, localhooks.HookFenceBegin)
	endCount := strings.Count(text, localhooks.HookFenceEnd)
	if expectFence {
		if beginCount != 1 || endCount != 1 {
			t.Errorf("hook %s fence counts = (%d, %d), want (1, 1)\ncontent:\n%s", hookPath, beginCount, endCount, text)
		}
		info, statErr := os.Stat(hookPath)
		if statErr != nil {
			t.Fatalf("stat hook %s: %v", hookPath, statErr)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("hook %s is not executable (mode=%o)", hookPath, info.Mode())
		}
	} else if beginCount != 0 || endCount != 0 {
		t.Errorf("hook %s still has fence markers (%d, %d) after uninstall\ncontent:\n%s", hookPath, beginCount, endCount, text)
	}
	if userLine != "" && !strings.Contains(text, userLine) {
		t.Errorf("hook %s lost pre-existing user line %q\ncontent:\n%s", hookPath, userLine, text)
	}
}
