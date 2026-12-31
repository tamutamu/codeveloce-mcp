package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

// The top of a change report answers what a person asks after an agent's
// turn: what was done, why, what is still open and where to look. The agent
// writes the first two; what follows from the code is checked here and shown
// apart from it, because an agent also writes "done" when a caller was missed.

// changeChecks is what the language servers found, or why they were not asked.
type changeChecks struct {
	Problem             string // not empty: nothing was checked
	Errors, Uses, Tests []changeFinding
	Incomplete          []string
}

type changeFinding struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// changeReviewTime bounds the check: the page is written without it rather
// than not at all.
const changeReviewTime = 50 * time.Second

// reviewReportedFiles runs review_changes and keeps what concerns the files of
// the report: other uncommitted work is not part of it. It compares with HEAD
// whatever the report's base is.
func reviewReportedFiles(ctx context.Context, e *tools.Engine, files []changeFile) changeChecks {
	ctx, cancel := context.WithTimeout(ctx, changeReviewTime)
	defer cancel()
	out, err := e.ReviewChanges(ctx, map[string]any{"limit": 200})
	if err != nil {
		return changeChecks{Problem: strings.SplitN(err.Error(), "\n", 2)[0]}
	}
	raw, err := json.Marshal(out["findings"])
	var findings []changeFinding
	if err != nil || json.Unmarshal(raw, &findings) != nil {
		return changeChecks{Problem: "the review could not be read"}
	}
	var checks changeChecks
	if meta, ok := out["meta"].(core.Meta); ok {
		checks.Incomplete = meta.Warnings
	}
	about := func(f changeFinding) bool {
		return slices.ContainsFunc(files, func(c changeFile) bool { return strings.Contains(f.Reason, "("+c.Path+":") })
	}
	for _, f := range findings {
		switch {
		case strings.HasSuffix(f.Kind, "_error"):
			checks.Errors = append(checks.Errors, f)
		case !about(f):
		case f.Kind == "test":
			checks.Tests = append(checks.Tests, f)
		default:
			checks.Uses = append(checks.Uses, f)
		}
	}
	// A line that no longer compiles is listed once, as an error.
	checks.Uses = slices.DeleteFunc(checks.Uses, func(u changeFinding) bool {
		return slices.ContainsFunc(checks.Errors, func(f changeFinding) bool { return f.Path == u.Path && f.Line == u.Line })
	})
	return checks
}

// keepErrorFiles takes the "name only" mark, which says a file can be skipped,
// from files with an error.
func (c changeChecks) keepErrorFiles(files []changeFile) {
	for i := range files {
		if slices.ContainsFunc(c.Errors, func(f changeFinding) bool { return f.Path == files[i].Path }) {
			files[i].RenameOnly = false
		}
	}
}

// summary tells the agent what the page shows, so that it can fix it first.
func (c changeChecks) summary() string {
	if c.Problem != "" {
		return "not checked: " + c.Problem
	}
	text := fmt.Sprintf("%d error(s), %d use(s) left unchanged, %d related test line(s)", len(c.Errors), len(c.Uses), len(c.Tests))
	if len(c.Incomplete) > 0 {
		text += "; incomplete: " + strings.Join(c.Incomplete, "; ")
	}
	return text
}

// renameGroup is one name replaced by another, the same way, on many lines.
type renameGroup struct {
	Before, After string
	Lines         int
	Files         []string
}

// renameGroupLines is how often a replacement must repeat before it is taken
// for a rename instead of an edit to read.
const renameGroupLines = 3

var identifier = regexp.MustCompile(`[\p{L}_$][\p{L}\p{N}_$]*`)

// Swapping one of these for another changes the meaning, not a name.
var notNames = map[string]bool{
	"true": true, "false": true, "True": true, "False": true, "nil": true, "null": true, "None": true, "undefined": true,
	"and": true, "or": true, "not": true, "is": true, "in": true, "if": true, "while": true, "for": true, "return": true,
	"break": true, "continue": true, "const": true, "let": true, "var": true, "public": true, "private": true, "protected": true,
	"async": true, "await": true, "yield": true, "any": true, "all": true, "min": true, "max": true,
}

// groupRenames finds the lines that differ from their old version only in one
// name, and marks the files that contain nothing else. It compares text: it
// does not claim that both names mean the same thing.
func groupRenames(files []changeFile) []renameGroup {
	type pair struct{ before, after string }
	index := map[pair]int{}
	var groups []renameGroup
	lines := make([][]pair, len(files)) // the pair of every changed line; zero: another edit
	for i, f := range files {
		for _, e := range f.Edits {
			if f.Status != "modified" || e[1]-e[0] != e[3]-e[2] {
				lines[i] = append(lines[i], pair{})
				continue
			}
			for k := range e[1] - e[0] {
				before, after, ok := renamedName(f.Before[e[0]+k], f.After[e[2]+k])
				if !ok {
					lines[i] = append(lines[i], pair{})
					continue
				}
				p := pair{before, after}
				lines[i] = append(lines[i], p)
				g, known := index[p]
				if !known {
					g = len(groups)
					index[p] = g
					groups = append(groups, renameGroup{Before: before, After: after})
				}
				groups[g].Lines++
				if !slices.Contains(groups[g].Files, f.Path) {
					groups[g].Files = append(groups[g].Files, f.Path)
				}
			}
		}
	}
	for i := range files {
		files[i].RenameOnly = len(lines[i]) > 0 && !slices.ContainsFunc(lines[i], func(p pair) bool {
			return p == pair{} || groups[index[p]].Lines < renameGroupLines
		})
	}
	groups = slices.DeleteFunc(groups, func(g renameGroup) bool { return g.Lines < renameGroupLines })
	slices.SortStableFunc(groups, func(a, b renameGroup) int { return b.Lines - a.Lines })
	return groups
}

// renamedName returns the one name that turns line a into line b.
func renamedName(a, b string) (before, after string, ok bool) {
	if identifier.ReplaceAllString(a, "\x00") != identifier.ReplaceAllString(b, "\x00") {
		return "", "", false
	}
	old, now := identifier.FindAllString(a, -1), identifier.FindAllString(b, -1)
	for i := range old {
		if old[i] == now[i] {
			continue
		}
		if notNames[old[i]] || notNames[now[i]] || before != "" && (old[i] != before || now[i] != after) {
			return "", "", false
		}
		before, after = old[i], now[i]
	}
	return before, after, before != ""
}

var kana = regexp.MustCompile(`[\p{Hiragana}\p{Katakana}]`)

// reportText is the page's headings: Japanese when the agent wrote Japanese,
// otherwise English.
func reportText(written string) map[string]string {
	column := 0
	if kana.MatchString(written) {
		column = 1
	}
	out := map[string]string{}
	for key, words := range reportWords {
		out[key] = words[column]
	}
	return out
}

var reportWords = map[string][2]string{
	"lang":        {"en", "ja"},
	"what":        {"What was done", "やったこと"},
	"why":         {"Why", "理由"},
	"byAgent":     {"Written by the AI", "AI が書いた説明"},
	"byTool":      {"Checked by codeveloce", "codeveloce が調べた結果"},
	"unchecked":   {"Not verified, according to the AI", "AI が「まだ確認していない」としたこと"},
	"nothing":     {"The AI named nothing.", "特に書かれていません。"},
	"look":        {"Where to look", "見てほしい場所"},
	"lookNone":    {"The AI marked no line. Start with these files.", "AI は場所を指定していません。次のファイルから見てください。"},
	"errors":      {"Errors", "エラー"},
	"uses":        {"May still need a change", "直し忘れかもしれない場所"},
	"usesHelp":    {"These lines use something that changed and were left as they are. That can be right.", "変わった部分を使っているのに、そのままになっている行です。直さなくてよい場合もあります。"},
	"tests":       {"Related tests (not run)", "関係するテスト（実行はしていません）"},
	"clean":       {"No errors and no line left behind were found.", "エラーも、直し忘れの候補も見つかりませんでした。"},
	"problem":     {"Nothing was checked", "調べられませんでした"},
	"incomplete":  {"The check is incomplete", "一部は調べられていません"},
	"against":     {"Compared with the last commit.", "最後のコミットと比べた結果です。"},
	"renames":     {"Only a name changed", "名前だけが変わった行"},
	"renamesHelp": {"You can skip these lines: nothing else on them changed.", "名前のほかは何も変わっていないので、読み飛ばせます。"},
	"lines":       {"lines", "行"},
	"files":       {"files", "ファイル"},
	"renameOnly":  {"name only", "名前だけ"},
	"code":        {"All changes", "変更の全体"},
	"more":        {"Show all", "すべて表示"},
	"uses1":       {"uses", "使っているもの:"},
	"before":      {"Before", "変更前"},
	"after":       {"After", "変更後"},
	"tree":        {"working tree", "今のファイル"},
	"notes":       {"Notes", "説明"},
	"added":       {"Added", "追加"},
	"deleted":     {"Deleted", "削除"},
	"modified":    {"Modified", "変更"},
	"full":        {"Show full file", "ファイル全体を表示"},
	"only":        {"Changes only", "変更した所だけ表示"},
	"same":        {"unchanged lines", "行は変更なし（表示する）"},
}
