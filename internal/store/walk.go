package store

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/enumerate1/cm/internal/domain"
)

type eventKind int

const (
	evYou eventKind = iota
	evClaude
	evThink
	evToolUse
	evToolResult
	evUsage
)

// event is one thing that happened in a session line. The transcript, the search entries and the
// strips are all built from the same events, so record handling lives in one place.
type event struct {
	kind    eventKind
	at      time.Time
	text    string          // evYou, evClaude, evThink
	id      string          // tool call id, on evToolUse and evToolResult
	tool    string          // evToolUse
	input   json.RawMessage // evToolUse
	content json.RawMessage // evToolResult
	isError bool            // evToolResult
	tokens  int64           // evUsage
}

// walk emits the events in one line, in order. Lines that aren't user or assistant records, or
// don't parse, emit nothing.
func walk(line []byte, emit func(event)) {
	if !mightMatter(line) {
		return
	}
	r, ok := parseRecord(line)
	if !ok || r.Message == nil {
		return
	}
	at := parseTime(r.Timestamp)
	bs, _ := blocks(r.Message.Content)
	switch r.Type {
	case "user":
		if text := userText(r); text != "" {
			emit(event{kind: evYou, at: at, text: text})
		}
		for _, b := range bs {
			if b.Type == "tool_result" {
				emit(event{kind: evToolResult, at: at, id: b.ToolUseID, content: b.Content, isError: b.IsError})
			}
		}
	case "assistant":
		if n := sumUsage(r.Message.Usage); n > 0 {
			emit(event{kind: evUsage, tokens: n})
		}
		for _, b := range bs {
			switch {
			case b.Type == "text" && strings.TrimSpace(b.Text) != "":
				emit(event{kind: evClaude, at: at, text: b.Text})
			case b.Type == "thinking" && strings.TrimSpace(b.Thinking) != "":
				emit(event{kind: evThink, at: at, text: b.Thinking})
			case b.Type == "tool_use":
				emit(event{kind: evToolUse, at: at, id: b.ID, tool: b.Name, input: b.Input})
			}
		}
	}
}

// stripBuilder grows a strip one event at a time. Its state lives in the strip itself (Pending holds
// tool calls still waiting for their result), so the index can stop at any line and carry on later.
type stripBuilder struct{ s *domain.Strip }

func (b stripBuilder) add(ev event) {
	s := b.s
	switch ev.kind {
	case evYou:
		s.Kinds = append(s.Kinds, domain.KindYou)
	case evClaude:
		s.Kinds = append(s.Kinds, domain.KindClaude)
	case evToolUse:
		if s.Pending == nil {
			s.Pending = map[string]int{}
		}
		s.Pending[ev.id] = len(s.Kinds)
		kind := domain.KindTool
		if editTools[ev.tool] {
			kind = domain.KindEdit
		}
		s.Kinds = append(s.Kinds, kind)
	case evToolResult:
		if i, ok := s.Pending[ev.id]; ok {
			if ev.isError {
				s.Kinds[i] = domain.KindError
			}
			delete(s.Pending, ev.id)
		}
	case evUsage:
		s.Tokens += ev.tokens
	}
}

// entry is the searchable text of an event, if it has any.
func (f *FS) entry(ev event) (domain.Entry, bool) {
	switch ev.kind {
	case evYou:
		return domain.Entry{Kind: domain.KindYou, Text: ev.text}, true
	case evClaude:
		return domain.Entry{Kind: domain.KindClaude, Text: ev.text}, true
	case evThink:
		return domain.Entry{Kind: domain.KindThink, Text: clip(ev.text, maxThinking)}, true
	case evToolUse:
		if editTools[ev.tool] {
			diff, _, _ := editDiff(ev.input)
			return domain.Entry{Kind: domain.KindEdit, Text: ev.tool + " " + toolArg(f.Home, ev.input) + "\n" + diff}, true
		}
		return domain.Entry{Kind: domain.KindTool, Text: ev.tool + " " + toolArg(f.Home, ev.input)}, true
	case evToolResult:
		if text := clip(resultText(ev.content), maxToolOutput); text != "" {
			return domain.Entry{Kind: domain.KindTool, Text: text}, true
		}
	}
	return domain.Entry{}, false
}
