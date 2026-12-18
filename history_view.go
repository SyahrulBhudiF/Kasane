package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/history"
)

// historyView is the History screen's draft state. Snapshot content lives in
// internal/history; this holds only the current view, selection, and operation.
type historyView struct {
	busy      bool
	err       string
	scroll    *ui.ScrollState
	scrollEnd bool
	scrollTop bool

	snapshots []history.Meta
	name      string
	nameSig   *ui.Signal[string]

	compareBefore string
	compareAfter  string
	diffs         []history.Diff

	diffPath  string
	diffLines []diffLine
	diffNote  string
	diffBusy  bool

	restore       *history.RestorePlan
	restoreLabel  string
	restoreOpen   bool
	restoreBusy   bool
	restoreErr    string
	restoreQuery  *ui.Signal[string]
	restoreFilter *ui.Signal[string]

	done chan struct{}
}

func (a *app) trackHistory(page ui.Element) {
	if a.hist.scroll == nil {
		a.hist.scroll = ui.NewScrollState()
	}
	page.TrackScroll(a.hist.scroll)
}

func (a *app) historyScreen(t palette) {
	if a.hist.scrollTop {
		a.hist.scroll.ScrollTo(0, 0)
		a.hist.scrollTop = false
	}
	if a.hist.scrollEnd {
		a.hist.scroll.ScrollTo(0, math.MaxFloat32)
		a.hist.scrollEnd = false
	}
	pageHeader(t, "History", "Compare saved versions or bring back earlier files.")
	if a.synced.path == "" {
		a.historyEmpty(t)
		return
	}
	path := a.synced.path
	if a.historyPair != nil {
		path = a.historyPair.root.Path
	}
	helperText(t, folderDisplayName(path))
	a.historyToolbar(t)
	if a.hist.busy {
		progressRow(t, "Reading snapshots…")
	}
	if a.hist.err != "" {
		errorBanner(t, a.hist.err)
	}
	a.snapshotList(t)
	a.compareSection(t)
	a.diffSection(t)
}

func (a *app) historyEmpty(t palette) {
	statusCard(t, toneWarning, "–", "No folder selected", "Choose a local folder on Overview before using history.", func() {
		ui.PrimaryButton("Go to Overview").OnClick(func() {
			a.navigate(screenOverview)
		})
	})
}

func (a *app) historyToolbar(t palette) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		if a.hist.nameSig == nil {
			a.hist.nameSig = ui.NewSignal(a.hist.name)
		}
		ui.TextInput(a.hist.nameSig).Placeholder("Manual snapshot").Label("Snapshot name").Style(style.Grow(1)).
			Disabled(a.hist.busy || a.hist.diffBusy)
		ui.PrimaryButton("Snapshot now").Disabled(a.hist.busy || a.hist.diffBusy).OnClick(func() {
			a.createSnapshot()
		})
		ui.Button("Refresh").Disabled(a.hist.busy || a.hist.diffBusy).OnClick(func() {
			a.loadHistory()
		})
	})
}

func (a *app) snapshotList(t palette) {
	sectionTitle(t, "Snapshots")
	if a.hist.busy && len(a.hist.snapshots) == 0 {
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(a.hist.snapshots) == 0 {
		listCard(t, func() {
			listRow(t, func() {
				// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("No snapshots yet. Kasane adds one after a successful transfer, or use Snapshot now.").Style(style.FontSize(15), style.TextColor(t.muted))
			})
		})
		return
	}
	shown := len(a.hist.snapshots)
	if shown > 50 {
		shown = 50
	}
	listCard(t, func() {
		var day string
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i := 0; i < shown; i++ {
			meta := a.hist.snapshots[i]
			local := meta.CreatedAt.Local()
			if date := local.Format("2 January 2006"); date != day {
				day = date
				// TODO(mygo 1.0): .Background(t.sidebar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Key(day).Style(style.Width(style.Fill), style.Padding(8, 16), style.Background(t.sidebar)).Children(func() {
					// TODO(mygo 1.0): .FontSize(t.small) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(day).Style(style.FontSize(t.small), style.FontWeight(style.Bold), style.TextColor(t.ink))
				})
			}
			// TODO(mygo 1.0): listRow no longer takes a context: give the key to the element it makes with .Key
			listRow(t, func() {
				// TODO(mygo 1.0): .Gap(t.gapS) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(style.Gap(t.gapS), style.Align(style.Center)).Children(func() {
					drawIcon(historyIcon, t.dark)
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(local.Format("15:04")).Style(style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
					helperText(t, snapshotMeta(meta))
				})
				actionRow(t, func() {
					if i+1 < len(a.hist.snapshots) {
						ui.Button("Compare with previous").Key("compare-" + meta.ID).Disabled(a.hist.busy || a.hist.diffBusy).OnClick(func() {
							a.compareHistory(a.hist.snapshots[i+1].ID, meta.ID)
						})
					}
					ui.Button("Restore " + snapshotShortLabel(meta)).Key("restore-" + meta.ID).Disabled(a.hist.busy || a.hist.diffBusy).OnClick(func() {
						a.previewRestore(meta.ID, nil, "the whole snapshot")
					})
				})
			})
			if i < shown-1 {
				divider(t)
			}
		}
	})
	if len(a.hist.snapshots) > shown {
		helperText(t, fmt.Sprintf("Showing %d of %d snapshots. Older snapshots are kept on disk.", shown, len(a.hist.snapshots)))
	}
}

func (a *app) compareSection(t palette) {
	if a.hist.compareBefore == "" || a.hist.compareAfter == "" {
		return
	}
	sectionTitle(t, "Changes")
	changed := changedDiffs(a.hist.diffs)
	added, modified, removed := countDiffs(changed)
	// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Textf("%d added · %d modified · %d removed", added, modified, removed).Style(style.FontSize(t.body), style.TextColor(t.muted))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(changed) == 0 {
		// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("No changes between these snapshots.").Style(style.FontSize(t.body), style.TextColor(t.muted))
		return
	}
	listCard(t, func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, d := range changed {
			if i >= 50 {
				break
			}
			listRow(t, func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .FontSize(t.micro) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(diffStatusColor(t, d.Status)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(diffStatusLabel(d.Status)).Style(style.FontSize(t.micro), style.FontWeight(style.Bold), style.TextColor(diffStatusColor(t, d.Status)))
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(d.Path).Style(style.FontSize(t.body), style.TextColor(t.ink), style.Grow(1))
					if d.Before != nil || d.After != nil {
						busy := a.hist.busy || a.hist.diffBusy
						ui.Button("Diff").Key("diff-" + d.Path).Disabled(busy).OnClick(func() {
							a.loadDiff(d)
						})
						restoreLabel := "Restore file"
						if d.Before != nil && d.Before.Kind == history.EntryDir || d.After != nil && d.After.Kind == history.EntryDir {
							restoreLabel = "Restore folder"
						}
						ui.Button(restoreLabel).Key("restore-path-" + d.Path).Disabled(busy).OnClick(func() {
							a.previewRestore(a.snapshotForDiff(d), []string{d.Path}, d.Path)
						})
					}
				})
			})
			if i < len(changed)-1 && i < 49 {
				divider(t)
			}
		}
	})
	if len(changed) > 50 {
		helperText(t, fmt.Sprintf("Showing 50 of %d changed paths.", len(changed)))
	}
}

func (a *app) diffSection(t palette) {
	if a.hist.diffPath == "" {
		return
	}
	sectionTitle(t, "Version comparison")
	// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(a.hist.diffPath).Style(style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
	if a.hist.diffBusy {
		progressRow(t, "Reading saved content…")
	}
	if a.hist.diffNote != "" {
		helperText(t, a.hist.diffNote)
	}
	if len(a.hist.diffLines) == 0 {
		return
	}
	listCard(t, func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(2)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, line := range a.hist.diffLines {
				color := t.muted
				switch line.kind {
				case '+':
					color = t.successInk
				case '-':
					color = t.dangerInk
				}
				// TODO(mygo 1.0): .FontSize(t.micro) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(string(line.kind)+line.text).Style(style.FontSize(t.micro), style.TextColor(color))
			}
		})
	})
}

func (a *app) restoreModalKey() string {
	plan := a.hist.restore
	if plan == nil {
		return fmt.Sprintf("nil|%t|%s", a.hist.restoreBusy, a.hist.restoreErr)
	}
	return fmt.Sprintf("%p|%s|%d|%d|%d|%d|%t|%s",
		plan, a.hist.restoreLabel, plan.Creates, plan.Conflicts, plan.Extras, len(plan.Changes),
		a.hist.restoreBusy, a.hist.restoreErr)
}

func (a *app) restoreModal() {
	plan := a.hist.restore
	if plan == nil {
		return
	}
	t := tokens()
	c := ui.Current()
	const modalPadding = float32(12)
	modalWidth := min(float32(560), c.Size().Get().Width*0.92) - modalPadding*2
	if modalWidth <= 0 {
		modalWidth = 520
	}
	listHeight := min(float32(300), max(float32(126), c.Size().Get().Height-470))
	listHeight = float32(int(listHeight/42) * 42)
	ui.Column().Style(style.Width(modalWidth), style.Padding(modalPadding), style.Gap(16)).Children(func() {
		modalHeader(t, "Restore "+a.hist.restoreLabel,
			"Kasane saves a safety snapshot first. Files added later stay unchanged; conflicts are replaced.")
		// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("%d to create · %d to replace · %d left unchanged", plan.Creates, plan.Conflicts, plan.Extras).
			Style(style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
		if a.hist.restoreQuery == nil {
			a.hist.restoreQuery = ui.NewSignal("")
			a.hist.restoreFilter = ui.NewSignal("Changes")
		}
		rows := func() []history.RestoreChange {
			query := strings.ToLower(strings.TrimSpace(a.hist.restoreQuery.Get()))
			filter := a.hist.restoreFilter.Get()
			out := make([]history.RestoreChange, 0, len(plan.Changes))
			for _, change := range plan.Changes {
				if !restoreFilterMatch(change.Action, filter) {
					continue
				}
				if query != "" &&
					!strings.Contains(strings.ToLower(change.Path), query) &&
					!strings.Contains(strings.ToLower(change.Reason), query) {
					continue
				}
				out = append(out, change)
			}
			return out
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(t.gapS), style.Align(style.Center)).Children(func() {
			ui.TextInput(a.hist.restoreQuery).Placeholder("Search files or folders").Label("Search files").
				Style(style.Grow(1)).Disabled(a.hist.restoreBusy)
			ui.Select(a.hist.restoreFilter, []string{"Changes", "Replace", "Create", "Unchanged", "All"}).
				Label("Filter").Style(style.Width(150)).Disabled(a.hist.restoreBusy)
		})
		ui.Text(func() string {
			shown, total := len(rows()), len(plan.Changes)
			if shown == total {
				if total > int(listHeight/42) {
					return fmt.Sprintf("%d paths · scroll to see more", total)
				}
				return fmt.Sprintf("%d paths", total)
			}
			return fmt.Sprintf("Showing %d of %d paths", shown, total)
		}).Style(style.FontSize(t.small), style.TextColor(t.muted))
		helperText(t, "Filters only narrow the list; restore applies to every path.")
		ui.Box().Style(style.Width(style.Fill), style.Height(listHeight), style.BorderWidth(1), style.BorderColor(t.border), style.Radius(t.radius)).Children(func() {
			ui.Show(func() bool { return len(rows()) > 0 }, func() {
				ui.List(rows, func(change history.RestoreChange) string { return change.Path }, func(change history.RestoreChange, _ ui.ListRow) {
					reason := change.Reason
					if change.Action == history.RestoreConflict && reason == "current content differs from the snapshot" {
						reason = ""
					}
					ui.Column().Style(style.Width(style.Fill), style.Gap(2), style.Padding(4, 8)).Tooltip(change.Reason).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(t.gapS), style.Align(style.Center)).Children(func() {
							ui.Text(restoreActionLabel(change.Action)).
								Style(style.Width(76), style.FontSize(t.micro), style.FontWeight(style.Bold), style.TextColor(restoreActionColor(t, change.Action)))
							ui.Text(change.Path).Style(style.Grow(1), style.FontSize(t.body), style.TextColor(t.ink), style.SingleLine(true), style.Ellipsis("…"))
						})
						if reason != "" {
							ui.Text(reason).Style(style.FontSize(t.micro), style.TextColor(t.muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
				}).Style(style.Width(style.Fill), style.Height(style.Fill)).RowHeight(42).KeepScrollbars(true).
					ScrollbarStyle(ui.ScrollbarStyle{Track: t.border, Thumb: t.muted})
			})
			ui.Show(func() bool { return len(rows()) == 0 }, func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(t.gapS)).Children(func() {
					ui.Text("No files match this search.").Style(style.FontSize(t.body), style.TextColor(t.muted))
					ui.Button("Clear search").OnClick(func() {
						a.hist.restoreQuery.Set("")
						a.hist.restoreFilter.Set("Changes")
					})
				})
			})
		})
		if a.hist.restoreErr != "" {
			errorBanner(t, a.hist.restoreErr)
		}
		if a.hist.restoreBusy {
			progressRow(t, "Restoring and recording the new state…")
		}
		actionRow(t, func() {
			label := "Restore"
			if plan.Conflicts > 0 {
				label = fmt.Sprintf("Restore and replace %d", plan.Conflicts)
			}
			if a.hist.restoreBusy {
				label = "Restoring…"
			}
			ui.PrimaryButton(label).Disabled(a.hist.restoreBusy || plan.Creates+plan.Conflicts == 0).OnClick(func() {
				a.beginRestore()
			})
			ui.Button("Cancel").Disabled(a.hist.restoreBusy).OnClick(func() {
				a.cancelRestore()
			})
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

func diffStatusColor(t palette, status history.DiffStatus) style.Color {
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

func restoreFilterMatch(action history.RestoreAction, filter string) bool {
	switch filter {
	case "All":
		return true
	case "Replace":
		return action == history.RestoreConflict
	case "Create":
		return action == history.RestoreCreate || action == history.RestoreMkdir
	case "Unchanged":
		return action == history.RestoreSkip || action == history.RestoreExtra
	default: // Changes
		return action == history.RestoreCreate || action == history.RestoreMkdir || action == history.RestoreConflict
	}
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

func restoreActionColor(t palette, action history.RestoreAction) style.Color {
	switch action {
	case history.RestoreCreate, history.RestoreMkdir:
		return t.successInk
	case history.RestoreConflict:
		return t.dangerInk
	default:
		return t.muted
	}
}
