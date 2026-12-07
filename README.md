# Kasane

Kasane is a local-first desktop app in development for syncing ordinary folders with storage you control and keeping a recoverable file history. The current milestone is a native MyGO starter: it opens an honest empty Overview and does not ask for credentials, watch folders, or transfer files yet.

## Run locally

Install Go 1.27.3 or newer. Linux needs GTK 3 and an OpenGL driver; on Debian/Ubuntu the GTK runtime is `libgtk-3-0`. No Node.js, webview, or backend server is needed.

```sh
go run .
```

Run `go test ./...` and `go vet ./...` before submitting changes. `go tool mygo build` packages for the current platform; this starter has been checked on Linux only.

## Develop in an Amp orb

[`.agents/setup`](.agents/setup) installs the pinned Go toolchain and native Linux prerequisites and downloads the Go modules. It is safe to rerun. Amp runs it for new project orbs once the file lands on the default branch. There is no resume hook: Kasane has no services or credentials to restore.

- [MyGO maintenance](.agents/skills/mygo-maintenance/SKILL.md): how to write native views and handle state, input, and threading.
- [Kasane verification](.agents/skills/verifying-kasane/SKILL.md): headless tests, native window smoke checks, and screenshot evidence.
- [Data Oriented Object conventions](.agents/AGENTS.md): how to organize Go state, operations, and provider boundaries.
- [Storage provider design](docs/storage-providers.md): how the sync engine will support Drive and other storage without taking a dependency on their APIs.
