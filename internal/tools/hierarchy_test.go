package tools

import "testing"

func TestPyQualifiedNameNamesTheClassOfAMethod(t *testing.T) {
	text := []byte("class Base(\n    Other,\n):\n    x = 1\n\n    @property\n    def a(self):\n        def inner():\n            pass\n        return 1\n\n    async def __call__(\n        self,\n    ):\n        pass\n\ndef top():\n    pass\n")
	for _, c := range []struct {
		line int
		name string
		want string
	}{{7, "a", "Base.a"}, {12, "__call__", "Base.__call__"}, {8, "inner", ""}, {17, "top", ""}} {
		if got := pyQualifiedName(text, c.line, c.name); got != c.want {
			t.Errorf("line %d: got %q, want %q", c.line, got, c.want)
		}
	}
}
