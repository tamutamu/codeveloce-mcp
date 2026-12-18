package mcpserver

import (
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestImplementationReadableCoversInheritedImplementers(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_implementations", map[string]any{
		"locations": []core.Location{{
			Path:    "src/child.ts",
			Range:   core.Range{Start: core.Position{Line: 2, Column: 14}, End: core.Position{Line: 2, Column: 19}},
			Preview: "export class Child extends Real {",
		}},
		"meta": core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("render failed")
	}
	if !strings.Contains(text, "including through a base type") {
		t.Fatalf("missing inherited-implementer note:\n%s", text)
	}
	if !strings.Contains(text, " — Child") {
		t.Fatalf("class name must appear in the heading:\n%s", text)
	}
	if strings.Contains(text, "Matching line:") {
		t.Fatalf("listing implementations should not repeat the matching line:\n%s", text)
	}
}

func TestReferenceAndCallerReadablesAreCompleteLists(t *testing.T) {
	for _, name := range []string{"find_references", "get_incoming_calls"} {
		key := "locations"
		if name == "get_incoming_calls" {
			key = "calls"
		}
		text, ok := renderAgentSourceResponse(name, map[string]any{
			key: []map[string]any{{
				"path": "src/a.ts", "preview": "name.current()",
				"range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(6)}},
			}},
			"meta": core.Meta{Complete: true},
		})
		if !ok {
			t.Fatalf("%s did not render", name)
		}
		if name == "get_incoming_calls" && !strings.Contains(text, "Tests and other uses are in find_references.") {
			t.Fatalf("%s missing complete-list note:\n%s", name, text)
		}
		if name == "find_references" && !strings.Contains(text, "src/a.ts:3: name.current()\n") {
			t.Fatalf("%s missing path:line list:\n%s", name, text)
		}
		if name == "find_references" && !strings.Contains(text, "Complete sorted list") {
			t.Fatalf("%s missing sorted note:\n%s", name, text)
		}
		if name == "find_references" && strings.Contains(text, "Do not call find_references again") {
			t.Fatalf("%s must allow a later refresh:\n%s", name, text)
		}
	}
}

func TestImplementationSourceExplainsScope(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_implementations", map[string]any{
		"locations": []map[string]any{{
			"path":   "src/router/linear-router/router.ts",
			"source": "export class LinearRouter<T> implements Router<T> {\n  add() {}\n}\n",
			"range":  map[string]any{"start": map[string]any{"line": float64(9), "column": float64(1)}},
		}},
	})
	if !ok {
		t.Fatal("find_implementations did not render")
	}
	if !strings.Contains(text, "These class bodies implement the interface") || strings.Contains(text, "Do not rg") {
		t.Fatalf("missing implementation scope:\n%s", text)
	}
	if !strings.Contains(text, "export class LinearRouter") {
		t.Fatalf("missing class body:\n%s", text)
	}
}

func TestReferenceLocationsAreSorted(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/b.ts", "preview": "b()", "range": map[string]any{"start": map[string]any{"line": float64(2), "column": float64(1)}}},
			{"path": "src/a.ts", "preview": "a()", "range": map[string]any{"start": map[string]any{"line": float64(9), "column": float64(1)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("find_references did not render")
	}
	if strings.Index(text, "src/a.ts:9: a()\n") > strings.Index(text, "src/b.ts:2: b()\n") {
		t.Fatalf("locations are not sorted:\n%s", text)
	}
	if strings.Contains(text, "Matching line:") {
		t.Fatalf("matching lines invite a second check:\n%s", text)
	}
}

func TestReferenceLocationsDropDuplicateLines(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/router.ts", "preview": "import { checkOptionalParameter as expandOptional } from '../../utils/url'", "range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(1)}}},
			{"path": "src/router.ts", "preview": "import { checkOptionalParameter as expandOptional } from '../../utils/url'", "range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(10)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("find_references did not render")
	}
	if strings.Count(text, "src/router.ts:3:") != 1 {
		t.Fatalf("duplicate edit line was repeated:\n%s", text)
	}
}

func TestAppliedRenameSaysTheEditsAreWritten(t *testing.T) {
	text, ok := renderAppliedRename(map[string]any{
		"applied": true, "new_name": "treeRepositoryOf", "edit_count": 2, "file_count": 1,
		"not_renamed": map[string]any{"count": 1, "lines": []map[string]any{
			{"path": "src/client/utils.ts", "line": 11, "text": "export const mergePath = (base: string, path: string) => {"},
		}},
	})
	if !ok {
		t.Fatal("applied rename did not render")
	}
	for _, part := range []string{"Edits are already written.", "Verify with check_errors()", "not_renamed", "treeRepositoryOf", "src/client/utils.ts"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in %s", part, text)
		}
	}
	if strings.Contains(text, "export const mergePath") {
		t.Fatalf("kept lines were sent back to the model:\n%s", text)
	}
	withMentions, _ := renderAppliedRename(map[string]any{
		"applied": true, "new_name": "joinRoutePath", "edit_count": 28, "file_count": 3,
		"mentions": map[string]any{"count": 2, "lines": []map[string]any{
			{"path": "src/utils/url.ts", "line": 182, "text": "* joinRoutePath('/api', '/users')"},
			{"path": "src/utils/url.test.ts", "line": 250, "text": "describe('joinRoutePath', () => {"},
		}},
	})
	if !strings.Contains(withMentions, "Comments and strings naming it in the edited files were updated too (2 lines).") || !strings.Contains(withMentions, `"mentions":{"count":2,"paths":["src/utils/url.test.ts","src/utils/url.ts"]}`) {
		t.Fatalf("mentions not reported:\n%s", withMentions)
	}
	if _, ok := renderAppliedRename(map[string]any{"applied": false}); ok {
		t.Fatal("a preview is not an applied rename")
	}
	preview, ok := renderRenamePreview(map[string]any{"applied": false, "edit_count": 28, "file_count": 3})
	if !ok || !strings.Contains(preview, "apply=true") || strings.Contains(preview, "sample_edits") {
		t.Fatalf("preview should only say to apply, got %q", preview)
	}
}

// An empty list used to say "Answer with this path and line" or "Complete
// sorted list ... Do not rg", which stopped the agent on a wrong answer.
func TestEmptyRelationResultIsNotPresentedAsAFinalAnswer(t *testing.T) {
	for _, tc := range []struct{ name, key, want string }{
		{"get_definition", "locations", "No declaration found"},
		{"find_references", "locations", "No use sites found"},
		{"find_implementations", "locations", "No implementing classes found"},
		{"get_incoming_calls", "calls", "No callers found"},
	} {
		text, ok := renderAgentSourceResponse(tc.name, map[string]any{tc.key: []map[string]any{}, "meta": core.Meta{Complete: true}})
		if !ok {
			t.Fatalf("%s did not render", tc.name)
		}
		if !strings.Contains(text, tc.want) {
			t.Errorf("%s: missing %q in %q", tc.name, tc.want, text)
		}
		for _, bad := range []string{"Answer with", "Complete sorted list", "Update from this list", "Do not rg"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s: empty result still says %q: %q", tc.name, bad, text)
			}
		}
	}
}

// A truncated reference list used to switch to one heading per hit.
func TestTruncatedReferencesStayACompactList(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/b.ts", "preview": "b()", "range": map[string]any{"start": map[string]any{"line": float64(2), "column": float64(1)}}},
			{"path": "src/a.ts", "preview": "a()", "range": map[string]any{"start": map[string]any{"line": float64(9), "column": float64(1)}}},
		},
		"meta": core.Meta{Truncated: true},
	})
	if !ok {
		t.Fatal("find_references did not render")
	}
	if !strings.Contains(text, "src/a.ts:9: a()\nsrc/b.ts:2: b()\n") {
		t.Fatalf("truncated references are not a sorted list:\n%s", text)
	}
	if strings.Contains(text, "###") || strings.Contains(text, "Complete sorted list") {
		t.Fatalf("truncated references rendered as headings or as complete:\n%s", text)
	}
	if !strings.Contains(text, "truncated") {
		t.Fatalf("truncation is not reported:\n%s", text)
	}
}

func TestIncompleteReferencesShowTheWarningAndAreNotFinal(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/a.ts", "preview": "a()", "range": map[string]any{"start": map[string]any{"line": float64(9), "column": float64(1)}}},
		},
		"meta": core.Meta{Complete: false, Warnings: []string{"project warm-up found more than 512 files mentioning \"New\"; results may miss files that were not opened"}},
	})
	if !ok {
		t.Fatal("find_references did not render")
	}
	if !strings.Contains(text, "Incomplete: project warm-up found more than 512") || strings.Contains(text, "Complete sorted list") {
		t.Fatalf("incomplete list rendered as final:\n%s", text)
	}
}

// The heading used the caller's declaration line while "Matching line" showed
// the call site, so the line number and the text disagreed.
func TestIncomingCallHeadingIsTheCallSite(t *testing.T) {
	text, ok := renderAgentSourceResponse("get_incoming_calls", map[string]any{
		"calls": []any{map[string]any{
			"name": "Hono.basePath", "kind": "method", "path": "src/hono-base.ts",
			"selection_range": core.Range{Start: core.Position{Line: 200, Column: 3}},
			"from_ranges":     []core.Range{{Start: core.Position{Line: 204, Column: 18}}, {Start: core.Position{Line: 210, Column: 5}}},
			"preview":         "subApp._basePath = mergePath(this._basePath, path)",
		}},
		"meta": core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("get_incoming_calls did not render")
	}
	if !strings.Contains(text, "### src/hono-base.ts:204:18 — Hono.basePath (method)") {
		t.Fatalf("heading is not the call site:\n%s", text)
	}
	if strings.Contains(text, ":200:") {
		t.Fatalf("declaration line leaked into the heading:\n%s", text)
	}
	if !strings.Contains(text, "+1 more call in this caller") {
		t.Fatalf("extra call sites are not mentioned:\n%s", text)
	}
}

// Errors used to be raw JSON with empty language/method fields and no next
// step; the agent retried line after line or fell back to rg without a reason.
func TestReadableErrorsSayWhatToDoNext(t *testing.T) {
	for _, tc := range []struct {
		tool string
		err  error
		want []string
	}{
		{"find_references", core.NewError(core.SymbolNotFound, "no symbol matches symbol_path Foo"), []string{"SYMBOL_NOT_FOUND", "no symbol matches symbol_path Foo", "Type.Method", "search_symbols"}},
		{"get_incoming_calls", core.NewError(core.AmbiguousSymbol, `"New" matches 3 symbols`), []string{"declaring file"}},
		{"get_definition", core.NewError(core.LanguageServerNotFound, "language server executable not found"), []string{"--auto-install-lsp"}},
		{"find_references", core.NewError(core.RequestTimeout, "language server request timed out"), []string{"retry"}},
		{"get_definition", core.NewError(core.InvalidPath, "path does not resolve to a file"), []string{"relative to the workspace root"}},
	} {
		text := readableError(tc.tool, tc.err)
		for _, part := range tc.want {
			if !strings.Contains(text, part) {
				t.Errorf("%s %v: missing %q in %q", tc.tool, tc.err, part, text)
			}
		}
		if strings.Contains(text, "{") {
			t.Errorf("error is still JSON: %q", text)
		}
	}
}

func TestReferenceLinesSortNumerically(t *testing.T) {
	text, _ := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/a.ts", "preview": "x", "range": map[string]any{"start": map[string]any{"line": float64(271), "column": float64(1)}}},
			{"path": "src/a.ts", "preview": "y", "range": map[string]any{"start": map[string]any{"line": float64(31), "column": float64(1)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if strings.Index(text, "src/a.ts:31:") > strings.Index(text, "src/a.ts:271:") {
		t.Fatalf("lines are not in numeric order:\n%s", text)
	}
}

// search_symbols without include_source was raw JSON carrying symbol_id
// handles that no public tool accepts.
func TestSearchSymbolsRendersPathLineAndName(t *testing.T) {
	text, ok := renderSearchSymbols(map[string]any{
		"symbols": []map[string]any{
			{"kind": "constant", "line": 187, "name": "joinRoutePath", "path": "src/utils/url.ts", "symbol_id": "sym_1"},
			{"kind": "method", "line": 12, "name": "join", "path": "src/a.ts", "symbol_id": "sym_2", "symbol_path": "Router/join"},
		},
		"total_matches": 2,
		"meta":          core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("search_symbols did not render")
	}
	for _, part := range []string{"src/utils/url.ts:187 — joinRoutePath (constant)", "src/a.ts:12 — Router/join (method)"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in\n%s", part, text)
		}
	}
	if strings.Contains(text, "sym_") || strings.Contains(text, "{") {
		t.Fatalf("handles or JSON leaked:\n%s", text)
	}
	empty, _ := renderSearchSymbols(map[string]any{"symbols": []map[string]any{}, "meta": core.Meta{Complete: true}})
	if !strings.Contains(empty, "No declaration") {
		t.Fatalf("empty search text = %q", empty)
	}
}

func TestReferenceHeaderCountsDistinctLines(t *testing.T) {
	text, _ := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/r.ts", "preview": "import { a as b } from './a'", "range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(10)}}},
			{"path": "src/r.ts", "preview": "import { a as b } from './a'", "range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(15)}}},
			{"path": "src/r.ts", "preview": "b()", "range": map[string]any{"start": map[string]any{"line": float64(9), "column": float64(1)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if !strings.HasPrefix(text, "## find_references — 2 line(s)\n") {
		t.Fatalf("header does not count distinct lines:\n%s", text)
	}
}

func TestMemberKindLabels(t *testing.T) {
	cases := map[[2]string]string{
		{"property", "raw: Request"}:                       "field",
		{"property", "get url(): string"}:                  "getter",
		{"method", "async parseBody(): Promise<T>"}:        "method",
		{"property", "#cachedBody = (key: string) =>"}:     "field (function)",
		{"constructor", "constructor("}:                    "constructor",
		{"property", "public static set value(v: number)"}: "setter",
		{"property", "get = (k: string) => 1"}:             "field (function)",
	}
	for in, want := range cases {
		if got := memberKind(in[0], in[1]); got != want {
			t.Errorf("memberKind(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestMigrationReadableEvidence(t *testing.T) {
	out := map[string]any{"uses_only": true, "applied": true, "old_name": "Total", "new_name": "InvoiceTotal", "edit_count": 20, "file_count": 18, "files": []map[string]any{{"path": "cart.go", "edit_count": 1}}, "remaining_count": 0}
	got, ok := renderAppliedRename(out)
	for _, s := range []string{"Total -> InvoiceTotal", "20 edits", "18 files", "cart.go", "0 remaining"} {
		if !ok || !strings.Contains(got, s) {
			t.Fatalf("missing %s in %s", s, got)
		}
	}
	delete(out, "remaining_count")
	out["remaining_unknown"] = true
	out["warnings"] = []string{"sync failed"}
	got, _ = renderAppliedRename(out)
	if strings.Contains(got, "0 remaining") || !strings.Contains(got, "unverified") || !strings.Contains(got, "sync failed") {
		t.Fatal(got)
	}
	delete(out, "remaining_unknown")
	out["remaining_count"] = 1
	out["remaining"] = []map[string]any{{"path": "added.go"}}
	got, _ = renderAppliedRename(out)
	if !strings.Contains(got, "1 remaining") || !strings.Contains(got, "added.go") {
		t.Fatal(got)
	}
}

func TestRenderReviewGroupsLinesOfOneFile(t *testing.T) {
	row := func(kind, path string, line int, reason string) any {
		return map[string]any{"kind": kind, "path": path, "line": float64(line), "column": float64(3), "reason": reason}
	}
	got := renderReview(map[string]any{"total": float64(4), "preexisting_errors": float64(0),
		"changes":  map[string]any{"unstaged": []any{"a.ts"}},
		"findings": []any{row("use", "b.ts", 4, "f (a.ts:1)"), row("test", "a.test.ts", 7, "f (a.ts:1)"), row("test", "a.test.ts", 9, "f (a.ts:1)"), row("test", "a.test.ts", 12, "g (a.ts:5)")}})
	for _, want := range []string{"Check use · b.ts:4:3 — f (a.ts:1)\n", "Related test · a.test.ts lines 7,9 — f (a.ts:1)\n", "Related test · a.test.ts:12:3 — g (a.ts:5)\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}
