package ui

import (
	"cmp"
	"fmt"
	"image/color"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/enumerate1/cm/internal/domain"
	"github.com/enumerate1/cm/internal/index"
)

const (
	sessionRowLines = 2
	stripWidth      = 26
	barWidth        = 10
	agoWidth        = 4
	timeWidth       = 6
	whoWidth        = 12
	maxOutputLines  = 40
	minLeftWidth    = 36
	maxLeftWidth    = 62
	narrowWidth     = 90 // below this, one column: the transcript replaces the list when focused
	minProjectsRows = 4
)

var glyph = map[domain.Kind]string{
	domain.KindYou: "▇", domain.KindClaude: "▄", domain.KindTool: "▂", domain.KindEdit: "▆", domain.KindError: "█",
}

var (
	boldMarks = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	mdLinks   = regexp.MustCompile(`\[([^\]\n]+)\]\((https?:[^)\s]+)\)`)
)

type rect struct{ x, y, w, h int }

const (
	borderCols = 4 // left and right border, each with one space of padding
	borderRows = 2 // top and bottom border
	markerCol  = 1 // the ▌ that marks the current turn in the transcript
)

// innerW and innerH are the space inside a pane's border; textW is a transcript line after the marker.
func (r rect) innerW() int { return r.w - borderCols }
func (r rect) innerH() int { return r.h - borderRows }
func (r rect) textW() int  { return r.innerW() - markerCol }

func (r rect) contains(x, y int) bool {
	return r.w > 0 && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type layout struct{ proj, sess, tr rect }

func (m *Model) layout() layout {
	bodyH := max(0, m.h-2)
	projH := max(minProjectsRows, min(len(m.projects)+3, bodyH/3))
	if m.w < narrowWidth {
		if m.pane == paneTranscript {
			return layout{tr: rect{0, 0, m.w, bodyH}}
		}
		return layout{proj: rect{0, 0, m.w, projH}, sess: rect{0, projH, m.w, bodyH - projH}}
	}
	leftW := max(minLeftWidth, min(maxLeftWidth, m.w*2/5))
	return layout{proj: rect{0, 0, leftW, projH}, sess: rect{0, projH, leftW, bodyH - projH}, tr: rect{leftW, 0, m.w - leftW, bodyH}}
}

// keepVisible scrolls each pane so its selection stays on screen.
func (m *Model) keepVisible() {
	l := m.layout()
	if rows := l.proj.innerH(); rows > 0 {
		m.projTop = scrollTo(m.projTop, m.projSel, rows)
	}
	if rows := l.sess.innerH() / sessionRowLines; rows > 0 {
		m.sessTop = scrollTo(m.sessTop, m.sel, rows)
	}
	if i, ok := m.curLine(l.tr); ok {
		m.tr.scroll = scrollTo(m.tr.scroll, i, l.tr.innerH())
	}
}

// curLine is the first transcript line of the current turn.
func (m *Model) curLine(r rect) (int, bool) {
	if m.tr == nil || r.w == 0 {
		return 0, false
	}
	for i, ln := range m.transcriptLines(r.textW()) {
		if ln.turn == m.tr.cur {
			return i, true
		}
	}
	return 0, false
}

// matchContext is how many lines stay visible above a turn the search landed on.
const matchContext = 1

// scrollTurnToTop puts the current turn near the top of the transcript, so a search landing reads
// downward from the match instead of ending on it.
func (m *Model) scrollTurnToTop() {
	if i, ok := m.curLine(m.layout().tr); ok {
		m.tr.scroll = max(0, i-matchContext)
	}
}

func scrollTo(top, sel, rows int) int {
	if sel < top {
		return sel
	}
	if sel >= top+rows {
		return sel - rows + 1
	}
	return top
}

func (m *Model) th() Theme { return Themes[m.theme] }

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (m *Model) kindStyle(k domain.Kind) lipgloss.Style {
	t := m.th()
	switch k {
	case domain.KindYou:
		return fg(t.You).Bold(t.Mono)
	case domain.KindClaude:
		return fg(t.Claude)
	case domain.KindEdit:
		return fg(t.Edit).Bold(t.Mono)
	case domain.KindError:
		return fg(t.Err).Underline(t.Mono)
	default:
		return fg(t.Tool)
	}
}

type seg struct {
	s  string
	st lipgloss.Style
}

// line lays plain-text segments into exactly width cells, on bg when bg is set.
func line(width int, bg color.Color, segs ...seg) string {
	var b strings.Builder
	used := 0
	for _, sg := range segs {
		if used >= width {
			break
		}
		text := ansi.Truncate(sg.s, width-used, "…")
		st := sg.st
		// The line's background fills in behind segments without their own, like a mode chip.
		if _, unset := st.GetBackground().(lipgloss.NoColor); bg != nil && unset {
			st = st.Background(bg)
		}
		b.WriteString(st.Render(text))
		used += ansi.StringWidth(text)
	}
	if used < width {
		pad := strings.Repeat(" ", width-used)
		if bg != nil {
			pad = lipgloss.NewStyle().Background(bg).Render(pad)
		}
		b.WriteString(pad)
	}
	return b.String()
}

func fit(s string, width int) string {
	s = ansi.Truncate(s, width, "")
	if w := ansi.StringWidth(s); w < width {
		s += strings.Repeat(" ", width-w)
	}
	return s
}

func padLeft(s string, width int) string {
	if w := ansi.StringWidth(s); w < width {
		return strings.Repeat(" ", width-w) + s
	}
	return s
}

// box draws a pane with its title cut into the top border (or as a chip) and an optional footer.
func (m *Model) box(r rect, title, footer string, lines []string, focused bool) string {
	if r.w < 6 || r.h < 2 {
		return ""
	}
	t := m.th()
	border := fg(t.Line)
	if focused {
		border = fg(t.Accent)
	}
	title = ansi.Truncate(" "+title+" ", r.w-6, "… ")
	titleSt := fg(t.Dim)
	switch {
	case t.Chips && focused:
		titleSt = lipgloss.NewStyle().Background(t.Accent).Foreground(t.Bg).Bold(true)
	case t.Chips:
		titleSt = lipgloss.NewStyle().Background(t.Sel).Foreground(t.Dim)
	case focused:
		titleSt = fg(t.Accent).Bold(true)
	}
	tw := ansi.StringWidth(title)
	out := make([]string, 0, r.h)
	out = append(out, border.Render("╭─")+titleSt.Render(title)+border.Render(strings.Repeat("─", max(0, r.w-3-tw))+"╮"))
	iw := r.innerW()
	for i := range r.innerH() {
		content := ""
		if i < len(lines) {
			content = lines[i]
		}
		out = append(out, border.Render("│")+" "+fit(content, iw)+" "+border.Render("│"))
	}
	fw := ansi.StringWidth(footer)
	if footer == "" || fw > r.w-6 {
		out = append(out, border.Render("╰"+strings.Repeat("─", r.w-2)+"╯"))
	} else {
		out = append(out, border.Render("╰"+strings.Repeat("─", r.w-4-fw))+" "+footer+" "+border.Render("─╯"))
	}
	return strings.Join(out, "\n")
}

func fmtAgo(t time.Time, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", max(1, int(d.Minutes())))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func fmtSize(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.2fG", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	default:
		return fmt.Sprintf("%d KB", b/1000)
	}
}

// fmtSizeShort fits the projects column: 2.69G, 780M, 12K.
func fmtSizeShort(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.2fG", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%dM", b/1e6)
	default:
		return fmt.Sprintf("%dK", b/1e3)
	}
}

func fmtTokens(n int64) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%dK", n/1000)
	default:
		return fmt.Sprint(n)
	}
}

// toolLabel shortens tool names for the who column: mcp__plugin_docs__searchPages reads searchpages.
func toolLabel(name string) string {
	if strings.HasPrefix(name, "mcp__") {
		name = name[strings.LastIndex(name, "__")+2:]
	}
	return strings.ToLower(name)
}

func (m *Model) projectLines(r rect) []string {
	t, iw := m.th(), r.innerW()
	focused := m.pane == paneProjects
	var maxSize int64 = 1
	var total int64
	for _, p := range m.projects {
		maxSize = max(maxSize, p.SizeBytes)
		total += p.SizeBytes
	}
	rows := append([]domain.Project{{Name: "all", Sessions: len(m.sessions), SizeBytes: total}}, m.projects...)
	nameW := iw - 5 - 7 - barWidth - 3
	var out []string
	for i := m.projTop; i < len(rows) && len(out) < r.innerH(); i++ {
		p := rows[i]
		var bg color.Color
		if i == m.projSel {
			bg = t.Sel
			if focused {
				bg = t.AccentBg
			}
		}
		bar := ""
		if i > 0 {
			on := max(1, int(float64(p.SizeBytes)/float64(maxSize)*barWidth))
			bar = strings.Repeat("━", on) + strings.Repeat("─", barWidth-on)
		}
		out = append(out, line(iw, bg,
			seg{fit(p.Name, nameW), fg(t.Fg)},
			seg{padLeft(fmt.Sprint(p.Sessions), 5), fg(t.Dim)},
			seg{padLeft(fmtSizeShort(p.SizeBytes), 7), fg(t.Dim)},
			seg{"  " + bar, fg(t.Dim)}))
	}
	return out
}

func (m *Model) stripSegs(id string) []seg {
	t := m.th()
	strip, ok := m.strips[id]
	if !ok {
		return []seg{{strings.Repeat("·", stripWidth), fg(t.Line)}}
	}
	ks := domain.Downsample(strip.Kinds, stripWidth)
	out := make([]seg, 0, len(ks))
	for _, k := range ks {
		out = append(out, seg{glyph[k], m.kindStyle(k)})
	}
	return out
}

func (m *Model) sessionLines(r rect) []string {
	t, iw := m.th(), r.innerW()
	list := m.visible()
	if len(list) == 0 {
		if m.query != "" {
			return []string{fg(t.Dim).Render(fmt.Sprintf("No session matches %q. esc clears the search.", m.query))}
		}
		return []string{fg(t.Dim).Render("No sessions in this project.")}
	}
	focused, now := m.pane == paneSessions, m.clock()
	var out []string
	for i := m.sessTop; i < len(list) && len(out) < r.innerH()-1; i++ {
		s := list[i]
		var bg color.Color
		if i == m.sel {
			bg = t.Sel
			if focused {
				bg = t.AccentBg
			}
		}
		out = append(out, line(iw, bg, seg{padLeft(fmtAgo(s.Updated, now), agoWidth) + " ", fg(t.Dim)}, seg{s.Title, fg(t.Fg)}))
		info := fmtSize(s.SizeBytes)
		if strip, ok := m.strips[s.ID]; ok {
			info = fmt.Sprintf("%dt %s", len(strip.Kinds), info)
		}
		infoSt := fg(t.Dim)
		if n := m.matches(s); n > 0 {
			info, infoSt = fmt.Sprintf("%d matches", n), fg(t.Accent)
		}
		indent := seg{strings.Repeat(" ", agoWidth+1), fg(t.Dim)}
		if h, ok := m.hitBy[s.ID]; ok && m.indexed() && h.Snippet != "" {
			out = append(out, line(iw, bg, append([]seg{indent, {info + " ", infoSt}}, m.snippetSegs(h.Snippet)...)...))
			continue
		}
		segs := append([]seg{indent}, m.stripSegs(s.ID)...)
		out = append(out, line(iw, bg, append(segs, seg{" " + info, infoSt})...))
	}
	return out
}

func (m *Model) legend() string {
	var parts []string
	for _, k := range []struct {
		k     domain.Kind
		label string
	}{{domain.KindYou, "you"}, {domain.KindClaude, "claude"}, {domain.KindTool, "tool"}, {domain.KindEdit, "edit"}, {domain.KindError, "error"}} {
		parts = append(parts, m.kindStyle(k.k).Render(glyph[k.k]+" "+k.label))
	}
	return strings.Join(parts, " ")
}

type tline struct {
	s    string
	turn int // -1 for header and spacing lines
}

// renderCache keeps the assembled transcript and, below it, each turn's lines. Turns stay cached
// while base (session, width, theme, search) holds, so loading another page renders only new turns.
type renderCache struct {
	key   string
	lines []tline
	base  string
	turns map[int][]tline
}

func (c *renderCache) reset() { c.key, c.base = "", "" }

// forget drops one turn's lines after it was expanded or patched.
func (c *renderCache) forget(i int) {
	c.key = ""
	delete(c.turns, i)
}

// styleText colours code spans and search matches inside one wrapped line.
func (m *Model) styleText(s string, base lipgloss.Style, code bool) string {
	t := m.th()
	hl := lipgloss.NewStyle().Background(t.HlBg).Foreground(t.HlFg)
	var b strings.Builder
	emit := func(part string) {
		if !code {
			b.WriteString(base.Render(part))
			return
		}
		i := -1
		for chunk := range strings.SplitSeq(part, "`") {
			i++
			if chunk == "" {
				continue
			}
			if i%2 == 1 {
				b.WriteString(fg(t.Code).Render(chunk))
			} else {
				b.WriteString(base.Render(chunk))
			}
		}
	}
	ts := terms(m.query)
	low := strings.ToLower(s)
	// Lowercasing can change byte lengths for a few scripts; then the line is shown without highlights.
	if len(ts) == 0 || len(low) != len(s) {
		emit(s)
		return b.String()
	}
	for {
		at, size := -1, 0
		for _, t := range ts {
			if i := strings.Index(low, t); i >= 0 && (at < 0 || i < at) {
				at, size = i, len(t)
			}
		}
		if at < 0 {
			emit(s)
			return b.String()
		}
		emit(s[:at])
		b.WriteString(hl.Render(s[at : at+size]))
		s, low = s[at+size:], low[at+size:]
	}
}

// snippetSegs turns an index snippet into segments, highlighting the marked matches.
func (m *Model) snippetSegs(snippet string) []seg {
	t := m.th()
	hl := lipgloss.NewStyle().Background(t.HlBg).Foreground(t.HlFg)
	var out []seg
	for snippet != "" {
		open := strings.Index(snippet, index.MarkOpen)
		if open < 0 {
			return append(out, seg{snippet, fg(t.Dim)})
		}
		out = append(out, seg{snippet[:open], fg(t.Dim)})
		rest := snippet[open+len(index.MarkOpen):]
		end := strings.Index(rest, index.MarkClose)
		if end < 0 {
			return append(out, seg{rest, hl})
		}
		out = append(out, seg{rest[:end], hl})
		snippet = rest[end+len(index.MarkClose):]
	}
	return out
}

func flattenMarkdown(s string) string {
	s = boldMarks.ReplaceAllString(s, "$1")
	return mdLinks.ReplaceAllString(s, "$1 ($2)")
}

func (m *Model) transcriptLines(width int) []tline {
	s, ok := m.current()
	if !ok || m.tr == nil || width <= timeWidth+whoWidth+4 {
		return nil
	}
	strip := m.strips[s.ID]
	key := fmt.Sprintf("%s|%d|%d|%d|%d|%q|%d", m.tr.id, m.tr.version, len(m.tr.turns), width, m.theme, m.query, len(strip.Kinds))
	c := m.render
	if c.key == key {
		return c.lines
	}
	if base := fmt.Sprintf("%s|%d|%d|%q", m.tr.id, width, m.theme, m.query); c.base != base {
		c.base, c.turns = base, map[int][]tline{}
	}
	out := m.transcriptHeader(s, strip, width)
	for i, tn := range m.tr.turns {
		lines, ok := c.turns[i]
		if !ok {
			lines = m.renderTurn(i, tn, width)
			c.turns[i] = lines
		}
		out = append(out, lines...)
	}
	c.key, c.lines = key, out
	return out
}

func (m *Model) transcriptHeader(s domain.Session, strip domain.Strip, width int) []tline {
	t := m.th()
	dim := fg(t.Dim)
	var out []tline
	for _, l := range strings.Split(ansi.Wrap(s.Title, width, ""), "\n") {
		out = append(out, tline{fg(t.Fg).Bold(true).Render(l), -1})
	}
	meta := []string{"project " + s.Project, "branch " + cmp.Or(s.Branch, "none"), "started " + s.Started.Local().Format("Jan 2, 15:04")}
	if len(strip.Kinds) > 0 {
		meta = append(meta, fmt.Sprintf("%d turns", len(strip.Kinds)))
	}
	if strip.Tokens > 0 {
		meta = append(meta, fmtTokens(strip.Tokens)+" tok")
	}
	meta = append(meta, fmtSize(s.SizeBytes))
	return append(out,
		tline{dim.Render(ansi.Truncate(strings.Join(meta, "  "), width, "…")), -1},
		tline{dim.Render("resume ") + fg(t.Code).Render("claude --resume "+s.ID), -1},
		tline{fg(t.Line).Render(strings.Repeat("─", width)), -1})
}

// renderTurn draws one turn; its lines are cached until the turn changes or is expanded.
func (m *Model) renderTurn(i int, tn domain.Turn, width int) []tline {
	t := m.th()
	dim := fg(t.Dim)
	var out []tline
	add := func(s string) { out = append(out, tline{s, i}) }
	textW := width - timeWidth - whoWidth
	indent := strings.Repeat(" ", timeWidth+whoWidth)
	when := ""
	if !tn.Time.IsZero() {
		when = tn.Time.Local().Format("15:04")
	}
	head := dim.Render(fit(when, timeWidth))
	open := m.tr.open[i]
	switch tn.Kind {
	case domain.KindYou, domain.KindClaude:
		if i > 0 {
			out = append(out, tline{"", -1})
		}
		who, st, text := "you", m.kindStyle(domain.KindYou), tn.Text
		if tn.Kind == domain.KindClaude {
			who, st, text = "claude", fg(t.Fg), flattenMarkdown(tn.Text)
		}
		for j, l := range strings.Split(ansi.Wrap(strings.TrimRight(text, "\n"), textW, ""), "\n") {
			prefix := indent
			if j == 0 {
				prefix = head + m.kindStyle(tn.Kind).Render(fit(who, whoWidth))
			}
			add(prefix + m.styleText(l, st, tn.Kind == domain.KindClaude))
		}
	case domain.KindThink:
		mark, body := "▸", "hidden, o shows it"
		if open {
			mark, body = "▾", tn.Text
		}
		italic := dim.Italic(true)
		for j, l := range strings.Split(ansi.Wrap(body, textW, ""), "\n") {
			prefix := indent
			if j == 0 {
				prefix = strings.Repeat(" ", timeWidth) + dim.Render(fit(mark+" think", whoWidth))
			}
			add(prefix + m.styleText(l, italic, false))
		}
	default:
		mark := "▸"
		if open {
			mark = "▾"
		}
		status, statusSt := tn.Status, fg(t.Dim)
		switch tn.Kind {
		case domain.KindEdit:
			status, statusSt = fmt.Sprintf("+%d -%d", tn.Added, tn.Remove), fg(t.Edit)
		case domain.KindError:
			statusSt = fg(t.Err)
		}
		argW := max(1, textW-ansi.StringWidth(status)-1)
		arg := fit(ansi.Truncate(tn.Arg, argW, "…"), argW)
		add(strings.Repeat(" ", timeWidth) + m.kindStyle(tn.Kind).Render(fit(mark+" "+toolLabel(tn.Tool), whoWidth-1)) + " " +
			m.styleText(arg, fg(t.Fg), false) + " " + statusSt.Render(status))
		if !open {
			return out
		}
		outLines := strings.Split(strings.TrimRight(tn.Output, "\n"), "\n")
		for j, l := range outLines {
			if j == maxOutputLines {
				add(indent + dim.Render(fmt.Sprintf("│ … %d more lines", len(outLines)-j)))
				break
			}
			st := dim
			if tn.Kind == domain.KindEdit && strings.HasPrefix(l, "+") {
				st = fg(t.Edit)
			} else if tn.Kind == domain.KindEdit && strings.HasPrefix(l, "-") {
				st = fg(t.Err)
			}
			add(indent + dim.Render("│ ") + m.styleText(ansi.Truncate(l, textW-2, "…"), st, false))
		}
	}
	return out
}

func (m *Model) transcriptPane(r rect) string {
	t := m.th()
	focused := m.pane == paneTranscript
	title := "[3] transcript"
	s, ok := m.current()
	if !ok || m.tr == nil {
		return m.box(r, title, "", []string{fg(t.Dim).Render("Nothing selected.")}, focused)
	}
	title += " ─ " + s.ID[:8]
	width := r.textW()
	lines := m.transcriptLines(width)
	switch {
	case m.tr.err != nil:
		lines = append(lines, tline{fg(t.Err).Render("couldn't read this session: " + m.tr.err.Error()), -1})
	case len(m.tr.turns) == 0 && !m.tr.done:
		lines = append(lines, tline{fg(t.Dim).Render("reading " + fmtSize(s.SizeBytes) + "…"), -1})
	case len(m.tr.turns) == 0:
		lines = append(lines, tline{fg(t.Dim).Render("No turns in this session."), -1})
	}
	rows := r.innerH()
	top := min(m.tr.scroll, max(0, len(lines)-rows))
	view := make([]string, 0, rows)
	markSt := fg(t.Dim)
	if focused {
		markSt = fg(t.Accent)
	}
	for i := top; i < len(lines) && len(view) < rows; i++ {
		mark := " "
		if lines[i].turn >= 0 && lines[i].turn == m.tr.cur {
			mark = markSt.Render("▌")
		}
		view = append(view, mark+lines[i].s)
	}
	footer := ""
	if !m.tr.done && len(m.tr.turns) > 0 {
		footer = fg(t.Dim).Render(fmt.Sprintf("loading, %d turns so far", len(m.tr.turns)))
	}
	return m.box(r, title, footer, view, focused)
}

func (m *Model) statusLine() string {
	t := m.th()
	bg := t.StatusBg
	base := fg(t.StatusFg)
	mode := viewNames[m.view]
	if m.searching {
		mode = "search"
	}
	chip := lipgloss.NewStyle().Background(t.Accent).Foreground(t.Bg).Bold(true)
	var total int64
	for _, s := range m.sessions {
		total += s.SizeBytes
	}
	mid := fmt.Sprintf(" %d sessions  %s  %d projects", len(m.sessions), fmtSize(total), len(m.projects))
	switch {
	case m.indexed():
		total := 0
		for _, h := range m.hits {
			total += h.Count
		}
		mid = fmt.Sprintf(" /%s  %d sessions  %d matches  %dms", m.query, len(m.visible()), total, m.searchTook.Milliseconds())
	case m.query != "":
		mid = fmt.Sprintf(" /%s  %d sessions match", m.query, len(m.visible()))
	}
	right := []seg{}
	if m.stripAt < len(m.sessions) {
		label := "strips"
		if m.idx != nil {
			label = "indexing"
		}
		right = append(right, seg{fmt.Sprintf("%s %d/%d  ", label, m.stripAt, len(m.sessions)), fg(t.Dim)})
	}
	rightW := 0
	for _, s := range right {
		rightW += ansi.StringWidth(s.s)
	}
	leftW := max(0, m.w-rightW)
	left := line(leftW, bg, seg{" " + mode + " ", chip}, seg{mid, base})
	if rightW > m.w {
		return left
	}
	return left + line(rightW, bg, right...)
}

func (m *Model) hintLine() string {
	t := m.th()
	if m.searching {
		return line(m.w, nil, seg{"/", fg(t.Accent)}, seg{m.query, fg(t.Fg)}, seg{"▌", fg(t.Accent)}, seg{"   enter keeps, esc cancels", fg(t.Dim)})
	}
	if m.msg != "" {
		st := fg(t.Fg)
		if m.msgErr {
			st = fg(t.Err)
		}
		return line(m.w, nil, seg{m.msg, st})
	}
	var segs []seg
	if m.view != viewMain {
		for _, h := range viewHintsFor(m.view) {
			segs = append(segs, seg{h.key + " ", fg(t.Accent)}, seg{h.label + "  ", fg(t.Dim)})
		}
		return line(m.w, nil, segs...)
	}
	if m.query != "" || m.projSel != 0 {
		what := "all projects"
		if m.query != "" {
			what = "clear search"
		}
		segs = append(segs, seg{"esc ", fg(t.Accent)}, seg{what + "  ", fg(t.Dim)})
	}
	for _, h := range hintsFor(m.pane) {
		segs = append(segs, seg{h.key + " ", fg(t.Accent)}, seg{h.label + "  ", fg(t.Dim)})
	}
	return line(m.w, nil, segs...)
}

func (m *Model) helpBox(r rect) string {
	t := m.th()
	var lines []string
	for _, b := range Keymap {
		keys := make([]string, len(b.keys))
		for i, k := range b.keys {
			keys[i] = display(k)
		}
		help := seg{b.help, fg(t.Fg)}
		if b.later != "" {
			help = seg{b.help + " (" + b.later + ")", fg(t.Dim)}
		}
		lines = append(lines, line(r.innerW(), nil, seg{fit(strings.Join(keys, " / "), 18), fg(t.Accent)}, help))
	}
	return m.box(r, "help ─ any key closes", "", lines, true)
}

func (m *Model) body() string {
	t := m.th()
	bodyH := max(0, m.h-2)
	full := rect{0, 0, m.w, bodyH}
	switch {
	case m.help:
		return m.helpBox(full)
	case !m.loaded:
		return m.box(full, "cm", "", []string{fg(t.Dim).Render("reading ~/.claude/projects…")}, true)
	case m.loadErr != nil:
		return m.box(full, "cm", "", []string{fg(t.Err).Render("couldn't list sessions: " + m.loadErr.Error())}, true)
	}
	if m.view != viewMain && m.cl != nil {
		return m.viewBox(full)
	}
	l := m.layout()
	var left string
	if l.proj.w > 0 {
		proj := m.box(l.proj, "[1] projects", "", m.projectLines(l.proj), m.pane == paneProjects)
		title := fmt.Sprintf("[2] sessions ─ %s ─ %d", cmp.Or(m.project(), "all"), len(m.visible()))
		sess := m.box(l.sess, title, m.legend(), m.sessionLines(l.sess), m.pane == paneSessions)
		left = lipgloss.JoinVertical(lipgloss.Left, proj, sess)
	}
	if l.tr.w == 0 {
		return left
	}
	tr := m.transcriptPane(l.tr)
	if left == "" {
		return tr
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, left, tr)
}

func (m *Model) View() tea.View {
	content := ""
	if m.w > 0 && m.h > 2 {
		content = lipgloss.JoinVertical(lipgloss.Left, m.body(), m.statusLine(), m.hintLine())
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.BackgroundColor = m.th().Bg
	v.ForegroundColor = m.th().Fg
	v.WindowTitle = "cm"
	return v
}
