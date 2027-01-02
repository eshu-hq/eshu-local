// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dogfoodoracle

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// MCPOptions configures a real `eshu-local mcp` stdio subprocess session.
type MCPOptions struct {
	Surface   string
	Shape     string
	Compact   *bool
	AutoIndex *bool
	LogLevel  string
}

// JSONRPCFrame is a decoded JSON-RPC 2.0 response frame.
type JSONRPCFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// JSONRPCError is a JSON-RPC 2.0 error object.
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCPContentBlock mirrors an MCP tool result content block.
type MCPContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Resource *struct {
		URI      string `json:"uri"`
		MIMEType string `json:"mimeType"`
		Text     string `json:"text"`
	} `json:"resource,omitempty"`
}

// MCPCallResult holds both raw wire metadata and decoded envelope fields.
type MCPCallResult struct {
	RawLine       string
	ResultBytes   int
	ContentBlocks []MCPContentBlock
	IsError       bool
	Envelope      map[string]any
	Data          map[string]any
	Truth         map[string]any
	Error         map[string]any
	JSONRPCError  *JSONRPCError
}

// StdioMCPClient drives a real `eshu-local mcp` subprocess over raw stdio pipes.
type StdioMCPClient struct {
	t         *testing.T
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	stderrMu  sync.Mutex
	stderr    bytes.Buffer
	stderrWg  sync.WaitGroup
	rawLines  []string
	nextID    int
	closeOnce sync.Once
}

// StartMCP spawns the real `eshu-local mcp` binary with isolated ESHU_HOME and
// completes the MCP initialize + notifications/initialized handshake.
func StartMCP(t *testing.T, bin, eshuHome, worktree string, opts MCPOptions) *StdioMCPClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)

	args := []string{"mcp", "--worktree", worktree}
	if opts.Surface != "" {
		args = append(args, "--surface", opts.Surface)
	}
	if opts.Shape != "" {
		args = append(args, "--shape", opts.Shape)
	}
	if opts.Compact != nil {
		args = append(args, fmt.Sprintf("--compact=%t", *opts.Compact))
	}
	if opts.AutoIndex != nil {
		args = append(args, fmt.Sprintf("--auto-index=%t", *opts.AutoIndex))
	}

	// #nosec G204 -- invokes compiled eshu-local binary under test in isolated ESHU_HOME.
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = worktree
	env := stripGitEnv(os.Environ())
	env = setEnvVar(env, "ESHU_HOME", eshuHome)
	if opts.LogLevel != "" {
		env = setEnvVar(env, "ESHU_LOG_LEVEL", opts.LogLevel)
	}
	cmd.Env = env

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatalf("stdin pipe: %v", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatalf("stdout pipe: %v", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		t.Fatalf("stderr pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start eshu-local mcp: %v", err)
	}

	c := &StdioMCPClient{
		t:      t,
		cmd:    cmd,
		cancel: cancel,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdoutPipe, 256*1024),
		nextID: 1,
	}
	c.stderrWg.Add(1)
	go func() {
		defer c.stderrWg.Done()
		var buf [4096]byte
		for {
			n, readErr := stderrPipe.Read(buf[:])
			if n > 0 {
				c.stderrMu.Lock()
				_, _ = c.stderr.Write(buf[:n])
				c.stderrMu.Unlock()
			}
			if readErr != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { c.Close() })

	initResp := c.SendRawLine(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if initResp.Error != nil {
		t.Fatalf("mcp initialize failed: %+v (stderr=%s)", initResp.Error, c.StderrString())
	}
	if _, err := io.WriteString(c.stdin, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"); err != nil {
		t.Fatalf("write notifications/initialized: %v", err)
	}
	return c
}

// SendRawLine writes one newline-delimited raw JSON-RPC frame and reads the response line.
func (c *StdioMCPClient) SendRawLine(line string) JSONRPCFrame {
	c.t.Helper()
	if _, err := io.WriteString(c.stdin, line+"\n"); err != nil {
		c.t.Fatalf("write raw stdio frame: %v (stderr=%s)", err, c.StderrString())
	}
	raw, err := c.stdout.ReadString('\n')
	if err != nil {
		c.t.Fatalf("read stdio response frame: %v (stderr=%s)", err, c.StderrString())
	}
	trimmed := strings.TrimRight(raw, "\r\n")
	c.rawLines = append(c.rawLines, trimmed)
	var frame JSONRPCFrame
	if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
		c.t.Fatalf("stdout emitted non-JSON-RPC line %q: %v (stderr=%s)", trimmed, err, c.StderrString())
	}
	if frame.JSONRPC != "2.0" {
		c.t.Fatalf("stdout frame jsonrpc=%q, want 2.0 (line=%q)", frame.JSONRPC, trimmed)
	}
	return frame
}

// ToolsList returns the tool names advertised by tools/list.
func (c *StdioMCPClient) ToolsList() []string {
	c.t.Helper()
	c.nextID++
	frame := c.SendRawLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/list"}`, c.nextID))
	if frame.Error != nil {
		c.t.Fatalf("tools/list error: %+v", frame.Error)
	}
	var res struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(frame.Result, &res); err != nil {
		c.t.Fatalf("unmarshal tools/list: %v", err)
	}
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// CallTool invokes a named MCP tool and decodes its envelope without failing on tool-level errors.
func (c *StdioMCPClient) CallTool(name string, args map[string]any) MCPCallResult {
	c.t.Helper()
	c.nextID++
	if args == nil {
		args = map[string]any{}
	}
	argBytes, err := json.Marshal(args)
	if err != nil {
		c.t.Fatalf("marshal args for %s: %v", name, err)
	}
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, c.nextID, name, argBytes)
	frame := c.SendRawLine(req)
	out := MCPCallResult{
		RawLine:      c.rawLines[len(c.rawLines)-1],
		ResultBytes:  len(frame.Result),
		JSONRPCError: frame.Error,
	}
	if frame.Error != nil {
		return out
	}
	var res struct {
		Content           []MCPContentBlock `json:"content"`
		StructuredContent map[string]any    `json:"structuredContent"`
		IsError           bool              `json:"isError"`
	}
	if err := json.Unmarshal(frame.Result, &res); err != nil {
		c.t.Fatalf("decode tools/call result for %s: %v\nraw: %s", name, err, frame.Result)
	}
	out.ContentBlocks = res.Content
	out.IsError = res.IsError
	out.Envelope = res.StructuredContent
	if out.Envelope == nil {
		for _, blk := range res.Content {
			if blk.Resource != nil && blk.Resource.Text != "" {
				_ = json.Unmarshal([]byte(blk.Resource.Text), &out.Envelope)
				break
			}
		}
	}
	if out.Envelope != nil {
		out.Data, _ = out.Envelope["data"].(map[string]any)
		out.Truth, _ = out.Envelope["truth"].(map[string]any)
		out.Error, _ = out.Envelope["error"].(map[string]any)
	}
	return out
}

// MustCallTool invokes a tool and fails the test if any JSON-RPC or envelope error occurred.
func (c *StdioMCPClient) MustCallTool(name string, args map[string]any) MCPCallResult {
	c.t.Helper()
	res := c.CallTool(name, args)
	if res.JSONRPCError != nil {
		c.t.Fatalf("tool %s(%v) JSON-RPC error: %+v", name, args, res.JSONRPCError)
	}
	if res.IsError || res.Error != nil {
		c.t.Fatalf("tool %s(%v) returned error envelope: %+v (truth=%+v)", name, args, res.Error, res.Truth)
	}
	return res
}

// RawStdoutLines returns all raw stdout lines captured during the session.
func (c *StdioMCPClient) RawStdoutLines() []string {
	out := make([]string, len(c.rawLines))
	copy(out, c.rawLines)
	return out
}

// StderrString returns all stderr output captured so far.
func (c *StdioMCPClient) StderrString() string {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	return c.stderr.String()
}

// Close closes stdin, drains stderr before cmd.Wait (per os/exec.StderrPipe
// contract), and cancels the subprocess context if exit exceeds the grace window.
func (c *StdioMCPClient) Close() {
	c.closeOnce.Do(func() {
		_ = c.stdin.Close()
		drained := make(chan struct{})
		go func() {
			c.stderrWg.Wait()
			close(drained)
		}()
		select {
		case <-drained:
		case <-time.After(5 * time.Second):
			c.cancel()
			<-drained
		}
		_ = c.cmd.Wait()
		c.cancel()
	})
}

// Items extracts a slice of JSON object maps from data[key].
func Items(t *testing.T, data map[string]any, key string) []map[string]any {
	t.Helper()
	if data == nil {
		return nil
	}
	raw, ok := data[key]
	if !ok || raw == nil {
		return nil
	}
	slice, ok := raw.([]any)
	if !ok {
		t.Fatalf("data[%q] is %T, want []any", key, raw)
	}
	out := make([]map[string]any, 0, len(slice))
	for _, elem := range slice {
		m, ok := elem.(map[string]any)
		if !ok {
			t.Fatalf("data[%q] element is %T, want map[string]any", key, elem)
		}
		out = append(out, m)
	}
	return out
}

// IntField extracts an integer field from a decoded JSON map.
func IntField(t *testing.T, m map[string]any, key string) int {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing int field %q in %+v", key, m)
	}
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("field %q = %T (%v), want JSON number", key, v, v)
	}
	return int(f)
}

// StrField returns a string field (or empty string if absent).
func StrField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// BoolField returns a bool field (or false if absent).
func BoolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func boolPtr(v bool) *bool { return &v }
