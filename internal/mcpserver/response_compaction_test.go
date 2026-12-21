package mcpserver

import "testing"

func TestRenameToolExposesApplyWithoutADetailSwitch(t *testing.T) {
	var found bool
	for _, d := range definitions() {
		if d.name != "rename_symbol" {
			continue
		}
		found = true
		p := d.schema["properties"].(map[string]any)
		if _, ok := p["apply"]; !ok {
			t.Fatal("apply missing")
		}
		if _, ok := p["new_name"]; !ok {
			t.Fatal("new_name missing")
		}
		if _, ok := p["result_detail"]; ok {
			t.Fatal("result_detail is not a caller choice; readable mode summarizes an applied rename")
		}
	}
	if !found {
		t.Fatal("rename tool was removed")
	}
}
