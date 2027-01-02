// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypecheck

import (
	"os"
	"testing"
)

func hasBlockerKind(blockers []Blocker, kind string) bool {
	for _, b := range blockers {
		if b.Kind == kind {
			return true
		}
	}
	return false
}

func TestScanFileASTBlockersPositiveAndNegative(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		src       string
		wantKinds []string
		wantGen   bool
		wantTag   bool
	}{
		{
			name: "clean_file_no_blockers",
			src:  "package p\n\nimport \"fmt\"\n\nfunc Foo() { fmt.Println(\"ok\") }\n",
		},
		{
			name:      "reflect_usage",
			src:       "package p\n\nimport _ \"reflect\"\n",
			wantKinds: []string{BlockerReflectUsage},
		},
		{
			name:      "unsafe_usage",
			src:       "package p\n\nimport u \"unsafe\"\n\nvar _ = u.Sizeof(0)\n",
			wantKinds: []string{BlockerUnsafeUsage},
		},
		{
			name:      "plugin_usage",
			src:       "package p\n\nimport \"plugin\"\n\nvar _ = plugin.Open\n",
			wantKinds: []string{BlockerPluginUsage},
		},
		{
			name:      "cgo_import_C",
			src:       "package p\n\nimport \"C\"\n",
			wantKinds: []string{BlockerCgoUsage},
		},
		{
			name:      "cgo_export_directive",
			src:       "package p\n\n//export GoCallback\nfunc GoCallback() {}\n",
			wantKinds: []string{BlockerCgoUsage},
		},
		{
			name: "regular_comment_not_cgo_export",
			src:  "package p\n\n// export something in prose\nfunc Foo() {}\n",
		},
		{
			name:      "go_linkname_directive",
			src:       "package p\n\n//go:linkname local runtime.nanotime\nfunc local() int64\n",
			wantKinds: []string{BlockerGoLinkname},
		},
		{
			name:      "go_embed_directive",
			src:       "package p\n\nimport _ \"embed\"\n\n//go:embed data.txt\nvar data string\n",
			wantKinds: []string{BlockerGoEmbed},
		},
		{
			name:      "text_template_dispatch",
			src:       "package p\n\nimport \"text/template\"\n\nvar _ = template.New\n",
			wantKinds: []string{BlockerTemplateDispatch},
		},
		{
			name:      "html_template_dispatch",
			src:       "package p\n\nimport \"html/template\"\n\nvar _ = template.New\n",
			wantKinds: []string{BlockerTemplateDispatch},
		},
		{
			name:      "encoding_reflection_json_with_tagged_struct",
			src:       "package p\n\nimport \"encoding/json\"\n\ntype User struct { Name string `json:\"name\"` }\nvar _ = json.Marshal\n",
			wantKinds: []string{BlockerEncodingReflection},
		},
		{
			name:      "encoding_reflection_yaml_with_tagged_struct",
			src:       "package p\n\nimport \"gopkg.in/yaml.v3\"\n\ntype Cfg struct { Key string `yaml:\"key\"` }\nvar _ = yaml.Marshal\n",
			wantKinds: []string{BlockerEncodingReflection},
		},
		{
			name:      "encoding_reflection_toml_with_tagged_struct",
			src:       "package p\n\nimport \"github.com/BurntSushi/toml\"\n\ntype Cfg struct { Key string `toml:\"key\"` }\nvar _ = toml.Decode\n",
			wantKinds: []string{BlockerEncodingReflection},
		},
		{
			name:      "encoding_reflection_pelletier_toml_v2_with_tagged_struct",
			src:       "package p\n\nimport \"github.com/pelletier/go-toml/v2\"\n\ntype Cfg struct { Key string `toml:\"key\"` }\nvar _ = toml.Marshal\n",
			wantKinds: []string{BlockerEncodingReflection},
		},
		{
			name:      "encoding_reflection_xml_and_gob_with_tagged_struct",
			src:       "package p\n\nimport (\n\t\"encoding/xml\"\n\t\"encoding/gob\"\n)\n\ntype Msg struct { ID int `xml:\"id\"` }\nvar _ = xml.Marshal\nvar _ = gob.NewEncoder\n",
			wantKinds: []string{BlockerEncodingReflection},
		},
		{
			name: "encoding_json_without_tagged_struct_is_unblocked",
			src:  "package p\n\nimport \"encoding/json\"\n\ntype Plain struct { Name string }\nvar _ = json.Valid\n",
		},
		{
			name:      "unmodeled_router_gorilla_mux",
			src:       "package p\n\nimport \"github.com/gorilla/mux\"\n\nvar _ = mux.NewRouter\n",
			wantKinds: []string{BlockerUnmodeledRouter},
		},
		{
			name:      "unmodeled_router_grpc",
			src:       "package p\n\nimport \"google.golang.org/grpc\"\n\nvar _ = grpc.NewServer\n",
			wantKinds: []string{BlockerUnmodeledRouter},
		},
		{
			name:      "unmodeled_router_gorm",
			src:       "package p\n\nimport \"gorm.io/gorm\"\n\nvar _ = gorm.Open\n",
			wantKinds: []string{BlockerUnmodeledRouter},
		},
		{
			name:      "unmodeled_router_urfave_cli_v2_subpkg",
			src:       "package p\n\nimport \"github.com/urfave/cli/v2\"\n\nvar _ = cli.NewApp\n",
			wantKinds: []string{BlockerUnmodeledRouter},
		},
		{
			name:      "unmodeled_router_fx_dig_wire_asynq_temporal_gqlgen_sqlx_ent_bun_scany",
			src:       "package p\n\nimport (\n\t_ \"go.uber.org/fx\"\n\t_ \"go.uber.org/dig\"\n\t_ \"github.com/google/wire\"\n\t_ \"github.com/hibiken/asynq\"\n\t_ \"go.temporal.io/sdk/worker\"\n\t_ \"github.com/99designs/gqlgen/graphql\"\n\t_ \"github.com/jmoiron/sqlx\"\n\t_ \"entgo.io/ent\"\n\t_ \"github.com/uptrace/bun\"\n\t_ \"github.com/georgysavva/scany/v2/pgxscan\"\n)\n",
			wantKinds: []string{BlockerUnmodeledRouter},
		},
		{
			name: "modeled_routers_not_flagged_as_unmodeled",
			src:  "package p\n\nimport (\n\t_ \"net/http\"\n\t_ \"github.com/go-chi/chi/v5\"\n\t_ \"github.com/gin-gonic/gin\"\n\t_ \"github.com/labstack/echo/v4\"\n\t_ \"github.com/gofiber/fiber/v2\"\n\t_ \"github.com/spf13/cobra\"\n)\n",
		},
		{
			name:    "generated_file_detected",
			src:     "// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage p\n",
			wantGen: true,
		},
		{
			name:    "go_build_constraint_detected",
			src:     "//go:build linux && amd64\n\npackage p\n",
			wantTag: true,
		},
		{
			name:    "plus_build_constraint_detected",
			src:     "// +build windows\n\npackage p\n",
			wantTag: true,
		},
		{
			name:      "syntax_error_still_detects_directives",
			src:       "// Code generated by tool. DO NOT EDIT.\n//go:build custom\npackage p\n//go:linkname a b\n//go:embed f\n//export Fn\nfunc broken( {\n",
			wantKinds: []string{BlockerGoLinkname, BlockerGoEmbed, BlockerCgoUsage},
			wantGen:   true,
			wantTag:   true,
		},
		{
			name:      "indented_go_linkname_directive_detected",
			src:       "package p\n\n //go:linkname local runtime.nanotime\nfunc local() int64\n",
			wantKinds: []string{BlockerGoLinkname},
		},
		{
			name:      "indented_go_embed_and_cgo_export_detected",
			src:       "package p\n\n\t//go:embed data.txt\nvar data string\n  //export IndentedCallback\nfunc IndentedCallback() {}\n",
			wantKinds: []string{BlockerGoEmbed, BlockerCgoUsage},
		},
		{
			name:      "extended_dynamic_dispatch_rpc_and_config_libraries",
			src:       "package p\n\nimport (\n\t_ \"net/rpc\"\n\t_ \"connectrpc.com/connect\"\n\t_ \"github.com/valyala/fasthttp\"\n\t_ \"github.com/go-playground/validator/v10\"\n\t_ \"github.com/mitchellh/mapstructure\"\n\t_ \"github.com/spf13/viper\"\n)\n",
			wantKinds: []string{BlockerUnmodeledRouter},
		},
		{
			name: "directives_inside_raw_string_literal_ignored",
			src:  "package p\n\nconst fixture = `\n// Code generated by tool. DO NOT EDIT.\n//go:build linux\n// +build linux\n//go:embed data.txt\n//go:linkname foo runtime.foo\n//export FakeCallback\n`\n",
		},
		{
			name: "directives_inside_interpreted_string_and_block_comment_ignored",
			src:  "package p\n\n/*\n//go:embed block.txt\n//go:linkname a b\n//export BlockCb\n*/\nconst s = \"//go:embed str.txt\"\nvar x = 1 //go:embed trailing.txt\n",
		},
		{
			name:    "multiline_block_comment_before_build_tag_and_generated_header",
			src:     "/*\nLicense header\n*/\n// Code generated by gen. DO NOT EDIT.\n//go:build linux\n\npackage p\n",
			wantGen: true,
			wantTag: true,
		},
		{
			name: "trailing_directives_after_multiline_raw_string_closing_line_ignored",
			src:  "package p\n\nconst a = `line1\nline2` //go:embed fake.txt\nconst b = `line1\nline2` //go:linkname foo bar\nconst c = `line1\nline2` //export FakeCb\n",
		},
		{
			name: "trailing_directives_after_inline_and_multiline_block_comments_ignored",
			src:  "package p\n\n/* note */ //go:embed inline.txt\n/*\nmulti\n*/ //go:embed multiline.txt\n/* note */ //go:linkname a b\n/* note */ //export Cb\n",
		},
		{
			name:    "utf8_bom_with_syntax_error_still_detects_generated_and_build_tag",
			src:     "\xef\xbb\xbf// Code generated by tool. DO NOT EDIT.\n//go:build custom\nfunc broken( {\n",
			wantGen: true,
			wantTag: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			scan := ScanFileAST("pkg/sample.go", []byte(tc.src))
			if scan.Generated != tc.wantGen {
				t.Fatalf("Generated = %v, want %v", scan.Generated, tc.wantGen)
			}
			if scan.HasBuildTags != tc.wantTag {
				t.Fatalf("HasBuildTags = %v, want %v", scan.HasBuildTags, tc.wantTag)
			}
			if len(tc.wantKinds) == 0 && len(scan.Blockers) != 0 {
				t.Fatalf("expected 0 blockers, got %+v", scan.Blockers)
			}
			for _, want := range tc.wantKinds {
				if !hasBlockerKind(scan.Blockers, want) {
					t.Fatalf("missing expected blocker %q in %+v", want, scan.Blockers)
				}
			}
		})
	}
}

func TestUnmodeledRouterPrefixesIndividuallyPinned(t *testing.T) {
	t.Parallel()

	pinnedImports := []string{
		"net/rpc",
		"connectrpc.com/connect",
		"github.com/gorilla/mux",
		"github.com/gorilla/rpc",
		"github.com/julienschmidt/httprouter",
		"github.com/valyala/fasthttp",
		"github.com/go-kit/kit",
		"github.com/urfave/cli/v2",
		"google.golang.org/grpc",
		"go.uber.org/fx",
		"go.uber.org/dig",
		"github.com/google/wire",
		"github.com/hibiken/asynq",
		"go.temporal.io/sdk/worker",
		"github.com/99designs/gqlgen/graphql",
		"github.com/jmoiron/sqlx",
		"gorm.io/gorm",
		"entgo.io/ent",
		"github.com/uptrace/bun",
		"github.com/georgysavva/scany/v2/pgxscan",
		"github.com/go-playground/validator/v10",
		"github.com/mitchellh/mapstructure",
		"github.com/spf13/viper",
		"github.com/kelseyhightower/envconfig",
		"github.com/caarlos0/env/v11",
	}
	if len(pinnedImports) != len(unmodeledRouterPrefixes) {
		t.Fatalf("pinnedImports len = %d, want %d (keep every unmodeledRouterPrefixes entry individually pinned)",
			len(pinnedImports), len(unmodeledRouterPrefixes))
	}
	for _, imp := range pinnedImports {
		t.Run(imp, func(t *testing.T) {
			t.Parallel()
			src := "package p\n\nimport _ \"" + imp + "\"\n"
			scan := ScanFileAST("pkg/single.go", []byte(src))
			if !hasBlockerKind(scan.Blockers, BlockerUnmodeledRouter) {
				t.Fatalf("import %q did not emit %s; blockers=%+v", imp, BlockerUnmodeledRouter, scan.Blockers)
			}
		})
	}
}

func TestScanFileASTRealDirectiveAfterRawStringReportsExactLine(t *testing.T) {
	t.Parallel()

	src := "package p\n\nconst fixture = `\n//go:embed fake.txt\n//go:linkname fake runtime.fake\n`\n\n//go:embed real.txt\nvar realData string\n"
	scan := ScanFileAST("pkg/sample.go", []byte(src))
	if len(scan.Blockers) != 1 {
		t.Fatalf("expected exactly 1 blocker, got %+v", scan.Blockers)
	}
	got := scan.Blockers[0]
	if got.Kind != BlockerGoEmbed || got.Line != 8 {
		t.Fatalf("got blocker %+v, want kind=%s line=8", got, BlockerGoEmbed)
	}
}

func TestScanFileASTAnalyzeBlockersTestHasNoFalsePositiveEmbed(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("analyze_blockers_test.go")
	if err != nil {
		t.Fatalf("read analyze_blockers_test.go: %v", err)
	}
	scan := ScanFileAST("internal/storage/localgraph/gotypecheck/analyze_blockers_test.go", data)
	if len(scan.Blockers) != 0 {
		t.Fatalf("expected 0 blockers in analyze_blockers_test.go, got %+v", scan.Blockers)
	}
	if scan.Generated || scan.HasBuildTags {
		t.Fatalf("expected Generated=false HasBuildTags=false, got Generated=%v HasBuildTags=%v", scan.Generated, scan.HasBuildTags)
	}
}

func TestScanFileASTCRLFAndIndentedGeneratedHeader(t *testing.T) {
	t.Parallel()

	crlfSrc := "// Code generated by mockgen. DO NOT EDIT.\r\n//go:build linux\r\n\r\npackage p\r\n\r\n//go:embed data.txt\r\nvar data string\r\n"
	scan := ScanFileAST("pkg/crlf.go", []byte(crlfSrc))
	if !scan.Generated {
		t.Errorf("CRLF generated header not detected")
	}
	if !scan.HasBuildTags {
		t.Errorf("CRLF //go:build tag not detected")
	}
	if !hasBlockerKind(scan.Blockers, BlockerGoEmbed) {
		t.Errorf("CRLF //go:embed directive not detected; blockers=%+v", scan.Blockers)
	}

	// scanRawDirectives enforces column-1 placement for the generated header marker.
	var indentedScan FileASTScan
	scanRawDirectives("pkg/indented.go", []byte("  // Code generated by tool. DO NOT EDIT.\npackage p\n"), &indentedScan)
	if indentedScan.Generated {
		t.Errorf("indented generated header must not set Generated=true")
	}
}
