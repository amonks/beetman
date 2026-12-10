// Package status reads beetman's record of where each album stands, for
// a program on the same host that must not act on an album beets hasn't
// imported — movies, before it removes a torrent of the album from the
// seedbox. It reads the database alone: no lock taken, nothing written,
// so it never waits on an import or holds one up (specs/cmd-beetman.md
// § Reading an album's status).
package status

import (
	"context"

	"monks.co/beetman/internal/database"
)

// Status is where beetman's import of an album stands.
type Status string

const (
	// Pending is an album beetman found and hasn't imported yet.
	Pending Status = "pending"
	// Imported is an album the library holds: beets copied it in, or
	// found its MusicBrainz release there already (another rip,
	// perhaps), or beetman's setup took it, older than its cutoff and
	// not skipped in the previous import log, as imported by the
	// workflow before beetman.
	Imported Status = "imported"
	// Skipped is an album beets skipped, waiting for a MusicBrainz
	// match.
	Skipped Status = "skipped"
	// Failed is an album whose import failed.
	Failed Status = "failed"
)

// Reader is beetman's database, opened for reading alone.
type Reader struct{ db *database.SQLiteDB }

// Open opens the database in beetman's data directory dataDir, which
// must already hold one.
func Open(dataDir string) (*Reader, error) {
	db, err := database.OpenReadOnly(dataDir)
	if err != nil {
		return nil, err
	}
	return &Reader{db: db}, nil
}

// Album is the status of the album directory dir — its name in the
// albums directory, which is a torrent's name on the seedbox — and
// whether beetman has a record of it at all.
func (r *Reader) Album(ctx context.Context, dir string) (Status, bool, error) {
	s, found, err := r.db.AlbumStatus(ctx, dir)
	return Status(s), found, err
}

// Close closes the database.
func (r *Reader) Close() error { return r.db.Close() }
