package sync

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// FileStore keeps an atomic JSON checkpoint followed by newline-terminated
// updates. A checkpoint replaces both together, including any torn tail.
type FileStore struct {
	path string
}

type journalUpdate struct {
	Items          []Item         `json:"items,omitempty"`
	Committed      string         `json:"committed,omitempty"`
	Baseline       *BaselineEntry `json:"baseline,omitempty"`
	RemoveBaseline string         `json:"removeBaseline,omitempty"`
	QuotaRetryAt   time.Time      `json:"quotaRetryAt"`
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
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&state); err != nil {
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
	tail := data[decoder.InputOffset():]
	if len(tail) == 0 {
		return state, nil
	}
	if tail[0] != '\n' {
		if len(bytes.TrimSpace(tail)) == 0 {
			return state, nil
		}
		return ExecutorState{}, fmt.Errorf("%w: invalid checkpoint boundary", ErrStateMismatch)
	}
	tail = tail[1:]
	if len(tail) == 0 {
		return state, nil
	}
	indexes := make(map[string]int, len(state.Items))
	for i, item := range state.Items {
		indexes[item.ID] = i
	}
	for len(tail) > 0 {
		line, rest, complete := bytes.Cut(tail, []byte{'\n'})
		if !complete {
			break // An interrupted append cannot authorize an effect.
		}
		tail = rest
		var update journalUpdate
		if err := json.Unmarshal(line, &update); err != nil {
			return ExecutorState{}, fmt.Errorf("%w: invalid journal update: %v", ErrStateMismatch, err)
		}
		for _, item := range update.Items {
			i, ok := indexes[item.ID]
			if !ok {
				return ExecutorState{}, fmt.Errorf("%w: update for missing item", ErrStateMismatch)
			}
			state.Items[i] = item
		}
		if update.Committed != "" {
			i, ok := indexes[update.Committed]
			if !ok {
				return ExecutorState{}, fmt.Errorf("%w: commit for missing item", ErrStateMismatch)
			}
			delete(indexes, update.Committed)
			state.Items[i] = Item{}
			if state.Completed == nil {
				state.Completed = make(map[string]bool)
			}
			state.Completed[update.Committed] = true
		}
		if update.Baseline != nil {
			state.Baseline[update.Baseline.Path] = *update.Baseline
		}
		if update.RemoveBaseline != "" {
			delete(state.Baseline, update.RemoveBaseline)
		}
		state.QuotaRetryAt = update.QuotaRetryAt
	}
	state.Items = slices.DeleteFunc(state.Items, func(item Item) bool { return item.ID == "" })
	pruneCompleted(&state)
	return state, nil
}

// appendUpdate flushes an effect's checkpoint before its caller can proceed.
// There is one executor writer per pair, and it holds its lock during writes.
func (s *FileStore) appendUpdate(update journalUpdate) error {
	data, err := json.Marshal(update)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return f.Sync()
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
	if err := os.Rename(name, s.path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
