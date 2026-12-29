// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract"
)

const (
	localServiceName = "eshu-local"
	logLevelEnvVar   = "ESHU_LOG_LEVEL"
)

// newLocalLogger constructs a canonical eshu-sdk structured JSON logger that
// writes exclusively to stderr (never stdout) with service_name="eshu-local",
// service_namespace="eshu", component, and runtime_role.
//
// It defaults to slog.LevelWarn so CLI and MCP stdio invocations keep stderr
// quiet on healthy runs, and honors ESHU_LOG_LEVEL ("info", "warn", "warning",
// "error", "debug") for operator diagnostics. Because
// telemetrycontract.NewLoggerWithWriter configures an INFO floor on its inner
// JSON handler, "debug" emits INFO and above.
func newLocalLogger(component, runtimeRole string, stderr io.Writer) *slog.Logger {
	bootstrap, err := telemetrycontract.NewBootstrap(localServiceName)
	if err != nil {
		bootstrap = telemetrycontract.Bootstrap{
			ServiceName:      localServiceName,
			ServiceNamespace: telemetrycontract.DefaultServiceNamespace,
		}
	}
	base := telemetrycontract.NewLoggerWithWriter(bootstrap, component, runtimeRole, stderr)
	minLevel := resolveLocalLogLevel(os.Getenv(logLevelEnvVar))
	if minLevel <= slog.LevelInfo {
		return base
	}
	return slog.New(&minLevelHandler{
		inner:    base.Handler(),
		minLevel: minLevel,
	})
}

// resolveLocalLogLevel parses ESHU_LOG_LEVEL, defaulting to slog.LevelWarn when
// unset or unrecognized.
func resolveLocalLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelWarn
	}
}

// minLevelHandler raises the minimum log level of an inner slog.Handler while
// preserving all canonical attributes and trace correlation added by
// telemetrycontract.NewLoggerWithWriter.
type minLevelHandler struct {
	inner    slog.Handler
	minLevel slog.Level
}

func (h *minLevelHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.minLevel && h.inner.Enabled(ctx, level)
}

func (h *minLevelHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level < h.minLevel {
		return nil
	}
	return h.inner.Handle(ctx, record)
}

func (h *minLevelHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &minLevelHandler{
		inner:    h.inner.WithAttrs(attrs),
		minLevel: h.minLevel,
	}
}

func (h *minLevelHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &minLevelHandler{
		inner:    h.inner.WithGroup(name),
		minLevel: h.minLevel,
	}
}
