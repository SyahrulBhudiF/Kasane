package sync

import (
	"path"
	"reflect"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func localFile(path, hash string, size int64) LocalEntry {
	return LocalEntry{
		Path:    path,
		Kind:    EntryFile,
		Size:    size,
		ModTime: time.Unix(100, 0),
		FileID:  "local-" + path,
		Hash:    hash,
	}
}

func remoteFile(rel, id, revision, hash string, size int64) RemoteEntry {
	return RemoteEntry{
		Path:     rel,
		ID:       storage.ObjectID(id),
		Parent:   "root",
		Name:     path.Base(rel),
		Kind:     EntryFile,
		Revision: storage.Revision(revision),
		Size:     size,
		ModTime:  time.Unix(100, 0),
		Hash:     hash,
	}
}

func baseFor(local LocalEntry, remote RemoteEntry) BaselineEntry {
	return BaselineEntry{Path: local.Path, Local: localVersion(local), Remote: remoteVersion(remote)}
}

func completeLocal(entries ...LocalEntry) LocalState {
	return LocalState{State: StateComplete, Entries: entries}
}

func completeRemote(entries ...RemoteEntry) RemoteState {
	return RemoteState{State: StateComplete, RootID: "root", Entries: entries}
}

func requireAction(t *testing.T, plan Plan, kind ActionKind, path string) Action {
	t.Helper()
	for _, action := range plan.Actions {
		if action.Kind == kind && action.Path == path {
			return action
		}
	}
	t.Fatalf("missing action kind=%d path=%q; plan=%+v", kind, path, plan)
	return Action{}
}

func requireConflict(t *testing.T, plan Plan, kind ConflictKind, path string) Conflict {
	t.Helper()
	for _, conflict := range plan.Conflicts {
		if conflict.Kind == kind && conflict.Path == path {
			return conflict
		}
	}
	t.Fatalf("missing conflict kind=%d path=%q; plan=%+v", kind, path, plan)
	return Conflict{}
}

func requireSkip(t *testing.T, plan Plan, reason SkipReason, path string) {
	t.Helper()
	for _, skip := range plan.Skipped {
		if skip.Reason == reason && skip.Path == path {
			return
		}
	}
	t.Fatalf("missing skip reason=%d path=%q; plan=%+v", reason, path, plan)
}

func requireNoActions(t *testing.T, plan Plan) {
	t.Helper()
	if len(plan.Actions) != 0 {
		t.Fatalf("actions = %+v, want none", plan.Actions)
	}
}

func TestBuildPlanRejectsUnsafeRemotePaths(t *testing.T) {
	for _, rel := range []string{"../outside", "/absolute", `nested\alias`, "folder//file", "report:stream", "COM¹.txt", "file. ", ".kasane-download-fake"} {
		t.Run(rel, func(t *testing.T) {
			plan := BuildPlan(Input{
				Local: completeLocal(),
				Remote: completeRemote(remoteFile(rel, "r1", "rev1", "", 9),
					remoteFile("safe.txt", "r2", "rev1", "", 3)),
			})
			requireSkip(t, plan, SkipUnsupported, rel)
			if len(plan.Actions) != 1 {
				t.Fatalf("actions = %+v, want only safe.txt", plan.Actions)
			}
			requireAction(t, plan, ActionDownload, "safe.txt")
		})
	}
	// A provider name is one component, even if the caller already joined it
	// into what looks like a valid nested path.
	remote := remoteFile("folder/file", "r1", "rev1", "", 9)
	remote.Name = "folder/file"
	plan := BuildPlan(Input{Local: completeLocal(), Remote: completeRemote(remote)})
	requireNoActions(t, plan)
	requireSkip(t, plan, SkipUnsupported, remote.Path)
}

func TestBuildPlanRejectsAliasedAndAmbiguousSubtrees(t *testing.T) {
	input := Input{
		Local: completeLocal(localFile("Café/local.txt", "", 7), localFile("LOCAL.pdf", "", 12)),
		Remote: completeRemote(
			remoteFile("CAFE\u0301/remote.txt", "r1", "rev1", "", 9),
			RemoteEntry{Path: "dupe", ID: "first", Kind: EntryDir},
			RemoteEntry{Path: "dupe", ID: "second", Kind: EntryDir},
			remoteFile("dupe/one.txt", "r2", "rev1", "", 4),
			remoteFile("link/deeper/file.txt", "r3", "rev1", "", 8),
			remoteFile("safe.txt", "r4", "rev1", "", 3),
			remoteFile("local.pdf", "r5", "rev1", "", 5),
		),
	}
	input.Local.Problems = []Problem{{RelPath: "link", Kind: ProblemSymlink}}
	plan := BuildPlan(input)
	for _, rel := range []string{"Café/local.txt", "CAFE\u0301/remote.txt", "dupe/one.txt", "link/deeper/file.txt", "LOCAL.pdf", "local.pdf"} {
		requireSkip(t, plan, SkipUnsupported, rel)
	}
	requireConflict(t, plan, ConflictDuplicateRemote, "dupe")
	if len(plan.Actions) != 1 {
		t.Fatalf("actions = %+v, want only safe.txt", plan.Actions)
	}
	requireAction(t, plan, ActionDownload, "safe.txt")
}

func TestBuildPlanHistoricalSpellingDoesNotBlockCurrentPath(t *testing.T) {
	local := localFile("REPORT.txt", "", 4)
	remote := remoteFile("REPORT.txt", "original", "rev1", "", 4)
	plan := BuildPlan(Input{
		Local:    completeLocal(),
		Remote:   completeRemote(remoteFile("report.txt", "new", "rev2", "", 8)),
		Baseline: Baseline{"REPORT.txt": baseFor(local, remote)},
	})
	requireAction(t, plan, ActionDownload, "report.txt")
}

func TestBuildPlanFirstSync(t *testing.T) {
	t.Run("local only uploads", func(t *testing.T) {
		local := localFile("a.txt", "ha", 3)
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote()})
		action := requireAction(t, plan, ActionUpload, "a.txt")
		if !action.Create || action.Reason != ReasonLocalCreated || action.ExpectedLocal == nil {
			t.Errorf("action = %+v, want create upload with local precondition", action)
		}
	})

	t.Run("remote only downloads", func(t *testing.T) {
		remote := remoteFile("b.txt", "rb", "rev1", "hb", 3)
		plan := BuildPlan(Input{Local: completeLocal(), Remote: completeRemote(remote)})
		action := requireAction(t, plan, ActionDownload, "b.txt")
		if !action.Create || action.Reason != ReasonRemoteCreated || action.ExpectedLocal != nil {
			t.Errorf("action = %+v, want create download", action)
		}
		if action.Remote == nil || action.Remote.ID != remote.ID {
			t.Errorf("download remote = %+v, want %s", action.Remote, remote.ID)
		}
	})

	t.Run("equal content skips", func(t *testing.T) {
		local := localFile("c.txt", "hc", 10)
		local.ModTime = time.Unix(200, 0)
		remote := remoteFile("c.txt", "rc", "rev1", "hc", 20)
		remote.ModTime = time.Unix(300, 0)
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(remote)})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipEqualContent, "c.txt")
	})

	t.Run("both created differently conflicts", func(t *testing.T) {
		local := localFile("d.txt", "hd-local", 3)
		remote := remoteFile("d.txt", "rd", "rev1", "hd-remote", 3)
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(remote)})
		requireNoActions(t, plan)
		conflict := requireConflict(t, plan, ConflictBothCreated, "d.txt")
		if conflict.Local == nil || conflict.Remote == nil || conflict.Base != nil {
			t.Errorf("conflict = %+v, want both sides and no base", conflict)
		}
	})

	t.Run("directories are structural", func(t *testing.T) {
		local := LocalEntry{Path: "docs", Kind: EntryDir}
		remote := RemoteEntry{Path: "docs", ID: "rd", Kind: EntryDir, Revision: "rev1"}
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(remote)})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipUnchanged, "docs")
	})

	t.Run("type change conflicts", func(t *testing.T) {
		local := localFile("item", "hi", 1)
		remote := RemoteEntry{Path: "item", ID: "ri", Kind: EntryDir, Revision: "rev1"}
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(remote)})
		requireNoActions(t, plan)
		requireConflict(t, plan, ConflictTypeChange, "item")
	})

	t.Run("duplicate remote names conflict", func(t *testing.T) {
		remote1 := remoteFile("same.txt", "r1", "rev1", "h1", 1)
		remote2 := remoteFile("same.txt", "r2", "rev2", "h2", 2)
		plan := BuildPlan(Input{Local: completeLocal(), Remote: completeRemote(remote1, remote2)})
		requireNoActions(t, plan)
		conflict := requireConflict(t, plan, ConflictDuplicateRemote, "same.txt")
		if len(conflict.Remotes) != 2 {
			t.Errorf("duplicate candidates = %+v, want 2", conflict.Remotes)
		}
	})
}

func TestBuildPlanBaseline(t *testing.T) {
	baseLocal := localFile("doc.txt", "h1", 3)
	baseRemote := remoteFile("doc.txt", "r1", "rev1", "h1", 3)
	base := Baseline{"doc.txt": baseFor(baseLocal, baseRemote)}

	t.Run("unchanged needs no transfer", func(t *testing.T) {
		plan := BuildPlan(Input{Local: completeLocal(baseLocal), Remote: completeRemote(baseRemote), Baseline: base})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipUnchanged, "doc.txt")
	})

	t.Run("local change uploads with expected revision", func(t *testing.T) {
		local := localFile("doc.txt", "h2", 3)
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(baseRemote), Baseline: base})
		action := requireAction(t, plan, ActionUpload, "doc.txt")
		if action.Create || action.ExpectedRemote != baseRemote.Revision {
			t.Errorf("action = %+v, want update with expected %s", action, baseRemote.Revision)
		}
		if action.ExpectedLocal == nil || action.ExpectedLocal.Hash != "h2" {
			t.Errorf("expected local = %+v, want h2", action.ExpectedLocal)
		}
	})

	t.Run("remote change downloads with local precondition", func(t *testing.T) {
		remote := remoteFile("doc.txt", "r1", "rev2", "h2", 3)
		plan := BuildPlan(Input{Local: completeLocal(baseLocal), Remote: completeRemote(remote), Baseline: base})
		action := requireAction(t, plan, ActionDownload, "doc.txt")
		if action.Create || action.ExpectedLocal == nil || action.ExpectedLocal.Hash != "h1" {
			t.Errorf("action = %+v, want overwrite with local precondition h1", action)
		}
		if action.Remote == nil || action.Remote.Revision != "rev2" {
			t.Errorf("download remote = %+v, want rev2", action.Remote)
		}
	})

	t.Run("both changed to equal content skips", func(t *testing.T) {
		local := localFile("doc.txt", "h2", 3)
		remote := remoteFile("doc.txt", "r1", "rev2", "h2", 3)
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(remote), Baseline: base})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipEqualContent, "doc.txt")
	})

	t.Run("edit edit conflicts", func(t *testing.T) {
		local := localFile("doc.txt", "h2", 3)
		remote := remoteFile("doc.txt", "r1", "rev2", "h3", 3)
		plan := BuildPlan(Input{Local: completeLocal(local), Remote: completeRemote(remote), Baseline: base})
		requireNoActions(t, plan)
		conflict := requireConflict(t, plan, ConflictEditEdit, "doc.txt")
		if conflict.Base == nil || conflict.Local == nil || conflict.Remote == nil {
			t.Errorf("conflict = %+v, want local, remote, and base", conflict)
		}
	})

	t.Run("local deleted remote unchanged deletes remote", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedDeleted}}},
			Remote:   completeRemote(baseRemote),
			Baseline: base,
		})
		action := requireAction(t, plan, ActionDeleteRemote, "doc.txt")
		if action.ExpectedRemote != baseRemote.Revision {
			t.Errorf("expected remote = %q, want %q", action.ExpectedRemote, baseRemote.Revision)
		}
	})

	t.Run("local deleted remote changed conflicts", func(t *testing.T) {
		remote := remoteFile("doc.txt", "r1", "rev2", "h2", 3)
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedDeleted}}},
			Remote:   completeRemote(remote),
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireConflict(t, plan, ConflictLocalDeletedRemoteChanged, "doc.txt")
	})

	t.Run("remote deleted local unchanged deletes local", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    completeLocal(baseLocal),
			Remote:   RemoteState{State: StateComplete, Removals: []RemoteRemoval{{Path: "doc.txt", Reason: storage.RemovalDeleted}}},
			Baseline: base,
		})
		action := requireAction(t, plan, ActionDeleteLocal, "doc.txt")
		if action.ExpectedLocal == nil || action.ExpectedLocal.Hash != "h1" {
			t.Errorf("expected local = %+v, want h1", action.ExpectedLocal)
		}
	})

	t.Run("remote deleted local changed conflicts", func(t *testing.T) {
		local := localFile("doc.txt", "h2", 3)
		plan := BuildPlan(Input{
			Local:    completeLocal(local),
			Remote:   RemoteState{State: StateComplete, Removals: []RemoteRemoval{{Path: "doc.txt", Reason: storage.RemovalDeleted}}},
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireConflict(t, plan, ConflictLocalChangedRemoteDeleted, "doc.txt")
	})

	t.Run("both deleted skips", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedDeleted}}},
			Remote:   RemoteState{State: StateComplete, Removals: []RemoteRemoval{{Path: "doc.txt", Reason: storage.RemovalDeleted}}},
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipBothDeleted, "doc.txt")
	})

	t.Run("local absence without removal is unknown", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete},
			Remote:   completeRemote(baseRemote),
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipLocalUnknown, "doc.txt")
	})

	t.Run("both absent without local confirmation is unknown", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete},
			Remote:   RemoteState{State: StateComplete, Removals: []RemoteRemoval{{Path: "doc.txt", Reason: storage.RemovalDeleted}}},
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipLocalUnknown, "doc.txt")
	})

	t.Run("remote absence without removal is unknown", func(t *testing.T) {
		plan := BuildPlan(Input{Local: completeLocal(baseLocal), Remote: completeRemote(), Baseline: base})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipRemoteUnknown, "doc.txt")
	})

	t.Run("remote not visible keeps local", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    completeLocal(baseLocal),
			Remote:   RemoteState{State: StateComplete, Removals: []RemoteRemoval{{Path: "doc.txt", Reason: storage.RemovalUnshared}}},
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipRemoteNotVisible, "doc.txt")
	})

	t.Run("excluded local path never deletes remote", func(t *testing.T) {
		remote := remoteFile("doc.txt", "r1", "rev2", "h2", 3)
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedExcluded}}},
			Remote:   completeRemote(remote),
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipExcluded, "doc.txt")
	})

	t.Run("unavailable local path never deletes remote", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:    LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedUnavailable}}},
			Remote:   completeRemote(baseRemote),
			Baseline: base,
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipLocalUnavailable, "doc.txt")
	})
}

func TestBuildPlanIncomplete(t *testing.T) {
	local := localFile("a.txt", "ha", 1)
	remote := remoteFile("a.txt", "ra", "rev1", "ha", 1)
	cases := []struct {
		name  string
		local State
		rem   State
	}{
		{"local partial", StatePartial, StateComplete},
		{"remote partial", StateComplete, StatePartial},
		{"local unavailable", StateUnavailable, StateComplete},
		{"remote unavailable", StateComplete, StateUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := BuildPlan(Input{
				Local:  LocalState{State: tc.local, Entries: []LocalEntry{local}},
				Remote: RemoteState{State: tc.rem, Entries: []RemoteEntry{remote}},
			})
			if !plan.Blocked {
				t.Fatal("partial/unavailable observation must block the plan")
			}
			if plan.BlockReason == "" {
				t.Error("blocked plan has no reason")
			}
			requireNoActions(t, plan)
		})
	}
}

func TestBuildPlanProblems(t *testing.T) {
	t.Run("local unsupported path", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local:  LocalState{State: StateComplete, Problems: []Problem{{RelPath: "link", Kind: ProblemSymlink}}},
			Remote: completeRemote(),
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipUnsupported, "link")
	})
	t.Run("remote unsupported path", func(t *testing.T) {
		local := localFile("doc", "hd", 1)
		plan := BuildPlan(Input{
			Local:  completeLocal(local),
			Remote: RemoteState{State: StateComplete, Problems: []RemoteProblem{{Path: "doc", Detail: "native document"}}},
		})
		requireNoActions(t, plan)
		requireSkip(t, plan, SkipUnsupported, "doc")
	})
}

func TestBuildPlanDeterministic(t *testing.T) {
	baseLocal := localFile("keep.txt", "hk1", 1)
	baseRemote := remoteFile("keep.txt", "rk", "revk1", "hk1", 1)
	baseLocal2 := localFile("gone.txt", "hg1", 1)
	baseRemote2 := remoteFile("gone.txt", "rg", "revg1", "hg1", 1)
	input := Input{
		Local: LocalState{
			State: StateComplete,
			Entries: []LocalEntry{
				localFile("a.txt", "ha", 1),
				localFile("b.txt", "hb", 1),
				localFile("keep.txt", "hk2", 1),
			},
			Removals: []LocalRemoval{{Path: "gone.txt", Reason: RemovedDeleted}},
			Problems: []Problem{{RelPath: "link", Kind: ProblemSymlink}},
		},
		Remote: RemoteState{
			State:  StateComplete,
			RootID: "root",
			Entries: []RemoteEntry{
				remoteFile("c.txt", "rc", "revc", "hc", 1),
				remoteFile("d.txt", "rd1", "revd1", "hd1", 1),
				remoteFile("d.txt", "rd2", "revd2", "hd2", 1),
				remoteFile("keep.txt", "rk", "revk2", "hk3", 1),
				remoteFile("gone.txt", "rg", "revg1", "hg1", 1),
			},
		},
		Baseline: Baseline{
			"keep.txt": baseFor(baseLocal, baseRemote),
			"gone.txt": baseFor(baseLocal2, baseRemote2),
		},
	}
	first := BuildPlan(input)
	if len(first.Actions) == 0 || len(first.Conflicts) == 0 || len(first.Skipped) == 0 {
		t.Fatalf("expected actions, conflicts, and skips; got %+v", first)
	}
	reverseEntries(input.Local.Entries)
	reverseEntries(input.Remote.Entries)
	reverseRemovals(input.Local.Removals)
	reverseProblems(input.Local.Problems)
	reverseRemoteProblems(input.Remote.Problems)
	second := BuildPlan(input)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("plans differ by input order:\nfirst  %+v\nsecond %+v", first, second)
	}
}

func TestBuildPlanEqualContentWithMetadataDifferences(t *testing.T) {
	baseLocal := localFile("doc.txt", "h1", 3)
	baseRemote := remoteFile("doc.txt", "r1", "rev1", "h1", 3)
	local := localFile("doc.txt", "h2", 10)
	local.ModTime = time.Unix(200, 0)
	remote := remoteFile("doc.txt", "r1", "rev2", "h2", 20)
	remote.ModTime = time.Unix(300, 0)
	plan := BuildPlan(Input{
		Local:    completeLocal(local),
		Remote:   completeRemote(remote),
		Baseline: Baseline{"doc.txt": baseFor(baseLocal, baseRemote)},
	})
	requireNoActions(t, plan)
	requireSkip(t, plan, SkipEqualContent, "doc.txt")
}

func TestBuildPlanRenameDeleteRace(t *testing.T) {
	oldLocal := localFile("old.txt", "h1", 1)
	oldRemote := remoteFile("old.txt", "r1", "rev1", "h1", 1)
	base := Baseline{"old.txt": baseFor(oldLocal, oldRemote)}

	t.Run("local rename deletes old remote and uploads new", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local: LocalState{
				State:    StateComplete,
				Entries:  []LocalEntry{localFile("new.txt", "h1", 1)},
				Removals: []LocalRemoval{{Path: "old.txt", Reason: RemovedDeleted}},
			},
			Remote:   completeRemote(oldRemote),
			Baseline: base,
		})
		requireAction(t, plan, ActionDeleteRemote, "old.txt")
		requireAction(t, plan, ActionUpload, "new.txt")
		if len(plan.Conflicts) != 0 {
			t.Errorf("unexpected conflicts: %+v", plan.Conflicts)
		}
	})

	t.Run("remote rename deletes old local and downloads new", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local: completeLocal(oldLocal),
			Remote: RemoteState{
				State:    StateComplete,
				Entries:  []RemoteEntry{remoteFile("new.txt", "r2", "rev2", "h1", 1)},
				Removals: []RemoteRemoval{{Path: "old.txt", Reason: storage.RemovalDeleted}},
			},
			Baseline: base,
		})
		requireAction(t, plan, ActionDeleteLocal, "old.txt")
		requireAction(t, plan, ActionDownload, "new.txt")
		if len(plan.Conflicts) != 0 {
			t.Errorf("unexpected conflicts: %+v", plan.Conflicts)
		}
	})

	t.Run("rename rename preserves both new paths", func(t *testing.T) {
		plan := BuildPlan(Input{
			Local: LocalState{
				State:    StateComplete,
				Entries:  []LocalEntry{localFile("a.txt", "h1", 1)},
				Removals: []LocalRemoval{{Path: "old.txt", Reason: RemovedDeleted}},
			},
			Remote: RemoteState{
				State:    StateComplete,
				RootID:   "root",
				Entries:  []RemoteEntry{remoteFile("b.txt", "r2", "rev2", "h1", 1)},
				Removals: []RemoteRemoval{{Path: "old.txt", Reason: storage.RemovalDeleted}},
			},
			Baseline: base,
		})
		requireAction(t, plan, ActionUpload, "a.txt")
		requireAction(t, plan, ActionDownload, "b.txt")
		requireSkip(t, plan, SkipBothDeleted, "old.txt")
		if len(plan.Conflicts) != 0 {
			t.Errorf("unexpected conflicts: %+v", plan.Conflicts)
		}
	})
}

func TestBuildPlanConflictIDStable(t *testing.T) {
	baseLocal := localFile("doc.txt", "h1", 1)
	baseRemote := remoteFile("doc.txt", "r1", "rev1", "h1", 1)
	input := Input{
		Local:    completeLocal(localFile("doc.txt", "h2", 1)),
		Remote:   completeRemote(remoteFile("doc.txt", "r1", "rev2", "h3", 1)),
		Baseline: Baseline{"doc.txt": baseFor(baseLocal, baseRemote)},
	}
	first := BuildPlan(input)
	second := BuildPlan(input)
	c1 := requireConflict(t, first, ConflictEditEdit, "doc.txt")
	c2 := requireConflict(t, second, ConflictEditEdit, "doc.txt")
	if c1.ID == "" || c1.ID != c2.ID {
		t.Errorf("conflict IDs = %q and %q, want stable non-empty", c1.ID, c2.ID)
	}
	input.Remote.Entries[0].Revision = "rev3"
	input.Remote.Entries[0].Hash = "h4"
	third := BuildPlan(input)
	c3 := requireConflict(t, third, ConflictEditEdit, "doc.txt")
	if c3.ID == c1.ID {
		t.Error("conflict ID did not change when remote facts changed")
	}
}

func reverseEntries[T any](items []T) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}

func reverseRemovals(items []LocalRemoval) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}

func reverseProblems(items []Problem) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}

func reverseRemoteProblems(items []RemoteProblem) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}
