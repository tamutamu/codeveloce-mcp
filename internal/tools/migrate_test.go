package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRealMigration(t *testing.T) {
	const api = "package calc\nfunc Total(n int) int{return n}\nfunc InvoiceTotal(n int) int{return n+1}\n"
	const use = "package shop\nimport c \"example.org/shop/calc\"\nvar A,B=c.Total(1),c.Total(2)\nvar fn=c.Total\nvar label=\"Total\"\n"
	e, root := assistEngine(t, map[string]string{
		"go.mod":        "module example.org/shop\n\ngo 1.23\n",
		"calc/price.go": api,
		"use.go":        use,
		"other.go":      "package shop\nfunc Total(n int)int{return n}\nvar C=Total(3)\n",
	}, "go", "gopls")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	args := map[string]any{"path": "calc/price.go", "symbol_path": "Total", "new_name": "InvoiceTotal", "uses_only": true}
	expect := func(name, expected string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(b) != expected {
			t.Fatalf("%s changed: %q %v", name, b, err)
		}
	}
	preview, err := e.RenameSymbol(ctx, args)
	if err != nil || preview["edit_count"] != 3 || preview["applied"] != false {
		t.Fatalf("%v %v", preview, err)
	}
	expect("use.go", use)
	args["apply"] = true
	out, err := e.RenameSymbol(ctx, args)
	if err != nil || out["remaining_count"] != 0 || out["edit_count"] != 3 || out["applied"] != true {
		t.Fatalf("%v %v", out, err)
	}
	expect("use.go", strings.ReplaceAll(use, "c.Total", "c.InvoiceTotal"))
	expect("calc/price.go", api)
	expect("other.go", "package shop\nfunc Total(n int)int{return n}\nvar C=Total(3)\n")
	again, err := e.RenameSymbol(ctx, args)
	if err != nil || again["edit_count"] != 0 {
		t.Fatalf("%v %v", again, err)
	}
}

func TestRealMigrationRejectsUnsafeBindings(t *testing.T) {
	for _, tc := range []struct{ name, src, use string }{
		{"shadow", "func New(n int)int{return n}", "func Call(New func(int)int)int{return Old(2)}"},
		{"wrong_signature", "func New()int{return 2}", "var A=Old(2)"},
		{"recursive", "func New(n int)int{return Old(n)}", "var A=Old(2)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := "package calc\nfunc Old(n int)int{return n}\n" + tc.src + "\n"
			use := "package calc\n" + tc.use + "\n"
			e, root := assistEngine(t, map[string]string{"go.mod": "module example.org/calc\n\ngo 1.23\n", "api.go": api, "use.go": use}, "go", "gopls")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := e.RenameSymbol(ctx, map[string]any{"path": "api.go", "symbol_path": "Old", "new_name": "New", "uses_only": true, "apply": true})
			if err == nil {
				t.Fatal("unsafe migration was applied")
			}
			t.Log(err)
			for file, body := range map[string]string{"api.go": api, "use.go": use} {
				got, err := os.ReadFile(filepath.Join(root, file))
				if err != nil || string(got) != body {
					t.Fatalf("changed %s: %s", file, got)
				}
			}
		})
	}
}
