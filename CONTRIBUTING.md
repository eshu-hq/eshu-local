# Contributing to eshu-local

## Local gates

Run `make verify` (alias for `make ci`) before pushing any change. It requires
the Go toolchain pinned in [go.mod](go.mod), `golangci-lint` `v2.13.0`,
`shellcheck`, and `bash` (matching [Makefile](Makefile) and
[.github/workflows/ci.yml](.github/workflows/ci.yml)):

```sh
make verify
```

Individual targets in [Makefile](Makefile):

| Target | Command | What it verifies |
| --- | --- | --- |
| `make vet` | `go vet ./...` | Static Go vet checks |
| `make lint` | `golangci-lint run ./...` and `golangci-lint fmt --diff ./...` | Linter suite (`.golangci.yml`) and `gofumpt` formatting |
| `make tidy-check` | `go mod tidy -diff` | Clean `go.mod` and `go.sum` |
| `make test` | `CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go test -count=1 ./...` | Full suite with CGO tree-sitter extractors |
| `make test-nocgo` | `CGO_ENABLED=0 go test -count=1 ./...` | Pure-Go build and test suite without CGO |
| `make race` | `CGO_ENABLED=1 CGO_CFLAGS="-O2 -g -std=gnu17" go test -race -count=1 ./...` | Race detector under CGO |
| `make build` | CGO and non-CGO `go build ./...` | Binary and package compilation in both modes |
| `make install-test` | `shellcheck` plus `bash scripts/tests/test-install-sh.sh` | SHA256-verified release installer, including fail-closed checksum and platform checks |

## CGO vs non-CGO builds

`eshu-local` supports two build modes that must both stay green:

- **`CGO_ENABLED=1`**: compiles the `//go:build cgo` direct `go-tree-sitter`
  extractors for 12 non-Go languages alongside pure-Go `go/ast` extraction. On
  GCC 15 + glibc toolchains, pass `CGO_CFLAGS="-O2 -g -std=gnu17"` (already
  configured in [Makefile](Makefile) and CI).
- **`CGO_ENABLED=0`**: compiles the `//go:build !cgo` stub
  (`internal/storage/localgraph/extract_treesitter_stub.go`), using pure-Go
  `go/ast` and structural lexical extractors with zero CGo files.

Never introduce a `CGO_ENABLED=1`-only dependency into non-build-tagged files.

## Boundary and repository rules

Automated boundary tests in [boundary_test.go](boundary_test.go) and
`internal/storage/localgraph/pure_go_boundary_test.go` enforce:

- **Zero core-module imports**: no `.go` file may import `github.com/eshu-hq/eshu/go`
  (`TestNoCoreModuleImports`).
- **500-line file cap**: every `.go` file (test and non-test) must stay at or
  under 500 lines (`TestFileCap500Lines`), except the seven grandfathered
  upstream parity test files recorded in [AGENTS.md](AGENTS.md).
- **40-file directory cap**: at most 40 non-test `.go` files per directory
  (`TestDirectoryCap40NonTestGoFiles`).
- **License headers**: every `.go` file carries the MIT SPDX header:
  ```go
  // SPDX-License-Identifier: MIT
  // Copyright (c) 2025-2026 eshu-hq
  ```

## Pull requests and CI expectations

[.github/workflows/ci.yml](.github/workflows/ci.yml) runs six jobs on every PR
and push to `main`:

- `lint` — `golangci-lint run`, `golangci-lint fmt --diff`, and `go mod tidy -diff`.
- `test-cgo` — `go vet`, `go test -race -count=1 ./...`, and `go build ./cmd/eshu-local` with `CGO_ENABLED=1`.
- `test-nocgo` — `go vet`, `go test -count=1 ./...`, and `go build ./cmd/eshu-local` with `CGO_ENABLED=0`.
- `install-test` — `shellcheck` and the offline `scripts/install.sh` test suite (`make install-test`).
- `docs-check` — reusable `eshu-hq/.github` documentation integrity gate.
- `public-hygiene` — reusable `eshu-hq/.github` public-surface hygiene check across READMEs, public docs, and workflows.

`docs-check` requires:

1. Non-empty [README.md](README.md), [AGENTS.md](AGENTS.md), and
   [docs/reference/telemetry.md](docs/reference/telemetry.md).
2. A non-empty `doc.go` in every non-test Go package directory.
3. Valid relative Markdown links across all Markdown files.

When changing runtime logging or telemetry behavior, update
[docs/reference/telemetry.md](docs/reference/telemetry.md) in the same PR.
Every GitHub Action reference in `.github/workflows/` must stay pinned to a
full 40-hex commit SHA.
