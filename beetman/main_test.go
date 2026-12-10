package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"monks.co/beetman"
	"monks.co/beetman/internal/fixtures"
	"monks.co/beetman/internal/mockbeet"
)

var binaryPath string

func TestMain(m *testing.M) {
	// Build the binary
	tmpDir, err := os.MkdirTemp("", "beet-import-manager-test-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmpDir)

	binaryPath = filepath.Join(tmpDir, "beet-import-manager")
	cmd := exec.Command("go", "build", "-o", binaryPath)
	if err := cmd.Run(); err != nil {
		panic(err)
	}

	os.Exit(m.Run())
}

// testEnv holds test environment paths
type testEnv struct {
	homeDir   string
	dataDir   string
	albumsDir string
}

// setupTestEnv creates a test environment with necessary directories
func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()

	homeDir := t.TempDir()
	dataDir := filepath.Join(homeDir, "data")
	albumsDir := filepath.Join(homeDir, "files/flac")

	if err := os.MkdirAll(dataDir, 0755); err != nil {
		t.Fatalf("Failed to create data dir: %v", err)
	}
	if err := os.MkdirAll(albumsDir, 0755); err != nil {
		t.Fatalf("Failed to create flac dir: %v", err)
	}

	t.Setenv("HOME", homeDir)

	return &testEnv{
		homeDir:   homeDir,
		dataDir:   dataDir,
		albumsDir: albumsDir,
	}
}

func runBinary(home string, args ...string) (string, error) {
	cmd := exec.Command(binaryPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(), "HOME="+home)
	err := cmd.Run()
	if err != nil {
		return strings.TrimSpace(stderr.String()), err
	}
	return strings.TrimSpace(stdout.String()), err
}

func assertExitError(t *testing.T, home, wantSubstr string, args ...string) {
	t.Helper()
	output, err := runBinary(home, args...)
	if err == nil {
		t.Error("Process ran with err == nil, want non-nil")
	} else if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
		t.Errorf("Process exited with %v, want exit code 1", err)
	}
	if !strings.Contains(output, wantSubstr) {
		t.Errorf("Expected error message containing %q, got: %q", wantSubstr, output)
	}
}

func TestNoCommand(t *testing.T) {
	env := setupTestEnv(t)
	assertExitError(t, env.homeDir, "Error: no command provided")
}

func TestUnknownCommand(t *testing.T) {
	env := setupTestEnv(t)
	assertExitError(t, env.homeDir, "Error: unknown command: unknown",
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"unknown")
}

func TestSetupMissingFlags(t *testing.T) {
	env := setupTestEnv(t)
	assertExitError(t, env.homeDir, "Error: missing required flags",
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"setup")
}

func TestSetupWithFlags(t *testing.T) {
	env := setupTestEnv(t)

	// Create test albums with different mtimes
	oldTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	newTime := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	cutoffTime := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)

	// Create test albums
	fixtures.CreateTestAlbums(t, env.albumsDir, oldTime, "old_album", "old_skipped_album")
	fixtures.CreateTestAlbums(t, env.albumsDir, newTime, "new_album")

	// Create previous log file with one skipped album
	logFile := filepath.Join(env.dataDir, "previous.log")
	logContent := fmt.Sprintf("skip %s; test skip condition\n", filepath.Join(env.albumsDir, "old_skipped_album"))
	if err := os.WriteFile(logFile, []byte(logContent), 0644); err != nil {
		t.Fatalf("Failed to create previous log: %v", err)
	}

	// Run setup command
	output, err := runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"setup",
		"--cutoff-time", cutoffTime.Format(time.RFC3339),
		"--previous-log", logFile)
	if err != nil {
		t.Errorf("Setup command failed: %v\nOutput: %s", err, output)
	}

	// Test invalid cutoff time
	_, err = runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"setup",
		"--cutoff-time", "invalid",
		"--previous-log", logFile)
	if err == nil {
		t.Error("Expected error for invalid cutoff time, got nil")
	}

	// Test non-existent log file
	_, err = runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"setup",
		"--cutoff-time", cutoffTime.Format(time.RFC3339),
		"--previous-log", "nonexistent.log")
	if err == nil {
		t.Error("Expected error for non-existent log file, got nil")
	}
}

func TestImportCommand(t *testing.T) {
	env := setupTestEnv(t)

	// Create test albums
	fixtures.CreateTestAlbums(t, env.albumsDir, time.Now(),
		"normal_album",
		"skip_this_album",
		"another_normal_album",
	)

	// Run import command with mock beet
	cleanup := mockbeet.Mock(t, env.dataDir)
	defer cleanup()
	output, err := runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"import")
	if err != nil {
		t.Errorf("Import command failed: %v\nOutput: %s", err, output)
	}
}

func TestHandleSkipsCommand(t *testing.T) {
	env := setupTestEnv(t)

	// Create test albums
	testAlbums := []string{
		"skipped_album1",
		"skipped_album2",
	}
	fixtures.CreateTestAlbums(t, env.albumsDir, time.Now(), testAlbums...)

	// First run setup to mark albums as skipped
	logFile := filepath.Join(env.dataDir, "previous.log")
	var logContent strings.Builder
	for _, album := range testAlbums {
		logContent.WriteString(fmt.Sprintf("skip %s; test skip condition\n", filepath.Join(env.albumsDir, album)))
	}
	if err := os.WriteFile(logFile, []byte(logContent.String()), 0644); err != nil {
		t.Fatalf("Failed to create previous log: %v", err)
	}

	// Run handle-skips command with mock beet
	cleanup := mockbeet.Mock(t, env.dataDir)
	defer cleanup()
	output, err := runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"handle-skips")
	if err != nil {
		t.Errorf("Handle-skips command failed: %v\nOutput: %s", err, output)
	}
}

func TestRetrySkipsCommand(t *testing.T) {
	env := setupTestEnv(t)

	// Create test albums that DON'T have "skip" in their name
	// to avoid the mock beet implementation marking them as skipped
	testAlbums := []string{
		"retry_album1",
		"retry_album2",
	}
	fixtures.CreateTestAlbums(t, env.albumsDir, time.Now(), testAlbums...)

	// First run setup to mark albums as skipped
	logFile := filepath.Join(env.dataDir, "previous.log")
	var logContent strings.Builder
	for _, album := range testAlbums {
		logContent.WriteString(fmt.Sprintf("skip %s; test skip condition\n", filepath.Join(env.albumsDir, album)))
	}
	if err := os.WriteFile(logFile, []byte(logContent.String()), 0644); err != nil {
		t.Fatalf("Failed to create previous log: %v", err)
	}

	// Set up database with skipped albums
	manager := CreateManager(t, env.dataDir, env.albumsDir)
	for _, album := range testAlbums {
		if err := manager.DB.AddNewAlbum(album, time.Now()); err != nil {
			t.Fatalf("Failed to add album: %v", err)
		}
		if err := manager.DB.MarkAsSkipped(album); err != nil {
			t.Fatalf("Failed to mark album as skipped: %v", err)
		}
	}
	manager.Close()

	// Run retry-skips command with mock beet
	cleanup := mockbeet.Mock(t, env.dataDir)
	defer cleanup()
	output, err := runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"retry-skips")
	if err != nil {
		t.Errorf("Retry-skips command failed: %v\nOutput: %s", err, output)
	}

	// Verify at least one album was imported
	manager2 := CreateManager(t, env.dataDir, env.albumsDir)
	defer manager2.Close()

	imported, err := manager2.DB.GetImportedAlbums()
	if err != nil {
		t.Fatalf("Failed to get imported albums: %v", err)
	}

	if len(imported) == 0 {
		t.Errorf("No albums were imported after retry-skips command")
	}
}

func TestHandleErrorsCommand(t *testing.T) {
	env := setupTestEnv(t)

	// Create test albums
	testAlbums := []string{
		"failed_album1",
		"failed_album2",
	}
	fixtures.CreateTestAlbums(t, env.albumsDir, time.Now(), testAlbums...)

	// First run setup to mark albums as failed
	logFile := filepath.Join(env.dataDir, "previous.log")
	var logContent strings.Builder
	for _, album := range testAlbums {
		logContent.WriteString(fmt.Sprintf("fail %s; test fail condition\n", filepath.Join(env.albumsDir, album)))
	}
	if err := os.WriteFile(logFile, []byte(logContent.String()), 0644); err != nil {
		t.Fatalf("Failed to create previous log: %v", err)
	}

	// Run handle-errors command with mock beet
	cleanup := mockbeet.Mock(t, env.dataDir)
	defer cleanup()
	output, err := runBinary(env.homeDir,
		"--data-dir", env.dataDir,
		"--flac-dir", env.albumsDir,
		"handle-errors")
	if err != nil {
		t.Errorf("Handle-errors command failed: %v\nOutput: %s", err, output)
	}
}

// CreateManager creates a new manager instance for testing
func CreateManager(t *testing.T, dataDir, albumsDir string) *beetman.BeetImportManager {
	t.Helper()
	manager, err := beetman.New(beetman.Options{
		DataDir:   dataDir,
		AlbumsDir: albumsDir,
	})
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}
	return manager
}

func TestStatsCommand(t *testing.T) {
	env := setupTestEnv(t)

	// Add albums with different statuses
	testTime := time.Now().UTC().Truncate(time.Second)
	runBinary(env.homeDir, "--data-dir", env.dataDir, "--flac-dir", env.albumsDir, "setup", "--cutoff-time", testTime.Format(time.RFC3339), "--previous-log", "")

	// Create test albums
	fixtures.CreateTestAlbums(t, env.albumsDir, testTime,
		"imported_album",
		"skipped_album",
		"failed_album",
	)

	// Mark albums with different statuses
	manager := CreateManager(t, env.dataDir, env.albumsDir)
	manager.DB.AddNewAlbum("imported_album", testTime)
	manager.DB.MarkAsImported("imported_album")
	manager.DB.AddNewAlbum("skipped_album", testTime)
	manager.DB.MarkAsSkipped("skipped_album")
	manager.DB.AddNewAlbum("failed_album", testTime)
	manager.DB.MarkAsFailed("failed_album")
	manager.Close()

	// Run stats command
	output, err := runBinary(env.homeDir, "--data-dir", env.dataDir, "--flac-dir", env.albumsDir, "stats")
	if err != nil {
		t.Fatalf("Stats command failed: %v", err)
	}

	// Verify output
	expectedOutputs := []string{"imported: 1", "skipped: 1", "failed: 1"}
	for _, expected := range expectedOutputs {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected output to contain %q, got %q", expected, output)
		}
	}
}

func TestStatsConcurrent(t *testing.T) {
	env := setupTestEnv(t)

	// First run setup to add some data
	testTime := time.Now().UTC().Truncate(time.Second)
	runBinary(env.homeDir, "--data-dir", env.dataDir, "--flac-dir", env.albumsDir, "setup", "--cutoff-time", testTime.Format(time.RFC3339), "--previous-log", "")

	// Create test albums and set their status
	manager := CreateManager(t, env.dataDir, env.albumsDir)
	manager.DB.AddNewAlbum("imported_album", testTime)
	manager.DB.MarkAsImported("imported_album")
	manager.DB.AddNewAlbum("skipped_album", testTime)
	manager.DB.MarkAsSkipped("skipped_album")
	manager.DB.AddNewAlbum("failed_album", testTime)
	manager.DB.MarkAsFailed("failed_album")
	manager.Close()

	// Run stats command while another command is running
	// First start a long-running command in the background
	cmdChan := make(chan error)
	go func() {
		_, err := runBinary(env.homeDir, "--data-dir", env.dataDir, "--flac-dir", env.albumsDir, "import")
		cmdChan <- err
	}()

	// Give the import command time to start and acquire the lock
	time.Sleep(100 * time.Millisecond)

	// Now run stats command - this should work even though import is running
	output, err := runBinary(env.homeDir, "--data-dir", env.dataDir, "--flac-dir", env.albumsDir, "stats")
	if err != nil {
		t.Errorf("Stats command failed while import was running: %v", err)
	}

	// Verify stats output
	expectedOutputs := []string{"imported: 1", "skipped: 1", "failed: 1"}
	for _, expected := range expectedOutputs {
		if !strings.Contains(output, expected) {
			t.Errorf("Expected output to contain %q, got %q", expected, output)
		}
	}

	// Wait for import command to finish
	if err := <-cmdChan; err != nil {
		t.Errorf("Import command failed: %v", err)
	}
}

func TestHandleSkipCommand(t *testing.T) {
	env := setupTestEnv(t)

	// Create manager with some skipped albums for testing
	manager, err := beetman.New(beetman.Options{
		DataDir:   env.dataDir,
		AlbumsDir: env.albumsDir,
	})
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Add a skipped album
	if err := manager.DB.AddNewAlbum("skipped_album_with_sobb_mall", time.Now()); err != nil {
		t.Fatalf("Failed to add album: %v", err)
	}
	if err := manager.DB.MarkAsSkipped("skipped_album_with_sobb_mall"); err != nil {
		t.Fatalf("Failed to mark album as skipped: %v", err)
	}

	manager.Close() // Close manager to release lock

	// Test with no search term
	t.Run("no search term", func(t *testing.T) {
		cmd := exec.Command(binaryPath, "--data-dir="+env.dataDir, "--flac-dir="+env.albumsDir, "handle-skip")
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Error("Expected error for missing search term, got nil")
			t.Logf("Output: %s", output)
		}
	})

	// Test with search term
	t.Run("with search term", func(t *testing.T) {
		cmd := exec.Command(binaryPath, "--data-dir="+env.dataDir, "--flac-dir="+env.albumsDir, "handle-skip", "sobb")

		// Mock the beet executable for this test
		cleanup := mockbeet.Mock(t, env.dataDir)
		defer cleanup()

		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("Failed to run handle-skip command: %v", err)
			t.Logf("Output: %s", output)
		}

		// Check that output contains expected message
		if !strings.Contains(string(output), "found 1 matching skipped albums") {
			t.Errorf("Output didn't contain expected message, got: %s", output)
		}
	})
}
