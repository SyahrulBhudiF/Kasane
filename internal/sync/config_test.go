package sync

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	want := Config{
		Version: ConfigVersion,
		Roots: []RootConfig{
			{
				ID:          "root-a",
				Path:        filepath.Join(dir, "a"),
				Fingerprint: "1:2",
				Rules: Rules{
					Include: []string{"docs", "**/*.md"},
					Exclude: []string{"**/.git", "**/*.tmp"},
				},
			},
			{
				ID:    "root-b",
				Path:  filepath.Join(dir, "b"),
				Rules: Rules{Exclude: []string{"cache"}},
			},
		},
	}
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded config = %+v, want %+v", got, want)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("config mode = %v, want 0600", info.Mode().Perm())
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "config.json" {
			t.Errorf("unexpected temporary file %q", entry.Name())
		}
	}
}

func TestLoadMissingConfig(t *testing.T) {
	got, err := LoadConfig(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != ConfigVersion || len(got.Roots) != 0 {
		t.Errorf("missing config = %+v, want empty version %d", got, ConfigVersion)
	}
}

func TestLoadInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("error = %v, want ErrInvalidConfig", err)
	}
}

func TestConfigValidate(t *testing.T) {
	dir := t.TempDir()
	valid := RootConfig{ID: "a", Path: filepath.Join(dir, "a")}
	cases := []struct {
		name string
		cfg  Config
	}{
		{"version", Config{Version: 99, Roots: []RootConfig{valid}}},
		{"missing ID", Config{Version: 1, Roots: []RootConfig{{Path: valid.Path}}}},
		{"relative path", Config{Version: 1, Roots: []RootConfig{{ID: "a", Path: "relative"}}}},
		{"filesystem root", Config{Version: 1, Roots: []RootConfig{{ID: "a", Path: string(filepath.Separator)}}}},
		{"duplicate ID", Config{Version: 1, Roots: []RootConfig{valid, {ID: "a", Path: filepath.Join(dir, "b")}}}},
		{"overlap", Config{Version: 1, Roots: []RootConfig{valid, {ID: "b", Path: filepath.Join(valid.Path, "child")}}}},
		{"rules", Config{Version: 1, Roots: []RootConfig{{ID: "a", Path: valid.Path, Rules: Rules{Exclude: []string{"../x"}}}}}},
	}
	for _, tc := range cases {
		if err := tc.cfg.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
	if err := (Config{Version: 1, Roots: []RootConfig{valid}}).Validate(); err != nil {
		t.Errorf("valid config: %v", err)
	}
}

func TestPathsOverlap(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	if !pathsOverlap(a, filepath.Join(a, "child")) {
		t.Error("parent and child must overlap")
	}
	if pathsOverlap(a, b) {
		t.Error("siblings must not overlap")
	}
	if !pathsOverlap(a, a) {
		t.Error("a path overlaps itself")
	}
}

func TestConfigMultiAccountIsolation(t *testing.T) {
	dir := t.TempDir()
	personal := filepath.Join(dir, "personal")
	work := filepath.Join(dir, "work")
	cfg := Config{
		Version: ConfigVersion,
		Roots: []RootConfig{
			{ID: "p1", Path: personal, AccountID: "acct-personal", ConnectionID: "conn-1", RemoteID: "folder-1"},
			{ID: "p2", Path: work, AccountID: "acct-work", ConnectionID: "conn-2", RemoteID: "folder-1"},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("distinct accounts with separate local folders should validate: %v", err)
	}
	// Duplicate remote folder within the same account must be rejected.
	dupSameAccount := Config{
		Version: ConfigVersion,
		Roots: []RootConfig{
			{ID: "p1", Path: personal, AccountID: "acct-work", ConnectionID: "conn-2", RemoteID: "folder-1"},
			{ID: "p2", Path: work, AccountID: "acct-work", ConnectionID: "conn-2", RemoteID: "folder-1"},
		},
	}
	if err := dupSameAccount.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("same-account duplicate remote folder = %v, want ErrInvalidConfig", err)
	}
	// Overlapping local paths across different accounts must be rejected.
	overlapAcrossAccounts := Config{
		Version: ConfigVersion,
		Roots: []RootConfig{
			{ID: "p1", Path: personal, AccountID: "acct-personal", ConnectionID: "conn-1", RemoteID: "folder-1"},
			{ID: "p2", Path: filepath.Join(personal, "sub"), AccountID: "acct-work", ConnectionID: "conn-2", RemoteID: "folder-2"},
		},
	}
	if err := overlapAcrossAccounts.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("cross-account overlapping local folder = %v, want ErrInvalidConfig", err)
	}
}
