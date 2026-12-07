//go:build !windows

package history

import "os"

// syncDir makes a directory entry update durable before a dependent write.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
