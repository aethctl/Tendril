// Package store keeps Tendril's local state in SQLite: conditional-request
// cache entries for the GitHub API, the repositories the user has opened or
// favoured, and small pieces of interface state. It never holds credentials.
// The HTTP cache is bounded and is kept in the cache directory, so deleting
// it loses nothing but speed.
package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Store is one open database.
type Store struct {
	db *sql.DB
	mu sync.Mutex // serialises writes; reads run concurrently
	// MaxCacheBytes bounds the HTTP cache; the oldest entries go first.
	MaxCacheBytes int64
}

const schema = `
CREATE TABLE IF NOT EXISTS http_cache (
	key      TEXT PRIMARY KEY,
	etag     TEXT NOT NULL DEFAULT '',
	modified TEXT NOT NULL DEFAULT '',
	body     BLOB NOT NULL,
	fetched  INTEGER NOT NULL,
	size     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS http_cache_fetched ON http_cache(fetched);
CREATE TABLE IF NOT EXISTS local_repos (
	path      TEXT PRIMARY KEY,
	slug      TEXT NOT NULL DEFAULT '',
	opened    INTEGER NOT NULL DEFAULT 0,
	favourite INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS remote_repos (
	slug      TEXT PRIMARY KEY,
	opened    INTEGER NOT NULL DEFAULT 0,
	favourite INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS kv (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// Open opens or creates the database at path. The empty path opens an
// in-memory database, for tests.
func Open(path string) (*Store, error) {
	dsn := "file::memory:?cache=shared"
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		dsn = "file:" + path + "?_journal_mode=WAL&_busy_timeout=3000&_synchronous=NORMAL"
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	if path == "" {
		db.SetMaxOpenConns(1)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if path != "" {
		_ = os.Chmod(path, 0o600)
	}
	return &Store{db: db, MaxCacheBytes: 64 << 20}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// CacheEntry is a stored response.
type CacheEntry struct {
	ETag     string
	Modified string
	Body     []byte
	Fetched  time.Time
}

// CacheGet returns the stored response for key.
func (s *Store) CacheGet(ctx context.Context, key string) (CacheEntry, bool) {
	var e CacheEntry
	var fetched int64
	err := s.db.QueryRowContext(ctx, `SELECT etag, modified, body, fetched FROM http_cache WHERE key = ?`, key).
		Scan(&e.ETag, &e.Modified, &e.Body, &fetched)
	if err != nil {
		return CacheEntry{}, false
	}
	e.Fetched = time.Unix(fetched, 0)
	return e, true
}

// CachePut stores a response and trims the cache to its bound.
func (s *Store) CachePut(ctx context.Context, key string, e CacheEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO http_cache(key, etag, modified, body, fetched, size) VALUES(?,?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET etag=excluded.etag, modified=excluded.modified, body=excluded.body, fetched=excluded.fetched, size=excluded.size`,
		key, e.ETag, e.Modified, e.Body, e.Fetched.Unix(), len(e.Body))
	if err != nil {
		return err
	}
	return s.trim(ctx)
}

// CacheTouch marks an entry fresh after a 304.
func (s *Store) CacheTouch(ctx context.Context, key string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.ExecContext(ctx, `UPDATE http_cache SET fetched = ? WHERE key = ?`, at.Unix(), key)
}

func (s *Store) trim(ctx context.Context) error {
	var total sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT SUM(size) FROM http_cache`).Scan(&total); err != nil {
		return err
	}
	if !total.Valid || total.Int64 <= s.MaxCacheBytes {
		return nil
	}
	// drop the oldest quarter of the overflow plus enough to fit
	rows, err := s.db.QueryContext(ctx, `SELECT key, size FROM http_cache ORDER BY fetched ASC`)
	if err != nil {
		return err
	}
	var drop []string
	over := total.Int64 - s.MaxCacheBytes*3/4
	for rows.Next() && over > 0 {
		var key string
		var size int64
		if rows.Scan(&key, &size) == nil {
			drop = append(drop, key)
			over -= size
		}
	}
	rows.Close()
	for _, key := range drop {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM http_cache WHERE key = ?`, key); err != nil {
			return err
		}
	}
	return nil
}

// CacheClear empties the HTTP cache, for example after an account switch so
// one account's private data is never served to another.
func (s *Store) CacheClear(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM http_cache`)
	return err
}

// LocalRepo is a repository on disk the user has opened.
type LocalRepo struct {
	Path      string
	Slug      string
	Opened    time.Time
	Favourite bool
}

// TouchLocal records that a local repository was opened now.
func (s *Store) TouchLocal(ctx context.Context, path, slug string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO local_repos(path, slug, opened) VALUES(?,?,?)
		ON CONFLICT(path) DO UPDATE SET slug=excluded.slug, opened=excluded.opened`, path, slug, time.Now().Unix())
	return err
}

// AddLocal records a repository without marking it opened.
func (s *Store) AddLocal(ctx context.Context, path, slug string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO local_repos(path, slug) VALUES(?,?)
		ON CONFLICT(path) DO UPDATE SET slug=excluded.slug`, path, slug)
	return err
}

// SetLocalFavourite marks or unmarks a local repository.
func (s *Store) SetLocalFavourite(ctx context.Context, path string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE local_repos SET favourite = ? WHERE path = ?`, boolInt(on), path)
	return err
}

// ForgetLocal removes a repository from Tendril's list; the folder is untouched.
func (s *Store) ForgetLocal(ctx context.Context, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM local_repos WHERE path = ?`, path)
	return err
}

// LocalRepos lists known local repositories, favourites then most recent.
func (s *Store) LocalRepos(ctx context.Context) ([]LocalRepo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, slug, opened, favourite FROM local_repos ORDER BY favourite DESC, opened DESC, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalRepo
	for rows.Next() {
		var r LocalRepo
		var opened int64
		var fav int
		if err := rows.Scan(&r.Path, &r.Slug, &opened, &fav); err != nil {
			return nil, err
		}
		if opened > 0 {
			r.Opened = time.Unix(opened, 0)
		}
		r.Favourite = fav != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// RemoteRepo is a GitHub repository the user has visited or favoured.
type RemoteRepo struct {
	Slug      string
	Opened    time.Time
	Favourite bool
}

// TouchRemote records that a GitHub repository was viewed now.
func (s *Store) TouchRemote(ctx context.Context, slug string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO remote_repos(slug, opened) VALUES(?,?)
		ON CONFLICT(slug) DO UPDATE SET opened=excluded.opened`, slug, time.Now().Unix())
	return err
}

// SetRemoteFavourite marks or unmarks a GitHub repository.
func (s *Store) SetRemoteFavourite(ctx context.Context, slug string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO remote_repos(slug, favourite) VALUES(?,?)
		ON CONFLICT(slug) DO UPDATE SET favourite=excluded.favourite`, slug, boolInt(on))
	return err
}

// RemoteRepos lists visited or favoured repositories, favourites first.
func (s *Store) RemoteRepos(ctx context.Context) ([]RemoteRepo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slug, opened, favourite FROM remote_repos ORDER BY favourite DESC, opened DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RemoteRepo
	for rows.Next() {
		var r RemoteRepo
		var opened int64
		var fav int
		if err := rows.Scan(&r.Slug, &opened, &fav); err != nil {
			return nil, err
		}
		if opened > 0 {
			r.Opened = time.Unix(opened, 0)
		}
		r.Favourite = fav != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get reads a state value.
func (s *Store) Get(ctx context.Context, key string) (string, bool) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return "", false
	}
	return v, true
}

// Set writes a state value.
func (s *Store) Set(ctx context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO kv(key, value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
