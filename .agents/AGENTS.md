# Data Oriented Object design

Use Data Oriented Object design throughout Kasane: start with the data and operations a feature needs, then give the state a clear owner. An object in Go is a concrete struct with explicit state and, where useful, methods that own its lifecycle or invariants.

- Model file records, change batches, sync jobs, and snapshot manifests as concrete structs and collections. Keep persisted state inspectable and independent of MyGO widgets, provider SDK types, and network clients.
- Organize hot paths around the operations they perform. Reconcile batches of file records, stream bytes, and measure before optimizing memory layout. Avoid per-file object hierarchies or interface dispatch in the planning loop.
- Separate decisions from effects. Compute a reconciliation plan from local, remote, and last-common records; give filesystem, network, and journal writes explicit boundaries. Test plans as data and test effects with isolated adapters and temporary directories.
- Use small Go interfaces at real substitution boundaries. The sync core consumes its own storage interface; Google Drive, WebDAV, and test adapters implement it. Select the concrete adapter when a connection opens, not inside reconciliation. Keep it concrete everywhere that does not need substitution.
- Keep package dependencies one-way: `internal/storage` is the innermost contract; sync and history depend on it; provider adapters implement it; `fixture` and `storagetest` are test-only. See [the package boundary table](../docs/storage-providers.md#package-boundaries).
- Treat local inventory as data: `Batch.Full` snapshots versus `Upserts`/`Removals`, with `RemovedDeleted` as the only reason that may become a remote deletion. Excluded or unavailable paths keep their remote copy.
- Keep reconciliation pure: `BuildPlan` decides from local, remote, and baseline records; effects carry expected revisions and local preconditions. Partial or unavailable observations block actions, and only confirmed deletions may delete the other side.
- Apply effects through the durable executor: downloads stage and rename, uploads carry expected revisions, and deletes stay gated until recovery is wired in. Never blind-replay an unknown outcome.
