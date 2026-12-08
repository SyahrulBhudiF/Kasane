# Updates and offline work

Kasane uses MyGO's signed updater. The app checks the latest GitHub Release at
launch, and again when **Settings → Updates** is opened. A newer version appears
on Overview and in Settings. **Install and restart** stops the automatic sync
workers at their checkpoint, installs the signed archive or delta, and relaunches
the app.

## Supported installs

Self-updates work when the app can write where it is installed:

- Linux: the extracted `.tar.gz` installed under the user's home directory, or
  another user-writable app directory. Debian and RPM packages in system
  directories are updated by the package manager instead.
- macOS: a `.app` in a user-writable location such as `~/Applications`.
- Windows: the per-user installer or a portable copy in a user-writable folder.

`mygo.Updater.Enabled()` decides this at runtime. When it is false, Settings says
that the build is updated by its package manager or must be replaced manually.

## Signing key

`mygo.json` contains the public key and the GitHub repository. The private key
signs each platform's update archive, delta, and manifest. Keep it in a password
manager and in the repository secret `MYGO_UPDATER_PRIVATE_KEY`; losing it
strands installed apps, and anyone who has it can ship code to users.

The release job refuses to publish a `v*` tag when the built artifacts contain no
`update-*.json` manifest. Add the secret before tagging a release.

## Release flow

1. Update `version` in `mygo.json` and add the matching `## <version>` section to
   `CHANGELOG.md`.
2. Commit and push `main`.
3. Create and push a tag such as `v0.2.0`.
4. The **Packages** workflow builds Linux, Windows, and macOS, attaches the
   installers, update archives, deltas, manifests, checksums, and install
   scripts, and creates the GitHub Release.
5. Installed apps see the newer release on their next check. Deltas are built
   from the previously published versions.

## Offline and interrupted connections

The automatic loop keeps running when a remote request fails with a retryable
network error. It shows **Waiting to sync** with a message that changes are
saved, and retries the full observation every 10 seconds. Local files added
during the outage upload after recovery; remote files added during the outage
download after recovery. The durable executor journal handles interrupted
transfers, and an unknown remote outcome stays blocked rather than being
replayed blindly.

Closing Kasane while offline is safe: local files and the saved folder remain,
and the next launch scans them again. There is no separate offline queue to
manage.
