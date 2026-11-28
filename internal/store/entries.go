package store

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/enumerate1/cm/internal/domain"
)

// Scan reads a session from byte offset from: its searchable entries, its strip continued from prev,
// and the offset just past the last complete line. Session files only grow, so the index reads each
// byte once; a line still being written is left for the next call.
func (f *FS) Scan(s domain.Session, from int64, prev domain.Strip) ([]domain.Entry, domain.Strip, int64, error) {
	return f.scan(s, from, prev, true)
}

func (f *FS) scan(s domain.Session, from int64, prev domain.Strip, withEntries bool) ([]domain.Entry, domain.Strip, int64, error) {
	strip := prev
	fh, err := os.Open(s.Path)
	if err != nil {
		return nil, strip, from, fmt.Errorf("open %s: %w", s.ID, err)
	}
	defer fh.Close()
	if _, err := fh.Seek(from, io.SeekStart); err != nil {
		return nil, strip, from, fmt.Errorf("seek %s: %w", s.ID, err)
	}
	r := bufio.NewReaderSize(fh, readerBuffer)
	build := stripBuilder{&strip}
	var entries []domain.Entry
	next := from
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return entries, strip, next, nil
		}
		if err != nil {
			return entries, strip, next, fmt.Errorf("read %s: %w", s.ID, err)
		}
		next += int64(len(line))
		walk(line, func(ev event) {
			build.add(ev)
			if e, ok := f.entry(ev); ok && withEntries {
				entries = append(entries, e)
			}
		})
	}
}
