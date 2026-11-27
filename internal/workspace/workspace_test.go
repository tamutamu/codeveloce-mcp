package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveJailsTraversalAndAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ok.go"), []byte("package ok"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Resolve("ok.go"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside", filepath.Join(root, "ok.go"), "C:\\outside"} {
		if _, err := w.Resolve(path); err == nil {
			t.Fatalf("Resolve(%q) succeeded", path)
		}
	}
}

// Codex sometimes passes the absolute path it saw in a shell; inside the
// workspace that is the same file and should not be an INVALID_PATH error.
func TestNormalizeTurnsAbsoluteInsidePathsRelative(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "a.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Normalize(filepath.Join(root, "src", "a.ts")); got != "src/a.ts" {
		t.Fatalf("Normalize(abs) = %q", got)
	}
	if got := w.Normalize("src/a.ts"); got != "src/a.ts" {
		t.Fatalf("Normalize(rel) = %q", got)
	}
	outside := filepath.Join(t.TempDir(), "b.ts")
	if got := w.Normalize(outside); got != outside {
		t.Fatalf("outside path must be left for Resolve to reject, got %q", got)
	}
	if _, err := w.Resolve(w.Normalize(outside)); err == nil {
		t.Fatal("outside absolute path was accepted")
	}
}
