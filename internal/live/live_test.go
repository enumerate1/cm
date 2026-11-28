package live

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// canned answers commands from a table, so tests never run claude, ps or npm.
func canned(t *testing.T, answers map[string]string) Runner {
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		key := strings.Join(append([]string{name}, args...), " ")
		for prefix, out := range answers {
			if strings.HasPrefix(key, prefix) {
				return []byte(out), nil
			}
		}
		t.Fatalf("unexpected command %q", key)
		return nil, errors.New("unexpected")
	}
}

func testHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	sessions := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, "200.json"), []byte(`{"pid":200,"version":"2.1.329"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// A key file must never be read; writing it unreadable makes any attempt fail loudly.
	if err := os.WriteFile(filepath.Join(sessions, "200.abc.key"), []byte("secret"), 0o000); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestSessionsJoinAgentsPsAndRegistry(t *testing.T) {
	home := testHome(t)
	l := &Live{Home: home, Run: canned(t, map[string]string{
		"claude agents --json": `[{"pid":100,"sessionId":"aaaaaaaa-1","name":"","kind":"interactive","status":"idle","cwd":"` + home + `/p","startedAt":1700000000000},
			{"pid":200,"sessionId":"bbbbbbbb-2","name":"work","kind":"background","status":"busy","cwd":"/x","startedAt":1600000000000}]`,
		"ps -o pid=,pcpu=,rss=": "  100   0.5 204800\n  200   7.0 512000\n",
	})}
	got, err := l.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].PID != 200 {
		t.Fatalf("busy first: got %+v", got)
	}
	if got[0].Version != "2.1.329" || got[0].RSSMB != 500 || got[0].CPU != 7.0 {
		t.Fatalf("busy session %+v", got[0])
	}
	if got[1].Name != "aaaaaaaa" || got[1].Cwd != home+"/p" || got[1].Version != "" {
		t.Fatalf("idle session %+v", got[1])
	}
}

func TestParseMCPReadsStatusScopeAndFailureReason(t *testing.T) {
	out := "Checking MCP server health…\n\n" +
		"claude.ai Claude Docs: https://x/mcp - ✔ Connected\n" +
		"plugin:context7:context7: https://y (HTTP) - ! Needs authentication\n" +
		"context7: https://z (HTTP) - ✔ Connected\n" +
		"excalidraw: node /a/b.js - ✘ Failed to connect — CONNECTION_CLOSED: Connection closed\n"
	got := parseMCP(out, map[string]bool{"context7": true, "excalidraw": true})
	if len(got) != 4 {
		t.Fatalf("got %d servers", len(got))
	}
	want := []MCPServer{
		{Name: "claude.ai Claude Docs", Scope: "claude.ai", Type: "stdio", Status: "connected"},
		{Name: "plugin:context7:context7", Scope: "plugin", Type: "http", Status: "needs login"},
		{Name: "context7", Scope: "user", Type: "http", Status: "connected"},
		{Name: "excalidraw", Scope: "user", Type: "stdio", Status: "failed", Detail: "CONNECTION_CLOSED: Connection closed"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("server %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestVersionReadsInstalledDiskAndLastUpdate(t *testing.T) {
	home := testHome(t)
	for _, v := range []string{"2.1.99", "2.1.100"} {
		dir := filepath.Join(home, ".local", "share", "claude", "versions", v)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "claude"), make([]byte, 2*bytesPerMB), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	update := `{"timestamp":"2026-11-28T02:01:41.590Z","outcome":"failed","status":"install_failed"}`
	if err := os.WriteFile(filepath.Join(home, ".claude", ".last-update-result.json"), []byte(update), 0o644); err != nil {
		t.Fatal(err)
	}
	l := &Live{Home: home, Run: canned(t, map[string]string{"claude --version": "2.1.100 (Claude Code)\n"})}
	v, err := l.Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.Installed != "2.1.100" || len(v.OnDisk) != 2 || v.OnDisk[0].Version != "2.1.99" || v.OnDisk[1].MB != 2 {
		t.Fatalf("got %+v", v)
	}
	if v.LastUpdate == nil || v.LastUpdate.Outcome != "failed" {
		t.Fatalf("last update %+v", v.LastUpdate)
	}
}
