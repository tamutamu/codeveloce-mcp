package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// tsserver's implementation request also returns type positions, such as
// `runners: Runner[]` and `function take(r: Runner)`. Those are uses of the
// interface, not types that implement it. An agent that has to discard them
// rereads the files and the tool stops being faster than rg.
func TestImplementationOmitsTypePositions(t *testing.T) {
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true},"include":["src"]}`,
		"src/runner.ts": "export interface Runner {\n\trun(): void\n}\n",
		"src/real.ts":   "import { Runner } from \"./runner\"\nexport class Real implements Runner {\n\trun() {}\n}\n",
		"src/child.ts":  "import { Real } from \"./real\"\nexport class Child extends Real {\n\trun() {}\n}\n",
		"src/holder.ts": "import { Runner } from \"./runner\"\nexport const runners: Runner[] = []\nexport function take(r: Runner) {}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
	if path := os.Getenv("CODEVELOCE_TSSERVER_PATH"); path != "" {
		server.InitializationOptions = map[string]any{"tsserver": map[string]any{"path": path}}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, config.Runtime{RequestTimeout: 30 * time.Second, MaxResults: 100, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Sessions.Shutdown(ctx)
	})
	got, err := engine.Relationship(context.Background(), "find_implementations", "textDocument/implementation", "implementation", map[string]any{
		"path": "src/runner.ts", "symbol_path": "Runner",
	})
	if err != nil {
		t.Fatal(err)
	}
	locations, _ := got["locations"].([]core.Location)
	gotPaths := map[string]int{}
	for _, loc := range locations {
		gotPaths[loc.Path]++
	}
	for _, path := range []string{"src/real.ts", "src/child.ts"} {
		if gotPaths[path] == 0 {
			t.Errorf("missing implementer %s in %#v", path, locations)
		}
	}
	if gotPaths["src/holder.ts"] != 0 || gotPaths["src/runner.ts"] != 0 {
		t.Fatalf("type positions leaked into implementations: %#v", locations)
	}
}

func TestIncomingCallPreviewShowsTheCall(t *testing.T) {
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true},"include":["src"]}`,
		"src/target.ts": "export class Target {\n\tcurrent(): number {\n\t\treturn 1\n\t}\n}\n",
		"src/column.ts": "import { Target } from \"./target\"\nexport class Column {\n\tcurrent(): number {\n\t\treturn new Target().current()\n\t}\n}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, config.Runtime{RequestTimeout: 30 * time.Second, MaxResults: 20, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Sessions.Shutdown(ctx)
	})
	got, err := engine.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{
		"path": "src/target.ts", "symbol_path": "current", "relation_view": "lines",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls, _ := got["calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("calls: %#v", got)
	}
	preview, _ := calls[0].(map[string]any)["preview"].(string)
	if !strings.Contains(preview, ".current()") {
		t.Fatalf("call preview = %q", preview)
	}
}

func TestReferenceInAnotherFileSurvivesWithoutOpeningEveryFile(t *testing.T) {
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true},"include":["src"]}`,
		"src/theme.ts":  "export class Theme {\n\tcurrent(): string {\n\t\treturn \"light\"\n\t}\n}\n",
		"src/a.ts":      "import { Theme } from \"./theme\"\nexport const name = new Theme().current()\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, config.Runtime{RequestTimeout: 30 * time.Second, MaxResults: 100, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Sessions.Shutdown(ctx)
	})
	got, err := engine.Relationship(context.Background(), "find_references", "textDocument/references", "references", map[string]any{
		"path": "src/theme.ts", "line": 2, "name": "current",
	})
	if err != nil {
		t.Fatal(err)
	}
	locations, _ := got["locations"].([]core.Location)
	seen := map[string]bool{}
	for _, loc := range locations {
		seen[loc.Path] = true
	}
	if !seen["src/a.ts"] {
		t.Fatalf("reference in src/a.ts missing without the file walk: %#v", locations)
	}
}

func TestTypeORMRelationsWithoutFileWalk(t *testing.T) {
	if os.Getenv("CODEVELOCE_TYPEORM") == "" {
		t.Skip("CODEVELOCE_TYPEORM is not set")
	}
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := os.Getenv("CODEVELOCE_TYPEORM")
	server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, config.Runtime{RequestTimeout: 120 * time.Second, MaxResults: 200, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Sessions.Shutdown(ctx)
	})
	// A definition loads the project. The reference query must still be complete
	// without a second call-hierarchy warm-up.
	started := time.Now()
	def, err := engine.Relationship(context.Background(), "get_definition", "textDocument/definition", "definition", map[string]any{
		"path": "packages/typeorm/src/driver/postgres/PostgresQueryRunner.ts", "line": 700, "name": "getCachedTable",
	})
	if err != nil {
		t.Fatal(err)
	}
	defLocs, _ := def["locations"].([]core.Location)
	t.Logf("cold definition %s locs=%d", time.Since(started).Round(time.Millisecond), len(defLocs))
	if len(defLocs) != 1 || !strings.HasSuffix(defLocs[0].Path, "BaseQueryRunner.ts") {
		t.Fatalf("cold definition = %#v", defLocs)
	}
	started = time.Now()
	again, err := engine.Relationship(context.Background(), "get_definition", "textDocument/definition", "definition", map[string]any{
		"path": "packages/typeorm/src/driver/postgres/PostgresQueryRunner.ts", "line": 700, "name": "getCachedTable",
	})
	warm := time.Since(started)
	t.Logf("same-process definition %s", warm.Round(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	againLocs, _ := again["locations"].([]core.Location)
	if len(againLocs) != 1 || !strings.HasSuffix(againLocs[0].Path, "BaseQueryRunner.ts") {
		t.Fatalf("same-process definition = %#v", againLocs)
	}
	if warm > time.Second {
		t.Fatalf("same-process definition took %s; the project load was repeated", warm.Round(time.Millisecond))
	}
	started = time.Now()
	refs, err := engine.Relationship(context.Background(), "find_references", "textDocument/references", "references", map[string]any{
		"path": "packages/typeorm/src/metadata/RelationMetadata.ts", "symbol_path": "getEntityValue",
	})
	t.Logf("references after the project was loaded: %s", time.Since(started).Round(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(refs["locations"].([]core.Location)); n != 31 {
		t.Fatalf("references without file walk: got %d, want 31", n)
	}
	started = time.Now()
	calls, err := engine.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{
		"path": "packages/typeorm/src/metadata/RelationMetadata.ts", "symbol_path": "getEntityValue", "relation_view": "lines",
	})
	t.Logf("incoming calls after the project was loaded: %s", time.Since(started).Round(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := calls["calls"].([]any)
	if len(raw) != 19 {
		t.Fatalf("incoming calls without file walk: got %d, want 19", len(raw))
	}
	names := map[string]string{}
	for _, item := range raw {
		entry, _ := item.(map[string]any)
		name, _ := entry["name"].(string)
		preview, _ := entry["preview"].(string)
		names[name] = preview
		if strings.HasPrefix(name, "where.") {
			t.Errorf("comment was read as a class: %s", name)
		}
	}
	preview := names["ColumnMetadata.getEntityValue"]
	if !strings.Contains(preview, "getEntityValue") {
		t.Fatalf("ColumnMetadata call preview = %q among %#v", preview, names)
	}
}

// TypeORM's QueryRunner is the corpus case: tsserver also returns array-typed
// fields and test locals. Set CODEVELOCE_TYPEORM to the repository root.
// A class without a name of its own implements the type as well: Hono's
// prepared-router.ts has `const X = class<T> extends RegExpRouter<T>`, which
// the list left out.
func TestImplementationKeepsClassExpressions(t *testing.T) {
	engine, _ := assistEngine(t, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true},"include":["*.ts"]}`,
		"runner.ts":     "export interface Runner {\n  run(): void\n}\nexport class Base<T> implements Runner {\n  run() {}\n}\n",
		"unnamed.ts": "import { Base, type Runner } from './runner'\n" +
			"export const Direct = class implements Runner {\n  run() {}\n}\n" +
			"export function make() {\n  const Local = class<T> extends Base<T> {\n    extra = 1\n  }\n  return new Local<string>()\n}\n" +
			"export const Named = class Inner extends Base<string> {}\n" +
			"export default class implements Runner {\n  run() {}\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	got, err := engine.Relationship(context.Background(), "find_implementations", "textDocument/implementation", "implementation", map[string]any{
		"path": "runner.ts", "symbol_path": "Runner",
	})
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, loc := range got["locations"].([]core.Location) {
		if loc.Path == "unnamed.ts" {
			lines = append(lines, loc.Range.Start.Line)
		}
	}
	slices.Sort(lines)
	if want := []int{2, 6, 11, 12}; !slices.Equal(lines, want) {
		t.Fatalf("implementers in unnamed.ts on lines %v, want %v", lines, want)
	}
}

func TestTypeORMQueryRunnerImplementationsAreClassesOnly(t *testing.T) {
	root := os.Getenv("CODEVELOCE_TYPEORM")
	if root == "" {
		t.Skip("CODEVELOCE_TYPEORM is not set")
	}
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
	if path := os.Getenv("CODEVELOCE_TSSERVER_PATH"); path != "" {
		server.InitializationOptions = map[string]any{"tsserver": map[string]any{"path": path}}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, config.Runtime{RequestTimeout: 120 * time.Second, MaxResults: 200, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Sessions.Shutdown(ctx)
	})
	got, err := engine.Relationship(context.Background(), "find_implementations", "textDocument/implementation", "implementation", map[string]any{
		"path": "packages/typeorm/src/query-runner/QueryRunner.ts", "symbol_path": "QueryRunner", "relation_view": "lines",
	})
	if err != nil {
		t.Fatal(err)
	}
	locations, _ := got["locations"].([]core.Location)
	if len(locations) != 19 {
		for _, loc := range locations {
			t.Logf("%s:%d %s", loc.Path, loc.Range.Start.Line, loc.Preview)
		}
		t.Fatalf("got %d implementations, want 19", len(locations))
	}
	for _, loc := range locations {
		if stringsContainsTypePosition(loc.Path) {
			t.Errorf("type position survived: %s:%d %s", loc.Path, loc.Range.Start.Line, loc.Preview)
		}
	}
}

func stringsContainsTypePosition(path string) bool {
	switch path {
	case "packages/typeorm/src/driver/postgres/PostgresDriver.ts",
		"packages/typeorm/src/driver/cockroachdb/CockroachDriver.ts",
		"packages/typeorm/test/functional/driver/sap/connection-pool.test.ts",
		"packages/typeorm/test/github-issues/5919/issue-6399.test.ts":
		return true
	default:
		return false
	}
}
