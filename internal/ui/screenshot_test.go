package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/enumerate1/cm/internal/index"
	"github.com/enumerate1/cm/internal/store"
)

// screenshotTheme is the look of the README picture.
const screenshotTheme = "phosphor"

// TestScreenshot renders cm ui from invented demo sessions into docs/cm-ui.html; `make screenshot`
// turns that into docs/cm-ui.png for the README. Nothing from a real ~/.claude is used.
func TestScreenshot(t *testing.T) {
	out := os.Getenv("CM_SHOT")
	if out == "" {
		t.Skip("set CM_SHOT=<path of the html to write> (make screenshot does this)")
	}
	const cols, rows = 150, 40
	home := "/Users/demo"
	root := filepath.Join(t.TempDir(), "projects")
	// A fixed clock and time zone make the picture identical on every run, so git only sees real changes.
	local := time.Local
	time.Local = time.UTC
	defer func() { time.Local = local }()
	writeDemo(t, root, home, screenshotNow)

	st := &store.FS{Root: root, Home: home}
	x, err := index.Open(filepath.Join(t.TempDir(), "index.db"), st)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	m := New(st, x, filepath.Join(t.TempDir(), "ui.json"), Prefs{Theme: screenshotTheme})
	m.refresh, m.clock = 0, func() time.Time { return screenshotNow }
	m.Update(tea.WindowSizeMsg{Width: cols, Height: rows})
	drain(m, m.Init())
	press(m, "3", "j", "j", "j", "j", "j", "o", "j", "o") // expand the first edit and the failed test run

	page, err := toHTML(m.View().Content, Themes[m.theme])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
}

type demoTurn struct {
	kind, text, tool, arg, out string
	fail                       bool
}

// demoSeq numbers the demo sessions so their ids are the same on every run.
var demoSeq int

var screenshotNow = time.Date(2026, 11, 28, 13, 8, 0, 0, time.UTC)

var demoProjects = []string{"notes-app", "recipe-site", "go-cli", "dotfiles", "photo-blog", "weather-bot"}

var demoTitles = []string{
	"Speed up image resize, 480 ms to 120 ms",
	"Add dark mode to the settings page",
	"Fix the flaky login test on CI",
	"Write the README for the CLI",
	"Move config from YAML to TOML",
	"Retry forecast fetches with backoff",
	"Paginate the recipe list",
	"Zsh prompt shows the git branch",
	"Export notes as Markdown",
	"Cache weather results for 10 minutes",
	"Add a --json flag to every command",
	"Lazy-load photos below the fold",
}

func writeDemo(t *testing.T, root, home string, now time.Time) {
	t.Helper()
	rich := []demoTurn{
		{kind: "u", text: "tags with capital letters disappear from the tag filter"},
		{kind: "a", text: "Let me find where tags are matched."},
		{kind: "t", tool: "Grep", arg: `{"pattern":"filterByTag","path":"` + home + `/code/notes-app/src"}`, out: "src/tags.ts:14:export function filterByTag(notes, tag) {"},
		{kind: "t", tool: "Read", arg: `{"file_path":"` + home + `/code/notes-app/src/tags.ts"}`, out: "export function filterByTag(notes, tag) {\n  return notes.filter(n => n.tags.includes(tag))\n}"},
		{kind: "a", text: "The filter compares tags exactly, so `Travel` never matches `travel`. I'll compare them in lower case."},
		{kind: "e", tool: "Edit", arg: `{"file_path":"` + home + `/code/notes-app/src/tags.ts","old_string":"  return notes.filter(n => n.tags.includes(tag))","new_string":"  const want = tag.toLowerCase()\n  return notes.filter(n => n.tags.some(t => t.toLowerCase() === want))"}`},
		{kind: "t", tool: "Bash", arg: `{"command":"npm test -- tags"}`, out: "FAIL src/tags.test.ts\n  expected 2 notes, got 3", fail: true},
		{kind: "a", text: "One test expected the old behaviour; it now finds the third note tagged `TRAVEL`. Updating the expectation."},
		{kind: "e", tool: "Edit", arg: `{"file_path":"` + home + `/code/notes-app/src/tags.test.ts","old_string":"expect(found).toHaveLength(2)","new_string":"expect(found).toHaveLength(3)"}`},
		{kind: "t", tool: "Bash", arg: `{"command":"npm test -- tags"}`, out: "PASS src/tags.test.ts (4 tests)"},
		{kind: "a", text: "Fixed. Tag filtering ignores case now, and the tests pass."},
		{kind: "u", text: "ok, also trim spaces around tags"},
	}
	writeSession(t, root, home, "notes-app", "Tag filter ignores tags with capital letters", rich, now.Add(-3*time.Minute))

	r := rand.New(rand.NewPCG(7, 11))
	for i, title := range demoTitles {
		var turns []demoTurn
		n := 12 + r.IntN(70)
		for j := range n {
			switch p := r.Float64(); {
			case j == 0 || p < 0.12:
				turns = append(turns, demoTurn{kind: "u", text: "next step"})
			case p < 0.35:
				turns = append(turns, demoTurn{kind: "a", text: "Done; running the tests."})
			case p < 0.55:
				turns = append(turns, demoTurn{kind: "e", tool: "Edit", arg: `{"file_path":"src/main.go","old_string":"a","new_string":"b"}`})
			default:
				turns = append(turns, demoTurn{kind: "t", tool: "Bash", arg: `{"command":"make test"}`, out: "ok", fail: p > 0.95})
			}
		}
		ago := time.Duration(i+1) * time.Duration(3+r.IntN(20)) * time.Hour
		writeSession(t, root, home, demoProjects[(i+1)%len(demoProjects)], title, turns, now.Add(-ago))
	}
}

func writeSession(t *testing.T, root, home, project, title string, turns []demoTurn, at time.Time) {
	t.Helper()
	cwd := filepath.Join(home, "code", project)
	dir := filepath.Join(root, strings.ReplaceAll(cwd, "/", "-"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	demoSeq++
	id := fmt.Sprintf("%08x-0000-4000-8000-%012x", demoSeq*7919, demoSeq)
	var b strings.Builder
	line := func(v any) {
		raw, _ := json.Marshal(v)
		b.Write(raw)
		b.WriteByte('\n')
	}
	ts := at.Add(-time.Duration(len(turns)) * 40 * time.Second)
	stamp := func() string { ts = ts.Add(40 * time.Second); return ts.UTC().Format(time.RFC3339Nano) }
	for i, tn := range turns {
		switch tn.kind {
		case "u":
			line(map[string]any{"type": "user", "cwd": cwd, "gitBranch": "main", "version": "2.1.100", "timestamp": stamp(), "message": map[string]any{"role": "user", "content": tn.text}})
		case "a":
			line(map[string]any{"type": "assistant", "timestamp": stamp(), "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": tn.text}}}})
		default:
			id := fmt.Sprintf("tool%d", i)
			line(map[string]any{"type": "assistant", "timestamp": stamp(), "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": id, "name": tn.tool, "input": json.RawMessage(tn.arg)}}}})
			line(map[string]any{"type": "user", "timestamp": stamp(), "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": tn.fail, "content": cmp.Or(tn.out, "ok")}}}})
		}
	}
	line(map[string]any{"type": "ai-title", "aiTitle": title})
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

var sgr = regexp.MustCompile(`\x1b\[([0-9;:]*)m`)

type cellStyle struct {
	fg, bg                  string
	bold, italic, underline bool
}

func (s cellStyle) css() string {
	var parts []string
	if s.fg != "" {
		parts = append(parts, "color:"+s.fg)
	}
	if s.bg != "" {
		parts = append(parts, "background:"+s.bg)
	}
	if s.bold {
		parts = append(parts, "font-weight:700")
	}
	if s.italic {
		parts = append(parts, "font-style:italic")
	}
	if s.underline {
		parts = append(parts, "text-decoration:underline")
	}
	return strings.Join(parts, ";")
}

// apply reads one SGR sequence. Only 24-bit colours are understood; anything else is reported so the
// picture never silently loses colour.
func apply(s cellStyle, params string) (cellStyle, error) {
	if params == "" {
		return cellStyle{}, nil
	}
	p := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case "0":
			s = cellStyle{}
		case "1":
			s.bold = true
		case "3":
			s.italic = true
		case "4":
			s.underline = true
		case "22":
			s.bold = false
		case "23":
			s.italic = false
		case "24":
			s.underline = false
		case "39":
			s.fg = ""
		case "49":
			s.bg = ""
		case "38", "48":
			if i+4 >= len(p) || p[i+1] != "2" {
				return s, fmt.Errorf("colour code %q isn't 24-bit; teach toHTML about it", params)
			}
			{
				rgb := make([]int, 3)
				for k := range 3 {
					rgb[k], _ = strconv.Atoi(p[i+2+k]) // a malformed channel reads as 0
				}
				c := fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
				if p[i] == "38" {
					s.fg = c
				} else {
					s.bg = c
				}
				i += 4
			}
		default:
			if n, err := strconv.Atoi(p[i]); err == nil && (n >= 30 && n <= 37 || n >= 40 && n <= 47 || n >= 90 && n <= 97 || n >= 100 && n <= 107) {
				return s, fmt.Errorf("basic colour code %q; teach toHTML about it", params)
			}
		}
	}
	return s, nil
}

func hex(c interface{ RGBA() (r, g, b, a uint32) }) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

func toHTML(frame string, th Theme) (string, error) {
	var body strings.Builder
	var cur cellStyle
	open := false
	for _, ln := range strings.Split(frame, "\n") {
		last := 0
		for _, loc := range sgr.FindAllStringSubmatchIndex(ln, -1) {
			if text := ln[last:loc[0]]; text != "" {
				body.WriteString(html.EscapeString(text))
			}
			if open {
				body.WriteString("</span>")
				open = false
			}
			var err error
			if cur, err = apply(cur, ln[loc[2]:loc[3]]); err != nil {
				return "", err
			}
			if css := cur.css(); css != "" {
				body.WriteString(`<span style="` + css + `">`)
				open = true
			}
			last = loc[1]
		}
		body.WriteString(html.EscapeString(ln[last:]))
		if open {
			body.WriteString("</span>")
			open = false
		}
		cur = cellStyle{}
		body.WriteByte('\n')
	}
	return `<!doctype html><html><head><meta charset="utf-8"><title>cm ui</title><style>
html,body{margin:0;background:#0d0e11}
.win{display:inline-block;margin:28px;border-radius:12px;overflow:hidden;box-shadow:0 24px 64px rgba(0,0,0,.55);border:1px solid #2a2d35}
.bar{height:30px;background:#1c1e24;display:flex;align-items:center;gap:8px;padding:0 14px}
.bar i{width:12px;height:12px;border-radius:50%;display:inline-block}
pre{margin:0;padding:14px 16px;background:` + hex(th.Bg) + `;color:` + hex(th.Fg) + `;font:13px/1.32 "SF Mono",Menlo,monospace;letter-spacing:0}
</style></head><body><div class="win"><div class="bar"><i style="background:#ff5f57"></i><i style="background:#febc2e"></i><i style="background:#28c840"></i></div><pre>` + body.String() + `</pre></div></body></html>
`, nil
}
