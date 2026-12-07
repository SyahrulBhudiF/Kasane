package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConnectionConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "connection.json")
	cfg := connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root-1", RootName: "Kasane", DriveID: "drive-1",
	}
	if err := saveConnectionConfig(path, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := loadConnectionConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Provider != cfg.Provider || got.RootID != cfg.RootID || got.RootName != cfg.RootName ||
		got.ClientID != cfg.ClientID || got.DriveID != cfg.DriveID {
		t.Fatalf("config = %+v", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"access_token", "refresh_token", "Bearer ", "clientSecret"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("config contains secret field %q: %s", forbidden, data)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestConnectionConfigMissingAndInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connection.json")
	cfg, err := loadConnectionConfig(path)
	if err != nil || cfg.RootID != "" {
		t.Fatalf("missing config = %+v, %v", cfg, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConnectionConfig(path); err == nil {
		t.Fatal("corrupt config loaded")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"provider":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConnectionConfig(path); err == nil {
		t.Fatal("unknown provider loaded")
	}
	if err := os.WriteFile(path, []byte(`{"version":9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConnectionConfig(path); err == nil {
		t.Fatal("unknown version loaded")
	}
}

func TestConnectionConfigNeverWritesClientSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connection.json")
	cfg := connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", ClientSecret: "legacy-secret",
		RootID: "root-1", RootName: "Kasane",
	}
	if err := saveConnectionConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "legacy-secret") || strings.Contains(string(data), "clientSecret") {
		t.Fatalf("settings wrote a client secret: %s", data)
	}
	got, err := loadConnectionConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientSecret != "" {
		t.Fatalf("loaded secret = %q", got.ClientSecret)
	}
}

func TestDefaultConfigPath(t *testing.T) {
	path, err := defaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, filepath.Join("kasane", "connection.json")) {
		t.Fatalf("path = %q", path)
	}
}
