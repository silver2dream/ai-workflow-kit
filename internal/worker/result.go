// Package worker provides worker execution and result checking functionality.
package worker

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteFileAtomic writes data to a file atomically using tmp+rename pattern.
// This prevents file corruption if the process crashes during write.
//
// Platform notes:
// - On Unix: os.Rename is atomic and overwrites existing files
// - On Windows: os.Rename fails if destination exists, so we use backup+remove+rename
//
// On Windows, this function creates a backup before removing the original file.
// If the rename fails, the backup is restored to minimize data loss risk.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	tmpPath := path + ".tmp"
	bakPath := path + ".bak"

	if err := os.WriteFile(tmpPath, data, perm); err != nil {
		return fmt.Errorf("failed to write temp file: %w", err)
	}

	// Sync the temp file to ensure data is flushed to disk before rename
	// This is critical for data integrity - if sync fails, the data may not be durable
	if f, err := os.OpenFile(tmpPath, os.O_RDWR, 0); err == nil {
		syncErr := f.Sync()
		closeErr := f.Close()
		if syncErr != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("failed to sync temp file: %w", syncErr)
		}
		if closeErr != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("failed to close temp file: %w", closeErr)
		}
	}

	// Check if original file exists
	originalExists := false
	if _, err := os.Stat(path); err == nil {
		originalExists = true
		// Create backup of original file before removing
		if err := os.Rename(path, bakPath); err != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("failed to backup existing file: %w", err)
		}
	}

	// Rename temp file to target
	if err := os.Rename(tmpPath, path); err != nil {
		// Restore backup if rename failed
		if originalExists {
			_ = os.Rename(bakPath, path)
		}
		os.Remove(tmpPath) // cleanup on failure
		return fmt.Errorf("failed to rename temp file: %w", err)
	}

	// Success - remove backup
	if originalExists {
		_ = os.Remove(bakPath)
	}

	return nil
}
