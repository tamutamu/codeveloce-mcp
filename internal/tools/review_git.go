package tools

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

type reviewFiles struct {
	Staged    []string `json:"staged"`
	Unstaged  []string `json:"unstaged"`
	Untracked []string `json:"untracked"`
}

func reviewStatus(ctx context.Context, root string) (reviewFiles, []string, error) {
	var files reviewFiles
	var paths []string
	for _, part := range []struct {
		to   *[]string
		args []string
	}{
		{&files.Staged, []string{"diff", "--relative", "--cached", "--no-renames", "--name-only", "-z", "--", "."}},
		{&files.Unstaged, []string{"diff", "--relative", "--no-renames", "--name-only", "-z", "--", "."}},
		{&files.Untracked, []string{"ls-files", "--others", "--exclude-standard", "-z", "--", "."}},
	} {
		raw, err := exec.CommandContext(ctx, "git", append([]string{"-C", root}, part.args...)...).Output()
		if err != nil {
			return files, nil, core.NewError(core.InvalidArgument, "review_changes requires a Git working tree")
		}
		for _, item := range bytes.Split(raw, []byte{0}) {
			path := string(item)
			if strings.HasSuffix(path, ".go") && filepath.IsLocal(path) {
				*part.to = append(*part.to, path)
				paths = append(paths, path)
			}
		}
	}
	slices.Sort(paths)
	return files, slices.Compact(paths), nil
}

// Use an independent language server for HEAD. Never checkout, stage or stash
// the user's files, or load an older server command from the committed tree.
func (e *Engine) reviewBase(ctx context.Context) (*Engine, func(), error) {
	dir, err := os.MkdirTemp("", "codeveloce-review-*")
	if err != nil {
		return nil, nil, err
	}
	var base *Engine
	closeBase := func() {
		if base != nil {
			stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			base.Sessions.Shutdown(stop)
		}
		os.RemoveAll(dir)
	}
	err = copyReviewHead(ctx, e.WS.Root(), dir)
	if err != nil {
		closeBase()
		return nil, nil, err
	}
	ws, err := workspace.Open(dir)
	if err != nil {
		closeBase()
		return nil, nil, err
	}
	cfg := e.runtime
	cfg.Workspace = ws.Root()
	for _, server := range cfg.Servers["go"] {
		if server.Directory != "" && !filepath.IsLocal(server.Directory) {
			closeBase()
			return nil, nil, fmt.Errorf("Go server directory must be workspace-relative")
		}
	}
	base = New(ws, cfg)
	return base, closeBase, nil
}

func copyReviewHead(ctx context.Context, root, dir string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "archive", "--format=tar", "HEAD:./")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	err = extractReviewTree(stdout, dir)
	if err != nil {
		cancel()
	} else {
		_, err = io.Copy(io.Discard, stdout)
	}
	if waitErr := cmd.Wait(); err == nil {
		err = waitErr
	}
	return err
}

// Only copy regular files. Refuse links, traversal and oversized snapshots.
func extractReviewTree(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	var total int64
	for count := 0; ; count++ {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if count >= 50000 || !filepath.IsLocal(h.Name) {
			return fmt.Errorf("invalid or oversized HEAD tree")
		}
		if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			if strings.HasSuffix(h.Name, ".go") || strings.HasSuffix(h.Name, "go.mod") {
				return fmt.Errorf("unsupported link in Go source")
			}
			continue
		}
		total += h.Size
		if total > 256<<20 {
			return fmt.Errorf("HEAD exceeds 256 MiB")
		}
		path := filepath.Join(dir, h.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
}
