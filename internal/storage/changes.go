package storage

// ChangeKind is the kind of change a change feed reports.
type ChangeKind uint8

const (
	// ChangeUpsert reports an object that was created or updated. Object holds
	// its current state.
	ChangeUpsert ChangeKind = iota + 1
	// ChangeRemoved reports an object that is no longer visible. ID and Reason
	// are set.
	ChangeRemoved
)

// RemovalReason explains why an object left a listing or change feed.
type RemovalReason uint8

const (
	// RemovalUnknown means the provider cannot distinguish deletion from loss
	// of visibility. Treat the object as possibly still present.
	RemovalUnknown RemovalReason = iota
	// RemovalDeleted means the provider confirms the object no longer exists.
	RemovalDeleted
	// RemovalUnshared means the object may still exist but is outside this
	// connection's visibility.
	RemovalUnshared
	// RemovalMovedOut means the object moved outside the selected root.
	RemovalMovedOut
)

// Confirmed reports whether the provider confirmed that the object no longer
// exists. Only RemovalDeleted is a confirmed deletion.
func (r RemovalReason) Confirmed() bool { return r == RemovalDeleted }

// Change is one upsert or removal.
type Change struct {
	Kind   ChangeKind
	Object Object
	ID     ObjectID
	Reason RemovalReason
}

// ChangePage is one page of a change feed. Next is the cursor to pass to the
// next call; when there are no more changes it equals the input cursor.
type ChangePage struct {
	Changes []Change
	Next    Cursor
}
