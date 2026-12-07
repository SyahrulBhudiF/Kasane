package history

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func validateBlobID(id string) bool {
	if len(id) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (s *Store) blobPath(id string) string {
	return filepath.Join(s.blobDir, id[:2], id)
}

func (s *Store) hasBlob(id string) bool {
	if !validateBlobID(id) {
		return false
	}
	info, err := os.Stat(s.blobPath(id))
	return err == nil && info.Mode().IsRegular()
}

// commitBlob moves a fully written, synced temp file into the content-
// addressed store. The temp file must be in blobDir.
func (s *Store) commitBlob(tmpPath, id string) error {
	path := s.blobPath(id)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		tmpInfo, statErr := os.Stat(tmpPath)
		if statErr == nil && tmpInfo.Size() == info.Size() {
			return os.Remove(tmpPath)
		}
		// A same-ID blob with the wrong size is a partial/corrupt write.
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	syncDir(dir)
	syncDir(s.blobDir)
	return nil
}

func (s *Store) openBlob(id string) (*os.File, error) {
	if !validateBlobID(id) {
		return nil, fmt.Errorf("%w: bad blob id", ErrCorruptSnapshot)
	}
	f, err := os.Open(s.blobPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrBlobMissing, id)
	}
	return f, err
}

// gcBlobs removes blobs not referenced by a retained manifest or protected
// by a pending restore or conflict.
func (s *Store) gcBlobs(referenced, protected map[string]struct{}) (int, int64, error) {
	removed, freed := 0, int64(0)
	entries, err := os.ReadDir(s.blobDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	for _, prefix := range entries {
		if !prefix.IsDir() || len(prefix.Name()) != 2 {
			continue
		}
		dir := filepath.Join(s.blobDir, prefix.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return removed, freed, err
		}
		for _, f := range files {
			name := f.Name()
			if strings.HasPrefix(name, ".tmp-") {
				continue
			}
			if _, ok := referenced[name]; ok {
				continue
			}
			if _, ok := protected[name]; ok {
				continue
			}
			info, err := f.Info()
			if err != nil {
				return removed, freed, err
			}
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return removed, freed, err
			}
			removed++
			freed += info.Size()
		}
		_ = os.Remove(dir) // succeeds only when empty
	}
	return removed, freed, nil
}
