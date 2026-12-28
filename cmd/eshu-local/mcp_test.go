// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-local/internal/storage/localgraph"
	"github.com/eshu-hq/eshu-sdk/wirecontract/resultshape"
)

// jsonRPCResponse is the minimal JSON-RPC 2.0 envelope decoded by MCP tests.
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

func writeTempRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"hello.go": "package main\n\n// Hello greets.\nfunc Hello() string { return \"hi\" }\n\nfunc main() { _ = Hello() }\n",
		"app.ts":   "export function greetTS(name: string): string { return `hi ${name}`; }\n",
		"app.py":   "def greet_py(name):\n    return f\"hi {name}\"\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
	return root
}

// TestServeStdioColdStartAutoIndexInProcess proves cold-start
// `eshu-local mcp --auto-index` over io.Pipe indexes a temp Go/TS/Python
// repo in-process (no subprocess: the only indexer is the in-process
// RefreshIndex callback into localgraph.Store.IndexWorktree) and answers
// initialize, tools/list, find_symbol, and get_index_status.
func TestServeStdioColdStartAutoIndexInProcess(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("ESHU_HOME", homeDir)
	wtRoot := writeTempRepo(t)

	identity, err := localgraph.ResolveWorktreeIdentity(wtRoot)
	if err != nil {
		t.Fatalf("ResolveWorktreeIdentity: %v", err)
	}
	if _, statErr := os.Stat(identity.DBPath); !os.IsNotExist(statErr) {
		t.Fatalf("DB must not exist before cold start, stat err = %v", statErr)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	serveDone := make(chan error, 1)
	go func() {
		serveErr := serveStdioFn(context.Background(), localMCPOptions{
			Worktree:  wtRoot,
			Surface:   SurfaceFull,
			Shape:     resultshape.Structured,
			Compact:   true,
			AutoIndex: true,
		}, inR, outW)
		_ = outW.Close()
		serveDone <- serveErr
	}()

	reader := bufio.NewReader(outR)
	sendAndRead := func(frame string) jsonRPCResponse {
		t.Helper()
		if _, writeErr := io.WriteString(inW, frame+"\n"); writeErr != nil {
			t.Fatalf("write frame: %v", writeErr)
		}
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatalf("read response: %v", readErr)
		}
		var resp jsonRPCResponse
		if unmarshalErr := json.Unmarshal([]byte(line), &resp); unmarshalErr != nil {
			t.Fatalf("unmarshal response %q: %v", line, unmarshalErr)
		}
		if resp.JSONRPC != "2.0" || resp.Error != nil {
			t.Fatalf("unexpected JSON-RPC response: %s", line)
		}
		return resp
	}

	initResp := sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	var initResult struct {
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("unmarshal initialize result: %v", err)
	}
	if initResult.ServerInfo.Name != "eshu-local" {
		t.Fatalf("serverInfo.name = %q, want eshu-local", initResult.ServerInfo.Name)
	}
	if initResult.ServerInfo.Version == "" {
		t.Fatal("serverInfo.version must not be empty")
	}

	if _, err := io.WriteString(inW, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"); err != nil {
		t.Fatalf("write initialized notification: %v", err)
	}

	listResp := sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	for _, want := range []string{`"find_symbol"`, `"get_index_status"`} {
		if !strings.Contains(string(listResp.Result), want) {
			t.Fatalf("tools/list missing %s: %s", want, string(listResp.Result))
		}
	}

	// First domain call triggers the in-process RefreshIndex cold start.
	findResp := sendAndRead(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"find_symbol","arguments":{"symbol":"Hello"}}}`)
	if !strings.Contains(string(findResp.Result), "Hello") {
		t.Fatalf("find_symbol(Hello) missing symbol: %s", string(findResp.Result))
	}
	if _, statErr := os.Stat(identity.DBPath); statErr != nil {
		t.Fatalf("in-process index must create DB at %q: %v", identity.DBPath, statErr)
	}

	statusResp := sendAndRead(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_index_status","arguments":{}}}`)
	if !strings.Contains(string(statusResp.Result), "sqlite") {
		t.Fatalf("get_index_status unexpected: %s", string(statusResp.Result))
	}

	if err := inW.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	if err := <-serveDone; err != nil {
		t.Fatalf("serveStdioFn returned error: %v", err)
	}
}

// TestServeStdioAutoIndexDisabledFailsCleanly proves
// `eshu-local mcp --auto-index=false` on an unindexed worktree fails
// cleanly with backend_unavailable naming `eshu-local index --worktree`.
func TestServeStdioAutoIndexDisabledFailsCleanly(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("ESHU_HOME", homeDir)
	wtRoot := writeTempRepo(t)

	frame := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"find_symbol","arguments":{"symbol":"Hello"}}}` + "\n"
	var out strings.Builder
	err := serveStdioFn(context.Background(), localMCPOptions{
		Worktree:  wtRoot,
		Surface:   SurfaceCoreRouter,
		Shape:     resultshape.Structured,
		Compact:   true,
		AutoIndex: false,
	}, strings.NewReader(frame), &out)
	if err != nil {
		t.Fatalf("serveStdioFn(AutoIndex=false) = %v, want nil (structured error frame)", err)
	}
	if !strings.Contains(out.String(), `"backend_unavailable"`) {
		t.Fatalf("expected backend_unavailable, got %s", out.String())
	}
	if !strings.Contains(out.String(), "eshu-local index --worktree") {
		t.Fatalf("expected remediation naming eshu-local index --worktree, got %s", out.String())
	}
}
