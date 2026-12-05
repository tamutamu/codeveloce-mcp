package tools

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

const (
	renameLeftoverLimit    = 30
	renameLeftoverLineText = 160
)

// renameLeftovers lists source lines that still spell the old name after the
// language server's rename edits. A server only renames files it loaded: gopls
// skips Go files behind build tags it was not configured with, and the rename
// result gives no sign of them. Without this list the agent has to rerun a text
// search over the whole project after every rename. For Go, an unedited line in
// a file gopls loaded is another declaration sharing the name, so it is only
// counted: listing every same-named method call buries the skipped files.
func (e *Engine) renameLeftovers(ctx context.Context, p language.Profile, root, name string, files []fileEditPreview, extra map[string]int) (map[string]any, bool) {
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
	var lines []map[string]any
	count, others, scanned, size := 0, 0, 0, int64(0)
	complete := true
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			complete = false
			return filepath.SkipAll
		}
		if entry.IsDir() {
			if path != root && workspaceListExcludedDirs[entry.Name()] {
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
		loaded := p.SessionKey == "go" && !buildTag
		for i, line := range bytes.Split(content, []byte("\n")) {
			hits := identifierHits(line, needle)
			if hits == 0 {
				continue
			}
			lineNo := i + 1
			if hits <= renamed[renameLineKey(rel, lineNo)] {
				continue
			}
			if loaded {
				others++
				continue
			}
			count++
			if len(lines) >= renameLeftoverLimit {
				continue
			}
			text := strings.TrimSpace(string(line))
			if len(text) > renameLeftoverLineText {
				text = text[:renameLeftoverLineText]
			}
			entry := map[string]any{"path": rel, "line": lineNo, "text": text}
			if buildTag {
				entry["build_tag"] = true
			}
			lines = append(lines, entry)
		}
		return nil
	})
	out := map[string]any{"count": count, "lines": lines}
	if others > 0 {
		out["other_declarations"] = others
	}
	if count > len(lines) {
		out["omitted"] = count - len(lines)
	}
	if !complete {
		out["incomplete"] = true
	}
	return out, true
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
