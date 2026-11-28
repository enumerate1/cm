package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enumerate1/cm/internal/live"
)

const fixtureSession = "11111111-1111-4111-8111-111111111111"

type fakeLive struct{ latestCalls int }

func (f *fakeLive) Sessions(context.Context) ([]live.Session, error) {
	return []live.Session{
		{PID: 200, ID: fixtureSession, Name: "parser-work", Kind: "interactive", Status: "busy", Cwd: "~/demo", Version: "2.1.100", Started: time.Now().Add(-time.Hour), RSSMB: 300, CPU: 4},
		{PID: 100, ID: "no-transcript", Name: "old-one", Kind: "interactive", Status: "idle", Cwd: "~/demo", Version: "2.1.99", Started: time.Now().Add(-72 * time.Hour), RSSMB: 200},
	}, nil
}

func (f *fakeLive) MCP(context.Context, map[string]bool) ([]live.MCPServer, error) {
	return []live.MCPServer{{Name: "docs", Scope: "user", Type: "http", Status: "failed", Detail: "connection closed"}}, nil
}

func (f *fakeLive) Version(context.Context) (live.Version, error) {
	return live.Version{Installed: "2.1.100", OnDisk: []live.Installed{{Version: "2.1.98", MB: 300}, {Version: "2.1.99", MB: 300}, {Version: "2.1.100", MB: 300}}}, nil
}

func (f *fakeLive) Latest(context.Context) (string, string, error) {
	f.latestCalls++
	return "2.1.101", "2.1.95", nil
}

func withClaude(t *testing.T) (*Model, *fakeLive) {
	t.Helper()
	m := newTest(t)
	home := t.TempDir()
	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude", "settings.json"), `{"model":"opus","env":{"DEMO_TOKEN":"s3cr3t-value"},"permissions":{"deny":["Bash(rm -rf *)"]}}`)
	write(filepath.Join(home, ".claude.json"), `{"mcpServers":{"docs":{"type":"http"}}}`)
	f := &fakeLive{}
	m.UseClaude(f, home)
	m.cl.every = 0
	return m, f
}

func TestLiveViewListsSessionsAndFlagsOlderBinaries(t *testing.T) {
	m, _ := withClaude(t)
	press(m, "l")
	if m.view != viewLive {
		t.Fatalf("view %d", m.view)
	}
	out := screen(m)
	for _, want := range []string{"2 running, 1 busy, 1 idle", "● busy", "parser-work", "old-one", "2.1.99", "Parser tail fix"} {
		if !strings.Contains(out, want) {
			t.Errorf("live view lacks %q", want)
		}
	}
}

func TestEnterOnALiveSessionOpensItsTranscript(t *testing.T) {
	m, _ := withClaude(t)
	press(m, "l", "enter")
	s, _ := m.current()
	if m.view != viewMain || m.pane != paneTranscript || s.ID != fixtureSession {
		t.Fatalf("view %d pane %d session %s", m.view, m.pane, s.ID)
	}
}

func TestConfigViewShowsVersionsSettingsAndHidesSecrets(t *testing.T) {
	m, _ := withClaude(t)
	press(m, "c")
	out := screen(m)
	for _, want := range []string{"installed", "2.1.100", "1 on 2.1.100, 1 on 2.1.99", "restart to update: old-one", "1 unused (0.3G): 2.1.98", "model", "opus", "env.DEMO_TOKEN", "hidden", "Bash(rm -rf *)", "docs", "not checked"} {
		if !strings.Contains(out, want) {
			t.Errorf("config view lacks %q", want)
		}
	}
	if strings.Contains(out, "s3cr3t-value") {
		t.Fatal("secret value on screen")
	}
}

func TestConfigChecksNewestReleaseOnlyWhenAsked(t *testing.T) {
	m, f := withClaude(t)
	press(m, "c")
	if f.latestCalls != 0 {
		t.Fatal("npm was asked without enter")
	}
	press(m, "j", "enter") // installed, then newest release
	if f.latestCalls != 1 || !strings.Contains(screen(m), "2.1.101 latest, 2.1.95 stable") {
		t.Fatalf("calls %d", f.latestCalls)
	}
}

func TestMCPHealthRunsOnEnter(t *testing.T) {
	m, _ := withClaude(t)
	press(m, "c")
	for range 12 {
		if r, _ := m.selectedRow(); r.act == actMCP {
			break
		}
		press(m, "j")
	}
	press(m, "enter")
	if out := screen(m); !strings.Contains(out, "failed") || !strings.Contains(out, "connection closed") {
		t.Fatal("mcp health not shown")
	}
}

func TestMemoryViewShowsMissingProjectFile(t *testing.T) {
	m, _ := withClaude(t)
	press(m, "m")
	if out := screen(m); !strings.Contains(out, "demo") || !strings.Contains(out, "no CLAUDE.md in this project") {
		t.Fatal("memory view lacks the missing project file")
	}
}

func TestBackLeavesAView(t *testing.T) {
	m, _ := withClaude(t)
	for _, key := range []string{"q", "esc", "left"} {
		press(m, "c", key)
		if m.view != viewMain {
			t.Fatalf("%s did not go back", key)
		}
	}
}
