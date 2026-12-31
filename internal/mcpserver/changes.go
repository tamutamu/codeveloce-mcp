package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

//go:embed changes.html
var changesHTML string
var changesTemplate = template.Must(template.New("changes").Parse(changesHTML))

type changeSessionKey struct{}
type changeSnapshot struct {
	id, root string
	session  *mcp.ServerSession
	files    []changeSource
}
type changeSource struct {
	path, text string
	exists     bool
}
type changeStore struct {
	mu        sync.Mutex
	snapshots []changeSnapshot
}
type changeNote struct {
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Side  string `json:"side"`
	Title string `json:"title"`
	Text  string `json:"text"`
}
type changeFile struct {
	Path          string
	Status        string
	Before, After []string
	// Zero-based half-open line ranges in both snapshots.
	Edits [][4]int
	// RenameOnly: every changed line only replaces one name (groupRenames).
	RenameOnly bool
}
type changeReport struct {
	Base, Title string
	// Written by the agent.
	What, Why, Unchecked string
	Files                []changeFile
	Notes                []changeNote
	// Found by codeveloce.
	Checks  changeChecks
	Renames []renameGroup
	Text    map[string]string // the page's own words, in the reader's language
}

func changeSchema() map[string]any {
	str := map[string]any{"type": "string"}
	return map[string]any{
		"paths": map[string]any{"type": "array", "items": str},
		"base":  str, "output": str, "title": str, "what": str, "why": str, "unchecked": str,
		"notes": map[string]any{"type": "array", "items": leanSchema(map[string]any{
			"path": str, "line": map[string]any{"type": "integer"}, "side": map[string]any{"type": "string", "enum": []string{"before", "after"}}, "title": str, "text": str,
		}, "path", "line", "text")},
	}
}

func (s *changeStore) run(ctx context.Context, e *tools.Engine, in map[string]any) (map[string]any, error) {
	var args struct {
		Paths               []string
		Base, Output, Title string
		What, Why           string
		Unchecked           string
		Notes               []changeNote
	}
	raw, err := json.Marshal(in)
	if err != nil || json.Unmarshal(raw, &args) != nil || len(args.Notes) > 100 || len(args.Title) > 300 || len(args.What)+len(args.Why)+len(args.Unchecked) > 20000 {
		return nil, core.NewError(core.InvalidArgument, "invalid change report arguments")
	}
	root := e.WS.Root()
	session, _ := ctx.Value(changeSessionKey{}).(*mcp.ServerSession)
	var before []changeSource
	label := "start of turn"
	if args.Base != "" && args.Base != "HEAD" {
		if len(args.Paths) > 0 {
			return nil, core.NewError(core.InvalidArgument, "snapshot already specifies paths")
		}
		s.mu.Lock()
		for _, snap := range s.snapshots {
			if snap.id == args.Base && snap.root == root && snap.session == session {
				before = snap.files
				break
			}
		}
		s.mu.Unlock()
		if before == nil {
			return nil, core.NewError(core.InvalidArgument, "unknown or expired snapshot in this session")
		}
		for _, f := range before {
			args.Paths = append(args.Paths, f.path)
		}
	}
	if len(args.Paths) == 0 || len(args.Paths) > 40 {
		return nil, core.NewError(core.InvalidArgument, "select 1 to 40 workspace files")
	}
	if args.Base == "" {
		if args.Output != "" || len(args.Notes) > 0 || args.Title != "" || args.What+args.Why+args.Unchecked != "" {
			return nil, core.NewError(core.InvalidArgument, "use base=<snapshot ID> or base=HEAD to create HTML")
		}
	} else if !filepath.IsLocal(args.Output) || !strings.EqualFold(filepath.Ext(args.Output), ".html") {
		return nil, core.NewError(core.InvalidPath, "output must be a new workspace-relative .html file")
	} else if strings.TrimSpace(args.What) == "" || strings.TrimSpace(args.Why) == "" {
		return nil, core.NewError(core.InvalidArgument, "pass what (what you changed, in plain words) and why (the reason, and what you decided against) in the user's language, and unchecked for what you did not verify")
	}
	current, err := readChangeSources(root, args.Paths)
	if err != nil {
		return nil, err
	}
	if args.Base == "" {
		id := rand.Text()
		s.mu.Lock()
		s.snapshots = append(s.snapshots, changeSnapshot{id, root, session, current})
		if len(s.snapshots) > 16 {
			s.snapshots = append([]changeSnapshot(nil), s.snapshots[1:]...)
		}
		s.mu.Unlock()
		return map[string]any{"snapshot": id, "files": len(current)}, nil
	}
	whole := ctx
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if args.Base == "HEAD" {
		rev, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "HEAD").Output()
		if err != nil {
			return nil, core.NewError(core.InvalidArgument, "HEAD comparison requires a Git commit")
		}
		commit := strings.TrimSpace(string(rev))
		label = "HEAD · " + commit[:min(10, len(commit))]
		total := 0
		for _, f := range current {
			old, err := headSource(ctx, root, commit, f.path)
			if err != nil {
				return nil, err
			}
			total += len(old.text)
			if total > maxEmbeddedSourceTotal {
				return nil, core.NewError(core.InvalidArgument, "HEAD selection exceeds 2 MiB")
			}
			before = append(before, old)
		}
	}
	report := changeReport{Base: label, Title: args.Title, What: args.What, Why: args.Why, Unchecked: args.Unchecked, Notes: args.Notes}
	tmp, err := os.MkdirTemp("", "codeveloce-compare-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	lineCount := 0
	for i, f := range current {
		old := before[i]
		if old == f {
			continue
		}
		file := changeFile{Path: f.path, Status: "modified", Before: sourceLines(old.text), After: sourceLines(f.text)}
		lineCount += len(file.Before) + len(file.After)
		if lineCount > 50000 {
			return nil, core.NewError(core.InvalidArgument, "select fewer files (50000 lines total)")
		}
		if !old.exists {
			file.Status = "added"
		} else if !f.exists {
			file.Status = "deleted"
		}
		file.Edits, err = changeRanges(ctx, tmp, old.text, f.text)
		if err != nil {
			return nil, err
		}
		report.Files = append(report.Files, file)
	}
	if len(report.Files) == 0 {
		return nil, core.NewError(core.InvalidArgument, "no content changes in the selected paths")
	}
	for i, n := range report.Notes {
		if n.Side == "" {
			n.Side = "after"
			report.Notes[i].Side = n.Side
		}
		lines := 0
		for _, f := range report.Files {
			if f.Path == n.Path {
				if n.Side == "before" {
					lines = len(f.Before)
				} else if n.Side == "after" {
					lines = len(f.After)
				}
			}
		}
		if n.Line < 1 || n.Line > lines || strings.TrimSpace(n.Text) == "" || len(n.Text) > 3000 || len(n.Title) > 300 {
			return nil, core.NewError(core.InvalidArgument, fmt.Sprintf("note %d needs a changed path, an existing line on that side and short text", i+1))
		}
	}
	report.Text = reportText(args.What + args.Why)
	report.Renames = groupRenames(report.Files)
	report.Checks = reviewReportedFiles(whole, e, report.Files)
	report.Checks.keepErrorFiles(report.Files)
	var buf bytes.Buffer
	if err := changesTemplate.Execute(&buf, report); err != nil {
		return nil, err
	}
	if err := saveHTML(root, args.Output, buf.Bytes()); err != nil {
		return nil, err
	}
	return map[string]any{"output": args.Output, "base": label, "files": len(report.Files), "notes": len(report.Notes), "checks": report.Checks.summary()}, nil
}

func readChangeSources(workspace string, paths []string) ([]changeSource, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []changeSource
	seen := map[string]bool{}
	total := 0
	for _, path := range paths {
		if !filepath.IsLocal(path) || path != filepath.ToSlash(filepath.Clean(path)) || seen[path] || strings.Contains(strings.ToLower("/"+path+"/"), "/.git/") {
			return nil, core.NewError(core.InvalidPath, "use unique clean workspace-relative file paths")
		}
		seen[path] = true
		item := changeSource{path: path}
		info, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			out = append(out, item)
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return nil, core.NewError(core.InvalidPath, "expected regular workspace file: "+path)
		}
		f, err := root.Open(path)
		if err != nil {
			return nil, err
		}
		item.text, err = readChangeText(f, path)
		f.Close()
		if err != nil {
			return nil, err
		}
		item.exists = true
		total += len(item.text)
		if total > maxEmbeddedSourceTotal {
			return nil, core.NewError(core.InvalidArgument, "selection exceeds 2 MiB")
		}
		out = append(out, item)
	}
	return out, nil
}

func readChangeText(r io.Reader, path string) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxEmbeddedSourceFile+1))
	if err != nil || len(b) > maxEmbeddedSourceFile || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", core.NewError(core.InvalidArgument, "expected UTF-8 text up to 256 KiB: "+path)
	}
	return string(b), nil
}

func headSource(ctx context.Context, root, commit, path string) (changeSource, error) {
	item := changeSource{path: path}
	entry, err := exec.CommandContext(ctx, "git", "-C", root, "--literal-pathspecs", "ls-tree", "-z", commit, "--", path).Output()
	if err != nil {
		return item, err
	}
	if len(entry) == 0 {
		return item, nil
	}
	header, _, _ := strings.Cut(string(entry), "\t")
	parts := strings.Fields(header)
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "100") || parts[1] != "blob" {
		return item, core.NewError(core.InvalidPath, "expected regular HEAD file: "+path)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", root, "cat-file", "blob", parts[2])
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return item, err
	}
	if err = cmd.Start(); err != nil {
		return item, err
	}
	item.text, err = readChangeText(stdout, path)
	stdout.Close()
	wait := cmd.Wait()
	if err != nil {
		return item, err
	}
	item.exists = true
	return item, wait
}

func sourceLines(text string) []string {
	if text == "" {
		return []string{}
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

var changeHunk = regexp.MustCompile(`(?m)^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@`)

func changeRanges(ctx context.Context, tmp, a, b string) ([][4]int, error) {
	if a == b {
		return [][4]int{}, nil
	}
	if err := os.WriteFile(filepath.Join(tmp, "before"), []byte(a), 0600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "after"), []byte(b), 0600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "-U0", "--", "before", "after")
	cmd.Dir = tmp
	data, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return nil, core.NewError(core.InternalError, "Git could not compare snapshots")
	}
	var edits [][4]int
	for _, m := range changeHunk.FindAllSubmatch(data, -1) {
		var edit [4]int
		for _, i := range []int{0, 2} {
			start, _ := strconv.Atoi(string(m[i+1]))
			count := 1
			if len(m[i+2]) > 0 {
				count, _ = strconv.Atoi(string(m[i+2]))
			}
			if count > 0 {
				start--
			}
			edit[i], edit[i+1] = start, start+count
		}
		edits = append(edits, edit)
	}
	if len(edits) == 0 {
		return nil, core.NewError(core.InternalError, "no Git hunks for changed text")
	}
	return edits, nil
}
