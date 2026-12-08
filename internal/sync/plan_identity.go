package sync

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"path"
	"sort"
	"strconv"
	"strings"
)

func sortPlan(plan *Plan) {
	sort.Slice(plan.Actions, func(i, j int) bool {
		if plan.Actions[i].Path != plan.Actions[j].Path {
			return plan.Actions[i].Path < plan.Actions[j].Path
		}
		return plan.Actions[i].Kind < plan.Actions[j].Kind
	})
	sort.Slice(plan.Conflicts, func(i, j int) bool {
		if plan.Conflicts[i].Path != plan.Conflicts[j].Path {
			return plan.Conflicts[i].Path < plan.Conflicts[j].Path
		}
		if plan.Conflicts[i].Kind != plan.Conflicts[j].Kind {
			return plan.Conflicts[i].Kind < plan.Conflicts[j].Kind
		}
		return plan.Conflicts[i].ID < plan.Conflicts[j].ID
	})
	sort.Slice(plan.Skipped, func(i, j int) bool {
		if plan.Skipped[i].Path != plan.Skipped[j].Path {
			return plan.Skipped[i].Path < plan.Skipped[j].Path
		}
		return plan.Skipped[i].Reason < plan.Skipped[j].Reason
	})
}

func conflictID(c Conflict) string {
	h := fnv.New64a()
	write := func(s string) {
		_, _ = h.Write([]byte("|"))
		_, _ = h.Write([]byte(s))
	}
	write(strconv.Itoa(int(c.Kind)))
	write(c.Path)
	if c.Local != nil {
		write("L")
		write(strconv.Itoa(int(c.Local.Kind)))
		write(strconv.FormatInt(c.Local.Size, 10))
		write(strconv.FormatInt(c.Local.ModTime.UnixNano(), 10))
		write(c.Local.FileID)
		write(c.Local.Hash)
	}
	if c.Remote != nil {
		write("R")
		write(string(c.Remote.ID))
		write(strconv.Itoa(int(c.Remote.Kind)))
		write(string(c.Remote.Revision))
		write(strconv.FormatInt(c.Remote.Size, 10))
		write(c.Remote.Hash)
	}
	if c.Base != nil {
		write("B")
		write(strconv.Itoa(int(c.Base.Local.Kind)))
		write(strconv.FormatInt(c.Base.Local.Size, 10))
		write(strconv.FormatInt(c.Base.Local.ModTime.UnixNano(), 10))
		write(c.Base.Local.FileID)
		write(c.Base.Local.Hash)
		write(string(c.Base.Remote.ID))
		write(string(c.Base.Remote.Revision))
	}
	for _, remote := range c.Remotes {
		write("D")
		write(string(remote.ID))
		write(string(remote.Revision))
		write(strconv.FormatInt(remote.Size, 10))
		write(remote.Hash)
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

func conflictPath(original, remoteID string, locals map[string]LocalEntry, remotes map[string][]RemoteEntry) string {
	ext := path.Ext(original)
	base := strings.TrimSuffix(original, ext)
	suffix := ".conflict-" + shortHash(remoteID)
	for i := 1; ; i++ {
		candidate := base + suffix + ext
		if i > 1 {
			candidate = fmt.Sprintf("%s%s-%d%s", base, suffix, i, ext)
		}
		if _, ok := locals[candidate]; ok {
			continue
		}
		if list, ok := remotes[candidate]; ok && len(list) > 0 {
			continue
		}
		return candidate
	}
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:4])
}
