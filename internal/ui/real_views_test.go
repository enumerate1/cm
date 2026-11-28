package ui

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/claudecfg"
	"github.com/enumerate1/cm/internal/live"
	"github.com/enumerate1/cm/internal/store"
)

// Checks the phase 3 gates against the real machine when CM_REAL=1. It reads only.
func TestRealViewGates(t *testing.T) {
	if os.Getenv("CM_REAL") != "1" {
		t.Skip("set CM_REAL=1 to check the views against this machine")
	}
	home, _ := os.UserHomeDir()
	m := New(store.NewFS(home), nil, filepath.Join(t.TempDir(), "ui.json"), Prefs{})
	m.refresh = 0
	m.Update(tea.WindowSizeMsg{Width: 170, Height: 50})
	drain(m, m.Init())
	m.UseClaude(live.New(home), home)
	m.cl.every = 0

	// Gate: the live view matches claude agents --json at the same moment.
	press(m, "l")
	raw, err := exec.Command("claude", "agents", "--json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var agents []struct{ PID int }
	if err := json.Unmarshal(raw, &agents); err != nil {
		t.Fatal(err)
	}
	want := map[int]bool{}
	for _, a := range agents {
		want[a.PID] = true
	}
	for _, s := range m.cl.sessions {
		if !want[s.PID] {
			t.Errorf("live view shows pid %d that claude agents doesn't", s.PID)
		}
		if s.RSSMB == 0 {
			t.Errorf("pid %d has no memory from ps", s.PID)
		}
	}
	t.Logf("live: %d sessions in the view, %d from claude agents --json", len(m.cl.sessions), len(agents))
	if len(m.cl.sessions) != len(agents) {
		t.Errorf("count differs")
	}

	// Gate: every key in settings.json is on the config page and no env value is.
	press(m, "q", "c")
	b, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(b, &settings); err != nil {
		t.Fatal(err)
	}
	cfg := m.cl.cfg
	shown := map[string]bool{"$schema": true, "hooks": len(cfg.Hooks) > 0, "enabledPlugins": len(cfg.Plugins) > 0, "permissions": len(cfg.Rules) > 0}
	for _, s := range cfg.Settings {
		shown[strings.SplitN(s.Key, ".", 2)[0]] = true
	}
	for k := range settings {
		if !shown[k] {
			t.Errorf("settings.json key %q is not on the config page", k)
		}
	}
	var env map[string]string
	_ = json.Unmarshal(settings["env"], &env)
	page := screenAll(m)
	const distinctive = 6 // shorter values like "1" or "true" also occur in unrelated numbers and settings
	for k, v := range env {
		row := ""
		for line := range strings.SplitSeq(page, "\n") {
			if strings.Contains(line, "env."+k) {
				row = line
			}
		}
		if !strings.Contains(row, claudecfg.Hidden) || (v != "" && strings.Contains(row, v) && v != claudecfg.Hidden) {
			t.Errorf("env %s row doesn't show it as hidden", k)
		}
		if len(v) >= distinctive && strings.Contains(page, v) {
			t.Errorf("value of env %s is on the page", k)
		}
	}
	t.Logf("config: %d top-level keys in settings.json, all shown; %d env values hidden", len(settings), len(env))

	// Gate: MCP health matches claude mcp list.
	users := map[string]bool{}
	for n := range cfg.UserMCP {
		users[n] = true
	}
	servers, err := live.New(home).MCP(context.Background(), users)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("claude", "mcp", "list").Output()
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, s := range servers {
		count[s.Status]++
	}
	direct := map[string]int{"connected": strings.Count(string(out), "✔"), "failed": strings.Count(string(out), "✘"), "needs login": strings.Count(string(out), " - ! ")}
	for status, n := range direct {
		if count[status] != n {
			t.Errorf("%s: view %d, claude mcp list %d", status, count[status], n)
		}
	}
	t.Logf("mcp: %v from the view, %v from claude mcp list", count, direct)

	press(m, "q", "m")
	mem := m.cl.memory
	own, problems := 0, 0
	for _, p := range mem {
		if hasProjectFile(p) {
			own++
		}
		for _, f := range p.Files {
			if f.Problem != "" {
				problems++
			}
		}
	}
	t.Logf("memory: %d projects, %d with their own CLAUDE.md, %d files flagged; user CLAUDE.md ~%d tokens",
		len(mem), own, problems, userTokens(mem))

	if os.Getenv("CM_SHOW") == "1" { // print the three views; output stays in the terminal
		for _, k := range []string{"l", "c", "m"} {
			press(m, "q", k)
			t.Log("\n" + screen(m))
		}
	}
}

func userTokens(mem []claudecfg.ProjectMemory) int {
	if len(mem) == 0 {
		return 0
	}
	n := 0
	for _, f := range mem[0].Files {
		if f.Scope == "user" || f.Scope == "import" {
			n += f.Tokens
		}
	}
	return n
}

// screenAll renders every row of the current view, not just the visible ones.
func screenAll(m *Model) string {
	var b strings.Builder
	for _, r := range m.viewRows(m.view) {
		for _, s := range r.segs {
			b.WriteString(s.s)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
