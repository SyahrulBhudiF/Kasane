package sync

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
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
	h := sha256.New()
	fmt.Fprintf(h, "%d|%s|", c.Kind, c.Path)
	if c.Local != nil {
		fmt.Fprintf(h, "L|%d|%d|%d|%s|%s|", c.Local.Kind, c.Local.Size, c.Local.ModTime.UnixNano(), c.Local.FileID, c.Local.Hash)
	}
	if c.Remote != nil {
		fmt.Fprintf(h, "R|%s|%d|%s|%d|%s|", c.Remote.ID, c.Remote.Kind, c.Remote.Revision, c.Remote.Size, c.Remote.Hash)
	}
	if c.Base != nil {
		fmt.Fprintf(h, "B|%d|%d|%d|%s|%s|%s|%s|", c.Base.Local.Kind, c.Base.Local.Size, c.Base.Local.ModTime.UnixNano(), c.Base.Local.FileID, c.Base.Local.Hash, c.Base.Remote.ID, c.Base.Remote.Revision)
	}
	for _, remote := range c.Remotes {
		fmt.Fprintf(h, "D|%s|%s|%d|%s|", remote.ID, remote.Revision, remote.Size, remote.Hash)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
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
