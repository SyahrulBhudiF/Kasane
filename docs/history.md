# Snapshots, comparison, and restore

`internal/history` keeps immutable, content-addressed snapshots of one selected local root. It is independent of MyGO, the sync executor, and provider SDKs. The sync engine still owns transfers; history owns recovery.

## Data

- `Entry` is one file or directory: slash-relative `Path`, `Kind`, `Size`, `Mode`, `ModTime`, and, for files, a SHA-256 `BlobID`.
- `Snapshot` is an immutable manifest: schema version, ID, kind (`automatic` or `manual`), optional name, creation time, sorted entries, and total file bytes.
- `Meta` is the list record: ID, kind, name, creation time, entry count, and total bytes.
- `Diff` compares two manifests: `Added`, `Removed`, `Modified`, or `Unchanged`. File content is compared by blob ID and size; mode changes are modifications. `ModTime` is recorded but does not make content differ.
- `RestorePlan` is a preview: one `RestoreChange` per path with `Create`, `Conflict`, `Skip`, `Mkdir`, or `Extra`, plus counts. `Extra` means a current path that is not in the snapshot; restore leaves it alone.
- `Retention` keeps the newest `KeepAutomatic` automatic snapshots and, by default, every manual snapshot. The default is 20 automatic snapshots and all manual snapshots.

## Storage layout

State lives outside the selected root, normally in the app state directory:

```text
history/
  blobs/<first two hex>/<sha256>
  snapshots/<snapshot-id>.json
  index.json
```

- Blob files are `0600`; directories are `0700`.
- A blob is written to a temp file in the blob directory, hashed while streaming, fsynced, then renamed to its content address. Identical content shares one stored address across manifests. A fresh snapshot publishes the verified bytes even when the address already exists, so it can repair corruption without discarding older manifests.
- Snapshot publication and pruning require directory sync on Unix. If durability cannot be confirmed, the operation reports an error; pruning does not garbage-collect blobs after an unconfirmed manifest removal. Windows rejects directory flushes, so its `syncDir` is a no-op after the file itself has been flushed and atomically renamed.
- A manifest is written only after all of its blobs are committed. The manifest and index are replaced atomically, then their directories are synced.
- `index.json` is a cache. On open, every manifest is scanned and the index is rebuilt, so a crash between the manifest rename and the index rename loses nothing. A manifest without its blobs is corrupt and is reported rather than silently ignored.
- The state directory is rejected if it is inside the root, including through a symlink. The history store never snapshots its own state.

## Snapshot consistency

`CreateAuto` and `CreateManual` scan the root and read every included file once. For each file the store records its identity, size, and mtime before reading, hashes the bytes while writing the blob, then re-stats and compares. If the file changed, the file is retried; after three attempts the whole snapshot fails with `ErrSourceChanged` and no manifest is written. Blobs written before the failure are unreferenced and can be collected by a later prune.

This is per-file consistency, not a global point-in-time filesystem snapshot. A file added after its directory was listed may be absent; a file deleted during the scan fails the snapshot. Callers that need a stable checkpoint should pause the watcher and sync executor, retry on `ErrSourceChanged`, and then resume.

Symbolic links and special files are skipped, matching the local inventory. The app passes its selective-sync/ignore predicate as `Options.Filter`, so excluded paths are not in history and restores cannot target them.

## Comparison

`Compare(beforeID, afterID)` returns sorted `Diff` records for the union of paths. This supports a history timeline and a per-file diff view without reading either version from the working tree. Comparing a snapshot with a new snapshot after a restore shows the restore as a normal local change.

## Restore

`Preview(snapshotID, paths)` selects a file, a folder (the folder and its descendants), several paths, or the whole snapshot when `paths` is empty. It hashes current files and reports:

- `Create`: the path is missing and will be written.
- `Mkdir`: a missing directory will be created.
- `Skip`: content and file mode already match.
- `Conflict`: the current content or mode differs, or the path changed type. A restore without `Overwrite` fails before writing anything. With `Overwrite`, a file conflict is replaced after the preview is revalidated; a type conflict still requires manual resolution.
- `Extra`: a current path not in the snapshot. It is listed for visibility and never deleted.

A restore is deliberately not a destructive "make the folder exactly like the snapshot" operation. Files added after the snapshot survive; a user who wants removal must do it explicitly. Type conflicts (a directory where the snapshot has a file, or the reverse) are reported and require manual resolution; restore does not delete a directory tree to force a type change.

`Restore(plan, RestoreOptions{Overwrite:true})`:

1. Revalidates every plan entry against the manifest.
2. Checks that all needed blobs exist before the first write.
3. For each file, streams the blob to a temp file in the destination directory, verifies size and SHA-256, applies the snapshot mode, fsyncs, rechecks the current path, and atomically renames.
4. Refuses to traverse a symlink or a non-directory parent. `os.Root` also prevents escapes outside the selected root.
5. Leaves `Extra` paths and skipped paths untouched.

Preview and Restore apply the store's current include/ignore filter. A path excluded after a snapshot was taken is not selected, and a stale plan that still contains it is refused before writing.

A stale preview fails with `ErrRestoreConflict`; the caller previews again. A missing blob fails with `ErrBlobMissing` before any destination changes. A crash can leave a `.kasane-restore-*` temp file, but never a partially written destination; a multi-file restore is atomic per file, not across the whole set. State-directory `.tmp-*` files from interrupted manifest/blob writes are removed on the next open or prune. The watcher should be paused while a restore runs because the final check and rename cannot exclude a concurrent writer.

A restore is a new local change. It does not rewrite a manifest. The composition layer should take an automatic snapshot after a successful restore and let the normal planner/executor upload or download the result. Restoring from a snapshot never resurrects a remote deletion by itself.

## Native workflow

The History screen reads the same store through the composition layer. State lives in `os.UserConfigDir()/kasane/history/<pair-id>`, where the pair ID binds the provider, root, and selected local path. The filter is the same include/ignore matcher as sync, so excluded paths are neither snapshotted nor restorable.

- **Timeline:** newest first, bounded to 50 rendered rows. Each row shows the kind, optional name, entry count, and total bytes. Older snapshots stay on disk and are reachable by retention/pruning rules, not hidden.
- **Automatic snapshots:** after a successful transfer or conflict resolution, the app records a checkpoint in the background. A failure becomes an activity entry and never fails the transfer.
- **Manual snapshots:** `Snapshot now` records a named checkpoint; an empty name becomes "Manual snapshot".
- **Comparison:** `Compare with previous` compares the selected snapshot with the one below it (older first, newer second). The UI lists at most 50 changed paths. Text reads are bounded to 256 KiB; a larger file reports its limit and remains restorable. Binary or invalid UTF-8 content reports before/after sizes instead of a text diff. Text diffs are bounded to 800 lines per side and 400 rendered lines.
- **Restore:** a snapshot row restores the whole snapshot; a changed file or folder row restores that path. The preview lists creates, replacements, and later additions that will be left unchanged. Confirming takes an automatic safety snapshot first; if that snapshot fails, nothing is written. A successful restore takes a follow-up automatic snapshot, so the restored state is a new change record. Cancel writes nothing. A stale preview is refused and must be previewed again.

The UI never holds a `history.Store` across frames; each operation opens the store, reads or writes, and closes it off the UI thread. Snapshot rows, comparison rows, restore rows, and diff lines are all bounded, and file content is read only when the user asks for a diff.

## Retention and garbage collection

`Prune(ctx, PruneOptions{})` removes automatic snapshots beyond `Retention.KeepAutomatic` and, unless disabled, keeps every manual snapshot. It then removes blobs not referenced by any retained manifest.

A pending restore must protect both its snapshot and its blobs:

```go
plan, _ := store.Preview(ctx, snapshotID, []string{"photos"})
// User reviews plan; retention may run in the background.
store.Prune(ctx, history.PruneOptions{
    ProtectedSnapshots: []string{plan.SnapshotID},
    ProtectedBlobs:     plan.BlobIDs(),
})
```

A pending conflict copy from the sync executor protects its blob IDs the same way. The store serializes preview, restore, prune, and snapshot operations, so a prune cannot delete a blob while a restore is reading it; the explicit protection covers the review window and conflict copies that are not in a manifest. `PruneResult` reports removed snapshots, removed blobs, and freed bytes for a disk-usage display.

## Integration boundary

- Before applying a restore, the composition layer creates an automatic safety snapshot. If the snapshot fails, nothing is written. A successful restore creates another automatic snapshot.
- A conflict resolution that replaces local bytes preserves them as a conflict copy before the write; the automatic snapshot then records the resolved state. Remote deletes still require the executor's `AllowDestructive` gate.
- The executor and history never import each other. The composition layer passes the selected root, the sync filter, and the pre-write snapshot decision.
- History reads only the local working tree. It has no provider calls and no remote history; a provider's trash/versioning remains a separate recovery source.

## Verification

`go test -race ./internal/history` and `bazel test //...` cover:

- automatic and manual snapshots, deduplicated unchanged blobs, and metadata;
- added, removed, modified, and unchanged comparisons;
- byte-for-byte binary restore;
- single-file and nested-folder previews, exact affected sets, and preserved extras;
- conflicts refused without overwrite, stale-preview refusal, missing-blob preflight, and current-filter preview/restore refusal;
- symlink-parent and state-inside-root rejection;
- restart and index recovery after a missing index;
- retention that keeps referenced blobs, protects pending restore blobs/snapshots, and reports freed bytes;
- bounded `ReadFile` limits, hash verification, and corrupt-blob rejection;
- native timeline, comparison, text/binary diff, deleted-file and deleted-folder recovery, whole-snapshot previews, cancel-without-writes, safety and follow-up snapshots, and keyboard navigation.

## Current limits

- Restored files re-enter the normal planner as local changes, but the desktop transfer pass still creates only new files. A restored overwrite waits for the update path in #4/#7; the history record itself is immediate.
- There is no continuous watcher to pause around a restore yet (#15). The restore revalidates each destination immediately before its atomic rename, which narrows the race.
- The desktop does not schedule `Prune` yet. Automatic and manual snapshots remain until the History directory is removed manually; the engine's 20-automatic retention policy is available but not run by the app.
- Snapshot consistency is per file; there is no global filesystem freeze or copy-on-write view.
- Type conflicts and deletions added after a snapshot require explicit user action; restore does not delete extras.
- Stale `.kasane-restore-*` temp files in the working tree after a process crash are not automatically cleaned yet.
