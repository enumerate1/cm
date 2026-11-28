package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enumerate1/cm/internal/domain"
)

const (
	mainID    = "11111111-1111-4111-8111-111111111111"
	renamedID = "22222222-2222-4222-8222-222222222222"
)

func fixtures() *FS { return &FS{Root: "../../testdata/projects", Home: "/tmp"} }

func session(t *testing.T, id string) domain.Session {
	t.Helper()
	list, err := fixtures().List()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("session %s not listed", id)
	return domain.Session{}
}

func TestListSkipsNonSessionFilesAndSubagents(t *testing.T) {
	list, err := fixtures().List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d sessions, want 2", len(list))
	}
}

// File times are set here, not taken from testdata, because a git checkout resets them.
func TestListShowsMostRecentlyUpdatedFirst(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "-tmp-demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	older, newer := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	for id, at := range map[string]time.Time{mainID: newer, renamedID: older} {
		p := filepath.Join(dir, id+".jsonl")
		if err := os.WriteFile(p, []byte(`{"type":"user","message":{"content":"hi"}}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	list, err := (&FS{Root: root}).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != mainID {
		t.Fatalf("got %+v", list)
	}
}

func TestListReadsTitleProjectBranchAndVersionFromHeadAndTail(t *testing.T) {
	s := session(t, mainID)
	want := domain.Session{Title: "Parser tail fix", Project: "demo", Cwd: "/tmp/demo", Branch: "fix/parser", Version: "2.1.332"}
	if s.Title != want.Title || s.Project != want.Project || s.Cwd != want.Cwd || s.Branch != want.Branch || s.Version != want.Version {
		t.Fatalf("got %+v", s)
	}
	if s.Started.IsZero() {
		t.Fatal("started not read")
	}
}

func TestListPrefersYourTitleOverGeneratedOnes(t *testing.T) {
	if got := session(t, renamedID).Title; got != "My own title" {
		t.Fatalf("got %q", got)
	}
}

func TestStripMarksFailedToolCallsAndSkipsInjectedText(t *testing.T) {
	strip, err := fixtures().Strip(session(t, mainID))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, k := range strip.Kinds {
		b.WriteByte(byte(k))
	}
	// your prompt, Claude's text, the failed bash, the edit, Claude's last reply
	if got := b.String(); got != "uaxea" {
		t.Fatalf("kinds %q, want uaxea", got)
	}
	if strip.Tokens != 138 {
		t.Fatalf("tokens %d, want 138", strip.Tokens)
	}
}

func TestTranscriptPagesPatchEarlierToolCalls(t *testing.T) {
	tr, err := fixtures().Open(session(t, mainID))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	var turns []domain.Turn
	first, err := tr.Next(2)
	if err != nil {
		t.Fatal(err)
	}
	turns = append(turns, first.Turns...)
	if first.Done {
		t.Fatal("first page should not be the last")
	}
	for {
		page, err := tr.Next(2)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range page.Patches {
			turns[p.Index] = p.Turn
		}
		turns = append(turns, page.Turns...)
		if page.Done {
			break
		}
	}

	var kinds strings.Builder
	for _, tn := range turns {
		kinds.WriteByte(byte(tn.Kind))
	}
	if got := kinds.String(); got != "uhaxea" {
		t.Fatalf("kinds %q, want uhaxea", got)
	}
	bash := turns[3]
	if bash.Tool != "Bash" || bash.Arg != "go test ./..." || bash.Status != "error" || bash.Output != "exit 1" {
		t.Fatalf("bash turn %+v", bash)
	}
	edit := turns[4]
	if edit.Arg != "~/demo/parse.go" || edit.Added != 3 || edit.Remove != 2 || !strings.Contains(edit.Output, "+c") {
		t.Fatalf("edit turn %+v", edit)
	}
}
