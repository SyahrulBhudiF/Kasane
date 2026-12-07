package storagetest

import (
	"context"
	"sync"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func testConcurrent(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "concurrent.txt", storage.KindFile, []byte("data"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID}); err != nil {
					t.Errorf("concurrent List: %v", err)
				}
				if _, err := h.Stat(ctx, file.ID); err != nil {
					t.Errorf("concurrent Stat: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
