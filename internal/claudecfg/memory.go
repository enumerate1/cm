package claudecfg

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	BytesPerToken = 4    // rough; shown as ~tokens
	TokenBudget   = 4000 // per file; more than this is flagged
	maxImportHops = 5    // Claude Code follows @imports this deep
)

// MemoryFile is one instruction file Claude reads at the start of a session in a project.
type MemoryFile struct {
	Path    string // absolute; the UI shortens it for display
	Scope   string // user, import, folder, project, local or auto memory
	Tokens  int
	Missing bool
	Problem string // broken @import, over budget
	depth   int
}

// ProjectRef is where a project's sessions ran.
type ProjectRef struct {
	Name string
	Cwd  string // absolute
	Dir  string // the folder name under ~/.claude/projects
}

type ProjectMemory struct {
	Project ProjectRef
	Files   []MemoryFile
}

// Total is the rough token cost before the first prompt.
func (p ProjectMemory) Total() int {
	n := 0
	for _, f := range p.Files {
		n += f.Tokens
	}
	return n
}

// Memory lists, for each project, the files loaded in order: your CLAUDE.md and its imports, then
// CLAUDE.md and CLAUDE.local.md from the top folder down to the project, then the project's auto
// memory. A project without its own CLAUDE.md gets a missing row, so the gap is visible.
func Memory(home string, projects []ProjectRef) []ProjectMemory {
	out := make([]ProjectMemory, 0, len(projects))
	for _, p := range projects {
		pm := ProjectMemory{Project: p}
		add := func(path, scope string) bool {
			files, ok := load(home, path, scope, 0, map[string]bool{})
			pm.Files = append(pm.Files, files...)
			return ok
		}
		add(filepath.Join(home, ".claude", "CLAUDE.md"), "user")
		hasOwn := false
		for _, dir := range ancestors(p.Cwd) {
			scope := "folder"
			if dir == p.Cwd {
				scope = "project"
			}
			if add(filepath.Join(dir, "CLAUDE.md"), scope) && dir == p.Cwd {
				hasOwn = true
			}
			add(filepath.Join(dir, "CLAUDE.local.md"), "local")
		}
		if !hasOwn {
			pm.Files = append(pm.Files, MemoryFile{Path: filepath.Join(p.Cwd, "CLAUDE.md"), Scope: "project", Missing: true})
		}
		add(filepath.Join(home, ".claude", "projects", p.Dir, "memory", "MEMORY.md"), "auto memory")
		out = append(out, pm)
	}
	return out
}

// ancestors runs from the top folder down to dir, skipping the filesystem root.
func ancestors(dir string) []string {
	var out []string
	for d := filepath.Clean(dir); d != filepath.Dir(d); d = filepath.Dir(d) {
		out = append([]string{d}, out...)
	}
	return out
}

// load reads one file and, recursively, the files it @imports. It reports whether the file exists.
func load(home, path, scope string, depth int, seen map[string]bool) ([]MemoryFile, bool) {
	if seen[path] {
		return nil, true
	}
	seen[path] = true
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	f := MemoryFile{Path: path, Scope: scope, depth: depth}
	if err != nil {
		f.Problem = "can't read: " + err.Error()
		return []MemoryFile{f}, true
	}
	f.Tokens = len(b) / BytesPerToken
	if f.Tokens > TokenBudget {
		f.Problem = "over budget"
	}
	out := []MemoryFile{f}
	if depth >= maxImportHops {
		return out, true
	}
	for _, imp := range imports(b) {
		target := imp
		switch {
		case strings.HasPrefix(target, "~/"):
			target = filepath.Join(home, target[2:])
		case !filepath.IsAbs(target):
			target = filepath.Join(filepath.Dir(path), target)
		}
		files, ok := load(home, target, "import", depth+1, seen)
		if !ok {
			out[0].Problem = cmp.Or(out[0].Problem, "broken @"+imp)
			continue
		}
		out = append(out, files...)
	}
	return out, true
}

// imports finds @path lines outside fenced code blocks.
func imports(b []byte) []string {
	var out []string
	inFence := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(line, "@") {
			continue
		}
		if p := strings.Fields(line[1:]); len(p) > 0 {
			out = append(out, p[0])
		}
	}
	return out
}
