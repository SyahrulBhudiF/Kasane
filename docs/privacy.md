# Local data, credentials, and privacy

Kasane is local-first. It has no Kasane-hosted backend, no telemetry, and no
diagnostic upload. Connecting a provider is consent to sync the selected root,
not to read unrelated files or send them anywhere else.

## What Kasane stores

| Data | Location | Permissions | Contents | Removed by |
| --- | --- | --- | --- | --- |
| Connection settings | `os.UserConfigDir()/kasane/connection.json` | file `0600`, parent `0700` | provider, account IDs, display email/name, OAuth client ID, Drive root ID/name, optional Drive ID | Disconnect removes that account from settings; deleting the file removes all accounts |
| OAuth credential | OS keyring: service `dev.kasane.drive`, accounts `oauth` and `oauth-<account-id>` | OS keyring policy | per-account access/refresh token, expiry, scope, and connection binding (account ID, client ID, legacy client secret, root ID) | Disconnect revokes and deletes only that account's entry |
| Sync configuration | `os.UserConfigDir()/kasane/sync/config.json`, outside the selected root | file `0600`, parent `0700` | selected root path, account ID, pair ID, remote folder ID/name, include/exclude rules | Replacing the folder; deleting the state directory. Disconnect does not remove it. |
| Executor journal | `os.UserConfigDir()/kasane/sync/`, outside the selected root | file `0600`, parent `0700` | queued actions, relative paths, baseline, retry state, completed dependency IDs, opaque resumable-upload token | Completed entries leave the queue; the baseline and any unfinished work remain after disconnect |
| Staged downloads | beside the destination, inside the selected root | file `0600` | temporary bytes for one download | Renamed into place or removed on failure/restart recovery |
| Conflict copies | beside the original, inside the selected root | file `0600` | the preserved local or remote bytes from a conflict resolution | The user deletes the conflict copy; Kasane never removes it automatically |
| Activity list | `os.UserConfigDir()/kasane/activity.json` | file `0600`, parent `0700` | the latest 20 activity summaries and timestamps | Older entries roll off; disconnect clears the list. Never uploaded. |
| History | `os.UserConfigDir()/kasane/history/<pair-id>/`, outside the selected root | directories `0700`, files `0600` | immutable manifests, an index, and content-addressed blobs of selected files | Deleting the history directory explicitly; never by disconnect. No delete action is in the UI yet. |
| Diagnostics | clipboard only, when the user clicks **Copy diagnostics** | user-controlled | provider, status, opaque root hash, credential source, error category | Nothing persisted |
| Event log | `os.UserConfigDir()/kasane/logs/kasane.log`, outside the selected root | file `0600`, parent `0700` | timestamps, connection and sync events, and error messages with URLs and token-like strings redacted | Deleting the log file; **Download log** writes a copy only when the user chooses |
| Crash log | MyGO's app logs directory before startup, then `os.UserCacheDir()/kasane/crash.log` | MyGO `0644`, Kasane `0600` | panic and goroutine stacks, including source paths | Deleting the file; never uploaded |

`os.UserConfigDir()` is `~/.config` on Linux, `~/Library/Application Support` on
macOS, and `%AppData%` on Windows. Kasane never writes tokens, authorization
codes, upload session URLs, or file contents into `connection.json`, logs, or a
diagnostic report.

PDF preview uses the bundled PDFium library. Kasane reads the PDF bytes from
the local file and renders them in the app; it does not upload the PDF for
preview. The library is extracted to
`os.UserCacheDir()/kasane/pdfium/<version>/` on first use and loaded without
cgo.

The OS keyring is macOS Keychain, Windows Credential Manager, or Linux Secret
Service (GNOME Keyring or KWallet). If it is unavailable, Kasane shows a blocked
state and does not fall back to a plaintext credential file.

## Credential binding and scopes

Kasane requests only `https://www.googleapis.com/auth/drive.file`. It can access
files it creates and files the user explicitly grants, not the whole Drive. It
does not request the restricted `drive` scope.

A stored credential is bound to one provider, OAuth client ID, and Drive root
ID. On startup, a token whose binding does not match the saved connection is
ignored and the app asks the user to reconnect. A token therefore cannot be
silently reused after the root or OAuth client changes. Refreshing a token
preserves its binding.

Older builds could save a desktop client secret in `connection.json`. On the
first start after upgrading, Kasane moves that secret into the keyring entry,
rewrites the settings without it, and never writes a client secret to settings
again. A desktop client secret is public by OAuth design, but it is still kept
out of the settings file. If the keyring is unavailable during that migration,
the app stays blocked and the legacy file is left untouched until migration can
complete; it is never used as a fallback for a new connection.

Disconnect revokes the grant at Google when possible, deletes the keyring entry,
and clears the saved connection. If revocation fails, Kasane still disconnects
locally and tells the user to revoke access in their Google Account. Local
files, sync state, and history are not deleted by disconnect. Deleting recovery
history is a separate action and is never implied by removing an account.

## Path containment

Local scans and transfers use `os.Root`, which refuses paths that escape the
selected root even through a symlink. Relative paths reject absolute paths,
parent segments, and NUL bytes. Symbolic links and special files are skipped
with a visible problem; unreadable directories make a scan partial. A partial or
unavailable scan never becomes a confirmed deletion.

State and history directories are rejected when they are inside the selected
root. Overlapping roots are rejected. Two local names that differ only by case
make the scan partial instead of silently mapping two objects onto one path.
The planner does not clean or rewrite provider names. Transfer paths must be
literal relative components: Windows device names, stream syntax, trailing
dots or spaces, and the `.kasane-download-` staging prefix are unsupported on
every platform. Case-folded and canonically equivalent Unicode spellings are
checked across both sides, including ancestor directories. Ambiguous paths
are skipped without blocking unrelated files. Exact duplicate remote names
remain conflicts, and their children are not transferred. Rename ambiguous
objects on the source side before retrying.

The executor checks the path again before transfer and before publishing a
download. A parent that is now a symbolic link or a non-directory blocks the
transfer rather than redirecting it. An unexpected file at the staging name
blocks the download instead of being removed.

## Network destinations

| Destination | Purpose | When |
| --- | --- | --- |
| `accounts.google.com` | Google authorization page | User starts sign-in |
| `oauth2.googleapis.com` | Code exchange, token refresh, revocation | Connect, refresh, disconnect |
| `www.googleapis.com` | Drive metadata, listing, downloads, uploads | While Kasane is open and connected (foreground watcher and 10-second poll) and during transfers |
| `drive.google.com` | Drive storage page in your browser | You select **Manage Drive storage** |
| `github.com` | Signed release metadata and update downloads | At launch, when Settings → Updates is opened, and while installing an update |
| `objects.githubusercontent.com`, `release-assets.githubusercontent.com` | Signed update archives and deltas | While installing an update |

No other destination is contacted. Update checks request only release metadata
for this platform; they never send file contents, paths, tokens, or account
information. There is no analytics, crash reporting, or Kasane relay. Sync
continues when the app is hidden to the tray and stops on close or quit. The
system browser is opened for authorization;
the loopback listener binds only to `127.0.0.1` on a random port.

## Logs and crash paths

Kasane writes one local event log for important connection, sync, update, and
file-action events, including errors. URLs and token-like strings are redacted;
the log never contains OAuth tokens, authorization codes, upload session URLs,
or file contents. **Settings → Download log** exports a copy through the native
save dialog. Fatal startup errors also go to stderr. A Go
panic may print a stack trace containing source paths to stderr; it does not
include OAuth tokens, upload session URLs, or file payloads, and Kasane does not
upload it.

MyGO's packaged launcher writes a `crash.log` in the app logs directory before
Kasane is ready. That file is created with mode `0644`. Once the window is ready,
Kasane calls `debug.SetCrashOutput` on `os.UserCacheDir()/kasane/crash.log` with
mode `0600`; later crashes go there. The early file may remain from a previous
launch and should be removed when clearing local data. Neither file is uploaded.
The **Copy diagnostics** report omits raw errors, root names, file paths,
provider IDs, client IDs, and all credential material.

## Verification

The repository checks the boundary at three levels:

- `TestFixtureProfileHasNoCredentialPayloadOrSessionURL` runs a fixture
  connection and transfer through the desktop wiring, then scans the settings,
  sync configuration, executor journal, and the owner-only crash file for
  fixture access/refresh tokens, a client secret, both file payloads, and
  resumable-session URLs. History is excluded because it intentionally stores
  selected file bytes for local restore. The same test checks owner-only
  permissions on the persisted profile.
- `TestDiagnosticsRedacted` checks the clipboard report and the visible
  **Copy diagnostics** action against token, root-name, provider-ID, path, and
  raw-error values. `TestConnectionConfigNeverWritesClientSecret` and the legacy
  migration test check that settings never retain a secret.
- `TestStoredTokenCannotBeReusedByAnotherConnection` rejects a stored credential
  for another provider, OAuth client, or root without changing it.
  `TestExecutorRejectsQueuedPathOutsideRoot`, the scan/planner collision tests,
  and the history restore tests cover malformed, absolute, parent, symlink,
  case, and Unicode paths. `TestSelectedFolderRejectsPrivateAppData` keeps the
  profile and cache out of the selectable sync roots.
- `TestDisconnectPreservesLocalDataAndHistory` and the keyring-failure tests
  cover disconnect and failed revocation. The visible disconnect copy is
  exercised by `TestDisconnectFlow` and `TestDisconnectKeyringFailureKeepsConnectionForRetry`.

The fixture scan cannot prove the live OS credential store. A real Linux
Secret Service, macOS Keychain, and Windows Credential Manager check, plus a
live Drive round trip and packaged-app journey, remain release evidence tracked
by [#10](https://github.com/SyahrulBhudiF/Kasane/issues/10) and
[#13](https://github.com/SyahrulBhudiF/Kasane/issues/13).

## Platform notes

- Linux: the keyring requires a running Secret Service. Headless sessions and
  some minimal desktops do not provide one; Kasane then shows the keyring error.
- macOS: Keychain may ask the user to allow access the first time.
- Windows: Credential Manager stores the entry for the current user.
- The native window and keyring behavior must be verified on each supported
  platform before release; a Linux-only check is not evidence for the others.
  See [supported platforms](platforms.md) for the build and test matrix.
