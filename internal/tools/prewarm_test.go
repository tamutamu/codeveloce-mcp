package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// The prewarm loads the TypeScript project through one real exported
// declaration, skipping tests, declaration files and dependencies.
func TestPrimeTargetFindsAnExportedDeclaration(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("node_modules/dep/index.ts", "export const dep = 1\n")
	write("src/a.test.ts", "export const fromTest = 1\n")
	write("src/types.d.ts", "export declare const ambient: number\n")
	write("src/compose.ts", "// header\nimport x from './x'\nexport const compose = () => 1\n")
	path, line, column, ok := primeTarget(root)
	if !ok || filepath.Base(path) != "compose.ts" || line != 3 || column != 14 {
		t.Fatalf("primeTarget = %q %d:%d %v", path, line, column, ok)
	}
	if _, _, _, ok := primeTarget(t.TempDir()); ok {
		t.Fatal("an empty root has no prime target")
	}
}

// TypeORM's code is in packages/typeorm, not the root project; Hono's is in
// the root src while adapters/* hold a few files each.
func TestLargestServerRootOwnsTheMostSourceFiles(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"packages/typeorm/src/a.ts", "packages/typeorm/src/b.ts", "packages/typeorm/src/c.ts", "packages/other/x.ts", "scripts/y.ts", "node_modules/z/index.ts"} {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("export const a = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	roots := []string{root, filepath.Join(root, "packages/typeorm"), filepath.Join(root, "packages/other")}
	if got := largestRoot(root, roots, "typescript-javascript"); got != filepath.Join(root, "packages/typeorm") {
		t.Fatalf("largestRoot = %q", got)
	}
}
