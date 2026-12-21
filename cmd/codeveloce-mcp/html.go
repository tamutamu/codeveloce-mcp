package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

type htmlReport struct {
	Tool, Target, Raw, Status string
	Warnings                  []string
	Sections                  []htmlSection
	Arguments                 []string
}

type htmlSection struct {
	Title   string
	Rows    []htmlRow
	Callers bool
}

type htmlRow struct {
	Name, Path, Kind, Preview, Declaration, Source, Message, Reason string
	SymbolName                                                      string `json:"symbol_name"`
	Line                                                            int
	EndLine                                                         int `json:"end_line"`
	Range                                                           core.Range
	FromRanges                                                      []core.Range `json:"from_ranges"`
	SourceCode                                                      string       `json:"source_code"`
	Depth                                                           int
	Members, Context                                                []string
	SourceTruncated                                                 bool `json:"source_truncated"`
}

func (r htmlRow) Location() string {
	line := r.Line
	if line == 0 {
		line = r.Range.Start.Line
	}
	if line > 0 {
		if r.EndLine > line {
			return fmt.Sprintf("%s:%d–%d", r.Path, line, r.EndLine)
		}
		return fmt.Sprintf("%s:%d", r.Path, line)
	}
	return r.Path
}

func renderHTML(w io.Writer, tool string, arguments map[string]any, result *mcp.CallToolResult) error {
	report := htmlReport{Tool: tool}
	for key, value := range arguments {
		report.Arguments = append(report.Arguments, fmt.Sprintf("%s=%v", key, value))
	}
	sort.Strings(report.Arguments)
	for _, key := range []string{"symbol_path", "name", "query", "symbol_id", "path"} {
		if value, ok := arguments[key].(string); ok && value != "" {
			report.Target = value
			break
		}
	}
	var data map[string]json.RawMessage
	if result.StructuredContent != nil {
		raw, err := json.MarshalIndent(result.StructuredContent, "", "  ")
		if err != nil {
			return err
		}
		report.Raw = string(raw)
		// Older servers may return a different shape. Keep their complete
		// response available even if it cannot be rendered as a list.
		_ = json.Unmarshal(raw, &data)
	} else {
		var parts []string
		for _, content := range result.Content {
			if tc, ok := content.(*mcp.TextContent); ok {
				parts = append(parts, tc.Text)
			}
		}
		report.Raw = strings.Join(parts, "\n")
		_ = json.Unmarshal([]byte(report.Raw), &data)
	}
	var meta core.Meta
	switch {
	case result.IsError:
		report.Status = "Tool error"
	case json.Unmarshal(data["meta"], &meta) == nil:
		report.Status = "Complete"
		if !meta.Complete || meta.Truncated || meta.SourceTruncated {
			report.Status = "Incomplete / truncated"
		}
		report.Warnings = meta.Warnings
	default:
		report.Status = "Result"
	}
	for _, section := range []struct{ Key, Title string }{
		{"calls", "Incoming calls"}, {"locations", "Locations"},
		{"outline", "File outline"}, {"symbols", "Symbols"},
		{"diagnostics", "Diagnostics"}, {"findings", "Review findings"},
		{"chain", "Definition chain"},
	} {
		raw, ok := data[section.Key]
		if !ok {
			continue
		}
		var rows []htmlRow
		if json.Unmarshal(raw, &rows) != nil {
			continue
		}
		var path string
		_ = json.Unmarshal(data["path"], &path)
		for i := range rows {
			if rows[i].Path == "" {
				rows[i].Path = path
			}
		}
		report.Sections = append(report.Sections, htmlSection{Title: section.Title, Rows: rows, Callers: section.Key == "calls" && tool == "get_incoming_calls"})
	}
	return reportTemplate.Execute(w, report)
}

var reportTemplate = template.Must(template.New("report").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Tool}} · codeveloce</title>
<style>
:root{color-scheme:light dark;--bg:#f4f6fa;--card:#fff;--text:#172238;--muted:#53647b;--line:#d8e0eb;--accent:#1d5e91;--code:#eaf0f7}
@media(prefers-color-scheme:dark){:root{--bg:#101722;--card:#192534;--text:#e3ebf6;--muted:#a9b8cc;--line:#35465d;--accent:#8ec9ff;--code:#111a28}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text);font:15px/1.6 system-ui,sans-serif}
main{max-width:1120px;margin:auto;padding:clamp(20px,5vw,64px)}
header{border-bottom:1px solid var(--line);padding-bottom:24px;margin-bottom:24px}
.brand{font-weight:750;color:var(--accent);letter-spacing:.04em}
h1{font-size:clamp(24px,4vw,40px);line-height:1.2;overflow-wrap:anywhere;margin:12px 0}
h2{font-size:20px;margin:24px 0 12px}
.status{display:inline-block;border:1px solid var(--line);border-radius:6px;padding:3px 10px;font-weight:600}
.warning{border-left:4px solid #c48a26;padding:8px 14px;background:var(--card)}
.args,.location,.count{color:var(--muted);overflow-wrap:anywhere}
code,pre{font:13px/1.6 ui-monospace,SFMono-Regular,Consolas,monospace}
pre{white-space:pre-wrap;overflow-wrap:anywhere;background:var(--code);padding:12px;border-radius:6px;margin:8px 0}
input{width:100%;padding:12px;border:1px solid var(--line);border-radius:8px;background:var(--card);color:var(--text);font:inherit}
.target{border:2px solid var(--accent);background:var(--card);padding:14px;border-radius:8px;text-align:center;color:var(--accent);overflow-wrap:anywhere}
.edge{color:var(--accent);padding:4px}
.row{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:14px 18px;margin:8px 0;overflow-wrap:anywhere}
.row strong{font-size:16px}.kind{color:var(--accent);font-size:13px;margin-right:8px}
details{margin-top:12px}summary{cursor:pointer;font-weight:600}
[hidden]{display:none!important}
</style>
</head>
<body><main>
<header><div class="brand">codeveloce</div><h1>{{.Tool}}</h1>
<span class="status">{{.Status}}</span>
<p class="args">{{range .Arguments}}<code>{{.}}</code> &nbsp;{{end}}</p>
{{range .Warnings}}<p class="warning">{{.}}</p>{{end}}
</header>
{{if .Sections}}
<label for="filter">Filter by symbol, file or source</label>
<input id="filter" type="search" placeholder="Search results" autocomplete="off">
{{end}}
{{range .Sections}}
<section>
<h2>{{.Title}} <span class="count">({{len .Rows}})</span></h2>
{{if .Callers}}<div class="target">Target · <strong>{{$.Target}}</strong></div>{{end}}
{{$callers := .Callers}}
{{range .Rows}}
<article class="row" data-result style="margin-inline-start:calc(min({{.Depth}}, 8) * 1rem)">
<div>{{if .Kind}}<span class="kind">{{.Kind}}</span>{{end}}<strong>{{if .Name}}{{.Name}}{{else if .SymbolName}}{{.SymbolName}}{{else}}{{.Location}}{{end}}</strong></div>
{{if or .Name .SymbolName}}<div class="location">{{.Location}}</div>{{end}}
{{if $callers}}<div class="edge">Calls → <strong>{{$.Target}}</strong></div>{{end}}
{{if .FromRanges}}<div class="location">Call sites: {{range .FromRanges}}<code>{{.Start.Line}}:{{.Start.Column}}</code> &nbsp;{{end}}</div>{{end}}
{{if .Declaration}}<pre>{{.Declaration}}</pre>{{end}}
{{if .Preview}}<pre>{{.Preview}}</pre>{{end}}
{{if .Message}}<p>{{.Message}}</p>{{end}}
{{if .Reason}}<p>{{.Reason}}</p>{{end}}
{{if .Members}}<details><summary>Members</summary><pre>{{range .Members}}{{.}}
{{end}}</pre></details>{{end}}
{{if .Context}}<details><summary>Context</summary><pre>{{range .Context}}{{.}}
{{end}}</pre></details>{{end}}
{{if or .Source .SourceCode}}<details><summary>Source{{if .SourceTruncated}} (truncated){{end}}</summary><pre>{{.Source}}{{.SourceCode}}</pre></details>{{end}}
</article>
{{else}}<p>No results returned.</p>{{end}}
</section>
{{end}}
<details {{if not .Sections}}open{{end}}><summary>Full tool response</summary><pre>{{.Raw}}</pre></details>
</main>
<script>
const filter = document.getElementById("filter");
if (filter) {
  filter.addEventListener("input", () => {
    const query = filter.value.toLowerCase();
    for (const row of document.querySelectorAll("[data-result]")) {
      row.hidden = !row.textContent.toLowerCase().includes(query);
    }
  });
}
</script>
</body></html>
`))
