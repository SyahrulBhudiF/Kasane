# Kasane

- Follow the project-wide [Data Oriented Object rules](.agents/AGENTS.md) when writing Go code. Keep sync and history logic independent of MyGO and provider SDKs.
- Build desktop views with native MyGO (`ui.View`), not a webview. Load the `mygo-maintenance` skill for view changes and `verifying-kasane` for application verification.
- Run `bazel test //...` and `go vet ./...`. Regenerate BUILD targets with Gazelle when Go files change packages, and keep Bzlmod in sync with `go.mod`; see the README. On Linux orbs, `.agents/setup` installs Bazelisk, Go, and the native prerequisites.
- Use Conventional Commits (for example, `feat(sync): ...`).
