package sync

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// RootInfo identifies an opened root.
type RootInfo struct {
	ID          RootID
	Path        string
	Fingerprint string
}

// NewRootID returns a random stable identifier for a new root selection.
func NewRootID() (RootID, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return RootID(hex.EncodeToString(b[:])), nil
}

type rootHandle struct {
	id          RootID
	path        string
	root        *os.Root
	info        os.FileInfo
	fingerprint string
}

func openRoot(id RootID, path, expectedFingerprint string) (*rootHandle, error) {
	if id == "" {
		return nil, fmt.Errorf("%w: root ID is required", ErrInvalidConfig)
	}
	if path == "" {
		return nil, fmt.Errorf("%w: root path is required", ErrRootUnavailable)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRootUnavailable, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRootUnavailable, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", ErrRootUnavailable, abs)
	}
	fingerprint := rootFingerprint(info)
	if expectedFingerprint != "" && fingerprint != "" && fingerprint != expectedFingerprint {
		return nil, fmt.Errorf("%w: %s is a different directory", ErrRootReplaced, abs)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRootUnavailable, err)
	}
	return &rootHandle{
		id:          id,
		path:        abs,
		root:        root,
		info:        info,
		fingerprint: fingerprint,
	}, nil
}

func (r *rootHandle) check() error {
	info, err := os.Stat(r.path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRootUnavailable, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrRootUnavailable, r.path)
	}
	if !os.SameFile(r.info, info) {
		return fmt.Errorf("%w: %s", ErrRootReplaced, r.path)
	}
	return nil
}

func (r *rootHandle) close() error { return r.root.Close() }

func (r *rootHandle) rootInfo() RootInfo {
	return RootInfo{ID: r.id, Path: r.path, Fingerprint: r.fingerprint}
}
