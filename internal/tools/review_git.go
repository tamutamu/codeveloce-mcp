package tools

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

type reviewFiles struct {
	Committed []string `json:"committed,omitempty"` // since Engine.Base
	Staged    []string `json:"staged"`
	Unstaged  []string `json:"unstaged"`
	Untracked []string `json:"untracked"`
}

// reviewStatus lists the staged, unstaged and untracked files that keep
// reports true, those committed since base unless it is empty, and all of them
// together, sorted.
func reviewStatus(ctx context.Context, root, base string, keep func(rel string) bool) (reviewFiles, []string, error) {
	var files reviewFiles
	var paths []string
	type part struct {
		to   *[]string
		args []string
	}
	parts := []part{
		{&files.Staged, []string{"diff", "--relative", "--cached", "--no-renames", "--name-only", "-z", "--", "."}},
		{&files.Unstaged, []string{"diff", "--relative", "--no-renames", "--name-only", "-z", "--", "."}},
		{&files.Untracked, []string{"ls-files", "--others", "--exclude-standard", "-z", "--", "."}},
	}
	if base != "" {
		if _, err := gitOutput(ctx, root, "rev-parse", "--verify", "--quiet", "--end-of-options", base+"^{commit}"); err != nil {
			return files, nil, core.NewError(core.InvalidArgument, "base "+base+" is not a commit in this checkout (a shallow clone may lack it)")
		}
		parts = append(parts, part{&files.Committed, []string{"diff", "--relative", "--no-renames", "--name-only", "-z", base, "HEAD", "--", "."}})
	}
	for _, part := range parts {
		raw, err := gitOutput(ctx, root, part.args...)
		if err != nil {
			return files, nil, core.NewError(core.InvalidArgument, "review_changes requires a Git working tree")
		}
		for _, item := range bytes.Split(raw, []byte{0}) {
			path := string(item)
			if path != "" && filepath.IsLocal(path) && keep(path) {
				*part.to = append(*part.to, path)
				paths = append(paths, path)
			}
		}
	}
	slices.Sort(paths)
	return files, slices.Compact(paths), nil
}

func gitOutput(ctx context.Context, root string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...).Output()
}
