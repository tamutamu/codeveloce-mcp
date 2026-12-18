package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

func TestServerAdvertisesDiscoverableMetadata(t *testing.T) {
	server := New(nil, "test-version")
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "metadata-test", Version: "1"}, nil)
	clientSession, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = clientSession.Close()
		_ = serverSession.Wait()
	})

	info := clientSession.InitializeResult().ServerInfo
	if info.Title == "" {
		t.Fatal("server initialization omitted its human-readable title")
	}
	listed, err := clientSession.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Title == "" || tool.Description == "" {
			t.Fatalf("tool %q omitted discovery metadata: title=%q description=%q", tool.Name, tool.Title, tool.Description)
		}
	}
}

var expectedTools = []string{
	"search_symbols", "get_definition", "find_references",
	"get_incoming_calls", "find_implementations", "rename_symbol",
	"describe_symbol", "file_outline", "check_errors", "refactor",
	"follow_definition", "resolve_imports", "edit_uses", "review_changes",
}

func TestMinimalLSPToolSurface(t *testing.T) {
	ds := definitions()
	if len(ds) != len(expectedTools) {
		t.Fatalf("got %d tools, want %d", len(ds), len(expectedTools))
	}
	seen := map[string]bool{}
	for i, d := range ds {
		if d.name != expectedTools[i] {
			t.Fatalf("tool[%d] = %q, want %q", i, d.name, expectedTools[i])
		}
		if seen[d.name] {
			t.Fatalf("duplicate tool: %s", d.name)
		}
		seen[d.name] = true
		if d.schema["type"] != "object" || d.call == nil {
			t.Fatalf("invalid definition: %s", d.name)
		}
	}
	for _, deleted := range []string{
		"find_symbol", "get_symbol_outline", "get_symbol_context", "get_semantic_slice",
		"impact_analysis", "verify_change", "get_symbol", "onboard",
		"preview_rename", "format_document", "get_code_actions", "apply_code_action",
		"get_diagnostics", "list_workspace_symbols", "get_document_symbols", "get_hover",
		"inspect_symbol", "get_type_definition", "get_declaration", "get_outgoing_calls",
		"get_supertypes", "get_subtypes",
	} {
		if seen[deleted] {
			t.Fatalf("obsolete tool remains: %s", deleted)
		}
	}
}

func TestToolCatalogStaysSmall(t *testing.T) {
	ds := definitions()
	catalog := make([]*mcp.Tool, 0, len(ds))
	for _, d := range ds {
		catalog = append(catalog, &mcp.Tool{Name: d.name, Description: d.description, InputSchema: d.schema, OutputSchema: objectSchema(), Annotations: toolAnnotations(d.name)})
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 20*1024 {
		t.Fatalf("MCP tool catalog uses %d bytes", len(encoded))
	}
}

func TestDirectTargetToolsUseShortInputs(t *testing.T) {
	want := map[string][]string{
		"get_definition":       {"path", "line", "name", "column"},
		"find_references":      {"path", "symbol_path"},
		"find_implementations": {"path", "symbol_path"},
		"get_incoming_calls":   {"path", "symbol_path"},
		"rename_symbol":        {"path", "symbol_path", "new_name", "apply", "uses_only"},
	}
	byName := map[string]definition{}
	for _, d := range definitions() {
		byName[d.name] = d
	}
	for name, keys := range want {
		d, ok := byName[name]
		if !ok {
			t.Fatalf("missing %s", name)
		}
		p := d.schema["properties"].(map[string]any)
		if len(p) != len(keys) {
			t.Fatalf("%s properties = %v, want %v", name, keysOf(p), keys)
		}
		for _, key := range keys {
			if _, ok := p[key]; !ok {
				t.Fatalf("%s missing %s", name, key)
			}
		}
		for _, v := range schemaRequired(d.schema) {
			if v == "language" {
				t.Fatalf("%s still requires language", name)
			}
		}
	}
}

func keysOf(p map[string]any) []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	return out
}

func schemaRequired(schema map[string]any) []string {
	raw, _ := schema["required"].([]string)
	return raw
}

func TestSimpleServerInstructions(t *testing.T) {
	// Codex shows only the first ~247 characters before the MCP is opened. That
	// preview must be the measured v3 text, which drives the six relation tools.
	// The import phrase pointed at refactor until 2026-11-29: the agent then
	// applied one quick fix per name (12 refactor calls, +188% time on the
	// Hono imports task) even after resolve_imports had returned every line.
	const preview = "Rename: rename_symbol first, not rg or sed. Who calls it: get_incoming_calls. Every use, tests included: find_references. Implementers: find_implementations. Declaration a call runs: get_definition. Missing imports: resolve_imports(apply=true)."
	if !strings.HasPrefix(serverInstructions, preview) || len(preview) > 247 {
		t.Fatalf("instructions must start with the measured preview text: %q", serverInstructions)
	}
	if len(serverInstructions) > 450 {
		t.Fatalf("instructions too long: %d", len(serverInstructions))
	}
	for _, d := range definitions() {
		if !strings.Contains(serverInstructions, d.name) {
			t.Fatalf("instructions never name %s, so the agent has no reason to open the MCP for it", d.name)
		}
	}
	for _, deleted := range []string{"impact_analysis", "get_semantic_slice", "get_symbol_context", "verify_change", "inspect_symbol", "get_diagnostics", "get_hover"} {
		if strings.Contains(serverInstructions, deleted) {
			t.Fatalf("removed tool remains in instructions: %s", deleted)
		}
	}
	for _, wanted := range []string{
		"Missing imports: resolve_imports",
		"Verify an edit: check_errors",
		"Members: describe_symbol",
	} {
		if !strings.Contains(serverInstructions, wanted) {
			t.Fatalf("instructions missing %q", wanted)
		}
	}
	if strings.Contains(serverInstructions, "Test: rg") {
		t.Fatal("normal edits must not be sent to rg")
	}
	if strings.Contains(serverInstructions, "not a file") {
		t.Fatal("a named file is the input of five tools; the preview must not tell the model to skip them")
	}
}

func TestWritesAreExplicitAndReadsStayReadOnly(t *testing.T) {
	writes := map[string]bool{"rename_symbol": true, "refactor": true, "resolve_imports": true, "edit_uses": true}
	for _, d := range definitions() {
		a := toolAnnotations(d.name)
		if a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Fatalf("open world: %s", d.name)
		}
		if writes[d.name] {
			if a.DestructiveHint == nil || !*a.DestructiveHint || a.ReadOnlyHint {
				t.Fatalf("missing write annotation: %s", d.name)
			}
		} else if !a.ReadOnlyHint {
			t.Fatalf("read tool unmarked: %s", d.name)
		}
	}
}

func TestCatalogHasTheTools(t *testing.T) {
	defs := definitions()
	if len(defs) != len(expectedTools) {
		t.Fatalf("catalog has %d tools, want %d", len(defs), len(expectedTools))
	}
	for i, name := range expectedTools {
		if defs[i].name != name {
			t.Fatalf("tool %d is %s, want %s", i, defs[i].name, name)
		}
	}
	catalog := make([]*mcp.Tool, 0, len(defs))
	for _, d := range defs {
		catalog = append(catalog, &mcp.Tool{Name: d.name, Description: d.description, InputSchema: d.schema, OutputSchema: objectSchema(), Annotations: toolAnnotations(d.name)})
	}
	data, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	// Resent on every model turn, but a stable prefix the prompt cache serves.
	// 6800 until edit_uses (2026-12-18, about 150 tokens per turn).
	if len(data) > 7500 {
		t.Fatalf("catalog is %d bytes, want <= 7500", len(data))
	}
}

func TestRelationToolsReturnMatchingLines(t *testing.T) {
	for _, name := range []string{"get_definition", "find_implementations", "get_incoming_calls"} {
		in := map[string]any{}
		prepareRelationInput(name, in)
		if in["relation_view"] != "lines" {
			t.Fatalf("%s view = %v", name, in["relation_view"])
		}
	}
}

func TestReferencesAlwaysReturnLines(t *testing.T) {
	base := definition{call: func(_ context.Context, _ *tools.Engine, in map[string]any) (map[string]any, error) {
		return map[string]any{"relation_view": in["relation_view"], "reference_view": in["reference_view"]}, nil
	}}
	in := map[string]any{"path": "a.go", "symbol_path": "Run", "reference_view": "files"}
	out, err := referenceLines(context.Background(), nil, base, in)
	if err != nil {
		t.Fatal(err)
	}
	if out["relation_view"] != "lines" || out["reference_view"] != nil {
		t.Fatalf("references = %#v, want every matching line", out)
	}
}

func TestRenameRemainsDestructive(t *testing.T) {
	if !*toolAnnotations("rename_symbol").DestructiveHint {
		t.Fatal("rename apply must remain marked destructive")
	}
	if !toolAnnotations("find_references").ReadOnlyHint {
		t.Fatal("find_references should be read-only")
	}
}

func TestTextOnlyModeDoesNotDuplicateStructuredPayload(t *testing.T) {
	payload := map[string]any{"symbols": []string{"one", "two"}}
	both := resultWithFormat(payload, false, "both")
	textOnly := resultWithFormat(payload, false, "text")
	if both.StructuredContent == nil || textOnly.StructuredContent != nil {
		t.Fatal("MCP result format did not control duplication")
	}
	if len(textOnly.Content) != 1 || outputSchemaForFormat("text") != nil || outputSchemaForFormat("both") == nil {
		t.Fatal("invalid text-only protocol contract")
	}
	wireBoth, err := json.Marshal(both)
	if err != nil {
		t.Fatal(err)
	}
	wireText, err := json.Marshal(textOnly)
	if err != nil {
		t.Fatal(err)
	}
	if len(wireText) >= len(wireBoth) {
		t.Fatalf("text-only payload did not shrink: text=%d both=%d", len(wireText), len(wireBoth))
	}
}

// A call with only the required fields must identify a target. find_references
// and rename_symbol used to accept {path} alone and then fail with "specify
// exactly one of symbol_id, symbol_path, or path with line and column".
func TestRequiredFieldsIdentifyATarget(t *testing.T) {
	for _, d := range definitions() {
		switch d.name {
		case "search_symbols", "file_outline", "check_errors", "refactor", "resolve_imports", "review_changes":
			continue // file-level or workspace-level, not a symbol target
		}
		required := map[string]bool{}
		for _, v := range schemaRequired(d.schema) {
			required[v] = true
		}
		if !required["symbol_path"] && !(required["path"] && required["name"]) {
			t.Errorf("%s requires %v, which does not name a symbol", d.name, schemaRequired(d.schema))
		}
	}
}

func TestMissingRequiredArgumentNamesParametersAndExample(t *testing.T) {
	err := requireArguments("find_references", []string{"path", "symbol_path"}, map[string]any{"path": "src/a.ts"})
	if err == nil {
		t.Fatal("missing symbol_path accepted")
	}
	want := `find_references needs symbol_path, e.g. find_references(path="src/utils/url.ts", symbol_path="mergePath")`
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q", err)
	}
	if requireArguments("find_references", []string{"path", "symbol_path"}, map[string]any{"path": "a", "symbol_path": "b"}) != nil {
		t.Fatal("complete arguments rejected")
	}
}

func TestToolPanicBecomesAnError(t *testing.T) {
	for _, d := range definitions() {
		if d.name != "file_outline" {
			continue
		}
		// A nil engine makes the call dereference nil.
		_, err := d.call(context.Background(), nil, map[string]any{"path": "a.ts"})
		if err == nil || !strings.Contains(err.Error(), "failed unexpectedly") {
			t.Fatalf("err = %v", err)
		}
		return
	}
	t.Fatal("file_outline not defined")
}
