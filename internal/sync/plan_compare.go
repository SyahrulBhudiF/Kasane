package sync

import "sort"

func localMap(input Input) map[string]LocalEntry {
	out := make(map[string]LocalEntry, len(input.Local.Entries))
	for _, entry := range input.Local.Entries {
		out[entry.Path] = entry
	}
	return out
}

func remoteMap(input Input) map[string][]RemoteEntry {
	out := make(map[string][]RemoteEntry, len(input.Remote.Entries))
	for _, entry := range input.Remote.Entries {
		out[entry.Path] = append(out[entry.Path], entry)
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	}
	return out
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
