package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	providerGoogleDrive = "google-drive"
	defaultAccountID    = "primary"
)

// accountConfig is persisted metadata for one Google Drive account. OAuth
// tokens live only in the OS keyring under KeyringKey.
type accountConfig struct {
	ID          string `json:"id"`
	Provider    string `json:"provider,omitempty"`
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	ClientID    string `json:"clientId,omitempty"`
	RootID      string `json:"rootId,omitempty"`
	RootName    string `json:"rootName,omitempty"`
	DriveID     string `json:"driveId,omitempty"`
	// KeyringKey names the OS keyring account slot. Empty uses the legacy
	// DefaultKeyringAccount ("oauth") for existing single-account profiles.
	KeyringKey string `json:"keyringKey,omitempty"`
}

func (a accountConfig) label() string {
	switch {
	case a.Email != "":
		return a.Email
	case a.DisplayName != "":
		return a.DisplayName
	case a.RootName != "":
		return a.RootName
	default:
		return "Google Drive"
	}
}

func (a accountConfig) tokenBindingAccountID() string {
	if a.KeyringKey == "" {
		return ""
	}
	return a.ID
}

func (a accountConfig) connectionID() string {
	provider := a.Provider
	if provider == "" {
		provider = providerGoogleDrive
	}
	if a.KeyringKey == "" {
		return syncPairID(provider, a.RootID, a.ClientID)
	}
	return syncPairID(provider, a.ID+":"+a.RootID, a.ClientID)
}

func (a accountConfig) asConnectionConfig(targetRoot string) connectionConfig {
	provider := a.Provider
	if provider == "" {
		provider = providerGoogleDrive
	}
	return connectionConfig{
		Version:    1,
		Provider:   provider,
		ClientID:   a.ClientID,
		RootID:     a.RootID,
		RootName:   a.RootName,
		DriveID:    a.DriveID,
		accountID:  a.tokenBindingAccountID(),
		targetRoot: targetRoot,
	}
}

// connectionConfig is connection metadata. OAuth tokens live only in the OS
// keyring. ClientID identifies the desktop app that authorized the saved token.
type connectionConfig struct {
	Version  int    `json:"version"`
	Provider string `json:"provider,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	// Read only from older settings files, then moved into the keyring. It is
	// never written by saveConnectionConfig.
	ClientSecret string          `json:"clientSecret,omitempty"`
	RootID       string          `json:"rootId,omitempty"`
	RootName     string          `json:"rootName,omitempty"`
	DriveID      string          `json:"driveId,omitempty"`
	Accounts     []accountConfig `json:"accounts,omitempty"`
	// accountID and targetRoot are runtime-only overrides when opening a
	// provider for a specific account and folder pairing.
	accountID  string
	targetRoot string
}

func (c connectionConfig) normalizedAccounts() []accountConfig {
	if len(c.Accounts) > 0 {
		out := make([]accountConfig, len(c.Accounts))
		for i, acct := range c.Accounts {
			if acct.Provider == "" {
				acct.Provider = providerGoogleDrive
			}
			out[i] = acct
		}
		return out
	}
	if c.Provider == providerGoogleDrive && c.RootID != "" {
		return []accountConfig{{
			ID:       defaultAccountID,
			Provider: c.Provider,
			ClientID: c.ClientID,
			RootID:   c.RootID,
			RootName: c.RootName,
			DriveID:  c.DriveID,
		}}
	}
	return nil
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
	seen := make(map[string]struct{}, len(cfg.Accounts))
	for i, acct := range cfg.Accounts {
		if acct.ID == "" {
			return connectionConfig{}, fmt.Errorf("account %d has no ID", i)
		}
		if _, dup := seen[acct.ID]; dup {
			return connectionConfig{}, fmt.Errorf("duplicate account ID %q", acct.ID)
		}
		seen[acct.ID] = struct{}{}
		if acct.Provider != "" && acct.Provider != providerGoogleDrive {
			return connectionConfig{}, fmt.Errorf("unsupported storage provider %q", acct.Provider)
		}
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
	if len(cfg.Accounts) > 0 {
		primary := cfg.Accounts[0]
		if primary.Provider == "" {
			primary.Provider = providerGoogleDrive
		}
		cfg.Provider = primary.Provider
		cfg.ClientID = primary.ClientID
		cfg.RootID = primary.RootID
		cfg.RootName = primary.RootName
		cfg.DriveID = primary.DriveID
	}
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
