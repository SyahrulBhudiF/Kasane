//go:build live

package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// TestLiveDriveRoundTrip is the opt-in live gate. It is excluded from normal
// builds and CI because it needs a disposable Google account and a real OAuth
// client. Run it with:
//
//	KASANE_GOOGLE_CLIENT_ID=... KASANE_GOOGLE_CLIENT_SECRET=... \
//	  go test -tags live -run TestLiveDriveRoundTrip -v ./internal/drive
//
// Set KASANE_LIVE_DRIVE_ROOT to an existing folder ID to use a disposable
// folder; otherwise the test creates and trashes its own managed folder.
func TestLiveDriveRoundTrip(t *testing.T) {
	clientID := strings.TrimSpace(os.Getenv("KASANE_GOOGLE_CLIENT_ID"))
	if clientID == "" {
		t.Skip("set KASANE_GOOGLE_CLIENT_ID and KASANE_GOOGLE_CLIENT_SECRET to run the live Drive gate")
	}
	clientSecret := strings.TrimSpace(os.Getenv("KASANE_GOOGLE_CLIENT_SECRET"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	oauth := OAuthConfig{ClientID: clientID, ClientSecret: clientSecret}
	token, err := Authorize(ctx, oauth, OpenSystemBrowser)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	client := oauth.ClientForToken(token)
	apiBase := defaultAPIBase
	rootID := storage.ObjectID(strings.TrimSpace(os.Getenv("KASANE_LIVE_DRIVE_ROOT")))
	keep := os.Getenv("KASANE_LIVE_DRIVE_KEEP") == "1"
	var cleanup []storage.ObjectID
	if rootID == "" {
		root, err := New(Options{RootID: "root", HTTPClient: client})
		if err != nil {
			t.Fatal(err)
		}
		folder, err := root.CreateManagedFolder(ctx, "Kasane live "+time.Now().UTC().Format("20060102-150405"))
		if err != nil {
			t.Fatalf("create managed folder: %v", err)
		}
		rootID = folder.ID
		cleanup = append(cleanup, folder.ID)
		t.Logf("created disposable Drive folder %s", folder.ID)
	}
	t.Cleanup(func() {
		if keep {
			t.Logf("KASANE_LIVE_DRIVE_KEEP=1; leaving Drive objects in place")
			return
		}
		for _, id := range cleanup {
			if err := trashLiveObject(context.Background(), client, apiBase, id); err != nil {
				t.Logf("cleanup %s: %v", id, err)
			}
		}
	})
	adapter, err := New(Options{RootID: rootID, HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	root, err := adapter.Root(ctx)
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	if root.Capabilities.ChangeFeed != true || root.Capabilities.ResumableUpload != true ||
		root.Capabilities.ConditionalUpdate || root.Capabilities.ConditionalDelete {
		t.Fatalf("unexpected Drive capabilities: %+v", root.Capabilities)
	}

	name := "kasane-live-" + time.Now().UTC().Format("20060102-150405") + ".bin"
	payload := []byte{0, 1, 2, 0xff, 0x10, 0x20}
	created, err := adapter.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: name, Precondition: storage.MustNotExist, Size: int64(len(payload)),
		},
		Content: bytes.NewReader(payload),
	})
	if err != nil {
		t.Fatalf("create binary file: %v", err)
	}
	cleanup = append(cleanup, created.ID)
	requireLiveBytes(t, adapter, created.ID, payload)
	t.Log("created and read back a binary file")

	// A second create exercises the duplicate-name behavior: Drive permits it,
	// and the adapter must return a distinct ID rather than replacing the first.
	duplicate, err := adapter.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: name, Precondition: storage.MustNotExist, Size: 3,
		},
		Content: strings.NewReader("dup"),
	})
	if err != nil {
		t.Fatalf("duplicate create: %v", err)
	}
	cleanup = append(cleanup, duplicate.ID)
	if duplicate.ID == created.ID {
		t.Fatal("duplicate create reused the object ID")
	}
	requireLiveBytes(t, adapter, created.ID, payload)
	requireLiveBytes(t, adapter, duplicate.ID, []byte("dup"))
	t.Log("duplicate names produced distinct IDs without replacement")

	// Exercise the resumable path with a payload above the simple-write
	// threshold used by the adapter.
	largeName := "kasane-live-large-" + time.Now().UTC().Format("20060102-150405") + ".bin"
	large := bytes.Repeat([]byte{0x5a}, 9<<20)
	session, err := adapter.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, Name: largeName, Precondition: storage.MustNotExist, Size: int64(len(large)),
	})
	if err != nil {
		t.Fatalf("begin resumable upload: %v", err)
	}
	for offset := 0; offset < len(large); offset += 1 << 20 {
		end := offset + 1<<20
		if end > len(large) {
			end = len(large)
		}
		session, err = adapter.UploadChunk(ctx, session, large[offset:end])
		if err != nil {
			t.Fatalf("upload chunk at %d: %v", offset, err)
		}
	}
	largeObj, err := adapter.FinishUpload(ctx, session)
	if err != nil {
		t.Fatalf("finish resumable upload: %v", err)
	}
	cleanup = append(cleanup, largeObj.ID)
	requireLiveBytes(t, adapter, largeObj.ID, large)
	t.Log("resumable upload round-tripped 9 MiB")

	cursor, err := adapter.CurrentCursor(ctx)
	if err != nil {
		t.Fatalf("current cursor: %v", err)
	}
	changeName := "kasane-live-change-" + time.Now().UTC().Format("20060102-150405") + ".txt"
	changed, err := adapter.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: changeName, Precondition: storage.MustNotExist, Size: 7,
		},
		Content: strings.NewReader("changed"),
	})
	if err != nil {
		t.Fatalf("create change file: %v", err)
	}
	cleanup = append(cleanup, changed.ID)
	seen := false
	for {
		page, err := adapter.Changes(ctx, cursor, 100)
		if err != nil {
			t.Fatalf("changes: %v", err)
		}
		for _, change := range page.Changes {
			if change.Kind == storage.ChangeUpsert && change.Object.ID == changed.ID {
				seen = true
			}
		}
		if page.Next == cursor {
			break
		}
		cursor = page.Next
		if !seen && len(page.Changes) == 0 {
			break
		}
	}
	if !seen {
		t.Fatal("change feed did not report the new file")
	}
	t.Log("change feed reported the new file")

	if _, err := adapter.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, ID: created.ID, Precondition: storage.MustMatchRevision,
			Expected: created.Revision, Size: int64(len(payload)),
		},
		Content: bytes.NewReader(payload),
	}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("Drive conditional update = %v, want ErrUnsupported", err)
	}
	if err := adapter.Delete(ctx, storage.DeleteRequest{ID: created.ID, Expected: created.Revision}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("Drive conditional delete = %v, want ErrUnsupported", err)
	}
	t.Log("conditional update and delete are blocked as documented")
}

func requireLiveBytes(t *testing.T, p storage.Provider, id storage.ObjectID, want []byte) {
	t.Helper()
	result, err := p.Open(context.Background(), storage.ReadRequest{ID: id})
	if err != nil {
		t.Fatalf("open %s: %v", id, err)
	}
	got, err := io.ReadAll(result.Body)
	_ = result.Body.Close()
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("content of %s differs: got %d bytes, want %d", id, len(got), len(want))
	}
}

func trashLiveObject(ctx context.Context, client *http.Client, apiBase string, id storage.ObjectID) error {
	body, _ := json.Marshal(map[string]bool{"trashed": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch,
		apiBase+"/files/"+url.PathEscape(string(id))+"?fields=id", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
