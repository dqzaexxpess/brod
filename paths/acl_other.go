//go:build !windows

package paths

import "os"

// HardenFile вне Windows: права 0600.
func HardenFile(path string) error { return os.Chmod(path, 0o600) }

// HardenDir вне Windows: права 0700.
func HardenDir(path string) error { return os.Chmod(path, 0o700) }

// PruneDirGrants вне Windows ничего не делает: права каталога — 0700.
func PruneDirGrants(string) (int, error) { return 0, nil }
