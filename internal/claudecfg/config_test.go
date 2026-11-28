package claudecfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const settings = `{
  "$schema": "https://example.test/schema.json",
  "model": "opus",
  "cleanupPeriodDays": 3650,
  "respectGitignore": true,
  "apiKeyHelper": "/bin/print-secret",
  "modelSettings": {"a": 1, "b": 2},
  "env": {"DEMO_TOKEN": "s3cr3t-value", "PLAIN": "also-hidden"},
  "permissions": {"defaultMode": "auto", "deny": ["Bash(rm -rf *)", "Read(.env*)"]},
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "/home/x/.claude/hooks/block-writes.sh --strict"}]}],
            "Stop": [{"hooks": [{"type": "command", "command": "echo done"}]}]},
  "statusLine": {"type": "command", "command": "input=$(cat); echo hi"},
  "enabledPlugins": {"docs@market-a": true, "lint@market-b": false}
}`

func testHome(t *testing.T) string {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), settings)
	write(t, filepath.Join(home, ".claude", "settings.local.json"), `{"permissions": {"allow": ["WebSearch"]}}`)
	write(t, filepath.Join(home, ".claude.json"), `{"mcpServers": {"docs": {"type": "http", "url": "https://example.test/mcp?key=s3cr3t-value"}, "files": {"command": "node", "env": {"KEY": "s3cr3t-value"}}}, "oauthAccount": {"email": "x@example.test"}}`)
	write(t, filepath.Join(home, ".claude", "skills", "notes", "SKILL.md"), "x")
	write(t, filepath.Join(home, ".claude", "commands", "review.md"), "x")
	return home
}

func TestLoadCoversEverySettingAndHidesSecrets(t *testing.T) {
	home := testHome(t)
	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	dump, _ := json.Marshal(c)
	if strings.Contains(string(dump), "s3cr3t-value") || strings.Contains(string(dump), "also-hidden") || strings.Contains(string(dump), "print-secret") {
		t.Fatalf("a secret value leaked: %s", dump)
	}

	// Every top-level key in settings.json shows up somewhere on the config page.
	var raw map[string]json.RawMessage
	_ = json.Unmarshal([]byte(settings), &raw)
	shown := map[string]bool{"$schema": true}
	for _, s := range c.Settings {
		shown[strings.SplitN(s.Key, ".", 2)[0]] = true
	}
	shown["hooks"] = len(c.Hooks) > 0
	shown["enabledPlugins"] = len(c.Plugins) > 0
	for k := range raw {
		if !shown[k] {
			t.Errorf("setting %q is not shown", k)
		}
	}

	byKey := map[string]Setting{}
	for _, s := range c.Settings {
		byKey[s.Key] = s
	}
	if byKey["model"].Value != "opus" || byKey["permissions.defaultMode"].Value != "auto" || byKey["cleanupPeriodDays"].Value != "3650" {
		t.Errorf("values: %+v", byKey)
	}
	if !byKey["apiKeyHelper"].Secret || !byKey["env.DEMO_TOKEN"].Secret || byKey["env.PLAIN"].Value != Hidden {
		t.Errorf("secrets not hidden: %+v", byKey)
	}
	if !byKey["modelSettings"].ReadOnly || byKey["modelSettings"].Value != "{…} 2 keys" {
		t.Errorf("object setting: %+v", byKey["modelSettings"])
	}
}

func TestLoadReadsRulesHooksPluginsMCPSkillsAndCommands(t *testing.T) {
	c, err := Load(testHome(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Rules) != 3 || c.Rules[0] != (Rule{Kind: "allow", Pattern: "WebSearch", Source: SourceUserLocal}) || c.Rules[1].Kind != "deny" {
		t.Errorf("rules %+v", c.Rules)
	}
	if len(c.Hooks) != 2 || c.Hooks[0].Script != "block-writes.sh" || c.Hooks[0].Event != "PreToolUse" || c.Hooks[1].Script != "inline command" || c.Hooks[1].Matcher != "*" {
		t.Errorf("hooks %+v", c.Hooks)
	}
	if len(c.Plugins) != 2 || c.Plugins[0] != (Plugin{Name: "docs", Market: "market-a", Enabled: true}) {
		t.Errorf("plugins %+v", c.Plugins)
	}
	if c.UserMCP["docs"] != "http" || c.UserMCP["files"] != "stdio" || len(c.UserMCP) != 2 {
		t.Errorf("mcp %+v", c.UserMCP)
	}
	if strings.Join(c.Skills, ",") != "notes" || strings.Join(c.Commands, ",") != "review" {
		t.Errorf("skills %v commands %v", c.Skills, c.Commands)
	}
}

func TestMemoryListsLoadOrderImportsAndProblems(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "CLAUDE.md"), "# me\n@RULES.md\n```\n@not-an-import.md\n```\n")
	write(t, filepath.Join(home, ".claude", "RULES.md"), "be brief\n")
	proj := filepath.Join(home, "work", "demo")
	write(t, filepath.Join(proj, "CLAUDE.md"), "@docs/missing.md\n"+strings.Repeat("x", (TokenBudget+1)*BytesPerToken))
	write(t, filepath.Join(home, ".claude", "projects", "-demo", "memory", "MEMORY.md"), "- a fact\n")
	other := filepath.Join(home, "work", "empty")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}

	got := Memory(home, []ProjectRef{{Name: "demo", Cwd: proj, Dir: "-demo"}, {Name: "empty", Cwd: other, Dir: "-empty"}})
	var order []string
	for _, f := range got[0].Files {
		order = append(order, f.Scope+":"+filepath.Base(f.Path))
	}
	if want := "user:CLAUDE.md import:RULES.md project:CLAUDE.md auto memory:MEMORY.md"; strings.Join(order, " ") != want {
		t.Fatalf("order %q, want %q", strings.Join(order, " "), want)
	}
	if p := got[0].Files[2].Problem; p != "over budget" {
		t.Errorf("project file problem %q, want over budget first", p)
	}
	last := got[1].Files[len(got[1].Files)-1]
	if !last.Missing || last.Scope != "project" {
		t.Errorf("empty project should show a missing CLAUDE.md: %+v", got[1].Files)
	}
}

func TestBrokenImportIsReported(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "CLAUDE.md"), "@nowhere.md\n")
	got := Memory(home, []ProjectRef{{Name: "p", Cwd: filepath.Join(home, "p"), Dir: "-p"}})
	if got[0].Files[0].Problem != "broken @nowhere.md" {
		t.Fatalf("problem %q", got[0].Files[0].Problem)
	}
}
