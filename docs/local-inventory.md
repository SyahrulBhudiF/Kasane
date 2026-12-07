# Local inventory and watcher

`internal/sync` owns the local side of Kasane. It is independent of MyGO, provider SDKs, and the network. The remote contract remains in `internal/storage`.

## Data

- `Entry` is one file or directory: slash-relative `RelPath`, `Kind`, `Size`, `ModTime`, `Mode`, and a best-effort `FileID`.
- `Batch` is one update. `Full` with `StateComplete` means `Entries` is a complete snapshot and the caller can replace its baseline. Otherwise the caller applies `Upserts` and `Removals`.
- `StatePartial` means some paths could not be observed; absence is not deletion. `StateUnavailable` means the root cannot be observed; keep the previous inventory.
- `RemovalReason` is explicit. Only `RemovedDeleted` may become a remote deletion. `RemovedExcluded` means a rule stopped including the path; `RemovedUnavailable` means the path could not be observed. Both must keep the remote copy.

## Paths and rules

- Paths are slash-separated, relative, cleaned, and reject absolute paths, `.`, `..`, and NUL. Entries are keyed by relative path within one root; a display name is not identity.
- Rules are case-sensitive globs. `**` spans directories. A pattern that matches a directory covers its descendants. Excludes win over includes. If `Include` is empty, everything not excluded is included. A directory is scanned when it is included or may contain an included path.
- Two paths that differ only by case are reported as `ProblemCaseCollision`. Two paths that are canonically equivalent Unicode names are reported as `ProblemNormalizationCollision`. Both make the scan partial instead of mapping two objects onto one local path.
- A state directory inside the root is excluded from scans and watches.

## Roots and identity

- `Config` persists roots, rules, and an optional fingerprint atomically with mode `0600`.
- On Unix, `RootInfo.Fingerprint` and `Entry.FileID` are `dev:ino`. Other platforms leave them empty; a rename is then a removal plus an addition.
- The watcher checks the root with `os.SameFile` while running. A missing root emits `StateUnavailable`; a different directory at the same path returns `ErrRootReplaced` and requires re-selection. Save `Watcher.Info().Fingerprint` after the first start so a later run can detect replacement.
- Root paths must be absolute and non-overlapping. `Config.Validate` rejects filesystem roots and overlapping selections.

## Watcher behavior

- `Start` scans, adds watches for included directories, and emits the initial batch.
- Events are hints. The watcher debounces bursts, re-stats changed paths, and coalesces them into a batch. A file event always reports an upsert because metadata resolution can hide an atomic save.
- The pending set is bounded by `MaxPending`; overflow clears it and schedules a repair rescan. `fsnotify` overflow errors use the same repair path.
- The health check only stats the root; there is no idle tree scan. A repair or explicit `Rescan` rebuilds the inventory and refreshes watches.
- Symbolic links and special files are skipped with a `Problem`; unreadable directories make the scan partial.
- `SetRules` triggers a rescan. Entries that leave because of a rule are `RemovedExcluded`, never `RemovedDeleted`.

## Verification

Run `bazel test //...` and `go test -race ./internal/sync`. The watcher tests cover create, atomic save, rename, delete, exclusions, root loss and recovery, overflow repair, burst convergence, partial scans, and restart from persisted config.
