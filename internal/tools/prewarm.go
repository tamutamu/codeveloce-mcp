package tools

import (
	"bufio"
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// Prewarm starts the outermost language server of each configured project
// language and, for TypeScript, loads the tsconfig project. Codex starts a new
// MCP process for every thread, so without this the first tool call of every
// task paid 5-10 s of server start and project load (TypeORM, Hono traces).
// It never blocks the MCP handshake and skips servers that would need a
// download, so managed mode still installs nothing until a tool needs it.
func (e *Engine) Prewarm(ctx context.Context) {
	for _, key := range []string{"typescript-javascript", "go", "python"} {
		if !e.Sessions.Configured(key) {
			continue
		}
		servers, err := e.Sessions.ForAll(key)
		if err != nil {
			continue
		}
		p, err := language.ForLanguage(languageName(key))
		if err != nil {
			continue
		}
		// One server per language: the one owning the most source files.
		// Starting all 21 Hono subproject servers would cost more than the
		// first call it saves.
		roots := make([]string, 0, len(servers))
		for _, s := range servers {
			roots = append(roots, s.Root())
		}
		target := largestRoot(e.WS.Root(), roots, key)
		for _, s := range servers {
			if s.Root() != target || !s.Launchable() {
				continue
			}
			go e.prewarmServer(ctx, p, s)
			break
		}
	}
}

func (e *Engine) prewarmServer(ctx context.Context, p language.Profile, s *session.Session) {
	if err := s.Ensure(ctx); err != nil {
		slog.Debug("prewarm: language server did not start", "profile", p.SessionKey, "root", s.Root(), "error", err)
		return
	}
	if p.SessionKey == "python" {
		// Pyright evaluates nothing until asked; warm, a member's references
		// take 0.3 s instead of 6–9 s on FastAPI (session/warm.go).
		s.WarmWorkspace()
		return
	}
	if p.SessionKey != "typescript-javascript" {
		return
	}
	path, line, column, ok := primeTarget(s.Root())
	if !ok {
		return
	}
	fileProfile, err := language.FromPath(path)
	if err != nil {
		return
	}
	// Syncing a file check_errors is showing with its committed content
	// would replace that content in the middle of the comparison.
	e.OverlayMu.RLock()
	defer e.OverlayMu.RUnlock()
	d, err := e.Docs.Sync(ctx, s, path, fileProfile.LanguageID)
	if err != nil {
		return
	}
	pos, err := document.ToLSP(d.Text, core.Position{Line: line, Column: column}, s.Capabilities().PositionEncoding)
	if err != nil {
		return
	}
	if err := e.primeProjectOnce(ctx, p, s, d, pos); err != nil {
		slog.Debug("prewarm: project load failed", "root", s.Root(), "error", err)
		return
	}
	// The call hierarchy loads the file's own project. The first reference
	// search also loads the other projects of the solution; do that now.
	if _, err := e.locationsAt(ctx, nil, s, d.URI, pos, "textDocument/references", map[string]any{"context": map[string]bool{"includeDeclaration": false}}); err != nil {
		slog.Debug("prewarm: reference search failed", "root", s.Root(), "error", err)
	}
}

var exportedDeclaration = regexp.MustCompile(`^export\s+(?:default\s+)?(?:async\s+)?(?:function\*?|const|let|class|abstract\s+class)\s+([A-Za-z_$][\w$]*)`)

// primeTarget returns the first exported declaration in a production
// TypeScript/JavaScript file under root: a position the call-hierarchy prime
// can load the project from. Tests are excluded by tsconfig.build in Hono.
func primeTarget(root string) (string, int, int, bool) {
	// The sources proper first: tooling folders that sort before src/ are
	// often outside the project the first question needs.
	if found, line, column, ok := firstExport(filepath.Join(root, "src")); ok {
		return found, line, column, true
	}
	return firstExport(root)
}

func firstExport(root string) (string, int, int, bool) {
	var found string
	var line, column int
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path != root && (workspaceListExcludedDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".d.ts") || isProjectTestFile(name) {
			return nil
		}
		if p, err := language.FromPath(name); err != nil || p.SessionKey != "typescript-javascript" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for n := 1; scanner.Scan() && n <= 400; n++ {
			text := scanner.Text()
			if m := exportedDeclaration.FindStringSubmatchIndex(text); m != nil {
				found, line, column = path, n, utf8.RuneCountInString(text[:m[2]])+1
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found, line, column, found != ""
}

// largestRoot assigns every source file of the profile to the deepest server
// root containing it and returns the root that owns the most files.
func largestRoot(workspaceRoot string, roots []string, sessionKey string) string {
	if len(roots) == 1 {
		return roots[0]
	}
	counts := make(map[string]int, len(roots))
	scanned := 0
	_ = filepath.WalkDir(workspaceRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path != workspaceRoot && (workspaceListExcludedDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if p, err := language.FromPath(entry.Name()); err != nil || p.SessionKey != sessionKey {
			return nil
		}
		if scanned++; scanned > projectWarmMaxFiles {
			return filepath.SkipAll
		}
		owner := ""
		for _, root := range roots {
			if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") && len(root) > len(owner) {
				owner = root
			}
		}
		if owner != "" {
			counts[owner]++
		}
		return nil
	})
	best := ""
	for _, root := range roots {
		if best == "" || counts[root] > counts[best] {
			best = root
		}
	}
	return best
}
