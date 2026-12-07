// Package sync builds a local inventory of a selected folder and watches it for
// changes. It is the local side of the sync engine; it knows nothing about
// MyGO, cloud providers, or the remote storage contract.
//
// # Inventory
//
// A scan produces concrete Entry records with slash-separated paths relative to
// the root. Names are not identity: an entry is identified by its relative path
// within one root, and FileID is a best-effort platform identity for future
// rename detection. Symbolic links are skipped because they can escape the
// root or form loops.
//
// # Batches
//
// A Batch is either a complete snapshot (Full is true and Entries is set) or an
// incremental set of Upserts and Removals. A partial scan never claims
// completeness and never turns an unreadable or excluded path into a confirmed
// deletion. StateUnavailable means the root cannot be observed; callers must
// keep their previous inventory.
//
// # Watcher
//
// Watcher events are hints. The watcher re-stats changed paths, debounces bursts,
// bounds its pending set, and repairs missed events with a full rescan. It does
// not run a continuous scan loop; the health check only stats the root.
package sync
