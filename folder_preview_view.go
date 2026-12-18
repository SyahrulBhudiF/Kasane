package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func (a *app) folderCard(t palette) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.synced.path != "" {
		if !a.manualPreview {
			a.autoSyncCard(t)
			return
		}
		syncedFolderCard(t, a.synced.path, func() {
			ui.Button("Review again").Disabled(a.folder.busy()).OnClick(func() {
				a.reviewSavedFolder()
			})
			ui.Button("Change folder").Disabled(a.folder.busy()).OnClick(func() {
				a.chooseLocalFolder()
			})
		})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !a.manualPreview {
		if a.auto.phase == autoSyncAttention && a.auto.detail != "" {
			errorBanner(t, a.auto.detail)
		}
		statusCard(t, toneNeutral, "", "Choose where to put your files", "Once you choose a folder, Kasane syncs new photos and files you put there.", func() {
			ui.PrimaryButton("Choose folder").Disabled(a.folder.busy()).OnClick(func() {
				a.chooseLocalFolder()
			})
		})
		return
	}
	statusCard(t, toneWarning, "", "Sync a folder", "Choose a local folder and review the new files before transferring them.", func() {
		ui.PrimaryButton("Choose local folder").Disabled(a.folder.busy()).OnClick(func() {
			a.chooseLocalFolder()
		})
	})
}

func (a *app) autoSyncCard(t palette) {
	name := folderDisplayName(a.synced.path)
	tone, label := a.folderStatus()
	if label == driveQuotaTitle {
		detail := driveQuotaDetail(a.pending.Count - a.pending.Blocked)
		if a.auto.phase == autoSyncStorageFull {
			detail = a.auto.detail
		}
		statusCard(t, tone, "!", label, detail, func() {
			a.openFolderButton()
			manageDriveStorageButton()
		})
		if a.openFolderErr != "" {
			errorBanner(t, a.openFolderErr)
		}
		return
	}
	icon, title := "↻", label
	detail := a.auto.detail
	if a.auto.phase == autoSyncSyncing && a.auto.progress.Phase != ksync.ProgressTransferring {
		detail = ""
	}
	switch label {
	case "Up to date":
		icon, title = "✓", name+" is up to date"
		if !a.auto.lastChecked.IsZero() {
			detail = "Last checked " + a.auto.lastChecked.Local().Format("2 Jan, 15:04") + "."
		}
	case "Some files weren’t copied":
		icon = "–"
		if detail == "" {
			detail = "Those files are unchanged. Your other files can still sync."
		}
	case "Couldn’t finish syncing", "Different copies found":
		icon = "!"
	case "Waiting to sync":
		icon, title = "!", "Waiting to sync "+name
	case "Idle":
		icon, title = "–", "Sync "+name
		detail = "Start syncing to check for new files in this folder."
	}
	if a.showAccountAttribution() {
		if acct, ok := a.accountForPrimaryFolder(); ok {
			acctDetail := a.folderAccountDetail(acct.cfg.ID, name, acct.cfg.RootName)
			if detail == "" {
				detail = acctDetail
			} else {
				detail = acctDetail + " · " + detail
			}
		}
	}
	fraction := -1.0
	if a.auto.phase == autoSyncSyncing && a.auto.progress.Phase == ksync.ProgressTransferring {
		fraction = syncFraction(a.auto.progress)
	}
	statusCardWithProgress(t, tone, icon, title, detail, fraction, func() {
		a.openFolderButton()
		a.autoReviewActions(label)
	})
	if a.openFolderErr != "" {
		errorBanner(t, a.openFolderErr)
	}
}

func manageDriveStorageButton() {
	c := ui.Current()
	ui.Button("Manage Drive storage").Style(style.AlignSelf(style.Start)).OnClick(func() {
		c.OpenURL("https://drive.google.com/drive/quota")
	})
}

func (a *app) autoReviewActions(status string) {
	if !a.auto.running && a.matchesDriveFolder() && a.pending.Count == a.pending.Blocked {
		ui.Button("Start syncing").Disabled(a.folder.busy()).OnClick(func() {
			a.startAutoSyncLocked()
			a.postSyncUI()
		})
	}
	ui.Button(reviewFilesLabel(status)).Disabled(!a.canReviewChanges(nil) || !a.matchesDriveFolder()).OnClick(func() {
		a.openManualReview()
	})
}

func reviewFilesLabel(status string) string {
	switch status {
	case "Different copies found":
		return "Compare copies"
	case "Some files weren’t copied":
		return "See which files"
	default:
		return "Check files"
	}
}

func (a *app) canReviewChanges(pair *folderPair) bool {
	state := &a.auto
	if pair != nil {
		state = &pair.auto
	}
	return !a.folder.busy() && !a.folder.open && state.phase != autoSyncSyncing
}

func (a *app) openManualReview() {
	if !a.canReviewChanges(nil) {
		return
	}
	if syncStopped(a.auto.done) {
		a.reviewSavedFolder()
		return
	}
	a.folder.picking = true
	done := a.cancelAutoSyncLocked()
	go func() {
		<-done
		a.publish(func() {
			a.folder.picking = false
			if !a.shuttingDown && a.matchesDriveFolder() {
				a.reviewSavedFolder()
			}
		})
	}()
}

func (a *app) reviewSavedFolder() {
	if a.status != statusConnected || a.folder.busy() {
		return
	}
	a.folder = folderSetup{open: true, path: a.synced.path, include: a.synced.include, exclude: a.synced.exclude,
		skipSig: ui.NewSignal(a.synced.include != "" || a.synced.exclude != "")}
	a.previewFolder()
}

func (a *app) folderSetupKey() string {
	s := &a.folder
	p := s.progress
	return fmt.Sprintf("%t|%t|%p|%t|%t|%t|%s|%s|%p|%t|%t|%t|%s|%d|%d|%d|%d|%t|%d|%d|%s|%s|%t|%s",
		s.setup, s.reviewConflicts, s.plan, s.applying, s.resolving, s.showFilters,
		s.err, s.path, s.pair, s.picking, s.filterPicking, s.cancel != nil,
		p.RootID, p.Running, p.Retryable, p.Blocked, len(p.Items), p.Paused,
		s.total, a.status, s.include, s.exclude, a.showAccountAttribution(), a.cfg.RootName)
}

func (a *app) folderSetupModal() {
	t := tokens()
	s := &a.folder
	if s.setup {
		a.folderSetupView(t)
		return
	}
	if s.reviewConflicts && s.plan != nil && !s.applying {
		a.conflictReview(t, *s.plan)
		return
	}
	ui.Column().Style(style.Width(512), style.Gap(12)).Children(func() {
		reviewing := s.pair != nil || s.path != "" && s.path == a.synced.path
		title := "Check files before copying"
		if reviewing {
			title = "What will sync?"
		}
		modalHeader(t, title, "")
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(280)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				remoteName := a.cfg.RootName
				accountID := a.synced.accountID
				if s.pair != nil {
					remoteName = s.pair.root.RemoteName
					accountID = s.pair.root.AccountID
				}
				driveLine := "Google Drive: " + remoteName
				if a.showAccountAttribution() {
					driveLine = "Google Drive (" + a.accountLabel(accountID) + "): " + remoteName
				}
				ui.Text(driveLine).Style(style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.path != "" {
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("On this device: "+folderDisplayName(s.path)).Style(style.FontSize(t.body), style.TextColor(t.muted))
				}
				if s.err != "" {
					errorBanner(t, s.err)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.cancel != nil {
					label := "Reading folder listings…"
					if s.applying {
						label = "Rechecking the approved plan…"
						if s.resolving {
							label = "Resolving the conflict…"
						}
						if s.progress.RootID != "" {
							if s.resolving {
								label = fmt.Sprintf("%s · %d running · %d waiting to retry · %d blocked",
									label, s.progress.Running, s.progress.Retryable, s.progress.Blocked)
							} else {
								label = fmt.Sprintf("Transferred %d of %d · %d waiting to retry · %d blocked",
									s.completedTransfers(), s.total, s.progress.Retryable, s.progress.Blocked)
							}
						}
						if s.progress.Paused {
							label = "Paused · " + label
						}
					}
					progressRow(t, label)
					if s.applying && !s.resolving && s.total > 0 && s.progress.RootID != "" {
						ui.ProgressBar(float64(s.completedTransfers()) / float64(s.total)).Style(style.Width(style.Fill)).Label("Transfer progress")
					}
				}
				if s.plan != nil {
					a.showFolderPreview(t, *s.plan)
				}
				if s.showFilters && !s.applying {
					a.filterFields(t)
				}
			})
		})
		divider(t)
		note := "Copying new files won’t replace or delete anything."
		if s.plan != nil {
			switch {
			case len(s.plan.Conflicts) > 0:
				note = "Different copies stay unchanged until you choose what to keep."
			case len(s.plan.Actions) == 0 && hasSavedTransferSkip(s.plan.Plan):
				note = "Kasane won’t change these files."
			}
		}
		cancelLabel := "Cancel"
		if s.applying {
			note = "Pause stops new work; running transfers finish to a checkpoint. Closing Kasane saves pending work for the next launch."
			cancelLabel = "Stop"
		}
		if s.resolving {
			note = "Kasane rechecks both copies before writing. Your original is saved as a conflict copy; stopping saves the remaining queue."
		}
		helperText(t, note)
		if !s.applying {
			actionRow(t, func() {
				blocked := a.status != statusConnected || s.busy()
				if s.path != "" {
					label := "Choose files to leave out"
					if s.showFilters {
						label = "Hide file choices"
					}
					ui.Button(label).Disabled(blocked).OnClick(func() {
						s.showFilters = !s.showFilters
						if s.showFilters {
							s.plan = nil
						}
						a.postSyncUI()
					})
				}
				if !reviewing {
					ui.Button("Change folder").Disabled(blocked).OnClick(func() {
						a.chooseLocalFolder()
					})
				}
			})
		}
		actionRow(t, func() {
			blocked := a.status != statusConnected || s.busy()
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case s.applying:
				label := "Transfer new files"
				if s.resolving {
					label = "Resolving…"
				}
				ui.PrimaryButton(label).Disabled(true)
			case s.plan != nil && !s.plan.Blocked && len(s.plan.Actions) != 0:
				ui.PrimaryButton("Transfer new files").Disabled(blocked).OnClick(func() {
					a.transferFolder()
				})
			case s.plan != nil && !s.plan.Blocked:
				cancelLabel = "Done"
				if len(s.plan.Conflicts) > 0 {
					cancelLabel = "Close"
				}
			default:
				ui.PrimaryButton("Preview sync").Disabled(blocked || s.path == "").OnClick(func() {
					a.previewFolder()
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s.applying && s.control.Pause != nil {
				label := "Pause"
				if s.progress.Paused {
					label = "Resume"
				}
				ui.Button(label).OnClick(func() {
					a.toggleFolderPause()
				})
			}
			ui.Button(cancelLabel).Disabled(s.picking).OnClick(func() {
				a.closeFolderSetup()
			})
		})
	})
}

func (a *app) folderSetupView(t palette) {
	s := &a.folder
	if s.skipSig == nil {
		s.skipSig = ui.NewSignal(false)
	}
	ui.Column().Style(style.Width(512), style.Gap(12)).Children(func() {
		modalHeader(t, "Sync this folder?", "")
		ui.Text("On this device: "+folderDisplayName(s.path)).
			Style(style.FontSize(t.body), style.TextColor(t.muted))
		ui.Text("Kasane will sync new files automatically. You can change this later in Folder settings.").
			Style(style.FontSize(t.body), style.TextColor(t.ink))
		ui.Checkbox(s.skipSig, "Don’t sync some files or folders")
		helperText(t, "Everything else in this folder keeps syncing.")
		ui.Show(s.skipSig, func() {
			a.filterFields(t)
		})
		if s.err != "" {
			errorBanner(t, s.err)
		}
		actionRow(t, func() {
			ui.PrimaryButton("Start syncing").Disabled(s.busy()).OnClick(func() {
				a.startFolderSetup()
			})
			ui.Button("Cancel").OnClick(func() {
				a.closeFolderSetup()
			})
		})
	})
}

func (s *folderSetup) completedTransfers() int {
	return max(0, s.total+s.plan.BlockedTransfers-len(s.progress.Items))
}

func (a *app) filterFields(t palette) {
	s := &a.folder
	s.initSkipItems()
	sectionTitle(t, "Choose what not to sync")
	helperText(t, "Pick files or folders to leave out.")
	if s.include != "" {
		ui.Text("This folder still uses an older “only these files” filter.").
			Style(style.FontSize(t.small), style.TextColor(t.muted))
	}
	ui.Show(func() bool { return len(s.skipItems.Get()) == 0 }, func() {
		helperText(t, "Nothing is left out yet.")
	})
	ui.Show(func() bool { return len(s.skipItems.Get()) > 0 }, func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.For(s.skipItems, func(rule string) string { return rule }, func(rule string) {
				label := rule
				icon := fileIcon
				if path, ok := ksync.LiteralPath(rule); ok {
					label = path
					if info, err := os.Stat(filepath.Join(s.path, filepath.FromSlash(path))); err == nil && info.IsDir() {
						icon = folderIcon
					}
				}
				ui.Row().Style(style.Width(style.Fill), style.Gap(t.gapS), style.Align(style.Center)).Children(func() {
					drawIcon(icon, t.dark)
					ui.Text(label).Style(style.Grow(1), style.FontSize(t.body), style.TextColor(t.ink), style.Ellipsis("…"))
					ui.Button("Remove").Disabled(s.busy()).OnClick(func() {
						a.removeSkipRule(rule)
					})
				})
			})
		})
	})
	actionRow(t, func() {
		ui.Button("Leave out files").Disabled(s.busy()).OnClick(func() {
			a.chooseSkip(false)
		})
		ui.Button("Leave out folders").Disabled(s.busy()).OnClick(func() {
			a.chooseSkip(true)
		})
		if s.include != "" || len(s.skipItems.Peek()) > 0 {
			ui.Button("Sync everything instead").OnClick(func() {
				s.include = ""
				s.exclude = ""
				s.skipItems.Set(nil)
				s.skipSig.Set(false)
				s.showFilters = false
				s.plan = nil
				a.postSyncUI()
			})
		}
	})
}

func (a *app) showFolderPreview(t palette, preview ksync.NewFilePreview) {
	plan := preview.Plan
	if plan.Blocked {
		errorBanner(t, "Kasane couldn’t check both folders. Make sure you can open them, then try again.")
		return
	}
	if len(plan.Actions) == 0 && len(plan.Conflicts) == 0 {
		helperText(t, "No new files to transfer.")
	}
	shown := 0
	row := func(text string, color style.Color) {
		if shown < 30 {
			ui.Text(text).Style(style.Width(style.Fill), style.Wrap(true), style.FontSize(t.small), style.TextColor(color))
		}
		shown++
	}
	if len(plan.Conflicts) > 0 {
		sectionTitle(t, "Different copies of the same file")
		helperText(t, fmt.Sprintf("%d %s need your choice. Other files can still be copied.", len(plan.Conflicts), plural(len(plan.Conflicts), "file", "files")))
		ui.Button("Review different copies").Disabled(a.folder.applying).OnClick(func() {
			a.folder.reviewConflicts = true
			a.postSyncUI()
		})
	}
	for _, group := range []struct {
		destination string
		kind        ksync.ActionKind
	}{{"Google Drive", ksync.ActionCreateRemoteFolder}, {"Google Drive", ksync.ActionUpload}, {"this computer", ksync.ActionDownload}} {
		count := 0
		for _, action := range plan.Actions {
			if action.Kind == group.kind {
				count++
			}
		}
		if count > 0 {
			if group.kind == ksync.ActionCreateRemoteFolder {
				sectionTitle(t, fmt.Sprintf("Create %d %s in Google Drive", count, plural(count, "folder", "folders")))
			} else {
				sectionTitle(t, fmt.Sprintf("Copy %d %s to %s", count, plural(count, "file", "files"), group.destination))
			}
			switch remaining := 30 - shown; {
			case remaining <= 0:
				helperText(t, "The rest of this list is not shown here. All items will still be included.")
			case count > remaining:
				helperText(t, fmt.Sprintf("Showing the first %d. All %d will be included.", remaining, count))
			}
			for _, action := range plan.Actions {
				if action.Kind == group.kind {
					row(action.Path, t.ink)
				}
			}
		}
	}
	showUnchanged := false
	needsNewName := false
	for _, skip := range plan.Skipped {
		var reason string
		switch skip.Reason {
		case ksync.SkipExcluded:
			reason = "You chose to leave this out"
		case ksync.SkipUnsupported:
			reason = skip.Detail
			if skip.Detail == "this file changed on this computer" {
				reason = "This file changed here. Kasane won’t replace the Drive copy automatically."
				needsNewName = true
			}
		case ksync.SkipSavedTransfer:
			reason = "Kasane couldn’t finish the last transfer"
		default:
			continue
		}
		if !showUnchanged {
			sectionTitle(t, "Files that stay as they are")
			showUnchanged = true
		}
		row(skip.Path+" · "+reason, t.muted)
	}
	if needsNewName {
		helperText(t, "To sync a changed file, save it with a new name or remove the old Drive copy, then check again.")
	}
	if shown > 30 {
		helperText(t, fmt.Sprintf("Showing 30 of %d results.", shown))
	}
}

func (a *app) conflictReview(t palette, preview ksync.NewFilePreview) {
	s := &a.folder
	if s.conflictQuery == nil {
		s.conflictQuery = ui.NewSignal("")
		s.conflictFilter = ui.NewSignal("All files")
		s.selectedConflict = ui.NewSignal("")
	}
	rows := func() []ksync.Conflict {
		query := strings.ToLower(strings.TrimSpace(s.conflictQuery.Get()))
		filter := s.conflictFilter.Get()
		result := make([]ksync.Conflict, 0, len(preview.Conflicts))
		for _, conflict := range preview.Conflicts {
			if !strings.Contains(strings.ToLower(conflict.Path), query) {
				continue
			}
			local, remote, both, _ := a.availableConflictChoices(conflict, preview.Capabilities)
			canChoose := local || remote || both
			if filter == "Can choose here" && !canChoose || filter == "Needs Drive" && canChoose {
				continue
			}
			result = append(result, conflict)
		}
		return result
	}
	ui.Column().Style(style.Width(512), style.Gap(8)).Children(func() {
		modalHeader(t, "Review different copies", "Choose a file to see your options. Nothing changes until you choose.")
		ui.Row().Style(style.Width(style.Fill), style.Gap(t.gapS), style.Align(style.Center)).Children(func() {
			ui.TextInput(s.conflictQuery).Placeholder("Search files or folders").Label("Search different copies").Style(style.Grow(1))
			ui.Select(s.conflictFilter, []string{"All files", "Can choose here", "Needs Drive"}).Label("Filter different copies").Style(style.Width(156))
		})
		ui.Text(func() string { return fmt.Sprintf("%d of %d files", len(rows()), len(preview.Conflicts)) }).Style(style.FontSize(t.small), style.TextColor(t.muted))
		ui.Box().Style(style.Width(style.Fill), style.Height(126), style.BorderWidth(1), style.BorderColor(t.border), style.Radius(t.radius)).Children(func() {
			ui.Show(func() bool { return len(rows()) == 0 }, func() {
				message := "No files match. Try another search or filter."
				if len(preview.Conflicts) == 0 {
					message = "No different copies left to review."
				}
				helperText(t, message)
			})
			ui.Show(func() bool { return len(rows()) > 0 }, func() {
				ui.List(rows, func(c ksync.Conflict) string { return c.ID }, func(c ksync.Conflict, _ ui.ListRow) {
					ui.ButtonBase().Role(ui.RoleButton).Label(c.Path).FocusRing(true).
						Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(8), style.Background(func() style.Color {
							if s.selectedConflict.Get() == c.ID {
								return t.accentSoft
							}
							return style.Transparent
						}), style.Hover(style.Background(t.accentSoft))).
						OnClick(func() { s.selectedConflict.Set(c.ID) }).Children(func() {
						ui.Text(c.Path).Style(style.Width(style.Fill), style.FontSize(t.body), style.TextColor(t.ink), style.SingleLine(true), style.Ellipsis("…"))
					})
				}).Style(style.Width(style.Fill), style.Height(style.Fill)).RowHeight(42).KeepScrollbars(true).Label("Different copies")
			})
		})
		ui.Dynamic(func() {
			id := s.selectedConflict.Get()
			var selected *ksync.Conflict
			for _, conflict := range rows() {
				if conflict.ID == id {
					selected = &conflict
					break
				}
			}
			if selected == nil {
				helperText(t, "Select a file above to compare its copies.")
				return
			}
			conflict := *selected
			ui.Text(conflict.Path).Style(style.Width(style.Fill), style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink), style.SingleLine(true), style.Ellipsis("…"))
			ui.Row().Style(style.Width(style.Fill), style.Gap(t.gapM)).Children(func() {
				local, remote := "No local copy", "No cloud copy"
				if f := conflict.Local; f != nil {
					local = conflictVersion(f.Kind, f.Size, f.ModTime)
				}
				if f := conflict.Remote; f != nil {
					remote = conflictVersion(f.Kind, f.Size, f.ModTime)
				} else if len(conflict.Remotes) > 0 {
					remote = fmt.Sprintf("%d copies with the same name", len(conflict.Remotes))
				}
				versionSummary(t, "On this device", local)
				versionSummary(t, "In Google Drive", remote)
			})
			a.conflictChoices(t, conflict, preview.Capabilities)
		})
		if s.err != "" {
			errorBanner(t, s.err)
		}
		actionRow(t, func() {
			ui.Button("Back to sync").OnClick(func() {
				s.reviewConflicts = false
				a.postSyncUI()
			})
		})
	})
}

func conflictVersion(kind ksync.EntryKind, size int64, modified time.Time) string {
	detail := "Folder"
	if kind == ksync.EntryFile {
		detail = formatBytes(size)
	}
	if !modified.IsZero() {
		detail += " · " + modified.Local().Format("2 Jan 2006, 15:04")
	}
	return detail
}

func hasSavedTransferSkip(plan ksync.Plan) bool {
	for _, skip := range plan.Skipped {
		if skip.Reason == ksync.SkipSavedTransfer {
			return true
		}
	}
	return false
}

func (a *app) conflictChoices(t palette, conflict ksync.Conflict, caps storage.Capabilities) {
	local, remote, both, note := a.availableConflictChoices(conflict, caps)
	actionRow(t, func() {
		ui.Button("Keep my copy").Key("keep-local-" + conflict.ID).Disabled(!local).OnClick(func() {
			a.resolveConflict(conflict.ID, ksync.KeepLocal)
		})
		ui.Button("Keep Drive copy").Key("keep-remote-" + conflict.ID).Disabled(!remote).OnClick(func() {
			a.resolveConflict(conflict.ID, ksync.KeepRemote)
		})
		ui.Button("Keep both copies").Key("keep-both-" + conflict.ID).Disabled(!both).OnClick(func() {
			a.resolveConflict(conflict.ID, ksync.KeepBoth)
		})
	})
	if note != "" {
		helperText(t, note)
	}
}

func (a *app) availableConflictChoices(conflict ksync.Conflict, caps storage.Capabilities) (local, remote, both bool, note string) {
	local, remote, both, note = resolutionOptions(conflict, caps)
	direction := a.synced.direction
	if a.folder.pair != nil {
		direction = a.folder.pair.root.Direction
	}
	if direction != ksync.TwoWay {
		local = local && direction == ksync.UploadOnly
		remote = remote && direction == ksync.DownloadOnly
		both = both && direction == ksync.UploadOnly && conflict.Kind == ksync.ConflictLocalChangedRemoteDeleted
		note = "Your sync direction limits which copies Kasane can keep."
	}
	return local, remote, both, note
}

func resolutionOptions(conflict ksync.Conflict, caps storage.Capabilities) (local, remote, both bool, note string) {
	switch conflict.Kind {
	case ksync.ConflictBothCreated, ksync.ConflictEditEdit:
		local, both = caps.ConditionalUpdate, caps.ConditionalUpdate
		remote = true
		if !caps.ConditionalUpdate {
			note = "This storage can’t safely replace a Drive file. Keep Drive copy saves your local copy first; to keep your own copy or both, resolve this file in Drive."
		}
	case ksync.ConflictLocalDeletedRemoteChanged:
		remote = true
		note = "Kasane won’t delete a Drive file during review. Keep Drive copy restores it here; delete it in Drive if that is what you want."
	case ksync.ConflictLocalChangedRemoteDeleted:
		local, both = true, true
		note = "Keeping the remote deletion would remove your local file, so Kasane leaves that choice to you."
	default:
		note = "Resolve this file in Drive, then check again."
	}
	return local, remote, both, note
}
