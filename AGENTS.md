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
  with two recorded deviations: (1) indexer_transparency_test.go swaps
  its two `.astro` fixtures for `.dart`/`.nix` because `.astro` is
  now an indexed language, so Astro files can no longer stand in for
  unindexed content in that test (preserving the file at 524 lines);
  (2) dogfood_14lang_cgo_test.go updates two hardcoded nested-def UID
  literals at lines 731 and 740 to
  `core/service.py:function:Service.execute.inner_closure` (owner-authorized
  goal 2026-12-29, arbiter ruling, eshu-hq/eshu#13583; line count unchanged
  at 1579). The cap
  still applies to every non-test and newly added file, and no further
  oversize files may be added.
- MIT SPDX header on every `.go` file.
- Run `make verify` (vet, lint, CGO + no-CGO tests, race) before handing back.
- Use `rg` / `rg --files`, never `grep` / `find`.
