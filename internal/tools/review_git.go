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
	Staged    []string `json:"staged"`
	Unstaged  []string `json:"unstaged"`
	Untracked []string `json:"untracked"`
}

// reviewStatus lists the staged, unstaged and untracked files that keep
// reports true, and all of them together, sorted.
func reviewStatus(ctx context.Context, root string, keep func(rel string) bool) (reviewFiles, []string, error) {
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
