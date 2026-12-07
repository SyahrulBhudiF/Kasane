package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/history"
)

type appScreen uint8

const (
	screenOverview appScreen = iota
	screenHistory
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

func (a *app) historyScreen(c *ui.Context) {
	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(background).Children(func() {
		a.sidebar(c)
		if a.hist.scrollTop {
			a.hist.scroll.Y = 0
			a.hist.scrollTop = false
		}
		if a.hist.scrollEnd {
			a.hist.scroll.Y = math.MaxFloat32
			a.hist.scrollEnd = false
		}
		ui.Scroll(c).Fill().TrackScroll(&a.hist.scroll).Children(func() {
			ui.Column(c).FillWidth().Padding(34, 32).Gap(22).Children(func() {
				ui.Column(c).Gap(5).Children(func() {
					ui.Text(c, "History").FontSize(36).Bold().TextColor(ink)
					ui.Text(c, "Snapshots, comparisons, and recovery for your files.").FontSize(17).TextColor(muted)
				})
				if a.synced.path == "" {
					a.historyEmpty(c)
					return
				}
				ui.Text(c, a.synced.path).FontSize(14).TextColor(muted).Wrap()
				a.historyToolbar(c)
				if a.hist.busy {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Width(18).Height(18)
						ui.Text(c, "Reading snapshots…").FontSize(14).TextColor(muted)
					})
				}
				if a.hist.err != "" {
					ui.Row(c).FillWidth().Radius(10).Padding(12).Background(dangerBg).Children(func() {
						ui.Text(c, a.hist.err).FontSize(13).TextColor(dangerInk).Wrap()
					})
				}
				a.snapshotList(c)
				a.compareSection(c)
				a.diffSection(c)
				ui.Text(c, "LOCAL FIRST").FontSize(12).Bold().TextColor(accent)
			})
		})
	})
}

func (a *app) historyEmpty(c *ui.Context) {
	ui.Row(c).FillWidth().Radius(13).Border(1, border).Padding(18).Children(func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, "Choose a local folder on Overview before using history.").FontSize(15).TextColor(muted).Wrap()
			if ui.PrimaryButton(c, "Go to Overview").Clicked() {
				a.navigate(screenOverview)
			}
		})
	})
}

func (a *app) historyToolbar(c *ui.Context) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c, &a.hist.name).Label("Snapshot name").Placeholder("Manual snapshot").Grow(1).Disabled(a.hist.busy || a.hist.diffBusy)
		if ui.PrimaryButton(c, "Snapshot now").Disabled(a.hist.busy || a.hist.diffBusy).Clicked() {
			a.createSnapshot()
		}
		if ui.Button(c, "Refresh").Disabled(a.hist.busy || a.hist.diffBusy).Clicked() {
			a.loadHistory()
		}
	})
}

func (a *app) snapshotList(c *ui.Context) {
	ui.Text(c, "Snapshots").FontSize(19).Bold().TextColor(ink)
	if a.hist.busy && len(a.hist.snapshots) == 0 {
		return
	}
	if len(a.hist.snapshots) == 0 {
		ui.Row(c).FillWidth().Radius(13).Border(1, border).Padding(18).Children(func() {
			ui.Text(c, "No snapshots yet. Kasane adds one after a successful transfer, or use Snapshot now.").FontSize(15).TextColor(muted).Wrap()
		})
		return
	}
	shown := len(a.hist.snapshots)
	if shown > 50 {
		shown = 50
	}
	ui.Column(c).FillWidth().Radius(13).Border(1, border).Children(func() {
		for i := 0; i < shown; i++ {
			meta := a.hist.snapshots[i]
			ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
				ui.Text(c, meta.CreatedAt.Local().Format("02 Jan 15:04")).FontSize(14).Bold().TextColor(ink)
				ui.Text(c, snapshotMeta(meta)).FontSize(13).TextColor(muted).Wrap()
				ui.Row(c).Gap(8).Children(func() {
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
				ui.Row(c).FillWidth().Height(1).Background(border)
			}
		}
	})
	if len(a.hist.snapshots) > shown {
		ui.Text(c, fmt.Sprintf("Showing %d of %d snapshots. Older snapshots are kept on disk.", shown, len(a.hist.snapshots))).FontSize(13).TextColor(muted)
	}
}

func (a *app) compareSection(c *ui.Context) {
	if a.hist.compareBefore == "" || a.hist.compareAfter == "" {
		return
	}
	ui.Text(c, "Changes").FontSize(19).Bold().TextColor(ink)
	changed := changedDiffs(a.hist.diffs)
	added, modified, removed := countDiffs(changed)
	ui.Text(c, fmt.Sprintf("%d added · %d modified · %d removed", added, modified, removed)).FontSize(14).TextColor(muted)
	if len(changed) == 0 {
		ui.Text(c, "No changes between these snapshots.").FontSize(14).TextColor(muted)
		return
	}
	ui.Column(c).FillWidth().Radius(13).Border(1, border).Children(func() {
		for i, d := range changed {
			if i >= 50 {
				break
			}
			ui.Row(c).FillWidth().Padding(10, 14).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, diffStatusLabel(d.Status)).FontSize(12).Bold().TextColor(diffStatusColor(d.Status))
				ui.Text(c, d.Path).FontSize(14).TextColor(ink).Grow(1).Wrap()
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
			if i < len(changed)-1 && i < 49 {
				ui.Row(c).FillWidth().Height(1).Background(border)
			}
		}
	})
	if len(changed) > 50 {
		ui.Text(c, fmt.Sprintf("Showing 50 of %d changed paths.", len(changed))).FontSize(13).TextColor(muted)
	}
}

func (a *app) diffSection(c *ui.Context) {
	if a.hist.diffPath == "" {
		return
	}
	ui.Text(c, "Version comparison").FontSize(19).Bold().TextColor(ink)
	ui.Text(c, a.hist.diffPath).FontSize(14).Bold().TextColor(ink).Wrap()
	if a.hist.diffBusy {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).Width(16).Height(16)
			ui.Text(c, "Reading saved content…").FontSize(13).TextColor(muted)
		})
	}
	if a.hist.diffNote != "" {
		ui.Text(c, a.hist.diffNote).FontSize(13).TextColor(muted).Wrap()
	}
	if len(a.hist.diffLines) == 0 {
		return
	}
	ui.Column(c).FillWidth().Radius(10).Border(1, border).Padding(12).Gap(2).Children(func() {
		for _, line := range a.hist.diffLines {
			color := muted
			switch line.kind {
			case '+':
				color = successInk
			case '-':
				color = dangerInk
			}
			ui.Text(c, string(line.kind)+line.text).FontSize(12).TextColor(color)
		}
	})
}

func (a *app) restoreModal(c *ui.Context) {
	plan := a.hist.restore
	if plan == nil {
		return
	}
	ui.Column(c).Width(560).Gap(12).Children(func() {
		ui.Text(c, "Restore "+a.hist.restoreLabel).FontSize(22).Bold().TextColor(ink).Wrap()
		ui.Text(c, "Kasane saves a safety snapshot first. Files added after this snapshot are left unchanged; a confirmed conflict is replaced with the snapshot version.").FontSize(13).TextColor(muted).Wrap()
		ui.Text(c, fmt.Sprintf("%d to create · %d to replace · %d left unchanged", plan.Creates, plan.Conflicts, plan.Extras)).FontSize(14).Bold().TextColor(ink)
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
					ui.Text(c, restoreActionLabel(change.Action)+" · "+change.Path).FontSize(13).TextColor(restoreActionColor(change.Action)).Wrap()
					if change.Reason != "" {
						ui.Text(c, change.Reason).FontSize(12).TextColor(muted).Wrap()
					}
				}
				if shown == 0 {
					ui.Text(c, "Nothing would change.").FontSize(14).TextColor(muted)
				}
			})
		})
		if a.hist.restoreErr != "" {
			ui.Row(c).FillWidth().Radius(10).Padding(12).Background(dangerBg).Children(func() {
				ui.Text(c, a.hist.restoreErr).FontSize(13).TextColor(dangerInk).Wrap()
			})
		}
		if a.hist.restoreBusy {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Width(18).Height(18)
				ui.Text(c, "Restoring and recording the new state…").FontSize(13).TextColor(muted).Wrap()
			})
		}
		ui.Row(c).Gap(8).Children(func() {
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

func diffStatusColor(status history.DiffStatus) ui.Color {
	switch status {
	case history.DiffAdded:
		return successInk
	case history.DiffRemoved:
		return dangerInk
	default:
		return warningInk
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

func restoreActionColor(action history.RestoreAction) ui.Color {
	switch action {
	case history.RestoreCreate, history.RestoreMkdir:
		return successInk
	case history.RestoreConflict:
		return dangerInk
	default:
		return muted
	}
}
