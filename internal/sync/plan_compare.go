package sync

import (
	"path"
	"sort"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func localMap(input Input) map[string]LocalEntry {
	out := make(map[string]LocalEntry, len(input.Local.Entries))
	for _, entry := range input.Local.Entries {
		out[entry.Path] = entry
	}
	return out
}

func remoteMap(input Input) map[string][]RemoteEntry {
	flat := append([]RemoteEntry(nil), input.Remote.Entries...)
	sort.Slice(flat, func(i, j int) bool {
		if flat[i].Path != flat[j].Path {
			return flat[i].Path < flat[j].Path
		}
		return flat[i].ID < flat[j].ID
	})
	out := make(map[string][]RemoteEntry, len(flat))
	for i := 0; i < len(flat); {
		j := i + 1
		for j < len(flat) && flat[j].Path == flat[i].Path {
			j++
		}
		out[flat[i].Path] = flat[i:j]
		i = j
	}
	return out
}

func remoteFolderIDs(remotes map[string][]RemoteEntry) map[string]storage.ObjectID {
	out := make(map[string]storage.ObjectID)
	for rel, list := range remotes {
		if len(list) == 1 && list[0].Kind == EntryDir {
			out[rel] = list[0].ID
		}
	}
	return out
}

func parentForMaps(rootID storage.ObjectID, folders map[string]storage.ObjectID, rel string) storage.ObjectID {
	parent := path.Dir(rel)
	if parent == "." {
		return rootID
	}
	return folders[parent]
}

func parentFor(input Input, rel string) storage.ObjectID {
	return parentForMaps(input.Remote.RootID, remoteFolderIDs(remoteMap(input)), rel)
}

func localVersion(entry LocalEntry) LocalVersion {
	return LocalVersion{
		Kind:    entry.Kind,
		Size:    entry.Size,
		ModTime: entry.ModTime,
		FileID:  entry.FileID,
		Hash:    entry.Hash,
	}
}

func remoteVersion(entry RemoteEntry) RemoteVersion {
	return RemoteVersion{
		ID:       entry.ID,
		Kind:     entry.Kind,
		Revision: entry.Revision,
		Size:     entry.Size,
		ModTime:  entry.ModTime,
		Hash:     entry.Hash,
	}
}

func sameLocal(a, b LocalVersion) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == EntryDir {
		return true
	}
	if a.Hash != "" && b.Hash != "" {
		return a.Hash == b.Hash
	}
	if a.FileID != "" && b.FileID != "" && a.FileID != b.FileID {
		return false
	}
	return a.Size == b.Size && a.ModTime.Equal(b.ModTime)
}

func sameRemote(a, b RemoteVersion) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == EntryDir {
		return true
	}
	if a.Hash != "" && b.Hash != "" {
		return a.Hash == b.Hash
	}
	return a.ID == b.ID && a.Revision == b.Revision && a.Size == b.Size
}

func equalContent(local LocalEntry, remote RemoteEntry) bool {
	return local.Hash != "" && remote.Hash != "" && local.Hash == remote.Hash
}
