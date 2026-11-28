// cm-ui is the terminal app behind `cm ui`: browse every Claude Code session on this Mac.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/index"
	"github.com/enumerate1/cm/internal/live"
	"github.com/enumerate1/cm/internal/store"
	"github.com/enumerate1/cm/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cm ui:", err)
		os.Exit(1)
	}
}

func run() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home folder: %w", err)
	}
	projects := flag.String("projects", filepath.Join(home, ".claude", "projects"), "folder of Claude Code session transcripts")
	prefsPath := flag.String("prefs", filepath.Join(home, ".claude-manager", "ui.json"), "where cm ui keeps its own settings")
	indexPath := flag.String("index", filepath.Join(home, ".claude-manager", "index.db"), "search index; safe to delete, it is rebuilt")
	flag.Parse()

	prefs, err := ui.LoadPrefs(*prefsPath)
	if err != nil {
		return err
	}
	st := &store.FS{Root: *projects, Home: home}

	// Without the index the app still runs: search falls back to titles and opened transcripts.
	var idx ui.Index
	x, idxErr := index.Open(*indexPath, st)
	if idxErr == nil {
		idx = x
		defer x.Close()
	}
	m := ui.New(st, idx, *prefsPath, prefs)
	m.UseClaude(live.New(home), home)
	if idxErr != nil {
		m.Notice(fmt.Errorf("search index unavailable, searching titles only: %w", idxErr))
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	return nil
}
