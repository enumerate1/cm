package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/enumerate1/cm/internal/store"
)

// newTest builds the model on the testdata fixtures and runs every command to completion, the way
// the program would, except that the open delay is skipped.
func newTest(t *testing.T) *Model {
	t.Helper()
	st := &store.FS{Root: "../../testdata/projects", Home: "/tmp"}
	m := New(st, nil, filepath.Join(t.TempDir(), "ui.json"), Prefs{})
	m.refresh = 0
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	drain(m, m.Init())
	return m
}

func drain(m *Model, cmd tea.Cmd) {
	for cmd != nil {
		msg := cmd()
		switch v := msg.(type) {
		case tea.BatchMsg:
			for _, c := range v {
				drain(m, c)
			}
			return
		case nil:
			return
		}
		_, cmd = m.Update(msg)
	}
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var key tea.Key
		switch k {
		case "enter":
			key = tea.Key{Code: tea.KeyEnter}
		case "esc":
			key = tea.Key{Code: tea.KeyEscape}
		case "left":
			key = tea.Key{Code: tea.KeyLeft}
		case "right":
			key = tea.Key{Code: tea.KeyRight}
		case "backspace":
			key = tea.Key{Code: tea.KeyBackspace}
		default:
			r := []rune(k)[0]
			key = tea.Key{Code: r, Text: k}
		}
		_, cmd := m.Update(tea.KeyPressMsg(key))
		drain(m, cmd)
	}
}

func screen(m *Model) string { return ansi.Strip(m.View().Content) }

func TestLoadsSessionsStripsAndFirstTranscript(t *testing.T) {
	m := newTest(t)
	if len(m.sessions) != 2 || len(m.strips) != 2 {
		t.Fatalf("sessions %d strips %d", len(m.sessions), len(m.strips))
	}
	out := screen(m)
	for _, want := range []string{"[1] projects", "[2] sessions ─ all ─ 2", "[3] transcript", "My own title", "Parser tail fix"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen lacks %q", want)
		}
	}
}

func TestEscStepsBackFromProjectToAll(t *testing.T) {
	m := newTest(t)
	press(m, "1", "j")
	if m.project() != "demo" {
		t.Fatalf("project %q, want demo", m.project())
	}
	press(m, "esc")
	if m.project() != "" || m.pane != paneSessions {
		t.Fatalf("after esc: project %q pane %d", m.project(), m.pane)
	}
}

func TestArrowsMoveBetweenPanesWithoutWrapping(t *testing.T) {
	m := newTest(t)
	press(m, "right", "right", "right")
	if m.pane != paneTranscript {
		t.Fatalf("pane %d, want transcript", m.pane)
	}
	press(m, "left", "left", "left", "left")
	if m.pane != paneProjects {
		t.Fatalf("pane %d, want projects", m.pane)
	}
}

func TestSearchFiltersAndEscClearsIt(t *testing.T) {
	m := newTest(t)
	press(m, "/", "o", "w", "n", "enter")
	if got := len(m.visible()); got != 1 || m.visible()[0].Title != "My own title" {
		t.Fatalf("visible %d", got)
	}
	press(m, "esc")
	if m.query != "" || len(m.visible()) != 2 {
		t.Fatalf("query %q visible %d", m.query, len(m.visible()))
	}
}

func TestTranscriptShowsFailedToolAndExpandsIt(t *testing.T) {
	m := newTest(t)
	press(m, "j") // the older session, which has the tool calls
	press(m, "3", "j", "j", "j", "o")
	out := screen(m)
	for _, want := range []string{"fix the parser", "▾ bash", "go test ./...", "error", "│ exit 1", "+3 -2"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen lacks %q", want)
		}
	}
}

func TestThemeCyclesAndIsSaved(t *testing.T) {
	m := newTest(t)
	press(m, "t")
	if Themes[m.theme].Name != "basalt" {
		t.Fatalf("theme %s", Themes[m.theme].Name)
	}
	p, err := LoadPrefs(m.prefsPath)
	if err != nil || p.Theme != "basalt" {
		t.Fatalf("saved %+v err %v", p, err)
	}
}

func TestWheelOverSessionsScrollsTheListButKeepsTheTranscript(t *testing.T) {
	m := newTest(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 10}) // room for one of the two fixture sessions
	before, open := m.sel, m.tr.id
	l := m.layout()
	_, cmd := m.Update(tea.MouseWheelMsg{X: l.sess.x + 2, Y: l.sess.y + 2, Button: tea.MouseWheelDown})
	if cmd != nil || m.sel != before || m.tr.id != open {
		t.Fatalf("wheel changed the selection: sel %d->%d transcript %s->%s", before, m.sel, open, m.tr.id)
	}
	if m.sessTop == 0 {
		t.Fatal("list did not scroll")
	}
}

func TestLaterPhaseKeysSayWhenTheyArrive(t *testing.T) {
	m := newTest(t)
	press(m, "d")
	if !strings.Contains(m.msg, "phase 4") {
		t.Fatalf("msg %q", m.msg)
	}
}
