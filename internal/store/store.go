// Package store reads Claude Code sessions from ~/.claude/projects. It never writes there.
package store

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/enumerate1/cm/internal/domain"
)

// Store is how the UI reads sessions; the fs store reads real files, tests use a fake.
type Store interface {
	List() ([]domain.Session, error)
	Strip(s domain.Session) (domain.Strip, error)
	Open(s domain.Session) (Transcript, error)
}

// Transcript hands out a session's turns a page at a time.
type Transcript interface {
	Next(n int) (Page, error)
	Close() error
}

// Page is the next batch of turns. Patches update turns from earlier pages, for example a tool
// call whose error result arrived later in the file.
type Page struct {
	Turns   []domain.Turn
	Patches []Patch
	Done    bool
}

type Patch struct {
	Index int
	Turn  domain.Turn
}

const (
	headBytes    = 64 * 1024
	headMaxBytes = 1024 * 1024 // when the first prompt sits behind a big snapshot record
	tailBytes    = 64 * 1024
	listWorkers  = 8
	readerBuffer = 1024 * 1024
)

// FS reads sessions from a projects directory, normally ~/.claude/projects.
type FS struct {
	Root string
	Home string // shown as ~ in paths

	mu      sync.Mutex
	summary map[string]domain.Session // by id; reused while size and mtime are unchanged
}

func NewFS(home string) *FS {
	return &FS{Root: filepath.Join(home, ".claude", "projects"), Home: home}
}

type file struct{ id, dir, path string }

func (f *FS) files() ([]file, error) {
	dirs, err := os.ReadDir(f.Root)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Root, err)
	}
	var out []file
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(f.Root, d.Name()))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", d.Name(), err)
		}
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name(), ".jsonl")
			if ok && !e.IsDir() && sessionID.MatchString(id) {
				out = append(out, file{id: id, dir: d.Name(), path: filepath.Join(f.Root, d.Name(), e.Name())})
			}
		}
	}
	return out, nil
}

// List reads only the start and end of each file, so it stays fast however big the sessions get.
func (f *FS) List() ([]domain.Session, error) {
	files, err := f.files()
	if err != nil {
		return nil, err
	}
	out := make([]domain.Session, len(files))
	errs := make([]error, len(files))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range listWorkers {
		wg.Go(func() {
			for i := range jobs {
				out[i], errs[i] = f.summarize(files[i])
			}
		})
	}
	for i := range files {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

// summarize returns the remembered summary when the file hasn't changed, so a refresh costs one
// stat per session.
func (f *FS) summarize(fl file) (domain.Session, error) {
	st, err := os.Stat(fl.path)
	if err != nil {
		return domain.Session{}, fmt.Errorf("stat %s: %w", fl.id, err)
	}
	f.mu.Lock()
	prev, ok := f.summary[fl.id]
	f.mu.Unlock()
	if ok && prev.SizeBytes == st.Size() && prev.Updated.Equal(st.ModTime()) {
		return prev, nil
	}
	s, err := f.read(fl, st)
	if err != nil {
		return s, err
	}
	f.mu.Lock()
	if f.summary == nil {
		f.summary = map[string]domain.Session{}
	}
	f.summary[fl.id] = s
	f.mu.Unlock()
	return s, nil
}

func (f *FS) read(fl file, st os.FileInfo) (domain.Session, error) {
	s := domain.Session{ID: fl.id, Path: fl.path, SizeBytes: st.Size(), Updated: st.ModTime()}
	// A title you set (/rename) beats the one Claude generated, which beats your first prompt.
	var prompt, customTitle, aiTitle string
	for _, size := range []int{headBytes, headMaxBytes} {
		lines, err := readSlice(fl.path, 0, size)
		if err != nil {
			return s, fmt.Errorf("read %s: %w", fl.id, err)
		}
		for _, l := range lines {
			r, ok := parseRecord(l)
			if !ok {
				continue
			}
			if s.Cwd == "" && r.Cwd != "" {
				s.Cwd = r.Cwd
			}
			if s.Started.IsZero() && r.Timestamp != "" {
				s.Started = parseTime(r.Timestamp)
			}
			if prompt == "" {
				prompt = userText(r)
			}
		}
		if prompt != "" || st.Size() <= int64(size) {
			break
		}
	}
	tail, err := readSlice(fl.path, max(0, st.Size()-tailBytes), tailBytes)
	if err != nil {
		return s, fmt.Errorf("read %s: %w", fl.id, err)
	}
	for _, l := range tail {
		r, ok := parseRecord(l)
		if !ok {
			continue
		}
		if r.CustomTitle != "" {
			customTitle = r.CustomTitle
		}
		if r.AITitle != "" {
			aiTitle = r.AITitle
		}
		if r.GitBranch != "" {
			s.Branch = r.GitBranch
		}
		if r.Version != "" {
			s.Version = r.Version
		}
		if s.Cwd == "" && r.Cwd != "" {
			s.Cwd = r.Cwd
		}
	}
	s.Title = cmp.Or(customTitle, aiTitle, prompt, "(no prompt)")
	s.Title = clip(strings.Join(strings.Fields(s.Title), " "), maxArg)
	s.Project = projectName(s.Cwd, fl.dir)
	return s, nil
}

// readSlice reads up to n bytes from offset and splits them into lines. The first and last line of
// a slice can be cut; the caller's JSON parse drops those.
func readSlice(path string, offset int64, n int) ([][]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	buf := make([]byte, n)
	got, err := fh.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return bytes.Split(buf[:got], []byte("\n")), nil
}

// Strip reads the whole file once to get each turn's kind.
func (f *FS) Strip(s domain.Session) (domain.Strip, error) {
	_, strip, _, err := f.scan(s, 0, domain.Strip{}, false)
	return strip, err
}
