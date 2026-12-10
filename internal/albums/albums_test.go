package albums

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"monks.co/beetman/internal/fixtures"
)

func TestNew(t *testing.T) {
	tmpDir := t.TempDir()

	tests := []struct {
		name      string
		albumsDir string
		wantErr   bool
	}{
		{
			name:      "valid directory",
			albumsDir: tmpDir,
			wantErr:   false,
		},
		{
			name:      "non-existent directory",
			albumsDir: filepath.Join(tmpDir, "nonexistent"),
			wantErr:   true,
		},
		{
			name:      "file instead of directory",
			albumsDir: filepath.Join(tmpDir, "file"),
			wantErr:   true,
		},
	}

	// Create a file for the "file instead of directory" test
	if err := os.WriteFile(filepath.Join(tmpDir, "file"), []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager, err := New(tt.albumsDir)
			if (err != nil) != tt.wantErr {
				t.Errorf("New() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && manager == nil {
				t.Error("New() returned nil manager without error")
			}
		})
	}
}

func TestGetNewAlbums(t *testing.T) {
	tmpDir := t.TempDir()

	manager, err := New(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	now := time.Now()
	oldTime := now.Add(-24 * time.Hour)

	// Create test albums
	fixtures.CreateTestAlbums(t, tmpDir, oldTime, "old_album")
	fixtures.CreateTestAlbums(t, tmpDir, now, "new_album")

	// Create a file (should be ignored)
	if err := os.WriteFile(filepath.Join(tmpDir, "test.txt"), []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	tests := []struct {
		name    string
		since   time.Time
		want    int // number of albums expected
		wantErr bool
	}{
		{
			name:    "find new albums",
			since:   oldTime,
			want:    1,
			wantErr: false,
		},
		{
			name:    "find all albums",
			since:   oldTime.Add(-24 * time.Hour),
			want:    2,
			wantErr: false,
		},
		{
			name:    "find no albums",
			since:   now.Add(time.Hour),
			want:    0,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			albums, err := manager.GetNewAlbums(tt.since)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetNewAlbums() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if len(albums) != tt.want {
				t.Errorf("GetNewAlbums() got %v albums, want %v", len(albums), tt.want)
			}
		})
	}
}

func TestGetAlbumMtime(t *testing.T) {
	tmpDir := t.TempDir()

	manager, err := New(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	now := time.Now().Truncate(time.Second)
	fixtures.CreateTestAlbums(t, tmpDir, now, "test_album")

	// Create a file (not a directory)
	if err := os.WriteFile(filepath.Join(tmpDir, "not_a_dir"), []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	tests := []struct {
		name    string
		dirName string
		want    time.Time
		wantErr bool
	}{
		{
			name:    "existing album",
			dirName: "test_album",
			want:    now,
			wantErr: false,
		},
		{
			name:    "non-existent album",
			dirName: "nonexistent",
			want:    time.Time{},
			wantErr: true,
		},
		{
			name:    "not a directory",
			dirName: "not_a_dir",
			want:    time.Time{},
			wantErr: true,
		},
		{
			name:    "path with parent traversal",
			dirName: "../test_album",
			want:    time.Time{},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mtime, err := manager.GetAlbumMtime(tt.dirName)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetAlbumMtime() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && !mtime.Equal(tt.want) {
				t.Errorf("GetAlbumMtime() = %v, want %v", mtime, tt.want)
			}
		})
	}
}

func TestValidateAlbumPath(t *testing.T) {
	tmpDir := t.TempDir()

	manager, err := New(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Create test directories and files
	fixtures.CreateTestAlbums(t, tmpDir, time.Now(), "valid_album")
	if err := os.WriteFile(filepath.Join(tmpDir, "not_a_dir"), []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	tests := []struct {
		name    string
		dirName string
		wantErr bool
	}{
		{
			name:    "valid album",
			dirName: "valid_album",
			wantErr: false,
		},
		{
			name:    "non-existent album",
			dirName: "nonexistent",
			wantErr: true,
		},
		{
			name:    "not a directory",
			dirName: "not_a_dir",
			wantErr: true,
		},
		{
			name:    "path with parent traversal",
			dirName: "../valid_album",
			wantErr: true,
		},
		{
			name:    "absolute path",
			dirName: "/absolute/path",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := manager.ValidateAlbumPath(tt.dirName)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateAlbumPath() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
