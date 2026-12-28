package tools

import (
	"bytes"
	"context"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// A language server answers for the project its configuration describes.
// Scripts, build tooling and separate modules are often left out of it and
// still use its code. This file finds them: files a server can be given are
// opened, the rest is reported as unchecked.

// warmOutsideProject opens the TypeScript files that spell name and that the
// project of d does not contain, so tsserver loads them too: scripts, tooling
// and the tests a build project excludes. It returns their paths.
func (e *Engine) warmOutsideProject(ctx context.Context, p language.Profile, s *session.Session, d document.Document, name string) (map[string]bool, error) {
	candidates, err := e.projectCandidates(ctx, p, s.Root(), name, false)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	// Without the list (another server) every candidate is opened: slower,
	// and as complete.
	known := e.tsserverProjectFiles(ctx, s, d.Path)
	var open []projectCandidate
	outside := map[string]bool{}
	for _, c := range candidates {
		if !known[projectFileKey(c.path)] {
			open = append(open, c)
			outside[c.rel] = known != nil
		}
	}
	return outside, e.openLimited(ctx, s, name, open)
}

// goExcluded reports whether the build leaves the Go file at full out: its
// constraint is not satisfied on this platform without further tags. gopls
// loads the others, so their diagnostics and uses are real.
func goExcluded(full string, content []byte) bool {
	if !goBuildConstrained(content) {
		return false
	}
	match, err := build.Default.MatchFile(filepath.Dir(full), filepath.Base(full))
	return err != nil || !match
}

// goFileConstrained reports whether the Go file at path is built only for some
// platforms or tags.
func goFileConstrained(path string) bool {
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if goBuildConstrained(content) {
		return true
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".go"), "_test"), "_")
	return len(parts) > 1 && goPlatformNames[parts[len(parts)-1]]
}

var goPlatformNames = map[string]bool{
	"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "illumos": true, "ios": true, "js": true,
	"linux": true, "netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true, "windows": true,
	"386": true, "amd64": true, "arm": true, "arm64": true, "loong64": true, "mips": true, "mipsle": true, "mips64": true,
	"mips64le": true, "ppc64": true, "ppc64le": true, "riscv64": true, "s390x": true, "wasm": true,
}

var (
	pyrightIncludeJSON = regexp.MustCompile(`"include"\s*:\s*\[([^\]]*)\]`)
	pyrightIncludeTOML = regexp.MustCompile(`(?m)^\s*include\s*=\s*\[([^\]]*)\]`)
	pyrightString      = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)
)

// pyrightInclude reports which files the project's Pyright settings certainly
// analyse, or nil when that cannot be told: only a list of plain directories
// with nothing excluded.
func pyrightInclude(root string) func(path string) bool {
	var list []byte
	if data, err := os.ReadFile(filepath.Join(root, "pyrightconfig.json")); err == nil {
		if m := pyrightIncludeJSON.FindSubmatch(data); m != nil && !bytes.Contains(data, []byte(`"exclude"`)) && !bytes.Contains(data, []byte(`"ignore"`)) && !bytes.Contains(data, []byte(`"extends"`)) {
			list = m[1]
		}
	} else if data, err := os.ReadFile(filepath.Join(root, "pyproject.toml")); err == nil {
		_, section, ok := strings.Cut(string(data), "[tool.pyright]")
		if !ok {
			return nil
		}
		if next := strings.Index(section, "\n["); next >= 0 {
			section = section[:next]
		}
		if m := pyrightIncludeTOML.FindStringSubmatch(section); m != nil && !regexp.MustCompile(`(?m)^\s*(exclude|ignore|extends)\s*=`).MatchString(section) {
			list = []byte(m[1])
		}
	}
	var dirs []string
	for _, m := range pyrightString.FindAllSubmatch(list, -1) {
		dir := string(m[1]) + string(m[2])
		if dir == "" || strings.ContainsAny(dir, "*?") {
			return nil
		}
		dirs = append(dirs, filepath.Join(root, filepath.FromSlash(dir)))
	}
	if len(dirs) == 0 {
		return nil
	}
	return func(path string) bool { return within(path, dirs) }
}

// noteUnchecked marks a list of callers or implementations as incomplete when
// the server did not look everywhere: gopls answers from its module, and for
// TypeScript missed names the projects that could not be asked.
func (e *Engine) noteUnchecked(ctx context.Context, p language.Profile, s *session.Session, d document.Document, pos protocol.Position, name, missed string, out map[string]any) {
	if p.SessionKey == "go" {
		missed = e.uncheckedGoUses(ctx, p, s.Root(), name, e.goTargetAt(d.Path, pos.Line, name))
	}
	if missed == "" {
		return
	}
	meta, _ := out["meta"].(core.Meta)
	meta.Complete, meta.Warnings = false, append(meta.Warnings, missed)
	out["meta"] = meta
}

// tsserverProjectFiles is the set of files in the project tsserver opened for
// full, or nil when the server does not say.
func (e *Engine) tsserverProjectFiles(ctx context.Context, s *session.Session, full string) map[string]bool {
	info, ok := e.tsserverProjectInfo(ctx, s, full, true)
	if !ok {
		return nil
	}
	files := make(map[string]bool, len(info.FileNames))
	for _, name := range info.FileNames {
		files[projectFileKey(name)] = true
	}
	return files
}

func projectFileKey(path string) string {
	path = filepath.Clean(filepath.FromSlash(path))
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

var (
	pyrightJSONScope = regexp.MustCompile(`"(?:include|exclude|ignore)"\s*:`)
	pyrightTOMLScope = regexp.MustCompile(`(?m)^\s*(?:include|exclude|ignore)\s*=`)
)

// pyrightScoped reports whether the project tells Pyright to analyse only part
// of the workspace. Files outside that part are analysed once they are open.
func pyrightScoped(root string) bool {
	if data, err := os.ReadFile(filepath.Join(root, "pyrightconfig.json")); err == nil {
		return pyrightJSONScope.Match(data)
	}
	data, err := os.ReadFile(filepath.Join(root, "pyproject.toml"))
	if err != nil {
		return false
	}
	_, section, ok := strings.Cut(string(data), "[tool.pyright]")
	if !ok {
		return false
	}
	if next := strings.Index(section, "\n["); next >= 0 {
		section = section[:next]
	}
	return pyrightTOMLScope.MatchString(section)
}

// dependentGoModules lists the directories of other modules in the workspace
// that require the module in root. gopls answers for the module (or go.work
// workspace) of the file it is asked about and does not search them.
func (e *Engine) dependentGoModules(ctx context.Context, root string) []string {
	modulePath := func(dir string) (string, *modfile.File) {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			return "", nil
		}
		f, err := modfile.ParseLax("go.mod", data, nil)
		if err != nil || f.Module == nil {
			return "", nil
		}
		return f.Module.Mod.Path, f
	}
	name, _ := modulePath(root)
	if name == "" {
		return nil
	}
	together := goWorkspaceModules(root, e.WS.Root())
	var out []string
	_ = filepath.WalkDir(e.WS.Root(), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return filepath.SkipAll
		}
		if entry.IsDir() {
			if path != e.WS.Root() && e.skipSourceDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.Dir(path)
		if entry.Name() != "go.mod" || dir == root || slices.Contains(together, dir) && slices.Contains(together, root) {
			return nil
		}
		if _, f := modulePath(dir); f != nil && slices.ContainsFunc(f.Require, func(r *modfile.Require) bool { return r.Mod.Path == name }) {
			out = append(out, dir)
		}
		return nil
	})
	return out
}

// goWorkspaceModules lists the module directories of the go.work file that
// applies to dir, looking no higher than top.
func goWorkspaceModules(dir, top string) []string {
	for ; ; dir = filepath.Dir(dir) {
		if data, err := os.ReadFile(filepath.Join(dir, "go.work")); err == nil {
			work, err := modfile.ParseWork("go.work", data, nil)
			if err != nil {
				return nil
			}
			var out []string
			for _, use := range work.Use {
				if filepath.IsAbs(use.Path) {
					out = append(out, filepath.Clean(use.Path))
				} else {
					out = append(out, filepath.Join(dir, filepath.FromSlash(use.Path)))
				}
			}
			return out
		}
		if dir == top || dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func within(path string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
	})
}

// uncheckedGoUses is a warning about the lines spelling name in files gopls
// did not load, or "".
func (e *Engine) uncheckedGoUses(ctx context.Context, p language.Profile, root, name string, target *goTarget) string {
	left, ok := e.renameLeftovers(ctx, p, root, name, nil, nil, target)
	if !ok {
		return ""
	}
	count, _ := left["unchecked_count"].(int)
	if count == 0 {
		return ""
	}
	var at []string
	for _, line := range left["lines"].([]map[string]any) {
		if line["build_tag"] == true || line["other_module"] == true {
			at = append(at, fmt.Sprintf("%v:%v", line["path"], line["line"]))
		}
	}
	if len(at) > 3 {
		at = append(at[:3], "…")
	}
	return fmt.Sprintf("%s: %d line(s) spell it in files gopls did not load, behind build tags or in another Go module (%s)", name, count, strings.Join(at, ", "))
}

// generatedDirs usually hold build output, and are source in some projects
// (Hono keeps its build scripts in build/).
var generatedDirs = map[string]bool{"dist": true, "build": true, "target": true, "coverage": true}

const trackedDirTTL = time.Minute

type trackedDir struct {
	tracked bool
	at      time.Time
}

// skipSourceDir reports whether a walk over the project's sources leaves out
// the directory at path. Build output is left out unless Git tracks it.
func (e *Engine) skipSourceDir(path string) bool {
	name := filepath.Base(path)
	if !workspaceListExcludedDirs[name] {
		return false
	}
	if !generatedDirs[name] {
		return true
	}
	if v, ok := e.trackedDirs.Load(path); ok && time.Since(v.(trackedDir).at) < trackedDirTTL {
		return !v.(trackedDir).tracked
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := gitOutput(ctx, filepath.Dir(path), "ls-files", "-z", "--", name)
	tracked := err == nil && len(out) > 0
	e.trackedDirs.Store(path, trackedDir{tracked, time.Now()})
	return !tracked
}
