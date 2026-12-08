package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/history"
)

// historyView is the History screen's draft state. Snapshot content lives in
// internal/history; this holds only the current view, selection, and operation.
type historyView struct {
	busy      bool
	err       string
	scroll    ui.ScrollState
	scrollEnd bool
	scrollTop bool

	snapshots []history.Meta
	name      string

	compareBefore string
	compareAfter  string
	diffs         []history.Diff

	diffPath  string
	diffLines []diffLine
	diffNote  string
	diffBusy  bool

	restore      *history.RestorePlan
	restoreLabel string
	restoreOpen  bool
	restoreBusy  bool
	restoreErr   string

	done chan struct{}
}

func (a *app) trackHistory(page ui.Element) {
	if a.hist.scrollTop {
		a.hist.scroll.Y = 0
		a.hist.scrollTop = false
	}
	if a.hist.scrollEnd {
		a.hist.scroll.Y = math.MaxFloat32
		a.hist.scrollEnd = false
	}
	page.TrackScroll(&a.hist.scroll)
}

func (a *app) historyScreen(c *ui.Context, t palette) {
	pageHeader(c, t, "History", "Compare saved versions or bring back earlier files.")
	if a.synced.path == "" {
		a.historyEmpty(c, t)
		return
	}
	path := a.synced.path
	if a.historyPair != nil {
		path = a.historyPair.root.Path
	}
	helperText(c, t, folderDisplayName(path))
	a.historyToolbar(c, t)
	if a.hist.busy {
		progressRow(c, t, "Reading snapshots…")
	}
	if a.hist.err != "" {
		errorBanner(c, t, a.hist.err)
	}
	a.snapshotList(c, t)
	a.compareSection(c, t)
	a.diffSection(c, t)
}

func (a *app) historyEmpty(c *ui.Context, t palette) {
	statusCard(c, t, toneWarning, "–", "No folder selected", "Choose a local folder on Overview before using history.", func() {
		if ui.PrimaryButton(c, "Go to Overview").Clicked() {
			a.navigate(screenOverview)
		}
	})
}

func (a *app) historyToolbar(c *ui.Context, t palette) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c, &a.hist.name).Label("Snapshot name").Placeholder("Manual snapshot").Grow(1).
			Disabled(a.hist.busy || a.hist.diffBusy)
		if ui.PrimaryButton(c, "Snapshot now").Disabled(a.hist.busy || a.hist.diffBusy).Clicked() {
			a.createSnapshot()
		}
		if ui.Button(c, "Refresh").Disabled(a.hist.busy || a.hist.diffBusy).Clicked() {
			a.loadHistory()
		}
	})
}

func (a *app) snapshotList(c *ui.Context, t palette) {
	sectionTitle(c, t, "Snapshots")
	if a.hist.busy && len(a.hist.snapshots) == 0 {
		return
	}
	if len(a.hist.snapshots) == 0 {
		listCard(c, t, func() {
			listRow(c, t, func() {
				ui.Text(c, "No snapshots yet. Kasane adds one after a successful transfer, or use Snapshot now.").FontSize(15).TextColor(t.muted).Wrap()
			})
		})
		return
	}
	shown := len(a.hist.snapshots)
	if shown > 50 {
		shown = 50
	}
	listCard(c, t, func() {
		var day string
		for i := 0; i < shown; i++ {
			meta := a.hist.snapshots[i]
			local := meta.CreatedAt.Local()
			if date := local.Format("2 January 2006"); date != day {
				day = date
				ui.Row(c.Key(day)).FillWidth().Padding(8, 16).Background(t.sidebar).Children(func() {
					ui.Text(c, day).FontSize(t.small).Bold().TextColor(t.ink)
				})
			}
			listRow(c.Key(meta.ID), t, func() {
				ui.Row(c).Gap(t.gapS).AlignItems(ui.Center).Children(func() {
					drawIcon(c, historyIcon)
					ui.Text(c, local.Format("15:04")).FontSize(t.body).Bold().TextColor(t.ink)
					helperText(c, t, snapshotMeta(meta))
				})
				actionRow(c, t, func() {
					if i+1 < len(a.hist.snapshots) {
						if ui.Button(c.Key("compare-"+meta.ID), "Compare with previous").Disabled(a.hist.busy || a.hist.diffBusy).Clicked() {
							a.compareHistory(a.hist.snapshots[i+1].ID, meta.ID)
						}
					}
					if ui.Button(c.Key("restore-"+meta.ID), "Restore "+snapshotShortLabel(meta)).Disabled(a.hist.busy || a.hist.diffBusy).Clicked() {
						a.previewRestore(meta.ID, nil, "the whole snapshot")
					}
				})
			})
			if i < shown-1 {
				divider(c, t)
			}
		}
	})
	if len(a.hist.snapshots) > shown {
		helperText(c, t, fmt.Sprintf("Showing %d of %d snapshots. Older snapshots are kept on disk.", shown, len(a.hist.snapshots)))
	}
}

func (a *app) compareSection(c *ui.Context, t palette) {
	if a.hist.compareBefore == "" || a.hist.compareAfter == "" {
		return
	}
	sectionTitle(c, t, "Changes")
	changed := changedDiffs(a.hist.diffs)
	added, modified, removed := countDiffs(changed)
	ui.Text(c, fmt.Sprintf("%d added · %d modified · %d removed", added, modified, removed)).FontSize(t.body).TextColor(t.muted)
	if len(changed) == 0 {
		ui.Text(c, "No changes between these snapshots.").FontSize(t.body).TextColor(t.muted)
		return
	}
	listCard(c, t, func() {
		for i, d := range changed {
			if i >= 50 {
				break
			}
			listRow(c, t, func() {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, diffStatusLabel(d.Status)).FontSize(t.micro).Bold().TextColor(diffStatusColor(t, d.Status))
					ui.Text(c, d.Path).FontSize(t.body).TextColor(t.ink).Grow(1).Wrap()
					if d.Before != nil || d.After != nil {
						busy := a.hist.busy || a.hist.diffBusy
						if ui.Button(c.Key("diff-"+d.Path), "Diff").Disabled(busy).Clicked() {
							a.loadDiff(d)
						}
						restoreLabel := "Restore file"
						if d.Before != nil && d.Before.Kind == history.EntryDir || d.After != nil && d.After.Kind == history.EntryDir {
							restoreLabel = "Restore folder"
						}
						if ui.Button(c.Key("restore-path-"+d.Path), restoreLabel).Disabled(busy).Clicked() {
							a.previewRestore(a.snapshotForDiff(d), []string{d.Path}, d.Path)
						}
					}
				})
			})
			if i < len(changed)-1 && i < 49 {
				divider(c, t)
			}
		}
	})
	if len(changed) > 50 {
		helperText(c, t, fmt.Sprintf("Showing 50 of %d changed paths.", len(changed)))
	}
}

func (a *app) diffSection(c *ui.Context, t palette) {
	if a.hist.diffPath == "" {
		return
	}
	sectionTitle(c, t, "Version comparison")
	ui.Text(c, a.hist.diffPath).FontSize(t.body).Bold().TextColor(t.ink).Wrap()
	if a.hist.diffBusy {
		progressRow(c, t, "Reading saved content…")
	}
	if a.hist.diffNote != "" {
		helperText(c, t, a.hist.diffNote)
	}
	if len(a.hist.diffLines) == 0 {
		return
	}
	listCard(c, t, func() {
		ui.Column(c).FillWidth().Padding(12).Gap(2).Children(func() {
			for _, line := range a.hist.diffLines {
				color := t.muted
				switch line.kind {
				case '+':
					color = t.successInk
				case '-':
					color = t.dangerInk
				}
				ui.Text(c, string(line.kind)+line.text).FontSize(t.micro).TextColor(color)
			}
		})
	})
}

func (a *app) restoreModal(c *ui.Context) {
	plan := a.hist.restore
	if plan == nil {
		return
	}
	t := tokens(c)
	ui.Column(c).Width(560).Gap(12).Children(func() {
		modalHeader(c, t, "Restore "+a.hist.restoreLabel,
			"Kasane saves a safety snapshot first. Files added after this snapshot are left unchanged; a confirmed conflict is replaced with the snapshot version.")
		ui.Text(c, fmt.Sprintf("%d to create · %d to replace · %d left unchanged", plan.Creates, plan.Conflicts, plan.Extras)).
			FontSize(t.body).Bold().TextColor(t.ink)
		ui.Scroll(c).FillWidth().MaxHeight(300).Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				shown := 0
				for _, change := range plan.Changes {
					if change.Action == history.RestoreSkip {
						continue
					}
					if shown >= 40 {
						break
					}
					shown++
					ui.Text(c, restoreActionLabel(change.Action)+" · "+change.Path).
						FontSize(t.small).TextColor(restoreActionColor(t, change.Action)).Wrap()
					if change.Reason != "" {
						helperText(c, t, change.Reason)
					}
				}
				if shown == 0 {
					ui.Text(c, "Nothing would change.").FontSize(t.body).TextColor(t.muted)
				}
			})
		})
		if a.hist.restoreErr != "" {
			errorBanner(c, t, a.hist.restoreErr)
		}
		if a.hist.restoreBusy {
			progressRow(c, t, "Restoring and recording the new state…")
		}
		actionRow(c, t, func() {
			label := "Restore"
			if plan.Conflicts > 0 {
				label = fmt.Sprintf("Restore and replace %d", plan.Conflicts)
			}
			if ui.PrimaryButton(c, label).Disabled(a.hist.restoreBusy || plan.Creates+plan.Conflicts == 0).Clicked() {
				a.beginRestore()
			}
			if ui.Button(c, "Cancel").Disabled(a.hist.restoreBusy).Clicked() {
				a.cancelRestore()
			}
		})
	})
}

func snapshotShortLabel(meta history.Meta) string {
	base := meta.Name
	if base == "" {
		base = "Automatic " + meta.CreatedAt.Local().Format("15:04")
	}
	base = shorten(base, 20)
	id := meta.ID
	if len(id) > 6 {
		id = id[len(id)-6:]
	}
	return base + " · " + id
}

func shorten(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n-1]) + "…"
}

func snapshotMeta(meta history.Meta) string {
	kind := "Automatic"
	if meta.Kind == history.KindManual {
		kind = "Manual"
	}
	name := ""
	if meta.Name != "" {
		name = " · " + meta.Name
	}
	return fmt.Sprintf("%s%s · %d entries · %s", kind, name, meta.Entries, formatBytes(meta.TotalBytes))
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(1024), 0
	for m := n / 1024; m >= 1024 && exp < 5; m /= 1024 {
		div *= 1024
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func changedDiffs(diffs []history.Diff) []history.Diff {
	out := make([]history.Diff, 0, len(diffs))
	for _, diff := range diffs {
		if diff.Status != history.DiffUnchanged {
			out = append(out, diff)
		}
	}
	return out
}

func countDiffs(diffs []history.Diff) (added, modified, removed int) {
	for _, diff := range diffs {
		switch diff.Status {
		case history.DiffAdded:
			added++
		case history.DiffModified:
			modified++
		case history.DiffRemoved:
			removed++
		}
	}
	return added, modified, removed
}

func diffStatusLabel(status history.DiffStatus) string {
	switch status {
	case history.DiffAdded:
		return "Added"
	case history.DiffModified:
		return "Modified"
	case history.DiffRemoved:
		return "Removed"
	default:
		return "Unchanged"
	}
}

func diffStatusColor(t palette, status history.DiffStatus) ui.Color {
	switch status {
	case history.DiffAdded:
		return t.successInk
	case history.DiffRemoved:
		return t.dangerInk
	default:
		return t.warningInk
	}
}

func (a *app) snapshotForDiff(diff history.Diff) string {
	if diff.Status == history.DiffRemoved {
		return a.hist.compareBefore
	}
	return a.hist.compareAfter
}

func restoreActionLabel(action history.RestoreAction) string {
	switch action {
	case history.RestoreCreate:
		return "Create"
	case history.RestoreMkdir:
		return "Create folder"
	case history.RestoreConflict:
		return "Replace"
	case history.RestoreExtra:
		return "Leave unchanged"
	default:
		return "Unchanged"
	}
}

func restoreActionColor(t palette, action history.RestoreAction) ui.Color {
	switch action {
	case history.RestoreCreate, history.RestoreMkdir:
		return t.successInk
	case history.RestoreConflict:
		return t.dangerInk
	default:
		return t.muted
	}
}
