# Durable sync executor

`internal/sync.Executor` applies planner actions through a durable queue. It is independent of MyGO and provider SDKs; it uses the `storage.Provider` contract.

## Lifecycle

- `ExecutorState` persists the schema version, root ID, paused flag, remote cursor, queue items, last-common baseline, and `Completed` dependency IDs for ordered conflict copies.
- `FileStore` atomically replaces a `0600` JSON file. `Checkpoint` saves a cursor only after the caller durably records the corresponding changes.
- Item states are `queued`, `running`, `staged`, `verifying`, `retryable`, `blocked`, and `committed`. A committed item is removed only after the baseline save succeeds.
- On `Start`, `running`, `staged`, and `verifying` items return to `queued` with `Recovered` set. A download that already replaced its destination is verified and committed; an upload or delete with an unknown outcome is blocked for replanning.

## Effects

- **Upload:** revalidate the local hash and metadata, then write with `MustNotExist` or `MustMatchRevision`. When the provider supports resumable uploads and the file is above the threshold, send chunks and persist the session token/offset after each acknowledged chunk. An expired session resets and retries from scratch.
- **Download:** create parent directories, stream into `.kasane-download-<item>` beside the destination, verify the remote revision, size, and SHA-256, then fsync and revalidate the local precondition. Creates use a hard link so a file that appeared after the check is never replaced. If the filesystem does not support hard links, the create fails safely. Replacement downloads still use rename.
- **Local copy:** stream the source into a staging file, hash and re-stat the source before and after, then publish with a create-only hard link. An existing conflict name is never replaced. The copy is what makes Keep remote safe without a conditional remote write.
- **Delete:** allowed only when `AllowDestructive` is set. Remote deletes carry the expected revision; local deletes carry the expected local version. An unknown outcome is re-observed; if it cannot be resolved, the item is blocked and the caller replans.
- Every action carries expected revisions and local preconditions. A stale fact blocks the item instead of overwriting.
- A provider that cannot enforce a precondition returns `storage.ErrUnsupported`; the executor blocks the item rather than retrying or overwriting. Google Drive currently advertises `ConditionalUpdate` and `ConditionalDelete` as false.
- The executor computes SHA-256 hashes for baseline records. A planner-supplied remote hash is compared as SHA-256.

## Scheduling

- Bounded workers, at most one item per path, a queue limit, `MaxAttempts`, and exponential backoff. Errors that implement `RetryAfter() time.Duration` use that hint, capped by `RetryMax`.
- An item with `DependsOn` waits until `Completed` holds that dependency. A committed dependency is pruned once no queued item needs it; a failed copy blocks its dependents with a visible reason.
- `Pause` stops scheduling new work; running transfers continue to a checkpoint. `Close` cancels running work and persists interrupted items for the next start.
- `ResumeTransfers` starts the existing durable queue after a restart. The desktop only calls it after showing the pending card; it never creates a fresh plan or replays a blocked unknown outcome.
- `Updates` is a bounded, non-blocking progress stream; `Status` is the authoritative snapshot. `Baseline` and `Checkpoint` expose the durable state to the composition loop.

## Current limits

- Remote parent folders must already exist. The planner skips a local-only file under a missing remote parent; folder creation is a follow-up.
- Downloads restart from the beginning after interruption; the provider contract has no ranged read yet.
- Destructive deletes are disabled by default. The composition layer must create an automatic snapshot from `internal/history` before applying any plan that deletes local content, then set `AllowDestructive` only for that reviewed plan. Keep remote is safe without that snapshot because it commits a local conflict copy first.
- The executor does not start the local watcher or fetch remote listings. The composition loop that feeds it remains for #15.

## Recovery boundary

`internal/history` is independent of the executor. Before a restore or a plan that deletes local content, the composition layer creates an automatic safety snapshot and aborts the effect if `CreateAuto` fails. A conflict resolution that replaces local bytes preserves them as a conflict copy first; the automatic snapshot records the resolved state.

A restore is itself a local change. The caller previews it, applies it with explicit overwrite choices, then snapshots the restored state. The desktop has no continuous watcher yet, so it cannot pause one around a restore; the history store revalidates each destination immediately before its atomic rename. A restore never deletes files added after the snapshot and never rewrites an old manifest.
