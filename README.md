# Kasane

Kasane is a local-first desktop app in development for syncing ordinary folders with storage you control and keeping a recoverable file history. The v0.2.6 native UI uses MyGO 1.0 signal-backed state: the view runs once, and an idle frame updates bindings in about 5 µs without allocating. The native MyGO app connects Google Drive through the system browser and keeps the token in the OS keyring. Pair each folder on your computer with its own Drive folder, then add photos and other files as usual. On desktops with a system tray, closing the window keeps sync running. Choose **Quit Kasane** from the tray to exit. **Check files** shows conflicts and files left untouched without blocking sync for unrelated files.

## What it looks like

![Kasane folder library](docs/assets/kasane-folders.png)

| Grid view | List view |
| --- | --- |
| ![Browsing a synced folder in Grid view](docs/assets/kasane-folder-grid.png) | ![Browsing the same folder in List view](docs/assets/kasane-folder-list.png) |

![Folder settings with sync direction and history](docs/assets/kasane-folder-settings.png)

![Adding a second folder pair](docs/assets/kasane-multiple-folders.png)

![Pause and resume from the system tray](docs/assets/kasane-tray.png)

![Browsing folders in Kasane](docs/assets/kasane-folder-browse.gif)

The clip is also available as [a 14-second WebM video](docs/assets/kasane-folder-browse.webm).

## Run locally

Install [Bazelisk](https://github.com/bazelbuild/bazelisk) as `bazel` (or substitute `bazelisk` below). It reads `.bazelversion`; Bazel provisions the Go SDK from the version in `go.mod`. Linux needs GTK 4.14 or later and a Vulkan or OpenGL driver; on Debian 12 the GTK runtime is `libgtk-4-1`. No Node.js, webview, or backend server is needed.

```sh
bazel run //:kasane
bazel test //...
```

`bazel build //:kasane` compiles the executable. MyGO's host tooling handles desktop packaging separately: with Go installed, `go tool mygo build` writes platform packages under `build/`. For Go-only development, `go run .`, `go test ./...`, and `go vet ./...` remain available. Linux is verified end to end; macOS and Windows are build-verified and covered by the CI core test matrix. See [supported platforms](docs/platforms.md).

Google Drive onboarding opens the system browser to sign in, then lets you choose a folder Kasane created or create a new one. To enable sign-in in a source build, create a **Desktop app** OAuth client in Google Cloud, enable the Drive API, configure the consent screen with `https://www.googleapis.com/auth/drive.file`, and add yourself as a test user. Then set `KASANE_GOOGLE_CLIENT_ID` and `KASANE_GOOGLE_CLIENT_SECRET`, or embed them with `-ldflags`; see [Google Drive build configuration](docs/google-drive.md#configure-a-development-or-release-build). End users do not need a Google Cloud project or OAuth credentials of their own.

After connecting, choose **Choose folder**. Use **Add another folder** to match another local folder with an existing Kasane-managed Drive folder or create a new one. **Folders** opens a local browser with **Grid view**, **List view**, search, and filters. Drop files onto the browser or choose **Add file here** to copy them into the current folder; duplicate names get a numbered copy. Click a file to open the side preview: text files can be edited and saved, images and the first page of PDFs render inline, **Edit name** renames the local file and its Drive copy, and **Move to Trash** removes only the local copy. **Folder settings** holds the sync direction, Drive link, file filters, history, review actions, and **Turn off sync**. Choose **Both ways**, **Computer to Google Drive**, or **Google Drive to computer** for each pair. Sync creates new files automatically; it does not overwrite or delete files in the background. For uploads from a subfolder, its matching remote parent must already exist. Drive only exposes items accessible under the `drive.file` permission.

Quitting during a pass saves the queue before the app exits. On the next launch, Kasane rechecks saved transfers and resumes safe work in the background. A second launch focuses the existing window instead of starting another worker.

Conflict choices are capability-aware. **Keep Drive copy** saves the local bytes under a `name.conflict-<hash>` name before downloading the remote version, so it works with Google Drive. **Keep my copy** and **Keep both copies** need a provider-enforced conditional remote write; Google Drive does not offer one, so those choices are disabled there and the file must be resolved in Drive. The desktop does not delete a remote file during review; do that in Drive if it is what you want.

**History** lists automatic snapshots after successful transfers and resolutions plus named snapshots from **Snapshot now**. **Compare with previous** shows added, modified, and removed paths; text diffs are bounded, while binary content shows metadata only. **Restore** previews creates, replacements, and files added later that stay untouched, saves a safety snapshot before writing, and records the restored state as another snapshot. Cancelling a preview writes nothing.

Run the first sync round trip without an account using `go test ./internal/sync -run '^TestSyncNewFiles' -v`. The scenario uses temporary local files, a disk-backed journal, and an in-memory provider. The automatic pass only creates new files, and uploads require an existing remote parent folder. Conflict resolution is a separate reviewed pass: it preserves local bytes as a conflict copy before a local replacement, and replaces remote bytes only when the provider supports `ConditionalUpdate`. Kasane never automatically retries a write whose outcome it cannot verify.

When changing dependencies, update `go.mod` and `go.sum` with `go mod tidy`, then run `bazel mod tidy`. Run `bazel run //:gazelle` after adding or moving Go files, and review the generated BUILD and lockfile changes.

## Build installable packages

`go tool mygo build` writes production packages under `build/`:

| Platform | Artifacts |
| --- | --- |
| Linux | `.deb`, `.rpm`, `.tar.gz` with `install.sh`, and a PKGBUILD |
| Windows | portable `.exe` and an NSIS `-setup-<version>-<arch>.exe` installer |
| macOS | `Kasane.app` and a `.dmg` disk image |

The **Packages** GitHub Actions workflow builds all three platforms on every push to `main`, on `v*` tags, and on manual runs. Each run keeps the installers under **Actions → Packages → Artifacts**. Pushing a `v*` tag also creates a **GitHub Release** with the Linux, Windows, and macOS files attached. To make Google sign-in work in those builds, add repository secrets `KASANE_GOOGLE_CLIENT_ID` and `KASANE_GOOGLE_CLIENT_SECRET`; the workflow passes them through `MYGO_LDFLAGS`. Without the secrets, packages still build but sign-in stays disabled.

## Updates and offline work

Kasane checks GitHub Releases at launch and again when you open **Settings → Updates**. When a newer signed version exists, Overview shows it; **Install and restart** stops the sync workers at a checkpoint, replaces the app, and relaunches. Builds installed from the Linux `.tar.gz`, the macOS `.dmg`, or the Windows portable/installer package can update themselves; Debian and RPM installs are updated by the package manager.

Updates are signed with an Ed25519 key. The public key lives in `mygo.json`; the CI secret `MYGO_UPDATER_PRIVATE_KEY` holds the private key. Back it up: losing it means installed apps cannot accept future updates.

If the network drops, Kasane keeps watching both sides and retries every 10 seconds. Files added locally while offline upload after recovery, and files added in Drive while offline download after recovery, without restarting the app.

Choose **System**, **Light**, or **Dark** under **Settings → Appearance**; the choice is saved locally.

Important connection, sync, update, and file-action events are written to a
local log with URLs and tokens redacted. **Settings → Download log** exports it
through the native save dialog.

## Develop in an Amp orb

[`.agents/setup`](.agents/setup) installs pinned Bazelisk, the host Go toolchain for MyGO packaging, and native Linux prerequisites. It is safe to rerun. Amp runs it for new project orbs once the file lands on the default branch. There is no resume hook: Kasane has no services or credentials to restore. The [roadmap](https://github.com/SyahrulBhudiF/Kasane/issues/11) tracks the unimplemented product flows and their release gates.

- [Quickstart](docs/quickstart.md): install, connect, choose a folder, automatic sync, History, and disconnect.
- [Recovery recipes](docs/recovery.md): offline retry, wrong account, missing root, quota, conflicts, restores, pending work, and removing data.
- [Troubleshooting and privacy](docs/troubleshooting.md): state locations, diagnostics, network destinations, destructive actions, and the supported matrix.
- [MyGO maintenance](.agents/skills/mygo-maintenance/SKILL.md): how to write native views and handle state, input, and threading.
- [Native design system](docs/design-system.md): shared tokens and components, light/dark treatment, focus and status conventions, and the review fixture.
- [Kasane verification](.agents/skills/verifying-kasane/SKILL.md): headless tests, native window smoke checks, and screenshot evidence.
- [Data Oriented Object conventions](.agents/AGENTS.md): how to organize Go state, operations, and provider boundaries.
- [Storage provider design](docs/storage-providers.md): the implemented provider contract, deterministic fixture, and shared contract suite for Drive and other storage.
- [Local inventory and watcher](docs/local-inventory.md): path rules, root fingerprints, batch semantics, and watcher repair behavior.
- [Reconciliation planner](docs/reconciliation.md): the decision table, conflict resolution, and deterministic transfer actions.
- [Durable sync executor](docs/executor.md): queue states, staged downloads, resumable uploads, retries, pause/resume, and recovery.
- [Desktop lifecycle](docs/lifecycle.md): foreground close/quit semantics, checkpointing, pending resume, single-instance ownership, and platform evidence.
- [Snapshots and restore](docs/history.md): immutable manifests, content-addressed blobs, the native timeline and bounded comparison, previewed restores, and retention.
- [Google Drive adapter](docs/google-drive.md): installed-app OAuth, OS keyring connection flow, `drive.file` scope, change feed, resumable creates, unsupported objects, and blocked unsafe writes.
- [WebDAV adapter](docs/webdav.md): collection-relative paths, strong-ETag conditional writes, full-listing fallback, unique-name behavior, and the live-server checklist.
- [Local data and privacy](docs/privacy.md): stored data, credential binding, path containment, network destinations, and redacted diagnostics.
- [Supported platforms](docs/platforms.md): Linux, macOS, and Windows behavior, cross-build commands, and verification status.
- [Release evidence](docs/release-evidence.md): the fixture journey, packaged Linux run and measurements, and the remaining live-provider and OS gates.
- [Updates and offline work](docs/updates.md): signed GitHub Releases, the update key, self-updating installs, and retry behavior.
- [Performance](docs/performance.md): benchmark method, before/after planner and folder-browser results, startup/RSS, and bundle sizes.
- [Release checklist](docs/release-checklist.md): install, upgrade, restart, conflict, restore, privacy, footprint, signing, and go/no-go checks.
