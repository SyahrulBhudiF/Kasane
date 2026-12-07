package sync

import (
	"errors"
	"strings"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

var fullResolutionCapabilities = storage.Capabilities{ConditionalUpdate: true, ConditionalDelete: true}

func editEditInput(t *testing.T) (Input, Conflict) {
	baseLocal := localFile("doc.txt", "h1", 3)
	baseRemote := remoteFile("doc.txt", "r1", "rev1", "h1", 3)
	input := Input{
		Local:        completeLocal(localFile("doc.txt", "h2", 3)),
		Remote:       completeRemote(remoteFile("doc.txt", "r1", "rev2", "h3", 3)),
		Baseline:     Baseline{"doc.txt": baseFor(baseLocal, baseRemote)},
		Capabilities: fullResolutionCapabilities,
	}
	plan := BuildPlan(input)
	return input, requireConflict(t, plan, ConflictEditEdit, "doc.txt")
}

func TestResolveKeepLocal(t *testing.T) {
	input, conflict := editEditInput(t)
	plan, err := Resolve(input, conflict, Resolution{Choice: KeepLocal})
	if err != nil {
		t.Fatal(err)
	}
	action := requireAction(t, plan, ActionUpload, "doc.txt")
	if action.Create || action.ExpectedRemote != "rev2" || action.Reason != ReasonResolutionKeepLocal {
		t.Errorf("action = %+v, want update with expected rev2", action)
	}
	if action.Remote == nil || action.Remote.ID != "r1" {
		t.Errorf("remote = %+v, want r1", action.Remote)
	}
}

func TestResolveKeepRemote(t *testing.T) {
	input, conflict := editEditInput(t)
	plan, err := Resolve(input, conflict, Resolution{Choice: KeepRemote})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 2 {
		t.Fatalf("actions = %+v, want local copy then download", plan.Actions)
	}
	copyAction, action := plan.Actions[0], plan.Actions[1]
	if copyAction.Kind != ActionCopyLocal || copyAction.Path == "doc.txt" || !strings.Contains(copyAction.Path, ".conflict-") {
		t.Errorf("first action = %+v, want a local conflict copy", copyAction)
	}
	if action.Kind != ActionDownload || action.Create || action.ExpectedLocal == nil || action.ExpectedLocal.Hash != "h2" {
		t.Errorf("action = %+v, want overwrite with local precondition h2", action)
	}
	if action.DependsOn != itemID(copyAction) {
		t.Errorf("download dependency = %q, want %q", action.DependsOn, itemID(copyAction))
	}
	if action.Remote == nil || action.Remote.Revision != "rev2" {
		t.Errorf("remote = %+v, want rev2", action.Remote)
	}
}

func TestResolveKeepBoth(t *testing.T) {
	input, conflict := editEditInput(t)
	plan, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 2 {
		t.Fatalf("actions = %+v, want download then upload", plan.Actions)
	}
	copyAction, uploadAction := plan.Actions[0], plan.Actions[1]
	if copyAction.Kind != ActionDownload || !strings.Contains(copyAction.Path, ".conflict-") {
		t.Errorf("first action = %+v, want conflict-copy download", copyAction)
	}
	if copyAction.Create != true || copyAction.Remote == nil || copyAction.Remote.Revision != "rev2" {
		t.Errorf("copy action = %+v, want create from rev2", copyAction)
	}
	if uploadAction.Kind != ActionUpload || uploadAction.Path != "doc.txt" || uploadAction.ExpectedRemote != "rev2" {
		t.Errorf("second action = %+v, want upload to original expected rev2", uploadAction)
	}
	if copyAction.Reason != ReasonResolutionKeepBoth || uploadAction.Reason != ReasonResolutionKeepBoth {
		t.Errorf("reasons = %d/%d, want KeepBoth", copyAction.Reason, uploadAction.Reason)
	}
}

func TestResolveKeepBothConflictCopyCollision(t *testing.T) {
	input, conflict := editEditInput(t)
	occupied := conflictPath("doc.txt", "r1", localMap(input), remoteMap(input))
	input.Local.Entries = append(input.Local.Entries, localFile(occupied, "occupied", 1))

	plan, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	var copyAction *Action
	for i := range plan.Actions {
		if plan.Actions[i].Kind == ActionDownload {
			copyAction = &plan.Actions[i]
			break
		}
	}
	if copyAction == nil {
		t.Fatalf("missing conflict-copy download: %+v", plan.Actions)
	}
	if copyAction.Path == occupied {
		t.Fatalf("conflict copy reused occupied path %q", occupied)
	}
	if !strings.Contains(copyAction.Path, "-2") {
		t.Errorf("conflict copy = %q, want a deterministic -2 suffix", copyAction.Path)
	}
}

func TestResolveKeepBothDeterministic(t *testing.T) {
	input, conflict := editEditInput(t)
	first, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Actions) != len(second.Actions) {
		t.Fatalf("action counts differ: %d vs %d", len(first.Actions), len(second.Actions))
	}
	for i := range first.Actions {
		if first.Actions[i].Path != second.Actions[i].Path || first.Actions[i].Kind != second.Actions[i].Kind {
			t.Errorf("action %d differs: %+v vs %+v", i, first.Actions[i], second.Actions[i])
		}
	}
}

func TestResolveStaleConflict(t *testing.T) {
	t.Run("remote changed", func(t *testing.T) {
		input, conflict := editEditInput(t)
		input.Remote.Entries[0].Revision = "rev3"
		input.Remote.Entries[0].Hash = "h4"
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepLocal}); !errors.Is(err, ErrStaleConflict) {
			t.Fatalf("error = %v, want ErrStaleConflict", err)
		}
	})
	t.Run("local changed", func(t *testing.T) {
		input, conflict := editEditInput(t)
		input.Local.Entries[0].Hash = "h4"
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepRemote}); !errors.Is(err, ErrStaleConflict) {
			t.Fatalf("error = %v, want ErrStaleConflict", err)
		}
	})
	t.Run("case alias appeared", func(t *testing.T) {
		input, conflict := editEditInput(t)
		input.Remote.Entries = append(input.Remote.Entries, remoteFile("DOC.TXT", "other", "rev1", "h9", 3))
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepRemote}); !errors.Is(err, ErrStaleConflict) {
			t.Fatalf("error = %v, want ErrStaleConflict", err)
		}
	})
	t.Run("remote path reappeared", func(t *testing.T) {
		baseLocal := localFile("doc.txt", "h1", 1)
		baseRemote := remoteFile("doc.txt", "r1", "rev1", "h1", 1)
		input := Input{
			Local:    LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedDeleted}}},
			Remote:   completeRemote(remoteFile("doc.txt", "r1", "rev2", "h2", 1)),
			Baseline: Baseline{"doc.txt": baseFor(baseLocal, baseRemote)},
		}
		conflict := requireConflict(t, BuildPlan(input), ConflictLocalDeletedRemoteChanged, "doc.txt")
		input.Local.Entries = []LocalEntry{localFile("doc.txt", "h9", 1)}
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepRemote}); !errors.Is(err, ErrStaleConflict) {
			t.Fatalf("error = %v, want ErrStaleConflict", err)
		}
	})
	t.Run("baseline changed", func(t *testing.T) {
		input, conflict := editEditInput(t)
		base := input.Baseline["doc.txt"]
		base.Local.Hash = "h0-new"
		input.Baseline["doc.txt"] = base
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepLocal}); !errors.Is(err, ErrStaleConflict) {
			t.Fatalf("error = %v, want ErrStaleConflict", err)
		}
	})
}

func TestResolveIncompleteObservation(t *testing.T) {
	input, conflict := editEditInput(t)
	input.Local.State = StatePartial
	if _, err := Resolve(input, conflict, Resolution{Choice: KeepLocal}); !errors.Is(err, ErrObservationIncomplete) {
		t.Fatalf("error = %v, want ErrObservationIncomplete", err)
	}
}

func TestResolveInvalidChoice(t *testing.T) {
	input, conflict := editEditInput(t)
	if _, err := Resolve(input, conflict, Resolution{Choice: 99}); !errors.Is(err, ErrInvalidChoice) {
		t.Fatalf("error = %v, want ErrInvalidChoice", err)
	}
}

func TestResolveUnsupportedConflicts(t *testing.T) {
	t.Run("type change", func(t *testing.T) {
		input := Input{
			Local:  completeLocal(localFile("item", "h1", 1)),
			Remote: completeRemote(RemoteEntry{Path: "item", ID: "r1", Kind: EntryDir, Revision: "rev1"}),
		}
		conflict := requireConflict(t, BuildPlan(input), ConflictTypeChange, "item")
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepLocal}); !errors.Is(err, ErrUnsupportedConflict) {
			t.Fatalf("error = %v, want ErrUnsupportedConflict", err)
		}
	})
	t.Run("duplicate remote", func(t *testing.T) {
		input := Input{
			Local: completeLocal(),
			Remote: completeRemote(
				remoteFile("same", "r1", "rev1", "h1", 1),
				remoteFile("same", "r2", "rev2", "h2", 2),
			),
		}
		conflict := requireConflict(t, BuildPlan(input), ConflictDuplicateRemote, "same")
		if _, err := Resolve(input, conflict, Resolution{Choice: KeepRemote}); !errors.Is(err, ErrAmbiguousRemote) {
			t.Fatalf("error = %v, want ErrAmbiguousRemote", err)
		}
	})
}

func TestResolveEditDelete(t *testing.T) {
	baseLocal := localFile("doc.txt", "h1", 1)
	baseRemote := remoteFile("doc.txt", "r1", "rev1", "h1", 1)
	base := Baseline{"doc.txt": baseFor(baseLocal, baseRemote)}

	t.Run("local deleted remote changed", func(t *testing.T) {
		input := Input{
			Local:        LocalState{State: StateComplete, Removals: []LocalRemoval{{Path: "doc.txt", Reason: RemovedDeleted}}},
			Remote:       completeRemote(remoteFile("doc.txt", "r1", "rev2", "h2", 1)),
			Baseline:     base,
			Capabilities: fullResolutionCapabilities,
		}
		conflict := requireConflict(t, BuildPlan(input), ConflictLocalDeletedRemoteChanged, "doc.txt")

		keepLocal, err := Resolve(input, conflict, Resolution{Choice: KeepLocal})
		if err != nil {
			t.Fatal(err)
		}
		action := requireAction(t, keepLocal, ActionDeleteRemote, "doc.txt")
		if action.ExpectedRemote != "rev2" {
			t.Errorf("expected remote = %q, want rev2", action.ExpectedRemote)
		}

		keepRemote, err := Resolve(input, conflict, Resolution{Choice: KeepRemote})
		if err != nil {
			t.Fatal(err)
		}
		download := requireAction(t, keepRemote, ActionDownload, "doc.txt")
		if !download.Create || download.Remote == nil || download.Remote.Revision != "rev2" {
			t.Errorf("download = %+v, want create from rev2", download)
		}

		keepBoth, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
		if err != nil {
			t.Fatal(err)
		}
		if len(keepBoth.Actions) != 2 {
			t.Fatalf("actions = %+v, want download then delete", keepBoth.Actions)
		}
		if keepBoth.Actions[0].Kind != ActionDownload || !strings.Contains(keepBoth.Actions[0].Path, ".conflict-") {
			t.Errorf("first action = %+v, want conflict-copy download", keepBoth.Actions[0])
		}
		if keepBoth.Actions[1].Kind != ActionDeleteRemote || keepBoth.Actions[1].Path != "doc.txt" {
			t.Errorf("second action = %+v, want remote delete", keepBoth.Actions[1])
		}
	})

	t.Run("local changed remote deleted", func(t *testing.T) {
		input := Input{
			Local:        completeLocal(localFile("doc.txt", "h2", 1)),
			Remote:       RemoteState{State: StateComplete, RootID: "root", Removals: []RemoteRemoval{{Path: "doc.txt", Reason: storage.RemovalDeleted}}},
			Baseline:     base,
			Capabilities: fullResolutionCapabilities,
		}
		conflict := requireConflict(t, BuildPlan(input), ConflictLocalChangedRemoteDeleted, "doc.txt")

		keepLocal, err := Resolve(input, conflict, Resolution{Choice: KeepLocal})
		if err != nil {
			t.Fatal(err)
		}
		upload := requireAction(t, keepLocal, ActionUpload, "doc.txt")
		if !upload.Create || upload.Local == nil || upload.Local.Hash != "h2" {
			t.Errorf("upload = %+v, want create from h2", upload)
		}

		keepRemote, err := Resolve(input, conflict, Resolution{Choice: KeepRemote})
		if err != nil {
			t.Fatal(err)
		}
		remove := requireAction(t, keepRemote, ActionDeleteLocal, "doc.txt")
		if remove.ExpectedLocal == nil || remove.ExpectedLocal.Hash != "h2" {
			t.Errorf("delete local = %+v, want precondition h2", remove)
		}

		keepBoth, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
		if err != nil {
			t.Fatal(err)
		}
		bothUpload := requireAction(t, keepBoth, ActionUpload, "doc.txt")
		if !bothUpload.Create || bothUpload.Local == nil || bothUpload.Local.Hash != "h2" {
			t.Errorf("keep both upload = %+v, want create from h2", bothUpload)
		}
	})
}
