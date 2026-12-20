package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

// Facts belong to a client connection, never the shared language server.
// Retain query arguments, coordinates and digests, not source text.
const historyLimit = 4

type fact struct {
	def    definition
	args   map[string]any
	key    string
	answer map[string][32]byte
}

type history struct {
	mu     sync.Mutex
	recent []*fact // newest first; entries are immutable
}

type histories struct {
	sessions sync.Map // *mcp.ServerSession -> *history
}

func (h *histories) observe(ctx context.Context, session *mcp.ServerSession, engine *tools.Engine, def definition, in, out map[string]any) {
	switch def.name {
	case "check_errors":
		if v, ok := h.sessions.Load(session); ok && in["refresh_context"] != false {
			if notes := v.(*history).refresh(ctx, engine); len(notes) > 0 {
				out["context_updates"] = notes
			}
		}
		return
	case "find_references", "find_implementations", "get_definition", "get_incoming_calls", "describe_symbol", "follow_definition":
	default:
		return
	}
	// Only remember the public scalar arguments. Internal symbol IDs are ephemeral.
	args := map[string]any{}
	for k := range def.schema["properties"].(map[string]any) {
		if v, ok := in[k]; ok {
			args[k] = v
		}
	}
	if args["path"] == nil || (args["name"] == nil && args["symbol_path"] == nil) {
		return
	}
	key, _ := json.Marshal(args)
	if len(key) > 4096 {
		return
	}
	f := &fact{def: def, args: args, key: def.name + " " + string(key), answer: answerDigest(def.name, out)}
	v, loaded := h.sessions.LoadOrStore(session, &history{})
	if !loaded {
		go func() { session.Wait(); h.sessions.Delete(session) }()
	}
	v.(*history).remember(f)
}

func (h *history) remember(f *fact) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recent = slices.DeleteFunc(h.recent, func(prev *fact) bool { return prev.key == f.key })
	if f.answer != nil {
		h.recent = append([]*fact{f}, h.recent[:min(len(h.recent), historyLimit-1)]...)
	}
}

// Reading a file's mtime would miss new callers in other files. Compare
// resolved answers, ignoring transient symbol IDs and relation ordering.
func answerDigest(name string, out map[string]any) map[string][32]byte {
	meta, ok := out["meta"].(core.Meta)
	if !ok || !meta.Complete || meta.Truncated || meta.SourceTruncated || out["body_truncated"] == true {
		return nil
	}
	answer := map[string][32]byte{}
	switch name {
	case "find_references", "find_implementations", "get_definition":
		locs, ok := out["locations"].([]core.Location)
		if !ok || out["calls_on_line"] != nil {
			return nil
		}
		for _, loc := range locs {
			pos := loc.Range.Start
			key := fmt.Sprintf("%s:%d:%d", loc.Path, pos.Line, pos.Column)
			answer[key] = sha256.Sum256([]byte(strings.TrimSpace(loc.Preview)))
		}
	case "get_incoming_calls":
		calls, ok := out["calls"].([]any)
		if !ok {
			return nil
		}
		for _, raw := range calls {
			call, _ := raw.(map[string]any)
			sites, _ := call["from_ranges"].([]core.Range)
			if len(sites) == 0 || call["path"] == nil {
				return nil
			}
			for _, site := range sites {
				key := fmt.Sprintf("%s:%d:%d", call["path"], site.Start.Line, site.Start.Column)
				answer[key] = sha256.Sum256(fmt.Append(nil, call["name"]))
			}
		}
	case "follow_definition", "describe_symbol":
		text, ok := renderAssist(name, out)
		if !ok {
			return nil
		}
		answer[""] = sha256.Sum256([]byte(text))
	default:
		return nil
	}
	return answer
}

func (h *history) refresh(ctx context.Context, engine *tools.Engine) []string {
	h.mu.Lock()
	recent := slices.Clone(h.recent)
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var notes []string
	for i, prev := range recent {
		if ctx.Err() != nil {
			notes = append(notes, fmt.Sprintf("Context unverified: time budget exhausted (%d queries left).", len(recent)-i))
			break
		}
		args := maps.Clone(prev.args)
		args[tools.AnswerOnly] = true
		out, err := prev.def.call(ctx, engine, args)
		var failure *core.AppError
		if errors.As(err, &failure) && (failure.Code == core.SymbolNotFound || failure.Code == core.InvalidPath) {
			// A rename can invalidate several original queries at once.
			// Retire those targets without claiming their uses disappeared.
			h.mu.Lock()
			if idx := slices.Index(h.recent, prev); idx >= 0 {
				h.recent = slices.Delete(h.recent, idx, idx+1)
				notes = append(notes, "Context unverified: "+prev.key+" no longer resolves. Check the current name and path.")
			}
			h.mu.Unlock()
			continue
		}
		var next map[string][32]byte
		if err == nil && ctx.Err() == nil {
			next = answerDigest(prev.def.name, out)
		}
		if note := h.update(prev, next); note != "" {
			// A changed line is useful immediately. Never retain its text.
			if next != nil {
				locs, _ := out["locations"].([]core.Location)
				for _, loc := range locs {
					pos := loc.Range.Start
					key := fmt.Sprintf("%s:%d:%d", loc.Path, pos.Line, pos.Column)
					if old, exists := prev.answer[key]; (!exists || old != next[key]) && loc.Preview != "" {
						note += fmt.Sprintf("\n  %s %s", key, strings.TrimSpace(loc.Preview))
						break
					}
				}
			}
			notes = append(notes, note)
		}
	}
	return notes
}

func (h *history) update(prev *fact, next map[string][32]byte) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A concurrent query may already have replaced this observation.
	i := slices.Index(h.recent, prev)
	if i < 0 {
		return ""
	}
	if next == nil {
		return "Context unverified: " + prev.key + " (unavailable or partial)."
	}
	if maps.Equal(prev.answer, next) {
		return ""
	}
	current := *prev
	current.answer = next
	h.recent[i] = &current
	var changes []string
	for k, digest := range next {
		if old, exists := prev.answer[k]; !exists {
			changes = append(changes, "+"+k)
		} else if old != digest && k != "" {
			changes = append(changes, "~"+k)
		}
	}
	for k := range prev.answer {
		if _, exists := next[k]; !exists {
			changes = append(changes, "-"+k)
		}
	}
	slices.Sort(changes)
	if n := len(changes); n > 5 {
		changes = append(changes[:5], fmt.Sprintf("(%d more)", n-5))
	}
	if len(changes) == 0 {
		return "Context changed: recheck " + prev.key
	}
	return "Context changed: " + prev.key + " " + strings.Join(changes, " ")
}
