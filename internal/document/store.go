package document

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

// Notifier sends document lifecycle messages to an LSP server.
type Notifier interface {
	Notify(method string, params any) error
}

// Document is the versioned file state known by an LSP session.
type Document struct {
	Path, URI, LanguageID, Hash string
	Version                     int32
	Text                        []byte
	Opened                      bool
	// ContentAt is when the server was last sent different content. A push
	// without a version that arrived after it describes the current text.
	ContentAt time.Time
}

type entry struct {
	Document
	owner   Notifier
	modTime time.Time
	size    int64
}

// Store tracks files that have been opened in an LSP session.
type Store struct {
	mu   sync.Mutex
	docs map[string]*entry
	// gone holds documents closed because their file was deleted. A server
	// without a file watcher keeps treating such a path as missing after the
	// file comes back (tsserver: "Cannot find module"), so it is opened again
	// once it exists.
	gone map[string]*entry
	// reappeared records the servers that got such a document back. Opening
	// it is not enough for tsserver: an importer's failed module lookup stays
	// cached until its file watcher fires, so the caller reloads the project.
	reappeared map[Notifier]bool
}

// NewStore creates an empty document store.
func NewStore() *Store {
	return &Store{docs: map[string]*entry{}, gone: map[string]*entry{}, reappeared: map[Notifier]bool{}}
}

// Sync opens a new document or sends its latest content to the language server.
// Other documents the same server has open are resent first when they changed on
// disk, because the server answers from its open copy rather than the file.
func (s *Store) Sync(_ context.Context, n Notifier, path, languageID string) (Document, error) {
	b, info, err := read(path)
	if err != nil {
		return Document{}, err
	}
	if !utf8.Valid(b) {
		return Document{}, core.NewError(core.InvalidArgument, "file is not valid UTF-8")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshOthers(n, path); err != nil {
		return Document{}, err
	}
	d := s.docs[path]
	if d == nil {
		uri := fileURI(path)
		d = &entry{Document: Document{Path: path, URI: uri, LanguageID: languageID, Version: 1, Text: b, Hash: hashOf(b), ContentAt: time.Now()}, owner: n}
		if err := n.Notify("textDocument/didOpen", map[string]any{"textDocument": protocol.TextDocumentItem{URI: uri, LanguageID: languageID, Version: 1, Text: string(b)}}); err != nil {
			return Document{}, err
		}
		d.Opened = true
		s.docs[path] = d
	} else if err := d.update(n, b); err != nil {
		return Document{}, err
	}
	d.modTime, d.size = info.ModTime(), info.Size()
	return d.Document, nil
}

// Overlay makes the server see text for path instead of the file on disk,
// opening the document when needed. The next Sync of path sends the file's
// content again. check_errors uses it to ask what the importers' errors were
// before an edit.
func (s *Store) Overlay(n Notifier, path, languageID string, text []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.docs[path]
	if d == nil {
		uri := fileURI(path)
		d = &entry{Document: Document{Path: path, URI: uri, LanguageID: languageID, Version: 1, Text: text, Hash: hashOf(text), ContentAt: time.Now()}, owner: n}
		if err := n.Notify("textDocument/didOpen", map[string]any{"textDocument": protocol.TextDocumentItem{URI: uri, LanguageID: languageID, Version: 1, Text: string(text)}}); err != nil {
			return err
		}
		d.Opened = true
		s.docs[path] = d
		return nil
	}
	return d.update(n, text)
}

// Close tells the server to forget path and drops it from the store. It is
// for documents shown only through Overlay whose file no longer exists.
func (s *Store) Close(n Notifier, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.docs[path]
	if d == nil {
		return nil
	}
	delete(s.docs, path)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		s.gone[path] = d
	}
	return n.Notify("textDocument/didClose", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}})
}

// IsOpen reports whether path is open on the server, i.e. the server answers
// for this store's copy of it rather than for the file on disk.
func (s *Store) IsOpen(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.docs[path]
	return ok
}

// Touch syncs the document and, when Sync sent nothing because the content
// is unchanged, sends a didChange with a new version anyway. The returned
// Version is the one the server's next diagnostics push will carry.
func (s *Store) Touch(ctx context.Context, n Notifier, path, languageID string) (Document, error) {
	s.mu.Lock()
	var before int32
	known := false
	if d := s.docs[path]; d != nil {
		before, known = d.Version, true
	}
	s.mu.Unlock()
	d, err := s.Sync(ctx, n, path, languageID)
	if err != nil || !known || d.Version != before {
		return d, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.docs[path]
	e.Version++
	if err := n.Notify("textDocument/didChange", map[string]any{"textDocument": protocol.VersionedTextDocumentIdentifier{URI: e.URI, Version: e.Version}, "contentChanges": []map[string]string{{"text": string(e.Text)}}}); err != nil {
		return Document{}, err
	}
	return e.Document, nil
}

// refreshOthers resends open documents of n whose file changed since the last
// sync and closes those whose file is gone, so the server reads them from disk.
func (s *Store) refreshOthers(n Notifier, except string) error {
	for path, d := range s.gone {
		if d.owner != n {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		delete(s.gone, path)
		s.reappeared[n] = true
		b, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(b) || path == except {
			continue
		}
		d.Version++
		d.Text, d.Hash, d.ContentAt, d.modTime, d.size = b, hashOf(b), time.Now(), info.ModTime(), info.Size()
		if err := n.Notify("textDocument/didOpen", map[string]any{"textDocument": protocol.TextDocumentItem{URI: d.URI, LanguageID: d.LanguageID, Version: d.Version, Text: string(b)}}); err != nil {
			return err
		}
		s.docs[path] = d
	}
	for path, d := range s.docs {
		if path == except || d.owner != n {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			if !os.IsNotExist(err) {
				continue
			}
			if err := n.Notify("textDocument/didClose", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}}); err != nil {
				return err
			}
			delete(s.docs, path)
			s.gone[path] = d
			continue
		}
		if info.ModTime().Equal(d.modTime) && info.Size() == d.size {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(b) {
			continue
		}
		if err := d.update(n, b); err != nil {
			return err
		}
		d.modTime, d.size = info.ModTime(), info.Size()
	}
	return nil
}

func (d *entry) update(n Notifier, b []byte) error {
	hash := hashOf(b)
	if d.Hash == hash {
		return nil
	}
	d.Version++
	if err := n.Notify("textDocument/didChange", map[string]any{"textDocument": protocol.VersionedTextDocumentIdentifier{URI: d.URI, Version: d.Version}, "contentChanges": []map[string]string{{"text": string(b)}}}); err != nil {
		return err
	}
	d.Text = b
	d.Hash = hash
	d.ContentAt = time.Now()
	return nil
}

func read(path string) ([]byte, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	b, err := os.ReadFile(path)
	return b, info, err
}

func hashOf(b []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func fileURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// FileURI is the URI this store uses for path, for requests about a file it
// has not opened.
func FileURI(path string) string { return fileURI(path) }

// TakeReappeared reports whether a document closed because its file was
// deleted was opened again on n since the last call, and forgets it.
func (s *Store) TakeReappeared(n Notifier) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	back := s.reappeared[n]
	delete(s.reappeared, n)
	return back
}
