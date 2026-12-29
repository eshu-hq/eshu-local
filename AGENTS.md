# Eshu-Local Agent Rules

- Module: `github.com/eshu-hq/eshu-local`. ZERO imports of
  `github.com/eshu-hq/eshu/go` (guarded by `boundary_test.go`).
- Preserve both CGO tree-sitter extractors and the `//go:build !cgo`
  stub: `CGO_ENABLED=0` must build and pass tests.
- On GCC 15 + glibc use `CGO_CFLAGS="-O2 -g -std=gnu17"` for CGO builds.
- Every `.go` file <= 500 lines; <= 40 non-test `.go` files per directory.
  Exception (owner-approved 2026-12-28): seven test files ported verbatim
  from eshu origin/main exceed 500 lines (dogfood_14lang_cgo_test.go,
  extract_treesitter_helpers_cgo_test.go,
  extract_treesitter_jvm_native_dogfood_test.go,
  extract_treesitter_jsts_dogfood_test.go,
  extract_treesitter_pyrs_rb_dogfood_test.go, resolve_cross_lang_test.go,
  indexer_transparency_test.go). They stay byte-faithful to upstream,
  with one recorded deviation (arbiter ruling, eshu-hq/eshu#13440):
  indexer_transparency_test.go swaps its two `.astro` fixtures for
  `.dart`/`.nix` because `.astro` is now an indexed language (the upstream
  copy was deleted in eshu#13520; line count unchanged at 524);
  the cap still applies to every non-test and newly added file, and no
  further oversize files may be added.
- MIT SPDX header on every `.go` file.
- Run `make verify` (vet, lint, CGO + no-CGO tests, race) before handing back.
- Use `rg` / `rg --files`, never `grep` / `find`.
