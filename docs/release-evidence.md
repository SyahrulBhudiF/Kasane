# Release evidence

This page records what has been executed for the release gate in
[#13](https://github.com/SyahrulBhudiF/Kasane/issues/13). It separates fixture
evidence from live provider and operating-system evidence; a green fixture run
does not substitute for a disposable Drive account or a real macOS/Windows
machine.

## Fixture journey

`TestReleaseJourney` drives the shipped app wiring with the deterministic
fixture adapter and a fresh temporary profile:

1. Connect a saved Google Drive fixture, select a local root, and exclude
   `excluded`.
2. Seed UTF-8 text, a binary file, a nested folder, and an unmatched file on
   each side. Verify two uploads, two downloads, no conflicts, and no transfer
   for the excluded local or remote file.
3. Restart from the same profile and verify the saved folder, rules, pair ID,
   and journal are reused with no duplicate transfer.
4. Edit the same file locally and remotely against the last common revision.
   Review the conflict, choose **Keep both copies**, and verify the local original,
   the preserved remote copy, and the remote original.
5. Delete a downloaded file, create a named snapshot, compare it with the
   previous automatic snapshot, restore the deleted file through History, and
   verify a later preview does not replay the old deletion or re-upload the
   restored bytes.

Run it with:

```sh
go test -run TestReleaseJourney -v .
```

Deterministic failure coverage remains in the focused tests linked from
[executor](executor.md), [reconciliation](reconciliation.md),
[History](history.md), and [desktop lifecycle](lifecycle.md): retry, unknown
outcome, stale revision, interrupted resumable upload, replaced parent,
unowned staging file, disk/journal failure, pause, close, and resume.

## Packaged Linux

On 2026-12-07, `go tool mygo build` produced the Linux x86_64 packages under
`build/linux-amd64/`:

- `kasane` (13.5 MB)
- `kasane_0.1.0_amd64.deb`
- `kasane-0.1.0-1.x86_64.rpm`
- `kasane-0.1.0-linux-amd64.tar.gz`

The packaged binary was launched with an isolated profile under Xvfb. It mapped
the native GTK window and rendered the first-run Overview:

![Packaged Kasane first run](assets/kasane-packaged.png)

Measured with the packaged binary after the window mapped:

| Measurement | Value |
| --- | --- |
| Window map / startup | ~505 ms |
| Idle RSS after 2 s | ~97 MB |
| Idle CPU over 5 s | 0.00% |
| Queue depth | 0 (no folder connected) |

These are a Linux orb baseline, not budgets. Active transfer CPU, memory,
throughput, and queue depth still need a documented fixture run before budgets
are set.

The `Release evidence (Linux)` CI job reruns the fixture journey, packages the
app with `go tool mygo build`, launches the packaged binary through
`.agents/skills/verifying-kasane/scripts/package-smoke.sh`, and uploads
`release-evidence-linux` containing:

- `release-journey.log` with the sanitized journey milestones and pass/fail result
- `kasane-packaged.png` from the native window
- `metrics.txt` with startup, idle RSS, and idle CPU
- the Linux `.deb`, `.rpm`, and `.tar.gz` packages

The job runs on pull requests and `main` pushes. It does not need provider
credentials and does not contact Google Drive. Use the
[release checklist](release-checklist.md) for install, upgrade, recovery,
privacy, signing, and go/no-go checks.

## Remaining release gates

- **Live Google Drive:** no disposable account or OAuth client is available in
  this environment. The adapter contract, fixture round trip, OAuth unit tests,
  and scope documentation are complete, but a real consent, folder selection,
  binary round trip, revocation, and reconnect must be run before a Drive
  release.
- **macOS runtime:** the packaged app was not run on a Mac. A Mac satellite
  could not be started because the account has no remaining credits. macOS is
  cross-build and CI-test verified only.
- **Windows runtime:** no Windows machine or runner is available. Windows is
  cross-build and CI-test verified only.
- **Live OS keyring:** Linux Secret Service, macOS Keychain, and Windows
  Credential Manager still need real-machine checks. The keyring backend is
  fake-backed tested and the app has no plaintext fallback.
- **CI artifacts and budgets:** publishing the fixture inputs, pass/fail
  results, sanitized logs, packaged artifacts, and resource budgets belongs to
  [#10](https://github.com/SyahrulBhudiF/Kasane/issues/10).

Until those are run, the release gate stays open. Do not describe macOS,
Windows, or live Drive support as runtime-verified.
