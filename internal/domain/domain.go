// Package domain holds the types every other package shares. It does no I/O.
package domain

import (
	"sort"
	"time"
)

// Kind is what one turn of a session was.
type Kind byte

const (
	KindYou    Kind = 'u' // a prompt you typed
	KindClaude Kind = 'a' // Claude's text reply
	KindTool   Kind = 't' // a tool call
	KindEdit   Kind = 'e' // a tool call that changed a file
	KindError  Kind = 'x' // a tool call that came back as an error
	KindThink  Kind = 'h' // Claude's thinking; shown in the transcript, not in strips
)

// Session is one top-level transcript file under ~/.claude/projects.
type Session struct {
	ID        string
	Title     string
	Project   string // basename of the working directory the session ran in
	Cwd       string
	Branch    string
	Version   string // Claude Code version that last wrote the file
	Started   time.Time
	Updated   time.Time
	SizeBytes int64
	Path      string
}

// Strip is the per-turn shape of a session. Pending maps tool calls still waiting for their result
// to their turn, so a strip can be continued from the next byte when the file grows.
type Strip struct {
	Kinds   []Kind
	Tokens  int64
	Pending map[string]int
}

// Turn is one line of a transcript as the reader shows it.
type Turn struct {
	Kind Kind
	Time time.Time
	Text string // prompt, reply or thinking text

	// Tool calls only.
	Tool   string
	Arg    string
	Status string
	Output string
	Added  int
	Remove int
}

// Entry is one piece of searchable text: a prompt, a reply, thinking, a tool call or its output.
type Entry struct {
	Kind Kind
	Text string
}

// Project groups sessions by working directory.
type Project struct {
	Name      string
	Sessions  int
	SizeBytes int64
}

// Projects groups sessions by project, biggest first.
func Projects(sessions []Session) []Project {
	byName := map[string]*Project{}
	var order []string
	for _, s := range sessions {
		p, ok := byName[s.Project]
		if !ok {
			p = &Project{Name: s.Project}
			byName[s.Project] = p
			order = append(order, s.Project)
		}
		p.Sessions++
		p.SizeBytes += s.SizeBytes
	}
	out := make([]Project, 0, len(order))
	for _, name := range order {
		out = append(out, *byName[name])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SizeBytes != out[j].SizeBytes {
			return out[i].SizeBytes > out[j].SizeBytes
		}
		return out[i].Name < out[j].Name
	})
	return out
}
