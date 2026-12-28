package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/tools"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// review is the answer of tools.Engine.ReviewChanges as the command prints it.
type review struct {
	Base     string       `json:"-"`
	Total    int          `json:"total"`
	Findings []reviewItem `json:"findings"`
	Warnings []string     `json:"-"`
}

type reviewItem struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Reason string `json:"reason"`
}

// declaration splits "Name (file.go:3)", which "HEAD " precedes when the
// change removed or renamed the declaration.
func (i reviewItem) declaration() (name, at string, removed bool) {
	text, removed := strings.CutPrefix(i.Reason, "HEAD ")
	if cut := strings.LastIndex(text, " ("); cut >= 0 {
		return text[:cut], strings.TrimSuffix(text[cut+2:], ")"), removed
	}
	return text, "", removed
}

func (r review) count(kinds ...string) (n int) {
	for _, f := range r.Findings {
		for _, k := range kinds {
			if f.Kind == k {
				n++
			}
		}
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// markdown lists the findings by the declaration that changed, the question a
// reviewer has to answer once for all of its uses.
func (r review) markdown() string {
	var b strings.Builder
	errors, places := r.count("new_error"), r.count("use", "implementation")
	switch {
	case errors+places > 0:
		fmt.Fprintf(&b, "### codeveloce review: %s, %s to check\n", plural(errors, "new error", "new errors"), plural(places, "unchanged place", "unchanged places"))
	case len(r.Warnings) > 0:
		b.WriteString("### codeveloce review: incomplete, nothing found so far\n")
	case r.count("current_error", "unconfigured_error") > 0:
		b.WriteString("### codeveloce review: nothing unchanged to check, see below\n")
	default:
		b.WriteString("### codeveloce review: nothing left to check\n")
	}
	for _, group := range []struct{ kind, title string }{{"new_error", "New errors"}, {"current_error", "Errors in changed files that already had some"}, {"unconfigured_error", "In files no tsconfig includes (checked with default settings, may not be real)"}} {
		if r.count(group.kind) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n**%s**\n", group.title)
		for _, f := range r.Findings {
			if f.Kind == group.kind {
				fmt.Fprintf(&b, "- %s:%d %s\n", f.Path, f.Line, strings.ReplaceAll(f.Reason, "\n", " "))
			}
		}
	}
	var order []string
	groups := map[string][]reviewItem{}
	for _, f := range r.Findings {
		if f.Kind != "use" && f.Kind != "implementation" && f.Kind != "test" {
			continue
		}
		if groups[f.Reason] == nil {
			order = append(order, f.Reason)
		}
		groups[f.Reason] = append(groups[f.Reason], f)
	}
	for _, reason := range order {
		name, at, removed := groups[reason][0].declaration()
		if removed {
			fmt.Fprintf(&b, "\n**`%s`** was removed or renamed (%s). Still used at:\n", name, at)
		} else {
			fmt.Fprintf(&b, "\n**`%s`** changed (%s). Not changed with it:\n", name, at)
		}
		for _, kind := range []string{"use", "implementation", "test"} {
			if rows := placesByFile(groups[reason], kind); kind == "test" && len(rows) > 0 {
				fmt.Fprintf(&b, "- tests: %s\n", strings.Join(rows, "; "))
			} else {
				for _, row := range rows {
					if kind == "implementation" {
						row += " (implementation)"
					}
					fmt.Fprintf(&b, "- %s\n", row)
				}
			}
		}
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\n**Incomplete**\n")
		for _, w := range r.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	fmt.Fprintf(&b, "\nCompared with %s.", r.Base)
	if places > 0 {
		b.WriteString(" These places still compile or are listed as errors; whether they are still correct is for you to decide.")
	}
	b.WriteString(" No tests were run.\n")
	return b.String()
}

// placesByFile renders the findings of one kind as "file:3, 9", in order.
func placesByFile(items []reviewItem, kind string) []string {
	var rows []string
	last := ""
	for _, f := range items {
		switch {
		case f.Kind != kind:
		case f.Path == last:
			rows[len(rows)-1] += fmt.Sprintf(", %d", f.Line)
		default:
			rows = append(rows, fmt.Sprintf("%s:%d", f.Path, f.Line))
			last = f.Path
		}
	}
	return rows
}

// GitHub shows at most this many annotations of a kind per step.
const maxAnnotations = 10

var (
	escapeMessage  = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	escapeProperty = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

// annotations renders new errors and unchanged uses as GitHub workflow
// commands. Tests are left to the summary: CI runs them.
func (r review) annotations() string {
	var b strings.Builder
	shown := map[string]int{}
	for _, f := range r.Findings {
		name, at, removed := f.declaration()
		var level, title, message string
		switch {
		case f.Kind == "new_error":
			level, title, message = "error", "New error", f.Reason
		case f.Kind != "use" && f.Kind != "implementation":
			continue
		case removed:
			level, title, message = "warning", "Still uses "+name, fmt.Sprintf("This change removes or renames %s (%s), which is still used here.", name, at)
		default:
			level, title, message = "warning", "Not changed with "+name, fmt.Sprintf("This change edits %s (%s) but not this %s. Is it still correct?", name, at, f.Kind)
		}
		if shown[level]++; shown[level] > maxAnnotations {
			continue
		}
		fmt.Fprintf(&b, "::%s file=%s,line=%d,col=%d,title=%s::%s\n", level, escapeProperty.Replace(f.Path), f.Line, f.Column, escapeProperty.Replace(title), escapeMessage.Replace(message))
	}
	return b.String()
}

// runReview checks the commits since --base, for continuous integration: a
// pull request's checkout has nothing uncommitted for review_changes to see.
func runReview(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("review", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("workspace", ".", "workspace root")
	base := flags.String("base", "HEAD", "branch or commit the change started from")
	format := flags.String("format", "markdown", "markdown, or github for annotations plus a step summary")
	limit := flags.Int("limit", 100, "maximum findings")
	timeout := flags.Duration("request-timeout", 2*time.Minute, "language server request timeout")
	autoInstall := flags.Bool("auto-install-lsp", false, "allow downloading pinned language servers that are not installed")
	failOnError := flags.Bool("fail-on-error", false, "exit with an error when the change adds a type error")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("review: %w", err)
	}
	if flags.NArg() != 0 || *format != "markdown" && *format != "github" {
		return fmt.Errorf("usage: codeveloce-mcp review [--base REF] [--format markdown|github] [--limit N] [--auto-install-lsp] [--fail-on-error]")
	}
	ws, err := workspace.Open(*root)
	if err != nil {
		return err
	}
	engine, err := newEngine(ws, serverOptions{timeout: *timeout, wait: 2 * time.Second, max: 500, autoInstallLSP: *autoInstall})
	if err != nil {
		return err
	}
	defer shutdownEngine(engine)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine.Base = forkPoint(ctx, ws.Root(), *base)
	ctx, finish := tools.WithWarmReport(ctx)
	answer, err := engine.ReviewChanges(ctx, map[string]any{"limit": *limit})
	if err != nil {
		return fmt.Errorf("review: %w", err)
	}
	finish(answer)
	report, err := decodeReview(answer)
	if err != nil {
		return err
	}
	report.Base = shortBase(*base, engine.Base)
	text := report.markdown()
	if *format == "github" {
		if _, err := io.WriteString(out, report.annotations()); err != nil {
			return err
		}
		if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
			if err := appendFile(path, text); err != nil {
				return err
			}
			text = ""
		}
	}
	if _, err := io.WriteString(out, text); err != nil {
		return err
	}
	if n := report.count("new_error"); *failOnError && n > 0 {
		return fmt.Errorf("review: the change adds %s", plural(n, "new error", "new errors"))
	}
	return nil
}

func decodeReview(answer map[string]any) (review, error) {
	var decoded struct {
		review
		Meta struct {
			Warnings []string `json:"warnings"`
		} `json:"meta"`
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return review{}, err
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return review{}, err
	}
	decoded.review.Warnings = decoded.Meta.Warnings
	return decoded.review, nil
}

// forkPoint is where the current commit left base, so that commits added to
// base since are not taken for the change. Without that history (a shallow
// clone) base itself is compared; ReviewChanges refuses an unknown one.
func forkPoint(ctx context.Context, root, base string) string {
	if strings.HasPrefix(base, "-") {
		return base
	}
	out, err := exec.CommandContext(ctx, "git", "-C", root, "merge-base", base, "HEAD").Output()
	if commit := strings.TrimSpace(string(out)); err == nil && commit != "" {
		return commit
	}
	return base
}

func shortBase(asked, commit string) string {
	if commit == asked || len(commit) < 10 {
		return asked
	}
	return fmt.Sprintf("%s (%s)", asked, commit[:10])
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
