# Eshu-Local Agent Rules

- Module: `github.com/eshu-hq/eshu-local`. ZERO imports of
  `github.com/eshu-hq/eshu/go` (guarded by `boundary_test.go`).
- Preserve both CGO tree-sitter extractors and the `//go:build !cgo`
  stub: `CGO_ENABLED=0` must build and pass tests.
- On GCC 15 + glibc use `CGO_CFLAGS="-O2 -g -std=gnu17"` for CGO builds.
- Every `.go` file <= 500 lines; <= 40 non-test `.go` files per directory.
- MIT SPDX header on every `.go` file.
- Run `make verify` (vet, lint, CGO + no-CGO tests, race) before handing back.
- Use `rg` / `rg --files`, never `grep` / `find`.
