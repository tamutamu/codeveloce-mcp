package mcpserver

import (
	"fmt"
	"maps"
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

func TestImplementationPreviewExplainsScope(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_implementations", map[string]any{
		"locations": []map[string]any{{
			"path":    "src/router/linear-router/router.ts",
			"preview": "export class LinearRouter<T> implements Router<T> {",
			"range":   map[string]any{"start": map[string]any{"line": float64(9), "column": float64(1)}},
		}},
	})
	if !ok {
		t.Fatal("find_implementations did not render")
	}
	if !strings.Contains(text, "Each result implements the queried type") || strings.Contains(text, "Do not rg") {
		t.Fatalf("missing implementation scope:\n%s", text)
	}
	if !strings.Contains(text, "LinearRouter") {
		t.Fatalf("missing class name:\n%s", text)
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
		"applied": true, "old_name": "mergePath", "new_name": "treeRepositoryOf", "edit_count": 2, "file_count": 1,
		"changed_lines": map[string]any{"count": 2, "lines": []map[string]any{
			{"path": "src/repo.ts", "line": 4, "text": "export function treeRepositoryOf() {"},
			{"path": "src/repo.ts", "line": 9, "text": "return treeRepositoryOf()"},
		}},
		"not_renamed": map[string]any{"count": 1, "lines": []map[string]any{
			{"path": "src/client/utils.ts", "line": 11, "text": "export const mergePath = (base: string, path: string) => {"},
		}, "docs": map[string]any{"count": 3, "file_count": 2, "paths": []string{"README.md", "docs/a.md"}, "lines": []map[string]any{
			{"path": "README.md", "line": 5, "text": "Call `mergePath` to join."},
		}}},
	})
	if !ok {
		t.Fatal("applied rename did not render")
	}
	// Each of these was a git diff or grep turn when only counts and paths
	// were given.
	for _, part := range []string{
		"Edits are already written: 2 edit(s) in 1 file(s).",
		"  src/repo.ts:9: return treeRepositoryOf()",
		"Text search of every source file in the project: these 1 line(s) still spell mergePath",
		"No other source line spells it.",
		"  src/client/utils.ts:11: export const mergePath",
		"Docs still naming it, not edited: 3 line(s) in 2 file(s).",
		"  README.md:5: Call `mergePath` to join.",
		"Files: README.md, docs/a.md",
	} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in\n%s", part, text)
		}
	}
	for _, bad := range []string{"check_errors", "Run the tests", "build tag"} {
		if strings.Contains(text, bad) {
			t.Fatalf("%q should not be in\n%s", bad, text)
		}
	}
	// Nothing left is said too; silence read as "not checked" and the agent
	// grepped.
	clean, _ := renderAppliedRename(map[string]any{
		"applied": true, "old_name": "SecurityBase", "edit_count": 1, "file_count": 1,
		"not_renamed": map[string]any{"count": 0, "lines": []map[string]any{}},
	})
	if !strings.Contains(clean, "Text search of every source file in the project: no source line still spells SecurityBase.") {
		t.Fatalf("an empty leftover scan is not reported:\n%s", clean)
	}
	partial, _ := renderAppliedRename(map[string]any{
		"applied": true, "old_name": "x1", "edit_count": 1, "file_count": 1,
		"not_renamed": map[string]any{"count": 0, "incomplete": true},
	})
	if strings.Contains(partial, "every source file") || !strings.Contains(partial, "Partial text search") {
		t.Fatalf("a partial scan is presented as complete:\n%s", partial)
	}
	withMentions, _ := renderAppliedRename(map[string]any{
		"applied": true, "new_name": "joinRoutePath", "edit_count": 28, "file_count": 3,
		"files": []map[string]any{{"path": "src/utils/url.ts", "edit_count": 2}},
		"mentions": map[string]any{"count": 2, "lines": []map[string]any{
			{"path": "src/utils/url.ts", "line": 182, "text": "* joinRoutePath('/api', '/users')"},
			{"path": "src/utils/url.test.ts", "line": 250, "text": "describe('joinRoutePath', () => {"},
		}},
	})
	if !strings.Contains(withMentions, "Comments and strings naming it in the edited files were updated too (2 lines).") || !strings.Contains(withMentions, "src/utils/url.ts (2)") {
		t.Fatalf("mentions not reported:\n%s", withMentions)
	}
	tagged, _ := renderAppliedRename(map[string]any{
		"applied": true, "edit_count": 1, "file_count": 1,
		"not_renamed": map[string]any{"count": 1, "lines": []map[string]any{
			{"path": "deploy.go", "line": 3, "text": "x.Old()", "build_tag": true},
		}},
	})
	if !strings.Contains(tagged, "deploy.go:3: [build tag] x.Old()") || !strings.Contains(tagged, "may be a real use") {
		t.Fatalf("build-tag line not marked:\n%s", tagged)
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

func TestReferenceShowsTheWholeMultiLineCall(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "fastapi/routing.py", "preview": "        field = create_model_field(\n            name=n,\n            type_=t,\n        )", "range": map[string]any{"start": map[string]any{"line": float64(597), "column": float64(17)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("find_references did not render")
	}
	if !strings.Contains(text, "fastapi/routing.py:597: field = create_model_field(\n    598: name=n,\n    599: type_=t,\n    600: )\n") {
		t.Fatalf("call arguments missing:\n%s", text)
	}
}

func TestImplementationsListMembersOncePerShape(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_implementations", map[string]any{
		"locations": []map[string]any{
			{"path": "src/a/gate-slot.ts", "symbol_name": "GateBoard", "members": []any{"10: #routes: [string, T][] = []", "12: add(method: string, handler: T)"}, "range": map[string]any{"start": map[string]any{"line": float64(8), "column": float64(14)}}},
			{"path": "src/b/edge-slot.ts", "symbol_name": "EdgeBoard", "members": []any{"10: #routes: [string, T][] = []", "12: add(method: string, handler: T)"}, "range": map[string]any{"start": map[string]any{"line": float64(8), "column": float64(14)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if !ok {
		t.Fatal("find_implementations did not render")
	}
	if strings.Count(text, "#routes") != 1 || !strings.Contains(text, "Same members and lines as GateBoard (src/a/gate-slot.ts).") {
		t.Fatalf("members not grouped:\n%s", text)
	}
}

func TestRenameCheckDropsErrorsTheFilesAlreadyHad(t *testing.T) {
	diag := func(line int, msg string) core.Diagnostic {
		return core.Diagnostic{Path: "fastapi/security/api_key.py", Severity: "error", Message: msg, Range: core.Range{Start: core.Position{Line: line, Column: 14}}}
	}
	before := map[string]any{"diagnostics": []core.Diagnostic{diag(24, `"model" overrides symbol of same name in class "SecurityBase"`)}}
	after := map[string]any{"files": []string{"fastapi/security/api_key.py"}, "diagnostics": []core.Diagnostic{
		diag(24, `"model" overrides symbol of same name in class "SecuritySchemeBase"`),
		diag(30, `"SecuritySchemeBase" is not defined`),
	}}
	dropOldErrors(after, before, renameNames(map[string]any{"symbol_path": "SecurityBase"}, map[string]any{"new_name": "SecuritySchemeBase"}).toOld())
	text, ok := renderAssist("check_errors", after)
	if !ok {
		t.Fatal("check_errors did not render")
	}
	if !strings.Contains(text, "1 error(s), 0 warning(s)") || strings.Contains(text, "overrides symbol") || !strings.Contains(text, "1 error(s) these files already had before the edit are not listed.") {
		t.Fatalf("old error not separated:\n%s", text)
	}
}

// A rename rewrites identifiers: an error neither on a rewritten line nor
// naming the symbol is not the rename's and needs no second check. FastAPI's
// "cm is possibly unbound" in utils.py cost Pyright 4 s to rule out.
func TestRenameCheckLeavesOutErrorsARenameCannotCause(t *testing.T) {
	names := renamePair{old: "path", new: "route_path"}
	at := func(path string, line int, severity, msg string) core.Diagnostic {
		return core.Diagnostic{Path: path, Severity: severity, Message: msg, Range: core.Range{Start: core.Position{Line: line, Column: 1}}}
	}
	out := map[string]any{"files": []string{"utils.py", "routing.py", "other.py"}, "diagnostics": []core.Diagnostic{
		at("utils.py", 663, "error", `"cm" is possibly unbound`),
		at("utils.py", 347, "error", `Argument of type "str" cannot be assigned`),
		at("routing.py", 900, "error", `Cannot access attribute "path" for class "Dependant"`),
		at("routing.py", 262, "warning", `TypeVar "AppType" appears only once`),
		at("routing.py", 905, "error", `"filepath" is not defined`),
		at("other.py", 1, "error", "outside the rename"),
	}}
	changed := map[string]map[int]bool{"utils.py": {347: true}, "routing.py": {845: true}}
	suspects := dropUnrelated(out, names, changed)
	got := map[string]bool{}
	for _, d := range out["diagnostics"].([]core.Diagnostic) {
		got[fmt.Sprintf("%s:%d", d.Path, d.Range.Start.Line)] = true
	}
	want := map[string]bool{"utils.py:347": true, "routing.py:900": true, "other.py:1": true}
	if !maps.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	if out["unrelated_in_changed"] != 2 || len(suspects) != 3 {
		t.Fatalf("unrelated = %v, suspects = %v", out["unrelated_in_changed"], suspects)
	}
	text, _ := renderAssist("check_errors", out)
	out["after_rename"] = true
	text, _ = renderAssist("check_errors", out)
	if strings.Contains(text, "run the tests") || !strings.Contains(text, "Only the renamed files were checked.") {
		t.Fatalf("the rename's check gives an instruction:\n%s", text)
	}
	if !strings.Contains(text, "2 error(s) not on a renamed line and not naming the symbol are not listed") {
		t.Fatalf("count not reported:\n%s", text)
	}
	pair := renamePair{old: "mergePath", new: "joinRoutePath"}
	if pair.named("mergePaths and joinRoutePathX differ") || !pair.named(`"joinRoutePath" is unbound`) {
		t.Fatal("named matches whole identifiers only")
	}
	if !(renamePair{old: "x"}).named("anything") {
		t.Fatal("an unknown name must keep every diagnostic")
	}
}

// The lines around a use print under it, numbered.
func TestReferenceShowsTheLinesAroundAFewUses(t *testing.T) {
	text, ok := renderAgentSourceResponse("find_references", map[string]any{
		"locations": []map[string]any{
			{"path": "src/r.ts", "preview": "const paths = expand(path) || [path]", "context": []any{"72:     const methods = []", "74:     for (const p of paths) {"},
				"range": map[string]any{"start": map[string]any{"line": float64(73), "column": float64(19)}}},
		},
		"meta": core.Meta{Complete: true},
	})
	if !ok || !strings.Contains(text, "src/r.ts:73: const paths = expand(path) || [path]\n    72:     const methods = []\n    74:     for (const p of paths) {\n") {
		t.Fatalf("context not rendered:\n%s", text)
	}
	withDecl, _ := renderAgentSourceResponse("find_references", map[string]any{
		"locations":   []map[string]any{{"path": "src/r.ts", "preview": "x()", "range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(1)}}}},
		"declaration": map[string]any{"path": "src/x.ts", "start": 1, "end": 2, "lines": []any{"1: export function x() {", "2: }"}},
		"meta":        core.Meta{Complete: true},
	})
	if !strings.Contains(withDecl, "Declaration (not a use), src/x.ts:1-2:\n    1: export function x() {\n    2: }\n") || !strings.HasPrefix(withDecl, "## find_references — 1 line(s)") {
		t.Fatalf("context not rendered:\n%s", text)
	}
}

// A complete reference list says what a text search would add, so the agent
// does not grep for it: nothing, a few quoted lines, or only a count.
func TestReferenceStatesTheTextSearch(t *testing.T) {
	render := func(mentions map[string]any) string {
		text, _ := renderAgentSourceResponse("find_references", map[string]any{
			"locations":     []map[string]any{{"path": "a.py", "preview": "f()", "range": map[string]any{"start": map[string]any{"line": float64(3), "column": float64(1)}}}},
			"text_mentions": mentions,
			"meta":          core.Meta{Complete: true},
		})
		return text
	}
	if got := render(map[string]any{"name": "f", "count": 0, "lines": []any{}}); !strings.Contains(got, "Text search of every source file in the project: no other line spells f.\nNo doc file") {
		t.Fatalf("nothing found:\n%s", got)
	}
	few := render(map[string]any{"name": "f", "count": 1, "lines": []any{map[string]any{"path": "b.py", "line": 2, "text": "# f is old"}},
		"docs": map[string]any{"count": 1, "file_count": 1, "lines": []any{map[string]any{"path": "README.md", "line": 5, "text": "Call f."}}}})
	if !strings.Contains(few, "1 other line(s) spell f and are not uses of this symbol (same-named symbols, comments, strings):\n  b.py:2: # f is old\nDocs naming it: 1 line(s) in 1 file(s).\n  README.md:5: Call f.\n") {
		t.Fatalf("few lines:\n%s", few)
	}
	many := render(map[string]any{"name": "path", "count": 412, "lines": []any{map[string]any{"path": "b.py", "line": 2, "text": "x.path"}}, "incomplete": true})
	if !strings.Contains(many, "Partial text search (the project exceeded the scan limit): 412 other lines spell path and are not uses of this symbol (same-named symbols, comments, strings); not listed.\n") || strings.Contains(many, "b.py:2") || strings.Contains(many, "No doc file") {
		t.Fatalf("many lines:\n%s", many)
	}
}

// A rename to a name the edited files never spelled cannot collide there;
// one to a name they had, or one rewriting build-tagged files as text, is
// checked.
func TestRenameNeedsNoCheckOnlyWithoutCollision(t *testing.T) {
	names := renamePair{old: "path", new: "route_path"}
	clean := map[string][]byte{"a.py": []byte("x.path\nroute_paths = 1\n")}
	if note := renameNeedsNoCheck(map[string]any{}, clean, names, "m.py", false); !strings.Contains(note, "No type check needed: no edited file used the name route_path") {
		t.Fatalf("note = %q", note)
	}
	taken := map[string][]byte{"a.py": []byte("x.path\nroute_path = 1\n")}
	if note := renameNeedsNoCheck(map[string]any{}, taken, names, "m.py", false); note != "" {
		t.Fatalf("a possible collision was not checked: %q", note)
	}
	// A member: a local of that name elsewhere cannot collide; an attribute
	// of that name, or the name in the declaring file, can.
	if note := renameNeedsNoCheck(map[string]any{}, taken, names, "m.py", true); !strings.Contains(note, "route_path was not a name in m.py and no edited file accessed .route_path before") {
		t.Fatal("a local variable blocked a member rename's skip")
	}
	attr := map[string][]byte{"a.py": []byte("x.route_path\n")}
	if note := renameNeedsNoCheck(map[string]any{}, attr, names, "m.py", true); note != "" {
		t.Fatalf("an attribute of the new name was not checked: %q", note)
	}
	if note := renameNeedsNoCheck(map[string]any{}, map[string][]byte{"m.py": []byte("route_path: str\n")}, names, "m.py", true); note != "" {
		t.Fatalf("the declaring file's name was not checked: %q", note)
	}
	if note := renameNeedsNoCheck(map[string]any{"build_tag_edits": map[string]any{"count": 1}}, clean, names, "m.py", false); note != "" {
		t.Fatalf("text rewrites were not checked: %q", note)
	}
}

// Errors of a file no tsconfig includes are shown, but not as errors.
func TestRenderCheckErrorsSetsApartFilesOutsideTheProject(t *testing.T) {
	out := map[string]any{
		"files": []string{"scripts/run.ts"}, "meta": core.Meta{Complete: true},
		"outside_project": []core.Diagnostic{{Path: "scripts/run.ts", Severity: "error", Code: 2307, Message: "Cannot find module '@/lib'.", Range: core.Range{Start: core.Position{Line: 1, Column: 22}}}},
	}
	text, _ := renderAssist("check_errors", out)
	if !strings.Contains(text, "0 error(s)") || !strings.Contains(text, "no tsconfig.json or jsconfig.json includes") || !strings.Contains(text, "scripts/run.ts:1:22: Cannot find module '@/lib'. (2307)") {
		t.Errorf("text:\n%s", text)
	}
	if strings.Contains(text, "No errors in") {
		t.Errorf("a set-apart error is followed by an all-clear:\n%s", text)
	}
}

func TestRenderNamesChangedDependencies(t *testing.T) {
	text, _ := renderAssist("check_errors", map[string]any{
		"files": []string{"main.go"}, "meta": core.Meta{Complete: true},
		"dependency_changes": []string{"go.mod: example.org/dep"}, "dependency_files": []string{"main.go"},
	})
	want := "Dependencies changed (go.mod: example.org/dep): 1 file(s) importing them were checked."
	if !strings.Contains(text, want) {
		t.Errorf("check_errors:\n%s", text)
	}
	// Nothing imports the change: that is the answer, not "no source files".
	text, _ = renderAssist("check_errors", map[string]any{"files": []string{}, "meta": core.Meta{Complete: true}, "dependency_changes": []string{"package.json: left"}})
	if !strings.Contains(text, "Dependencies changed (package.json: left): no source file imports them, so no file was checked for them.") || strings.Contains(text, "edit files first") {
		t.Errorf("check_errors without importers:\n%s", text)
	}
	text, _ = renderAssist("review_changes", map[string]any{"total": 1, "preexisting_errors": 0, "changes": map[string]any{},
		"dependency_changes": []string{"go.mod: example.org/dep"},
		"findings":           []map[string]any{{"kind": "dependency_error", "path": "main.go", "line": 5, "column": 14, "reason": "undefined: dep.Old"}}})
	for _, want := range []string{"Dependencies changed (go.mod: example.org/dep)", "Error in a file importing a changed dependency · main.go:5:14 — undefined: dep.Old"} {
		if !strings.Contains(text, want) {
			t.Errorf("review missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "No changed source files") {
		t.Errorf("review:\n%s", text)
	}
}

func TestClassNameFromPreview(t *testing.T) {
	for line, want := range map[string]string{
		"export class LinearRouter<T> implements Router<T> {":      "LinearRouter",
		"  const WithExport = class<T> extends RegExpRouter<T> {":  "WithExport",
		"export const Direct: Ctor = class implements Runner {":    "Direct",
		"export const Named = class Inner extends Base<string> {}": "Inner",
		"export default class implements Runner {":                 "unnamed class",
		"export default class extends Base {":                      "unnamed class",
		"const runner: Runner = {":                                 "",
	} {
		if got := classNameFromPreview(line); got != want {
			t.Errorf("classNameFromPreview(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestImplementationListSaysWhatItCovers(t *testing.T) {
	for _, c := range []struct {
		path string
		meta core.Meta
		want string
	}{
		{"src/a.ts", core.Meta{Complete: true}, "Complete list of the classes"},
		{"a/a.go", core.Meta{Complete: true}, "Not covered: types declared inside a function of another package"},
		{"src/a.ts", core.Meta{Warnings: []string{"2 files not loaded"}}, ""},
	} {
		text, _ := renderAgentSourceResponse("find_implementations", map[string]any{
			"locations": []map[string]any{{"path": c.path, "range": map[string]any{"start": map[string]any{"line": float64(1), "column": float64(1)}}}},
			"meta":      c.meta,
		})
		if c.want == "" && strings.Contains(text, "Complete list") || !strings.Contains(text, c.want) {
			t.Errorf("%s %+v:\n%s", c.path, c.meta, text)
		}
	}
}
