// Package index keeps a full-text index of every session, plus each session's turn strip, in
// ~/.claude-manager/index.db. It is derived data: deleting the file only costs a rebuild.
package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite with FTS5 built in

	"github.com/enumerate1/cm/internal/domain"
)

// Source is how the index reads sessions; store.FS implements it.
type Source interface {
	Scan(s domain.Session, from int64, prev domain.Strip) ([]domain.Entry, domain.Strip, int64, error)
}

// schemaVersion bumps whenever the tables change; an index with another version is rebuilt, since
// everything in it can be derived again from the session files.
const schemaVersion = 2

var schema = []string{
	`CREATE TABLE files (
		id         TEXT PRIMARY KEY,
		size       INTEGER NOT NULL,
		mtime      INTEGER NOT NULL,
		offset     INTEGER NOT NULL,
		kinds      TEXT    NOT NULL,
		tokens     INTEGER NOT NULL,
		pending    TEXT    NOT NULL,
		indexed_at INTEGER NOT NULL
	)`,
	`CREATE VIRTUAL TABLE entries USING fts5(session_id UNINDEXED, kind UNINDEXED, body, tokenize = 'unicode61 remove_diacritics 2')`,
}

const (
	dirMode       = 0o700
	syncWorkers   = 4
	maxHits       = 500
	snippetRows   = 3000
	snippetTokens = 10
	// Marks around a match inside a snippet; the UI turns them into highlight styling.
	MarkOpen, MarkClose = "\x01", "\x02"
)

const (
	qFile       = `SELECT size, mtime, offset, kinds, tokens, pending FROM files WHERE id = ?`
	qStrips     = `SELECT id, kinds, tokens FROM files`
	qDeleteRows = `DELETE FROM entries WHERE session_id = ?`
	qInsertRow  = `INSERT INTO entries(session_id, kind, body) VALUES (?, ?, ?)`
	qDeleteFile = `DELETE FROM files WHERE id = ?`
	qIDs        = `SELECT id FROM files`
	qHits       = `SELECT session_id, count(*), min(rank) AS r FROM entries WHERE entries MATCH ? GROUP BY session_id ORDER BY r LIMIT ?`
	qSnippets   = `SELECT session_id, snippet(entries, 2, ?, ?, '…', ?) FROM entries WHERE entries MATCH ? ORDER BY rank LIMIT ?`
	qUpsertFile = `INSERT INTO files(id, size, mtime, offset, kinds, tokens, pending, indexed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET size = excluded.size, mtime = excluded.mtime, offset = excluded.offset,
		kinds = excluded.kinds, tokens = excluded.tokens, pending = excluded.pending, indexed_at = excluded.indexed_at`
)

type Index struct {
	db  *sql.DB
	src Source
	mu  sync.Mutex // one writer at a time; readers go through WAL
}

func Open(path string, src Source) (*Index, error) {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return nil, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	x := &Index{db: db, src: src}
	if err := x.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return x, nil
}

func (x *Index) Close() error { return x.db.Close() }

func (x *Index) migrate() error {
	var v int
	if err := x.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("read index version: %w", err)
	}
	if v == schemaVersion {
		return nil
	}
	tx, err := x.db.Begin()
	if err != nil {
		return fmt.Errorf("rebuild index: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op once Commit succeeds
	for _, s := range []string{`DROP TABLE IF EXISTS files`, `DROP TABLE IF EXISTS entries`} {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("rebuild index: %w", err)
		}
	}
	for _, s := range schema {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("create index tables: %w", err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("set index version: %w", err)
	}
	return tx.Commit()
}

// Strips returns every strip already in the index, so the list shows them before any file is read.
func (x *Index) Strips() (map[string]domain.Strip, error) {
	rows, err := x.db.Query(qStrips)
	if err != nil {
		return nil, fmt.Errorf("read strips: %w", err)
	}
	defer rows.Close()
	out := map[string]domain.Strip{}
	for rows.Next() {
		var id, kinds string
		var tokens int64
		if err := rows.Scan(&id, &kinds, &tokens); err != nil {
			return nil, fmt.Errorf("read strips: %w", err)
		}
		out[id] = domain.Strip{Kinds: []domain.Kind(kinds), Tokens: tokens}
	}
	return out, rows.Err()
}

// Result is what syncing one session produced.
type Result struct {
	ID      string
	Strip   domain.Strip
	Changed bool
	Err     error
}

type work struct {
	at      int // position in the batch
	s       domain.Session
	from    int64        // 0 means the session is (re)indexed from the start
	prev    domain.Strip // the strip so far, continued when from > 0
	entries []domain.Entry
	next    int64
	strip   domain.Strip
	err     error
}

// Sync brings a batch of sessions up to date: unchanged files are skipped, grown files are indexed
// from where they left off, anything else from the start.
func (x *Index) Sync(batch []domain.Session) []Result {
	out := make([]Result, len(batch))
	var todo []*work
	for i, s := range batch {
		out[i].ID = s.ID
		var size, mtime, offset, tokens int64
		var kinds, pending string
		err := x.db.QueryRow(qFile, s.ID).Scan(&size, &mtime, &offset, &kinds, &tokens, &pending)
		switch {
		case err == nil && size == s.SizeBytes && mtime == s.Updated.UnixNano():
			continue
		case err == nil && s.SizeBytes > size && offset <= s.SizeBytes:
			prev := domain.Strip{Kinds: []domain.Kind(kinds), Tokens: tokens}
			if err := json.Unmarshal([]byte(pending), &prev.Pending); err != nil {
				todo = append(todo, &work{at: i, s: s}) // unreadable carry-over state: read the file again
				continue
			}
			todo = append(todo, &work{at: i, s: s, from: offset, prev: prev})
		case err == nil || errors.Is(err, sql.ErrNoRows):
			todo = append(todo, &work{at: i, s: s})
		default:
			out[i].Err = fmt.Errorf("read index row %s: %w", s.ID, err)
		}
	}

	jobs := make(chan *work)
	var wg sync.WaitGroup
	for range syncWorkers {
		wg.Go(func() {
			for w := range jobs {
				w.entries, w.strip, w.next, w.err = x.src.Scan(w.s, w.from, w.prev)
			}
		})
	}
	for _, w := range todo {
		jobs <- w
	}
	close(jobs)
	wg.Wait()

	for _, w := range todo {
		r := &out[w.at]
		r.Strip, r.Changed = w.strip, true
		if r.Err = w.err; r.Err == nil {
			r.Err = x.write(w)
		}
	}
	return out
}

func (x *Index) write(w *work) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	tx, err := x.db.Begin()
	if err != nil {
		return fmt.Errorf("index %s: %w", w.s.ID, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op once Commit succeeds
	if w.from == 0 {
		if _, err := tx.Exec(qDeleteRows, w.s.ID); err != nil {
			return fmt.Errorf("index %s: %w", w.s.ID, err)
		}
	}
	ins, err := tx.Prepare(qInsertRow)
	if err != nil {
		return fmt.Errorf("index %s: %w", w.s.ID, err)
	}
	defer ins.Close()
	for _, e := range w.entries {
		if _, err := ins.Exec(w.s.ID, string(e.Kind), e.Text); err != nil {
			return fmt.Errorf("index %s: %w", w.s.ID, err)
		}
	}
	pending, err := json.Marshal(w.strip.Pending)
	if err != nil {
		return fmt.Errorf("index %s: %w", w.s.ID, err)
	}
	if _, err := tx.Exec(qUpsertFile, w.s.ID, w.s.SizeBytes, w.s.Updated.UnixNano(), w.next, string(w.strip.Kinds), w.strip.Tokens, string(pending), time.Now().Unix()); err != nil {
		return fmt.Errorf("index %s: %w", w.s.ID, err)
	}
	return tx.Commit()
}

// Prune drops sessions whose files are gone.
func (x *Index) Prune(keep map[string]bool) error {
	rows, err := x.db.Query(qIDs)
	if err != nil {
		return fmt.Errorf("list indexed sessions: %w", err)
	}
	var gone []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("list indexed sessions: %w", err)
		}
		if !keep[id] {
			gone = append(gone, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list indexed sessions: %w", err)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, id := range gone {
		for _, q := range []string{qDeleteRows, qDeleteFile} {
			if _, err := x.db.Exec(q, id); err != nil {
				return fmt.Errorf("drop %s from index: %w", id, err)
			}
		}
	}
	return nil
}

// Hit is one session that matches a search.
type Hit struct {
	SessionID string
	Count     int
	Snippet   string // with MarkOpen/MarkClose around matches
}

// Match turns what the user typed into an FTS5 query: every word must appear, each as a prefix, so
// `gzip` also finds `gzipNov27`. Words are quoted, so FTS5 operators in the input are plain text.
func Match(query string) string {
	var terms []string
	for w := range strings.FieldsSeq(query) {
		w = strings.ReplaceAll(w, `"`, "")
		if w != "" {
			terms = append(terms, `"`+w+`"*`)
		}
	}
	return strings.Join(terms, " ")
}

// Search returns matching sessions, best first, each with its count of matching entries.
func (x *Index) Search(query string) ([]Hit, error) {
	match := Match(query)
	if match == "" {
		return nil, nil
	}
	rows, err := x.db.Query(qHits, match, maxHits)
	if err != nil {
		return nil, fmt.Errorf("search %q: %w", query, err)
	}
	var hits []Hit
	at := map[string]int{}
	for rows.Next() {
		var h Hit
		var rank float64
		if err := rows.Scan(&h.SessionID, &h.Count, &rank); err != nil {
			rows.Close()
			return nil, fmt.Errorf("search %q: %w", query, err)
		}
		at[h.SessionID] = len(hits)
		hits = append(hits, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("search %q: %w", query, err)
	}

	snips, err := x.db.Query(qSnippets, MarkOpen, MarkClose, snippetTokens, match, snippetRows)
	if err != nil {
		return nil, fmt.Errorf("snippets %q: %w", query, err)
	}
	defer snips.Close()
	for snips.Next() {
		var id, snip string
		if err := snips.Scan(&id, &snip); err != nil {
			return nil, fmt.Errorf("snippets %q: %w", query, err)
		}
		if i, ok := at[id]; ok && hits[i].Snippet == "" {
			hits[i].Snippet = strings.Join(strings.Fields(snip), " ")
		}
	}
	return hits, snips.Err()
}

// Count returns how many entries the index holds, for progress and tests.
func (x *Index) Count() (int, error) {
	var n int
	err := x.db.QueryRow(`SELECT count(*) FROM entries`).Scan(&n)
	return n, err
}
