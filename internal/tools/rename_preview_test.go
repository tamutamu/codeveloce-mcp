package tools

import (
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

func TestCompactRenamePreviewPreservesCountsAndFiles(t *testing.T) {
	files := []fileEditPreview{
		{Path: "a.py", Edits: make([]editPreview, 9)},
		{Path: "b.py", Edits: make([]editPreview, 7)},
	}
	for f := range files {
		for i := range files[f].Edits {
			files[f].Edits[i] = editPreview{
				Range: core.Range{
					Start: core.Position{Line: i + 1, Column: 1},
					End:   core.Position{Line: i + 1, Column: 2},
				},
				NewText: "renamed",
			}
		}
	}
	result := compactRenamePreview(map[string]any{
		"applied": false, "edit_count": 16, "file_count": 2, "files": files,
	})
	if result["preview_detail"] != "summary" || result["preview_truncated"] != true {
		t.Fatalf("expected bounded summary: %#v", result)
	}
	if result["edit_count"] != 16 || result["file_count"] != 2 {
		t.Fatalf("lost counts: %#v", result)
	}
	summaries, ok := result["files"].([]map[string]any)
	if !ok || len(summaries) != 2 {
		t.Fatalf("unexpected file summaries: %#v", result["files"])
	}
	if summaries[0]["path"] != "a.py" || summaries[1]["path"] != "b.py" {
		t.Fatal("lost file paths")
	}
	if result["sample_edit_count"].(int) >= 16 {
		t.Fatal("expected to omit some edits")
	}
}

func TestSmallRenamePreviewPreservesFullDetails(t *testing.T) {
	files := []fileEditPreview{{Path: "a.py", Edits: []editPreview{{NewText: "new"}}}}
	result := compactRenamePreview(map[string]any{
		"edit_count": 1, "file_count": 1, "files": files,
	})
	if _, ok := result["files"].([]fileEditPreview); !ok {
		t.Fatal("small rename preview should be unchanged")
	}
}

func TestCompactAppliedRenameKeepsConfirmationWithoutRepeatedEdits(t *testing.T) {
	files := []fileEditPreview{
		{Path: "a.py", Edits: make([]editPreview, 9)},
		{Path: "b.py", Edits: make([]editPreview, 5)},
	}
	result := compactAppliedRename(map[string]any{
		"applied": true, "edit_count": 14, "file_count": 2,
		"files": files, "warnings": []string{"checked"},
	})
	if result["applied"] != true || result["edit_count"] != 14 || result["file_count"] != 2 {
		t.Fatalf("lost rename confirmation: %#v", result)
	}
	summaries, ok := result["files"].([]map[string]any)
	if !ok || len(summaries) != 2 {
		t.Fatalf("expected compact file summaries: %#v", result["files"])
	}
	if summaries[0]["path"] != "a.py" || summaries[0]["edit_count"] != 9 {
		t.Fatalf("unexpected summary: %#v", summaries)
	}
	if _, hasEdits := summaries[0]["edits"]; hasEdits {
		t.Fatal("repeated edit details leaked into confirmation")
	}
	if result["warnings"] == nil || result["result_detail"] != "summary" {
		t.Fatal("lost warnings or detail indicator")
	}
}
