package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enumerate1/cm/internal/domain"
	"github.com/enumerate1/cm/internal/store"
)

const mainID = "11111111-1111-4111-8111-111111111111"

// copyFixtures puts the testdata sessions in a temp dir so a test can append to them.
func copyFixtures(t *testing.T) *store.FS {
	t.Helper()
	root := t.TempDir()
	src := "../../testdata/projects/-tmp-demo"
	dst := filepath.Join(root, "-tmp-demo")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &store.FS{Root: root, Home: "/tmp"}
}

func openTest(t *testing.T, fs *store.FS) (*Index, []domain.Session) {
	t.Helper()
	x, err := Open(filepath.Join(t.TempDir(), "index.db"), fs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	list, err := fs.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range x.Sync(list) {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	return x, list
}

func TestSearchFindsPromptsRepliesAndToolOutputByPrefix(t *testing.T) {
	x, _ := openTest(t, copyFixtures(t))
	for _, q := range []string{"parser", "pars", "exit", "Looking", "go test"} {
		hits, err := x.Search(q)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 1 || hits[0].SessionID != mainID {
			t.Errorf("%q: got %+v", q, hits)
		}
	}
}

func TestSearchNeedsEveryWordAndTreatsOperatorsAsText(t *testing.T) {
	x, _ := openTest(t, copyFixtures(t))
	hits, err := x.Search("parser nowhere")
	if err != nil || len(hits) != 0 {
		t.Fatalf("got %+v err %v", hits, err)
	}
	if _, err := x.Search(`fix" OR "hello NEAR(`); err != nil {
		t.Fatalf("operators should be plain text: %v", err)
	}
}

func TestSearchMarksTheMatchInTheSnippet(t *testing.T) {
	x, _ := openTest(t, copyFixtures(t))
	hits, err := x.Search("parser")
	if err != nil || len(hits) == 0 {
		t.Fatalf("got %+v err %v", hits, err)
	}
	if !strings.Contains(hits[0].Snippet, MarkOpen+"parser"+MarkClose) {
		t.Fatalf("snippet %q", hits[0].Snippet)
	}
}

func TestStripsSurviveReopening(t *testing.T) {
	fs := copyFixtures(t)
	path := filepath.Join(t.TempDir(), "index.db")
	x, err := Open(path, fs)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := fs.List()
	x.Sync(list)
	x.Close()

	x, err = Open(path, fs)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	strips, err := x.Strips()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(strips[mainID].Kinds); got != "uaxea" {
		t.Fatalf("strip %q, want uaxea", got)
	}
	for _, r := range x.Sync(list) {
		if r.Changed {
			t.Fatalf("%s re-indexed although unchanged", r.ID)
		}
	}
}

func TestGrownSessionIsIndexedFromWhereItLeftOff(t *testing.T) {
	fs := copyFixtures(t)
	x, list := openTest(t, fs)
	before, _ := x.Count()

	var s domain.Session
	for _, l := range list {
		if l.ID == mainID {
			s = l
		}
	}
	f, err := os.OpenFile(s.Path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"user","message":{"content":"zebra crossing"}}` + "\n" + `{"type":"user","message":{"content":"half written`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	list, _ = fs.List()
	x.Sync(list)
	after, _ := x.Count()
	if after != before+1 {
		t.Fatalf("entries %d -> %d, want one more (the half-written line waits)", before, after)
	}
	if hits, _ := x.Search("zebra"); len(hits) != 1 {
		t.Fatalf("new prompt not searchable: %+v", hits)
	}
}

// A tool call indexed in one sync whose error arrives in the next must still turn red, without the
// file being read again from the start.
func TestStripContinuesAcrossSyncs(t *testing.T) {
	fs := copyFixtures(t)
	x, list := openTest(t, fs)
	var s domain.Session
	for _, l := range list {
		if l.ID == mainID {
			s = l
		}
	}
	appendLines := func(lines ...string) {
		t.Helper()
		f, err := os.OpenFile(s.Path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		list, _ = fs.List()
		x.Sync(list)
	}
	appendLines(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"late","name":"Bash","input":{"command":"make"}}]}}`)
	appendLines(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"late","is_error":true,"content":"boom"}]}}`)

	strips, err := x.Strips()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(strips[mainID].Kinds); got != "uaxeax" {
		t.Fatalf("strip %q, want uaxeax (the appended call failed)", got)
	}
}

func TestDeletedSessionsArePruned(t *testing.T) {
	x, _ := openTest(t, copyFixtures(t))
	if err := x.Prune(map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if n, _ := x.Count(); n != 0 {
		t.Fatalf("%d entries left", n)
	}
}
