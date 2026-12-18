package sync

import (
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// ExecutorStateVersion is the durable queue schema.
const ExecutorStateVersion = 1

// Store persists the executor state. Save must be atomic.
type Store interface {
	Load() (ExecutorState, error)
	Save(ExecutorState) error
}

// ExecutorOptions configures a durable transfer executor.
type ExecutorOptions struct {
	RootID             RootID
	RootPath           string
	Provider           storage.Provider
	Store              Store
	Workers            int
	MaxQueue           int // Optional admission limit for callers that submit their own batches.
	MaxAttempts        int // Limits integrity retries. Explicitly retryable provider errors keep backing off.
	RetryBase          time.Duration
	RetryMax           time.Duration
	ResumableThreshold int64
	ChunkSize          int
	AllowDestructive   bool
	Clock              func() time.Time
}

// ExecutorState is the durable queue and last-common state.
type ExecutorState struct {
	Version      int            `json:"version"`
	RootID       RootID         `json:"rootID"`
	Paused       bool           `json:"paused,omitempty"`
	QuotaRetryAt time.Time      `json:"quotaRetryAt,omitempty"`
	Cursor       storage.Cursor `json:"cursor,omitempty"`
	Items        []Item         `json:"items,omitempty"`
	Baseline     Baseline       `json:"baseline,omitempty"`
	// Completed records dependencies that committed. A queued item with a
	// DependsOn waits for its entry; the map is pruned when nothing needs it.
	Completed map[string]bool `json:"completed,omitempty"`
}

// ItemState is the durable lifecycle of one queued effect.
type ItemState uint8

const (
	ItemQueued ItemState = iota + 1
	ItemRunning
	ItemStaged
	ItemVerifying
	ItemRetryable
	ItemBlocked
	ItemCommitted
)

// String returns a stable state name.
func (s ItemState) String() string {
	switch s {
	case ItemQueued:
		return "queued"
	case ItemRunning:
		return "running"
	case ItemStaged:
		return "staged"
	case ItemVerifying:
		return "verifying"
	case ItemRetryable:
		return "retryable"
	case ItemBlocked:
		return "blocked"
	case ItemCommitted:
		return "committed"
	default:
		return "unknown"
	}
}

// Item is one durable action.
type Item struct {
	ID           string           `json:"id"`
	Action       Action           `json:"action"`
	State        ItemState        `json:"state"`
	Attempts     int              `json:"attempts,omitempty"`
	NextAttempt  time.Time        `json:"nextAttempt,omitempty"`
	BytesDone    int64            `json:"bytesDone,omitempty"`
	BytesTotal   int64            `json:"bytesTotal,omitempty"`
	UploadToken  string           `json:"uploadToken,omitempty"`
	UploadOffset int64            `json:"uploadOffset,omitempty"`
	FolderID     storage.ObjectID `json:"folderID,omitempty"`
	TempPath     string           `json:"tempPath,omitempty"`
	DownloadHash string           `json:"downloadHash,omitempty"`
	LastError    string           `json:"lastError,omitempty"`
	Recovered    bool             `json:"recovered,omitempty"`
	BlockedAt    time.Time        `json:"blockedAt,omitempty"`
}

// Update is one progress notification. A slow consumer may miss updates;
// Status is the authoritative snapshot.
type Update struct {
	ItemID     string
	Path       string
	Kind       ActionKind
	State      ItemState
	BytesDone  int64
	BytesTotal int64
	Attempts   int
	Err        string
}

// ItemStatus is an immutable item snapshot.
type ItemStatus struct {
	ID         string
	Path       string
	Kind       ActionKind
	State      ItemState
	BytesDone  int64
	BytesTotal int64
	Attempts   int
	LastError  string
}

// ExecutorStatus is an immutable executor snapshot.
type ExecutorStatus struct {
	RootID      RootID
	Paused      bool
	StorageFull bool
	Fatal       string
	Total       int
	Running     int
	Queued      int
	Retryable   int
	Blocked     int
	Items       []ItemStatus
}
