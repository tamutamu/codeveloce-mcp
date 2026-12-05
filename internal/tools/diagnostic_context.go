package tools

import (
	"context"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// populateDiagnosticSources attaches current code to an LSP diagnostic's
// location. It never interprets error messages or invents resolution logic.
// When the language server provides no enclosing declaration (common for
// syntax errors), show the exact current line and flag the missing body.
func (e *Engine) populateDiagnosticSources(ctx context.Context, diagnostics []core.Diagnostic, view string, maxLines, sourceLimit int) error {
	if len(diagnostics) == 0 {
		return nil
	}
	places := make([]core.Location, len(diagnostics))
	for i, d := range diagnostics {
		places[i] = core.Location{Path: d.Path, Range: d.Range}
	}
	if view == "lines" {
		if err := e.populateLocationPreviews(places); err != nil {
			return err
		}
	} else {
		e.populateLocationSources(ctx, places, maxLines, sourceLimit)
		// A malformed or otherwise unscoped diagnostic may have no enclosing
		// declaration. Provide its actual line, not a made-up code scope.
		for i, loc := range places {
			if loc.SourceUnavailable == "" {
				continue
			}
			one := []core.Location{loc}
			if err := e.populateLocationPreviews(one); err == nil {
				places[i].Preview = one[0].Preview
			}
		}
	}
	for i, loc := range places {
		diagnostics[i].Preview = loc.Preview
		diagnostics[i].SourceCode = loc.Source
		diagnostics[i].SourceRange = loc.SourceRange
		diagnostics[i].SourceTruncated = loc.SourceTruncated
		diagnostics[i].SourceUnavailable = loc.SourceUnavailable
		diagnostics[i].SourceOmitted = loc.SourceOmitted
		diagnostics[i].SourceReused = loc.SourceReused
	}
	return nil
}
