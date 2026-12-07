package sync

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// FileStore persists an ExecutorState as an atomically replaced JSON file.
type FileStore struct {
	path string
}

// NewFileStore returns a store backed by path.
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

// Load reads the state, or returns a fresh current-version state when the file
// does not exist.
func (s *FileStore) Load() (ExecutorState, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return ExecutorState{Version: ExecutorStateVersion, Baseline: Baseline{}}, nil
	}
	if err != nil {
		return ExecutorState{}, err
	}
	var state ExecutorState
	if err := json.Unmarshal(data, &state); err != nil {
		return ExecutorState{}, fmt.Errorf("%w: %v", ErrStateMismatch, err)
	}
	if state.Version == 0 {
		state.Version = ExecutorStateVersion
	}
	if state.Version != ExecutorStateVersion {
		return ExecutorState{}, fmt.Errorf("%w: unsupported executor state version %d", ErrStateMismatch, state.Version)
	}
	if state.Baseline == nil {
		state.Baseline = Baseline{}
	}
	return state, nil
}

// Save replaces the state file atomically with owner-only permissions.
func (s *FileStore) Save(state ExecutorState) error {
	state.Version = ExecutorStateVersion
	if state.Baseline == nil {
		state.Baseline = Baseline{}
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kasane-executor-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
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
	return os.Rename(name, s.path)
}
