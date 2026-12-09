# Release checklist

Use this checklist before tagging a Kasane release. Linux is the executed
platform in this repository; macOS and Windows are build- and core-test-verified
but need their own packaged-app run before release. Do not mark a platform
verified from a cross-build alone.

## Automated gates

- `go vet ./...`
- `go test -race ./...`
- `bazel test //...`
- `go tool mygo build`
- `go test -run TestReleaseJourney -v .`
- `.agents/skills/verifying-kasane/scripts/package-smoke.sh build/linux-amd64/kasane`

The `Test`, `Release evidence (Linux)`, and `Cross-build` CI jobs must pass on
the release commit. Download `release-evidence-linux` and confirm it contains
the journey log, native capture, metrics, and Linux packages. The `Packages`
workflow must also produce `kasane-linux-amd64`, `kasane-windows-amd64`, and
`kasane-macos-universal`; confirm the Google client secrets were configured so
the downloaded apps can sign in.

## Package and install

- [ ] Build on the target OS; do not use a cross-compiled binary as a package.
- [ ] Linux: install the `.deb` or `.rpm`, or unpack the `.tar.gz`; launch from
      the desktop entry and confirm the window maps.
- [ ] macOS: build the `.app`/`.dmg`, sign and notarize with the release
      identity, install on a clean user account, and confirm Keychain access.
- [ ] Windows: build the installer, sign it, install on a clean user profile,
      and confirm Credential Manager access.
- [ ] Confirm `MYGO_UPDATER_PRIVATE_KEY` is set, the release contains
      `update-<platform>.json` for every platform, and an installed copy offers
      the next version.
- [ ] Confirm no release artifact contains a client secret, token, test
      profile, or fixture credential.

## Upgrade and restart

- [ ] Install the previous release, connect a folder, transfer a file, and
      leave one pending transfer.
- [ ] Upgrade in place without deleting the profile.
- [ ] Confirm the folder selection, rules, journal, and History are still
      readable.
- [ ] Confirm **Pending transfers** appears, **Resume transfers** completes the
      queue, and no duplicate remote object is created.
- [ ] Launch a second instance and confirm it focuses the existing window
      instead of starting a second worker.
- [ ] Close during an active transfer and confirm the app checkpoints before
      exiting; relaunch and resume.
- [ ] Quit normally, relaunch, and confirm no duplicate transfer.

## First-run and sync

- [ ] Connect the provider through the system browser or app password; verify
      the requested scope or root access matches the documentation.
- [ ] Select a local folder outside the Kasane profile/cache and confirm
      automatic sync starts without a preview or transfer step.
- [ ] Put UTF-8, binary, and nested files into the folder; verify exact bytes on
      both sides and a plain-language up-to-date status.
- [ ] Confirm an ignored file and an untouched file have zero transfers.
- [ ] Add a folder with **Skip some files or folders**, confirm the skipped
      file has zero transfers, then change the filters in **Folder settings**.
- [ ] Search by name and use the **Kind**, **Extension**, **Size**, and
      **Modified** filters; confirm the live count and grid/list views.
- [ ] Click a text file, an image, and a PDF; confirm the side preview, the
      image/PDF grid thumbnails, and **Open in default app**.
- [ ] Open **Check files** and confirm the advanced preview is read-only and
      still reports conflicts and skipped paths.
- [ ] Pause, stop, resume, and close; verify status text and pending counts
      match the durable journal.
- [ ] Go offline, retry, and confirm the error is distinguishable from a
      permanent failure.

## Conflict and recovery

- [ ] Edit the same file on two peers; review the conflict and preserve both
      copies with the provider's supported choice.
- [ ] Reject a stale resolution after changing one side again.
- [ ] Create an automatic and a named snapshot.
- [ ] Compare text and binary content; confirm the diff is bounded.
- [ ] Delete a file and a folder, restore them offline, and verify hashes,
      unaffected files, and the new History entry.
- [ ] Cancel a restore preview and confirm nothing was written.
- [ ] Disconnect and confirm local files, folder selection, journal, and
      History remain; reconnect and verify a restore propagates as a new
      change without replaying stale writes.
- [ ] Revoke access at the provider and confirm the app asks to reconnect
      without deleting local data.

## Privacy and reliability

- [ ] Copy diagnostics and confirm it contains no token, client secret, root
      name, path, provider ID, upload session, or file payload.
- [ ] Confirm no telemetry, crash upload, update check, or Kasane relay is
      contacted.
- [ ] Confirm the keyring is the only credential store and a blocked keyring
      does not fall back to plaintext.
- [ ] Simulate a read-only destination and confirm the transfer blocks without
      leaving a partial destination.
- [ ] Simulate a journal write failure and confirm no remote effect runs
      without a checkpoint.
- [ ] Confirm an unknown remote outcome stays blocked instead of replaying.

## Resource baseline

Measured on the Linux x86_64 orb with the packaged app:

| Measurement | Baseline | Provisional budget |
| --- | --- | --- |
| Window map / startup | ~0.5-1.2 s | ≤ 2 s |
| Idle RSS | ~97-100 MB | ≤ 150 MB |
| Idle CPU over 5 s | 0.00% | ≤ 1% |
| Queue depth when disconnected | 0 | 0 |

Active transfer CPU, memory, throughput, and queue depth still need a
documented fixture run before setting those budgets. Record the command,
fixture size, and observed values in the release notes.

## Signing and distribution

- [ ] Linux packages carry the release version and install cleanly.
- [ ] macOS app is signed, notarized, and stapled; the `.dmg` opens on a clean
      machine.
- [ ] Windows installer is signed; SmartScreen behavior is recorded.
- [ ] Release notes state the tested platforms, provider scope, unsupported
      objects, and any remaining live-account or keyring gate.

## Go/no-go

A release is not ready while any of these is true:

- the live provider round trip has not been run;
- a packaged target OS has not been launched;
- the keyring has not been checked on a target OS;
- the privacy scan or pending-transfer recovery fails;
- a destructive operation can run without a durable checkpoint.

See [release evidence](release-evidence.md), [supported platforms](platforms.md),
and [local data and privacy](privacy.md).
