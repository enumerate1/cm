package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/index"
	"github.com/enumerate1/cm/internal/store"
)

// Drives the app against the real ~/.claude with a fresh index in a temp dir when CM_REAL=1:
// first pass, then `/gzip`, then enter. Prints the full frame. It reads only.
func TestRealSearchFrame(t *testing.T) {
	if os.Getenv("CM_REAL") != "1" {
		t.Skip("set CM_REAL=1 to search the real ~/.claude")
	}
	home, _ := os.UserHomeDir()
	st := store.NewFS(home)
	x, err := index.Open(filepath.Join(t.TempDir(), "index.db"), st)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	m := New(st, x, filepath.Join(t.TempDir(), "ui.json"), Prefs{})
	m.refresh = 0
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 44})

	start := time.Now()
	drain(m, m.Init())
	t.Logf("first pass done in %v: %d strips", time.Since(start).Round(time.Millisecond), len(m.strips))

	press(m, "/", "g", "z", "i", "p", "enter")
	out := screen(m)
	status := ""
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "/gzip") {
			status = strings.TrimSpace(l)
		}
	}
	if !strings.Contains(status, "matches") {
		t.Errorf("status line without match count: %q", status)
	}
	if m.tr == nil || !containsAll(m.tr.turns[m.tr.cur].Text+" "+m.tr.turns[m.tr.cur].Arg+" "+m.tr.turns[m.tr.cur].Output, []string{"gzip"}) {
		t.Errorf("transcript did not land on a gzip turn")
	}
	t.Log("\n" + out)
}
