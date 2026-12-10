package database

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"monks.co/pkg/migrate"
	// The fleet's one SQLite implementation (pkg/database), so a
	// program reading this database (monks.co/beetman/status) links no
	// second one beside its own.
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// SQLiteDB implements the Database interface using SQLite
type SQLiteDB struct {
	db *sql.DB
}

const timeFormat = "2006-01-02 15:04:05.999999999Z07:00"

// path is the database's file in the data directory.
func path(dataDir string) string { return filepath.Join(dataDir, "db.sqlite") }

// busyTimeout is how long a statement waits on another connection's
// lock: a reader on the host (OpenReadOnly) holds its shared lock for a
// query, and an import's write waits it out rather than failing.
const busyTimeout = "_pragma=busy_timeout(5000)"

// New creates a new SQLite database connection and ensures the schema is created
func New(dataDir string) (*SQLiteDB, error) {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}

	db, err := sql.Open("sqlite", "file:"+path(dataDir)+"?"+busyTimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	if err := migrate.Run(context.Background(), migrate.Config{
		DB: db, FS: migrationsFS, Dir: "migrations", Baseline: []string{"001_baseline.sql"},
	}); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}

	return &SQLiteDB{db: db}, nil
}

// OpenReadOnly opens an existing database for reading alone: no
// directory made, no migration run, and SQLite refusing every write at
// the connection (mode=ro) and the statement (query_only). The database
// keeps SQLite's rollback journal, so a reader needs nothing written —
// no shared-memory index, as a WAL database's readers do — and takes
// only a shared lock for each query, which an import's write waits out
// (busyTimeout). Without the lock file beetman's writers hold, it never
// waits on an import or holds one up.
func OpenReadOnly(dataDir string) (*SQLiteDB, error) {
	db, err := sql.Open("sqlite", "file:"+path(dataDir)+"?mode=ro&_pragma=query_only(1)&"+busyTimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	return &SQLiteDB{db: db}, nil
}

func (s *SQLiteDB) Close() error {
	return s.db.Close()
}

// AlbumStatus is the status of the album directory dir, and whether
// beetman has a record of it at all.
func (s *SQLiteDB) AlbumStatus(ctx context.Context, dir string) (string, bool, error) {
	var status string
	err := s.db.QueryRowContext(ctx, "SELECT status FROM albums WHERE directory_name = ?", dir).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("failed to read album status: %w", err)
	}
	return status, true, nil
}

func (s *SQLiteDB) AddNewAlbum(dirName string, mtime time.Time) error {
	query := `
		INSERT INTO albums (directory_name, discovery_time, mtime, status)
		VALUES (?, ?, ?, 'pending')
		ON CONFLICT(directory_name) DO NOTHING
	`
	_, err := s.db.Exec(query, dirName, time.Now().UTC().Format(timeFormat), mtime.UTC().Format(timeFormat))
	if err != nil {
		return fmt.Errorf("failed to add new album: %w", err)
	}
	return nil
}

func (s *SQLiteDB) GetLatestMtime() (time.Time, error) {
	var timeStr string
	err := s.db.QueryRow("SELECT COALESCE(MAX(mtime), '1970-01-01 00:00:00.000000000Z') FROM albums").Scan(&timeStr)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to get latest mtime: %w", err)
	}

	t, err := time.Parse(timeFormat, timeStr)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to parse time string %q: %w", timeStr, err)
	}
	return t, nil
}

func (s *SQLiteDB) GetPendingAlbums() ([]string, error) {
	return s.getAlbumsByStatus("pending", "DESC NULLS LAST")
}

func (s *SQLiteDB) GetSkippedAlbums() ([]string, error) {
	// Oldest-first queue: re-skipping an album refreshes its timestamp,
	// rotating it to the back so handle-skips drains the queue fairly
	// instead of re-presenting the same albums every batch.
	return s.getAlbumsByStatus("skipped", "ASC NULLS FIRST")
}

func (s *SQLiteDB) GetImportedAlbums() ([]string, error) {
	return s.getAlbumsByStatus("imported", "DESC NULLS LAST")
}

func (s *SQLiteDB) GetFailedAlbums() ([]string, error) {
	return s.getAlbumsByStatus("failed", "DESC NULLS LAST")
}

func (s *SQLiteDB) getAlbumsByStatus(status, order string) ([]string, error) {
	rows, err := s.db.Query("SELECT directory_name FROM albums WHERE status = ? ORDER BY import_time "+order, status)
	if err != nil {
		return nil, fmt.Errorf("failed to query albums: %w", err)
	}
	defer rows.Close()

	var albums []string
	for rows.Next() {
		var album string
		if err := rows.Scan(&album); err != nil {
			return nil, fmt.Errorf("failed to scan album: %w", err)
		}
		albums = append(albums, album)
	}
	return albums, rows.Err()
}

func (s *SQLiteDB) MarkAsImported(albums ...string) error {
	return s.updateAlbumStatus(albums, "imported")
}

func (s *SQLiteDB) MarkAsSkipped(albums ...string) error {
	return s.updateAlbumStatus(albums, "skipped")
}

func (s *SQLiteDB) MarkAsPending(albums ...string) error {
	return s.updateAlbumStatus(albums, "pending")
}

func (s *SQLiteDB) MarkAsFailed(albums ...string) error {
	return s.updateAlbumStatus(albums, "failed")
}

func (s *SQLiteDB) execInTx(query string, fn func(stmt *sql.Stmt, now string) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(query)
	if err != nil {
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()

	now := time.Now().UTC().Format(timeFormat)
	if err := fn(stmt, now); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func (s *SQLiteDB) updateAlbumStatus(albums []string, status string) error {
	const query = `
		UPDATE albums 
		SET status = ?,
		    import_time = ?
		WHERE directory_name = ?
	`
	return s.execInTx(query, func(stmt *sql.Stmt, now string) error {
		for _, album := range albums {
			if _, err := stmt.Exec(status, now, album); err != nil {
				return fmt.Errorf("failed to update album status: %w", err)
			}
		}
		return nil
	})
}

// IncrementFailureCount increments the failure count for a given album
func (s *SQLiteDB) IncrementFailureCount(album string) error {
	query := `
		UPDATE albums 
		SET failure_count = failure_count + 1
		WHERE directory_name = ?
	`
	_, err := s.db.Exec(query, album)
	if err != nil {
		return fmt.Errorf("failed to increment failure count: %w", err)
	}
	return nil
}

// GetFailureCount retrieves the failure count for a given album
func (s *SQLiteDB) GetFailureCount(album string) (int, error) {
	var count int
	query := `SELECT failure_count FROM albums WHERE directory_name = ?`
	err := s.db.QueryRow(query, album).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to get failure count: %w", err)
	}
	return count, nil
}

// GetAlbumStats returns the count of albums in each state
func (s *SQLiteDB) GetAlbumStats() (map[string]int, error) {
	stats := make(map[string]int)
	query := `
		SELECT status, COUNT(*) 
		FROM albums 
		GROUP BY status
	`
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query album stats: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("failed to scan album stats: %w", err)
		}
		stats[status] = count
	}
	return stats, rows.Err()
}

// UpdateStatusTimestamp updates the import_time for albums without changing their status
func (s *SQLiteDB) UpdateStatusTimestamp(albums ...string) error {
	if len(albums) == 0 {
		return nil
	}

	const query = `
		UPDATE albums 
		SET import_time = ?
		WHERE directory_name = ?
	`
	return s.execInTx(query, func(stmt *sql.Stmt, now string) error {
		for _, album := range albums {
			if _, err := stmt.Exec(now, album); err != nil {
				return fmt.Errorf("failed to update album timestamp: %w", err)
			}
		}
		return nil
	})
}
