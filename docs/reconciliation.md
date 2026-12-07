# Reconciliation planner

`internal/sync` compares normalized local, remote, and baseline records with a pure `BuildPlan` function. It does not read files, call a provider, or apply effects. `Resolve` turns an explicit conflict choice into an ordered plan after revalidating the conflict facts.

## Inputs

- `LocalState`: `State` (`Complete`, `Partial`, `Unavailable`), `Entries`, `Removals` (`RemovedDeleted`, `RemovedExcluded`, `RemovedUnavailable`), and `Problems`.
- `RemoteState`: `State`, `Entries` with provider `ID` and `Revision`, `Removals` with the provider's `RemovalReason`, and `Problems`.
- `Baseline`: the last common state per path, with a `LocalVersion` and `RemoteVersion`.
- `Capabilities`: the provider's `ConditionalUpdate` and `ConditionalDelete` flags. `Resolve` refuses an effect the provider cannot enforce.
- Optional `Hash` values on both sides. When both are present, equal hashes mean equal content even if metadata differs. Without hashes, local comparisons use `FileID`, size, and mtime; remote comparisons use `ID`, revision, and size.

A `Partial` or `Unavailable` observation blocks the plan with no actions. The executor waits for a complete scan; absence is not evidence of deletion.

## Decision table

| Local | Remote | Base | Result |
| --- | --- | --- | --- |
| file | absent | none | Upload (create) when the remote parent exists; otherwise Skip unsupported |
| absent | file | none | Download (create) |
| file | file, equal hash | none | Skip equal content |
| file | file, different | none | Conflict both-created |
| dir | dir | none | Skip (structural) |
| file | dir, or dir | file | Conflict type change |
| present, unchanged | present, unchanged | present | Skip unchanged |
| changed | unchanged | present | Upload (update, expected remote revision) |
| unchanged | changed | present | Download (overwrite, expected local version) |
| changed | changed, equal hash | present | Skip equal content |
| changed | changed, different | present | Conflict edit/edit |
| deleted (confirmed) | present, unchanged | present | Delete remote (expected revision) |
| deleted (confirmed) | present, changed | present | Conflict local-deleted/remote-changed |
| absent, no confirmed removal | present | present | Skip local unknown; never delete remote |
| present, unchanged | deleted (confirmed) | present | Delete local |
| present, changed | deleted (confirmed) | present | Conflict local-changed/remote-deleted |
| deleted (confirmed) | deleted (confirmed) | present | Skip both deleted |
| present | absent, no confirmed removal | present | Skip remote unknown |
| present | not visible or moved out | present | Skip remote not visible |
| excluded locally | any | present | Skip excluded; never delete remote |
| unavailable locally | any | present | Skip local unavailable |
| unsupported local/remote | any | any | Skip unsupported |
| multiple remote IDs for one path | any | any | Conflict duplicate remote |

Directories are structural in this slice; files carry the transfers. Empty-directory sync is not planned.

## Deletion safety

- Only `RemovedDeleted` (local) or `storage.RemovalDeleted` (remote) is a confirmed deletion.
- A local path absent without a `RemovedDeleted` removal is unknown; the remote copy stays. This keeps excluded, unreadable, and not-yet-observed paths out of destructive plans.
- `RemovedExcluded`, `RemovedUnavailable`, `storage.RemovalUnknown`, `storage.RemovalUnshared`, and `storage.RemovalMovedOut` never become a deletion on the other side.
- A remote path absent from a listing without a confirmed removal is unknown; the local copy stays.
- A partial or unavailable observation blocks all actions.

## Effects

Every action carries:

- `Path`, `Local`, `Remote`.
- `Parent` and `Name` for uploads, using the remote parent folder ID.
- `ExpectedRemote` revision for uploads, downloads, and remote deletes.
- `ExpectedLocal` version for uploads, downloads, and local deletes.
- `Create` for a new object or file.
- `Reason`.

The executor verifies these preconditions before reading, writing, or deleting. A mismatch means replan, not overwrite.

## Conflict resolution

`Resolve(input, conflict, Resolution{Choice})` revalidates the conflict's local, remote, and base facts against `input`. It returns `ErrStaleConflict` if any changed and `ErrObservationIncomplete` for partial or unavailable inputs.

- `KeepLocal`: upload the local content over the remote path, or delete the remote path when the local side deleted it. Replacement needs `ConditionalUpdate`; deletion needs `ConditionalDelete`.
- `KeepRemote`: copy the local file to a deterministic `name.conflict-<hash>` path first, then download the remote content over the original local path. This writes only locally, so it works when the provider has no conditional remote writes. When the local side already deleted the path, there is nothing to copy.
- `KeepBoth`:
  - Both sides have content: download the remote content to the conflict path first, then upload the local content to the original path. The upload depends on the copy and needs `ConditionalUpdate`.
  - Local deleted, remote changed: download the remote content to the conflict path, then delete the remote original. The delete needs `ConditionalDelete`.
  - Local changed, remote deleted: upload the local content at the original path; the deleted remote has no bytes to preserve.

`Resolve` rejects an effect whose capability is missing with `ErrUnsupportedConflict` before any queue write. Google Drive advertises neither conditional capability, so its Keep local and Keep both choices stay disabled; Keep remote remains available because it preserves the local bytes and never writes the remote object.

Conflict copy names use a short hash of the remote ID (Keep both) or the local content hash (Keep remote), plus a numeric suffix if the name is already taken on either side. The dependent action carries `DependsOn` with the copy's durable item ID. The executor records the copy in `ExecutorState.Completed` and will not start the dependent mutation until that entry is committed. If the copy fails, the dependent is blocked instead of running alone.

Type changes and duplicate remote names require manual resolution (`ErrUnsupportedConflict`, `ErrAmbiguousRemote`); the planner does not guess.

## Renames

This slice treats renames as a removal at the old path plus an addition at the new path. A local rename with an unchanged remote deletes the old remote and uploads the new local file; a remote rename deletes the old local file and downloads the new remote file. Rename/rename preserves both new paths and drops the old baseline. Pairing renames by `Entry.FileID` and remote ID is a future optimization, not a safety requirement.

## Determinism

Paths, actions, conflicts, and skips are sorted. Conflict IDs are hashes of the conflict kind, path, local/remote/base facts, and duplicate remote candidates. Reversing input slices produces the same plan.
