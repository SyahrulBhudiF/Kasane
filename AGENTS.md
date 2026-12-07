# Kasane

- Follow the project-wide [Data Oriented Object rules](.agents/AGENTS.md) when writing Go code. Keep sync and history logic independent of MyGO and provider SDKs.
- Respect the [package boundaries](docs/storage-providers.md#package-boundaries): `internal/storage` is the innermost contract; `internal/sync` depends on it, provider adapters implement it, and only the composition layer wires them together. `internal/history` is local-only and independent of providers and the executor. Production code never imports `internal/storage/fixture` or `internal/storage/storagetest`.
- Build desktop views with native MyGO (`ui.View`), not a webview. Load the `mygo-maintenance` skill for view changes and `verifying-kasane` for application verification.
- Provider adapters must never blind-overwrite or blind-delete. Google Drive has no documented conditional update/delete, so its adapter returns `ErrUnsupported`; keep unsupported Workspace/shortcut objects explicit and keep OAuth tokens in the OS credential store.
- Treat [the local data and privacy boundary](docs/privacy.md) as a requirement: no plaintext credential fallback, no telemetry, no tokens/session URLs/file payloads in settings, logs, or diagnostics. Bind stored credentials to their connection and support Linux, macOS, and Windows.
- Run `bazel test //...` and `go vet ./...`. Regenerate BUILD targets with Gazelle when Go files change packages, and keep Bzlmod in sync with `go.mod`; see the README. On Linux orbs, `.agents/setup` installs Bazelisk, Go, and the native prerequisites.
- Author commits as Syahrul Bhudi Ferdiansyah <syahrul4w@gmail.com>. Do not write an Amp `Co-authored-by` trailer; Amp adds its own when enabled.
- Use Conventional Commits (for example, `feat(sync): ...`).
