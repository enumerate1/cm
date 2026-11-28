package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/store"
)

// Renders one frame from the real ~/.claude when CM_REAL=1 and checks the phase 1 timing gate.
// It reads only; prefs go to a temp dir.
func TestRealFirstFrame(t *testing.T) {
	if os.Getenv("CM_REAL") != "1" {
		t.Skip("set CM_REAL=1 to render from the real ~/.claude")
	}
	home, _ := os.UserHomeDir()
	m := New(store.NewFS(home), nil, filepath.Join(t.TempDir(), "ui.json"), Prefs{})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 44})

	start := time.Now()
	msg := m.Init()()
	m.Update(msg)
	listed := time.Since(start)
	if listed > time.Second {
		t.Errorf("listing took %v, gate is 1s", listed)
	}
	s, _ := m.current()
	_, cmd := m.Update(openMsg{gen: m.gen})
	drainPages(m, cmd)
	t.Logf("listed %d sessions in %v; first transcript (%s, %d turns) ready at %v", len(m.sessions), listed, fmtSize(s.SizeBytes), len(m.tr.turns), time.Since(start))
	t.Log("\n" + screen(m))
}

func drainPages(m *Model, cmd tea.Cmd) {
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
}
