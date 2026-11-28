package ui

import (
	"cmp"
	"context"
	"fmt"
	"image/color"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/enumerate1/cm/internal/claudecfg"
	"github.com/enumerate1/cm/internal/live"
	"github.com/enumerate1/cm/internal/paths"
)

// LiveSource is what the live, config and version views read through; live.Live implements it.
type LiveSource interface {
	Sessions(ctx context.Context) ([]live.Session, error)
	MCP(ctx context.Context, userServers map[string]bool) ([]live.MCPServer, error)
	Version(ctx context.Context) (live.Version, error)
	Latest(ctx context.Context) (latest, stable string, err error)
}

type view int

const (
	viewMain view = iota
	viewLive
	viewConfig
	viewMemory
)

var viewNames = map[view]string{viewMain: "normal", viewLive: "live", viewConfig: "config", viewMemory: "memory"}

const (
	liveEvery   = 3 * time.Second // the live view refreshes while it is open
	idleWarn    = 24 * time.Hour  // idle this long is flagged in the live view
	viewTimeout = 2 * time.Minute
)

// claude holds what the extra views read. Each part loads when its view first opens.
type claude struct {
	src  LiveSource
	home string

	sessions    []live.Session
	sessionsErr error
	liveGen     int

	cfg     *claudecfg.Config
	cfgErr  error
	version *live.Version
	verErr  error

	mcp         []live.MCPServer
	mcpChecking bool

	latest, stable string
	latestErr      error
	latestChecking bool

	memory []claudecfg.ProjectMemory

	sel map[view]int
	top map[view]int

	every time.Duration // live view refresh; tests set 0 to switch it off
}

// UseClaude turns on the live, config and memory views.
func (m *Model) UseClaude(src LiveSource, home string) {
	m.cl = &claude{src: src, home: home, sel: map[view]int{}, top: map[view]int{}, every: liveEvery}
}

type liveMsg struct {
	gen      int
	sessions []live.Session
	err      error
}

type liveTickMsg struct{ gen int }

type cfgMsg struct {
	cfg     claudecfg.Config
	cfgErr  error
	version live.Version
	verErr  error
}

type mcpMsg struct {
	servers []live.MCPServer
	err     error
}

type latestMsg struct {
	latest, stable string
	err            error
}

type memoryMsg struct {
	memory []claudecfg.ProjectMemory
}

// withTimeout runs fn off the UI goroutine with the view timeout.
func withTimeout(fn func(ctx context.Context) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
		defer cancel()
		return fn(ctx)
	}
}

func (m *Model) loadLive(gen int) tea.Cmd {
	src := m.cl.src
	return withTimeout(func(ctx context.Context) tea.Msg {
		s, err := src.Sessions(ctx)
		return liveMsg{gen: gen, sessions: s, err: err}
	})
}

func liveTick(gen int, every time.Duration) tea.Cmd {
	if every <= 0 {
		return nil
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return liveTickMsg{gen} })
}

func (m *Model) loadConfig() tea.Cmd {
	src, home := m.cl.src, m.cl.home
	return withTimeout(func(ctx context.Context) tea.Msg {
		var msg cfgMsg
		var wg sync.WaitGroup
		wg.Go(func() { msg.cfg, msg.cfgErr = claudecfg.Load(home) })
		msg.version, msg.verErr = src.Version(ctx)
		wg.Wait()
		return msg
	})
}

func (m *Model) checkMCP() tea.Cmd {
	src, users := m.cl.src, map[string]bool{}
	if m.cl.cfg != nil {
		for name := range m.cl.cfg.UserMCP {
			users[name] = true
		}
	}
	return withTimeout(func(ctx context.Context) tea.Msg {
		s, err := src.MCP(ctx, users)
		return mcpMsg{s, err}
	})
}

func (m *Model) checkLatest() tea.Cmd {
	src := m.cl.src
	return withTimeout(func(ctx context.Context) tea.Msg {
		latest, stable, err := src.Latest(ctx)
		return latestMsg{latest, stable, err}
	})
}

// projectRefs picks, for each project, the folder its most recent session ran in.
func (m *Model) projectRefs() []claudecfg.ProjectRef {
	seen := map[string]bool{}
	var out []claudecfg.ProjectRef
	for _, s := range m.sessions { // newest first
		if seen[s.Project] || s.Cwd == "" {
			continue
		}
		seen[s.Project] = true
		out = append(out, claudecfg.ProjectRef{Name: s.Project, Cwd: s.Cwd, Dir: filepath.Base(filepath.Dir(s.Path))})
	}
	return out
}

func (m *Model) loadMemory() tea.Cmd {
	home, refs := m.cl.home, m.projectRefs()
	return func() tea.Msg { return memoryMsg{claudecfg.Memory(home, refs)} }
}

// openView switches to a view and starts whatever it still needs to load.
func (m *Model) openView(v view) tea.Cmd {
	if m.cl == nil {
		m.fail("this view needs the claude command; start cm ui normally")
		return nil
	}
	m.view = v
	var cmds []tea.Cmd
	switch v {
	case viewLive:
		m.cl.liveGen++
		cmds = append(cmds, m.loadLive(m.cl.liveGen))
		if m.cl.version == nil {
			cmds = append(cmds, m.loadConfig())
		}
	case viewConfig:
		cmds = append(cmds, m.loadConfig())
		if m.cl.sessions == nil {
			m.cl.liveGen++
			cmds = append(cmds, m.loadLive(m.cl.liveGen))
		}
	case viewMemory:
		cmds = append(cmds, m.loadMemory())
	}
	return tea.Batch(cmds...)
}

func (m *Model) onViewMsg(msg tea.Msg) (tea.Cmd, bool) {
	if m.cl == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case liveMsg:
		if msg.gen != m.cl.liveGen {
			return nil, true
		}
		m.cl.sessions, m.cl.sessionsErr = msg.sessions, msg.err
		if m.view == viewLive {
			return liveTick(msg.gen, m.cl.every), true
		}
		return nil, true
	case liveTickMsg:
		if msg.gen != m.cl.liveGen || m.view != viewLive {
			return nil, true
		}
		return m.loadLive(msg.gen), true
	case cfgMsg:
		m.cl.cfgErr, m.cl.verErr = msg.cfgErr, msg.verErr
		if msg.cfgErr == nil {
			m.cl.cfg = &msg.cfg
		}
		if msg.verErr == nil {
			m.cl.version = &msg.version
		}
		return nil, true
	case mcpMsg:
		m.cl.mcpChecking, m.cl.mcp = false, msg.servers
		if msg.err != nil {
			m.fail("%v", msg.err) // an action: its error goes on the hint line; live already names the command
		} else {
			m.say("checked %d MCP servers", len(msg.servers))
		}
		return nil, true
	case latestMsg:
		m.cl.latestChecking, m.cl.latest, m.cl.stable, m.cl.latestErr = false, msg.latest, msg.stable, msg.err
		return nil, true // the newest-release row shows the result or the error
	case memoryMsg:
		m.cl.memory = msg.memory
		return nil, true
	}
	return nil, false
}

type rowAction int

const (
	actNone rowAction = iota
	actWatch
	actLatest
	actMCP
	actCopyPath
	actLater
)

type vrow struct {
	header bool
	segs   []seg
	act    rowAction
	ref    string // session id for watch, path for copy
	note   string // shown when enter has nothing to do yet
}

func (m *Model) viewRows(v view) []vrow {
	switch v {
	case viewLive:
		return m.liveRows()
	case viewConfig:
		return m.configRows()
	case viewMemory:
		return m.memoryRows()
	}
	return nil
}

func (m *Model) header(title, note string) vrow {
	t := m.th()
	return vrow{header: true, segs: []seg{{title + " ", fg(t.Accent).Bold(true)}, {note, fg(t.Dim)}}}
}

func col(s string, w int) string { return fit(ansi.Truncate(s, w, "…"), w) }

func (m *Model) titleOf(id string) string {
	if i := indexOf(m.sessions, id); i >= 0 {
		return m.sessions[i].Title
	}
	return ""
}

func (m *Model) liveRows() []vrow {
	t, c := m.th(), m.cl
	if c.sessionsErr != nil {
		return []vrow{{segs: []seg{{c.sessionsErr.Error(), fg(t.Err)}}}}
	}
	if c.sessions == nil {
		return []vrow{{segs: []seg{{"reading claude agents --json…", fg(t.Dim)}}}}
	}
	busy, mem, stale := 0, 0, 0
	for _, s := range c.sessions {
		mem += s.RSSMB
		if s.Status == live.StatusBusy {
			busy++
		} else if m.clock().Sub(s.Started) > idleWarn {
			stale++
		}
	}
	summary := fmt.Sprintf("%d running, %d busy, %d idle, %.1fG memory, %d idle for more than a day; refreshes every %ds",
		len(c.sessions), busy, len(c.sessions)-busy, float64(mem)/1024, stale, int(liveEvery.Seconds()))
	rows := []vrow{m.header("running sessions", summary), {header: true, segs: []seg{{fmt.Sprintf("%-7s %-7s %-18s %-5s %-30s %6s %6s %5s  %-9s %s", "pid", "state", "name", "kind", "folder", "since", "mem", "cpu", "version", "session"), fg(t.Dim)}}}}
	installed := ""
	if c.version != nil {
		installed = c.version.Installed
	}
	for _, s := range c.sessions {
		state, stateSt := "○ idle", fg(t.Dim)
		if s.Status == live.StatusBusy {
			state, stateSt = "● busy", fg(t.Edit)
		}
		kind := "term"
		if s.Kind == live.KindBackground {
			kind = "bg"
		}
		since := m.clock().Sub(s.Started)
		sinceSt := fg(t.Dim)
		if s.Status != live.StatusBusy && since > idleWarn {
			sinceSt = fg(t.Err)
		}
		verSt := fg(t.Dim)
		if installed != "" && s.Version != "" && s.Version != installed {
			verSt = fg(t.Err)
		}
		rows = append(rows, vrow{act: actWatch, ref: s.ID, segs: []seg{
			{fmt.Sprintf("%-7d ", s.PID), fg(t.Dim)}, {col(state, 7) + " ", stateSt}, {col(s.Name, 18) + " ", fg(t.Fg)},
			{col(kind, 5) + " ", fg(t.Dim)}, {col(paths.Tilde(c.home, s.Cwd), 30) + " ", fg(t.Dim)}, {padLeft(fmtAgo(s.Started, m.clock()), 6) + " ", sinceSt},
			{padLeft(fmt.Sprintf("%dM", s.RSSMB), 6) + " ", fg(t.Fg)}, {padLeft(fmt.Sprintf("%.1f", s.CPU), 5) + "  ", fg(t.Dim)},
			{col(cmp.Or(s.Version, "?"), 9) + " ", verSt}, {m.titleOf(s.ID), fg(t.Dim)},
		}})
	}
	return rows
}

func kv(t Theme, key, value string, valueSt lipgloss.Style, note string) []seg {
	return []seg{{col(key, 40) + " ", fg(t.Fg)}, {col(value, 34) + " ", valueSt}, {note, fg(t.Dim)}}
}

func (m *Model) configRows() []vrow {
	t, c := m.th(), m.cl
	var rows []vrow
	rows = append(rows, m.header("claude code", "claude --version, settings and ~/.local/share/claude/versions"))
	if c.verErr != nil {
		rows = append(rows, vrow{segs: []seg{{c.verErr.Error(), fg(t.Err)}}})
	} else if v := c.version; v != nil {
		channel, minimum := "", ""
		if c.cfg != nil {
			channel, minimum = c.cfg.Channel, c.cfg.Minimum
		}
		rows = append(rows, vrow{segs: kv(t, "installed", v.Installed, fg(t.Code), fmt.Sprintf("%s channel, minimum %s", cmp.Or(channel, "latest"), cmp.Or(minimum, "none")))})
		newest, newestSt, note := "enter asks npm", fg(t.Dim), "the only check that leaves this Mac"
		switch {
		case c.latestChecking:
			newest = "asking registry.npmjs.org…"
		case c.latestErr != nil:
			newest, newestSt, note = "couldn't reach npm", fg(t.Err), c.latestErr.Error()
		case c.latest != "":
			newest, newestSt, note = fmt.Sprintf("%s latest, %s stable", c.latest, c.stable), fg(t.Fg), "up to date"
			if c.latest != v.Installed {
				newestSt, note = fg(t.Err), "installed version is behind"
			}
		}
		rows = append(rows, vrow{act: actLatest, segs: kv(t, "newest release", newest, newestSt, note)})
		if u := v.LastUpdate; u != nil {
			st := fg(t.Fg)
			if u.Outcome == "failed" {
				st = fg(t.Err)
			}
			rows = append(rows, vrow{segs: kv(t, "last auto-update", fmt.Sprintf("%s (%s)", u.Outcome, u.Status), st, u.At.Local().Format("Jan 2, 15:04"))})
		}
		rows = append(rows, vrow{segs: m.runningVersions(t, v.Installed)})
		inUse := map[string]bool{v.Installed: true}
		for _, s := range c.sessions {
			inUse[s.Version] = true
		}
		var total, unusedMB int
		var unused []string
		for _, d := range v.OnDisk {
			total += d.MB
			if !inUse[d.Version] {
				unused, unusedMB = append(unused, d.Version), unusedMB+d.MB
			}
		}
		note = ""
		if len(unused) > 0 {
			note = fmt.Sprintf("%d unused (%.1fG): %s", len(unused), float64(unusedMB)/1024, strings.Join(unused, ", "))
		}
		rows = append(rows, vrow{segs: kv(t, "on disk", fmt.Sprintf("%d versions, %.1fG", len(v.OnDisk), float64(total)/1024), fg(t.Fg), note)})
		rows = append(rows, vrow{segs: m.sessionVersions(t)})
	} else {
		rows = append(rows, vrow{segs: []seg{{"reading claude --version…", fg(t.Dim)}}})
	}

	if c.cfgErr != nil {
		return append(rows, vrow{segs: []seg{{c.cfgErr.Error(), fg(t.Err)}}})
	}
	if c.cfg == nil {
		return rows
	}
	cfg := c.cfg
	rows = append(rows, m.header("settings", "~/.claude/settings.json; editing arrives in phase 4"))
	for _, s := range cfg.Settings {
		st := fg(t.Code)
		if s.Secret || s.ReadOnly {
			st = fg(t.Dim)
		}
		rows = append(rows, vrow{act: actLater, note: "editing settings arrives in phase 4", segs: kv(t, s.Key, s.Value, st, string(s.Source))})
	}
	rows = append(rows, m.header("permissions", "deny wins wherever it is set"))
	for _, r := range cfg.Rules {
		st := fg(t.Edit)
		switch r.Kind {
		case "deny":
			st = fg(t.Err)
		case "ask":
			st = fg(t.Accent)
		}
		rows = append(rows, vrow{segs: kv(t, r.Pattern, r.Kind, st, string(r.Source))})
	}
	rows = append(rows, m.header("hooks", "run on every matching tool call"))
	for _, h := range cfg.Hooks {
		rows = append(rows, vrow{segs: kv(t, h.Script, h.Event+" "+h.Matcher, fg(t.Dim), "")})
	}
	rows = append(rows, m.header("mcp servers", "enter runs claude mcp list to check each one"))
	rows = append(rows, m.mcpRows(t)...)
	rows = append(rows, m.header("plugins", "from enabledPlugins"))
	for _, p := range cfg.Plugins {
		state, st := "[x] on", fg(t.Edit)
		if !p.Enabled {
			state, st = "[ ] off", fg(t.Dim)
		}
		rows = append(rows, vrow{segs: kv(t, p.Name, state, st, p.Market)})
	}
	rows = append(rows, m.header("skills and commands", "~/.claude/skills, ~/.claude/commands"))
	rows = append(rows, vrow{segs: kv(t, "skills", fmt.Sprint(len(cfg.Skills)), fg(t.Fg), strings.Join(cfg.Skills, ", "))})
	rows = append(rows, vrow{segs: kv(t, "commands", fmt.Sprint(len(cfg.Commands)), fg(t.Fg), "/"+strings.Join(cfg.Commands, ", /"))})
	return rows
}

func (m *Model) runningVersions(t Theme, installed string) []seg {
	if m.cl.sessions == nil {
		return kv(t, "running sessions", "…", fg(t.Dim), "")
	}
	count := map[string]int{}
	var older []string
	for _, s := range m.cl.sessions {
		count[cmp.Or(s.Version, "?")]++
		if s.Version != "" && s.Version != installed {
			older = append(older, s.Name)
		}
	}
	versions := slices.Sorted(maps.Keys(count))
	parts := make([]string, len(versions))
	for i, v := range versions {
		parts[i] = fmt.Sprintf("%d on %s", count[v], v)
	}
	st, note := fg(t.Fg), ""
	if len(older) > 0 {
		st, note = fg(t.Err), "restart to update: "+strings.Join(older, ", ")
	}
	return kv(t, "running sessions", strings.Join(parts, ", "), st, note)
}

func (m *Model) sessionVersions(t Theme) []seg {
	seen := map[string]bool{}
	for _, s := range m.sessions {
		if s.Version != "" {
			seen[s.Version] = true
		}
	}
	vs := slices.SortedFunc(maps.Keys(seen), live.CompareVersions)
	if len(vs) == 0 {
		return kv(t, "your sessions", "…", fg(t.Dim), "")
	}
	return kv(t, "your sessions", fmt.Sprintf("written by %d versions", len(vs)), fg(t.Fg), vs[0]+" to "+vs[len(vs)-1])
}

func (m *Model) mcpRows(t Theme) []vrow {
	c := m.cl
	if c.mcpChecking {
		return []vrow{{act: actMCP, segs: []seg{{"running claude mcp list…", fg(t.Dim)}}}}
	}
	if c.mcp == nil {
		names := slices.Sorted(maps.Keys(c.cfg.UserMCP))
		var rows []vrow
		for _, n := range names {
			rows = append(rows, vrow{act: actMCP, segs: kv(t, n, "not checked", fg(t.Dim), "user  "+c.cfg.UserMCP[n])})
		}
		if len(rows) == 0 {
			rows = append(rows, vrow{act: actMCP, segs: []seg{{"no user servers in ~/.claude.json; enter checks all scopes", fg(t.Dim)}}})
		}
		return rows
	}
	var rows []vrow
	for _, s := range c.mcp {
		st := fg(t.Edit)
		switch s.Status {
		case live.MCPFailed:
			st = fg(t.Err)
		case live.MCPNeedsLogin, live.MCPUnknown:
			st = fg(t.Accent)
		}
		rows = append(rows, vrow{act: actMCP, segs: kv(t, s.Name, s.Status, st, strings.TrimSpace(s.Scope+"  "+s.Type+"  "+s.Detail))})
	}
	return rows
}

func (m *Model) memoryRows() []vrow {
	t, c := m.th(), m.cl
	if c.memory == nil {
		return []vrow{{segs: []seg{{"reading CLAUDE.md files…", fg(t.Dim)}}}}
	}
	withOwn := 0
	for _, p := range c.memory {
		if hasProjectFile(p) {
			withOwn++
		}
	}
	rows := []vrow{m.header("memory", fmt.Sprintf("what Claude reads before your first prompt, in load order; %d of %d projects have their own CLAUDE.md; enter copies a path", withOwn, len(c.memory)))}
	for _, p := range c.memory {
		rows = append(rows, m.header(p.Project.Name, fmt.Sprintf("~%d tokens before your first prompt", p.Total())))
		for i, f := range p.Files {
			pathSt, note, noteSt := fg(t.Fg), f.Problem, fg(t.Err)
			tokens := fmt.Sprintf("~%d", f.Tokens)
			if f.Missing {
				pathSt, tokens, note, noteSt = fg(t.Dim), "-", "no CLAUDE.md in this project", fg(t.Dim)
			}
			rows = append(rows, vrow{act: actCopyPath, ref: f.Path, segs: []seg{
				{fmt.Sprintf("%3d  ", i+1), fg(t.Dim)}, {col(paths.Tilde(c.home, f.Path), 56) + " ", pathSt}, {col(f.Scope, 12) + " ", fg(t.Dim)},
				{padLeft(tokens, 7) + "  ", fg(t.Fg)}, {note, noteSt},
			}})
		}
	}
	return rows
}

func hasProjectFile(p claudecfg.ProjectMemory) bool {
	for _, f := range p.Files {
		if f.Scope == "project" && !f.Missing {
			return true
		}
	}
	return false
}

func selectable(rows []vrow) []int {
	var out []int
	for i, r := range rows {
		if !r.header {
			out = append(out, i)
		}
	}
	return out
}

// viewMove moves the selection and scrolls so it, and its group title, stay on screen.
func (m *Model) viewMove(d int) {
	rows := m.viewRows(m.view)
	idx := selectable(rows)
	m.cl.sel[m.view] = clamp(m.cl.sel[m.view]+d, len(idx))
	if len(idx) == 0 {
		return
	}
	sel, height := idx[m.cl.sel[m.view]], max(1, m.h-4)
	top := scrollTo(m.cl.top[m.view], sel, height)
	if sel > 0 && rows[sel-1].header && top == sel {
		top = sel - 1
	}
	m.cl.top[m.view] = top
}

// onViewKey handles an action inside the live, config and memory views; other actions fall through
// to the main keymap.
func (m *Model) onViewKey(act Action) (tea.Cmd, bool) {
	switch act {
	case ActQuit, ActBack, ActPrevPane:
		m.view = viewMain
	case ActDown:
		m.viewMove(1)
	case ActUp:
		m.viewMove(-1)
	case ActTop:
		m.viewMove(-big)
	case ActBottom:
		m.viewMove(big)
	case ActRead:
		return m.viewEnter(), true
	case ActResume:
		if r, ok := m.selectedRow(); ok && m.view == viewLive && r.ref != "" {
			return m.copyResume(r.ref), true
		}
		return nil, false
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) selectedRow() (vrow, bool) {
	rows := m.viewRows(m.view)
	idx := selectable(rows)
	i := m.cl.sel[m.view]
	if i < 0 || i >= len(idx) {
		return vrow{}, false
	}
	return rows[idx[i]], true
}

func (m *Model) viewEnter() tea.Cmd {
	r, ok := m.selectedRow()
	if !ok {
		return nil
	}
	switch r.act {
	case actWatch:
		return m.watch(r.ref)
	case actLatest:
		if m.cl.latestChecking {
			return nil
		}
		m.cl.latestChecking = true
		m.say("asking registry.npmjs.org for the newest release")
		return m.checkLatest()
	case actMCP:
		if m.cl.mcpChecking {
			return nil
		}
		m.cl.mcpChecking = true
		m.say("running claude mcp list; it connects to every server")
		return m.checkMCP()
	case actCopyPath:
		m.say("copied: %s", r.ref)
		return tea.SetClipboard(r.ref)
	case actLater:
		m.say("%s", r.note)
	}
	return nil
}

// watch opens a running session's transcript in the main view.
func (m *Model) watch(id string) tea.Cmd {
	if id == "" {
		m.say("this session has no transcript yet")
		return nil
	}
	m.clearSearch()
	m.projSel = 0
	i := indexOf(m.visible(), id)
	if i < 0 {
		m.say("its transcript isn't listed yet; the list refreshes every %ds", int(refreshEvery.Seconds()))
		return nil
	}
	m.view, m.pane = viewMain, paneTranscript
	cmd := m.selectSession(i)
	m.keepVisible()
	return cmd
}

func (m *Model) viewBox(r rect) string {
	t := m.th()
	rows := m.viewRows(m.view)
	idx := selectable(rows)
	sel := -1
	if i := m.cl.sel[m.view]; i >= 0 && i < len(idx) {
		sel = idx[i]
	}
	height, top := r.innerH(), m.cl.top[m.view]
	var lines []string
	for i := top; i < len(rows) && len(lines) < height; i++ {
		var bg color.Color
		if i == sel {
			bg = t.AccentBg
		}
		lines = append(lines, line(r.innerW(), bg, rows[i].segs...))
	}
	title := map[view]string{viewLive: "live ─ claude agents", viewConfig: "config", viewMemory: "memory ─ CLAUDE.md"}[m.view]
	return m.box(r, title, "", lines, true)
}
