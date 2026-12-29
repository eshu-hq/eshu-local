# eshu-local Telemetry Reference

`eshu-local` is a standalone, zero-Docker local CLI and stdio MCP binary backed
by an embedded SQLite code graph. Its runtime observability surface consists of
canonical structured JSON logs on `stderr` and in-process atomic counters on
`localgraph.Store`.

## Canonical `stderr` JSON logging

Both CLI commands (`index`, `dead-code`) and the stdio MCP server (`mcp`) build
their `slog.Logger` through
`github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract`
(`NewBootstrap("eshu-local")` and `NewLoggerWithWriter`) wired strictly to
`stderr` (`cmd.ErrOrStderr()` for Cobra CLI commands and `os.Stderr` for
`eshu-local mcp`).

Every emitted log line is a single JSON object with the canonical Eshu logging
schema:

| Field | Value / format |
| --- | --- |
| `timestamp` | UTC RFC3339Nano timestamp |
| `severity_text` | `INFO`, `WARN`, or `ERROR` |
| `message` | Structured event name or message |
| `service_name` | `"eshu-local"` |
| `service_namespace` | `"eshu"` |
| `component` | `"localgraph"` (CLI store operations) or `"mcp"` (stdio MCP server) |
| `runtime_role` | `"cli"` (CLI commands) or `"stdio"` (`eshu-local mcp`) |

When a log call carries an active OpenTelemetry span context,
`telemetrycontract.TraceHandler` also attaches `trace_id`, `span_id`, and
`severity_number`. Legacy default `slog` keys (`time`, `level`, `msg`) are
never emitted.

### Log level control (`ESHU_LOG_LEVEL`)

The default minimum log level is `WARN` so routine CLI runs, `--json`,
`--quiet`, and MCP sessions emit zero `stderr` noise unless a warning or error
occurs.

Set `ESHU_LOG_LEVEL` (case-insensitive) to adjust verbosity:

| `ESHU_LOG_LEVEL` | Behavior |
| --- | --- |
| unset / invalid | Defaults to `WARN` (warnings and errors only) |
| `info` | Emits `INFO`, `WARN`, and `ERROR` records (including `localgraph` completion events) |
| `debug` | Emits `INFO` and above (`telemetrycontract.NewLoggerWithWriter` enforces an `INFO` floor on its underlying JSON handler) |
| `warn` / `warning` | Emits `WARN` and `ERROR` records |
| `error` | Emits `ERROR` records only |

## Stdout purity (CLI and MCP stdio)

`stdout` is strictly reserved for user-facing command output (`index`,
`dead-code`, `hooks`, `version`) and newline-delimited JSON-RPC 2.0 frames in
`eshu-local mcp`. Diagnostic logs never write to `stdout`.

Unit tests in `cmd/eshu-local/logging_test.go` verify both canonical `stderr`
JSON fields and zero log leakage onto `stdout` for CLI indexing (including
`--json`, `--quiet`, and schema-rebuild warnings) and in-process stdio MCP
sessions with `--auto-index`.

## `localgraph` telemetry events

`internal/storage/localgraph` emits the following structured `slog` records
through the logger injected via `localgraph.WithLogger`:

### `WARN` events (emitted by default)

| Message | Attributes | Source |
| --- | --- | --- |
| `rebuilding localgraph sqlite cache after schema version mismatch` | `db_path`, `found_user_version`, `expected_user_version` | `internal/storage/localgraph/store.go` |
| `localgraph.gotypecheck.module_timeout` | `worktree_id`, `module`, `phase`, `elapsed_ms` | `internal/storage/localgraph/go_typecheck.go` |
| `localgraph.gotypecheck.degraded` | `worktree_id`, `timeout_ms`, `error` | `internal/storage/localgraph/go_typecheck.go` |

### `INFO` events (emitted when `ESHU_LOG_LEVEL=info` or `debug`)

| Message | Attributes | Source |
| --- | --- | --- |
| `localgraph index complete` | `worktree_id`, `files_indexed`, `files_skipped`, `files_unchanged`, `files_ignored`, `unsupported_files`, `files_deleted`, `go_ast_files`, `tree_sitter_files`, `parity_proven_candidate_files`, `lexical_files`, `astro_files_parsed`, `astro_region_blockers`, `affected_files`, `nodes_total`, `edges_total`, `duration_ms` | `internal/storage/localgraph/indexer.go` |
| `localgraph.scip.ingest` | `worktree_id`, `documents`, `covered_files`, `edges_written`, `unmatched_symbols`, `tool_name`, `index_sha256`, `duration_ms` | `internal/storage/localgraph/scip_ingest.go` |
| `localgraph.gotypecheck.complete` | `worktree_id`, `covered_files`, `scip_preserved_files`, `edges_written`, `blockers_detected`, `roots_detected`, `module_errors`, `timed_out_modules`, `rta_skipped_unseeded`, `duration_ms` | `internal/storage/localgraph/go_typecheck.go` |
| `localgraph.deadcode.evaluate` | `worktree_id`, `scope`, `truth_level`, `exactness_certified`, `dead`, `test_only`, `blockers`, `truncated`, `duration_ms` | `internal/storage/localgraph/dead_code.go` |

## In-process atomic counters

`localgraph.Store` maintains in-process `atomic.Int64` counters for index runs,
files indexed/skipped/deleted, `SQLITE_BUSY` retries, last index duration,
per-extractor file counts (`go_ast`, `tree_sitter`, `lexical`), SCIP ingestion
totals, Go type-check totals, and dead-code evaluation totals. Per-invocation
statistics are returned directly in command outputs (`eshu-local index --json`,
`eshu-local dead-code --json`) and MCP `get_index_status` responses.

## Absence of HTTP `/metrics` and OTLP export

`eshu-local` intentionally does **not** bind an HTTP server, expose a
Prometheus `/metrics` endpoint, or configure outbound OTLP trace, metric, or
log exporters:

- `eshu-local` is a short-lived local developer CLI and stdio MCP process
  designed for zero-Docker, offline-capable single-machine workflows.
- Opening listening sockets would risk port conflicts across concurrent
  worktrees and coding-agent sessions.
- Outbound OTLP exporters would add network dependencies and flush latency on
  CLI exit.

Operators inspecting local diagnostics should set `ESHU_LOG_LEVEL=info` and
consume the canonical JSON stream from `stderr`.
