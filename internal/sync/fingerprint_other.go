//go:build !unix

package sync

import "os"

// rootFingerprint is empty where the platform does not expose a stable file
// identity. The watcher then relies on os.SameFile while it is running and
// accepts the path after a restart.
func rootFingerprint(info os.FileInfo) string { return "" }

// fileIdentity is empty where the platform does not expose a stable file
// identity. A rename is reported as a removal plus an addition.
func fileIdentity(info os.FileInfo) string { return "" }
