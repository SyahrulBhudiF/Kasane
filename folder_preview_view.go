package main

import (
	"fmt"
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
	icon, title := "↻", label
	detail := a.auto.detail
	switch label {
	case "Up to date":
		icon, title = "✓", name+" is up to date"
		if !a.auto.lastChecked.IsZero() {
			detail = "Last checked " + a.auto.lastChecked.Local().Format("2 Jan, 15:04") + "."
		}
	case "Needs attention":
		icon, title = "!", name+" needs attention"
	case "Waiting to sync":
		icon, title = "!", "Waiting to sync "+name
	case "Idle":
		icon, title = "–", "Sync "+name
		detail = "Start syncing to check for new files in this folder."
	}
	statusCard(t, tone, icon, title, detail, func() {
		a.openFolderButton()
		a.autoReviewActions()
	})
	if a.openFolderErr != "" {
		errorBanner(t, a.openFolderErr)
	}
}

func (a *app) autoReviewActions() {
	if !a.auto.running && a.matchesDriveFolder() {
		ui.Button("Start syncing").Disabled(a.folder.busy()).OnClick(func() {
			a.startAutoSyncLocked()
			a.postSyncUI()
		})
	}
	ui.Button("Review changes").Disabled(a.folder.busy() || !a.matchesDriveFolder()).OnClick(func() {
		a.openManualReview()
	})
}

func (a *app) openManualReview() {
	a.withPrimaryStopped(a.reviewSavedFolder)
}

func (a *app) withPrimaryStopped(action func()) {
	if syncStopped(a.auto.done) {
		action()
		return
	}
	a.folder.picking = true
	done := a.cancelAutoSyncLocked()
	go func() {
		<-done
		a.publish(func() {
			a.folder.picking = false
			if !a.shuttingDown && a.matchesDriveFolder() {
				action()
			}
		})
	}()
}

func (a *app) reviewSavedFolder() {
	if a.status != statusConnected || a.folder.busy() {
		return
	}
	a.folder = folderSetup{open: true, path: a.synced.path, include: a.synced.include, exclude: a.synced.exclude,
		includeSig: ui.NewSignal(a.synced.include), excludeSig: ui.NewSignal(a.synced.exclude)}
	a.previewFolder()
}

func (a *app) folderSetupModal() {
	t := tokens()
	s := &a.folder
	ui.Column().Style(style.Width(512), style.Gap(12)).Children(func() {
		title := "First sync preview"
		switch {
		case s.resumingPending:
			title = "Pending transfers"
		case s.pair != nil || s.path != "" && s.path == a.synced.path:
			title = "Review folder changes"
		}
		modalHeader(t, title, "")
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(373)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				remoteName := a.cfg.RootName
				if s.pair != nil {
					remoteName = s.pair.root.RemoteName
				}
				// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Google Drive: "+remoteName).Style(style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.path != "" {
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("On this device: "+folderDisplayName(s.path)).Style(style.FontSize(t.body), style.TextColor(t.muted))
					if s.resumingPending {
						helperText(t, "Kasane rechecks every saved file before continuing.")
					}
				}
				if s.err != "" {
					errorBanner(t, s.err)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.cancel != nil {
					label := "Reading folder listings…"
					if s.resumingPending {
						label = "Resuming saved transfers…"
						if s.progress.RootID != "" {
							label = fmt.Sprintf("Resumed %d of %d · %d waiting to retry · %d blocked",
								s.total-len(s.progress.Items), s.total, s.progress.Retryable, s.progress.Blocked)
						}
						if s.progress.Paused {
							label = "Paused · " + label
						}
					} else if s.applying {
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
									s.total-len(s.progress.Items), s.total, s.progress.Retryable, s.progress.Blocked)
							}
						}
						if s.progress.Paused {
							label = "Paused · " + label
						}
					}
					progressRow(t, label)
					if s.applying && !s.resolving && s.total > 0 && s.progress.RootID != "" {
						completed := max(0, s.total-len(s.progress.Items))
						ui.ProgressBar(float64(completed) / float64(s.total)).Style(style.Width(style.Fill)).Label("Transfer progress")
					}
				}
				if s.plan != nil {
					a.showFolderPreview(t, *s.plan)
				}
				if s.path != "" && !s.resumingPending && !s.applying {
					s.filterFields(t)
				}
			})
		})
		note := "Preview doesn’t change files. Transfer new files won’t replace or delete anything."
		cancelLabel := "Cancel"
		if s.applying {
			note = "Pause stops new work; running transfers finish to a checkpoint. Closing Kasane saves pending work for the next launch."
			cancelLabel = "Stop"
		}
		if s.resolving {
			note = "Kasane rechecks both copies before writing. Your original is saved as a conflict copy; stopping saves the remaining queue."
		}
		if s.resumingPending {
			note = "Stopping saves the remaining queue for the next launch."
		}
		helperText(t, note)
		actionRow(t, func() {
			blocked := a.status != statusConnected || s.busy()
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case s.applying:
				label := "Transfer new files"
				if s.resolving {
					label = "Resolving…"
				}
				if s.resumingPending {
					label = "Resuming…"
				}
				ui.PrimaryButton(label).Disabled(true)
			case s.plan != nil && !s.plan.Blocked && len(s.plan.Actions) != 0:
				ui.PrimaryButton("Transfer new files").Disabled(blocked).OnClick(func() {
					a.transferFolder()
				})
			case s.savedCount > 0:
				ui.PrimaryButton("Resume transfers").Disabled(blocked).OnClick(func() {
					a.runFolder(folderRun{resume: true})
				})
			default:
				ui.PrimaryButton("Preview sync").Disabled(blocked || s.path == "").OnClick(func() {
					a.previewFolder()
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !s.resumingPending && s.pair == nil {
				ui.Button("Change folder").Disabled(blocked).OnClick(func() {
					a.chooseLocalFolder()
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

func (s *folderSetup) filterFields(t palette) {
	sectionTitle(t, "Optional filters")
	helperText(t, "One pattern per line. Leave Include blank for all files. Ignore wins.")
	if s.includeSig == nil {
		s.includeSig = ui.NewSignal(s.include)
		s.excludeSig = ui.NewSignal(s.exclude)
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(t.gapS)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
			ui.Text("Include").Style(style.FontSize(t.small), style.FontWeight(style.Bold), style.TextColor(t.ink))
			ui.TextArea(s.includeSig).Label("Include patterns").Style(style.Height(96), style.Width(style.Fill)).Disabled(s.busy())
		})
		ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
			ui.Text("Ignore").Style(style.FontSize(t.small), style.FontWeight(style.Bold), style.TextColor(t.ink))
			ui.TextArea(s.excludeSig).Label("Ignore patterns").Style(style.Height(96), style.Width(style.Fill)).Disabled(s.busy())
		})
	})
}

func (a *app) showFolderPreview(t palette, preview ksync.NewFilePreview) {
	plan := preview.Plan
	if plan.Blocked {
		errorBanner(t, "Preview incomplete: "+plan.BlockReason+". Check folder access and try again.")
		return
	}
	var uploads, downloads, skipped int
	for _, action := range plan.Actions {
		if action.Kind == ksync.ActionUpload {
			uploads++
		} else {
			downloads++
		}
	}
	for _, skip := range plan.Skipped {
		if skip.Reason == ksync.SkipExcluded || skip.Reason == ksync.SkipUnsupported {
			skipped++
		}
	}
	// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Textf("Uploads: %d   Downloads: %d   Conflicts: %d   Skipped: %d", uploads, downloads, len(plan.Conflicts), skipped).
		Style(style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
	if uploads+downloads+len(plan.Conflicts)+skipped == 0 {
		// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("No new files to transfer.").Style(style.FontSize(t.body), style.TextColor(t.muted))
		return
	}
	shown := 0
	row := func(label, path string, color style.Color) {
		if shown < 30 {
			// TODO(mygo 1.0): .FontSize(t.small) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label+" · "+path).Style(style.FontSize(t.small), style.TextColor(color))
		}
		shown++
	}
	for i, conflict := range plan.Conflicts {
		if i >= 5 || a.folder.applying {
			row("Conflict", conflict.Path, t.dangerInk)
			continue
		}
		shown++
		// TODO(mygo 1.0): listCard no longer takes a context: give the key to the element it makes with .Key
		listCard(t, func() {
			listRow(t, func() {
				// TODO(mygo 1.0): .Gap(t.gapS) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(style.Gap(t.gapS), style.Align(style.Center)).Children(func() {
					statusPill(t, toneDanger, "Conflict")
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(conflict.Path).Style(style.Grow(1), style.FontSize(t.body), style.FontWeight(style.Bold), style.TextColor(t.ink))
				})
				// TODO(mygo 1.0): .Gap(t.gapM) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		})
	}
	if len(plan.Conflicts) > 5 {
		helperText(t, fmt.Sprintf("Showing choices for 5 of %d conflicts.", len(plan.Conflicts)))
	}
	for _, action := range plan.Actions {
		label := "Download"
		if action.Kind == ksync.ActionUpload {
			label = "Upload"
		}
		row(label, action.Path, t.ink)
	}
	for _, skip := range plan.Skipped {
		switch skip.Reason {
		case ksync.SkipExcluded:
			row("Excluded", skip.Path, t.muted)
		case ksync.SkipUnsupported:
			row("Skipped", skip.Path+" — "+skip.Detail, t.muted)
		}
	}
	if shown > 30 {
		helperText(t, fmt.Sprintf("Showing 30 of %d results.", shown))
	}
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

func (a *app) conflictChoices(t palette, conflict ksync.Conflict, caps storage.Capabilities) {
	local, remote, both, note := resolutionOptions(conflict, caps)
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
	actionRow(t, func() {
		ui.Button("Keep local").Key("keep-local-" + conflict.ID).Disabled(!local).OnClick(func() {
			a.resolveConflict(conflict.ID, ksync.KeepLocal)
		})
		ui.Button("Keep remote").Key("keep-remote-" + conflict.ID).Disabled(!remote).OnClick(func() {
			a.resolveConflict(conflict.ID, ksync.KeepRemote)
		})
		ui.Button("Keep both").Key("keep-both-" + conflict.ID).Disabled(!both).OnClick(func() {
			a.resolveConflict(conflict.ID, ksync.KeepBoth)
		})
	})
	if note != "" {
		helperText(t, note)
	}
}

func resolutionOptions(conflict ksync.Conflict, caps storage.Capabilities) (local, remote, both bool, note string) {
	switch conflict.Kind {
	case ksync.ConflictBothCreated, ksync.ConflictEditEdit:
		local, both = caps.ConditionalUpdate, caps.ConditionalUpdate
		remote = true
		if !caps.ConditionalUpdate {
			note = "This storage can’t safely replace a remote file. Keep remote saves your local copy first; to keep local or both, resolve this file in storage."
		}
	case ksync.ConflictLocalDeletedRemoteChanged:
		remote = true
		note = "Kasane won’t delete a remote file during conflict review. Keep remote restores it locally; delete it in storage if that is what you want."
	case ksync.ConflictLocalChangedRemoteDeleted:
		local, both = true, true
		note = "Keeping the remote deletion would remove your local file, so Kasane leaves that choice to you."
	default:
		note = "Resolve this conflict in storage, then preview again."
	}
	return local, remote, both, note
}
