// Package live is the only place cm ui runs commands: claude agents, claude mcp list, claude --version,
// ps, and (only when asked) npm view. Everything here reads; nothing changes state.
package live

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Runner runs a command and returns its stdout; tests swap in canned output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Exec is the real Runner.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, firstLine(ee.Stderr))
		}
		return out, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

func firstLine(b []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return line
}

const (
	cmdTimeout = 20 * time.Second
	mcpTimeout = 90 * time.Second // claude mcp list connects to every server
	bytesPerMB = 1 << 20
)

type Live struct {
	Home string
	Run  Runner
}

func New(home string) *Live { return &Live{Home: home, Run: Exec} }

// Values of Session.Status, Session.Kind and MCPServer.Status, as claude reports them.
const (
	StatusBusy     = "busy"
	StatusIdle     = "idle"
	KindBackground = "background"

	MCPConnected  = "connected"
	MCPNeedsLogin = "needs login"
	MCPFailed     = "failed"
	MCPUnknown    = "unknown"
)

// Session is one running Claude Code process.
type Session struct {
	PID     int
	ID      string // session id, matches a transcript file
	Name    string
	Kind    string // interactive or background
	Status  string // busy or idle
	Cwd     string
	Version string // the Claude Code binary this process started with
	Started time.Time
	RSSMB   int
	CPU     float64
}

type agent struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Cwd       string `json:"cwd"`
	StartedAt int64  `json:"startedAt"`
}

// Sessions joins claude agents --json with ps for memory and CPU, and each process's registry file
// for the version it started with.
func (l *Live) Sessions(ctx context.Context) ([]Session, error) {
	ctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()
	out, err := l.Run(ctx, "claude", "agents", "--json")
	if err != nil {
		return nil, err
	}
	var agents []agent
	if err := json.Unmarshal(out, &agents); err != nil {
		return nil, fmt.Errorf("read claude agents --json: %w", err)
	}
	usage, err := l.usage(ctx, agents)
	if err != nil {
		return nil, err
	}
	sessions := make([]Session, 0, len(agents))
	for _, a := range agents {
		u := usage[a.PID]
		sessions = append(sessions, Session{
			PID: a.PID, ID: a.SessionID, Name: cmp.Or(a.Name, shortID(a.SessionID), strconv.Itoa(a.PID)), Kind: a.Kind, Status: a.Status,
			Cwd: a.Cwd, Version: l.registryVersion(a.PID), Started: time.UnixMilli(a.StartedAt), RSSMB: u.rssMB, CPU: u.cpu,
		})
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if (sessions[i].Status == StatusBusy) != (sessions[j].Status == StatusBusy) {
			return sessions[i].Status == StatusBusy
		}
		return sessions[i].Started.After(sessions[j].Started)
	})
	return sessions, nil
}

type procUsage struct {
	rssMB int
	cpu   float64
}

func (l *Live) usage(ctx context.Context, agents []agent) (map[int]procUsage, error) {
	out := map[int]procUsage{}
	if len(agents) == 0 {
		return out, nil
	}
	pids := make([]string, len(agents))
	for i, a := range agents {
		pids[i] = strconv.Itoa(a.PID)
	}
	// ps exits 1 when one of the pids has just ended; the rows it did print are still right.
	raw, err := l.Run(ctx, "ps", "-o", "pid=,pcpu=,rss=", "-p", strings.Join(pids, ","))
	if err != nil && len(raw) == 0 {
		return out, nil
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		cpu, err2 := strconv.ParseFloat(f[1], 64)
		rss, err3 := strconv.Atoi(f[2])
		if err1 == nil && err2 == nil && err3 == nil {
			out[pid] = procUsage{rssMB: rss * 1024 / bytesPerMB, cpu: cpu}
		}
	}
	return out, nil
}

// registryVersion reads ~/.claude/sessions/<pid>.json only. The <pid>.<hash>.key files beside it
// hold secrets and are never opened.
func (l *Live) registryVersion(pid int) string {
	b, err := os.ReadFile(filepath.Join(l.Home, ".claude", "sessions", strconv.Itoa(pid)+".json"))
	if err != nil {
		return ""
	}
	var reg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &reg) != nil {
		return ""
	}
	return reg.Version
}

// MCPServer is one server as claude mcp list reports it. Commands and URLs are left out: they can
// carry credentials.
type MCPServer struct {
	Name   string
	Scope  string // user, project, plugin or claude.ai
	Type   string // stdio, http or sse
	Status string // connected, needs login, failed or unknown
	Detail string // why it failed
}

var mcpLine = regexp.MustCompile(` - [✔✘!] `)

func (l *Live) MCP(ctx context.Context, userServers map[string]bool) ([]MCPServer, error) {
	ctx, cancel := context.WithTimeout(ctx, mcpTimeout)
	defer cancel()
	out, err := l.Run(ctx, "claude", "mcp", "list")
	if err != nil {
		return nil, err
	}
	return parseMCP(string(out), userServers), nil
}

func parseMCP(out string, userServers map[string]bool) []MCPServer {
	var servers []MCPServer
	for line := range strings.SplitSeq(out, "\n") {
		if !mcpLine.MatchString(line) {
			continue
		}
		name, _, _ := strings.Cut(line, ": ")
		tail := line[strings.LastIndex(line, " - ")+3:]
		s := MCPServer{Name: name, Type: "stdio", Status: MCPUnknown}
		switch {
		case strings.Contains(line, "(HTTP)"):
			s.Type = "http"
		case strings.Contains(line, "(SSE)"):
			s.Type = "sse"
		}
		switch {
		case strings.HasPrefix(tail, "✔"):
			s.Status = MCPConnected
		case strings.HasPrefix(tail, "!"):
			s.Status = MCPNeedsLogin
		case strings.HasPrefix(tail, "✘"):
			s.Status = MCPFailed
			if _, why, ok := strings.Cut(tail, "—"); ok {
				s.Detail = strings.TrimSpace(why)
			}
		}
		switch {
		case userServers[name]:
			s.Scope = "user"
		case strings.HasPrefix(name, "plugin:"):
			s.Scope = "plugin"
		case strings.HasPrefix(name, "claude.ai"):
			s.Scope = "claude.ai"
		default:
			s.Scope = "project"
		}
		servers = append(servers, s)
	}
	return servers
}

type Installed struct {
	Version string
	MB      int
}

type Update struct {
	At      time.Time
	Outcome string
	Status  string
}

type Version struct {
	Installed  string
	OnDisk     []Installed
	LastUpdate *Update
}

var semver = regexp.MustCompile(`\d+\.\d+\.\d+`)

func (l *Live) Version(ctx context.Context) (Version, error) {
	ctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()
	var v Version
	out, err := l.Run(ctx, "claude", "--version")
	if err != nil {
		return v, err
	}
	v.Installed = semver.FindString(string(out))
	dir := filepath.Join(l.Home, ".local", "share", "claude", "versions")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return v, fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range entries {
		size, err := dirSize(filepath.Join(dir, e.Name()))
		if err != nil {
			return v, err
		}
		v.OnDisk = append(v.OnDisk, Installed{Version: e.Name(), MB: int(size / bytesPerMB)})
	}
	sort.Slice(v.OnDisk, func(i, j int) bool { return VersionLess(v.OnDisk[i].Version, v.OnDisk[j].Version) })
	if b, err := os.ReadFile(filepath.Join(l.Home, ".claude", ".last-update-result.json")); err == nil {
		var u struct {
			Timestamp string `json:"timestamp"`
			Outcome   string `json:"outcome"`
			Status    string `json:"status"`
		}
		if json.Unmarshal(b, &u) == nil {
			at, _ := time.Parse(time.RFC3339Nano, u.Timestamp) // a bad timestamp shows as no date, not an error
			v.LastUpdate = &Update{At: at, Outcome: u.Outcome, Status: u.Status}
		}
	}
	return v, nil
}

func dirSize(path string) (int64, error) {
	var total int64
	err := filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("size of %s: %w", path, err)
	}
	return total, nil
}

// CompareVersions is VersionLess as a three-way compare, for slices.SortedFunc.
func CompareVersions(a, b string) int {
	switch {
	case VersionLess(a, b):
		return -1
	case VersionLess(b, a):
		return 1
	}
	return 0
}

// VersionLess compares dotted versions numerically: 2.1.99 < 2.1.100.
func VersionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(pa), len(pb)) {
		x, _ := strconv.Atoi(pa[i]) // a non-number sorts as 0
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}

// Latest asks the npm registry for the newest release. It is the one call that leaves the machine,
// so it runs only when the user asks.
func (l *Live) Latest(ctx context.Context) (latest, stable string, err error) {
	ctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()
	out, err := l.Run(ctx, "npm", "view", "@anthropic-ai/claude-code", "version", "dist-tags.stable", "--json")
	if err != nil {
		return "", "", err
	}
	var v map[string]string
	if err := json.Unmarshal(out, &v); err != nil {
		return "", "", fmt.Errorf("read npm view: %w", err)
	}
	return v["version"], v["dist-tags.stable"], nil
}

func shortID(id string) string {
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}
