// Package ui is the Bubble Tea terminal app. It reads through store.Store and never writes under
// ~/.claude; its own preferences go to ~/.claude-manager.
package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/domain"
	"github.com/enumerate1/cm/internal/index"
	"github.com/enumerate1/cm/internal/store"
)

// Index is the search index the UI uses; nil means search falls back to titles and opened
// transcripts and strips are read straight from the files.
type Index interface {
	Strips() (map[string]domain.Strip, error)
	Sync(batch []domain.Session) []index.Result
	Prune(keep map[string]bool) error
	Search(query string) ([]index.Hit, error)
}

type pane int

const (
	paneProjects pane = iota
	paneSessions
	paneTranscript
	paneCount = 3 // ← and → stop at the ends instead of wrapping
)

const (
	pageTurns        = 200
	stripBatch       = 24
	stripWorkers     = 4
	cachedTranscript = 8
	openDelay        = 80 * time.Millisecond  // let j/k settle before opening a session
	searchDelay      = 120 * time.Millisecond // let typing settle before asking the index
	refreshEvery     = 10 * time.Second       // pick up new sessions and turns
	wheelLines       = 3                      // transcript and view lines per wheel notch
	wheelSessions    = 2                      // sessions per wheel notch
	big              = 1 << 30
)

type visibleMemo struct {
	query, hitsFor string
	projSel, ver   int
	list           []domain.Session
	ok             bool
}

type transcript struct {
	id      string
	turns   []domain.Turn
	done    bool
	err     error
	cur     int
	scroll  int
	open    map[int]bool
	version int    // bumps on every change; the render cache keys on it
	landed  string // the query whose first match cur was moved to
}

// Model is the whole app state.
type Model struct {
	st        store.Store
	idx       Index
	prefsPath string
	theme     int

	w, h    int
	loaded  bool
	loadErr error

	sessions []domain.Session
	projects []domain.Project
	strips   map[string]domain.Strip
	stripAt  int
	stripErr int

	pane    pane
	projSel int // 0 is "all"
	sel     int
	sessTop int
	projTop int

	query       string
	queryBefore string
	searching   bool
	searchGen   int
	hitsFor     string // the query the hits below answer
	hits        []index.Hit
	hitBy       map[string]index.Hit
	searchTook  time.Duration

	tr        *transcript
	gen       int
	cache     map[string][]domain.Turn
	cacheKeys []string

	msg     string
	msgErr  bool
	help    bool
	refresh time.Duration

	render *renderCache
	vis    visibleMemo
	hay    map[string]string // lowercased search text per session, see searchText
	ver    int               // bumped by changed()

	view view
	cl   *claude // live, config and memory views; nil until UseClaude

	clock func() time.Time // "3h ago" is measured from this; the screenshot test fixes it
}

// New builds the app. idx may be nil when the index can't be opened; the app still works.
func New(st store.Store, idx Index, prefsPath string, prefs Prefs) *Model {
	return &Model{st: st, idx: idx, prefsPath: prefsPath, theme: themeIndex(prefs.Theme), strips: map[string]domain.Strip{},
		cache: map[string][]domain.Turn{}, pane: paneSessions, render: &renderCache{}, hitBy: map[string]index.Hit{}, refresh: refreshEvery, clock: time.Now, hay: map[string]string{}}
}

type sessionsMsg struct {
	sessions []domain.Session
	err      error
}

type stripsMsg struct {
	strips map[string]domain.Strip
	failed int
	next   int
}

type openMsg struct{ gen int }

type savedStripsMsg struct {
	strips map[string]domain.Strip
	err    error
}

type syncMsg struct {
	results []index.Result
	next    int   // -1 when this was a refresh of changed sessions, not the first pass
	pruned  error // set after the first pass, when deleted sessions are dropped
}

type refreshTickMsg struct{}

type refreshedMsg struct {
	sessions []domain.Session
	err      error
}

type searchTickMsg struct{ gen int }

type hitsMsg struct {
	gen   int
	query string
	hits  []index.Hit
	took  time.Duration
	err   error
}

type pageMsg struct {
	id   string
	gen  int
	tr   store.Transcript
	page store.Page
	err  error
}

func (m *Model) Init() tea.Cmd {
	st := m.st
	list := func() tea.Msg {
		s, err := st.List()
		return sessionsMsg{s, err}
	}
	if m.idx == nil {
		return list
	}
	idx := m.idx
	saved := func() tea.Msg {
		s, err := idx.Strips()
		return savedStripsMsg{s, err}
	}
	return tea.Batch(saved, list)
}

// syncFrom indexes the next batch of sessions; the first pass walks the whole list once.
func (m *Model) syncFrom(from int) tea.Cmd {
	if from >= len(m.sessions) {
		keep := make(map[string]bool, len(m.sessions))
		for _, s := range m.sessions {
			keep[s.ID] = true
		}
		idx := m.idx
		return tea.Batch(func() tea.Msg { return syncMsg{next: -1, pruned: idx.Prune(keep)} }, m.refreshLater())
	}
	idx, batch := m.idx, m.sessions[from:min(from+stripBatch, len(m.sessions))]
	return func() tea.Msg { return syncMsg{results: idx.Sync(batch), next: from + len(batch)} }
}

// refreshLater schedules the next look for new sessions; tests set refresh to 0 to switch it off.
func (m *Model) refreshLater() tea.Cmd {
	if m.refresh <= 0 {
		return nil
	}
	return tea.Tick(m.refresh, func(time.Time) tea.Msg { return refreshTickMsg{} })
}

// refreshed swaps in the new list, keeps the selection on the same session, and indexes only the
// sessions whose files changed.
func (m *Model) refreshed(fresh []domain.Session) tea.Cmd {
	before := make(map[string]domain.Session, len(m.sessions))
	for _, s := range m.sessions {
		before[s.ID] = s
	}
	keep, _ := m.current()
	m.sessions, m.projects = fresh, domain.Projects(fresh)
	m.changed()
	if i := indexOf(m.visible(), keep.ID); i >= 0 {
		m.sel = i
	}
	m.keepVisible()
	var changed []domain.Session
	for _, s := range fresh {
		if b, ok := before[s.ID]; !ok || b.SizeBytes != s.SizeBytes || !b.Updated.Equal(s.Updated) {
			changed = append(changed, s)
		}
	}
	if len(changed) == 0 || m.idx == nil {
		return m.refreshLater()
	}
	idx := m.idx
	return tea.Batch(func() tea.Msg { return syncMsg{results: idx.Sync(changed), next: -1} }, m.refreshLater())
}

func indexOf(list []domain.Session, id string) int {
	return slices.IndexFunc(list, func(s domain.Session) bool { return s.ID == id })
}

func (m *Model) searchLater() tea.Cmd {
	m.searchGen++
	if m.idx == nil || m.query == "" {
		return nil
	}
	gen := m.searchGen
	return tea.Tick(searchDelay, func(time.Time) tea.Msg { return searchTickMsg{gen} })
}

func (m *Model) search(gen int) tea.Cmd {
	idx, q := m.idx, m.query
	return func() tea.Msg {
		start := time.Now()
		hits, err := idx.Search(q)
		return hitsMsg{gen: gen, query: q, hits: hits, took: time.Since(start), err: err}
	}
}

// stripsFrom fills turn strips for the next batch of sessions in the background.
func (m *Model) stripsFrom(from int) tea.Cmd {
	if from >= len(m.sessions) {
		return m.refreshLater()
	}
	st, batch := m.st, m.sessions[from:min(from+stripBatch, len(m.sessions))]
	return func() tea.Msg {
		out := make(map[string]domain.Strip, len(batch))
		var mu sync.Mutex
		var wg sync.WaitGroup
		jobs := make(chan domain.Session)
		failed := 0
		for range stripWorkers {
			wg.Go(func() {
				for s := range jobs {
					strip, err := st.Strip(s)
					mu.Lock()
					if err != nil {
						failed++
					} else {
						out[s.ID] = strip
					}
					mu.Unlock()
				}
			})
		}
		for _, s := range batch {
			jobs <- s
		}
		close(jobs)
		wg.Wait()
		return stripsMsg{strips: out, failed: failed, next: from + len(batch)}
	}
}

func openLater(gen int) tea.Cmd {
	return tea.Tick(openDelay, func(time.Time) tea.Msg { return openMsg{gen} })
}

func (m *Model) openTranscript(s domain.Session, gen int) tea.Cmd {
	st := m.st
	return func() tea.Msg {
		tr, err := st.Open(s)
		if err != nil {
			return pageMsg{id: s.ID, gen: gen, err: err}
		}
		page, err := tr.Next(pageTurns)
		return pageMsg{id: s.ID, gen: gen, tr: tr, page: page, err: err}
	}
}

func nextPage(id string, gen int, tr store.Transcript) tea.Cmd {
	return func() tea.Msg {
		page, err := tr.Next(pageTurns)
		return pageMsg{id: id, gen: gen, tr: tr, page: page, err: err}
	}
}

func (m *Model) project() string {
	if m.projSel == 0 || m.projSel > len(m.projects) {
		return ""
	}
	return m.projects[m.projSel-1].Name
}

// searchText is a session's title and loaded turns in lower case, built once per change.
func (m *Model) searchText(s domain.Session) string {
	if text, ok := m.hay[s.ID]; ok {
		return text
	}
	var b strings.Builder
	b.WriteString(strings.ToLower(s.Title))
	turns := m.cache[s.ID]
	if m.tr != nil && m.tr.id == s.ID {
		turns = m.tr.turns
	}
	for _, t := range turns {
		b.WriteByte('\n')
		b.WriteString(strings.ToLower(t.Text + " " + t.Arg + " " + t.Output))
	}
	text := b.String()
	m.hay[s.ID] = text
	return text
}

// changed marks the session list, its search text or the search hits as stale.
func (m *Model) changed() {
	m.ver++
	clear(m.hay)
}

// indexed reports whether the hits answer the current query; until they do, search falls back to
// titles and opened transcripts.
func (m *Model) indexed() bool { return m.idx != nil && m.query != "" && m.hitsFor == m.query }

func (m *Model) matches(s domain.Session) int {
	if m.query == "" {
		return 0
	}
	if m.indexed() {
		return m.hitBy[s.ID].Count
	}
	text, n := m.searchText(s), 0
	for _, term := range terms(m.query) {
		n += strings.Count(text, term)
	}
	return n
}

// terms are the lowercased words of a query; a turn matches when it contains all of them.
func terms(q string) []string { return strings.Fields(strings.ToLower(q)) }

func containsAll(text string, ts []string) bool {
	text = strings.ToLower(text)
	for _, t := range ts {
		if !strings.Contains(text, t) {
			return false
		}
	}
	return len(ts) > 0
}

// visible is the list the sessions pane shows; it is asked for many times per key press, so the
// result is kept until the query, project, hits or data change.
func (m *Model) visible() []domain.Session {
	v := &m.vis
	if v.ok && v.query == m.query && v.hitsFor == m.hitsFor && v.projSel == m.projSel && v.ver == m.ver {
		return v.list
	}
	list := m.filterSessions()
	*v = visibleMemo{query: m.query, hitsFor: m.hitsFor, projSel: m.projSel, ver: m.ver, list: list, ok: true}
	return list
}

func (m *Model) filterSessions() []domain.Session {
	proj := m.project()
	inProject := func(s domain.Session) bool { return proj == "" || s.Project == proj }
	if m.indexed() {
		byID := make(map[string]domain.Session, len(m.sessions))
		for _, s := range m.sessions {
			byID[s.ID] = s
		}
		out := make([]domain.Session, 0, len(m.hits))
		for _, h := range m.hits {
			if s, ok := byID[h.SessionID]; ok && inProject(s) {
				out = append(out, s)
			}
		}
		return out
	}
	out := make([]domain.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if inProject(s) && (m.query == "" || containsAll(m.searchText(s), terms(m.query))) {
			out = append(out, s)
		}
	}
	return out
}

func (m *Model) current() (domain.Session, bool) {
	v := m.visible()
	if m.sel < 0 || m.sel >= len(v) {
		return domain.Session{}, false
	}
	return v[m.sel], true
}

func clamp(n, size int) int {
	if size <= 0 {
		return 0
	}
	return max(0, min(n, size-1))
}

// selectSession moves the selection and schedules the transcript to open once keys settle.
func (m *Model) selectSession(i int) tea.Cmd {
	m.sel = clamp(i, len(m.visible()))
	s, ok := m.current()
	if !ok {
		m.tr = nil
		return nil
	}
	if m.tr != nil && m.tr.id == s.ID {
		return nil
	}
	m.gen++
	if turns, ok := m.cache[s.ID]; ok {
		m.tr = &transcript{id: s.ID, turns: turns, done: true, open: map[int]bool{}}
		return nil
	}
	m.tr = &transcript{id: s.ID, open: map[int]bool{}}
	return openLater(m.gen)
}

func (m *Model) remember(id string, turns []domain.Turn) {
	if _, ok := m.cache[id]; !ok {
		m.cacheKeys = append(m.cacheKeys, id)
	}
	m.cache[id] = turns
	for len(m.cacheKeys) > cachedTranscript {
		delete(m.cache, m.cacheKeys[0])
		m.cacheKeys = m.cacheKeys[1:]
	}
	m.changed()
}

func (m *Model) copyResume(id string) tea.Cmd {
	cmd := "claude --resume " + id
	m.say("copied: %s", cmd)
	return tea.SetClipboard(cmd)
}

type prefsSavedMsg struct{ err error }

// savePrefs writes off the UI goroutine; a failure shows on the hint line.
func (m *Model) savePrefs() tea.Cmd {
	path, p := m.prefsPath, Prefs{Theme: Themes[m.theme].Name}
	return func() tea.Msg { return prefsSavedMsg{SavePrefs(path, p)} }
}

// Notice shows a startup problem on the hint line once the app is running.
func (m *Model) Notice(err error) { m.fail("%v", err) }

func (m *Model) say(format string, args ...any) {
	m.msg, m.msgErr = fmt.Sprintf(format, args...), false
}

func (m *Model) fail(format string, args ...any) {
	m.msg, m.msgErr = fmt.Sprintf(format, args...), true
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, ok := m.onViewMsg(msg); ok {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.keepVisible()
		return m, nil

	case sessionsMsg:
		m.loaded, m.loadErr = true, msg.err
		if msg.err != nil {
			return m, nil
		}
		m.sessions, m.projects = msg.sessions, domain.Projects(msg.sessions)
		m.changed()
		if m.idx == nil {
			return m, tea.Batch(m.selectSession(0), m.stripsFrom(0))
		}
		return m, tea.Batch(m.selectSession(0), m.syncFrom(0))

	case savedStripsMsg:
		if msg.err != nil {
			m.fail("search index: %v", msg.err)
		}
		for id, s := range msg.strips {
			if _, ok := m.strips[id]; !ok {
				m.strips[id] = s
			}
		}
		return m, nil

	case syncMsg:
		for _, r := range msg.results {
			if r.Err != nil {
				m.stripErr++
				continue
			}
			if r.Changed {
				m.strips[r.ID] = r.Strip
			}
		}
		if msg.pruned != nil {
			m.fail("search index: %v", msg.pruned)
		}
		if msg.next < 0 {
			m.stripAt = len(m.sessions)
			return m, m.searchLater() // results may have changed
		}
		m.stripAt = msg.next
		return m, m.syncFrom(msg.next)

	case refreshTickMsg:
		st := m.st
		return m, func() tea.Msg {
			s, err := st.List()
			return refreshedMsg{s, err}
		}

	case refreshedMsg:
		if msg.err != nil {
			m.fail("refresh: %v", msg.err)
			return m, m.refreshLater()
		}
		return m, m.refreshed(msg.sessions)

	case searchTickMsg:
		if msg.gen != m.searchGen || m.query == "" {
			return m, nil
		}
		return m, m.search(msg.gen)

	case hitsMsg:
		if msg.gen != m.searchGen {
			return m, nil
		}
		if msg.err != nil {
			m.fail("search: %v", msg.err)
			return m, nil
		}
		m.hitsFor, m.hits, m.searchTook = msg.query, msg.hits, msg.took
		m.changed()
		m.hitBy = make(map[string]index.Hit, len(msg.hits))
		for _, h := range msg.hits {
			m.hitBy[h.SessionID] = h
		}
		m.keepVisible()
		cmd := m.selectSession(m.sel)
		m.landOnMatch()
		return m, cmd

	case stripsMsg:
		maps.Copy(m.strips, msg.strips)
		m.stripAt, m.stripErr = msg.next, m.stripErr+msg.failed
		return m, m.stripsFrom(msg.next)

	case openMsg:
		s, ok := m.current()
		if msg.gen != m.gen || !ok {
			return m, nil
		}
		return m, m.openTranscript(s, msg.gen)

	case pageMsg:
		return m, m.onPage(msg)

	case prefsSavedMsg:
		if msg.err != nil {
			m.fail("theme not saved: %v", msg.err)
		}
		return m, nil

	case tea.KeyPressMsg:
		return m, m.onKey(msg)

	case tea.MouseWheelMsg:
		return m, m.onWheel(msg.X, msg.Y, msg.Button == tea.MouseWheelUp)

	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			return m, m.onClick(msg.X, msg.Y)
		}
	}
	return m, nil
}

func (m *Model) onPage(msg pageMsg) tea.Cmd {
	if msg.gen != m.gen || m.tr == nil || m.tr.id != msg.id {
		if msg.tr != nil {
			_ = msg.tr.Close() // a read-only file we stopped wanting; nothing to recover
		}
		return nil
	}
	t := m.tr
	if msg.err != nil {
		t.err = msg.err
		if msg.tr != nil {
			_ = msg.tr.Close()
		}
		return nil
	}
	for _, p := range msg.page.Patches {
		if p.Index < len(t.turns) {
			t.turns[p.Index] = p.Turn
			m.render.forget(p.Index)
		}
	}
	t.turns = append(t.turns, msg.page.Turns...)
	t.version++
	m.changed()
	m.landOnMatch()
	if !msg.page.Done {
		return nextPage(msg.id, msg.gen, msg.tr)
	}
	t.done = true
	if err := msg.tr.Close(); err != nil {
		m.fail("close %s: %v", msg.id[:8], err)
	}
	m.remember(t.id, t.turns)
	return nil
}

func (m *Model) onKey(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.help {
		m.help = false
		return nil
	}
	if m.searching {
		return m.onSearchKey(k)
	}
	b, ok := byKey[key]
	if !ok {
		return nil
	}
	m.msg = ""
	if m.view != viewMain {
		if cmd, used := m.onViewKey(b.act); used {
			return cmd
		}
	}
	if b.later != "" {
		m.say("%s arrives in %s", b.help, b.later)
		return nil
	}
	switch b.act {
	case ActDown:
		return m.move(1)
	case ActUp:
		return m.move(-1)
	case ActTop:
		return m.move(-big)
	case ActBottom:
		return m.move(big)
	case ActPrevPane:
		m.pane = pane(clamp(int(m.pane)-1, paneCount))
	case ActNextPane:
		m.pane = pane(clamp(int(m.pane)+1, paneCount))
	case ActPane1:
		m.pane = paneProjects
	case ActPane2:
		m.pane = paneSessions
	case ActPane3:
		m.pane = paneTranscript
	case ActRead:
		switch m.pane {
		case paneProjects:
			m.pane = paneSessions
		case paneSessions:
			m.pane = paneTranscript
		default:
			m.toggle()
		}
	case ActExpand:
		if m.pane == paneTranscript {
			m.toggle()
		}
	case ActBack:
		return m.back()
	case ActSearch:
		m.view = viewMain
		m.searching, m.queryBefore = true, m.query
	case ActNextMatch:
		m.jumpMatch(1)
	case ActPrevMatch:
		m.jumpMatch(-1)
	case ActResume:
		if s, ok := m.current(); ok {
			return m.copyResume(s.ID)
		}
	case ActTheme:
		m.theme = (m.theme + 1) % len(Themes)
		m.render.reset()
		m.say("theme: %s", Themes[m.theme].Name)
		return m.savePrefs()
	case ActLive:
		return m.openView(viewLive)
	case ActConfig:
		return m.openView(viewConfig)
	case ActMemory:
		return m.openView(viewMemory)
	case ActHelp:
		m.help = true
	case ActQuit:
		return tea.Quit
	}
	return nil
}

func (m *Model) onSearchKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.searching, m.query = false, m.queryBefore
	case "enter":
		m.searching = false
		if m.query != "" {
			m.say("%d sessions match %q; enter opens one at its first match, n/p jump between matches", len(m.visible()), m.query)
		}
		return nil
	case "backspace":
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
		}
	default:
		if k.Text == "" {
			return nil
		}
		m.query += k.Text
	}
	m.render.reset()
	return tea.Batch(m.selectSession(0), m.searchLater())
}

// clearSearch drops the query and its results, including results still on their way.
func (m *Model) clearSearch() {
	m.query, m.hitsFor, m.hits, m.hitBy = "", "", nil, map[string]index.Hit{}
	m.searchGen++
	m.changed()
	m.render.reset()
}

// back undoes one layer at a time: the search, then the project filter, then focus.
func (m *Model) back() tea.Cmd {
	switch {
	case m.query != "":
		m.clearSearch()
		m.say("search cleared")
		return m.selectSession(0)
	case m.projSel != 0:
		m.projSel, m.projTop = 0, 0
		m.pane = paneSessions
		m.say("all projects")
		return m.selectSession(0)
	default:
		m.pane = paneSessions
		return nil
	}
}

func (m *Model) move(d int) tea.Cmd {
	switch m.pane {
	case paneProjects:
		m.projSel = clamp(m.projSel+d, len(m.projects)+1)
		m.keepVisible()
		return m.selectSession(0)
	case paneSessions:
		cmd := m.selectSession(m.sel + d)
		m.keepVisible()
		return cmd
	default:
		if m.tr != nil {
			m.tr.cur = clamp(m.tr.cur+d, len(m.tr.turns))
			m.keepVisible()
		}
	}
	return nil
}

func (m *Model) toggle() {
	if m.tr == nil || m.tr.cur >= len(m.tr.turns) {
		return
	}
	switch m.tr.turns[m.tr.cur].Kind {
	case domain.KindYou, domain.KindClaude:
		return
	}
	m.tr.open[m.tr.cur] = !m.tr.open[m.tr.cur]
	m.tr.version++
	m.render.forget(m.tr.cur)
}

func (m *Model) jumpMatch(d int) {
	if m.tr == nil || m.query == "" {
		m.say("search with / first")
		return
	}
	if i, ok := m.nextMatch(m.tr.cur, d); ok {
		m.tr.cur, m.pane = i, paneTranscript
		m.keepVisible()
		return
	}
	m.say("no match for %q in this transcript", m.query)
}

// landOnMatch moves to the first turn matching the search, once per query, as soon as a loaded
// page holds one.
func (m *Model) landOnMatch() {
	t := m.tr
	if t == nil || m.query == "" || t.landed == m.query || len(t.turns) == 0 {
		return
	}
	if i, ok := m.nextMatch(-1, 1); ok {
		t.cur, t.landed = i, m.query
		m.scrollTurnToTop()
	}
}

// nextMatch finds the next turn after from (or before, with d = -1) that has every search word.
func (m *Model) nextMatch(from, d int) (int, bool) {
	ts, n := terms(m.query), len(m.tr.turns)
	for step := 1; step <= n; step++ {
		i := ((from+d*step)%n + n) % n
		t := m.tr.turns[i]
		if containsAll(t.Text+" "+t.Tool+" "+t.Arg+" "+t.Output, ts) {
			return i, true
		}
	}
	return 0, false
}

func (m *Model) paneAt(x, y int) (pane, rect, bool) {
	l := m.layout()
	for _, p := range []struct {
		p pane
		r rect
	}{{paneProjects, l.proj}, {paneSessions, l.sess}, {paneTranscript, l.tr}} {
		if p.r.contains(x, y) {
			return p.p, p.r, true
		}
	}
	return 0, rect{}, false
}

// onWheel scrolls the pane under the pointer without moving its selection, so scrolling the list
// never reloads the transcript; a click or j/k selects.
func (m *Model) onWheel(x, y int, up bool) tea.Cmd {
	p, r, ok := m.paneAt(x, y)
	if !ok {
		return nil
	}
	d := 1
	if up {
		d = -1
	}
	switch p {
	case paneProjects:
		rows := r.innerH()
		m.projTop = max(0, min(m.projTop+d*wheelLines, len(m.projects)+1-rows))
	case paneSessions:
		rows := r.innerH() / sessionRowLines
		m.sessTop = max(0, min(m.sessTop+d*wheelSessions, len(m.visible())-rows))
	case paneTranscript:
		if m.tr != nil {
			lines := len(m.transcriptLines(r.textW()))
			m.tr.scroll = max(0, min(m.tr.scroll+d*wheelLines, lines-r.innerH()))
		}
	}
	return nil
}

func (m *Model) onClick(x, y int) tea.Cmd {
	p, r, ok := m.paneAt(x, y)
	if !ok {
		return nil
	}
	m.pane = p
	row := y - r.y - 1 // inside the top border
	switch p {
	case paneProjects:
		if row >= 0 {
			m.projSel = clamp(m.projTop+row, len(m.projects)+1)
			return m.selectSession(0)
		}
	case paneSessions:
		if row >= 0 {
			cmd := m.selectSession(m.sessTop + row/sessionRowLines)
			m.keepVisible()
			return cmd
		}
	}
	return nil
}
