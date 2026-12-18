package sync

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ConfigVersion is the only configuration schema this build reads and writes.
const ConfigVersion = 1

// Config is the persisted list of selected roots and their rules.
type Config struct {
	Version int          `json:"version"`
	Roots   []RootConfig `json:"roots"`
}

// RootConfig is one selected root. Fingerprint is optional and lets the
// watcher refuse a different directory that replaced the original path.
type RootConfig struct {
	ID           RootID    `json:"id"`
	Path         string    `json:"path"`
	Fingerprint  string    `json:"fingerprint,omitempty"`
	Rules        Rules     `json:"rules"`
	Direction    Direction `json:"direction,omitempty"`
	AccountID    string    `json:"accountId,omitempty"`
	RemoteID     string    `json:"remoteId,omitempty"`
	RemoteName   string    `json:"remoteName,omitempty"`
	ConnectionID string    `json:"connectionId,omitempty"`
	Disabled     bool      `json:"disabled,omitempty"`
}

type Direction string

const (
	TwoWay       Direction = ""
	UploadOnly   Direction = "upload"
	DownloadOnly Direction = "download"
)

func (d Direction) Allows(kind ActionKind) bool {
	return d == TwoWay || d == UploadOnly && (kind == ActionUpload || kind == ActionCreateRemoteFolder) ||
		d == DownloadOnly && (kind == ActionDownload || kind == ActionCopyLocal)
}

// LoadConfig reads path. A missing file returns an empty current-version
// configuration; malformed or inconsistent files return ErrInvalidConfig.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{Version: ConfigVersion}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// SaveConfig validates c and replaces path atomically. The temporary file and
// the final file are readable only by the current user.
func SaveConfig(path string, c Config) error {
	if c.Version == 0 {
		c.Version = ConfigVersion
	}
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kasane-config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Validate checks the schema, root paths, rule syntax, and root overlap.
func (c Config) Validate() error {
	if c.Version != ConfigVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidConfig, c.Version)
	}
	seenID := make(map[RootID]struct{}, len(c.Roots))
	seenRemote := make(map[[3]string]struct{})
	for i, root := range c.Roots {
		if root.ID == "" {
			return fmt.Errorf("%w: root %d has no ID", ErrInvalidConfig, i)
		}
		if _, ok := seenID[root.ID]; ok {
			return fmt.Errorf("%w: duplicate root ID %q", ErrInvalidConfig, root.ID)
		}
		seenID[root.ID] = struct{}{}
		if root.RemoteID != "" {
			key := [3]string{root.AccountID, root.ConnectionID, root.RemoteID}
			if _, ok := seenRemote[key]; ok {
				return fmt.Errorf("%w: duplicate remote folder for root %d", ErrInvalidConfig, i)
			}
			seenRemote[key] = struct{}{}
		}
		if root.Path == "" || !filepath.IsAbs(root.Path) {
			return fmt.Errorf("%w: root %q needs an absolute path", ErrInvalidConfig, root.ID)
		}
		clean := filepath.Clean(root.Path)
		if clean == string(filepath.Separator) || clean == filepath.VolumeName(clean)+string(filepath.Separator) {
			return fmt.Errorf("%w: root %q is a filesystem root", ErrInvalidConfig, root.ID)
		}
		if err := root.Rules.Validate(); err != nil {
			return fmt.Errorf("%w: root %q: %v", ErrInvalidConfig, root.ID, err)
		}
		switch root.Direction {
		case TwoWay, UploadOnly, DownloadOnly:
		default:
			return fmt.Errorf("%w: root %q has unknown sync direction", ErrInvalidConfig, root.ID)
		}
	}
	for i := range c.Roots {
		for j := i + 1; j < len(c.Roots); j++ {
			if pathsOverlap(c.Roots[i].Path, c.Roots[j].Path) {
				return fmt.Errorf("%w: roots %q and %q overlap", ErrInvalidConfig, c.Roots[i].ID, c.Roots[j].ID)
			}
		}
	}
	return nil
}

func pathsOverlap(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	return pathContains(a, b) || pathContains(b, a)
}

func pathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
