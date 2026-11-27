package tools

import (
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

func TestPartitionExactNameKeepsSimilarNamesSeparate(t *testing.T) {
	items := []core.SymbolSummary{{Name: "Sanitize"}, {Name: "TestSanitize"}, {Name: "Sanitize"}}
	exact, other := partitionExactName(items, "Sanitize")
	if len(exact) != 2 || len(other) != 1 || other[0].Name != "TestSanitize" {
		t.Fatalf("exact=%v other=%v", exact, other)
	}
}

func TestUniqueReferenceFilePathsCapsFilesNotHits(t *testing.T) {
	locs := []core.Location{{Path: "b.go"}, {Path: "a.go"}, {Path: "b.go"}, {Path: "c.go"}}
	files, truncated := uniqueReferenceFilePaths(locs, 2)
	if !truncated || len(files) != 2 || files[0] != "a.go" || files[1] != "b.go" {
		t.Fatalf("files=%v truncated=%v", files, truncated)
	}
}
