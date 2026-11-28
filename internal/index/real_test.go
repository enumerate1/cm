package index

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/enumerate1/cm/internal/store"
)

// Builds a full index from the real ~/.claude into a temp file when CM_REAL=1 and checks the
// phase 2 gates. It reads only.
func TestRealIndexGates(t *testing.T) {
	if os.Getenv("CM_REAL") != "1" {
		t.Skip("set CM_REAL=1 to index the real ~/.claude")
	}
	home, _ := os.UserHomeDir()
	fs := store.NewFS(home)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	x, err := Open(dbPath, fs)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	list, err := fs.List()
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	const batch = 24
	failed := 0
	for i := 0; i < len(list); i += batch {
		for _, r := range x.Sync(list[i:min(i+batch, len(list))]) {
			if r.Err != nil {
				failed++
				t.Logf("%s: %v", r.ID, r.Err)
			}
		}
	}
	build := time.Since(start)
	n, _ := x.Count()
	fi, _ := os.Stat(dbPath)
	t.Logf("full index: %d sessions, %d entries, %.0f MB, %v (%d failed)", len(list), n, float64(fi.Size())/1e6, build.Round(time.Millisecond), failed)
	if build > 3*time.Minute {
		t.Errorf("full index took %v, target 3 min", build)
	}

	for _, q := range []string{"gzip", "capacity plan", "cleanupPeriodDays", "the"} {
		start = time.Now()
		hits, err := x.Search(q)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		total := 0
		for _, h := range hits {
			total += h.Count
		}
		t.Logf("search %-20q %3d sessions %6d entries in %v", q, len(hits), total, took.Round(time.Microsecond))
		if q == "gzip" && took > 200*time.Millisecond {
			t.Errorf("gzip took %v, gate is 200ms", took)
		}
	}

	// Re-indexing one changed session: force the biggest recent one to index from the start.
	s := list[0]
	if _, err := x.db.Exec(`UPDATE files SET size = 0, offset = 0 WHERE id = ?`, s.ID); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	x.Sync(list[:1])
	took := time.Since(start)
	t.Logf("re-index %s (%.1f MB) from the start: %v", s.ID[:8], float64(s.SizeBytes)/1e6, took.Round(time.Millisecond))
	if took > time.Second {
		t.Errorf("re-index took %v, gate is 1s", took)
	}
}
