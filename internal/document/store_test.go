package document

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

type recorder struct{ methods, uris []string }

func (r *recorder) Notify(method string, params any) error {
	uri := ""
	switch v := params.(map[string]any)["textDocument"].(type) {
	case protocol.TextDocumentItem:
		uri = v.URI
	case protocol.VersionedTextDocumentIdentifier:
		uri = v.URI
	case protocol.TextDocumentIdentifier:
		uri = v.URI
	}
	r.methods = append(r.methods, method)
	r.uris = append(r.uris, uri)
	return nil
}

func TestSyncResendsOtherOpenDocumentsChangedOnDisk(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "def.go")
	call := filepath.Join(dir, "call.go")
	for _, p := range []string{def, call} {
		if err := os.WriteFile(p, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStore()
	n := &recorder{}
	if _, err := s.Sync(context.Background(), n, def, "go"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte("package p\n\nfunc F(all bool) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Second)
	if err := os.Chtimes(def, future, future); err != nil {
		t.Fatal(err)
	}
	n.methods, n.uris = nil, nil

	if _, err := s.Sync(context.Background(), n, call, "go"); err != nil {
		t.Fatal(err)
	}
	if len(n.methods) != 2 || n.methods[0] != "textDocument/didChange" || n.uris[0] != fileURI(def) || n.methods[1] != "textDocument/didOpen" {
		t.Fatalf("want didChange for the edited open file before opening the next one, got %v %v", n.methods, n.uris)
	}

	n.methods, n.uris = nil, nil
	if _, err := s.Sync(context.Background(), n, call, "go"); err != nil {
		t.Fatal(err)
	}
	if len(n.methods) != 0 {
		t.Fatalf("unchanged files must not be resent, got %v", n.methods)
	}

	other := &recorder{}
	if err := os.WriteFile(call, []byte("package p\n\nvar x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(call, future.Add(time.Second), future.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	ts := filepath.Join(dir, "a.ts")
	if err := os.WriteFile(ts, []byte("export {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sync(context.Background(), other, ts, "typescript"); err != nil {
		t.Fatal(err)
	}
	if len(other.methods) != 1 || other.methods[0] != "textDocument/didOpen" {
		t.Fatalf("documents of another session must not be sent to this one, got %v", other.methods)
	}
}

// An unchanged open document gets no new diagnostics push, so check_errors
// could not tell "no errors" from "not checked yet". Touch always notifies
// and returns the version the next publish must carry.
func TestTouchAlwaysNotifiesWithANewVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.ts")
	if err := os.WriteFile(path, []byte("export const a = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, n := NewStore(), &recorder{}
	first, err := s.Touch(context.Background(), n, path, "typescript")
	if err != nil || first.Version != 1 || n.methods[len(n.methods)-1] != "textDocument/didOpen" {
		t.Fatalf("first touch = %+v %v %v", first, err, n.methods)
	}
	second, err := s.Touch(context.Background(), n, path, "typescript")
	if err != nil || second.Version != 2 || n.methods[len(n.methods)-1] != "textDocument/didChange" {
		t.Fatalf("unchanged touch = %+v %v %v", second, err, n.methods)
	}
}

func TestCloseForgetsOverlaidDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gone.ts")
	s := NewStore()
	n := &recorder{}
	if err := s.Overlay(n, path, "typescript", []byte("export const a = 1\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(n, path); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(n, path); err != nil {
		t.Fatal(err)
	}
	if s.IsOpen(path) || len(n.methods) != 2 || n.methods[1] != "textDocument/didClose" {
		t.Fatalf("open=%v methods=%v", s.IsOpen(path), n.methods)
	}
}

func TestDeletedDocumentIsReopenedWhenItsFileReturns(t *testing.T) {
	dir := t.TempDir()
	gone, other := filepath.Join(dir, "api.ts"), filepath.Join(dir, "use.ts")
	for _, p := range []string{gone, other} {
		if err := os.WriteFile(p, []byte("export const a = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStore()
	n := &recorder{}
	if _, err := s.Sync(context.Background(), n, gone, "typescript"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sync(context.Background(), n, other, "typescript"); err != nil {
		t.Fatal(err)
	}
	if s.IsOpen(gone) {
		t.Fatal("deleted file still open")
	}
	if err := os.WriteFile(gone, []byte("export const a = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sync(context.Background(), n, other, "typescript"); err != nil {
		t.Fatal(err)
	}
	if !s.IsOpen(gone) || n.methods[len(n.methods)-1] != "textDocument/didOpen" || n.uris[len(n.uris)-1] != FileURI(gone) {
		t.Fatalf("restored file not reopened: %v %v", n.methods, n.uris)
	}
	// The caller learns once that this server got a deleted file back.
	if !s.TakeReappeared(n) || s.TakeReappeared(n) || s.TakeReappeared(&recorder{}) {
		t.Fatal("reappearance not reported exactly once for its server")
	}
}
