package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func directionPicker(t palette, direction *ui.Signal[ksync.Direction], disabled bool, onChange func(ksync.Direction)) {
	labels := []string{"Both ways", "Computer to Google Drive", "Google Drive to computer"}
	directions := []ksync.Direction{ksync.TwoWay, ksync.UploadOnly, ksync.DownloadOnly}
	selected := labels[0]
	for i, value := range directions {
		if value == direction.Peek() {
			selected = labels[i]
		}
	}
	choice := ui.NewSignal(selected)
	helperText(t, "Sync direction")
	ui.Select(choice, labels).Label("Sync direction").Style(s.Width(s.Fill)).Disabled(disabled)
	ui.Watch(choice.Get, func(label, prev string) {
		if label == prev {
			return
		}
		for i, candidate := range labels {
			if candidate == label {
				direction.Set(directions[i])
				onChange(directions[i])
				return
			}
		}
	})
}

func (a *app) addFolderButton() {
	a.addFolderButtonFor(a.preferredExtraAccountID())
}

func (a *app) addFolderButtonFor(accountID string) {
	_, supported := a.connector.(driveFolderConnector)
	acct := a.accountByID(accountID)
	ready := supported && acct != nil && a.accountStatus(acct) == statusConnected
	ui.PrimaryButton("Add another folder").Style(s.NoShrink(true), s.AlignSelf(s.Start)).
		Disabled(!ready || a.addPair.busy || a.addPair.open || a.folder.busy() || a.folder.open).OnClick(func() {
		a.pickExtraFolderFor(accountID)
	})
}

func (a *app) addPairKey() string {
	d := &a.addPair
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%s|%v|%t|%t|%t|%s;", d.path, d.name, d.accountID, d.direction, d.busy, d.open, d.uncertain, d.err)
	for _, acct := range a.connectedAccounts() {
		fmt.Fprintf(&b, "a:%s:%s:%d;", acct.cfg.ID, a.accountLabel(acct.cfg.ID), a.accountStatus(acct))
	}
	for _, folder := range d.folders {
		fmt.Fprintf(&b, "f:%s:%s:%t;", folder.ID, folder.Name, a.remoteAlreadyPairedForAccount(d.accountID, folder.ID))
	}
	return b.String()
}

func (a *app) addPairModal(t palette) {
	d := &a.addPair
	// TODO(mygo 1.0): .Gap(t.gapM) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(480), s.Gap(t.gapM)).Children(func() {
		modalHeader(t, "Add a synced folder", "Choose where files from "+folderDisplayName(d.path)+" go in Google Drive.")
		if d.err != "" {
			errorBanner(t, d.err)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.path != "" {
			if connected := a.connectedAccounts(); len(connected) > 1 {
				labels := make([]string, len(connected))
				selected := ""
				for i, acct := range connected {
					label := a.accountLabel(acct.cfg.ID)
					labels[i] = label
					if acct.cfg.ID == d.accountID {
						selected = label
					}
				}
				if selected == "" {
					selected = labels[0]
				}
				choice := ui.NewSignal(selected)
				helperText(t, "Google Drive account")
				ui.Select(choice, labels).Label("Google Drive account").Style(s.Width(s.Fill)).Disabled(d.busy)
				ui.Watch(choice.Get, func(label, prev string) {
					if label == prev {
						return
					}
					for i, candidate := range labels {
						if candidate == label {
							a.switchPairAccount(connected[i].cfg.ID)
							return
						}
					}
				})
			}
			if d.busy {
				progressRow(t, "Working with Google Drive…")
			}
			var folders []storage.Root
			for _, folder := range d.folders {
				if !a.remoteAlreadyPairedForAccount(d.accountID, folder.ID) {
					folders = append(folders, folder)
				}
			}
			direction := ui.NewSignal(d.direction)
			directionPicker(t, direction, d.busy, func(value ksync.Direction) {
				d.direction = value
			})
			driveFolderChoices(t, folders, d.busy, a.savePair)
			ui.Text("Create a new folder").Style(s.FontSize(t.small), s.FontWeight(s.Bold), s.TextColor(t.ink))
			ui.TextInput(a.ui.addPairName).Label("New folder name").Style(s.Width(s.Fill)).Disabled(d.busy)
		}
		actionRow(t, func() {
			if d.path != "" {
				ui.PrimaryButton("Create folder and sync").Disabled(func() bool {
					return d.busy || d.uncertain || !storage.ValidName(strings.TrimSpace(a.ui.addPairName.Get()))
				}).OnClick(func() {
					a.createPairFolder(strings.TrimSpace(a.ui.addPairName.Get()))
				})
			}
			ui.Button("Cancel").Disabled(d.busy).OnClick(func() {
				a.addPair = pairDraft{}
				a.ui.addPairName.Set("")
				a.ui.addPairOpen.Set(false)
			})
		})
	})
}

func (a *app) extraPairStatus(pair *folderPair) (statusTone, string) {
	connected := a.pairConnected(pair)
	tone, status := toneNeutral, "Checking files…"
	switch {
	case !connected:
		if acct := a.accountByID(pair.root.AccountID); acct != nil && a.accountStatus(acct) == statusReconnect {
			tone, status = toneWarning, "Reconnect needed"
		} else {
			tone, status = toneWarning, "Drive not connected"
		}
	case a.paused:
		tone, status = toneWarning, "Paused"
	case pair.root.Disabled:
		tone, status = toneNeutral, "Sync off"
	case pair.auto.phase == autoSyncUpToDate:
		tone, status = toneSuccess, "Up to date"
	case pair.auto.phase == autoSyncDifferentCopies:
		tone, status = toneWarning, "Different copies found"
	case pair.auto.phase == autoSyncUnchangedFiles:
		status = "Some files weren’t copied"
	case pair.auto.phase == autoSyncStorageFull:
		tone, status = toneWarning, driveQuotaTitle
	case pair.auto.phase == autoSyncAttention:
		tone, status = toneWarning, "Couldn’t finish syncing"
	case pair.auto.phase == autoSyncOffline:
		tone, status = toneWarning, "Waiting to sync"
	case pair.auto.phase == autoSyncSyncing:
		if pair.auto.progress.Phase == ksync.ProgressTransferring {
			tone, status = toneNeutral, "Transferring"
		} else {
			tone, status = toneNeutral, "Checking for changes"
		}
	case !pair.auto.running:
		status = "Idle"
	}
	return tone, status
}

func (a *app) extraPairCard(t palette, pair *folderPair) {
	tone, status := a.extraPairStatus(pair)
	listCard(t, func() {
		listRow(t, func() {
			// TODO(mygo 1.0): .Gap(t.gapS) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
				drawIcon(folderIcon, t.dark)
				// TODO(mygo 1.0): .FontSize(t.sectionSize) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(folderDisplayName(pair.root.Path)).Style(s.Grow(1), s.FontSize(t.sectionSize), s.FontWeight(s.Bold), s.TextColor(t.ink))
				statusPill(t, tone, status)
			})
			helperText(t, a.folderAccountDetail(pair.root.AccountID, "", pair.root.RemoteName))
			if a.pairConnected(pair) && !a.paused && tone != toneSuccess && pair.auto.detail != "" &&
				!(pair.auto.phase == autoSyncSyncing && pair.auto.progress.Phase != ksync.ProgressTransferring) {
				helperText(t, pair.auto.detail)
			}
			if pair.auto.phase == autoSyncSyncing && pair.auto.progress.Phase == ksync.ProgressTransferring {
				ui.ProgressBar(syncFraction(pair.auto.progress)).Style(s.Width(s.Fill)).Label("Sync progress")
			}
			actionRow(t, func() {
				ui.Button("Open folder").OnClick(func() {
					a.browseFolder(pair.root.Path, pair)
				})
				if status == driveQuotaTitle {
					manageDriveStorageButton()
				}
				if status == "Some files weren’t copied" || status == "Different copies found" {
					ui.Button(reviewFilesLabel(status)).Disabled(!a.canReviewChanges(pair)).OnClick(func() {
						a.reviewExtraPair(pair)
					})
				}
			})
		})
	})
}

func (a *app) showPairHistory(pair *folderPair) {
	if a.hist.busy || a.hist.diffBusy || a.hist.restoreBusy || a.hist.restoreOpen {
		return
	}
	if a.historyPair != pair {
		a.historyPair, a.hist = pair, historyView{scroll: a.hist.scroll, scrollTop: true}
	}
	a.screen = screenHistory
	a.loadHistory()
}
