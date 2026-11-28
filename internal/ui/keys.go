package ui

import "strings"

type Action int

const (
	ActNone Action = iota
	ActDown
	ActUp
	ActTop
	ActBottom
	ActPrevPane
	ActNextPane
	ActPane1
	ActPane2
	ActPane3
	ActRead
	ActExpand
	ActBack
	ActSearch
	ActNextMatch
	ActPrevMatch
	ActResume
	ActTheme
	ActHelp
	ActQuit
	ActArchive
	ActDelete
	ActExport
	ActLive
	ActConfig
	ActMemory
)

// binding is one row of the keymap. Keys use Bubble Tea's names: "enter", "esc", "left", "space".
type binding struct {
	keys  []string
	act   Action
	label string // the word on the hint line
	help  string
	later string // the phase that brings this action; set until it ships
}

// Keymap is the one place keys are defined, all lowercase; hints and help are built from it.
var Keymap = []binding{
	{keys: []string{"j", "down"}, act: ActDown, label: "move", help: "move down"},
	{keys: []string{"k", "up"}, act: ActUp, help: "move up"},
	{keys: []string{"g"}, act: ActTop, help: "jump to the top"},
	{keys: []string{"b"}, act: ActBottom, help: "jump to the bottom"},
	{keys: []string{"left", "shift+tab"}, act: ActPrevPane, label: "panes", help: "previous pane, or leave a view"},
	{keys: []string{"right", "tab"}, act: ActNextPane, help: "next pane"},
	{keys: []string{"1"}, act: ActPane1, help: "projects pane"},
	{keys: []string{"2"}, act: ActPane2, help: "sessions pane"},
	{keys: []string{"3"}, act: ActPane3, help: "transcript pane"},
	{keys: []string{"enter"}, act: ActRead, label: "read", help: "open the session, expand a tool call, or act on a view row"},
	{keys: []string{"o", "space"}, act: ActExpand, label: "expand", help: "expand or collapse a tool call or thinking"},
	{keys: []string{"esc"}, act: ActBack, help: "one step back: clear the search, then show all projects, or leave a view"},
	{keys: []string{"/"}, act: ActSearch, label: "search", help: "search every prompt, reply and command (titles only if the index is unavailable)"},
	{keys: []string{"n"}, act: ActNextMatch, label: "next/prev match", help: "next match in the transcript"},
	{keys: []string{"p"}, act: ActPrevMatch, help: "previous match in the transcript"},
	{keys: []string{"r"}, act: ActResume, label: "copy resume", help: "copy `claude --resume <id>` to the clipboard"},
	{keys: []string{"t"}, act: ActTheme, help: "next theme (saved)"},
	{keys: []string{"?"}, act: ActHelp, label: "help", help: "show or hide this help"},
	{keys: []string{"q", "ctrl+c"}, act: ActQuit, label: "quit", help: "quit, or leave a view"},
	{keys: []string{"a"}, act: ActArchive, help: "archive or unarchive the session", later: "phase 4"},
	{keys: []string{"d"}, act: ActDelete, help: "delete the session to a 30-day trash", later: "phase 4"},
	{keys: []string{"e"}, act: ActExport, help: "export the session", later: "phase 4"},
	{keys: []string{"l"}, act: ActLive, label: "live", help: "running sessions: memory, version, watch one"},
	{keys: []string{"c"}, act: ActConfig, label: "config", help: "Claude config, permissions, hooks, MCP health and versions"},
	{keys: []string{"m"}, act: ActMemory, label: "memory", help: "CLAUDE.md files each project loads, with token cost and problems"},
}

var byKey = func() map[string]binding {
	m := map[string]binding{}
	for _, b := range Keymap {
		for _, k := range b.keys {
			m[k] = b
		}
	}
	return m
}()

var byAct = func() map[Action]binding {
	m := map[Action]binding{}
	for _, b := range Keymap {
		m[b.act] = b
	}
	return m
}()

// keyLabel joins the first key of each action, "j/k" style.
func keyLabel(acts ...Action) string {
	parts := make([]string, len(acts))
	for i, a := range acts {
		parts[i] = display(byAct[a].keys[0])
	}
	return strings.Join(parts, "/")
}

var arrows = map[string]string{"left": "←", "right": "→", "up": "↑", "down": "↓"}

func display(key string) string {
	if a, ok := arrows[key]; ok {
		return a
	}
	return key
}

type hint struct{ key, label string }

// hintOf shows the keys of acts with the first action's label.
func hintOf(acts ...Action) hint { return hint{keyLabel(acts...), byAct[acts[0]].label} }

// hintsFor leaves out t (theme) on purpose: it is a hidden extra, listed only in ? help.
func hintsFor(p pane) []hint {
	hs := []hint{hintOf(ActDown, ActUp), hintOf(ActPrevPane, ActNextPane)}
	switch p {
	case paneSessions:
		hs = append(hs, hintOf(ActRead), hintOf(ActResume), hintOf(ActLive), hintOf(ActConfig), hintOf(ActMemory))
	case paneTranscript:
		hs = append(hs, hintOf(ActExpand), hintOf(ActNextMatch, ActPrevMatch), hintOf(ActResume))
	}
	return append(hs, hintOf(ActSearch), hintOf(ActHelp), hintOf(ActQuit))
}

// viewEnterLabel is what enter does in each view.
var viewEnterLabel = map[view]string{viewLive: "watch", viewConfig: "check (newest release, mcp)", viewMemory: "copy path"}

func viewHintsFor(v view) []hint {
	hs := []hint{hintOf(ActDown, ActUp), {keyLabel(ActRead), viewEnterLabel[v]}}
	if v == viewLive {
		hs = append(hs, hintOf(ActResume))
	}
	return append(hs, hint{keyLabel(ActQuit, ActPrevPane), "back"}, hintOf(ActHelp))
}
