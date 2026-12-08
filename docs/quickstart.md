# Quickstart

This guide follows the labels in the shipped native app. Kasane is a foreground desktop app: while it is open, the selected folder syncs automatically. Closing it stops sync, and saved pending work can resume on the next launch.

## 1. Install and open

Use a packaged build for Linux, macOS, or Windows from the release you are testing. See [supported platforms](platforms.md) for the current build and runtime matrix. For a source build, run `bazel run //:kasane` (see the [README](../README.md)).

On your first launch, **Overview** welcomes you and offers **Connect Google Drive**.

## 2. Connect Google Drive

1. Select **Connect Google Drive**.
2. Select **Continue with Google**. Kasane opens your system browser and waits on a local loopback redirect.
3. Sign in and approve the `drive.file` scope. Kasane cannot browse your whole Drive.
4. Return to Kasane. Choose an existing Kasane folder or enter a name under **Create a new folder** and select **Create folder and connect**.

The token is stored in your OS keyring (Keychain, Credential Manager, or Secret Service). If the keyring is unavailable, Kasane shows a blocked state and never writes a plaintext token. If sign-in is not configured in a source build, see [Google Drive build configuration](google-drive.md#configure-a-development-or-release-build).

## 3. Choose a local folder

1. Select **Choose folder**.
2. In the native folder picker, choose a folder. Do not choose an entire drive or a folder that contains Kasane's settings or cache.

Kasane saves the folder and starts syncing automatically. Put photos or other files into it; they upload in the background while Kasane is open. New files from Google Drive download into the same folder. There is no preview or transfer button in the normal flow.

**Overview** shows the folder name, a plain status such as **Up to date** or **Waiting to sync**, and recent activity. Use **Folders** to open the folder on this device or in Drive, and **Activity** to see more events from this session. The bottom bar shows whether Drive is connected.

![Automatic sync status](assets/kasane-auto-sync.png)

## 4. If something needs attention

Select **Review changes** for conflicts, filters, or recovery. This is the advanced flow; ordinary photo/file syncing never requires it.

- **Keep remote** preserves your local copy under a `name.conflict-<hash>` name before downloading the remote version.
- **Keep local** and **Keep both** require a provider that can safely replace a remote file. Google Drive does not, so those buttons are disabled; resolve those files in Drive.
- **Change folder** in **Folders** stops the current folder and opens the native picker.
- Use **Start syncing** if automatic sync was stopped by opening Review changes.

Closing or quitting Kasane during a pass waits for the executor to checkpoint. On the next launch, **Pending transfers** on Overview offers **Resume transfers**.

## 5. History and versions

Select **History** in the sidebar to:

- see automatic snapshots and named snapshots from **Snapshot now**;
- select **Compare with previous**, then **Diff** for a bounded text or binary comparison;
- select **Restore file**, **Restore folder**, or **Restore <snapshot>** to preview a restore;
- confirm with **Restore** (or **Restore and replace N**). **Cancel** writes nothing.

A restore saves a safety snapshot first and records the restored state as a new snapshot. Files added after the snapshot are left unchanged.

## 6. Disconnect

Open **Settings**, select **Disconnect Google Drive**, and confirm. Kasane revokes the grant when possible, removes the keyring token, and clears the saved connection. Local files, the saved folder, the journal, and History stay on this device. A pending queue can be resumed after you reconnect the same folder.

## Current scope

| Area | Current behavior |
| --- | --- |
| Storage providers | Google Drive only. WebDAV is not supported yet. |
| Sync direction | Automatic create-only sync while Kasane is open; conflicts and advanced recovery use **Review changes**. |
| Background sync | Foreground automatic loop while the window is open. No tray or launch-at-login agent; closing stops sync. |
| Supported objects | Ordinary files and folders. Google Workspace documents, shortcuts, symlinks, and special files are skipped. |
| Platforms | Linux is verified end to end; macOS and Windows are build-verified with runtime checks still pending. |
| Drive roots | A Kasane-managed folder or an exact saved folder. Arbitrary existing Drive folders and Shared Drives are not fully supported. |
