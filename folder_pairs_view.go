package main

import (
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func directionPicker(c *ui.Context, t palette, direction *ksync.Direction, disabled bool) bool {
	labels := []string{"Both ways", "Computer to Google Drive", "Google Drive to computer"}
	directions := []ksync.Direction{ksync.TwoWay, ksync.UploadOnly, ksync.DownloadOnly}
	selected := labels[0]
	for i, value := range directions {
		if value == *direction {
			selected = labels[i]
		}
	}
	helperText(c, t, "Sync direction")
	ui.Select(c, &selected, labels).Label("Sync direction").FillWidth().Disabled(disabled)
	for i, label := range labels {
		if selected == label && directions[i] != *direction {
			*direction = directions[i]
			return true
		}
	}
	return false
}

func (a *app) addFolderButton(c *ui.Context) {
	_, supported := a.connector.(driveFolderConnector)
	if ui.PrimaryButton(c, "Add another folder").AlignSelf(ui.Start).
		Disabled(!supported || a.addPair.busy || a.addPair.open || a.folder.busy() || a.folder.open).Clicked() {
		a.pickExtraFolder()
	}
}

func (a *app) addPairModal(c *ui.Context, t palette) {
	d := &a.addPair
	ui.Column(c).Width(480).Gap(t.gapM).Children(func() {
		modalHeader(c, t, "Add a synced folder", "Choose where files from "+folderDisplayName(d.path)+" go in Google Drive.")
		if d.err != "" {
			errorBanner(c, t, d.err)
		}
		if d.path != "" {
			if d.busy {
				progressRow(c, t, "Working with Google Drive…")
			}
			var folders []storage.Root
			for _, folder := range d.folders {
				if !a.remoteAlreadyPaired(folder.ID) {
					folders = append(folders, folder)
				}
			}
			directionPicker(c, t, &d.direction, d.busy)
			driveFolderChoices(c, t, folders, d.busy, a.savePair)
			ui.Text(c, "Create a new folder").FontSize(t.small).Bold().TextColor(t.ink)
			ui.TextInput(c, &d.name).Label("New folder name").FillWidth().Disabled(d.busy)
		}
		actionRow(c, t, func() {
			if d.path != "" {
				name := strings.TrimSpace(d.name)
				if ui.PrimaryButton(c, "Create folder and sync").Disabled(d.busy || d.uncertain || !storage.ValidName(name)).Clicked() {
					a.createPairFolder(name)
				}
			}
			if ui.Button(c, "Cancel").Disabled(d.busy).Clicked() {
				a.addPair = pairDraft{}
			}
		})
	})
}

func (a *app) extraPairCard(c *ui.Context, t palette, pair *folderPair, settings bool) {
	connected := a.pairConnected(pair)
	tone, status := toneNeutral, "Checking files…"
	switch {
	case !connected:
		tone, status = toneWarning, "Drive not connected"
	case a.paused:
		tone, status = toneWarning, "Paused"
	case pair.auto.phase == autoSyncUpToDate:
		tone, status = toneSuccess, "Up to date"
	case pair.auto.phase == autoSyncAttention:
		tone, status = toneDanger, "Needs attention"
	case pair.auto.phase == autoSyncOffline:
		tone, status = toneWarning, "Waiting to sync"
	case !pair.auto.running:
		status = "Idle"
	}
	listCard(c, t, func() {
		listRow(c, t, func() {
			ui.Row(c).FillWidth().Gap(t.gapS).AlignItems(ui.Center).Children(func() {
				drawIcon(c, folderIcon)
				ui.Text(c, folderDisplayName(pair.root.Path)).Grow(1).FontSize(t.sectionSize).Bold().TextColor(t.ink).Wrap()
				statusPill(c, t, tone, status)
			})
			helperText(c, t, "Google Drive / "+pair.root.RemoteName)
			if connected && !a.paused && tone != toneSuccess && pair.auto.detail != "" {
				helperText(c, t, pair.auto.detail)
			}
			actionRow(c, t, func() {
				if ui.Button(c, "Open folder").Clicked() {
					go a.openLocalFolder(pair.root.Path)
				}
				if connected && ui.Button(c, "Open in Drive").Clicked() {
					c.OpenURL("https://drive.google.com/drive/folders/" + url.PathEscape(pair.root.RemoteID))
				}
				if ui.Button(c, "History").Clicked() {
					a.showPairHistory(pair)
				}
				if connected && ui.Button(c, "Review changes").Disabled(a.folder.busy() || a.folder.open).Clicked() {
					a.reviewExtraPair(pair)
				}
			})
			if settings && connected && !a.manualPreview {
				direction := pair.root.Direction
				if directionPicker(c, t, &direction, a.folder.busy() || a.folder.open) {
					a.changeDirection(direction, pair)
				}
			}
		})
	})
}

func (a *app) showPairHistory(pair *folderPair) {
	if a.hist.busy || a.hist.diffBusy || a.hist.restoreBusy || a.hist.restoreOpen {
		return
	}
	if a.historyPair != pair {
		a.historyPair, a.hist = pair, historyView{}
	}
	a.screen = screenHistory
	a.loadHistory()
}
