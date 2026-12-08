package sync

import "testing"

func TestProgressFromStatus(t *testing.T) {
	progress := ProgressFromStatus(ExecutorStatus{
		Total: 3,
		Items: []ItemStatus{
			{State: ItemRunning, Path: "photos/a.jpg", BytesDone: 5, BytesTotal: 10},
			{State: ItemQueued, Path: "photos/b.jpg"},
		},
	})
	if progress.Phase != ProgressTransferring || progress.Done != 1 || progress.Total != 3 {
		t.Fatalf("progress = %+v", progress)
	}
	if progress.Current != "photos/a.jpg" || progress.BytesDone != 5 || progress.BytesTotal != 10 {
		t.Fatalf("current file = %+v", progress)
	}
}
