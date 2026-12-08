package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func (a *app) folderCard(c *ui.Context, t palette) {
	if a.synced.path != "" {
		if !a.manualPreview {
			a.autoSyncCard(c, t)
			return
		}
		syncedFolderCard(c, t, a.synced.path, func() {
			if ui.Button(c, "Review again").Disabled(a.folder.busy()).Clicked() {
				a.reviewSavedFolder()
			}
			if ui.Button(c, "Change folder").Disabled(a.folder.busy()).Clicked() {
				a.chooseLocalFolder()
			}
		})
		return
	}
	if !a.manualPreview {
		if a.auto.phase == autoSyncAttention && a.auto.detail != "" {
			errorBanner(c, t, a.auto.detail)
		}
		statusCard(c, t, toneNeutral, "", "Choose where to put your files", "Once you choose a folder, Kasane syncs new photos and files you put there.", func() {
			if ui.PrimaryButton(c, "Choose folder").Disabled(a.folder.busy()).Clicked() {
				a.chooseLocalFolder()
			}
		})
		return
	}
	statusCard(c, t, toneWarning, "", "Sync a folder", "Choose a local folder and review the new files before transferring them.", func() {
		if ui.PrimaryButton(c, "Choose local folder").Disabled(a.folder.busy()).Clicked() {
			a.chooseLocalFolder()
		}
	})
}

func (a *app) autoSyncCard(c *ui.Context, t palette) {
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
	statusCard(c, t, tone, icon, title, detail, func() {
		a.openFolderButton(c)
		a.autoReviewActions(c)
	})
	if a.openFolderErr != "" {
		errorBanner(c, t, a.openFolderErr)
	}
}

func (a *app) autoReviewActions(c *ui.Context) {
	if !a.auto.running && a.matchesDriveFolder() && ui.Button(c, "Start syncing").Disabled(a.folder.busy()).Clicked() {
		a.startAutoSyncLocked()
	}
	if ui.Button(c, "Review changes").Disabled(a.folder.busy() || !a.matchesDriveFolder()).Clicked() {
		a.openManualReview()
	}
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
	a.folder = folderSetup{open: true, path: a.synced.path, include: a.synced.include, exclude: a.synced.exclude}
	a.previewFolder()
}

func (a *app) folderSetupModal(c *ui.Context) {
	t := tokens(c)
	s := &a.folder
	ui.Column(c).Width(512).Gap(12).Children(func() {
		title := "First sync preview"
		switch {
		case s.resumingPending:
			title = "Pending transfers"
		case s.pair != nil || s.path != "" && s.path == a.synced.path:
			title = "Review folder changes"
		}
		modalHeader(c, t, title, "")
		ui.Scroll(c).FillWidth().MaxHeight(373).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				remoteName := a.cfg.RootName
				if s.pair != nil {
					remoteName = s.pair.root.RemoteName
				}
				ui.Text(c, "Google Drive: "+remoteName).FontSize(t.body).Bold().TextColor(t.ink).Wrap()
				if s.path != "" {
					ui.Text(c, "On this device: "+folderDisplayName(s.path)).FontSize(t.body).TextColor(t.muted).Wrap()
					if s.resumingPending {
						helperText(c, t, "Kasane rechecks every saved file before continuing.")
					}
				}
				if s.err != "" {
					errorBanner(c, t, s.err)
				}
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
					progressRow(c, t, label)
					if s.applying && !s.resolving && s.total > 0 && s.progress.RootID != "" {
						completed := max(0, s.total-len(s.progress.Items))
						ui.Progress(c, float64(completed)/float64(s.total)).FillWidth().Label("Transfer progress")
					}
				}
				if s.plan != nil {
					a.showFolderPreview(c, t, *s.plan)
				}
				if s.path != "" && !s.resumingPending && !s.applying {
					s.filterFields(c, t)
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
		helperText(c, t, note)
		actionRow(c, t, func() {
			blocked := a.status != statusConnected || s.busy()
			switch {
			case s.applying:
				label := "Transfer new files"
				if s.resolving {
					label = "Resolving…"
				}
				if s.resumingPending {
					label = "Resuming…"
				}
				ui.PrimaryButton(c, label).Disabled(true)
			case s.plan != nil && !s.plan.Blocked && len(s.plan.Actions) != 0:
				if ui.PrimaryButton(c, "Transfer new files").Disabled(blocked).Clicked() {
					a.transferFolder()
				}
			case s.savedCount > 0:
				if ui.PrimaryButton(c, "Resume transfers").Disabled(blocked).Clicked() {
					a.runFolder(folderRun{resume: true})
				}
			default:
				if ui.PrimaryButton(c, "Preview sync").Disabled(blocked || s.path == "").Clicked() {
					a.previewFolder()
				}
			}
			if !s.resumingPending && s.pair == nil {
				if ui.Button(c, "Change folder").Disabled(blocked).Clicked() {
					a.chooseLocalFolder()
				}
			}
			if s.applying && s.control.Pause != nil {
				label := "Pause"
				if s.progress.Paused {
					label = "Resume"
				}
				if ui.Button(c, label).Clicked() {
					a.toggleFolderPause()
				}
			}
			if ui.Button(c, cancelLabel).Disabled(s.picking).Clicked() {
				a.closeFolderSetup()
			}
		})
	})
}

func (s *folderSetup) filterFields(c *ui.Context, t palette) {
	sectionTitle(c, t, "Optional filters")
	helperText(c, t, "One pattern per line. Leave Include blank for all files. Ignore wins.")
	include, exclude := s.include, s.exclude
	ui.Row(c).FillWidth().Gap(t.gapS).Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "Include").FontSize(t.small).Bold().TextColor(t.ink)
			ui.TextArea(c, &s.include).Label("Include patterns").Height(96).FillWidth().Disabled(s.busy())
		})
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "Ignore").FontSize(t.small).Bold().TextColor(t.ink)
			ui.TextArea(c, &s.exclude).Label("Ignore patterns").Height(96).FillWidth().Disabled(s.busy())
		})
	})
	if s.include != include || s.exclude != exclude {
		s.plan, s.err = nil, ""
	}
}

func (a *app) showFolderPreview(c *ui.Context, t palette, preview ksync.NewFilePreview) {
	plan := preview.Plan
	if plan.Blocked {
		errorBanner(c, t, "Preview incomplete: "+plan.BlockReason+". Check folder access and try again.")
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
	ui.Text(c, fmt.Sprintf("Uploads: %d   Downloads: %d   Conflicts: %d   Skipped: %d", uploads, downloads, len(plan.Conflicts), skipped)).
		FontSize(t.body).Bold().TextColor(t.ink).Wrap()
	if uploads+downloads+len(plan.Conflicts)+skipped == 0 {
		ui.Text(c, "No new files to transfer.").FontSize(t.body).TextColor(t.muted)
		return
	}
	shown := 0
	row := func(label, path string, color ui.Color) {
		if shown < 30 {
			ui.Text(c, label+" · "+path).FontSize(t.small).TextColor(color).Wrap()
		}
		shown++
	}
	for i, conflict := range plan.Conflicts {
		if i >= 5 || a.folder.applying {
			row("Conflict", conflict.Path, t.dangerInk)
			continue
		}
		shown++
		listCard(c.Key(conflict.ID), t, func() {
			listRow(c, t, func() {
				ui.Row(c).Gap(t.gapS).AlignItems(ui.Center).Children(func() {
					statusPill(c, t, toneDanger, "Conflict")
					ui.Text(c, conflict.Path).Grow(1).FontSize(t.body).Bold().TextColor(t.ink).Wrap()
				})
				ui.Row(c).FillWidth().Gap(t.gapM).Children(func() {
					local, remote := "No local copy", "No cloud copy"
					if f := conflict.Local; f != nil {
						local = conflictVersion(f.Kind, f.Size, f.ModTime)
					}
					if f := conflict.Remote; f != nil {
						remote = conflictVersion(f.Kind, f.Size, f.ModTime)
					} else if len(conflict.Remotes) > 0 {
						remote = fmt.Sprintf("%d copies with the same name", len(conflict.Remotes))
					}
					versionSummary(c, t, "On this device", local)
					versionSummary(c, t, "In Google Drive", remote)
				})
				a.conflictChoices(c, t, conflict, preview.Capabilities)
			})
		})
	}
	if len(plan.Conflicts) > 5 {
		helperText(c, t, fmt.Sprintf("Showing choices for 5 of %d conflicts.", len(plan.Conflicts)))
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
		helperText(c, t, fmt.Sprintf("Showing 30 of %d results.", shown))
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

func (a *app) conflictChoices(c *ui.Context, t palette, conflict ksync.Conflict, caps storage.Capabilities) {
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
	actionRow(c, t, func() {
		if ui.Button(c.Key("keep-local-"+conflict.ID), "Keep local").Disabled(!local).Clicked() {
			a.resolveConflict(conflict.ID, ksync.KeepLocal)
		}
		if ui.Button(c.Key("keep-remote-"+conflict.ID), "Keep remote").Disabled(!remote).Clicked() {
			a.resolveConflict(conflict.ID, ksync.KeepRemote)
		}
		if ui.Button(c.Key("keep-both-"+conflict.ID), "Keep both").Disabled(!both).Clicked() {
			a.resolveConflict(conflict.ID, ksync.KeepBoth)
		}
	})
	if note != "" {
		helperText(c, t, note)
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
