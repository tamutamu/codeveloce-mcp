package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// Hono's adapters/ sorts before src/ and is outside the build project: priming
// it left the project the first query needs unloaded.
func TestPrimeTargetPrefersSrc(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"adapters/a.ts", "src/b.ts"} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("export function f() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path, _, _, ok := primeTarget(root)
	if !ok || path != filepath.Join(root, "src", "b.ts") {
		t.Fatalf("target = %q %v", path, ok)
	}
}
