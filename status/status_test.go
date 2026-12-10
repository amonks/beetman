package status_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"monks.co/beetman/internal/database"
	"monks.co/beetman/status"
)

// An album's status reads from beetman's database without writing a
// byte of it — a reader on the host must never alter beetman's records
// — and while beetman holds it open, an album it has no record of reads
// as none.
func TestAlbumReadsWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	w, err := database.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, album := range []string{"Bark Psychosis - Hex", "Joanna Newsom - Have One on Me"} {
		if err := w.AddNewAlbum(album, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.MarkAsImported("Joanna Newsom - Have One on Me"); err != nil {
		t.Fatal(err)
	}
	if err := w.MarkAsSkipped("Bark Psychosis - Hex"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)

	r, err := status.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for album, want := range map[string]status.Status{"Joanna Newsom - Have One on Me": status.Imported, "Bark Psychosis - Hex": status.Skipped} {
		if got, found, err := r.Album(t.Context(), album); err != nil || !found || got != want {
			t.Errorf("Album(%q) = %q, %v, %v; want %q", album, got, found, err, want)
		}
	}
	if got, found, err := r.Album(t.Context(), "Nobody - Nothing"); err != nil || found || got != "" {
		t.Errorf("an album beetman has no record of = %q, %v, %v", got, found, err)
	}
	// beetman writes on while the reader holds the database.
	if err := w.MarkAsImported("Bark Psychosis - Hex"); err != nil {
		t.Fatalf("beetman's write with a reader open: %v", err)
	}
	if got, _, _ := r.Album(t.Context(), "Bark Psychosis - Hex"); got != status.Imported {
		t.Errorf("after beetman's import, Album = %q", got)
	}
	r.Close()
	w.Close()
	if after := snapshot(t, dir); len(after) != len(before) {
		t.Errorf("the reader left files behind: %v, before %v", after, before)
	}
}

// Opening a data directory with no database fails, and makes nothing.
func TestOpenWithoutADatabase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "beetman")
	if _, err := status.Open(dir); err == nil {
		t.Fatal("opened a database that isn't there")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("Open made %s: %v", dir, err)
	}
}

func snapshot(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
