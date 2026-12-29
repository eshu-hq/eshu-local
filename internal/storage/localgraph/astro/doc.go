// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package astro splits Astro component sources (.astro) into the regions a
// JavaScript/TypeScript extractor can analyze, without a Node.js toolchain or
// a generated TSX snapshot.
//
// Parse records the frontmatter (the TypeScript between the leading "---"
// fences) and every client-side <script> body whose language is JavaScript or
// TypeScript as Regions, emits template references (PascalCase or dotted
// component tags, calls and bare identifiers inside {expressions}) as Refs
// with 1-based source lines, and reports every region it cannot analyze as a
// Diagnostic (unclosed frontmatter, unclosed or malformed tags, unsupported
// script languages such as lang="coffee", scripts nested in expressions).
// Document.CodeSource returns a same-length, line-preserving buffer holding
// only the code regions, so an extractor's line numbers are the .astro line
// numbers by construction. <style> bodies, HTML comments, and is:raw content
// are never treated as code. JSON data blocks (application/ld+json, importmap)
// are skipped without a diagnostic because they declare no symbols.
//
// The package is pure Go, has no cgo dependency, and must not import its
// parent localgraph package.
package astro
