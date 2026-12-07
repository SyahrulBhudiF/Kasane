//go:build windows

package history

// syncDir is a no-op on Windows. Windows denies FlushFileBuffers on a
// directory handle; file data is flushed before the atomic rename, which is
// the durable directory update this store relies on.
func syncDir(string) error { return nil }
