package store

import (
	"bytes"
	"encoding/json"
	"github.com/enumerate1/cm/internal/paths"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The session format is undocumented and changes between Claude Code versions. Every field here is
// optional, unknown record types are skipped, and a line that doesn't parse is ignored.
type record struct {
	Type        string   `json:"type"`
	IsMeta      bool     `json:"isMeta"`
	Timestamp   string   `json:"timestamp"`
	Cwd         string   `json:"cwd"`
	GitBranch   string   `json:"gitBranch"`
	Version     string   `json:"version"`
	AITitle     string   `json:"aiTitle"`
	CustomTitle string   `json:"customTitle"`
	Message     *message `json:"message"`
}

type message struct {
	Content json.RawMessage `json:"content"`
	Usage   *usage          `json:"usage"`
}

type usage struct {
	Input       int64 `json:"input_tokens"`
	Output      int64 `json:"output_tokens"`
	CacheRead   int64 `json:"cache_read_input_tokens"`
	CacheCreate int64 `json:"cache_creation_input_tokens"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

const (
	maxToolOutput = 4000
	maxThinking   = 2000
	maxArg        = 200
)

var (
	sessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// Text Claude Code puts into user records that the user didn't type.
	injected = regexp.MustCompile(`^\s*(Base directory for this skill|Caveat: |This session is being continued|\[Request interrupted)`)
	// Cheap filter so strips skip snapshots, attachments and other records without decoding them.
	userOrAssistant = [][]byte{[]byte(`"type":"user"`), []byte(`"type":"assistant"`)}
	editTools       = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}
)

func parseRecord(line []byte) (record, bool) {
	var r record
	if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &r) != nil {
		return r, false
	}
	return r, true
}

func mightMatter(line []byte) bool {
	for _, p := range userOrAssistant {
		if bytes.Contains(line, p) {
			return true
		}
	}
	return false
}

func blocks(raw json.RawMessage) ([]block, string) {
	if len(raw) == 0 {
		return nil, ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s) // a malformed string leaves s empty, which reads as no content
		return nil, s
	}
	var bs []block
	_ = json.Unmarshal(raw, &bs) // same: unknown shapes read as no blocks
	return bs, ""
}

// userText is what the user typed in a user record, or "" for tool results and injected text.
func userText(r record) string {
	if r.Type != "user" || r.IsMeta || r.Message == nil {
		return ""
	}
	bs, s := blocks(r.Message.Content)
	if s == "" {
		for _, b := range bs {
			if b.Type == "text" {
				s = b.Text
				break
			}
		}
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "<") || injected.MatchString(s) {
		return ""
	}
	return s
}

func resultText(raw json.RawMessage) string {
	bs, s := blocks(raw)
	if s != "" {
		return s
	}
	parts := make([]string, 0, len(bs))
	for _, b := range bs {
		if b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// toolArg is the one-line summary shown next to a tool call.
func toolArg(home string, raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	for _, key := range []string{"command", "file_path", "pattern", "url", "query", "skill", "description", "prompt"} {
		if v, ok := in[key].(string); ok && v != "" {
			line, _, _ := strings.Cut(v, "\n")
			if key == "file_path" {
				line = paths.Tilde(home, line)
			}
			if key == "pattern" {
				if p, ok := in["path"].(string); ok {
					line += "  " + paths.Tilde(home, p)
				}
			}
			return clip(line, maxArg)
		}
	}
	return clip(string(raw), maxArg)
}

// editDiff turns an edit tool's input into -/+ lines and their counts.
func editDiff(raw json.RawMessage) (diff string, added, removed int) {
	var in struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
		Edits     []struct {
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", 0, 0
	}
	type pair struct{ old, new string }
	pairs := []pair{{in.OldString, in.NewString + in.Content}}
	if len(in.Edits) > 0 {
		pairs = pairs[:0]
		for _, e := range in.Edits {
			pairs = append(pairs, pair{e.OldString, e.NewString})
		}
	}
	var b strings.Builder
	write := func(sign byte, text string) (n int) {
		for l := range strings.SplitSeq(text, "\n") {
			if l != "" {
				b.WriteByte(sign)
				b.WriteString(l)
				b.WriteByte('\n')
				n++
			}
		}
		return n
	}
	for _, p := range pairs {
		removed += write('-', p.old)
	}
	for _, p := range pairs {
		added += write('+', p.new)
	}
	return clip(strings.TrimRight(b.String(), "\n"), maxToolOutput), added, removed
}

// projectName is the basename of the session's working directory, or the folder name Claude Code
// stored it under when no record carries a cwd.
func projectName(cwd, dir string) string {
	if cwd != "" {
		return filepath.Base(cwd)
	}
	return dir
}

func sumUsage(u *usage) int64 {
	if u == nil {
		return 0
	}
	return u.Input + u.Output + u.CacheRead + u.CacheCreate
}
