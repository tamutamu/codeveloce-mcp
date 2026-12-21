package tools

import (
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestPartitionExactNameKeepsSimilarNamesSeparate(t *testing.T) {
	items := []core.SymbolSummary{{Name: "Sanitize"}, {Name: "TestSanitize"}, {Name: "Sanitize"}}
	exact, other := partitionExactName(items, "Sanitize")
	if len(exact) != 2 || len(other) != 1 || other[0].Name != "TestSanitize" {
		t.Fatalf("exact=%v other=%v", exact, other)
	}
}
