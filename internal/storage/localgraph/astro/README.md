# astro

## Purpose

Pure-Go region splitter for Astro component files (`.astro`) used by
`localgraph` to index pages, layouts, and components natively.

## Contract

- `Parse(src) Document` never fails. It returns:
  - `Regions`: the frontmatter and every JavaScript/TypeScript `<script>` body
    (`<script>`, `<script is:inline>`, `<script type="module">`,
    `lang="ts"`), as byte ranges with 1-based start/end lines and a unique
    per-file `ID` (`"frontmatter"`, `"script:0"`, `"script:1"`, ...).
  - `TemplateRefs`: `component` refs for PascalCase or dotted tags (`<Badge />`,
    `<UI.Card>`; never lowercase HTML or custom elements), and `call` /
    `reference` refs from `{expressions}` and attribute expressions, including
    JSX nested inside expressions (originating in `RegionTemplate`).
  - `Diagnostics`: regions that could not be analyzed. Reasons:
    `unclosed_frontmatter`, `unclosed_script`, `malformed_tag`,
    `unsupported_script_language`, `unclosed_element`, `unclosed_comment`,
    `unclosed_expression`, `script_in_expression`, `excessive_nesting`.
- `Document.CodeSource(src)` returns a buffer of the same length and line
  structure holding all code regions, with a `;` written after each region so
  regions never merge into one statement.
- `Region.CodeSource(src)` returns a same-length, line-preserving buffer
  holding only that single region, so callers can extract each region
  independently while preserving original `.astro` line numbers.
- `Scope(region)` and `SameScope(a, b)` encode Astro's runtime scope boundary:
  `frontmatter` and `template` share the server scope, while each `script:N`
  block is its own isolated client scope.
- `ScanCode(src, start, end)` applies the expression rules to plain code; the
  lexical (`CGO_ENABLED=0`) path uses it for top-level statements.

## Gotchas / invariants

- The closing `---` fence is found only at a line start outside strings,
  comments, and template literals. Quoted strings stop at a newline, which
  bounds the effect of an unrecognized regex literal to one line. Nested
  template literals (`${`...`}`) are capped at depth 64 and emit an
  `excessive_nesting` diagnostic on pathological input.
- Frontmatter and client `<script>` blocks are separate runtime scopes in
  Astro. `localgraph` extracts each `Region` independently via
  `Region.CodeSource(src)` and tags declarations and references with their
  region ID (`frontmatter`, `template`, or `script:N`) so same-file
  resolution keeps frontmatter+template together and isolates every `<script>`
  block from frontmatter and from other `<script>` blocks.
- `<style>` and `is:raw` bodies are skipped. JSON data scripts are skipped
  without a diagnostic. Any other non-JS script language is a diagnostic.
- No imports from `localgraph`; no cgo.
