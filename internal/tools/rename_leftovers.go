package tools

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

const (
	renameLeftoverLimit    = 30
	renameLeftoverLineText = 160
	// renameDocLineLimit lines of documentation are quoted; agents grepped
	// for them when only the paths were given.
	renameDocLineLimit = 8
)

// clipLine trims a source line for a report, cutting at a rune boundary.
func clipLine(line []byte) string {
	text := strings.TrimSpace(string(line))
	if len(text) <= renameLeftoverLineText {
		return text
	}
	cut := renameLeftoverLineText
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

// renameLeftovers lists source lines that still spell the old name after the
// language server's rename edits. A server only renames files it loaded: gopls
// skips Go files behind build tags it was not configured with, and the rename
// result gives no sign of them. Without this list the agent has to rerun a text
// search over the whole project after every rename. For Go, an unedited line in
// a file gopls loaded is another declaration sharing the name, so it is only
// counted: listing every same-named method call buries the skipped files.
// Lines in files gopls did not load (build tags, other modules that depend on
// this one) are marked and counted in unchecked_count: they may be real uses.
func (e *Engine) renameLeftovers(ctx context.Context, p language.Profile, root, name string, files []fileEditPreview, extra map[string]int, target *goTarget) (map[string]any, bool) {
	if name == "" {
		return nil, false
	}
	renamed := map[string]int{}
	for key, n := range extra {
		renamed[key] += n
	}
	for _, file := range files {
		for _, edit := range file.Edits {
			renamed[renameLineKey(file.Path, edit.Range.Start.Line)]++
		}
	}
	needle := []byte(name)
	var lines, unchecked []map[string]any
	count, uncheckedCount, others, scanned, size := 0, 0, 0, 0, int64(0)
	var dependents []string
	if p.SessionKey == "go" {
		dependents = e.dependentGoModules(ctx, root)
	}
	complete := true
	// Documentation is not renamed by any server. Agents grepped for it after
	// every rename, one extra turn (docs/benchmarks/claude-2026-12-18.md).
	docs := map[string]int{}
	var docLines []map[string]any
	docCount, docBytes := 0, int64(0)
	visit := func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			complete = false
			return filepath.SkipAll
		}
		if entry.IsDir() {
			if path != root && !slices.Contains(dependents, path) && e.skipSourceDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(e.WS.Root(), path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if renameDocFile(rel) {
			if info, err := entry.Info(); err == nil {
				docBytes += info.Size()
			}
			if docBytes > projectWarmMaxBytes {
				return nil
			}
			if content, err := os.ReadFile(path); err == nil && bytes.Contains(content, needle) {
				for i, line := range bytes.Split(content, []byte("\n")) {
					if identifierHits(line, needle) > 0 {
						docs[rel]++
						docCount++
						if len(docLines) < renameDocLineLimit {
							docLines = append(docLines, map[string]any{"path": rel, "line": i + 1, "text": clipLine(line)})
						}
					}
				}
			}
			return nil
		}
		candidate, err := language.FromPath(rel)
		if err != nil || candidate.SessionKey != p.SessionKey {
			return nil
		}
		scanned++
		if info, err := entry.Info(); err == nil {
			size += info.Size()
		}
		if scanned > projectWarmMaxFiles || size > projectWarmMaxBytes {
			complete = false
			return filepath.SkipAll
		}
		content, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(content, needle) {
			return nil
		}
		buildTag := p.SessionKey == "go" && goBuildConstrained(content)
		otherModule := within(path, dependents)
		loaded := p.SessionKey == "go" && !buildTag && !otherModule
		var refers func([]byte) bool
		if buildTag || otherModule {
			refers = target.canRefer(rel, content)
		}
		for i, line := range bytes.Split(content, []byte("\n")) {
			hits := identifierHits(line, needle)
			if hits == 0 {
				continue
			}
			lineNo := i + 1
			if hits <= renamed[renameLineKey(rel, lineNo)] {
				continue
			}
			if loaded || refers != nil && !refers(line) {
				others++
				continue
			}
			count++
			entry := map[string]any{"path": rel, "line": lineNo, "text": clipLine(line)}
			if buildTag || otherModule {
				entry[map[bool]string{true: "build_tag", false: "other_module"}[buildTag]] = true
				if uncheckedCount++; len(unchecked) < renameLeftoverLimit {
					unchecked = append(unchecked, entry)
				}
			} else if len(lines) < renameLeftoverLimit {
				lines = append(lines, entry)
			}
		}
		return nil
	}
	_ = filepath.WalkDir(root, visit)
	for _, dir := range dependents {
		if !within(dir, []string{root}) {
			_ = filepath.WalkDir(dir, visit)
		}
	}
	// The lines that may be real uses come first.
	lines = append(unchecked, lines...)
	out := map[string]any{"count": count, "lines": lines}
	if uncheckedCount > 0 {
		out["unchecked_count"] = uncheckedCount
	}
	if others > 0 {
		out["other_declarations"] = others
	}
	if count > len(lines) {
		out["omitted"] = count - len(lines)
	}
	if !complete {
		out["incomplete"] = true
	}
	if docCount > 0 {
		paths := make([]string, 0, len(docs))
		for path := range docs {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		if len(paths) > renameDocPathLimit {
			paths = paths[:renameDocPathLimit]
		}
		out["docs"] = map[string]any{"count": docCount, "file_count": len(docs), "paths": paths, "lines": docLines}
	}
	return out, true
}

const renameDocPathLimit = 10

// renameDocFile reports prose files whose mentions of the old name are left
// for the agent to decide on.
func renameDocFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".mdx", ".rst", ".txt", ".adoc":
		return true
	}
	return false
}

func renameLineKey(path string, line int) string {
	return path + ":" + strconv.Itoa(line)
}

// identifierHits counts occurrences of name that are a whole identifier, so
// NewDefaultLogger does not count as NewDefault.
func identifierHits(line, name []byte) int {
	hits := 0
	for offset := 0; ; {
		i := bytes.Index(line[offset:], name)
		if i < 0 {
			return hits
		}
		start := offset + i
		end := start + len(name)
		if (start == 0 || !identifierByte(line[start-1])) && (end == len(line) || !identifierByte(line[end])) {
			hits++
		}
		offset = end
	}
}

func identifierByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// goBuildConstrained reports a //go:build or // +build line before the package
// clause. gopls does not load such a file unless its tags are configured.
func goBuildConstrained(content []byte) bool {
	for _, line := range bytes.Split(content, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("package ")) {
			return false
		}
		if bytes.HasPrefix(trimmed, []byte("//go:build ")) || bytes.HasPrefix(trimmed, []byte("// +build ")) {
			return true
		}
	}
	return false
}

// SpellsIdentifier reports whether content spells name as a whole identifier.
func SpellsIdentifier(content []byte, name string) bool {
	return name != "" && identifierHits(content, []byte(name)) > 0
}
