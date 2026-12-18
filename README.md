# Kasane

Kasane is a native, local-first desktop app for syncing folders with Google Drive and keeping recoverable local file history. It is built in Go with [MyGO](https://github.com/egoist/mygo), with no Electron, webview, or backend server, and keeps OAuth tokens in your OS keyring.

![Kasane overview](docs/assets/overview.png)

## Features

- Sync one or more local folders with one or more Google Drive accounts (`drive.file` scope), creating nested folders automatically without silently overwriting or deleting existing files.
- Checkpoint transfers to a local journal that survives restarts and offline drops, reconciles visible copies already on Drive, and pauses with a clear warning when Drive storage is full.
- Browse synced folders in Grid or List view with search and filters, preview images, PDFs, and text inline, edit text files, rename across local and Drive, or move local copies to Trash.
- Keep local versioned history with automatic post-sync snapshots, manual named snapshots, inline text diffs, and previewed restores backed by a safety snapshot.
- Configure sync direction per folder (**Both ways**, **Computer to Google Drive**, or **Google Drive to computer**), exclude rules, or turn off sync independently.
- Run as a native desktop app with system tray support, persisted recent activity, and System, Light, and Dark themes.

## Screenshots

| Folder browser and inline preview | Local history and diffs |
| --- | --- |
| ![Folder browser with side preview](docs/assets/folder-browser.png) | ![History timeline with inline diff](docs/assets/history.png) |

![Kasane in dark mode](docs/assets/dark-mode.png)

## Install

Download prebuilt packages from [GitHub Releases](https://github.com/SyahrulBhudiF/Kasane/releases):

| Platform | Packages |
| --- | --- |
| Linux | `.deb`, `.rpm`, `.tar.gz` (with `install.sh`) |
| Windows | Installer `.exe` and portable `.exe` |
| macOS | `.dmg` and universal `.zip` |

Installations from `.tar.gz`, `.dmg`, and Windows builds support signed self-updates (**Settings → Updates**); `.deb` and `.rpm` installs update through your package manager.

## Build from source

Install [Bazelisk](https://github.com/bazelbuild/bazelisk) as `bazel` (it reads `.bazelversion` and provisions Go from `go.mod`). Linux requires GTK 4.14 or later and a Vulkan or OpenGL driver.

```sh
bazel run //:kasane
bazel test //...
```

Plain Go commands (`go run .`, `go test ./...`, `go vet ./...`) also work. To build release packages locally, run `go tool mygo build` (writes installers under `build/`).

For Google sign-in in a source build, set `KASANE_GOOGLE_CLIENT_ID` and `KASANE_GOOGLE_CLIENT_SECRET` (or embed them via `-ldflags`); see [Google Drive setup](docs/google-drive.md#configure-a-development-or-release-build). End users of release builds do not need their own OAuth credentials.

After changing Go files or dependencies, run `go mod tidy`, `bazel mod tidy`, and `bazel run //:gazelle`.

## Documentation

- [Quickstart](docs/quickstart.md) covers connecting Drive, pairing folders, and restoring files.
- [Recovery](docs/recovery.md) and [Troubleshooting](docs/troubleshooting.md) cover offline retries, quota warnings, conflicts, and state paths.
- [Privacy](docs/privacy.md) documents local files, credential storage, and network destinations.
- [Google Drive](docs/google-drive.md) and [WebDAV](docs/webdav.md) describe provider behavior and capability limits.
- [Supported platforms](docs/platforms.md) and [Updates](docs/updates.md) cover the platform matrix and signed releases.
- [Storage providers](docs/storage-providers.md), [reconciliation](docs/reconciliation.md), [executor](docs/executor.md), and [history](docs/history.md) document the sync architecture.
