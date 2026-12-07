package main

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
)

func TestCrashLogIsOwnerOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG cache path assertion is Linux-specific")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
	configureCrashLog()
	path, err := crashLogPath()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(filepath.Dir(path)) != "kasane" || filepath.Base(path) != "crash.log" {
		t.Fatalf("crash log path = %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("crash log mode = %o, want 600", info.Mode().Perm())
	}
}
