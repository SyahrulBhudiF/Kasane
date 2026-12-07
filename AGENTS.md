# Kasane

- Follow the project-wide [Data Oriented Object rules](.agents/AGENTS.md) when writing Go code. Keep sync and history logic independent of MyGO and provider SDKs.
- Build desktop views with native MyGO (`ui.View`), not a webview. Load the `mygo-maintenance` skill for view changes and `verifying-kasane` for application verification.
- Run `go test ./...` and `go vet ./...`. On Linux orbs, `.agents/setup` installs the pinned toolchain and native prerequisites. Verify visual changes with the native smoke script and inspect its capture.
- Use Conventional Commits (for example, `feat(sync): ...`).
