// Package history stores immutable snapshots of a local folder in
// content-addressed blobs and restores files or folders from them. It is
// independent of MyGO, sync execution, and provider SDKs.
package history

import (
	"errors"
	"io/fs"
	"time"
)

// StateVersion is the snapshot and index schema.
const StateVersion = 1

// SnapshotKind distinguishes automatic checkpoints from named snapshots.
type SnapshotKind uint8

const (
	// KindAutomatic is a checkpoint created by the sync engine or a timer.
	KindAutomatic SnapshotKind = iota + 1
	// KindManual is a snapshot the user named.
	KindManual
)

// EntryKind is the kind of a snapshot entry.
type EntryKind uint8

const (
	EntryFile EntryKind = iota + 1
	EntryDir
	EntryOther
)

// Entry is one file or directory in a snapshot or a current-tree observation.
// BlobID is the SHA-256 content hash for files.
type Entry struct {
	Path    string      `json:"path"`
	Kind    EntryKind   `json:"kind"`
	Size    int64       `json:"size,omitempty"`
	Mode    fs.FileMode `json:"mode,omitempty"`
	ModTime time.Time   `json:"modTime,omitempty"`
	BlobID  string      `json:"blobID,omitempty"`
}

// Snapshot is an immutable manifest.
type Snapshot struct {
	Version    int          `json:"version"`
	ID         string       `json:"id"`
	Kind       SnapshotKind `json:"kind"`
	Name       string       `json:"name,omitempty"`
	CreatedAt  time.Time    `json:"createdAt"`
	Entries    []Entry      `json:"entries"`
	TotalBytes int64        `json:"totalBytes"`
}

// Meta is the lightweight snapshot list record.
type Meta struct {
	ID         string       `json:"id"`
	Kind       SnapshotKind `json:"kind"`
	Name       string       `json:"name,omitempty"`
	CreatedAt  time.Time    `json:"createdAt"`
	Entries    int          `json:"entries"`
	TotalBytes int64        `json:"totalBytes"`
}

// DiffStatus describes one path between two snapshots.
type DiffStatus uint8

const (
	DiffAdded DiffStatus = iota + 1
	DiffRemoved
	DiffModified
	DiffUnchanged
)

// Diff is one snapshot comparison record.
type Diff struct {
	Path   string
	Status DiffStatus
	Before *Entry
	After  *Entry
}

// RestoreAction is one previewed restore effect.
type RestoreAction uint8

const (
	// RestoreCreate writes a missing file or directory.
	RestoreCreate RestoreAction = iota + 1
	// RestoreConflict means the current path differs from the snapshot.
	RestoreConflict
	// RestoreSkip leaves an unchanged path alone.
	RestoreSkip
	// RestoreMkdir creates a missing directory.
	RestoreMkdir
	// RestoreExtra is a current path not present in the snapshot. It is left
	// unchanged; restore never deletes it.
	RestoreExtra
)

// RestoreChange is one path in a restore preview.
type RestoreChange struct {
	Path     string
	Action   RestoreAction
	Reason   string
	Snapshot *Entry
	Current  *Entry
}

// RestorePlan is a preview of exactly which paths a restore would affect.
type RestorePlan struct {
	SnapshotID string
	Paths      []string
	Changes    []RestoreChange
	Conflicts  int
	Creates    int
	Extras     int
}

// RestoreOptions controls whether a preview's conflicts may be overwritten.
type RestoreOptions struct {
	Overwrite bool
}

// RestoreResult lists the paths a restore wrote, skipped, or left alone.
type RestoreResult struct {
	SnapshotID string
	Written    []string
	Skipped    []string
	Extras     []string
}

// Retention controls automatic snapshot pruning. Manual snapshots are kept
// unless KeepManual is false.
type Retention struct {
	KeepAutomatic int
	KeepManual    bool
}

// PruneOptions protects pending restores and conflict copies from retention.
type PruneOptions struct {
	ProtectedBlobs     []string
	ProtectedSnapshots []string
}

// PruneResult reports retention and garbage-collection effects.
type PruneResult struct {
	RemovedSnapshots int
	RemovedBlobs     int
	FreedBytes       int64
}

// Options configures a Store.
type Options struct {
	RootPath  string
	StateDir  string
	Filter    func(rel string, isDir bool) bool
	Clock     func() time.Time
	Retention *Retention
}

// Sentinel errors.
var (
	ErrStateInsideRoot  = errors.New("history: state directory is inside the root")
	ErrSnapshotNotFound = errors.New("history: snapshot not found")
	ErrPathNotFound     = errors.New("history: path not found in snapshot")
	ErrCorruptSnapshot  = errors.New("history: corrupt snapshot")
	ErrBlobMissing      = errors.New("history: snapshot blob is missing")
	ErrContentTooLarge  = errors.New("history: content exceeds the comparison limit")
	ErrSourceChanged    = errors.New("history: source changed while snapshotting")
	ErrRestoreConflict  = errors.New("history: restore conflicts with newer content")
	ErrInvalidPath      = errors.New("history: invalid path")
	ErrStoreClosed      = errors.New("history: store closed")
)
