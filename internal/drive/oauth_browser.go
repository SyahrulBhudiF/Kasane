package drive

import (
	"fmt"
	"os/exec"
	"runtime"
)

// OpenSystemBrowser opens rawURL in the user's default browser. It is the
// production opener for Authorize; the URL is an authorization URL and never
// contains a token or authorization code.
func OpenSystemBrowser(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("drive: open system browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
