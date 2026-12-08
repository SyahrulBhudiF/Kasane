package sync

// ProgressPhase is the part of a pass the caller is watching.
type ProgressPhase uint8

const (
	// ProgressChecking means the local tree is being scanned.
	ProgressChecking ProgressPhase = iota + 1
	// ProgressComparing means file metadata or content is being compared.
	ProgressComparing
	// ProgressTransferring means queued transfers are running.
	ProgressTransferring
)

// Progress is a display-friendly snapshot. Bytes describe the file currently
// running, when there is one; Done and Total count files.
type Progress struct {
	Phase      ProgressPhase
	Done       int
	Total      int
	BytesDone  int64
	BytesTotal int64
	Current    string
	Retryable  int
	Blocked    int
}

// ProgressFromStatus converts an executor snapshot into display progress.
func ProgressFromStatus(status ExecutorStatus) Progress {
	total := status.Total
	if total < len(status.Items) {
		total = len(status.Items)
	}
	done := max(0, total-len(status.Items))
	progress := Progress{
		Phase: ProgressTransferring, Done: done, Total: total,
		Retryable: status.Retryable, Blocked: status.Blocked,
	}
	for _, item := range status.Items {
		if item.State == ItemRunning {
			progress.Current = item.Path
			progress.BytesDone = item.BytesDone
			progress.BytesTotal = item.BytesTotal
			break
		}
	}
	return progress
}
