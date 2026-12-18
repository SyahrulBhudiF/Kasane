# Troubleshooting and privacy

This guide covers what Kasane stores, where it sends data, how to read an error, and which actions are destructive. It is for the shipped foreground app: no Kasane account or hosted backend is involved.

## State locations

| Data | Location | Notes |
| --- | --- | --- |
| Connection settings | `os.UserConfigDir()/kasane/connection.json` | Provider, OAuth client ID, root ID/name; no token or secret |
| OAuth token | OS keyring `dev.kasane.drive` / `oauth` | Keychain, Credential Manager, or Secret Service; no plaintext fallback |
| Folder and rules | `os.UserConfigDir()/kasane/sync/config.json` | Selected local path, pair ID, include/ignore rules |
| Pending queue | `os.UserConfigDir()/kasane/sync/<pair-id>.json` | JSON checkpoint plus transfer updates while sync runs; contains pending actions, last synced versions, retry state, and opaque upload-session tokens |
| History | `os.UserConfigDir()/kasane/history/<pair-id>/` | Immutable manifests, index, content-addressed blobs |
| Conflict copies | Beside the original inside the selected folder | Preserved local or remote bytes; never deleted automatically |
| Activity list | `os.UserConfigDir()/kasane/activity.json` | Last 20 activity entries; survives quit and updates; cleared on disconnect |
| Crash log | `os.UserCacheDir()/kasane/crash.log` | Panic and goroutine stacks; never uploaded |
| Diagnostics | Clipboard only when you select **Copy diagnostics** | Sanitized report; not persisted |

`os.UserConfigDir()` is `~/.config` on Linux, `~/Library/Application Support` on macOS, and `%AppData%` on Windows. The state directories are created with owner-only permissions; files are `0600` where POSIX modes apply.

## Diagnostics

**Settings** → **Copy diagnostics** copies the provider, status, an opaque root hash, credential source, and error category. It never includes tokens, client credentials, root names, file paths, provider IDs, upload sessions, or file contents. Paste it into a support note only after reviewing it.

**Settings → Download log** saves the local event log through the native save
dialog. The log records important connection, sync, update, and file-action
events, including errors, with URLs and token-like strings redacted. It stays
on this device until the user exports it.

Kasane writes only the local event log described above. A crash may print a
stack containing source paths to stderr or the crash log; it is local and never
uploaded.

## Network destinations

| Destination | Purpose | When |
| --- | --- | --- |
| `accounts.google.com` | Google sign-in | You select **Continue with Google** |
| `oauth2.googleapis.com` | Code exchange, token refresh, revocation | Connect, refresh, disconnect |
| `www.googleapis.com` | Drive metadata, listings, downloads, uploads | While Kasane is open and connected, including the 10-second foreground poll, and during transfers |
| `github.com` | Signed release metadata and update downloads | At launch, when Settings → Updates is opened, and while installing an update |
| `objects.githubusercontent.com`, `release-assets.githubusercontent.com` | Signed update archives and deltas | While installing an update |

There is no analytics, telemetry, crash upload, or Kasane relay. Update checks
request release metadata only; they send no file contents, paths, tokens, or
account information. The system browser is used for authorization; the loopback
listener binds only to `127.0.0.1`.

## What enters cloud storage

Only files in the selected folder are uploaded. The automatic loop reads listings and metadata; when a timestamp or file identity changes, it may read the file bytes to confirm the content is unchanged before deciding. **Check files** is read-only until you confirm. Downloads are written locally. History stays local. The provider's own access control, encryption, trash, and versioning rules apply to remote objects.

## Destructive actions

- **Disconnect** revokes the token when possible and removes the saved connection. It does not delete local files, the folder selection, the pending queue, or History.
- **Restore** replaces a current file only after a preview and an explicit confirmation. A safety snapshot is taken first; files added after the snapshot are left unchanged.
- **Remove local app data** is manual (see [recovery](recovery.md#remove-local-app-data)). Deleting the History directory or journal is permanent.
- Kasane does not delete a Drive file during review. Keep my copy and Keep both copies are disabled on Drive because it has no documented conditional update/delete.

## Supported matrix

| Platform | Build | Native runtime |
| --- | --- | --- |
| Linux x86_64 / arm64 | verified | headless tests; native GTK4 smoke in CI |
| macOS arm64 / x86_64 | cross-build verified in CI | pending a real Mac |
| Windows x86_64 / arm64 | cross-build verified in CI | pending a real Windows machine |

| Provider | Status |
| --- | --- |
| Google Drive (`drive.file`) | Adapter and fixture contract verified; live-account release check pending |
| WebDAV | Not supported yet |
| Other providers | Not supported |

## Common symptoms

**"Google sign-in isn't configured in this build."** The source build has no OAuth client. Follow [Google Drive build configuration](google-drive.md#configure-a-development-or-release-build).

**Keyring blocked.** The OS credential store is unavailable. Start the Secret Service/Keychain/Credential Manager; Kasane will not fall back to plaintext. Unlock the login keyring and retry.

**"Reconnect Google Drive."** The token expired, was revoked, or no longer matches the saved client/root. Reconnect with the same account and folder.

**"The connected Drive folder is no longer accessible."** The folder was moved, unshared, or deleted, or the account lost access. Check it in Drive, then reconnect.

**"The local folder is no longer available."** The folder was moved or replaced. Open **Folders**, select **Change folder**, and choose it again; a replaced directory is not treated as the old one.

**"This pair has unfinished transfers."** A previous pass stopped before the queue was cleared. The automatic loop resumes revalidated work; if it stays blocked, use **Check files** or **Resume transfers** on Overview.

**"The folders changed after preview."** This only applies to the advanced **Check files** flow. A file or folder changed between review and transfer; nothing was transferred from the stale plan. Check again.

**"A local file changed during the transfer."** The executor rechecked a precondition and stopped that item. The automatic loop retries safely; nothing was replaced.

**History content is unavailable or damaged.** A snapshot blob is missing or corrupt. The store refuses that snapshot rather than restoring partial content. Delete the damaged History directory only if you accept losing that recovery data.

**PDF preview is blank or unavailable.** The bundled PDFium library could not
render the first page. Use **Open in default app**; the PDF is not uploaded
for preview.

**"Waiting to sync."** Kasane is offline or Drive is temporarily unavailable. It retries while the app stays open. Check the connection; if it says **Reconnect Google Drive**, sign in again.

**Drive shows duplicate names or a Workspace file is missing.** Duplicate remote names are conflicts, not a silent merge. Workspace documents, shortcuts, symlinks, and special files are skipped; export or replace them with ordinary files if they must sync.

## Platform limits

- macOS and Windows keyring, window, dialog, sleep/wake, and close/quit behavior have not been run in the Linux development orb. Cross-builds are not runtime proof.
- Linux keyring requires a running Secret Service; a headless session may show the blocked state.
- Windows does not expose POSIX modes; files inherit profile ACLs. Do not infer protection from `0600`.
- Root fingerprints are empty on Windows; the running watcher still uses `os.SameFile`.
- The desktop does not run History pruning yet; snapshots remain until manually removed.
- No background/tray/launch-at-login mode is shipped. Closing Kasane stops sync; pending work is saved for the next launch.
