# Supported platforms

Kasane is a native MyGO desktop app. The same Go code targets Linux, macOS, and
Windows; there is no webview and no platform-specific server.

| Platform | Window backend | Credential store | Browser opener | Build | Runtime |
| --- | --- | --- | --- | --- | --- |
| Linux x86_64 / arm64 | GTK 4.14 + Vulkan/OpenGL | Secret Service | `xdg-open` | verified | headless tests; native GTK4 smoke in CI |
| macOS arm64 / x86_64 | Cocoa | Keychain | `open` | cross-build verified | pending a real Mac |
| Windows x86_64 / arm64 | Win32 | Credential Manager | `rundll32` | cross-build verified | pending a real Windows machine |

The GitHub Actions workflow builds on all three operating systems, runs the
core packages (`internal/...`) on each, and runs the full native test suite on
Linux. A green build is not a substitute for checking the window, keyring, and
file dialogs on a real macOS or Windows machine; those checks remain release
gates. The packaged Linux run and the remaining gates are recorded in
[release evidence](release-evidence.md).

PDF preview uses a bundled PDFium shared library: Linux x86_64/arm64, macOS
universal, and Windows x86_64/arm64. It is loaded with `purego`, so builds stay
`CGO_ENABLED=0`; the library is embedded per platform and extracted to the
user cache on first use.

## Platform behavior

### Linux

- Requires GTK 4.14 or later and a Vulkan or OpenGL driver. `.agents/setup`
  installs the runtime packages for orbs.
- The optional tray uses MyGO 1.0's D-Bus tray host; it needs a desktop that shows tray icons. Settings still provides sync controls without a tray. If you hide the window and cannot see the icon, launch Kasane again to reopen the existing window.
- The keyring needs a running Secret Service (GNOME Keyring, KWallet, or an
  equivalent). Headless sessions may not provide one; Kasane shows the keyring
  error and does not write a plaintext token.
- File modes are enforced: settings and journals `0600`, state directories
  `0700`.
- Case-sensitive filesystems are the common case. A case collision is detected
  and makes the scan partial.

### macOS

- Built with the Cocoa backend; no Xcode project is required for a Go build.
- Keychain may prompt for access on first use.
- The default filesystem is usually case-insensitive. Two paths that differ
  only by case are reported as a collision rather than mapped to one file.
- POSIX file modes apply, subject to the user's umask and ACLs.

### Windows

- Built with the Win32 backend. The OAuth browser opener uses `rundll32`.
- Credential Manager stores the keyring entry for the current user.
- POSIX `0600`/`0700` modes are not meaningful; files inherit the user
  profile's ACLs. Do not claim world-readable protection based on mode bits.
- Paths are case-insensitive by default; the scanner reports case collisions.
- The planner rejects Windows device names, stream syntax, trailing dots or
  spaces, and the download staging prefix on every platform. A provider name
  that cannot be represented safely is skipped or surfaced as a conflict,
  never written outside the root.
- Root fingerprints are empty on Windows because the portable file identity is
  unavailable; the running watcher still uses `os.SameFile` to detect a
  replaced root.

## Cross-build

These commands are run in CI and can be run locally:

```sh
GOOS=linux   GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin  GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build ./...
```

Packaging with `go tool mygo build` is done on the target operating system. The
result is written under `build/` as configured in `mygo.json`; a cross-compiled
binary is build evidence, not a packaged release.

## Known platform limits

- Case-folded and Unicode-normalized collisions are detected across local and
  remote observations. Live provider names still need runtime coverage on a
  real account.
- macOS and Windows keyring, window, and packaging behavior have not been run in
  the Linux development orb. The macOS satellite attempt was blocked by account
  credits; Windows has no runner.
- Native close/quit, sleep/wake, dialogs, and session-end behavior on macOS and
  Windows remain release evidence; see [desktop lifecycle](lifecycle.md) and the
  release gate in issue #13.
