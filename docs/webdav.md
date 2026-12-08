# WebDAV adapter

`internal/webdav` implements the shared `storage.Provider` contract for one
selected WebDAV collection. It is a concrete adapter behind the same interface
as Google Drive; the sync planner and executor do not branch on the provider.

## Connection and credentials

- The composition layer supplies an absolute collection URL and an
  `*http.Client` carrying the connection's authentication. For an app password,
  use HTTP Basic authentication over HTTPS and keep the password in the OS
  credential store, not in `connection.json` or logs.
- Redirects to a different host are refused so credentials cannot be forwarded
  to an unexpected origin.
- The desktop does not yet expose a WebDAV connection form or app-password
  storage. The adapter and its contract tests are ready; onboarding is the next
  integration step.
- No WebDAV SDK is imported. The adapter uses standard-library HTTP and XML.

## Identity and names

WebDAV resource paths are the identity. `ObjectID` is the slash-separated path
below the selected collection; `/` is the root. This is a deliberate limitation:
a rename appears as a removal plus a create, not a stable-ID move.

Sibling names are unique on WebDAV. The adapter advertises
`Capabilities.UniqueNames = true`; a create whose name already exists returns
`ErrStaleRevision` before the PUT. It never overwrites an existing resource to
make a create succeed. Drive keeps duplicate names and does not set this
capability.

## Listing and revisions

- `List` uses `PROPFIND Depth: 1` and returns direct children. WebDAV has no
  standard pagination, so the adapter slices one complete listing with an
  offset cursor. A collection changing between pages can skip or repeat an
  entry; callers treat a complete listing as the observation boundary.
- There is no portable change feed. The adapter advertises
  `ChangeFeed: false` and returns `ErrUnsupported` from `CurrentCursor` and
  `Changes`. A complete listing is the fallback, with no cursor to persist.
- There is no portable resumable upload. The adapter advertises
  `ResumableUpload: false` and returns `ErrUnsupported`.
- Files require a strong ETag for conditional update or delete. Weak or missing
  ETags are still useful for observation, but `Write` and `Delete` return
  `ErrUnsupported` instead of risking a blind replacement. Set
  `DisableConditionalWrites` for a server that is known to lack strong ETags;
  creates still use `If-None-Match: *`.
- Creates preflight the destination and then send `If-None-Match: *`. Updates
  send `If-Match` with the caller's expected ETag. Deletes send `If-Match` too.
  A 412 maps to `ErrStaleRevision`; a 409 on delete maps to `ErrNotEmpty`.

## Unsupported operations

- `MKCOL`, COPY, MOVE, rename, lock management, RFC 6578 `sync-collection`,
  Workspace-style native documents, and resumable uploads are not implemented.
- Folders are structural. The planner does not create remote parent folders, so
  a selected collection must already contain the parent folders for files being
  uploaded.
- A server that does not enforce `If-Match` or `If-None-Match` is not safe for
  destructive operations. The adapter preflights creates, but a server that
  ignores `If-Match` cannot be detected from a successful response; verify the
  server behavior before enabling updates or deletes.

## Contract tests

`TestContract` runs `storagetest.Run` against an isolated in-memory WebDAV HTTP
server. It covers root discovery, pagination, unique names, streamed reads,
interrupted reads and listings, conditional create/update/delete rejection,
empty and non-empty collection deletes, removal visibility, error taxonomy,
missing change feed and resumable support, and concurrent use. Focused tests
also cover weak ETags, disabled conditional writes, cross-host redirects, Basic
authentication, credential-free errors, and hrefs outside the collection.

Run:

```sh
go test -v ./internal/webdav
```

## Live-server checklist

Before advertising WebDAV, run against a disposable supported server such as
Nextcloud:

- [ ] Confirm HTTPS and Basic app-password authentication; verify the password
      is in the OS credential store and absent from settings, logs, and errors.
- [ ] Confirm `PROPFIND Depth: 0/1` on the selected collection and a nested
      folder; verify UTF-8 and percent-escaped names.
- [ ] Confirm strong ETags on files and folders; record the server behavior for
      weak or missing ETags and whether updates/deletes are blocked.
- [ ] Confirm `If-None-Match: *` rejects an existing name without replacing it.
- [ ] Confirm `If-Match` rejects a stale update and a stale delete with 412.
- [ ] Confirm a non-empty collection delete returns 409 and an empty collection
      delete succeeds.
- [ ] Confirm a 401, 403, 404, 423, 429, 507, and 5xx map to the documented
      retry/reconnect/not-visible/not-found outcomes.
- [ ] Run the shared contract against the live server with test-only controls
      disabled; never put real credentials or file content in logs.
- [ ] Record the server product/version and any unsupported operations in the
      release notes.

Until that live run is recorded, WebDAV is adapter-contract verified, not a
supported end-user provider.
