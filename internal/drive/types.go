// Package drive implements the storage.Provider contract for Google Drive.
//
// It uses the Drive REST API directly, not the Google API SDK. The sync core
// never imports this package; the composition layer selects it and supplies an
// authorized HTTP client.
package drive

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

const (
	// FolderMimeType is Drive's folder MIME type.
	FolderMimeType = "application/vnd.google-apps.folder"
	// ShortcutMimeType is Drive's shortcut MIME type.
	ShortcutMimeType = "application/vnd.google-apps.shortcut"

	defaultAPIBase    = "https://www.googleapis.com/drive/v3"
	defaultUploadBase = "https://www.googleapis.com/upload/drive/v3"
)

// Options configures one selected Drive root.
type Options struct {
	Connection storage.ConnectionID
	RootID     storage.ObjectID
	// DriveID is required for a root in a shared drive.
	DriveID string
	// HTTPClient must be authorized for the Drive scopes. The adapter never
	// reads or stores credentials.
	HTTPClient    *http.Client
	APIBaseURL    string
	UploadBaseURL string
	PageSize      int
	// MaxSimpleWrite bounds Write's in-memory multipart path. Larger files
	// should use ResumableUpload.
	MaxSimpleWrite int64
}

// Issue is an object the adapter deliberately did not expose as an ordinary
// file or folder. Issues are data for the UI/composition, not log lines.
type Issue struct {
	ID       storage.ObjectID
	Name     string
	MimeType string
	Detail   string
}

// Adapter is a storage.Provider for one Drive folder. It is safe for
// concurrent use.
type Adapter struct {
	mu sync.Mutex

	connection storage.ConnectionID
	rootID     storage.ObjectID
	driveID    string
	httpClient *http.Client
	apiBase    string
	uploadBase string
	pageSize   int
	maxSimple  int64

	caps storage.Capabilities
	// known maps observed IDs to their parent ID so a later change outside
	// the root can be reported as RemovalMovedOut and a folder removal can
	// clear its known subtree.
	known  map[storage.ObjectID]storage.ObjectID
	issues map[storage.ObjectID]Issue

	sessions map[string]*uploadSession
}

type uploadSession struct {
	mu       sync.Mutex
	url      string
	req      storage.UploadRequest
	offset   int64
	complete bool
	object   storage.Object
}

// New creates an adapter. Root is fetched lazily by Root so connection errors
// surface through the provider contract.
func New(opts Options) (*Adapter, error) {
	if opts.RootID == "" {
		return nil, fmt.Errorf("drive: root ID is required")
	}
	if opts.HTTPClient == nil {
		return nil, fmt.Errorf("drive: authorized HTTP client is required")
	}
	if opts.Connection == "" {
		opts.Connection = "google-drive"
	}
	if opts.APIBaseURL == "" {
		opts.APIBaseURL = defaultAPIBase
	}
	if opts.UploadBaseURL == "" {
		opts.UploadBaseURL = defaultUploadBase
	}
	opts.APIBaseURL = strings.TrimRight(opts.APIBaseURL, "/")
	opts.UploadBaseURL = strings.TrimRight(opts.UploadBaseURL, "/")
	if opts.PageSize <= 0 {
		opts.PageSize = 100
	}
	if opts.PageSize > 1000 {
		opts.PageSize = 1000
	}
	if opts.MaxSimpleWrite <= 0 {
		opts.MaxSimpleWrite = 8 << 20
	}
	return &Adapter{
		connection: opts.Connection,
		rootID:     opts.RootID,
		driveID:    opts.DriveID,
		httpClient: opts.HTTPClient,
		apiBase:    opts.APIBaseURL,
		uploadBase: opts.UploadBaseURL,
		pageSize:   opts.PageSize,
		maxSimple:  opts.MaxSimpleWrite,
		caps: storage.Capabilities{
			ChangeFeed:      true,
			ResumableUpload: true,
			FolderCreate:    true,
			// Drive v3 does not document a server-enforced If-Match for
			// content updates or deletes. Never blind-overwrite.
			ConditionalUpdate: false,
			ConditionalDelete: false,
		},
		known:    make(map[storage.ObjectID]storage.ObjectID),
		issues:   make(map[storage.ObjectID]Issue),
		sessions: make(map[string]*uploadSession),
	}, nil
}

// Root validates and returns the selected folder.
func (a *Adapter) Root(ctx context.Context) (storage.Root, error) {
	file, err := a.getFile(ctx, a.rootID)
	if err != nil {
		return storage.Root{}, err
	}
	if file.Trashed {
		return storage.Root{}, storage.ErrNotFound
	}
	kind, issue := classify(file)
	if issue != nil {
		a.recordIssue(*issue)
		return storage.Root{}, fmt.Errorf("%w: %s", storage.ErrUnsupported, issue.Detail)
	}
	if kind != storage.KindFolder {
		return storage.Root{}, fmt.Errorf("%w: Drive root is not a folder", storage.ErrInvalidRequest)
	}
	if file.DriveID != "" && a.driveID == "" {
		return storage.Root{}, fmt.Errorf("%w: shared-drive root requires DriveID", storage.ErrUnsupported)
	}
	if a.driveID != "" && file.DriveID != "" && file.DriveID != a.driveID {
		return storage.Root{}, fmt.Errorf("%w: root is not in the configured shared drive", storage.ErrNotVisible)
	}
	root := storage.Root{
		Connection:   a.connection,
		ID:           storage.ObjectID(file.ID),
		Name:         file.Name,
		Capabilities: a.capabilities(),
	}
	return root, nil
}

func (a *Adapter) capabilities() storage.Capabilities {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.caps
}

// setCapabilities is a test seam for the shared contract suite. Production
// capabilities are fixed by New.
func (a *Adapter) setCapabilities(c storage.Capabilities) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.caps = c
}

// Issues returns a stable snapshot of unsupported objects encountered.
func (a *Adapter) Issues() []Issue {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Issue, 0, len(a.issues))
	for _, issue := range a.issues {
		out = append(out, issue)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Detail < out[j].Detail
	})
	return out
}

func (a *Adapter) recordIssue(issue Issue) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.issues[issue.ID]; !ok {
		a.issues[issue.ID] = issue
	}
}

func (a *Adapter) remember(obj storage.Object) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.known[obj.ID] = obj.Parent
}

func (a *Adapter) isKnown(id storage.ObjectID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.known[id]
	return ok
}

func newSessionToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
