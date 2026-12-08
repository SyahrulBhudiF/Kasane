# Storage provider design

The sync engine owns the provider contract in [`internal/storage`](../internal/storage/storage.go) and receives one adapter per connected root. Select the concrete adapter when opening a connection, not when planning each file operation. A Google Drive adapter, a WebDAV adapter and the deterministic fixture work with the same reconciliation code. The Drive adapter is connected to native onboarding. The WebDAV adapter passes the shared contract against an isolated HTTP fixture but is not wired into onboarding yet; see [WebDAV](webdav.md).

- **Required operations:** enumerate a selected remote root and stream bytes to and from it. Work with opaque remote object IDs and revision tokens; do not assume names are unique or join remote IDs into local paths. Only add a write or delete path when the adapter can prove the expected revision still applies (or can take a safe non-overwriting path). Treat absent conditional-write support as a limitation, not permission to overwrite.
- **Incremental sync:** give providers an optional change feed with opaque cursors; otherwise reconcile a completed listing. Persist the cursor only after recording the corresponding changes durably. Transfer only changed files and use resumable or ranged transfers when supported. This is not byte-delta patching.
- **Recovery belongs to the core:** keep the last common state, pending work, clashes, and snapshot manifests locally. Combine filesystem notifications with rescans; apply selective-sync and ignore rules before scheduling transfers. Stage and verify downloads before replacing local content, retain both sides of a conflict, and make restores new changes rather than rewriting history. Retrying a pending operation must not create duplicates or reinterpret a failed listing as a folder deletion.
- **Credentials stay out of the engine:** use the desktop system browser for OAuth and store tokens in the OS credential store. Request only the scopes needed for the supported folder workflows. Do not log tokens, session URLs, or file content.

## Implemented contract

`storage.Provider` is the required interface: `Root`, `List`, `Stat`, `Open`, `Write`, and `Delete`. `ChangeFeed` and `ResumableUpload` are optional interfaces advertised by `storage.Capabilities`. Every write and delete carries a revision precondition. An adapter that cannot enforce one returns `storage.ErrUnsupported`; it must never overwrite or delete blindly. A create with `MustNotExist` may produce a duplicate name when the provider allows it because names are not identity, but it must not replace an existing object. `Capabilities.UniqueNames` tells the planner and contract suite that sibling names are unique, as on WebDAV.

`storage.Renamer` is a separate optional interface for changing a file's display name by object ID. It is not a content write: the Drive adapter implements it with `files.update`, checks the expected revision as a best-effort guard, and never replaces bytes. The automatic planner remains create-only; a rename made outside Kasane's preview is still not treated as a remote rename.

[`internal/storage/fixture`](../internal/storage/fixture/fixture.go) is a deterministic in-memory adapter with paging, duplicate names, revision changes, confirmed and unconfirmed removals, cursor replay and expiry, interrupted reads, resumable sessions, and fault injection. [`internal/storage/storagetest`](../internal/storage/storagetest/contract.go) is the shared behavioral contract. A new adapter wraps its test server in a `storagetest.Harness` and calls:

```go
storagetest.Run(t, harness)
```

The suite runs the same consumer against full, minimal, and resumable-only capability sets. A provider that lacks a capability is tested to return `ErrUnsupported`, not to silently proceed. The Drive adapter passes the suite against a deterministic Drive HTTP fixture; its live-account release checklist is in [google-drive.md](google-drive.md). The WebDAV adapter passes the suite against an isolated HTTP fixture; its live-server checklist and limitations are in [webdav.md](webdav.md).

## Package boundaries

Dependencies point inward to `internal/storage`. The contract imports only the standard library and knows nothing about MyGO, the filesystem, the network, or provider SDKs.

| Package | Owns | May import | Must not import |
| --- | --- | --- | --- |
| `internal/storage` | Identity, provider interfaces, requests, changes, errors | Standard library | MyGO, provider SDKs, `fixture`, `storagetest`, app packages |
| `internal/storage/fixture` | Deterministic adapter and fault controls | `internal/storage`, standard library | MyGO, provider SDKs, app packages |
| `internal/storage/storagetest` | Shared behavioral contract and scenarios | `internal/storage`, standard library, `testing` | MyGO, provider SDKs, app packages; production code must not import it |
| `internal/sync` | Local and remote inventory, watcher, root config, reconciliation, and durable transfers | `internal/storage`, standard library, `fsnotify`, `doublestar`, `golang.org/x/text` | MyGO, provider SDKs, `fixture`, `storagetest` |
| `internal/history` | Immutable snapshots, content-addressed blobs, comparison, previewed restore, retention | Standard library | MyGO, provider SDKs, `internal/storage`, `internal/sync`, `fixture`, `storagetest` |
| `internal/drive` | Google Drive REST adapter, change feed, resumable upload, installed-app OAuth, OS keyring store | `internal/storage`, standard library, `golang.org/x/oauth2`, `github.com/zalando/go-keyring` | MyGO, `internal/sync`, `internal/history`, `fixture`, `storagetest`; no Drive SDK |
| `internal/webdav` | Concrete WebDAV adapter | `internal/storage`, standard library | MyGO, `internal/sync`, `internal/history`, `fixture`, `storagetest`; no WebDAV SDK |
| `main`, UI packages | MyGO window and composition | The app packages it wires together | Provider-specific logic inside views; sync/history must not import MyGO |

- `internal/storage` is the innermost package. It cannot import another Kasane package.
- `fixture` and `storagetest` are test support. Only test files or adapter test harnesses may import them; production packages must not.
- `internal/sync` depends on the storage contract, not on concrete adapters. `internal/history` is local-only and does not import the provider contract; the composition layer selects an adapter when a connection opens.
- Provider adapters may import their SDKs; no other package may. The UI and sync engine see only `storage.Provider`.
- The UI never performs file or network I/O. It renders state and dispatches actions; background work lives outside MyGO.
- Add a package only when it owns a boundary. Do not add `utils`, `common`, or `models` packages that cut across these boundaries.

Bazel visibility and Go's internal-package rule restrict access. Add a `go list` or `depguard` check to CI (see #10) so a forbidden import fails the build rather than relying on review.

The local inventory and watcher contract is documented in [local-inventory.md](local-inventory.md). The reconciliation decision table and conflict resolution rules are in [reconciliation.md](reconciliation.md). The durable queue, staged downloads, retries, and recovery semantics are in [executor.md](executor.md). Snapshot storage, comparison, restore previews, and retention are in [history.md](history.md). Google Drive OAuth, scope, capabilities, and removal semantics are in [google-drive.md](google-drive.md).

### Provider details to verify in the first integration

- [Google Drive change feed](https://developers.google.com/workspace/drive/api/guides/manage-changes): initial cursor, paging, and new start token. A [removed entry](https://developers.google.com/workspace/drive/api/guides/about-changes#tombstones) can mean loss of access, not deletion; it must not automatically delete a local file. Use [resumable uploads](https://developers.google.com/workspace/drive/api/guides/manage-uploads#resumable) where appropriate.
- [WebDAV collection sync (RFC 6578)](https://www.rfc-editor.org/info/rfc6578/): not implemented yet; the current adapter uses complete `PROPFIND` listings and advertises no change feed. Handle expired tokens with a full listing when it is added. [WebDAV's ETag semantics](https://www.rfc-editor.org/info/rfc4918/) support safe conditional writes only when the server returns strong ETags; verify server behavior before allowing destructive operations.
