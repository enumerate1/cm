package store

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/enumerate1/cm/internal/domain"
)

// fileTranscript streams one session file. It is used from one goroutine at a time.
type fileTranscript struct {
	fh     *os.File
	r      *bufio.Reader
	home   string
	count  int            // turns handed out so far
	toolAt map[string]int // tool_use id -> turn index, to attach results that come later
	tools  map[int]domain.Turn
}

func (f *FS) Open(s domain.Session) (Transcript, error) {
	fh, err := os.Open(s.Path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", s.ID, err)
	}
	return &fileTranscript{fh: fh, r: bufio.NewReaderSize(fh, readerBuffer), home: f.Home, toolAt: map[string]int{}, tools: map[int]domain.Turn{}}, nil
}

func (t *fileTranscript) Close() error { return t.fh.Close() }

func (t *fileTranscript) Next(n int) (Page, error) {
	var page Page
	patched := map[int]bool{}
	for len(page.Turns) < n {
		line, err := t.r.ReadBytes('\n')
		if len(line) > 0 {
			t.consume(line, &page, patched)
		}
		if errors.Is(err, io.EOF) {
			page.Done = true
			break
		}
		if err != nil {
			return page, fmt.Errorf("read transcript: %w", err)
		}
	}
	for i := range patched {
		page.Patches = append(page.Patches, Patch{Index: i, Turn: t.tools[i]})
	}
	return page, nil
}

func (t *fileTranscript) add(page *Page, turn domain.Turn) int {
	page.Turns = append(page.Turns, turn)
	t.count++
	return t.count - 1
}

func (t *fileTranscript) consume(line []byte, page *Page, patched map[int]bool) {
	walk(line, func(ev event) {
		switch ev.kind {
		case evYou:
			t.add(page, domain.Turn{Kind: domain.KindYou, Time: ev.at, Text: ev.text})
		case evClaude:
			t.add(page, domain.Turn{Kind: domain.KindClaude, Time: ev.at, Text: ev.text})
		case evThink:
			t.add(page, domain.Turn{Kind: domain.KindThink, Time: ev.at, Text: clip(ev.text, maxThinking)})
		case evToolUse:
			turn := domain.Turn{Kind: domain.KindTool, Time: ev.at, Tool: ev.tool, Arg: toolArg(t.home, ev.input)}
			if editTools[ev.tool] {
				turn.Kind = domain.KindEdit
				turn.Output, turn.Added, turn.Remove = editDiff(ev.input)
			}
			i := t.add(page, turn)
			t.toolAt[ev.id] = i
			t.tools[i] = turn
		case evToolResult:
			i, ok := t.toolAt[ev.id]
			if !ok {
				return
			}
			turn := t.tools[i]
			if ev.isError {
				turn.Kind, turn.Status = domain.KindError, "error"
			}
			if turn.Kind != domain.KindEdit {
				turn.Output = clip(resultText(ev.content), maxToolOutput)
			}
			t.tools[i] = turn
			t.setTurn(page, i, turn, patched)
		}
	})
}

// setTurn updates a tool turn in place when it is on this page, or records a patch for an earlier one.
func (t *fileTranscript) setTurn(page *Page, i int, turn domain.Turn, patched map[int]bool) {
	first := t.count - len(page.Turns)
	if i >= first {
		page.Turns[i-first] = turn
		return
	}
	patched[i] = true
}
