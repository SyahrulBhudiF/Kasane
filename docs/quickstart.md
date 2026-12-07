# Quickstart

This guide follows the labels in the shipped native app. Kasane is a foreground desktop app: it syncs only when you ask it to, closing it stops sync, and saved pending work can resume on the next launch.

## 1. Install and open

Use a packaged build for Linux, macOS, or Windows from the release you are testing. See [supported platforms](platforms.md) for the current build and runtime matrix. For a source build, run `bazel run //:kasane` (see the [README](../README.md)).

The first window is **Overview**. It shows **No storage connected** until you connect a provider.

## 2. Connect Google Drive

1. Select **Connect Google Drive**.
2. Select **Continue with Google**. Kasane opens your system browser and waits on a local loopback redirect.
3. Sign in and approve the `drive.file` scope. Kasane cannot browse your whole Drive.
4. Return to Kasane. Choose an existing Kasane folder or enter a name under **Create a new folder** and select **Create folder and connect**.

The token is stored in your OS keyring (Keychain, Credential Manager, or Secret Service). If the keyring is unavailable, Kasane shows a blocked state and never writes a plaintext token. If sign-in is not configured in a source build, see [Google Drive build configuration](google-drive.md#configure-a-development-or-release-build).

## 3. Choose a local folder

1. Select **Choose local folder**.
2. In the native folder picker, choose a folder. Do not choose an entire drive or a folder that contains Kasane's settings or cache.
3. Review the local path and optional filters:
   - **Include**: one relative glob per line. Leave it blank to include everything.
   - **Ignore**: one relative glob per line. An ignore rule wins over an include rule.
4. Select **Preview sync**.

Preview reads folder listings, not file contents. It does not upload, download, replace, or delete anything.

## 4. Review the first sync

The dialog shows counts for **Uploads**, **Downloads**, **Conflicts**, and **Skipped**, followed by paths. It rechecks the approved plan when you transfer; if either folder changed, it stops and asks you to preview again.

- Select **Transfer new files** to run the reviewed plan.
- Use **Pause** to stop scheduling new work. Running transfers finish to a checkpoint.
- Use **Stop** to cancel. The remaining queue is saved.
- **Keep remote** preserves your local copy under a `name.conflict-<hash>` name before downloading the remote version.
- **Keep local** and **Keep both** require a provider that can safely replace a remote file. Google Drive does not, so those buttons are disabled; resolve those files in Drive.
- Select **Change folder** to start over with another local folder, or **Cancel** to discard the draft.

Closing or quitting Kasane during a pass waits for the executor to checkpoint. On the next launch, **Pending transfers** on Overview offers **Resume transfers**.

## 5. After the first transfer

Overview shows the **Synced folder**, **Review again**, **Change folder**, and the last five activity entries. The folder and rules are saved locally, so the selection survives a restart or disconnect.

Select **History** in the sidebar to:

- see automatic snapshots and named snapshots from **Snapshot now**;
- select **Compare with previous**, then **Diff** for a bounded text or binary comparison;
- select **Restore file**, **Restore folder**, or **Restore <snapshot>** to preview a restore;
- confirm with **Restore** (or **Restore and replace N**). **Cancel** writes nothing.

A restore saves a safety snapshot first and records the restored state as a new snapshot. Files added after the snapshot are left unchanged.

## 6. Disconnect

Select **Manage** on the connected card, then **Disconnect Google Drive**, and confirm. Kasane revokes the grant when possible, removes the keyring token, and clears the saved connection. Local files, the saved folder, the journal, and History stay on this device. A pending queue can be resumed after you reconnect the same folder.

## Current scope

| Area | Current behavior |
| --- | --- |
| Storage providers | Google Drive only. WebDAV is not supported yet. |
| Sync direction | One reviewed pass of new files at a time; conflict resolution for supported cases. |
| Background sync | Not shipped. Kasane is foreground-only; there is no tray, launch-at-login agent, or idle polling. |
| Supported objects | Ordinary files and folders. Google Workspace documents, shortcuts, symlinks, and special files are skipped. |
| Platforms | Linux is verified end to end; macOS and Windows are build-verified with runtime checks still pending. |
| Drive roots | A Kasane-managed folder or an exact saved folder. Arbitrary existing Drive folders and Shared Drives are not fully supported. |
