// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	"github.com/spf13/cobra"

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph"
	"github.com/eshu-hq/eshu-sdk/wirecontract/resultshape"
)

func decodeJSONLines(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var records []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not valid JSON (%q): %v", line, err)
		}
		records = append(records, entry)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan log lines: %v", err)
	}
	return records
}

func assertCanonicalLogRecord(t *testing.T, entry map[string]any, wantComponent, wantRole, wantSeverity string) {
	t.Helper()
	if got := entry["service_name"]; got != "eshu-local" {
		t.Errorf("service_name = %v, want eshu-local", got)
	}
	if got := entry["service_namespace"]; got != "eshu" {
		t.Errorf("service_namespace = %v, want eshu", got)
	}
	if got := entry["component"]; got != wantComponent {
		t.Errorf("component = %v, want %q", got, wantComponent)
	}
	if got := entry["runtime_role"]; got != wantRole {
		t.Errorf("runtime_role = %v, want %q", got, wantRole)
	}
	if got := entry["severity_text"]; got != wantSeverity {
		t.Errorf("severity_text = %v, want %q", got, wantSeverity)
	}
	ts, ok := entry["timestamp"].(string)
	if !ok || ts == "" {
		t.Errorf("timestamp missing or non-string: %v", entry["timestamp"])
	} else if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
		t.Errorf("timestamp %q is not RFC3339Nano: %v", ts, err)
	}
	msg, ok := entry["message"].(string)
	if !ok || msg == "" {
		t.Errorf("message missing or empty: %v", entry["message"])
	}
	for _, legacyKey := range []string{"time", "level", "msg"} {
		if _, exists := entry[legacyKey]; exists {
			t.Errorf("legacy slog key %q must not be present in canonical JSON log", legacyKey)
		}
	}
}

func TestNewLocalLoggerCanonicalJSONFieldsAndLevelFiltering(t *testing.T) {
	t.Setenv(logLevelEnvVar, "")

	var buf bytes.Buffer
	logger := newLocalLogger("localgraph", "cli", &buf)

	// Default level is WARN: Info must be suppressed, Warn emitted.
	logger.Info("suppressed info")
	if buf.Len() != 0 {
		t.Fatalf("expected INFO to be suppressed at default WARN level, got %q", buf.String())
	}

	logger.Warn("schema rebuild warning", slog.String("worktree_id", "wt-123"))
	records := decodeJSONLines(t, buf.String())
	if len(records) != 1 {
		t.Fatalf("got %d log records, want 1: %q", len(records), buf.String())
	}
	assertCanonicalLogRecord(t, records[0], "localgraph", "cli", "WARN")
	if got := records[0]["message"]; got != "schema rebuild warning" {
		t.Errorf("message = %v, want schema rebuild warning", got)
	}
	if got := records[0]["worktree_id"]; got != "wt-123" {
		t.Errorf("worktree_id = %v, want wt-123", got)
	}

	// Verify derived With handlers retain level filtering and top-level canonical fields.
	buf.Reset()
	derived := logger.With(slog.String("phase", "index"))
	derived.Info("still suppressed")
	if buf.Len() != 0 {
		t.Fatalf("derived logger emitted INFO at WARN level: %q", buf.String())
	}
	derived.Error("disk full", slog.Int("code", 28))
	records = decodeJSONLines(t, buf.String())
	if len(records) != 1 {
		t.Fatalf("got %d derived log records, want 1", len(records))
	}
	assertCanonicalLogRecord(t, records[0], "localgraph", "cli", "ERROR")
	if got := records[0]["phase"]; got != "index" {
		t.Errorf("phase = %v, want index", got)
	}

	// Verify WithGroup retains level filtering and nests grouped attributes.
	buf.Reset()
	grouped := logger.WithGroup("detail")
	grouped.Info("grouped info suppressed")
	if buf.Len() != 0 {
		t.Fatalf("grouped logger emitted INFO at WARN level: %q", buf.String())
	}
	grouped.Warn("grouped warn", slog.Int("code", 28))
	records = decodeJSONLines(t, buf.String())
	if len(records) != 1 {
		t.Fatalf("got %d grouped log records, want 1", len(records))
	}
	if got := records[0]["severity_text"]; got != "WARN" {
		t.Errorf("grouped severity_text = %v, want WARN", got)
	}
	if _, ok := records[0]["detail"].(map[string]any); !ok {
		t.Errorf("expected grouped detail object, got %v", records[0]["detail"])
	}
}

func TestNewLocalLoggerHonorsEnvLevel(t *testing.T) {
	cases := []struct {
		name     string
		envVal   string
		wantInfo bool
		wantWarn bool
		wantErr  bool
	}{
		{name: "unset defaults to warn", envVal: "", wantInfo: false, wantWarn: true, wantErr: true},
		{name: "invalid falls back to warn", envVal: "verbose", wantInfo: false, wantWarn: true, wantErr: true},
		{name: "info enables info", envVal: "INFO", wantInfo: true, wantWarn: true, wantErr: true},
		{name: "debug floors at info", envVal: "debug", wantInfo: true, wantWarn: true, wantErr: true},
		{name: "warning enables warn", envVal: "warning", wantInfo: false, wantWarn: true, wantErr: true},
		{name: "error suppresses warn", envVal: "error", wantInfo: false, wantWarn: false, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(logLevelEnvVar, tc.envVal)
			var buf bytes.Buffer
			logger := newLocalLogger("mcp", "stdio", &buf)
			logger.Info("info-msg")
			logger.Warn("warn-msg")
			logger.Error("error-msg")

			records := decodeJSONLines(t, buf.String())
			seen := map[string]bool{}
			for _, r := range records {
				sev, _ := r["severity_text"].(string)
				assertCanonicalLogRecord(t, r, "mcp", "stdio", sev)
				seen[sev] = true
			}
			if seen["INFO"] != tc.wantInfo || seen["WARN"] != tc.wantWarn || seen["ERROR"] != tc.wantErr {
				t.Fatalf("ESHU_LOG_LEVEL=%q emitted %+v, want info=%t warn=%t err=%t",
					tc.envVal, seen, tc.wantInfo, tc.wantWarn, tc.wantErr)
			}
		})
	}
}

func TestLocalIndexLogsToStderrOnlyNeverStdout(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("ESHU_HOME", homeDir)
	wtRoot := writeTempRepo(t)

	// 1. With ESHU_LOG_LEVEL=info, localgraph index complete lands on stderr
	// with canonical JSON fields while stdout carries only CLI JSON output.
	t.Setenv(logLevelEnvVar, "info")
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&stdoutBuf)
	cmd.SetErr(&stderrBuf)

	if err := defaultRunLocalIndex(cmd, localIndexOptions{Worktree: wtRoot, JSON: true}); err != nil {
		t.Fatalf("defaultRunLocalIndex: %v", err)
	}

	var cliOut map[string]any
	if err := json.Unmarshal(stdoutBuf.Bytes(), &cliOut); err != nil {
		t.Fatalf("stdout must remain pure CLI JSON, got %q: %v", stdoutBuf.String(), err)
	}
	for _, logKey := range []string{"severity_text", "service_name", "service_namespace"} {
		if _, leaked := cliOut[logKey]; leaked {
			t.Fatalf("log key %q leaked into CLI stdout: %s", logKey, stdoutBuf.String())
		}
	}

	stderrRecords := decodeJSONLines(t, stderrBuf.String())
	if len(stderrRecords) == 0 {
		t.Fatal("expected canonical INFO log record on stderr when ESHU_LOG_LEVEL=info")
	}
	foundIndexComplete := false
	for _, rec := range stderrRecords {
		sev, _ := rec["severity_text"].(string)
		assertCanonicalLogRecord(t, rec, "localgraph", "cli", sev)
		if rec["message"] == "localgraph index complete" {
			foundIndexComplete = true
		}
	}
	if !foundIndexComplete {
		t.Fatalf("expected 'localgraph index complete' on stderr, got %s", stderrBuf.String())
	}

	// 2. With default WARN level and a schema version mismatch, the rebuild
	// warning lands on stderr while --quiet keeps stdout empty.
	t.Setenv(logLevelEnvVar, "")
	identity, err := localgraph.ResolveWorktreeIdentity(wtRoot)
	if err != nil {
		t.Fatalf("ResolveWorktreeIdentity: %v", err)
	}
	db, err := sql.Open("sqlite3", identity.DBPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		_ = db.Close()
		t.Fatalf("set mismatched user_version: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	stdoutBuf.Reset()
	stderrBuf.Reset()
	if err := defaultRunLocalIndex(cmd, localIndexOptions{Worktree: wtRoot, Quiet: true}); err != nil {
		t.Fatalf("defaultRunLocalIndex rebuild: %v", err)
	}
	if stdoutBuf.Len() != 0 {
		t.Fatalf("quiet index leaked output to stdout: %q", stdoutBuf.String())
	}
	warnRecords := decodeJSONLines(t, stderrBuf.String())
	if len(warnRecords) == 0 {
		t.Fatal("expected schema rebuild WARN record on stderr at default WARN level")
	}
	foundRebuildWarn := false
	for _, rec := range warnRecords {
		assertCanonicalLogRecord(t, rec, "localgraph", "cli", "WARN")
		if msg, _ := rec["message"].(string); strings.Contains(msg, "schema version mismatch") {
			foundRebuildWarn = true
		}
	}
	if !foundRebuildWarn {
		t.Fatalf("expected schema version mismatch warning on stderr, got %s", stderrBuf.String())
	}
}

func TestServeStdioMCPLogsToStderrOnlyNeverStdout(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("ESHU_HOME", homeDir)
	t.Setenv(logLevelEnvVar, "info")
	wtRoot := writeTempRepo(t)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderrBuf bytes.Buffer

	serveDone := make(chan error, 1)
	go func() {
		serveErr := serveStdioWithStderr(context.Background(), localMCPOptions{
			Worktree:  wtRoot,
			Surface:   SurfaceFull,
			Shape:     resultshape.Structured,
			Compact:   true,
			AutoIndex: true,
		}, inR, outW, &stderrBuf)
		_ = outW.Close()
		serveDone <- serveErr
	}()

	reader := bufio.NewReader(outR)
	readFrame := func() jsonRPCResponse {
		t.Helper()
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read stdout JSON-RPC frame: %v", err)
		}
		if strings.Contains(line, `"severity_text"`) || strings.Contains(line, `"service_name"`) {
			t.Fatalf("structured log leaked onto MCP stdout: %s", line)
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("stdout line is not valid JSON-RPC (%q): %v", line, err)
		}
		if resp.JSONRPC != "2.0" || resp.Error != nil {
			t.Fatalf("unexpected JSON-RPC frame: %s", line)
		}
		return resp
	}

	writeFrame := func(frame string) {
		t.Helper()
		if _, err := io.WriteString(inW, frame+"\n"); err != nil {
			t.Fatalf("write stdin frame: %v", err)
		}
	}

	writeFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	_ = readFrame()
	writeFrame(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	writeFrame(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"find_symbol","arguments":{"symbol":"Hello"}}}`)
	findResp := readFrame()
	if !strings.Contains(string(findResp.Result), "Hello") {
		t.Fatalf("find_symbol(Hello) unexpected result: %s", string(findResp.Result))
	}

	if err := inW.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}
	if trailing, err := io.ReadAll(reader); err != nil {
		t.Fatalf("drain stdout: %v", err)
	} else if len(bytes.TrimSpace(trailing)) != 0 {
		t.Fatalf("unexpected trailing bytes on MCP stdout: %q", string(trailing))
	}
	if err := <-serveDone; err != nil {
		t.Fatalf("serveStdioWithStderr: %v", err)
	}

	stderrRecords := decodeJSONLines(t, stderrBuf.String())
	if len(stderrRecords) == 0 {
		t.Fatal("expected canonical JSON log records on stderr during auto-index MCP session")
	}
	foundIndexComplete := false
	for _, rec := range stderrRecords {
		sev, _ := rec["severity_text"].(string)
		assertCanonicalLogRecord(t, rec, "mcp", "stdio", sev)
		if rec["message"] == "localgraph index complete" {
			foundIndexComplete = true
		}
	}
	if !foundIndexComplete {
		t.Fatalf("expected 'localgraph index complete' on MCP stderr, got %s", stderrBuf.String())
	}

	// Ensure no stale DB artifacts were created outside ESHU_HOME.
	if _, err := os.Stat(filepath.Join(wtRoot, ".eshu")); !os.IsNotExist(err) {
		t.Fatalf("unexpected .eshu directory inside worktree: err=%v", err)
	}
}
