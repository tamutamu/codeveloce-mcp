package main

import (
	"reflect"
	"testing"
)

func TestSetupCommandUsesOfficialCLIAndRejectsUnknownClients(t *testing.T) {
	for _, tc := range []struct {
		client   string
		expected []string
	}{
		{"claude", []string{"mcp", "add", "--scope", "user", "codeveloce", "--", "/tmp/codeveloce-mcp", "--result-format", "readable", "--shared"}},
		{"codex", []string{"mcp", "add", "codeveloce", "--", "/tmp/codeveloce-mcp", "--result-format", "readable", "--shared"}},
	} {
		command, args, err := setupCommand(tc.client, "/tmp/codeveloce-mcp")
		if err != nil || command != tc.client || !reflect.DeepEqual(args, tc.expected) {
			t.Fatalf("%s: command=%s args=%#v err=%v", tc.client, command, args, err)
		}
	}
	if _, _, err := setupCommand("unknown", "/tmp/codeveloce-mcp"); err == nil {
		t.Fatal("unsupported client accepted")
	}
}

func TestSetupCommandManagedModeUsesOneRegistration(t *testing.T) {
	for _, client := range []string{"claude", "codex"} {
		name, args, err := setupCommandOptions(client, "/tmp/codeveloce-mcp", true)
		if err != nil || name != client || len(args) != map[string]int{"claude": 11, "codex": 9}[client] || args[len(args)-1] != "--auto-install-lsp" {
			t.Fatalf("client=%s command=%s args=%#v err=%v", client, name, args, err)
		}
	}
}
