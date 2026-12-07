# Kasane

Kasane is a local-first desktop app in development for syncing ordinary folders with storage you control and keeping a recoverable file history. The native MyGO app opens Overview and can connect Google Drive through the system browser, with the token in the OS keyring. The sync core can run a headless bidirectional pass for new files against a fixture provider. Automatic sync, transfers from the desktop, and the history browser are not wired yet.

## Run locally

Install [Bazelisk](https://github.com/bazelbuild/bazelisk) as `bazel` (or substitute `bazelisk` below). It reads `.bazelversion`; Bazel provisions the Go SDK from the version in `go.mod`. Linux needs GTK 3 and an OpenGL driver; on Debian 12 the GTK runtime is `libgtk-3-0`. No Node.js, webview, or backend server is needed.

```sh
bazel run //:kasane
bazel test //...
```

`bazel build //:kasane` compiles the executable. MyGO's host tooling handles desktop packaging separately: with Go installed, `go tool mygo build` writes platform packages under `build/`. For Go-only development, `go run .`, `go test ./...`, and `go vet ./...` remain available. Linux is verified end to end; macOS and Windows are build-verified and covered by the CI core test matrix. See [supported platforms](docs/platforms.md).

Google Drive onboarding opens the system browser to sign in, then lets you choose a folder Kasane created or create a new one. To enable sign-in in a source build, see [Google Drive build configuration](docs/google-drive.md#configure-a-development-or-release-build). End users do not need a Google Cloud project or OAuth credentials of their own.

Run the first sync round trip without an account using `go test ./internal/sync -run '^TestSyncNewFiles' -v`. The scenario uses temporary local files, a disk-backed journal, and an in-memory provider. This slice only creates new files, and uploads require an existing remote parent folder. It does not overwrite or delete files or automatically replay an unfinished journal from a previous pass.

When changing dependencies, update `go.mod` and `go.sum` with `go mod tidy`, then run `bazel mod tidy`. Run `bazel run //:gazelle` after adding or moving Go files, and review the generated BUILD and lockfile changes.

## Develop in an Amp orb

[`.agents/setup`](.agents/setup) installs pinned Bazelisk, the host Go toolchain for MyGO packaging, and native Linux prerequisites. It is safe to rerun. Amp runs it for new project orbs once the file lands on the default branch. There is no resume hook: Kasane has no services or credentials to restore. The [roadmap](https://github.com/SyahrulBhudiF/Kasane/issues/11) tracks the unimplemented product flows and their release gates.

- [MyGO maintenance](.agents/skills/mygo-maintenance/SKILL.md): how to write native views and handle state, input, and threading.
- [Kasane verification](.agents/skills/verifying-kasane/SKILL.md): headless tests, native window smoke checks, and screenshot evidence.
- [Data Oriented Object conventions](.agents/AGENTS.md): how to organize Go state, operations, and provider boundaries.
- [Storage provider design](docs/storage-providers.md): the implemented provider contract, deterministic fixture, and shared contract suite for Drive and other storage.
- [Local inventory and watcher](docs/local-inventory.md): path rules, root fingerprints, batch semantics, and watcher repair behavior.
- [Reconciliation planner](docs/reconciliation.md): the decision table, conflict resolution, and deterministic transfer actions.
- [Durable sync executor](docs/executor.md): queue states, staged downloads, resumable uploads, retries, pause/resume, and recovery.
- [Snapshots and restore](docs/history.md): immutable manifests, content-addressed blobs, comparison, previewed restores, and retention.
- [Google Drive adapter](docs/google-drive.md): installed-app OAuth, OS keyring connection flow, `drive.file` scope, change feed, resumable creates, unsupported objects, and blocked unsafe writes.
- [Local data and privacy](docs/privacy.md): stored data, credential binding, path containment, network destinations, and redacted diagnostics.
- [Supported platforms](docs/platforms.md): Linux, macOS, and Windows behavior, cross-build commands, and verification status.
