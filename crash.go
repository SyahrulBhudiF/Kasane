package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
)

// crashLogPath is where Kasane writes a crash report after startup. MyGO sets
// its own crash.log before the app is ready; Kasane overrides that output with
// an owner-only file once the window exists.
func crashLogPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "kasane", "crash.log"), nil
}

func configureCrashLog() {
	path, err := crashLogPath()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.Chmod(filepath.Dir(path), 0o700)
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		_ = os.Truncate(path, 0)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return
	}
	// SetCrashOutput duplicates the descriptor, so the file can be closed.
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		_ = f.Close()
		return
	}
	_ = f.Close()
}
