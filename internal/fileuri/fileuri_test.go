package fileuri

import "testing"

func TestRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		windows   bool
		path, uri string
	}{
		{false, "/home/me/a.go", "file:///home/me/a.go"},
		{false, "/home/my project/50%/a#b.ts", "file:///home/my%20project/50%25/a%23b.ts"},
		{false, "/C:/odd", "file:///C:/odd"},
		{true, `C:\Users\me\a.go`, "file:///C:/Users/me/a.go"},
		{true, `C:\my project\a.go`, "file:///C:/my%20project/a.go"},
		{true, `\\server\share\a.go`, "file://server/share/a.go"},
	} {
		if got := fromPath(tc.path, tc.windows); got != tc.uri {
			t.Errorf("fromPath(%q) = %q, want %q", tc.path, got, tc.uri)
		}
		if got, ok := toPath(tc.uri, tc.windows); !ok || got != tc.path {
			t.Errorf("toPath(%q) = %q, %v, want %q", tc.uri, got, ok, tc.path)
		}
	}
}

// typescript-language-server and Pyright answer with vscode-uri's spelling:
// a lower-case drive and an encoded colon.
func TestToPathAcceptsServerSpellings(t *testing.T) {
	if got, ok := toPath("file:///c%3A/Users/me/a.ts", true); !ok || got != `c:\Users\me\a.ts` {
		t.Errorf("got %q, %v", got, ok)
	}
	for _, uri := range []string{"untitled:Untitled-1", "http://example.com/a", "%"} {
		if got, ok := toPath(uri, true); ok {
			t.Errorf("toPath(%q) = %q, want a refusal", uri, got)
		}
	}
}

// Published diagnostics are looked up by the URI the client sent, which the
// server may spell differently.
func TestKeyIgnoresSpelling(t *testing.T) {
	for _, tc := range []struct {
		windows bool
		a, b    string
	}{
		{true, "file:///C:/Users/me/a.ts", "file:///c%3A/Users/me/a.ts"},
		{false, "file:///p/[id].tsx", "file:///p/%5Bid%5D.tsx"},
		{false, "file:///p/@scope/a.ts", "file:///p/%40scope/a.ts"},
	} {
		if key(tc.a, tc.windows) != key(tc.b, tc.windows) {
			t.Errorf("%q and %q differ: %q, %q", tc.a, tc.b, key(tc.a, tc.windows), key(tc.b, tc.windows))
		}
	}
	if key("file:///p/a.ts", false) == key("file:///p/A.ts", false) {
		t.Error("case of a file name was ignored")
	}
	if key("untitled:x", false) != "untitled:x" {
		t.Error("a non-file URI must stay as it is")
	}
}
