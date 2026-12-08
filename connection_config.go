package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const providerGoogleDrive = "google-drive"

// connectionConfig is connection metadata. OAuth tokens live only in the OS
// keyring. ClientID identifies the desktop app that authorized the saved token.
type connectionConfig struct {
	Version  int    `json:"version"`
	Provider string `json:"provider,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	// Read only from older settings files, then moved into the keyring. It is
	// never written by saveConnectionConfig.
	ClientSecret string `json:"clientSecret,omitempty"`
	RootID       string `json:"rootId,omitempty"`
	RootName     string `json:"rootName,omitempty"`
	DriveID      string `json:"driveId,omitempty"`
	// targetRoot is a runtime-only override from a saved folder pairing. The
	// keyring token stays bound to RootID, the original connection anchor.
	targetRoot string
}

func defaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find user config directory: %w", err)
	}
	return filepath.Join(dir, "kasane", "connection.json"), nil
}

func loadConnectionConfig(path string) (connectionConfig, error) {
	if path == "" {
		return connectionConfig{}, errors.New("connection config path is empty")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return connectionConfig{Version: 1}, nil
	}
	if err != nil {
		return connectionConfig{}, fmt.Errorf("read connection config: %w", err)
	}
	var cfg connectionConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return connectionConfig{}, fmt.Errorf("decode connection config: %w", err)
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Version != 1 {
		return connectionConfig{}, fmt.Errorf("unsupported connection config version %d", cfg.Version)
	}
	if cfg.Provider != "" && cfg.Provider != providerGoogleDrive {
		return connectionConfig{}, fmt.Errorf("unsupported storage provider %q", cfg.Provider)
	}
	return cfg, nil
}

func saveConnectionConfig(path string, cfg connectionConfig) error {
	if path == "" {
		return errors.New("connection config path is empty")
	}
	cfg.Version = 1
	// Credentials belong in the OS keyring. Never persist a client secret,
	// including one loaded from an older settings file.
	cfg.ClientSecret = ""
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'), 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(name)
	}
	if err := f.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
