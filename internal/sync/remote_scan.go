package sync

import (
	"context"
	"fmt"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// listRemote enumerates selected subtrees through the provider contract. A
// failed page discards the observation; absence is never a removal event.
func listRemote(ctx context.Context, provider storage.Provider, root storage.ObjectID, matcher *Matcher) (RemoteState, error) {
	if root == "" {
		return RemoteState{}, fmt.Errorf("%w: provider returned no root ID", ErrObservationIncomplete)
	}
	state := RemoteState{State: StateComplete, RootID: root}
	type folder struct {
		id     storage.ObjectID
		prefix string
	}
	pending := []folder{{id: root}}
	seen := map[storage.ObjectID]bool{root: true}
	for len(pending) != 0 {
		dir := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		cursors := make(map[storage.Cursor]bool)
		for cursor := storage.Cursor(""); ; {
			page, err := provider.List(ctx, storage.ListRequest{Parent: dir.id, Cursor: cursor})
			if err != nil {
				return RemoteState{}, fmt.Errorf("list selected remote folder: %w", err)
			}
			for _, obj := range page.Objects {
				if obj.ID == "" || seen[obj.ID] || obj.Parent != dir.id {
					return RemoteState{}, fmt.Errorf("%w: inconsistent remote listing", ErrObservationIncomplete)
				}
				seen[obj.ID] = true
				var kind EntryKind
				switch obj.Kind {
				case storage.KindFile:
					if obj.Revision == "" {
						return RemoteState{}, fmt.Errorf("%w: remote file has no revision", ErrObservationIncomplete)
					}
					kind = EntryFile
				case storage.KindFolder:
					kind = EntryDir
				default:
					return RemoteState{}, fmt.Errorf("%w: unknown remote object kind", ErrObservationIncomplete)
				}
				// Never use path.Join: it would rewrite an untrusted name before
				// reconciliation has a chance to report it as unsupported.
				rel := dir.prefix + obj.Name
				state.Entries = append(state.Entries, RemoteEntry{
					Path: rel, ID: obj.ID, Parent: obj.Parent, Name: obj.Name,
					Kind: kind, Revision: obj.Revision, Size: obj.Size, ModTime: obj.ModTime, MD5: obj.MD5,
				})
				if kind == EntryDir && storage.ValidName(obj.Name) && validTransferPath(rel) && matcher.IncludeDir(rel) {
					pending = append(pending, folder{id: obj.ID, prefix: rel + "/"})
				}
			}
			if page.Next == "" {
				break
			}
			if cursors[page.Next] {
				return RemoteState{}, fmt.Errorf("%w: repeated remote listing cursor", ErrObservationIncomplete)
			}
			cursors[page.Next] = true
			cursor = page.Next
		}
	}
	return state, nil
}
