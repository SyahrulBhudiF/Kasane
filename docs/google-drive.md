# Google Drive adapter

`internal/drive` implements `storage.Provider`, `storage.ChangeFeed`, and `storage.ResumableUpload` against the Google Drive REST API. It uses `net/http` directly; the sync core does not import it. The adapter is selected by the composition layer when a Drive connection opens.

## OAuth and scopes

The default scope is `https://www.googleapis.com/auth/drive.file` (`DriveFileScope`). It is non-sensitive and grants access only to files the app creates or the user explicitly opens with the app, normally through Google Picker.

- The publisher registers a **Desktop app OAuth client** once; users click **Continue with Google** and never enter client credentials in Kasane. A desktop OAuth client is public: its distributed client secret is not a security boundary.
- The installed-app flow uses the system browser, a `127.0.0.1` loopback listener on a random port, PKCE S256, `state`, `access_type=offline`, and `prompt=select_account consent`. The redirect URI is `http://127.0.0.1:<port>/oauth2callback`. `Authorize` takes an opener callback; `OpenSystemBrowser` is the production `xdg-open`/`open`/`rundll32` implementation.
- `drive.file` does **not** let Kasane browse the user's whole Drive. Do not silently request the restricted `drive` scope to work around it.
- Uploading a file in the Drive website to a Kasane folder does not necessarily grant Kasane access to that file. Kasane reconciles visible files by content and preserves different copies. It cannot detect same-name files that Drive hides, and Drive allows duplicate names. To send a new file through Kasane, put it in the paired local folder rather than uploading it separately in Drive.
- `drive.file` is non-sensitive, so it needs basic OAuth verification rather than restricted-scope verification. A distributed client still needs the OAuth consent screen configured and, for external users, verification before release.
- OAuth protocol handling uses `golang.org/x/oauth2` (authorization URL, PKCE, code exchange, refresh, expiry, and bearer transport). The Drive API calls remain a direct REST client; no Google Drive SDK is required.
- `TokenStore` is the credential boundary. `KeyringStore` implements it with the OS keyring through `zalando/go-keyring`: macOS Keychain, Windows Credential Manager, or Linux Secret Service. There is deliberately no plaintext-file fallback. `Token` contains the access token, refresh token, expiry, scope, and a binding to the provider, OAuth client, account, and root; do not put it in app config or logs.
- Multiple Google Drive accounts can be connected simultaneously. Each account uses its own keyring entry (`oauth` for the primary account and `oauth-<account-id>` for additional accounts), and each local folder pair is bound to one account and destination folder. Reconnecting verifies the signed-in Google email matches the account, duplicate account connections are rejected, and disconnecting one account removes only its token and folder mappings without affecting other accounts, local files, or history.
- New connections store the OAuth client ID, root ID/name, and Drive ID if known. The settings file is written atomically with mode `0600` and never contains a token or client secret. A token whose binding does not match the saved root or client is ignored and prompts reconnect. An old bring-your-own client secret is migrated from settings into the keyring entry on first start.
- `Disconnect` attempts Google revocation and removes the token from the OS keyring. If only revocation fails, Kasane disconnects locally and tells the user to revoke access in their Google Account. If local cleanup fails, Kasane keeps the saved folder so the user can retry.

`NewTokenClient` returns an HTTP client that adds `Authorization: Bearer ...` and refreshes shortly before expiry. A refresh failure surfaces as `storage.ErrAuthRequired`, prompting reconnect. A 401 from Drive maps to the same state.

**Copy diagnostics** in the connected view copies a report with the provider, status, an opaque root hash, the credential source, and an error category. It never includes tokens, client credentials, root names, file paths, provider IDs, upload sessions, or raw errors. See [local data and privacy](privacy.md).

### Configure a development or release build

Enable the Google Drive API in Google Cloud, configure the OAuth consent screen, then create a **Desktop app** OAuth client. Add the account as a test user if the consent screen is in Testing. For development, set `KASANE_GOOGLE_CLIENT_ID` and `KASANE_GOOGLE_CLIENT_SECRET` in the launch environment; an unconfigured build keeps the rest of Kasane available but disables Google sign-in.\

To build a standalone executable with those values embedded:

```sh
go build -ldflags "-X main.googleClientID=$KASANE_GOOGLE_CLIENT_ID -X main.googleClientSecret=$KASANE_GOOGLE_CLIENT_SECRET" .\
```

Use the same Google OAuth app for builds that should discover the same folders. Do not commit credentials or ship a build using an unrelated client's credentials.

The **Packages** workflow reads the repository secrets `KASANE_GOOGLE_CLIENT_ID` and `KASANE_GOOGLE_CLIENT_SECRET` (or `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`) and passes them to `go tool mygo build` through `MYGO_LDFLAGS`. If neither pair is configured, the packages build with Google sign-in disabled; add the secrets before publishing a build that users should connect with.

### Root selection

The adapter takes a folder ID (`Options.RootID`). The composition layer must obtain it after authorization:

- After sign-in, Kasane lists accessible My Drive folders tagged with its private `kasaneRoot` property. Users select a folder by ID or create a tagged folder in My Drive. Legacy untagged folders are not listed, but reconnect still opens the exact saved folder ID with its original client. Listing and creating setup folders are adapter-specific, not part of `storage.Provider`.
- Until a folder is selected or created, the token stays in memory. Cancelling the chooser writes neither settings nor a keyring token. If Drive creates a folder but saving locally fails, Kasane offers that exact folder to retry without creating it again.
- A root in a Shared Drive requires `Options.DriveID`. Without it, `Root` returns `ErrUnsupported` rather than pretending the root is a My Drive folder.
- A shortcut, Workspace document, or a file with multiple parents cannot be the selected root.

## Capabilities and write safety

| Capability | Value | Consequence |
| --- | --- | --- |
| `ChangeFeed` | true | Incremental changes with opaque cursors |
| `ResumableUpload` | true | Create-only resumable sessions |
| `ConditionalUpdate` | false | `Write` with `MustMatchRevision` returns `ErrUnsupported` |
| `ConditionalDelete` | false | `Delete` returns `ErrUnsupported` |

Drive API v3 exposes a monotonically increasing `version`, but does not document a server-enforced `If-Match`/ETag precondition for content updates or deletes. A check-then-write would still race with the user editing in Drive, so this adapter never performs a blind overwrite or delete.

- Creates use `MustNotExist` and are safe: Drive permits duplicate names, and the adapter never replaces an existing object. Names are display metadata; IDs are identity.
- Updates and deletes are blocked. The planner/executor must use a non-overwriting conflict copy or leave the path blocked. Do not set `AllowDestructive` for Drive until a provider-enforced precondition exists.
- A simple create is limited to `MaxSimpleWrite` (8 MiB by default) and is sent as a multipart request. Larger creates use the resumable interface.
- The adapter verifies the declared size before a simple upload; a mismatch returns `ErrInvalidRequest` without writing.

## Listing, reads, and names

- `List` queries direct children with `trashed = false`, paging through `nextPageToken`. It validates that the parent is a folder under the selected root. Duplicate names are returned as distinct objects.
- A bad page token maps to `ErrInvalidRequest`; a missing parent maps to `ErrNotFound`; a file used as a parent maps to `ErrInvalidRequest`.
- `Open` streams the binary media (`alt=media`). A partial body is reported as `ErrRetryable`; the caller must discard it. Folders cannot be opened.
- A file outside the selected root is `ErrNotVisible`, even when the OAuth grant can see it.
- `Stat` returns `ErrNotFound` for trashed objects, `ErrNotVisible` for objects outside the root or hidden by lost access, and `ErrUnsupported` for unsupported object types.

## Unsupported Drive objects

The adapter does not treat these as ordinary bytes:

- Google Workspace documents (`application/vnd.google-apps.document`, Sheets, Slides, Drawings, Apps Script, Forms, and other `application/vnd.google-apps.*` types)
- Drive shortcuts and third-party shortcuts
- Objects with multiple parents (the sync tree is ambiguous)
- Names that are not valid single path elements

They are skipped from `List`, recorded in `Adapter.Issues()` with ID, name, MIME type, and reason, and return `ErrUnsupported` from `Stat`/`Open`. The composition layer should surface these as `sync.RemoteProblem` entries rather than silently pretending the folder is fully supported. `Issues()` is data; it is never logged with tokens or content.

## Change feed

`CurrentCursor` calls `changes.getStartPageToken`. The first-sync sequence is:

1. `CurrentCursor`.
2. Full `List` to completion.
3. `Changes` from the cursor until the returned cursor is the new start token.

This catches objects created during the initial listing.

- `includeRemoved=true`, paging with `nextPageToken`, and `newStartPageToken` at the end are handled.
- Empty, malformed, or expired cursors return `ErrCursorExpired`; the caller does a full listing and takes a fresh cursor.
- A removed change is classified with `files.get`:
  - 404 → `RemovalUnknown`: Drive does not distinguish a missing object from lost read access.
  - 403 → `RemovalUnshared`
  - still visible but outside the root → `RemovalMovedOut`
  - still visible under the root → an upsert of the current state
  - unsupported/ambiguous known object → `RemovalUnknown`
- A folder removal expands to its known descendants so the sync core can clear the subtree.
- `known` is populated by `List`, `Stat`, and upserts. It is not persisted. After a restart, a moved-out change for an object that has not been listed again can be missed until the next full listing; a full listing is always safe and is required after cursor expiry. This is an explicit limitation, not a confirmed deletion.

## Resumable uploads

- `BeginUpload` supports creates only and requires a known size. It initiates `uploadType=resumable` with `X-Upload-Content-Length`; the Drive session URL stays inside the adapter.
- `UploadSession.Token` is a random opaque token, not the session URL. This keeps URLs out of logs, config, and error text. The mapping is in memory; after a restart the session is gone and the executor restarts the upload from scratch, as the contract allows.
- `UploadChunk` sends `Content-Range`, accepts `308 Resume Incomplete`, and uses the response `Range` to report the bytes Drive actually accepted. A 503/network failure returns `ErrUnknownOutcome`; the caller re-observes or retries the same range. A 404 session returns `ErrInvalidRequest`.
- The final chunk returns 200/201 and the object; `FinishUpload` returns that object once. A second finish is invalid.

## Errors and privacy

- 401 → `ErrAuthRequired`; 403 rate/quota → `ErrRetryable`; 403 permission → `ErrNotVisible`; 404 → `ErrNotFound`; 410 → `ErrCursorExpired`; 429/5xx reads → `ErrRetryable`; 5xx writes → `ErrUnknownOutcome`; 400 → `ErrInvalidRequest`.
- Error messages contain status/reason, not tokens, resumable URLs, file contents, or full response bodies.
- The adapter never logs. The UI should show `Issues()` and auth/reauth states without exposing tokens.
- The executor may persist the opaque upload-session token in its durable state for resume; it is not a credential for the user's whole Drive, but it is still sensitive and must not be logged or copied into app config.

## Verification

`go test -race ./internal/drive` runs:

- the shared `storagetest` contract against a deterministic Drive HTTP fixture (pagination, duplicate names, interrupted read/listing, revision/write/delete capability behavior, removal reasons, change replay, resumable upload, concurrent use);
- a first-listing/change-cursor race;
- moved-out change classification;
- Workspace/shortcut issues and explicit unsupported errors;
- 401/429/500 mapping and write unknown-outcome behavior;
- blocked conditional update/delete;
- an interrupted resumable chunk retried from the same offset;
- opaque session tokens and Shared Drive root requirements;
- OAuth PKCE, state mismatch, cancellation, token save failure, refresh, no-token, and disconnect/revoke.

The shared suite uses `storagetest.Run` and the production packages do not import the fixture or test support.

## Manual release checklist (not executed in the orb)

These require a disposable Google account and a registered desktop OAuth client; the adapter tests use a fake server and cannot prove Google's live consent behavior.

Run the opt-in live round trip with:

```sh
KASANE_GOOGLE_CLIENT_ID=... KASANE_GOOGLE_CLIENT_SECRET=... \
  go test -tags live -run TestLiveDriveRoundTrip -v ./internal/drive
```

Set `KASANE_LIVE_DRIVE_ROOT` to an existing disposable folder ID, or let the test create and trash a managed folder. The test covers binary create/read, duplicate names, a 9 MiB resumable upload, the change feed, and the blocked conditional update/delete.

- [ ] Authorize through the system browser; verify the consent screen shows only `drive.file`.
- [ ] Cancel the browser flow and confirm no token is saved.
- [ ] Reconnect; verify repeated consent and refresh-token behavior.
- [ ] Create a Kasane folder, then sign in on a fresh profile with the same OAuth app and Google account. Confirm the folder is selectable and unrelated folders are not listed.
- [ ] Upload and download a binary file; verify bytes and duplicate-name behavior.
- [ ] Interrupt a resumable upload and resume it; verify the final bytes.
- [ ] Move a file out of the selected root and confirm `RemovalMovedOut`; delete and unshare separately.
- [ ] Confirm Workspace docs and shortcuts appear in `Issues()` and are not synced.
- [ ] Restart offline, reconnect, and resolve a conflict; verify no blind overwrite/delete occurs.
- [ ] Disconnect; verify the token is gone locally and revoked at Google.
- [ ] Check logs and app config for tokens, authorization codes, and resumable-session URLs.

## Current limits

- No real Google account or live OAuth verification has been run in this orb.
- Selecting arbitrary existing Drive folders is not implemented. A Picker grant for a folder is not a guarantee that `drive.file` covers every existing descendant.
- The OS keyring store is implemented and fake-backend tested on all three platforms, but the live keyring needs a real Linux, macOS, and Windows check.
- Updates and deletes are intentionally blocked because Drive has no documented conditional contract.
- Shared Drive support requires an explicit `DriveID`; shortcut resolution and Workspace export/import are not implemented.
- Moved-out detection after restart can wait for a full listing because the known-object index is in memory.
- When Drive explicitly rejects a write for insufficient storage, Kasane reports that storage is full and saves the unfinished transfers. Free up space and leave sync enabled. Kasane checks again after a short cooldown. API rate limits and network failures are separate from storage quota.
- The desktop runs a foreground automatic loop while it is open: a local watcher reacts to new files, and a 10-second poll observes new Drive files. Transfers are create-only. **Check files** exposes the advanced preview, filters, pause/stop, and conflict resolution. It can resolve a conflict with **Keep Drive copy**, which writes a local conflict copy before downloading the remote bytes. **Keep my copy** and **Keep both copies** are disabled because Drive has no documented conditional update/delete; resolve those files in Drive. History is local-only and never contacts Drive. An unfinished transfer remains in the local journal; Overview offers a reviewed **Resume transfers** after restart, and an unknown outcome stays blocked.
