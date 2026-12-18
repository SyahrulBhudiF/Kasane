package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// diagnostics returns a support report that contains no credential, root name,
// path, file name, upload session, or raw provider error. The caller holds
// a.mu, as the view does while building a frame.
func (a *app) diagnostics() string {
	var b strings.Builder
	b.WriteString("Kasane diagnostics\n")
	fmt.Fprintf(&b, "provider: %s\n", providerName(a.cfg.Provider))
	fmt.Fprintf(&b, "accounts: %d\n", len(a.manager.order))
	fmt.Fprintf(&b, "status: %s\n", statusName(a.status))
	fmt.Fprintf(&b, "root: %s\n", opaqueID(a.cfg.RootID))
	b.WriteString("credential: os-keyring\n")
	fmt.Fprintf(&b, "error: %s\n", errorCategory(a.err))
	return b.String()
}

func providerName(provider string) string {
	switch provider {
	case providerGoogleDrive:
		return providerGoogleDrive
	case "":
		return "none"
	default:
		return "unknown"
	}
}

func statusName(status connectionStatus) string {
	switch status {
	case statusDisconnected:
		return "disconnected"
	case statusChecking:
		return "checking"
	case statusConnecting:
		return "connecting"
	case statusDisconnecting:
		return "disconnecting"
	case statusConnected:
		return "connected"
	case statusReconnect:
		return "reconnect"
	case statusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// opaqueID keeps a stable correlation value without exposing a provider ID.
func opaqueID(id string) string {
	if id == "" {
		return "none"
	}
	sum := sha256.Sum256([]byte(id))
	return "sha256:" + hex.EncodeToString(sum[:6])
}

func errorCategory(message string) string {
	switch {
	case message == "":
		return "none"
	case strings.HasPrefix(message, "OS keyring"):
		return "credential-store"
	case strings.HasPrefix(message, "Connection settings"):
		return "settings"
	case strings.Contains(message, "sign-in"), strings.Contains(message, "authoriz"):
		return "authorization"
	default:
		return "connection"
	}
}
