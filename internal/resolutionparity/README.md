# resolutionparity

Cross-extractor parity tests. `localgraph_go_ast_parity_test.go` proves
pure-Go `go/ast` declaration extraction matches the canonical tree-sitter
Go declaration table on function, method, struct, and interface names and
starting line numbers.
