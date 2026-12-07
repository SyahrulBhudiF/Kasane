package sync

import (
	"strings"
	"testing"
)

// TestTwoClientsConflictResolution follows one baseline through two clients.
// Client A uploads an edit. Client B then sees both its own edit and A's edit,
// resolves KeepBoth, and the next plan has no conflict at the original path
// while the conflict copy still carries A's content.
func TestTwoClientsConflictResolution(t *testing.T) {
	baseLocal := localFile("doc.txt", "h0", 3)
	baseRemote := remoteFile("doc.txt", "r1", "rev1", "h0", 3)
	baseline := Baseline{"doc.txt": baseFor(baseLocal, baseRemote)}

	// Client A edits locally while the remote is still rev1.
	aLocal := localFile("doc.txt", "hA", 3)
	aPlan := BuildPlan(Input{
		Local:    completeLocal(aLocal),
		Remote:   completeRemote(baseRemote),
		Baseline: baseline,
	})
	aAction := requireAction(t, aPlan, ActionUpload, "doc.txt")
	if aAction.ExpectedRemote != "rev1" {
		t.Fatalf("A expected remote = %q, want rev1", aAction.ExpectedRemote)
	}
	// A applies the upload; the remote is now rev2 with A's content.
	aRemote := remoteFile("doc.txt", "r1", "rev2", "hA", 3)

	// B edits against the same baseline but observes A's rev2.
	bLocal := localFile("doc.txt", "hB", 3)
	bInput := Input{
		Local:        completeLocal(bLocal),
		Remote:       completeRemote(aRemote),
		Baseline:     baseline,
		Capabilities: fullResolutionCapabilities,
	}
	bPlan := BuildPlan(bInput)
	bConflict := requireConflict(t, bPlan, ConflictEditEdit, "doc.txt")
	requireNoActions(t, bPlan)

	resolved, err := Resolve(bInput, bConflict, Resolution{Choice: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Actions) != 2 {
		t.Fatalf("resolution actions = %+v, want download then upload", resolved.Actions)
	}
	copyAction, uploadAction := resolved.Actions[0], resolved.Actions[1]
	if copyAction.Kind != ActionDownload || !strings.Contains(copyAction.Path, ".conflict-") {
		t.Fatalf("first action = %+v, want conflict-copy download", copyAction)
	}
	if copyAction.Remote == nil || copyAction.Remote.Revision != "rev2" || copyAction.Remote.Hash != "hA" {
		t.Fatalf("copy source = %+v, want A's rev2 content", copyAction.Remote)
	}
	if uploadAction.Kind != ActionUpload || uploadAction.Path != "doc.txt" || uploadAction.ExpectedRemote != "rev2" {
		t.Fatalf("second action = %+v, want B upload over rev2", uploadAction)
	}

	// B applies the resolution: the original remote becomes rev3 with B's
	// content, and the conflict copy holds A's content locally.
	bRemote := remoteFile("doc.txt", "r1", "rev3", "hB", 3)
	bCopy := localFile(copyAction.Path, "hA", 3)
	next := BuildPlan(Input{
		Local:    completeLocal(bLocal, bCopy),
		Remote:   completeRemote(bRemote),
		Baseline: Baseline{"doc.txt": baseFor(bLocal, bRemote)},
	})
	if len(next.Conflicts) != 0 {
		t.Fatalf("next plan conflicts = %+v, want none", next.Conflicts)
	}
	requireSkip(t, next, SkipUnchanged, "doc.txt")
	copyUpload := requireAction(t, next, ActionUpload, copyAction.Path)
	if !copyUpload.Create || copyUpload.Local == nil || copyUpload.Local.Hash != "hA" {
		t.Fatalf("conflict copy upload = %+v, want create from A's content", copyUpload)
	}
}
