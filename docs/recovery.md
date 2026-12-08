# Recovery recipes

Use these recipes when a transfer fails, a folder moves, authorization expires, or a file is accidentally deleted. Kasane has no hosted recovery service; every step below uses local state, your provider, or the OS credential store. The normal flow is automatic; **Check files** is the advanced surface for conflicts, filters, and manual recovery.

## Offline or temporarily unavailable storage

**You see:** "Google Drive is temporarily unavailable. Check your connection and try Preview sync again." or a **waiting to retry** count during a transfer.

1. Check the network and wait for the retry window. Retryable transfers stay in the durable queue with bounded backoff.
2. Select **Pause** if you want to stop scheduling new work while you investigate. Running transfers finish to a checkpoint.
3. If the app closed, reopen it and choose **Resume transfers** on the **Pending transfers** card.
4. Do not delete the journal. It is the recovery record for the queue.

A blocked item means the executor could not verify the previous outcome. It is not replayed automatically; resume leaves it visible and blocked.

## Wrong Google account or expired authorization

**You see:** "Reconnect Google Drive", "needs authorization again", or a sign-in error.

1. Select **Reconnect** on **Overview** or in **Settings**.
2. Complete **Continue with Google** with the intended account.
3. Choose the saved Kasane folder or the exact folder you want.
4. If the wrong account is signed in, disconnect and sign in again. A stored credential is bound to its provider, OAuth client, and root; Kasane ignores a token that does not match the saved connection.

A new account does not gain access to the previous account's files. Local files, the saved folder, the journal, and History remain on this device.

## Local folder moved, renamed, or replaced

**You see:** "The local folder is no longer available" or "The folders changed after preview."

1. Reconnect the drive if needed.
2. Open **Folders**, select **Change folder**, and choose the folder's current location.
3. If you were reviewing changes, review again. Kasane refuses to treat a replaced directory as the old folder.
4. A pending queue tied to the old path is not resumed against a different directory.

## Drive is full, quota is exceeded, or the disk is full

**You see:** a retryable storage error, a blocked transfer, or an error while staging a download.

1. Free space in Google Drive or on the local disk.
2. Select **Resume transfers** to recheck the queue.
3. If the error persists, stop the pass and narrow the **Include** rules before previewing again.

Downloads are staged beside the destination and published with a rename or create-only link. A failed download never leaves a partial destination under the real name.

## A conflict

**You see:** a **Both changed** row and **Keep my copy**, **Keep Drive copy**, and **Keep both copies** buttons.

- **Keep Drive copy** copies your local file to `name.conflict-<hash>` before downloading the remote version. This works with Google Drive.
- **Keep my copy** and **Keep both copies** require a provider-enforced conditional remote write. Google Drive does not offer one, so these are disabled. Resolve the file in Drive, then check again.
- If the files changed after the preview, Kasane refuses the stale resolution and asks you to preview again.

## A deleted file or folder

1. Open **History**.
2. Select **Compare with previous** to find the removal, or locate the snapshot that still contains the file.
3. Select **Diff** to inspect a text version, or use the snapshot rows directly.
4. Select **Restore file** or **Restore folder** (or **Restore <snapshot>** for the whole snapshot).
5. Review the preview. **Create** means the path is missing, **Replace** means the current file differs, and **Leave unchanged** means a file added later will not be deleted.
6. Select **Restore** or **Restore and replace N**. **Cancel** writes nothing.

Kasane saves a safety snapshot before writing and a follow-up snapshot after the restore. A restore is a new local change; it does not rewrite the old snapshot. Restoring does not resurrect a remote deletion by itself. The restored overwrite reaches Drive when the update path is available; the local history record is immediate.

## Pending transfers after close or crash

1. Open **Overview**.
2. Find **Pending transfers** and read the count and any blocked/retry counts.
3. Select **Resume transfers**. Kasane rechecks every action against the current files and remote revisions.
4. Use **Pause** or **Stop** in the dialog if needed. Stopping saves the remaining queue.

If the saved folder belongs to a different provider root, Kasane does not offer Resume against the new root.

## Disconnect

**Settings** → **Disconnect Google Drive** → **Disconnect**.

Kasane revokes the grant when possible, removes the token from the OS keyring, and clears the saved connection. If revocation fails, it still disconnects locally and tells you to revoke access in your Google Account. Local files, the saved folder, the journal, and History are not deleted. Disconnect is disabled while a transfer is active, including paused; stop the transfer first.

## Remove local app data

These actions are manual and permanent. Close Kasane first.

| What | Where |
| --- | --- |
| Connection settings | `os.UserConfigDir()/kasane/connection.json` |
| OAuth token | OS keyring entry `dev.kasane.drive` / `oauth` |
| Folder selection and rules | `os.UserConfigDir()/kasane/sync/config.json` |
| Pending queue | `os.UserConfigDir()/kasane/sync/<pair-id>.json` |
| History snapshots and blobs | `os.UserConfigDir()/kasane/history/<pair-id>/` |
| Crash log | `os.UserCacheDir()/kasane/crash.log` |
| Conflict copies | Beside the original inside the selected folder |

Deleting the connection file or disconnecting does not delete History. Deleting the History directory removes the local recovery data and cannot be undone. There is no Kasane-hosted copy.

## Retention

The History engine supports a 20-automatic-snapshot retention policy and keeps manual snapshots, but the desktop build does not currently run pruning on a schedule. Automatic and manual snapshots remain until you delete the History directory. Plan disk space accordingly; snapshots are content-addressed, so unchanged files share blobs.

## What survives what

| Action | Local files | Saved folder/rules | Pending queue | History | Drive token |
| --- | --- | --- | --- | --- | --- |
| Close or quit | Stay | Stay | Saved | Stay | Stay |
| Disconnect | Stay | Stay | Stay | Stay | Removed/revoked |
| Reconnect | Stay | Stay | Resume available | Stay | New/refreshed |
| Delete History directory | Stay | Stay | Stay | Removed | Stay |
| Uninstall app | Stay | Stay unless removed | Stay unless removed | Stay unless removed | May stay in keyring; remove it in the OS credential store |
