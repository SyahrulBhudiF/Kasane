package sync

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"testing"
)

func openTestRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func writeTestFile(t *testing.T, root *os.Root, rel, content string) {
	t.Helper()
	if dir := path.Dir(rel); dir != "." {
		if err := root.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.WriteFile(filepath.FromSlash(rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func compileTestRules(t *testing.T, rules Rules) *Matcher {
	t.Helper()
	m, err := CompileRules(rules)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func scanTest(t *testing.T, root *os.Root, m *Matcher, stateRel string) scanResult {
	t.Helper()
	res, err := scanTree(context.Background(), root, m, stateRel, ".")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func hasEntry(res scanResult, rel string) bool {
	_, ok := res.entries[rel]
	return ok
}

func hasProblem(res scanResult, rel string, kind ProblemKind) bool {
	for _, p := range res.problems {
		if p.RelPath == rel && p.Kind == kind {
			return true
		}
	}
	return false
}

func hasProblemKind(res scanResult, kind ProblemKind) bool {
	for _, p := range res.problems {
		if p.Kind == kind {
			return true
		}
	}
	return false
}

func TestScanIncludesExcludesAndMetadata(t *testing.T) {
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	writeTestFile(t, root, "docs/readme.txt", "hello")
	writeTestFile(t, root, "docs/notes.md", "notes")
	writeTestFile(t, root, "docs/private/secret.txt", "secret")
	writeTestFile(t, root, "photos/2026/a.jpg", "\xff\xd8\xff\xe0")
	writeTestFile(t, root, "photos/private/secret.txt", "secret")
	writeTestFile(t, root, ".env", "TOKEN=x")
	writeTestFile(t, root, "日本語.txt", "hello")
	writeTestFile(t, root, "nested/keep/file.txt", "keep")
	writeTestFile(t, root, "nested/skip/file.txt", "skip")

	m := compileTestRules(t, Rules{Exclude: []string{
		"docs/private/**",
		"photos/private/**",
		"nested/skip/**",
	}})
	res := scanTest(t, root, m, "")
	for _, rel := range []string{
		"docs", "docs/readme.txt", "docs/notes.md",
		"photos", "photos/2026", "photos/2026/a.jpg",
		".env", "日本語.txt",
		"nested", "nested/keep", "nested/keep/file.txt",
	} {
		if !hasEntry(res, rel) {
			t.Errorf("missing entry %q", rel)
		}
	}
	for _, rel := range []string{
		"docs/private", "docs/private/secret.txt",
		"photos/private", "photos/private/secret.txt",
		"nested/skip", "nested/skip/file.txt",
	} {
		if hasEntry(res, rel) {
			t.Errorf("excluded entry %q was scanned", rel)
		}
	}
	if res.partial {
		t.Errorf("complete scan marked partial: %+v", res.problems)
	}
	if len(res.problems) != 0 {
		t.Errorf("unexpected problems: %+v", res.problems)
	}

	file := res.entries["docs/readme.txt"]
	modeOK := runtime.GOOS == "windows" || file.Mode.Perm() == 0o644
	if file.Kind != EntryFile || file.Size != 5 || !modeOK {
		t.Errorf("file entry = %+v, want file size 5 mode 0644", file)
	}
	if runtime.GOOS != "windows" && file.FileID == "" {
		t.Error("file ID is empty on a platform that should provide one")
	}
	dirEntry := res.entries["docs"]
	if dirEntry.Kind != EntryDir || dirEntry.Size != 0 {
		t.Errorf("directory entry = %+v, want dir size 0", dirEntry)
	}
}

func TestScanNestedIncludeUnderExcludedSibling(t *testing.T) {
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	writeTestFile(t, root, "nested/keep/file.txt", "keep")
	writeTestFile(t, root, "nested/skip/file.txt", "skip")

	m := compileTestRules(t, Rules{
		Include: []string{"nested/keep/**"},
		Exclude: []string{"nested/skip/**"},
	})
	res := scanTest(t, root, m, "")
	for _, rel := range []string{"nested", "nested/keep", "nested/keep/file.txt"} {
		if !hasEntry(res, rel) {
			t.Errorf("missing included entry %q", rel)
		}
	}
	for _, rel := range []string{"nested/skip", "nested/skip/file.txt"} {
		if hasEntry(res, rel) {
			t.Errorf("excluded entry %q was scanned", rel)
		}
	}
}

func TestScanSymlinkOutsideRoot(t *testing.T) {
	outside := t.TempDir()
	target := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(target, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	writeTestFile(t, root, "visible.txt", "visible")
	if err := root.Symlink(target, "link"); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	res := scanTest(t, root, compileTestRules(t, Rules{}), "")
	if hasEntry(res, "link") {
		t.Error("symlink was included")
	}
	if !hasProblem(res, "link", ProblemSymlink) {
		t.Errorf("missing symlink problem: %+v", res.problems)
	}
	if res.partial {
		t.Error("a deliberate symlink skip must not make the scan partial")
	}
}

func TestUnicodeNormalizationCollision(t *testing.T) {
	entries := map[string]Entry{
		"caf\u00e9":     {RelPath: "caf\u00e9", Kind: EntryFile},
		"cafe\u0301":    {RelPath: "cafe\u0301", Kind: EntryFile},
		"unrelated.txt": {RelPath: "unrelated.txt", Kind: EntryFile},
	}
	problems := normalizationCollisions(entries)
	if len(problems) != 1 || problems[0].Kind != ProblemNormalizationCollision {
		t.Fatalf("normalization problems = %+v", problems)
	}
	if problems[0].RelPath != "cafe\u0301" && problems[0].RelPath != "caf\u00e9" {
		t.Fatalf("unexpected collision path %q", problems[0].RelPath)
	}
}

func TestScanUnreadableDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read a 000 directory")
	}
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	writeTestFile(t, root, "locked/secret.txt", "secret")
	if err := root.Chmod("locked", 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Chmod("locked", 0o755) })

	res := scanTest(t, root, compileTestRules(t, Rules{}), "")
	if !res.partial {
		t.Error("unreadable directory must make the scan partial")
	}
	if !hasProblem(res, "locked", ProblemUnreadable) {
		t.Errorf("missing unreadable problem: %+v", res.problems)
	}
	if hasEntry(res, "locked/secret.txt") {
		t.Error("child of unreadable directory was scanned")
	}
}

func TestScanCaseCollision(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("case-insensitive filesystem")
	}
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	writeTestFile(t, root, "Foo.txt", "upper")
	writeTestFile(t, root, "foo.txt", "lower")

	res := scanTest(t, root, compileTestRules(t, Rules{}), "")
	if !res.partial {
		t.Error("case collision must make the scan partial")
	}
	if !hasProblemKind(res, ProblemCaseCollision) {
		t.Errorf("missing case collision problem: %+v", res.problems)
	}
}

func TestScanStateDirExcluded(t *testing.T) {
	dir := t.TempDir()
	root := openTestRoot(t, dir)
	writeTestFile(t, root, "visible.txt", "visible")
	writeTestFile(t, root, ".kasane/state.db", "state")

	res := scanTest(t, root, compileTestRules(t, Rules{}), ".kasane")
	if !hasEntry(res, "visible.txt") {
		t.Error("visible file missing")
	}
	for _, rel := range []string{".kasane", ".kasane/state.db"} {
		if hasEntry(res, rel) {
			t.Errorf("state entry %q was scanned", rel)
		}
	}
}

func TestDiffRemovalReasons(t *testing.T) {
	old := map[string]Entry{
		"keep.txt":         {RelPath: "keep.txt", Kind: EntryFile, Size: 1},
		"gone.txt":         {RelPath: "gone.txt", Kind: EntryFile, Size: 1},
		"excluded.txt":     {RelPath: "excluded.txt", Kind: EntryFile, Size: 1},
		"locked/child.txt": {RelPath: "locked/child.txt", Kind: EntryFile, Size: 1},
	}
	next := map[string]Entry{
		"keep.txt": old["keep.txt"],
	}
	m := compileTestRules(t, Rules{Exclude: []string{"excluded.txt"}})

	_, removals := diffEntries(old, scanResult{entries: next, problems: []Problem{{RelPath: "locked", Kind: ProblemSymlink}}}, m)
	reasons := make(map[string]RemovalReason)
	for _, removal := range removals {
		reasons[removal.RelPath] = removal.Reason
	}
	if reasons["excluded.txt"] != RemovedExcluded {
		t.Errorf("excluded reason = %v, want RemovedExcluded", reasons["excluded.txt"])
	}
	if reasons["gone.txt"] != RemovedDeleted {
		t.Errorf("gone reason = %v, want RemovedDeleted", reasons["gone.txt"])
	}
	if reasons["locked/child.txt"] != RemovedUnavailable {
		t.Errorf("child under skipped symlink = %v, want RemovedUnavailable", reasons["locked/child.txt"])
	}

	_, removals = diffEntries(old, scanResult{entries: next, partial: true}, m)
	reasons = make(map[string]RemovalReason)
	for _, removal := range removals {
		reasons[removal.RelPath] = removal.Reason
	}
	if reasons["excluded.txt"] != RemovedExcluded {
		t.Errorf("partial excluded reason = %v, want RemovedExcluded", reasons["excluded.txt"])
	}
	if reasons["gone.txt"] != RemovedUnavailable {
		t.Errorf("partial missing reason = %v, want RemovedUnavailable", reasons["gone.txt"])
	}
	if reasons["locked/child.txt"] != RemovedUnavailable {
		t.Errorf("partial unreadable reason = %v, want RemovedUnavailable", reasons["locked/child.txt"])
	}
}

func TestSameEntry(t *testing.T) {
	file := Entry{RelPath: "a", Kind: EntryFile, Size: 1, Mode: 0o644, FileID: "1:2"}
	if !sameEntry(file, file) {
		t.Error("identical files differ")
	}
	changed := file
	changed.Size = 2
	if sameEntry(file, changed) {
		t.Error("size change was ignored")
	}
	dir := Entry{RelPath: "d", Kind: EntryDir, Mode: 0o755}
	dirLater := dir
	dirLater.ModTime = dir.ModTime.Add(1)
	if !sameEntry(dir, dirLater) {
		t.Error("directory mtime must not be a content change")
	}
}
