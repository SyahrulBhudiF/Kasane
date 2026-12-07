package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func (a *app) folderCard(c *ui.Context) {
	if a.status != statusConnected {
		emptySection(c, "Synced Folders", "No folders are being watched.")
		return
	}
	if a.synced.path != "" {
		ui.Row(c).FillWidth().Radius(15).Padding(18).Gap(14).Background(successBg).Children(func() {
			ui.Row(c).Width(38).Height(38).Radius(19).Center().Background(ui.Hex("#ffffff88")).Children(func() {
				ui.Text(c, "✓").FontSize(21).Bold().TextColor(successInk)
			})
			ui.Column(c).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "Synced folder").FontSize(19).Bold().TextColor(ink)
				ui.Text(c, a.synced.path).FontSize(14).TextColor(muted).Wrap()
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "Review again").Disabled(a.folder.busy()).Clicked() {
						a.reviewSavedFolder()
					}
					if ui.Button(c, "Change folder").Disabled(a.folder.busy()).Clicked() {
						a.chooseLocalFolder()
					}
				})
			})
		})
		return
	}
	card(c, warningBg, warningInk, "", "Sync a folder", "Choose a local folder and review the new files before transferring them.", func() {
		if ui.PrimaryButton(c, "Choose local folder").Disabled(a.folder.busy()).Clicked() {
			a.chooseLocalFolder()
		}
	})
}

func (a *app) reviewSavedFolder() {
	if a.status != statusConnected || a.folder.busy() {
		return
	}
	a.folder = folderSetup{open: true, path: a.synced.path, include: a.synced.include, exclude: a.synced.exclude}
	a.previewFolder()
}

func (a *app) folderSetupModal(c *ui.Context) {
	s := &a.folder
	ui.Column(c).Width(512).Gap(12).Children(func() {
		ui.Text(c, "First sync preview").FontSize(24).Bold().TextColor(ink)
		ui.Scroll(c).FillWidth().MaxHeight(373).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Text(c, "Google Drive: "+a.cfg.RootName).FontSize(14).Bold().TextColor(ink).Wrap()
				if s.path != "" {
					ui.Text(c, "On this device: "+s.path).FontSize(14).TextColor(muted).Wrap()
					ui.Text(c, "Optional filters: one relative glob per line. Leave Include blank for all files. Ignore wins.").FontSize(13).TextColor(muted).Wrap()
					include, exclude := s.include, s.exclude
					ui.Row(c).FillWidth().Gap(10).Children(func() {
						ui.Column(c).Grow(1).Gap(4).Children(func() {
							ui.Text(c, "Include").FontSize(13).Bold().TextColor(ink)
							ui.TextArea(c, &s.include).Label("Include patterns").Height(96).FillWidth().Disabled(s.busy())
						})
						ui.Column(c).Grow(1).Gap(4).Children(func() {
							ui.Text(c, "Ignore").FontSize(13).Bold().TextColor(ink)
							ui.TextArea(c, &s.exclude).Label("Ignore patterns").Height(96).FillWidth().Disabled(s.busy())
						})
					})
					if s.include != include || s.exclude != exclude {
						s.plan, s.err = nil, ""
					}
				}
				if s.err != "" {
					ui.Text(c, s.err).FontSize(14).TextColor(dangerInk).Wrap()
				}
				if s.cancel != nil {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Width(18).Height(18)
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
										s.total-len(s.progress.Items), s.total, s.progress.Retryable, s.progress.Blocked)
								}
							}
							if s.progress.Paused {
								label = "Paused · " + label
							}
						}
						ui.Text(c, label).FontSize(14).TextColor(muted).Wrap()
					})
				}
				if s.plan != nil {
					a.showFolderPreview(c, *s.plan)
				}
			})
		})
		note := "Preview only reads listings. Transferring creates new files; it won’t replace or delete anything."
		cancelLabel := "Cancel"
		if s.applying {
			note = "Stopping won’t undo transfers that already finished."
			cancelLabel = "Stop"
		}
		if s.resolving {
			note = "Kasane rechecks both copies before writing. Your original is saved as a conflict copy."
		}
		ui.Text(c, note).FontSize(13).TextColor(muted).Wrap()
		ui.Row(c).Gap(8).Children(func() {
			blocked := a.status != statusConnected || s.busy()
			switch {
			case s.applying:
				label := "Transfer new files"
				if s.resolving {
					label = "Resolving…"
				}
				ui.PrimaryButton(c, label).Disabled(true)
			case s.plan != nil && !s.plan.Blocked && len(s.plan.Actions) != 0:
				if ui.PrimaryButton(c, "Transfer new files").Disabled(blocked).Clicked() {
					a.transferFolder()
				}
			default:
				if ui.PrimaryButton(c, "Preview sync").Disabled(blocked || s.path == "").Clicked() {
					a.previewFolder()
				}
			}
			if ui.Button(c, "Change folder").Disabled(blocked).Clicked() {
				a.chooseLocalFolder()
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

func (a *app) showFolderPreview(c *ui.Context, preview ksync.NewFilePreview) {
	plan := preview.Plan
	if plan.Blocked {
		ui.Text(c, "Preview incomplete: "+plan.BlockReason+". Check folder access and try again.").FontSize(14).TextColor(dangerInk).Wrap()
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
	ui.Text(c, fmt.Sprintf("Uploads: %d   Downloads: %d   Conflicts: %d   Skipped: %d", uploads, downloads, len(plan.Conflicts), skipped)).FontSize(14).Bold().TextColor(ink).Wrap()
	if uploads+downloads+len(plan.Conflicts)+skipped == 0 {
		ui.Text(c, "No new files to transfer.").FontSize(14).TextColor(muted)
		return
	}
	// Bound the rendered rows; counts above always describe the full plan.
	shown := 0
	row := func(label, path string, color ui.Color) {
		if shown < 30 {
			ui.Text(c, label+" · "+path).FontSize(13).TextColor(color).Wrap()
		}
		shown++
	}
	for i, conflict := range plan.Conflicts {
		row("Conflict", conflict.Path, dangerInk)
		if i < 5 && !a.folder.applying {
			a.conflictChoices(c, conflict, preview.Capabilities)
		}
	}
	if len(plan.Conflicts) > 5 {
		ui.Text(c, fmt.Sprintf("Showing choices for 5 of %d conflicts.", len(plan.Conflicts))).FontSize(13).TextColor(muted)
	}
	for _, action := range plan.Actions {
		label := "Download"
		if action.Kind == ksync.ActionUpload {
			label = "Upload"
		}
		row(label, action.Path, ink)
	}
	for _, skip := range plan.Skipped {
		switch skip.Reason {
		case ksync.SkipExcluded:
			row("Excluded", skip.Path, muted)
		case ksync.SkipUnsupported:
			row("Skipped", skip.Path+" — "+skip.Detail, muted)
		}
	}
	if shown > 30 {
		ui.Text(c, fmt.Sprintf("Showing 30 of %d results.", shown)).FontSize(13).TextColor(muted)
	}
}

// conflictChoices offers only effects that cannot lose an unverified copy.
// Remote replacement and deletion need provider-enforced preconditions; local
// replacement always keeps the previous local bytes under a conflict name.
func (a *app) conflictChoices(c *ui.Context, conflict ksync.Conflict, caps storage.Capabilities) {
	local, remote, both, note := resolutionOptions(conflict, caps)
	ui.Row(c).Gap(6).Children(func() {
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
		ui.Text(c, note).FontSize(12).TextColor(muted).Wrap()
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
