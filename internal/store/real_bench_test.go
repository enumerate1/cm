package store

import (
	"os"
	"testing"
	"time"
)

// Runs against the real ~/.claude only when CM_REAL=1; it reads, never writes.
func TestRealListTiming(t *testing.T) {
	if os.Getenv("CM_REAL") != "1" {
		t.Skip("set CM_REAL=1 to time the real ~/.claude")
	}
	home, _ := os.UserHomeDir()
	fs := NewFS(home)
	start := time.Now()
	list, err := fs.List()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("listed %d sessions in %v", len(list), time.Since(start))
	var biggest, thirty int
	for i, s := range list {
		if s.SizeBytes > list[biggest].SizeBytes {
			biggest = i
		}
		if s.SizeBytes > 25e6 && s.SizeBytes < 40e6 {
			thirty = i
		}
	}
	for _, i := range []int{thirty, biggest} {
		s := list[i]
		start = time.Now()
		tr, err := fs.Open(s)
		if err != nil {
			t.Fatal(err)
		}
		page, err := tr.Next(200)
		if err != nil {
			t.Fatal(err)
		}
		first := time.Since(start)
		n := len(page.Turns)
		for !page.Done {
			if page, err = tr.Next(200); err != nil {
				t.Fatal(err)
			}
			n += len(page.Turns)
		}
		tr.Close()
		t.Logf("%.1f MB: first page in %v, all %d turns in %v", float64(s.SizeBytes)/1e6, first, n, time.Since(start))
		start = time.Now()
		strip, err := fs.Strip(s)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("  strip %d kinds in %v", len(strip.Kinds), time.Since(start))
	}
}
