# Quickstart

Kasane syncs your selected folders while it runs. If your desktop supports a system tray, closing the window hides it and keeps sync running. Choose **Quit Kasane** from the tray to save pending transfers and exit.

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

Kasane asks **Sync this folder?**. Choose **Start syncing** for all files, or tick **Skip some files or folders** to set include/skip patterns before anything uploads. The same controls are under **Folder settings → Change files to sync** later. Put photos or other files into the folder; they upload in the background while Kasane is open. New files from Google Drive download into the same folder.

For more folders, choose **Add another folder**. Pick a folder on your computer, then choose an existing Kasane folder in Drive or enter a new folder name and select **Create folder and sync**. Each pair has its own status and history.

Open **Folders** and select a folder to browse its local files and subfolders in **Grid view** or **List view**. The search field filters by name; **Kind**, **Extension**, **Size**, and **Modified** pills narrow the list with a live count. Grid view shows image and PDF thumbnails. Select **Refresh** after adding files. Use **Folder settings** to open the pair in your file manager or in Drive, check its history, change **Files to sync**, or change **Sync direction**. **Both ways** copies new files in either direction. The other options copy only from the computer to Drive or from Drive to the computer. Use **Settings → Hide to tray** to keep syncing without an open window, and use the tray menu or Settings to pause or sync now.

Drop files onto the folder browser or choose **Add file here**. Click a file to open the side preview: text files can be edited and saved, images and the first page of PDFs render inline, **Edit name** renames the local file and its Drive copy, and **Move to Trash** removes only the local copy. **Folder settings → Turn off sync** stops automatic sync for that pair while keeping local files and history. **Settings → Appearance** switches between System, Light, and Dark.

![Automatic sync status](assets/kasane-auto-sync.png)

## 4. If something needs attention

Select **Check files** for conflicts, filters, or recovery. When something needs a decision, the button says **Compare copies** or **See which files**. This is the advanced flow; ordinary photo/file syncing never requires it.

- **Keep Drive copy** preserves your local copy under a `name.conflict-<hash>` name before downloading the remote version.
- **Keep my copy** and **Keep both copies** require a provider that can safely replace a Drive file. Google Drive does not, so those buttons are disabled; resolve those files in Drive.
- **Change folder** in the first pair’s **Folder settings** stops that folder and opens the native picker.
- Kasane restarts automatic sync after you close **Check files**, unless you paused it.

On the next launch, Kasane resumes safe transfers in the background. If **Pending transfers** appears on Overview, **Resume transfers** starts that check without opening a dialog.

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
| Sync direction | New files sync both ways or one way per pair. Conflicts and recovery use **Check files**. |
| Background sync | Sync continues when the window is hidden to a supported tray. Closing or quitting stops it. No launch-at-login agent. |
| Supported objects | Ordinary files and folders. Google Workspace documents, shortcuts, symlinks, and special files are skipped. |
| Platforms | Linux is verified end to end; macOS and Windows are build-verified with runtime checks still pending. |
| Drive roots | A Kasane-managed folder or an exact saved folder. Arbitrary existing Drive folders and Shared Drives are not fully supported. |
