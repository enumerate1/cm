// Package claudecfg reads Claude Code's own configuration: settings, permission rules, hooks,
// plugins, skills, commands and CLAUDE.md files. It only reads.
package claudecfg

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Source says which file a value comes from.
type Source string

const (
	SourceUser      Source = "user"       // ~/.claude/settings.json
	SourceUserLocal Source = "user local" // ~/.claude/settings.local.json
)

// Hidden is shown instead of a secret's value. Secrets are never read into a Setting at all.
const Hidden = "hidden"

type Setting struct {
	Key      string
	Value    string
	Source   Source
	Secret   bool // value is never shown, logged or put in a diff
	ReadOnly bool // an object; edited in the file
}

type Rule struct {
	Kind    string // allow, ask or deny
	Pattern string
	Source  Source
}

type Hook struct {
	Event   string
	Matcher string
	Script  string // file name of the command, or "inline command"
}

type Plugin struct {
	Name, Market string
	Enabled      bool
}

type Config struct {
	Settings []Setting
	Rules    []Rule
	Hooks    []Hook
	Plugins  []Plugin
	// UserMCP are the MCP servers defined in ~/.claude.json, by name. Commands, URLs, headers and
	// env are not read: they can carry credentials.
	UserMCP  map[string]string // name -> transport
	Skills   []string
	Commands []string
	Channel  string // autoUpdatesChannel
	Minimum  string // minimumVersion
}

// Shown elsewhere on the page (rules, hooks, plugins, env rows) or not a setting at all ($schema).
var shownElsewhere = map[string]bool{"$schema": true, "permissions": true, "hooks": true, "enabledPlugins": true, "env": true, "statusLine": true}

var secretName = regexp.MustCompile(`(?i)token|secret|password|credential|apikey|api_key|apiKeyHelper`)

// readJSONInto fills v from the file at path; a missing file leaves v as it was.
func readJSONInto(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func readJSON(path string) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	return m, readJSONInto(path, &m)
}

func Load(home string) (Config, error) {
	var c Config
	user, err := readJSON(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return c, err
	}
	local, err := readJSON(filepath.Join(home, ".claude", "settings.local.json"))
	if err != nil {
		return c, err
	}
	c.Settings = settingsOf(user, SourceUser)
	c.Rules = append(rulesOf(local, SourceUserLocal), rulesOf(user, SourceUser)...)
	c.Hooks = hooksOf(user)
	c.Plugins = pluginsOf(user)
	c.Channel, c.Minimum = stringOf(user["autoUpdatesChannel"]), stringOf(user["minimumVersion"])

	state, err := readMCP(filepath.Join(home, ".claude.json"))
	if err != nil {
		return c, err
	}
	c.UserMCP = state
	if c.Skills, err = names(filepath.Join(home, ".claude", "skills"), ""); err != nil {
		return c, err
	}
	if c.Commands, err = names(filepath.Join(home, ".claude", "commands"), ".md"); err != nil {
		return c, err
	}
	return c, nil
}

func stringOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func settingsOf(m map[string]json.RawMessage, src Source) []Setting {
	var out []Setting
	var perms struct {
		DefaultMode                  json.RawMessage `json:"defaultMode"`
		DisableBypassPermissionsMode json.RawMessage `json:"disableBypassPermissionsMode"`
	}
	if raw, ok := m["permissions"]; ok && json.Unmarshal(raw, &perms) == nil {
		for _, p := range []struct {
			key string
			raw json.RawMessage
		}{{"permissions.defaultMode", perms.DefaultMode}, {"permissions.disableBypassPermissionsMode", perms.DisableBypassPermissionsMode}} {
			if len(p.raw) > 0 {
				out = append(out, Setting{Key: p.key, Value: scalar(p.raw), Source: src})
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		raw := m[k]
		switch {
		case shownElsewhere[k]:
		case secretName.MatchString(k):
			out = append(out, Setting{Key: k, Value: Hidden, Source: src, Secret: true})
		case len(raw) > 0 && (raw[0] == '{' || raw[0] == '['):
			out = append(out, Setting{Key: k, Value: summary(raw), Source: src, ReadOnly: true})
		default:
			out = append(out, Setting{Key: k, Value: scalar(raw), Source: src})
		}
	}
	if raw, ok := m["statusLine"]; ok {
		var sl struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(raw, &sl) // a statusLine we can't read still shows as a command
		out = append(out, Setting{Key: "statusLine", Value: cmp.Or(sl.Type, "command") + " (script)", Source: src, ReadOnly: true})
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(m["env"], &env) == nil {
		for _, k := range slices.Sorted(maps.Keys(env)) {
			out = append(out, Setting{Key: "env." + k, Value: Hidden, Source: src, Secret: true})
		}
	}
	return out
}

func scalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func summary(raw json.RawMessage) string {
	if raw[0] == '[' {
		var a []json.RawMessage
		_ = json.Unmarshal(raw, &a) // an unreadable list shows as empty
		return fmt.Sprintf("[…] %d %s", len(a), plural(len(a), "item", "items"))
	}
	var o map[string]json.RawMessage
	_ = json.Unmarshal(raw, &o) // an unreadable object shows as empty
	return fmt.Sprintf("{…} %d %s", len(o), plural(len(o), "key", "keys"))
}

func rulesOf(m map[string]json.RawMessage, src Source) []Rule {
	var p struct {
		Allow []string `json:"allow"`
		Ask   []string `json:"ask"`
		Deny  []string `json:"deny"`
	}
	if json.Unmarshal(m["permissions"], &p) != nil {
		return nil
	}
	var out []Rule
	for _, kind := range []struct {
		name string
		list []string
	}{{"deny", p.Deny}, {"ask", p.Ask}, {"allow", p.Allow}} {
		for _, pattern := range kind.list {
			out = append(out, Rule{Kind: kind.name, Pattern: pattern, Source: src})
		}
	}
	return out
}

func hooksOf(m map[string]json.RawMessage) []Hook {
	var hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(m["hooks"], &hooks) != nil {
		return nil
	}
	var out []Hook
	for _, e := range slices.Sorted(maps.Keys(hooks)) {
		for _, g := range hooks[e] {
			for _, h := range g.Hooks {
				first, _, _ := strings.Cut(strings.TrimSpace(h.Command), " ")
				script := "inline command"
				if strings.Contains(first, "/") {
					script = filepath.Base(first)
				}
				out = append(out, Hook{Event: e, Matcher: cmp.Or(g.Matcher, "*"), Script: script})
			}
		}
	}
	return out
}

func pluginsOf(m map[string]json.RawMessage) []Plugin {
	var enabled map[string]bool
	if json.Unmarshal(m["enabledPlugins"], &enabled) != nil {
		return nil
	}
	out := make([]Plugin, 0, len(enabled))
	for id, on := range enabled {
		name, market, _ := strings.Cut(id, "@")
		out = append(out, Plugin{Name: name, Market: market, Enabled: on})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// readMCP reads server names and transports from ~/.claude.json and nothing else from it.
func readMCP(path string) (map[string]string, error) {
	var state struct {
		MCPServers map[string]struct {
			Type string `json:"type"`
		} `json:"mcpServers"`
	}
	if err := readJSONInto(path, &state); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(state.MCPServers))
	for name, s := range state.MCPServers {
		out[name] = cmp.Or(s.Type, "stdio")
	}
	return out, nil
}

func names(dir, suffix string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, strings.TrimSuffix(e.Name(), suffix))
	}
	return out, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
