package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func BenchmarkSortFolderEntries(b *testing.B) {
	entries := make([]folderEntry, 10000)
	for i := range entries {
		name := fmt.Sprintf("File-%05d.txt", i)
		entries[i] = folderEntry{name: name, sortKey: strings.ToLower(name), dir: i%10 == 0}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		work := append([]folderEntry(nil), entries...)
		sortFolderEntries(work)
	}
}

func BenchmarkFolderFrame(b *testing.B) {
	root := b.TempDir()
	a := testApp(b, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.status = statusConnected
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.screen = screenFolders
	a.browser = folderBrowser{root: root, rel: "."}
	for i := 0; i < folderPageSize; i++ {
		a.browser.entries = append(a.browser.entries, folderEntry{name: fmt.Sprintf("photo-%02d.jpg", i)})
	}
	view := ui.NewTester(a.view, 1000, 650)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view.Frame()
	}
}

func BenchmarkOverviewFrame(b *testing.B) {
	root := b.TempDir()
	a := testApp(b, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.status = statusConnected
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.screen = screenOverview
	for i := 0; i < 5; i++ {
		a.activities = append(a.activities, activity{text: fmt.Sprintf("Uploaded photo-%02d.jpg", i)})
	}
	view := ui.NewTester(a.view, 1000, 650)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view.Frame()
	}
}

func BenchmarkSettingsFrame(b *testing.B) {
	root := b.TempDir()
	a := testApp(b, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.status = statusConnected
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.screen = screenSettings
	view := ui.NewTester(a.view, 1000, 650)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view.Frame()
	}
}

func BenchmarkBuildPlan(b *testing.B) {
	local := make([]ksync.LocalEntry, 10000)
	remote := make([]ksync.RemoteEntry, 10000)
	for i := range local {
		path := fmt.Sprintf("folder-%03d/file-%05d.txt", i%100, i)
		local[i] = ksync.LocalEntry{Path: path, Kind: ksync.EntryFile, Size: int64(i)}
		remote[i] = ksync.RemoteEntry{
			Path: path, ID: storage.ObjectID(fmt.Sprintf("id-%d", i)),
			Parent: "root", Name: filepath.Base(path), Kind: ksync.EntryFile,
			Revision: storage.Revision(fmt.Sprintf("rev-%d", i)), Size: int64(i),
		}
	}
	input := ksync.Input{
		Local:  ksync.LocalState{State: ksync.StateComplete, Entries: local},
		Remote: ksync.RemoteState{State: ksync.StateComplete, RootID: "root", Entries: remote},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ksync.BuildPlan(input)
	}
}
