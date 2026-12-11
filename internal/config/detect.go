package config

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

var discoverySkipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".local": true, ".scratch": true, ".claude": true, ".codex": true, ".agents": true,
	".venv": true, "venv": true, "node_modules": true, "target": true,
	"dist": true, "build": true, ".next": true, ".turbo": true,
	".cache": true, "coverage": true, "__pycache__": true,
}

// DetectWorkspace locates project roots without writing files or following symlinks.
// Asset-only HTML/CSS directories share their nearest project server instead of
// spawning one server per component folder. The same rules serve onboard and startup.
func DetectWorkspace(root string) map[string][]string {
	projects := map[string]map[string]bool{}
	assets := map[string]bool{}
	add := func(dir, profile string) {
		if projects[dir] == nil {
			projects[dir] = map[string]bool{}
		}
		projects[dir][profile] = true
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && discoverySkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return nil
		}
		switch d.Name() {
		case "pyproject.toml", "requirements.txt", "Pipfile", "setup.py", "setup.cfg", "uv.lock", "poetry.lock":
			add(dir, "python")
		case "package.json", "tsconfig.json", "jsconfig.json":
			add(dir, "typescript-javascript")
		case "go.mod":
			add(dir, "go")
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".html", ".htm":
			assets["html\x00"+dir] = true
		case ".css":
			assets["css\x00"+dir] = true
		case ".py":
			// Scripts and small tools often have no pyproject.toml or
			// requirements.txt; without this their files were not checked
			// and the tools answered "not a configured language".
			assets["python\x00"+dir] = true
		}
		return nil
	})
	// Shallow directories first, so a .py file at the root claims the root
	// before one in a nested package is placed (map order made this vary).
	keys := make([]string, 0, len(assets))
	for key := range assets {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) < len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, key := range keys {
		pair := strings.SplitN(key, "\x00", 2)
		profile, dir := pair[0], pair[1]
		if profile == "python" && coveredBy(projects, dir, "python") {
			continue
		}
		nearest := "."
		for candidate := range projects {
			if candidate == "." || dir == candidate || strings.HasPrefix(dir, candidate+string(filepath.Separator)) {
				if candidate != "." && len(candidate) > len(nearest) {
					nearest = candidate
				}
			}
		}
		add(nearest, profile)
	}
	result := make(map[string][]string, len(projects))
	for dir, profiles := range projects {
		for profile := range profiles {
			result[dir] = append(result[dir], profile)
		}
		sort.Strings(result[dir])
	}
	return result
}

// coveredBy reports whether dir is inside a project root that already has profile.
func coveredBy(projects map[string]map[string]bool, dir, profile string) bool {
	for candidate, profiles := range projects {
		if !profiles[profile] {
			continue
		}
		if candidate == "." || dir == candidate || strings.HasPrefix(dir, candidate+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
