# astro

## Purpose

Pure-Go region splitter for Astro component files (`.astro`) used by
`localgraph` to index pages, layouts, and components natively.

## Contract

- `Parse(src) Document` never fails. It returns:
  - `Regions`: the frontmatter and every JavaScript/TypeScript `<script>` body
    (`<script>`, `<script is:inline>`, `<script type="module">`,
    `lang="ts"`), as byte ranges with 1-based start/end lines.
  - `TemplateRefs`: `component` refs for PascalCase or dotted tags (`<Badge />`,
    `<UI.Card>`; never lowercase HTML or custom elements), and `call` /
    `reference` refs from `{expressions}` and attribute expressions, including
    JSX nested inside expressions.
  - `Diagnostics`: regions that could not be analyzed. Reasons:
    `unclosed_frontmatter`, `unclosed_script`, `malformed_tag`,
    `unsupported_script_language`, `unclosed_element`, `unclosed_comment`,
    `unclosed_expression`, `script_in_expression`.
- `Document.CodeSource(src)` returns a buffer of the same length and line
  structure holding only the code regions, with a `;` written after each
  region so regions never merge into one statement.
- `ScanCode(src, start, end)` applies the expression rules to plain code; the
  lexical (`CGO_ENABLED=0`) path uses it for top-level statements.

## Gotchas / invariants

- The closing `---` fence is found only at a line start outside strings,
  comments, and template literals. Quoted strings stop at a newline, which
  bounds the effect of an unrecognized regex literal to one line.
- Frontmatter and client scripts are separate runtime scopes in Astro, but
  `CodeSource` places them in one buffer, so heuristic same-file resolution can
  bind a script call to a frontmatter function of the same name.
- `<style>` and `is:raw` bodies are skipped. JSON data scripts are skipped
  without a diagnostic. Any other non-JS script language is a diagnostic.
- No imports from `localgraph`; no cgo.
