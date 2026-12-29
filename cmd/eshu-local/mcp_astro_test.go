// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/wirecontract/resultshape"
)

// astroMCPSession drives an in-process `eshu-local mcp --auto-index`
// session over io.Pipe and returns decoded tools/call envelopes.
type astroMCPSession struct {
	t      *testing.T
	in     *io.PipeWriter
	reader *bufio.Reader
	done   chan error
	nextID int
}

func startAstroMCPSession(t *testing.T, wtRoot string) *astroMCPSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &astroMCPSession{t: t, in: inW, reader: bufio.NewReader(outR), done: make(chan error, 1), nextID: 1}
	go func() {
		err := serveStdioFn(context.Background(), localMCPOptions{
			Worktree: wtRoot, Surface: SurfaceFull, Shape: resultshape.Structured,
			Compact: false, AutoIndex: true,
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

func (s *astroMCPSession) send(frame string) jsonRPCResponse {
	s.t.Helper()
	if _, err := io.WriteString(s.in, frame+"\n"); err != nil {
		s.t.Fatalf("write frame: %v", err)
	}
	line, err := s.reader.ReadString('\n')
	if err != nil {
		s.t.Fatalf("read response: %v", err)
	}
	var resp jsonRPCResponse
	if err := json.Unmarshal([]byte(line), &resp); err != nil || resp.Error != nil {
		s.t.Fatalf("bad JSON-RPC response %q: %v", line, err)
	}
	return resp
}

// call invokes a tool and returns the decoded {data, truth, error} envelope.
func (s *astroMCPSession) call(tool string, args map[string]any) map[string]any {
	s.t.Helper()
	s.nextID++
	argJSON, err := json.Marshal(args)
	if err != nil {
		s.t.Fatalf("marshal args: %v", err)
	}
	resp := s.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`,
		s.nextID, tool, argJSON))
	var result struct {
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		s.t.Fatalf("decode tools/call result %s: %v", resp.Result, err)
	}
	env := result.StructuredContent
	if env == nil && len(result.Content) > 0 {
		if err := json.Unmarshal([]byte(result.Content[0].Text), &env); err != nil {
			s.t.Fatalf("decode tool text %q: %v", result.Content[0].Text, err)
		}
	}
	if env == nil || env["error"] != nil {
		s.t.Fatalf("%s(%v) envelope = %s", tool, args, resp.Result)
	}
	return env
}

func (s *astroMCPSession) close() {
	s.t.Helper()
	_ = s.in.Close()
	if err := <-s.done; err != nil {
		s.t.Fatalf("serveStdioFn: %v", err)
	}
}

// astroIssueFiles is the exact three-file reproducer from eshu-hq/eshu#13440.
var astroIssueFiles = map[string]string{
	"text.ts": "export function normalize(s: string) { return s.trim(); }\n",
	"Badge.astro": "---\nimport { normalize } from './text';\nfunction caption(s: string) { return normalize(s); }\n---\n" +
		"<button id=\"badge\">{caption(\"New\")}</button>\n<script>\n" +
		"  function hideBadge() { document.querySelector('#badge')?.setAttribute('hidden', ''); }\n" +
		"  document.querySelector('#badge')?.addEventListener('click', hideBadge);\n</script>\n",
	"index.astro": "---\nimport Badge from './Badge.astro';\n---\n<Badge />\n",
}

func writeAstroRepo(t *testing.T, extra map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for _, files := range []map[string]string{astroIssueFiles, extra} {
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatalf("WriteFile %s: %v", name, err)
			}
		}
	}
	return root
}

func envItems(t *testing.T, env map[string]any) []map[string]any {
	t.Helper()
	data, _ := env["data"].(map[string]any)
	raw, _ := data["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		m, _ := it.(map[string]any)
		out = append(out, m)
	}
	return out
}

func envTruth(env map[string]any) map[string]any {
	truth, _ := env["truth"].(map[string]any)
	return truth
}

// TestServeStdioAstroReproducerFindSymbolAndCallers drives the #13440
// reproducer through local MCP: every symbol is found at its original path
// and line, callers trace normalize -> caption -> Badge -> index, and no
// astro-backed answer (including a zero-hit search) claims exact truth.
func TestServeStdioAstroReproducerFindSymbolAndCallers(t *testing.T) {
	t.Setenv("ESHU_HOME", t.TempDir())
	s := startAstroMCPSession(t, writeAstroRepo(t, nil))
	defer s.close()

	for _, want := range []struct {
		name, path, kind string
		line             float64
	}{
		{"normalize", "text.ts", "function", 1},
		{"Badge", "Badge.astro", "component", 1},
		{"caption", "Badge.astro", "function", 3},
		{"hideBadge", "Badge.astro", "function", 7},
	} {
		env := s.call("find_symbol", map[string]any{"symbol": want.name})
		items := envItems(t, env)
		if len(items) != 1 || items[0]["path"] != want.path || items[0]["kind"] != want.kind || items[0]["start_line"] != want.line {
			t.Fatalf("find_symbol(%s) items = %+v, want %s %s line %v", want.name, items, want.path, want.kind, want.line)
		}
		if want.path != "text.ts" && envTruth(env)["level"] == "exact" {
			t.Fatalf("find_symbol(%s) truth = %+v, astro symbols must not claim exact", want.name, envTruth(env))
		}
	}
	if env := s.call("find_symbol", map[string]any{"symbol": "doesNotExist"}); envTruth(env)["level"] == "exact" {
		t.Fatalf("zero-hit find_symbol in an astro repo claimed exact: %+v", envTruth(env))
	}

	callers := map[string]float64{}
	for _, it := range envItems(t, s.call("get_callers", map[string]any{"symbol": "normalize"})) {
		sym, _ := it["symbol"].(map[string]any)
		callers[fmt.Sprint(sym["name"])] = it["depth"].(float64)
	}
	if callers["caption"] != 1 || callers["Badge"] != 2 || callers["index"] != 3 {
		t.Fatalf("get_callers(normalize) = %+v, want caption@1 Badge@2 index@3", callers)
	}
	badgeCallers := envItems(t, s.call("get_callers", map[string]any{"symbol": "Badge"}))
	if len(badgeCallers) != 1 || badgeCallers[0]["symbol"].(map[string]any)["path"] != "index.astro" {
		t.Fatalf("get_callers(Badge) = %+v, want index.astro", badgeCallers)
	}
}

// TestServeStdioAstroPartialCoverageIsDisclosed proves an unanalyzable
// .astro region downgrades truth and is listed in omissions, so a search
// cannot read as exhaustive while part of the worktree went unanalyzed.
func TestServeStdioAstroPartialCoverageIsDisclosed(t *testing.T) {
	t.Setenv("ESHU_HOME", t.TempDir())
	clean := startAstroMCPSession(t, writeAstroRepo(t, nil))
	if omissions := envTruth(clean.call("find_symbol", map[string]any{"symbol": "normalize"}))["omissions"]; omissions != nil {
		t.Fatalf("clean reproducer must have no omissions, got %+v", omissions)
	}
	clean.close()

	broken := startAstroMCPSession(t, writeAstroRepo(t, map[string]string{
		"Broken.astro": "---\nexport function lostHelper() {}\n<div/>\n",
	}))
	defer broken.close()
	for _, sym := range []string{"normalize", "lostHelper"} {
		truth := envTruth(broken.call("find_symbol", map[string]any{"symbol": sym}))
		if truth["level"] == "exact" {
			t.Fatalf("find_symbol(%s) with a partial .astro file claimed exact: %+v", sym, truth)
		}
		omissions, _ := truth["omissions"].([]any)
		if len(omissions) == 0 || !strings.Contains(fmt.Sprint(omissions), "skipped_files") {
			t.Fatalf("find_symbol(%s) omissions = %+v, want skipped_files disclosure", sym, truth["omissions"])
		}
	}
}
