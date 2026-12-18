# Changelog

## 0.2.14

- Keep folder settings, add folder, folder setup, restore, and file preview
  menus open when background sync updates the page, so dropdown options and
  preview actions remain clickable.

## 0.2.13

- Replace folder account tabs with a searchable multi-select account filter
  that stays responsive and virtualized with ten or more Google Drive accounts.
- Keep the folder filter input mounted across background updates, scope Add
  another folder to the visible account selection, and disambiguate duplicate
  account labels.
- Keep the account filter wide with a fit-content Add another folder button,
  stacking cleanly on narrow windows.
- Exclude unused bundled image resources from packaged builds.

## 0.2.12

- Support multiple Google Drive accounts simultaneously. Connect, reauthenticate,
  and disconnect accounts independently; each local folder is bound to one
  account and destination folder with separate credentials, sync state, and
  conflict handling.
- Show the associated Google Drive account on folder cards, folder settings,
  the folder library, and file previews, and isolate sync workers per account.
- Prevent cross-account transfers: reject duplicate account connections and
  wrong-email reauthentication, keep folder mappings account-scoped, and detach
  a removed account's folder mappings without affecting other accounts, local
  files, or history.
- Fix a startup state/view race when background sync publishes during initial
  window rendering.

## 0.2.11

- Remove the 1,000-file default sync queue limit and append incremental journal
  updates so large folder syncs finish reliably with far fewer disk writes.
- Detect Google Drive storage quota exhaustion separately from rate limits,
  save unfinished transfers for automatic retry, and show a storage-full warning
  with Open folder and Manage Drive storage actions.
- Reconcile visible files already uploaded to Google Drive by content, re-check
  destinations on create retries, and verify file bytes before accepting
  recovered downloads.
- Rank sync status across every enabled folder in the footer and tray so a
  healthy primary folder does not hide warnings on another folder.
- Keep the latest 20 activity entries across restarts and updates (cleared on
  disconnect).

## 0.2.10

- Make the folder preview responsive: keep the side panel on wide windows,
  use a full-width preview with a Back button on narrow windows, and scroll
  long preview details inside the panel.

## 0.2.9

- Create nested folders in Google Drive before uploading their files, including
  empty folders, and resume safely after an interrupted folder create.
- Review every sync conflict in a searchable, filterable list with per-file
  details; resolving one conflict updates the remaining list.
- Keep folder search and filter menus open while thumbnails and page data
  refresh in the background.
- Treat malformed Google Drive responses as retryable instead of ending the
  sync.

## 0.2.8

- Simplify folder browsing with a fixed toolbar, virtualized grid and list,
  and a compact side preview for images, PDFs, and text.
- Fix Light, Dark, and System theme changes so the interface updates.
- Keep the correct file preview when switching quickly between files.

## 0.2.7

- Search, filter, and scroll large restore previews without building every
  row at once; the restore button now shows progress immediately.
- Fit restore and preview panels into small windows, and align the file
  preview beside the first file instead of above the page.
- Replace the ambiguous include/exclude pattern fields with a clear picker
  for files and folders to leave out.
- Summarize long sync previews instead of rendering every path.
- Load the bundled PDFium library correctly on Windows.
- Keep sync working on Windows when the app data folder and the synced
  folder are on different drives.
- Include the folder search, side preview, PDF rendering, and optional sync
  skip picker planned for 0.2.6.

## 0.2.6

- Browse folders with search and kind, extension, size, and modified filters.
- Open file details in a side panel; text, images, and the first page of PDFs
  preview inline, and grid view shows image/PDF thumbnails.
- Choose Start syncing for all files or skip files and folders before the
  first sync; change the filters later in Folder settings.
- Bundle PDFium (BSD-3-Clause) for consistent PDF rendering on Linux, macOS,
  and Windows without cgo.

## 0.2.5

- Confirm unchanged files with Drive's MD5 checksum instead of downloading
  the remote file during every check.
- Report byte progress for simple uploads and scale background transfers to
  75% of the machine's logical CPUs, capped at 8.
- Keep the checking phase quiet: no file counts or progress bar until a
  transfer actually starts.

## 0.2.4

- Show sync progress on Overview: the current phase, file being copied, file
  count, bytes, and a progress bar.
- Collapse up-to-date folders into one summary row; folders that are syncing
  or need attention stay visible.

## 0.2.3

- Stop reporting unchanged files as edited when only their timestamp, file
  identity, or Drive revision changed. Kasane compares the actual bytes and
  refreshes the baseline when they match.
- Download remote-only changes automatically; local-only changes still wait
  for an explicit review.
- Retry old blocked uploads after a grace period when a complete Drive
  listing has no matching file.

## 0.2.2

- Recheck saved uploads whose outcome was never confirmed. If Drive already
  has a file with the same name and bytes, Kasane marks it synced instead of
  leaving it blocked; a different file is never replaced.
- Explain changed files in plain language and show that Kasane does not
  replace an existing Drive file automatically.

## 0.2.1

- Keep files with an unconfirmed transfer from blocking previews or other
  files; safe saved work now resumes in the background with progress on
  Overview.
- Keep retrying temporary provider errors with backoff instead of blocking
  after a fixed number of attempts. Unknown outcomes still stay blocked.
- Hide the window to the system tray on close when a tray is available.
- Simplify sync status and the review dialog: plain-language states, files
  grouped by destination, filters behind a button, and clearer conflict
  choices.

## 0.2.0

- Move the native UI to MyGO 1.0 beta with signal-backed state. The view runs
  once; an idle frame is about 5 µs and allocates nothing.
- Add drag-and-drop and Add file here, inline text and image preview, rename,
  Move to Trash, theme selection, per-folder sync off, and a downloadable log.
- Replace the brand mark with the supplied folder SVG and use a 256px runtime
  icon to cut idle memory.
- Cache theme and pair state, precompute row labels, and decode preview images
  at 1280px.
- Linux now uses GTK 4.14 or later and a Vulkan or OpenGL driver.

## 0.1.1

- Check GitHub Releases at launch and install signed updates from Settings.
- Retry local and remote changes automatically after an offline period.
- Publish update manifests and refuse release tags without them.

## 0.1.0

- Sync several local folders with their own Google Drive folders.
- Browse synced folders in grid and list views.
- Choose both-way, upload-only, or download-only sync per folder.
- Keep syncing while the window is hidden to the system tray.
- Keep automatic snapshots and restore files or folders from History.
