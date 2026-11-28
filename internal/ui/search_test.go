package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/index"
	"github.com/enumerate1/cm/internal/store"
)

func newIndexed(t *testing.T) *Model {
	t.Helper()
	st := &store.FS{Root: "../../testdata/projects", Home: "/tmp"}
	x, err := index.Open(filepath.Join(t.TempDir(), "index.db"), st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	m := New(st, x, filepath.Join(t.TempDir(), "ui.json"), Prefs{})
	m.refresh = 0
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	drain(m, m.Init())
	return m
}

func TestIndexFillsStripsOnFirstPass(t *testing.T) {
	m := newIndexed(t)
	if string(m.strips["11111111-1111-4111-8111-111111111111"].Kinds) != "uaxea" || m.stripAt != len(m.sessions) {
		t.Fatalf("strips %v at %d", m.strips, m.stripAt)
	}
}

func TestSearchUsesTheIndexAndShowsASnippet(t *testing.T) {
	m := newIndexed(t)
	press(m, "/", "e", "x", "i", "t", "enter")
	if !m.indexed() || len(m.visible()) != 1 {
		t.Fatalf("indexed %v visible %d", m.indexed(), len(m.visible()))
	}
	out := screen(m)
	for _, want := range []string{"/exit  1 sessions", "1 matches", "exit 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen lacks %q", want)
		}
	}
}

func TestOpeningASearchResultLandsOnTheFirstMatch(t *testing.T) {
	m := newIndexed(t)
	press(m, "/", "e", "x", "i", "t", "enter")
	if m.tr == nil || len(m.tr.turns) == 0 {
		t.Fatal("transcript not loaded")
	}
	got := m.tr.turns[m.tr.cur]
	if got.Tool != "Bash" || !strings.Contains(got.Output, "exit 1") {
		t.Fatalf("landed on %+v", got)
	}
}

func TestEscDropsIndexResults(t *testing.T) {
	m := newIndexed(t)
	press(m, "/", "e", "x", "i", "t", "enter", "esc")
	if m.indexed() || len(m.visible()) != 2 {
		t.Fatalf("indexed %v visible %d", m.indexed(), len(m.visible()))
	}
}
